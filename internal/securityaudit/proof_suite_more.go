package securityaudit

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func scalaSuiteCommands(root string) []suiteCommand {
	var commands []suiteCommand
	if existingFile(filepath.Join(root, "build.sbt")) != "" {
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: "sbt", Args: []string{"test"}, Env: []string{"NO_COLOR=1"}},
			parse: parseScalaFailures,
		})
	}
	commands = append(commands, jvmSuiteCommands(root)...)
	return commands
}

var (
	scalaTestFailurePattern  = regexp.MustCompile(`(?m)^\s*-\s+(.+?)\s+\*\*\* FAILED \*\*\*`)
	scalaJUnitFailurePattern = regexp.MustCompile(`(?m)^\[error\]\s+Test\s+(\S+)\s+failed\b`)
)

func parseScalaFailures(out string) []string {
	var failures []string
	seen := map[string]bool{}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		failures = append(failures, name)
	}
	for _, match := range scalaTestFailurePattern.FindAllStringSubmatch(out, -1) {
		add(match[1])
	}
	for _, match := range scalaJUnitFailurePattern.FindAllStringSubmatch(out, -1) {
		add(match[1])
	}
	return failures
}

func perlSuiteCommands(root string) []suiteCommand {
	info, err := os.Stat(filepath.Join(root, "t"))
	if err != nil || !info.IsDir() {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "prove", Args: []string{"-lr", "t"}, Env: []string{"NO_COLOR=1"}},
		parse: parseTAPFailures,
	}}
}

var rTestthatFailurePattern = regexp.MustCompile(`(?m)^\s*(?:Failure|Error)\s*\([^)]+\):\s*(.+?)\s*$`)

func parseRTestthatFailures(out string) []string {
	var failures []string
	for _, match := range rTestthatFailurePattern.FindAllStringSubmatch(out, -1) {
		if name := strings.TrimSpace(match[1]); name != "" {
			failures = append(failures, name)
		}
	}
	return failures
}

func rSuiteCommands(root string) []suiteCommand {
	info, err := os.Stat(filepath.Join(root, "tests", "testthat"))
	if err != nil || !info.IsDir() {
		return nil
	}
	script := `res <- testthat::test_dir("tests/testthat"); df <- as.data.frame(res); ` +
		`if (any(df$failed > 0) || any(df$error)) quit(status = 1, save = "no")`
	return []suiteCommand{{
		spec:  CommandSpec{Path: "Rscript", Args: []string{"-e", script}, Env: []string{"NO_COLOR=1"}},
		parse: parseRTestthatFailures,
	}}
}

var juliaFailurePattern = regexp.MustCompile(`(?m)^\s*(?:Test Failed|Error During Test) at (.+?):(\d+)\s*$`)

func parseJuliaFailures(out string) []string {
	var failures []string
	seen := map[string]bool{}
	for _, match := range juliaFailurePattern.FindAllStringSubmatch(out, -1) {
		key := match[1] + ":" + match[2]
		if seen[key] {
			continue
		}
		seen[key] = true
		failures = append(failures, key)
	}
	return failures
}

func juliaSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "Project.toml")) != "" {
		return []suiteCommand{{
			spec: CommandSpec{
				Path: "julia",
				Args: []string{"--startup-file=no", "--project=.", "-e", `using Pkg; Pkg.test()`},
				Env:  []string{"NO_COLOR=1"},
			},
			parse: parseJuliaFailures,
		}}
	}
	if existingFile(filepath.Join(root, "test", "runtests.jl")) != "" {
		return []suiteCommand{{
			spec: CommandSpec{
				Path: "julia",
				Args: []string{"--startup-file=no", "--project=.", "-e", `using Test; include("test/runtests.jl")`},
				Env:  []string{"NO_COLOR=1"},
			},
			parse: parseJuliaFailures,
		}}
	}
	return nil
}

var pesterFailurePattern = regexp.MustCompile(`(?m)^\s*\[-\]\s+(.+?)(?:\s+\d+(?:\.\d+)?(?:ms|s)(?:\s+\([^)]*\))?)?\s*$`)

func parsePesterFailures(out string) []string {
	var failures []string
	for _, match := range pesterFailurePattern.FindAllStringSubmatch(out, -1) {
		if name := strings.TrimSpace(match[1]); name != "" {
			failures = append(failures, name)
		}
	}
	return failures
}

func hasPesterTests(root string) bool {
	found := false
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if d.IsDir() {
			if path != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".tests.ps1") {
			found = true
		}
		return nil
	})
	return found
}

func powerShellSuiteCommands(root string) []suiteCommand {
	if !hasPesterTests(root) {
		return nil
	}
	script := "$ErrorActionPreference = 'Stop'\n" +
		"if (Get-Command New-PesterConfiguration -ErrorAction SilentlyContinue) {\n" +
		"  $c = New-PesterConfiguration\n" +
		"  $c.Run.Path = " + psQuote(root) + "\n" +
		"  $c.Run.PassThru = $true\n" +
		"  $c.Output.Verbosity = 'Detailed'\n" +
		"  $r = Invoke-Pester -Configuration $c\n" +
		"} else {\n" +
		"  $r = Invoke-Pester -Script " + psQuote(root) + " -PassThru\n" +
		"}\n" +
		"if ($r.FailedCount -gt 0) { exit 1 } else { exit 0 }"
	env := []string{"NO_COLOR=1"}
	return []suiteCommand{
		{spec: CommandSpec{Path: "pwsh", Args: []string{"-NoProfile", "-NonInteractive", "-Command", script}, Env: env}, parse: parsePesterFailures},
		{spec: CommandSpec{Path: "powershell", Args: []string{"-NoProfile", "-NonInteractive", "-Command", script}, Env: env}, parse: parsePesterFailures},
	}
}

