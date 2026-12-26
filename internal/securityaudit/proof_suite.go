package securityaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// suiteCommand is one way to run a language's whole test suite and the
// parser that turns its output into failing-test identifiers.
type suiteCommand struct {
	spec  CommandSpec
	parse func(string) []string
}

// runSuiteCandidates tries suite commands in order only when a command
// cannot start or its toolchain/module is missing. A test failure is final.
func runSuiteCandidates(ctx context.Context, runner CommandRunner, lang ProofLanguage, root string, candidates []suiteCommand, timeout time.Duration) ([]string, error) {
	var lastErr string
	for _, candidate := range candidates {
		spec := candidate.spec
		spec.Dir = root
		if spec.Timeout <= 0 {
			spec.Timeout = timeout
		}
		if len(spec.Pre) > 0 {
			preOutcome, preOutput := runPreCommands(ctx, runner, spec.Pre, root, timeout)
			if preOutcome == outcomeToolMissing {
				lastErr = preOutput
				continue
			}
			if preOutcome == outcomeTimeout {
				return []string{string(lang) + ": suite build timed out"}, nil
			}
			if preOutcome != outcomePass {
				return []string{string(lang) + ": suite build failed: " + preOutput}, nil
			}
		}
		res, err := runner(ctx, spec)
		if err != nil {
			lastErr = err.Error()
			continue
		}
		if res.TimedOut {
			return []string{string(lang) + ": suite timed out"}, nil
		}
		if toolMissingPattern.MatchString(res.Output) && toolMissingLanguage(lang, res.Output) {
			lastErr = strings.TrimSpace(res.Output)
			if len(lastErr) > 300 {
				lastErr = lastErr[:300]
			}
			continue
		}
		failures := candidate.parse(res.Output)
		if res.ExitCode != 0 && len(failures) == 0 {
			failures = append(failures, fmt.Sprintf("%s: suite failed (exit %d)", lang, res.ExitCode))
		}
		return failures, nil
	}
	if lastErr == "" {
		lastErr = "no suite command could be started"
	}
	return nil, fmt.Errorf("%s", lastErr)
}

// suiteCommandsFor lists the full-suite commands for a non-Go language.
// An empty list means the project has no recognized test suite for it.
func suiteCommandsFor(lang ProofLanguage, root string) []suiteCommand {
	switch lang {
	case ProofLangPython:
		return pythonSuiteCommands(root)
	case ProofLangJavaScript, ProofLangTypeScript:
		return jsSuiteCommands(root)
	case ProofLangRuby:
		return rubySuiteCommands(root)
	case ProofLangPHP:
		return phpSuiteCommands(root)
	case ProofLangJava, ProofLangKotlin:
		return jvmSuiteCommands(root)
	case ProofLangRust:
		return rustSuiteCommands(root)
	case ProofLangCSharp:
		return csharpSuiteCommands(root)
	case ProofLangSwift:
		return swiftSuiteCommands(root)
	case ProofLangDart:
		return dartSuiteCommands(root)
	case ProofLangElixir:
		return elixirSuiteCommands(root)
	case ProofLangZig:
		return zigSuiteCommands(root)
	case ProofLangSolidity:
		return soliditySuiteCommands(root)
	case ProofLangLua:
		return luaSuiteCommands(root)
	case ProofLangBash:
		return bashSuiteCommands(root)
	case ProofLangC, ProofLangCpp:
		return cFamilySuiteCommands(lang, root)
	case ProofLangScala:
		return scalaSuiteCommands(root)
	case ProofLangGroovy:
		return jvmSuiteCommands(root)
	case ProofLangFSharp, ProofLangVisualBasic:
		return csharpSuiteCommands(root)
	case ProofLangPerl:
		return perlSuiteCommands(root)
	case ProofLangR:
		return rSuiteCommands(root)
	case ProofLangJulia:
		return juliaSuiteCommands(root)
	case ProofLangPowerShell:
		return powerShellSuiteCommands(root)
	case ProofLangErlang:
		return erlangSuiteCommands(root)
	case ProofLangClojure:
		return clojureSuiteCommands(root)
	case ProofLangNim:
		return nimSuiteCommands(root)
	case ProofLangCrystal:
		return crystalSuiteCommands(root)
	case ProofLangHaskell:
		return haskellSuiteCommands(root)
	}
	return nil
}

func commandTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return 10 * time.Minute
	}
	return timeout
}

func pythonSuiteCommands(root string) []suiteCommand {
	py := pythonExecutable(root)
	env := []string{"PYTHONDONTWRITEBYTECODE=1"}
	pytestConfigured := firstExisting(root, "pytest.ini", "tox.ini", "conftest.py") != "" || projectHasAnyText(root, "pytest")
	if pytestConfigured {
		return []suiteCommand{{
			spec:  CommandSpec{Path: py, Args: []string{"-m", "pytest", "-q", "-rf", "--tb=no", "-p", "no:cacheprovider"}, Env: env},
			parse: parsePytestFailures,
		}}
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: py, Args: []string{"-m", "unittest", "discover", "-v"}, Env: env},
		parse: parseUnittestFailures,
	}}
}

