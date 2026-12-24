package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/update"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

// npmVersionWait is how long `atlas-agent update` waits for the npm wrapper
// package to catch up with a release that was published first. The Release
// workflow finishes before Release NPM runs, so there is a window where the
// GitHub release exists while the npm registry's latest tag still points at
// the previous version.
var (
	npmVersionWait  = 5 * time.Minute
	npmVersionPoll  = 5 * time.Second
	fetchNPMVersion = func(ctx context.Context) (string, error) {
		return update.LatestNPMVersion(ctx, update.NPMRegistry())
	}
)

// updateCmd upgrades the npm-distributed wrapper package to the latest
// version published on the npm registry. It exists so the TUI can offer
// "press U to update" without shelling out to npm from inside the chat
// loop; the wrapper, in turn, downloads and replaces the platform binary
// via its own postinstall step.
var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Upgrade Atlas Agent to the latest version",
	Long: `Check the npm registry for a newer version of @atlas-coder/atlas-agent
and install it globally. The postinstall step in the npm wrapper will replace
the platform binary in <npm prefix>/bin with the matching release.

If you installed Atlas Agent via 'go install' instead, run:

  go install github.com/Omerfaruk-aydn/Atlas-Agent@latest`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
		defer cancel()

		fmt.Printf("Current version: v%s\n", strings.TrimPrefix(version.Version, "v"))

		info, err := update.Check(ctx, version.Version, update.Default)
		if err != nil {
			return fmt.Errorf("check for updates: %w", err)
		}
		if info.IsDevelopment() {
			fmt.Println("Skipping update check: this appears to be a development build.")
			return nil
		}
		if !info.Available() {
			fmt.Printf("Already on the latest version (v%s).\n", info.Current)
			return nil
		}

		fmt.Printf("Updating v%s → v%s ...\n", info.Current, info.Latest)

		// The wrapper package is what npm distributes; the binary it
		// installs is replaced by the postinstall script, so the user
		// gets a self-contained upgrade without any extra steps.
		// Windows component downloads can take longer than the registry check.
		installCtx, installCancel := context.WithTimeout(cmd.Context(), 20*time.Minute)
		defer installCancel()

		npmVersion, err := waitForNPMVersion(installCtx, info.Latest)
		if err != nil {
			return err
		}
		if npmVersion != "" && semver.Compare("v"+npmVersion, "v"+info.Latest) < 0 {
			return fmt.Errorf(
				"release v%s is published, but the npm package is still at v%s. "+
					"Publishing can take a few minutes; run `atlas-agent update` again shortly",
				info.Latest, npmVersion,
			)
		}

		// Install the exact release version instead of @latest: @latest can
		// still resolve to the previous package if npm's tag has not been
		// updated yet, which would install the old binary and then fail the
		// version check below with a misleading Windows-EPERM message.
		// --prefer-online bypasses npm's local packument cache, which can
		// otherwise still report the previous latest and fail with ETARGET
		// right after the registry starts serving the new version.
		installCmd, err := npmCommand(installCtx, "install", "-g", "--prefer-online", "@atlas-coder/atlas-agent@"+info.Latest)
		if err != nil {
			return err
		}
		installCmd.Stdin = os.Stdin
		installCmd.Stdout = os.Stdout
		installCmd.Stderr = os.Stderr
		installCmd.Env = append(os.Environ(),
			// npm uses the prefix; let the user override via env if they
			// installed to a non-default location.
			"NPM_CONFIG_UPDATE_NOTIFIER=false",
		)

		root, rootErr := npmGlobalRoot(installCtx)
		if rootErr == nil {
			cleanupStaleNPMLeftovers(root)
		}

		var moved *binaryMove
		if runtime.GOOS == "windows" {
			// Resolve npm before renaming the running image. Windows permits
			// renaming a mapped executable but refuses to overwrite it.
			var moveErr error
			moved, moveErr = freeRunningBinaryForReplacement()
			if moveErr != nil {
				fmt.Printf("Warning: could not free the running binary for replacement (%v); update may fail with EPERM.\n", moveErr)
			}
		}
		if err := installCmd.Run(); err != nil {
			if moved != nil {
				moved.restore()
			}
			return fmt.Errorf("npm install failed: %w", err)
		}

		// npm can exit 0 while still leaving the old binary in place: on
		// Windows, replacing an .exe that another process (a running Atlas
		// Agent session, an antivirus scan) still has open fails with
		// EPERM, which npm reports as a non-fatal "npm warn cleanup" and
		// otherwise ignores. Confirm the installed binary actually reports
		// the new version before declaring success, instead of trusting
		// npm's exit code alone.
		if rootErr == nil {
			installedVersion, err := installedBinaryVersion(installCtx, root)
			if err == nil && installedVersion != "" && installedVersion != info.Latest {
				if moved != nil {
					moved.restore()
				}
				if pkgVersion := installedPackageVersion(root); pkgVersion != "" && pkgVersion != info.Latest {
					return fmt.Errorf(
						"npm installed the wrapper at v%s instead of v%s. "+
							"The npm release may still be publishing; run `atlas-agent update` again shortly",
						pkgVersion, info.Latest,
					)
				}
				return fmt.Errorf(
					"the installed binary still reports v%s (expected v%s). "+
						"This usually means Windows couldn't replace the running executable. "+
						"Close every Atlas Agent window/session and run `atlas-agent update` again",
					installedVersion, info.Latest,
				)
			}
		}

		if moved != nil {
			scheduleOldBinaryCleanup(moved.moved)
		}
		fmt.Printf("\nUpdated to v%s. Restart any running Atlas Agent sessions.\n", info.Latest)
		return nil
	},
}

