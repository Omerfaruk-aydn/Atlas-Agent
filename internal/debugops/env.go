package debugops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type toolSpec struct {
	name string
	args []string
}

var envToolSpecs = []toolSpec{
	{"go", []string{"version"}},
	{"node", []string{"--version"}},
	{"npm", []string{"--version"}},
	{"python", []string{"--version"}},
	{"python3", []string{"--version"}},
	{"java", []string{"-version"}},
	{"git", []string{"--version"}},
	{"dotnet", []string{"--version"}},
	{"rustc", []string{"--version"}},
	{"cargo", []string{"--version"}},
	{"gcc", []string{"--version"}},
	{"clang", []string{"--version"}},
}

var manifestCandidates = []string{
	"go.mod", "go.work", "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock",
	"tsconfig.json", "pyproject.toml", "requirements.txt", "poetry.lock", "Pipfile",
	"Cargo.toml", "Cargo.lock", "pom.xml", "build.gradle", "build.gradle.kts",
	"Dockerfile", "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml",
	".nvmrc", ".node-version", ".python-version", ".tool-versions", ".env.example", ".env.sample",
	"Makefile", "Taskfile.yml", "global.json", "Directory.Build.props",
}

var envInterestingPrefixes = []string{
	"GO", "CGO_", "NODE_", "NPM_", "NVM_", "PYTHON", "PIP_", "VIRTUAL_ENV", "JAVA_", "MAVEN_",
	"GRADLE_", "DOTNET_", "ASPNETCORE_", "RUST", "CARGO_", "CC", "CXX", "CFLAGS", "LDFLAGS",
	"PATH", "HOME", "USERPROFILE", "TEMP", "TMP", "TMPDIR", "TZ", "LANG", "LC_", "HTTP_PROXY",
	"HTTPS_PROXY", "NO_PROXY", "SSL_CERT", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS",
}

// CollectEnvironment gathers a redacted snapshot of the runtime environment,
// toolchain versions, repo state and manifest files.
func CollectEnvironment(ctx context.Context, root string) EnvResult {
	result := EnvResult{
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		WorkingDir: root,
	}
	result.Repo = InspectRepo(ctx, root)
	for _, spec := range envToolSpecs {
		path, err := exec.LookPath(spec.name)
		if err != nil {
			continue
		}
		result.Tools = append(result.Tools, probeTool(ctx, root, spec, path))
	}
	for _, name := range manifestCandidates {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			result.Manifests = append(result.Manifests, name)
		}
	}
	// Also detect project files one level down without walking the workspace.
	if entries, err := os.ReadDir(root); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			lower := strings.ToLower(entry.Name())
			if strings.HasSuffix(lower, ".csproj") || strings.HasSuffix(lower, ".sln") {
				if len(result.Manifests) < 30 {
					result.Manifests = append(result.Manifests, entry.Name())
				}
			}
		}
	}
	var envNames []string
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			continue
		}
		if EnvNameLooksSecret(name) {
			continue
		}
		upper := strings.ToUpper(name)
		for _, prefix := range envInterestingPrefixes {
			if strings.HasPrefix(upper, prefix) {
				envNames = appendUnique(envNames, name)
				break
			}
		}
		if len(envNames) >= 60 {
			break
		}
	}
	sort.Strings(envNames)
	result.EnvNames = envNames

	repoPart := "no git repository"
	if result.Repo.Available {
		repoPart = fmtRepoState(result.Repo)
	}
	result.Summary = result.OS + "/" + result.Arch + "; " + repoPart + "; " +
		itoa(len(result.Tools)) + " toolchain(s), " + itoa(len(result.Manifests)) + " manifest(s), " +
		itoa(len(result.EnvNames)) + " env name(s)"
	return result
}

func probeTool(ctx context.Context, root string, spec toolSpec, path string) ToolVersion {
	tv := ToolVersion{Name: spec.name, Path: path}
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, path, spec.args...)
	cmd.Dir = root
	buf := &limitedBuffer{limit: 8 << 10}
	cmd.Stdout = buf
	cmd.Stderr = buf
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	output := strings.TrimSpace(buf.String())
	if err != nil && output == "" {
		if runCtx.Err() == context.DeadlineExceeded {
			tv.Error = "timed out"
		} else {
			tv.Error = oneLineError(err)
		}
		return tv
	}
	line := firstNonEmptyLine(strings.Split(output, "\n"))
	line = redactOneLine(line)
	if len(line) > 160 {
		line = line[:160]
	}
	tv.Version = line
	if err != nil && tv.Version == "" {
		tv.Error = oneLineError(err)
	}
	return tv
}

func fmtRepoState(repo RepoState) string {
	label := repo.Branch
	if repo.Commit != "" {
		if label != "" {
			label += "@"
		}
		label += shortCommit(repo.Commit)
	}
	if repo.Dirty {
		label += " (dirty)"
	}
	if label == "" {
		label = "git repository"
	}
	return label
}
