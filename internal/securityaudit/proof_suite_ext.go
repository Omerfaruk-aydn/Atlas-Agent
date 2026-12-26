package securityaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	swiftTestCaseFailure    = regexp.MustCompile(`(?m)^\s*Test Case '([^']+)' failed`)
	swiftTestingFailure     = regexp.MustCompile(`(?m)^\s*[✘✗]\s*Test\s+"([^"]+)"\s+failed`)
	swiftTestingBareFailure = regexp.MustCompile(`(?m)^\s*[✘✗]\s*Test\s+(\S+)\s+failed`)
)

func parseSwiftFailures(out string) []string {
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
	for _, match := range swiftTestCaseFailure.FindAllStringSubmatch(out, -1) {
		add(match[1])
	}
	for _, match := range swiftTestingFailure.FindAllStringSubmatch(out, -1) {
		add(match[1])
	}
	for _, match := range swiftTestingBareFailure.FindAllStringSubmatch(out, -1) {
		add(match[1])
	}
	return failures
}

func swiftSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "Package.swift")) == "" {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "swift", Args: []string{"test"}, Env: []string{"NO_COLOR=1"}},
		parse: parseSwiftFailures,
	}}
}

type dartSuiteEvent struct {
	Type    string `json:"type"`
	TestID  int    `json:"testID"`
	Result  string `json:"result"`
	Skipped bool   `json:"skipped"`
	Test    *struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"test"`
}

// parseDartSuiteReport reads the line-delimited JSON emitted by
// `dart test -r json` and `flutter test --machine`.
func parseDartSuiteReport(out string) []string {
	names := map[int]string{}
	var failures []string
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev dartSuiteEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "testStart":
			if ev.Test != nil {
				names[ev.Test.ID] = ev.Test.Name
			}
		case "testDone":
			if ev.Skipped || ev.Result == "" || ev.Result == "success" {
				continue
			}
			name := names[ev.TestID]
			if name == "" {
				name = fmt.Sprintf("dart test %d", ev.TestID)
			}
			failures = append(failures, name)
		}
	}
	return failures
}

func dartSuiteCommands(root string) []suiteCommand {
	pubspec := existingFile(filepath.Join(root, "pubspec.yaml"))
	if pubspec == "" {
		return nil
	}
	env := []string{"NO_COLOR=1"}
	flutterProject := dartUsesFlutter(root, "")
	var commands []suiteCommand
	if flutterProject {
		commands = append(commands, suiteCommand{
			spec:  CommandSpec{Path: "flutter", Args: []string{"test", "--machine"}, Env: env},
			parse: parseDartSuiteReport,
		})
	}
	commands = append(commands, suiteCommand{
		spec:  CommandSpec{Path: "dart", Args: []string{"test", "-r", "json"}, Env: env},
		parse: parseDartSuiteReport,
	})
	return commands
}

var exUnitFailurePattern = regexp.MustCompile(`(?m)^\s*\d+\)\s+(?:test|doctest)\s+(.+?)\s+\(([^)]+)\)\s*$`)

func parseExUnitFailures(out string) []string {
	var failures []string
	for _, match := range exUnitFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1])+" ("+strings.TrimSpace(match[2])+")")
	}
	return failures
}

func elixirSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "mix.exs")) == "" {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "mix", Args: []string{"test"}, Env: []string{"MIX_ENV=test", "NO_COLOR=1"}},
		parse: parseExUnitFailures,
	}}
}

var zigFailurePattern = regexp.MustCompile(`(?m)^\d+/\d+\s+(.+?)\.\.\.\s*FAIL\b`)

func parseZigFailures(out string) []string {
	var failures []string
	for _, match := range zigFailurePattern.FindAllStringSubmatch(out, -1) {
		failures = append(failures, strings.TrimSpace(match[1]))
	}
	return failures
}

func zigSuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "build.zig")) == "" {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "zig", Args: []string{"build", "test"}, Env: []string{"NO_COLOR=1"}},
		parse: parseZigFailures,
	}}
}

var (
	forgeSuiteHeaderPattern = regexp.MustCompile(`(?m)^Ran \d+ tests? for \S+:(\S+)\s*$`)
	forgeFailureLinePattern = regexp.MustCompile(`^\s*\[FAIL[.:][^\n]*\]\s+(\w+)\s*\(`)
)

func parseForgeFailures(out string) []string {
	var failures []string
	contract := ""
	for line := range strings.SplitSeq(out, "\n") {
		if match := forgeSuiteHeaderPattern.FindStringSubmatch(line); match != nil {
			contract = match[1]
			continue
		}
		if match := forgeFailureLinePattern.FindStringSubmatch(line); match != nil {
			name := match[1]
			if contract != "" {
				name = contract + "::" + name
			}
			failures = append(failures, name)
		}
	}
	return failures
}

func soliditySuiteCommands(root string) []suiteCommand {
	if existingFile(filepath.Join(root, "foundry.toml")) == "" {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "forge", Args: []string{"test"}, Env: []string{"NO_COLOR=1"}},
		parse: parseForgeFailures,
	}}
}

var tapFailurePattern = regexp.MustCompile(`(?m)^\s*not ok\s+\d+\s*(?:-\s*)?(.+?)\s*$`)

func parseTAPFailures(out string) []string {
	var failures []string
	for _, match := range tapFailurePattern.FindAllStringSubmatch(out, -1) {
		name := strings.TrimSpace(match[1])
		if name != "" {
			failures = append(failures, name)
		}
	}
	return failures
}

func luaSuiteCommands(root string) []suiteCommand {
	specDir, err := os.Stat(filepath.Join(root, "spec"))
	hasSpecDir := err == nil && specDir.IsDir()
	if existingFile(filepath.Join(root, ".busted")) == "" && !hasSpecDir {
		return nil
	}
	return []suiteCommand{{
		spec:  CommandSpec{Path: "busted", Args: []string{"--output=tap"}, Env: []string{"NO_COLOR=1"}},
		parse: parseTAPFailures,
	}}
}

func bashSuiteCommands(root string) []suiteCommand {
	var files []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".bats") {
			files = append(files, relToRoot(root, path))
		}
		return nil
	})
	if len(files) == 0 {
		return nil
	}
	args := append([]string{"--formatter", "tap"}, files...)
	return []suiteCommand{{
		spec:  CommandSpec{Path: "bats", Args: args, Env: []string{"NO_COLOR=1"}},
		parse: parseTAPFailures,
	}}
}