// waitForNPMVersion polls the npm registry until the wrapper package reaches
// target (or a newer version). It returns the last version it saw, which an
// empty string means the registry could not be queried.
func waitForNPMVersion(ctx context.Context, target string) (string, error) {
	deadline := time.Now().Add(npmVersionWait)
	announced := false
	lastVersion := ""
	var lastErr error
	for {
		current, err := fetchNPMVersion(ctx)
		if err == nil {
			lastErr = nil
			lastVersion = current
			if current == target || semver.Compare("v"+current, "v"+target) > 0 {
				return current, nil
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if lastVersion == "" && lastErr != nil {
				return "", fmt.Errorf("could not check the npm registry for v%s: %w", target, lastErr)
			}
			return lastVersion, nil
		}
		if !announced {
			fmt.Printf("Release v%s is published; waiting for the npm package to become available...\n", target)
			announced = true
		}
		select {
		case <-ctx.Done():
			return lastVersion, ctx.Err()
		case <-time.After(npmVersionPoll):
		}
	}
}

type binaryMove struct {
	original string
	moved    string
}

// restore puts the old binary back when an update fails before npm finishes
// replacing the package. It never overwrites a newly installed binary.
func (m *binaryMove) restore() {
	if m == nil || m.moved == "" {
		return
	}
	if _, err := os.Stat(m.original); err == nil {
		return
	}
	_ = os.Rename(m.moved, m.original)
}

// freeRunningBinaryForReplacement moves this process's own executable out of
// the npm package directory so npm can replace the package cleanly. Windows
// allows renaming a file that is still mapped into a running process, but
// never allows overwriting it or deleting it; the moved file keeps the
// process running and is removed after exit.
//
// Moving it into the temp directory (rather than a ".old" sibling) also keeps
// npm's cleanup of the retired package directory from failing on the locked
// file, which previously left EPERM warnings and hidden leftover folders.
func freeRunningBinaryForReplacement() (*binaryMove, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	moved, err := moveRunningBinaryAside(exe)
	if err != nil {
		return nil, err
	}
	return &binaryMove{original: exe, moved: moved}, nil
}

func moveRunningBinaryAside(exe string) (string, error) {
	cleanupStaleTempBinaries()
	tempDir := os.TempDir()
	dest := filepath.Join(tempDir, fmt.Sprintf("atlas-agent-old-%d-%d-%s", os.Getpid(), time.Now().UnixNano(), filepath.Base(exe)))
	if err := os.Rename(exe, dest); err == nil {
		return dest, nil
	}

	// The temp folder may be on another volume, where rename is not allowed.
	// Fall back to a uniquely named sibling: it still frees the package path.
	cleanupSiblingOldBinaries(filepath.Dir(exe), filepath.Base(exe))
	old := fmt.Sprintf("%s.%d.old", exe, os.Getpid())
	if err := os.Rename(exe, old); err != nil {
		return "", err
	}
	return old, nil
}

func cleanupStaleTempBinaries() {
	dir := os.TempDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "atlas-agent-old-") {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}

func cleanupSiblingOldBinaries(dir, base string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, base+".") || !strings.HasSuffix(name, ".old") {
			continue
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// cleanupStaleNPMLeftovers removes hidden package folders npm retired during
// an earlier update but could not delete because the old executable was still
// locked. They are safe to remove once no process is running from them.
func cleanupStaleNPMLeftovers(root string) {
	scope := filepath.Join(root, "@atlas-coder")
	entries, err := os.ReadDir(scope)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".atlas-agent-") {
			_ = os.RemoveAll(filepath.Join(scope, entry.Name()))
		}
	}
}