var erlangFailurePattern = regexp.MustCompile(`(?m)^\s*([a-z][A-Za-z0-9_]*):\s*([a-z][A-Za-z0-9_]*)(?:\(\))?\s*\.\.\.\s*\*failed\*`)

func parseErlangFailures(out string) []string {
	var failures []string
	for _, match := range erlangFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, match[1]+":"+match[2])
	}
	return failures
}

func erlangSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "rebar.config")) == "" {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "rebar3", Args: []string{"eunit"}, Env: []string{"NO_COLOR=1"}},
		parse: parseErlangFailures,
	}}
}

func parseLeinFailures(out string) []string {
	var failures []string
	for line := range strings.SplitSeq(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "FAIL in") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "FAIL in"))
		if strings.HasPrefix(rest, "(") {
			if end := strings.Index(rest, ")"); end > 0 {
				failures = append(failures, strings.TrimSpace(rest[1:end]))
				continue
			}
		}
		if fields := strings.Fields(rest); len(fields) > 0 {
			failures = append(failures, fields[0])
		}
	}
	return failures
}

func clojureSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "project.clj")) == "" {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "lein", Args: []string{"test"}, Env: []string{"NO_COLOR=1"}},
		parse: parseLeinFailures,
	}}
}

var nimFailurePattern = regexp.MustCompile(`(?m)^\s*\[FAILED\]\s+(.+?)\s*$`)

func parseNimFailures(out string) []string {
	var failures []string
	for _, match := range nimFailurePattern.FindAllStringSubmatch(out, -1) {
		if name := strings.TrimSpace(match[1]); name != "" {
			failures = append(failures, name)
		}
	}
	return failures
}

func nimSuiteCommands(root string) []suiteCommand {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	hasNimble := false
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".nimble") {
			hasNimble = true
			break
		}
	}
	if !hasNimble {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "nimble", Args: []string{"test"}, Env: []string{"NO_COLOR=1"}},
		parse: parseNimFailures,
	}}
}

var crystalFailurePattern = regexp.MustCompile(`(?m)^\s*\d+\)\s+(.+?)\s*$`)

func parseCrystalFailures(out string) []string {
	var failures []string
	for _, match := range crystalFailurePattern.FindAllStringSubmatch(out, -1) {
		if name := strings.TrimSpace(match[1]); name != "" {
			failures = append(failures, name)
		}
	}
	return failures
}

func crystalSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "shard.yml")) == "" {
		info, err := os.Stat(filepath.Join(root, "spec"))
		if err != nil || !info.IsDir() {
			return nil
		}
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "crystal", Args: []string{"spec"}, Env: []string{"NO_COLOR=1"}},
		parse: parseCrystalFailures,
	}}
}

var (
	haskellHspecFailurePattern = regexp.MustCompile(`(?m)^\s*\d+\)\s+(.+?)\s*$`)
	haskellTastyFailurePattern = regexp.MustCompile(`(?m)^(.+?):\s+FAIL\s*$`)
)

func parseHaskellFailures(out string) []string {
	var failures []string
	seen := map[string]bool{}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		failures = append(failures, name)
	}
	for _, match := range haskellHspecFailurePattern.FindAllStringSubmatch(out, -1) {
		add(match[1])
	}
	for _, match := range haskellTastyFailurePattern.FindAllStringSubmatch(out, -1) {
		add(match[1])
	}
	return failures
}

func haskellSuiteCommands(root string) []suiteCommand {
	var commands []suiteCommand
	if hasCabalProject(root) {
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: "cabal", Args: []string{"test", "--test-show-details=direct"}, Env: []string{"NO_COLOR=1"}},
			parse: parseHaskellFailures,
		})
	}
	if existingFile(filepath.Join(root, "stack.yaml")) != "" {
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: "stack", Args: []string{"test"}, Env: []string{"NO_COLOR=1"}},
			parse: parseHaskellFailures,
		})
	}
	return commands
}

var (
	ctestFailurePattern = regexp.MustCompile(`(?m)^\s*\d+\s+-\s+(\S+)\s+\([^)]+\)\s*$`)
	mesonFailurePattern = regexp.MustCompile(`(?m)^\s*\d+/\d+\s+(\S+)\s+FAIL\b`)
)

func parseCTestFailures(out string) []string {
	var failures []string
	for _, match := range ctestFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, match[1])
	}
	return failures
}

func parseMesonFailures(out string) []string {
	var failures []string
	for _, match := range mesonFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, match[1])
	}
	return failures
}

func cFamilySuiteCommands(lang ProofLanguage, root string) []suiteCommand {
	var commands []suiteCommand
	if existingFile(filepath.Join(root, "CMakeLists.txt")) != "" {
		if dir := findCMakeBuildDir(root); dir != "" {
			buildStep := CommandSpec{
				Path:    "cmake",
				Args:    []string{"--build", dir},
				Env:     []string{"NO_COLOR=1"},
				Timeout: 5 * time.Minute,
			}
			commands = append(commands, suiteCommand{
				spec: CommandSpec{
					Path: "ctest",
					Args: []string{"--test-dir", dir, "--output-on-failure"},
					Env:  []string{"NO_COLOR=1"},
					Pre:  []CommandSpec{buildStep},
				},
				parse: parseCTestFailures,
			})
		}
	}
	if existingFile(filepath.Join(root, "meson.build")) != "" {
		if dir := findMesonBuildDir(root); dir != "" {
			commands = append(commands, suiteCommand{
				spec: CommandSpec{
					Path: "meson",
					Args: []string{"test", "-C", dir, "--print-errorlogs"},
					Env:  []string{"NO_COLOR=1"},
				},
				parse: parseMesonFailures,
			})
		}
	}
	_ = lang
	return commands
}