func parsePytestFailures(out string) []string {
	var failures []string
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		prefix := ""
		switch {
		case strings.HasPrefix(line, "FAILED "):
			prefix = "FAILED "
		case strings.HasPrefix(line, "ERROR "):
			prefix = "ERROR "
		default:
			continue
		}
		key := strings.TrimSpace(strings.TrimPrefix(line, prefix))
		if i := strings.Index(key, " - "); i >= 0 {
			key = key[:i]
		}
		if key != "" {
			failures = append(failures, key)
		}
	}
	return failures
}

var unittestFailurePattern = regexp.MustCompile(`(?m)^(?:FAIL|ERROR):\s+(.+?)\s*$`)

func parseUnittestFailures(out string) []string {
	var failures []string
	for _, match := range unittestFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

type jsSuiteReport struct {
	TestResults []struct {
		Name             string `json:"name"`
		AssertionResults []struct {
			FullName string `json:"fullName"`
			Title    string `json:"title"`
			Status   string `json:"status"`
		} `json:"assertionResults"`
	} `json:"testResults"`
}

func parseJSSuiteReport(out string) []string {
	text := strings.TrimSpace(out)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil
	}
	var report jsSuiteReport
	if err := json.Unmarshal([]byte(text[start:end+1]), &report); err != nil {
		return nil
	}
	var failures []string
	for _, suite := range report.TestResults {
		for _, assertion := range suite.AssertionResults {
			if assertion.Status != "failed" {
				continue
			}
			name := assertion.FullName
			if name == "" {
				name = assertion.Title
			}
			if name == "" {
				name = suite.Name
			}
			if name != "" {
				failures = append(failures, name)
			}
		}
	}
	return failures
}

var nodeTestFailurePattern = regexp.MustCompile(`(?m)^\s*not ok\s+\d+\s*-\s*(.+?)\s*$`)

func parseNodeTestFailures(out string) []string {
	var failures []string
	for _, match := range nodeTestFailurePattern.FindAllStringSubmatch(out, -1) {
		name := strings.TrimSpace(match[1])
		if name != "" {
			failures = append(failures, name)
		}
	}
	return failures
}

func jsSuiteCommands(root string) []suiteCommand {
	env := []string{"NO_COLOR=1", "CI=1"}
	vitest := firstExisting(root, "node_modules/vitest/vitest.mjs")
	jest := firstExisting(root, "node_modules/jest/bin/jest.js")
	viteConfig := firstExisting(root, "vitest.config.ts", "vitest.config.js", "vitest.config.mjs", "vitest.config.mts")
	jestConfig := firstExisting(root, "jest.config.js", "jest.config.cjs", "jest.config.mjs", "jest.config.ts")
	packageMentions := func(name string) bool {
		data, err := os.ReadFile(filepath.Join(root, "package.json"))
		return err == nil && strings.Contains(string(data), name)
	}
	var commands []suiteCommand
	if vitest != "" && (viteConfig != "" || packageMentions(`"vitest"`)) {
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: "node", Args: []string{vitest, "run", "--reporter=json"}, Env: env},
			parse: parseJSSuiteReport,
		})
	}
	if jest != "" && (jestConfig != "" || packageMentions(`"jest"`)) {
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: "node", Args: []string{jest, "--json", "--runInBand", "--no-cache"}, Env: env},
			parse: parseJSSuiteReport,
		})
	}
	// node --test is built in and also serves projects without a local runner.
	commands = append(commands, suiteCommand{
		spec:  CommandSpec{Path: "node", Args: []string{"--test"}, Env: env},
		parse: parseNodeTestFailures,
	})
	return commands
}

type rspecSuiteReport struct {
	Examples []struct {
		FullDescription string `json:"full_description"`
		Status          string `json:"status"`
		FilePath        string `json:"file_path"`
		LineNumber      int    `json:"line_number"`
	} `json:"examples"`
}

func parseRspecSuiteReport(out string) []string {
	text := strings.TrimSpace(out)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil
	}
	var report rspecSuiteReport
	if err := json.Unmarshal([]byte(text[start:end+1]), &report); err != nil {
		return nil
	}
	var failures []string
	for _, example := range report.Examples {
		if example.Status == "failed" {
			name := example.FullDescription
			if name == "" {
				name = fmt.Sprintf("%s:%d", example.FilePath, example.LineNumber)
			}
			failures = append(failures, name)
		}
	}
	return failures
}

var minitestFailurePattern = regexp.MustCompile(`(?m)^(?:Failure|Error):\n([^\n]+?)\s+\[`)