// installedBinaryVersion shells out to `npm root -g` to find where the npm
// wrapper installs the platform binary, then runs that binary's own
// --version to see what actually landed on disk -- the only way to catch a
// silently-incomplete replacement (see the EPERM comment above). Returns
// ("", nil) if the binary cannot be located or run, so callers treat that
// as "could not verify" rather than a hard failure: this check is a bonus
// safety net, not the update's success criterion.
func installedBinaryVersion(ctx context.Context, root string) (string, error) {
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	name := fmt.Sprintf("atlas-agent-%s-%s", runtime.GOOS, arch)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binPath := filepath.Join(root, "@atlas-coder", "atlas-agent", "bin", name)
	if _, err := os.Stat(binPath); err != nil {
		return "", err
	}

	out, err := exec.CommandContext(ctx, binPath, "--version").Output()
	if err != nil {
		return "", err
	}
	// Output looks like "atlas-agent-windows-x64 version v0.9.10".
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", nil
	}
	return strings.TrimPrefix(fields[len(fields)-1], "v"), nil
}

func npmGlobalRoot(ctx context.Context) (string, error) {
	rootCmd, err := npmCommand(ctx, "root", "-g")
	if err != nil {
		return "", err
	}
	rootOut, err := rootCmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(rootOut)), nil
}

func installedPackageVersion(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "@atlas-coder", "atlas-agent", "package.json"))
	if err != nil {
		return ""
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(pkg.Version), "v")
}

// npmCommand executes npm without passing paths or arguments through a shell.
// Windows distributes npm.cmd; CreateProcess cannot execute that shim directly.
func npmCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	npmPath, err := exec.LookPath("npm")
	if err != nil {
		return nil, fmt.Errorf("find npm: %w", err)
	}
	ext := strings.ToLower(filepath.Ext(npmPath))
	if runtime.GOOS != "windows" || (ext != ".cmd" && ext != ".bat") {
		return exec.CommandContext(ctx, npmPath, args...), nil
	}
	nodePath, err := exec.LookPath("node")
	if err != nil {
		return nil, fmt.Errorf("find Node.js for npm: %w", err)
	}
	cliPath := filepath.Join(filepath.Dir(npmPath), "node_modules", "npm", "bin", "npm-cli.js")
	info, err := os.Stat(cliPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("npm JavaScript entry point is unavailable at %s; repair the Node.js/npm installation or update with npm install -g @atlas-coder/atlas-agent@latest", cliPath)
	}
	return exec.CommandContext(ctx, nodePath, append([]string{cliPath}, args...)...), nil
}
