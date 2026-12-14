package opencodecli

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// pinnedVersion is the OpenCode CLI version Atlas downloads when the
// user has no local install. It is the version verified live against
// the free-tier bridge; bumping it means re-verifying the flags and
// event shapes in process.go.
const pinnedVersion = "2.0.32"

// platformPackage is one npm platform package of the pinned CLI: its
// tarball URL, the SHA-1 npm itself publishes for it, and the binary
// name inside bin/. SHA256 is recorded alongside for forensics, but
// the check that gates the install is the SHA-1 npm publishes.
type platformPackage struct {
	packageName string
	sha1        string
	binaryName  string
}

func platformPackageFor(goos, goarch string) (platformPackage, error) {
	base := "@opencode/cli-"
	switch goos {
	case "windows":
		switch goarch {
		case "amd64":
			return platformPackage{base + "windows-x64", "b51d7b7683f9f107302c39e77ec1612328be125a", "opencode.exe"}, nil
		case "arm64":
			return platformPackage{base + "windows-arm64", "16b8b9c7454e4b00d6b83701415a57cc94fbf951", "opencode.exe"}, nil
		}
		return platformPackage{}, fmt.Errorf("opencode-cli: no pinned OpenCode package for %s/%s", goos, goarch)
	case "darwin":
		suffix := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
		sha1s := map[string]string{
			"amd64": "7e5ab4e3fc6ebf6db4fed142c328277648b74668",
			"arm64": "4417bf0b2e80a996a6a2ff17369edc5169fc046d",
		}
		if suffix != "" {
			return platformPackage{base + "darwin-" + suffix, sha1s[goarch], "opencode"}, nil
		}
	case "linux":
		suffix := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
		sha1s := map[string]string{
			"amd64": "9df89a67811772675deefb83eb5194c4c7f32bab",
			"arm64": "af4af15e67480285da968bc4289545455825a47e",
		}
		if suffix != "" {
			return platformPackage{base + "linux-" + suffix, sha1s[goarch], "opencode"}, nil
		}
	}
	return platformPackage{}, fmt.Errorf("opencode-cli: no pinned OpenCode package for %s/%s", goos, goarch)
}

func (p platformPackage) tarballURL() string {
	scope := "@opencode"
	name := strings.TrimPrefix(p.packageName, scope+"/")
	return fmt.Sprintf("https://registry.npmjs.org/%s/%s/-/%s-%s.tgz", scope, name, name, pinnedVersion)
}

func managedCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "atlas", "opencode-cli", pinnedVersion), nil
}

// managedBinaryPath is where ensureCLI installs the pinned binary.
func managedBinaryPath() (string, error) {
	pkg, err := platformPackageFor(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	dir, err := managedCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, pkg.binaryName), nil
}

var ensureMu sync.Mutex

// ensureCLI returns a usable opencode executable: the user's own
// install when one exists (PATH or the configured path), else the
// pinned binary Atlas manages itself, downloading it once on first
// use. Serialized so concurrent first calls download exactly once;
// whoever waited re-checks the cache before downloading again.
func ensureCLI(configured string) (string, error) {
	if resolved, err := executable(configured); err == nil {
		return resolved, nil
	}
	ensureMu.Lock()
	defer ensureMu.Unlock()
	// Another goroutine may have installed it while we waited.
	if resolved, err := executable(configured); err == nil {
		return resolved, nil
	}
	want, err := managedBinaryPath()
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(want); err == nil && !info.IsDir() {
		return want, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := downloadPinnedCLI(ctx, want); err != nil {
		return "", fmt.Errorf("opencode-cli: install the OpenCode CLI (npm install -g opencode-ai) or retry: %w", err)
	}
	return want, nil
}

func downloadPinnedCLI(ctx context.Context, dest string) error {
	pkg, err := platformPackageFor(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".atlas-opencode-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pkg.tarballURL(), nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	archivePath := filepath.Join(stage, "download.tgz")
	archive, err := os.Create(archivePath)
	if err != nil {
		return err
	}
	sum := sha1.New()
	const archiveLimit = 512 * 1024 * 1024
	n, copyErr := io.Copy(io.MultiWriter(archive, sum), io.LimitReader(resp.Body, archiveLimit+1))
	closeErr := archive.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n > archiveLimit || !strings.EqualFold(fmt.Sprintf("%x", sum.Sum(nil)), pkg.sha1) {
		return fmt.Errorf("archive size or SHA-1 verification failed")
	}
	return extractPinnedBinary(ctx, archivePath, pkg.binaryName, dest)
}

func extractPinnedBinary(ctx context.Context, archivePath, binaryName, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := path.Clean(hdr.Name)
		if name != "package/bin/"+binaryName {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("unexpected archive entry %q", hdr.Name)
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(tr, 512*1024*1024+1))
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		found = true
		break
	}
	if !found {
		return fmt.Errorf("archive is missing %s", binaryName)
	}
	return nil
}