func parseMinitestFailures(out string) []string {
	var failures []string
	for _, match := range minitestFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

func rubySuiteCommands(root string) []suiteCommand {
	env := []string{"NO_COLOR=1"}
	if info, err := os.Stat(filepath.Join(root, "spec")); err == nil && info.IsDir() {
		return []suiteCommand{
			{spec: CommandSpec{Path: "rspec", Args: []string{"--format", "json"}, Env: env}, parse: parseRspecSuiteReport},
			{spec: CommandSpec{Path: "bundle", Args: []string{"exec", "rspec", "--format", "json"}, Env: env}, parse: parseRspecSuiteReport},
		}
	}
	if info, err := os.Stat(filepath.Join(root, "test")); err == nil && info.IsDir() {
		code := `Dir.glob("test/**/*_test.rb").sort.each { |f| require File.expand_path(f) }`
		return []suiteCommand{{
			spec:  CommandSpec{Path: "ruby", Args: []string{"-Ilib", "-Itest", "-e", code}, Env: env},
			parse: parseMinitestFailures,
		}}
	}
	return nil
}

var phpUnitFailurePattern = regexp.MustCompile(`(?m)^\d+\)\s+(\S+)`)

func parsePHPUnitFailures(out string) []string {
	var failures []string
	for _, match := range phpUnitFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

func phpSuiteCommands(root string) []suiteCommand {
	env := []string{"NO_COLOR=1"}
	if local := firstExisting(root, "vendor/phpunit/phpunit/phpunit"); local != "" {
		return []suiteCommand{{
			spec:  CommandSpec{Path: "php", Args: []string{local, "--colors=never"}, Env: env},
			parse: parsePHPUnitFailures,
		}}
	}
	if existingFile(filepath.Join(root, "phpunit.xml")) != "" || existingFile(filepath.Join(root, "phpunit.xml.dist")) != "" {
		return []suiteCommand{{
			spec:  CommandSpec{Path: "phpunit", Args: []string{"--colors=never"}, Env: env},
			parse: parsePHPUnitFailures,
		}}
	}
	return nil
}

var (
	gradleFailurePattern = regexp.MustCompile(`(?m)^\s*(\S+\s+>\s+.+?)\s+FAILED\s*$`)
	mavenFailurePattern  = regexp.MustCompile(`(?m)^\[ERROR\]\s{2,}([A-Za-z0-9_$.]+\.\w+)`)
)

func parseGradleFailures(out string) []string {
	var failures []string
	for _, match := range gradleFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

func parseMavenFailures(out string) []string {
	var failures []string
	for _, match := range mavenFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

func jvmSuiteCommands(root string) []suiteCommand {
	var commands []suiteCommand
	if existingFile(filepath.Join(root, "pom.xml")) != "" {
		path, baseArgs := mavenCommand(root)
		args := append(append([]string{}, baseArgs...), "-q", "-DfailIfNoTests=false", "test")
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: path, Args: args, Env: []string{"NO_COLOR=1"}},
			parse: parseMavenFailures,
		})
	}
	if existingFile(filepath.Join(root, "build.gradle")) != "" || existingFile(filepath.Join(root, "build.gradle.kts")) != "" {
		path, baseArgs := gradleCommand(root)
		args := append(append([]string{}, baseArgs...), "test")
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: path, Args: args, Env: []string{"NO_COLOR=1"}},
			parse: parseGradleFailures,
		})
	}
	return commands
}

var rustFailurePattern = regexp.MustCompile(`(?m)^test\s+(\S+)\s+\.\.\.\s+FAILED\s*$`)

func parseRustFailures(out string) []string {
	var failures []string
	for _, match := range rustFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

func rustSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "Cargo.toml")) == "" {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "cargo", Args: []string{"test", "--no-fail-fast"}, Env: []string{"NO_COLOR=1"}},
		parse: parseRustFailures,
	}}
}

var dotnetFailurePattern = regexp.MustCompile(`(?m)^\s*Failed\s+(\S+)`)

func parseDotnetFailures(out string) []string {
	var failures []string
	for _, match := range dotnetFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

func csharpSuiteCommands(root string) []suiteCommand {
	if !hasDotnetProject(root) {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "dotnet", Args: []string{"test", "--nologo"}, Env: []string{"NO_COLOR=1", "DOTNET_NOLOGO=1"}},
		parse: parseDotnetFailures,
	}}
}

// suiteKeyIgnored reports whether a failing test identifier belongs to one of
// the proof tests being re-verified, whose expected pre-fix failure must not
// count as a regression.
func suiteKeyIgnored(key string, ignore map[string]bool) bool {
	for name := range ignore {
		if name == "" {
			continue
		}
		if key == name || strings.Contains(key, name) {
			return true
		}
	}
	return false
}

func filterSuiteFailures(failures []string, ignore map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, failure := range failures {
		if suiteKeyIgnored(failure, ignore) {
			continue
		}
		out[failure] = true
	}
	return out
}
