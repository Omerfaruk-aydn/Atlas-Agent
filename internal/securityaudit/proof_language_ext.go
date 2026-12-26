package securityaudit

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func checkSwiftProof(content, test string) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	decl := regexp.MustCompile(`(?m)^\s*(?:(?:public|private|internal|fileprivate|open|package|static|class|final|override|mutating|nonisolated|@\w+(?:\([^)]*\))?)\s+)*func\s+` + quoted + `\s*\(`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare func %s()", method)
	}
	unconditional := regexp.MustCompile(`(?s)func\s+` + quoted + `\s*\([^)]*\)\s*(?:async\s+)?(?:throws\s*)?\{\s*(?:XCTFail\s*\(|throw\s+[A-Za-z_]|XCTAssert(?:True|False)\s*\(\s*(?:false|true)\b|Issue\.record\s*\(|#expect\s*\(\s*false\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

func checkDartProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)\b(?:test|testWidgets)\s*\(\s*['"]` + quoted + `['"]\s*,`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test or testWidgets with title %q", test)
	}
	unconditional := regexp.MustCompile(`(?s)\b(?:test|testWidgets)\s*\(\s*['"]` + quoted + `['"]\s*,\s*\([^)]*\)\s*(?:async\s*)?\{\s*(?:fail\s*\(|throw\s+[A-Za-z_]|expect\s*\(\s*(?:true\s*,\s*isFalse|false\s*,\s*isTrue|false\s*,\s*isNotNull)\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkElixirProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)^[ \t]*test\s+['"]` + quoted + `['"]\s*(?:,[^\n]*)?\bdo\b`)
	matches := decl.FindAllStringIndex(content, 2)
	if len(matches) == 0 {
		return fmt.Errorf("proof file does not declare test %q do", test)
	}
	if len(matches) > 1 {
		return fmt.Errorf("proof file declares test %q more than once; test names must be unique in a file", test)
	}
	unconditional := regexp.MustCompile(`(?s)\btest\s+['"]` + quoted + `['"]\s*(?:,[^\n]*)?\bdo\b\s*(?:flunk\s*\(|raise\b|assert\s+false\b|refute\s+true\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkZigProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)^\s*test\s+"` + quoted + `"\s*\{`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test %q", test)
	}
	unconditional := regexp.MustCompile(`(?s)test\s+"` + quoted + `"\s*\{\s*(?:@panic\s*\(|try\s+(?:std\.testing\.)?expect\s*\(\s*false\b|return\s+error\.|(?:std\.debug\.)?assert\s*\(\s*false\b|unreachable\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkSolidityProof(content, test string) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	decl := regexp.MustCompile(`(?m)^\s*function\s+` + quoted + `\s*\(`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare function %s(...)", method)
	}
	unconditional := regexp.MustCompile(`(?s)function\s+` + quoted + `\s*\([^)]*\)\s*[^{;]*\{\s*(?:revert\s*\(|fail\s*\(|assertTrue\s*\(\s*false\b|assertEq\s*\(\s*true\s*,\s*false\b|require\s*\(\s*false\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

func checkLuaProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)\b(?:it|spec)\s*\(\s*['"]` + quoted + `['"]\s*,`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare it or spec with title %q", test)
	}
	unconditional := regexp.MustCompile(`(?s)\b(?:it|spec)\s*\(\s*['"]` + quoted + `['"]\s*,\s*function\s*\([^)]*\)\s*(?:error\s*\(|assert\s*\(\s*false\b|assert\.is_true\s*\(\s*false\b|assert\.is_false\s*\(\s*true\b|assert\.are\.same\s*\(\s*true\s*,\s*false\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkBashProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)^\s*@test\s+['"]` + quoted + `['"]\s*\{`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare @test %q", test)
	}
	unconditional := regexp.MustCompile(`(?ms)^\s*@test\s+['"]` + quoted + `['"]\s*\{\s*(?:false\b|return\s+1\b|exit\s+1\b|fail\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func splitSwiftTestName(test, fileBase string) (class, method string) {
	if i := strings.Index(test, "/"); i > 0 {
		return test[:i], test[i+1:]
	}
	if i := strings.LastIndex(test, "."); i > 0 {
		return test[:i], test[i+1:]
	}
	return strings.TrimSuffix(fileBase, filepath.Ext(fileBase)), test
}

func buildSwiftProofCommands(root, abs, test string) ([]CommandSpec, error) {
	if existingFile(filepath.Join(root, "Package.swift")) == "" {
		return nil, fmt.Errorf("no Package.swift found in the project root for the Swift proof test")
	}
	class, method := splitSwiftTestName(test, filepath.Base(abs))
	return []CommandSpec{{
		Dir: root, Path: "swift",
		Args: []string{"test", "--filter", class + "/" + method},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func dartUsesFlutter(root, content string) bool {
	if strings.Contains(content, "package:flutter/") || strings.Contains(content, "package:flutter_test/") {
		return true
	}
	pubspec, err := os.ReadFile(filepath.Join(root, "pubspec.yaml"))
	if err != nil {
		return false
	}
	text := string(pubspec)
	return regexp.MustCompile(`(?m)^\s*flutter\s*:`).MatchString(text) ||
		regexp.MustCompile(`(?m)^\s*sdk\s*:\s*flutter\b`).MatchString(text)
}

func buildDartProofCommands(root, abs, test string) ([]CommandSpec, error) {
	if existingFile(filepath.Join(root, "pubspec.yaml")) == "" {
		return nil, fmt.Errorf("no pubspec.yaml found in the project root for the Dart proof test")
	}
	contentBytes, _ := os.ReadFile(abs)
	rel := relToRoot(root, abs)
	pattern := regexp.QuoteMeta(test)
	env := []string{"NO_COLOR=1"}
	dartSpec := CommandSpec{
		Dir: root, Path: "dart",
		Args: []string{"test", "--reporter", "expanded", "--name", pattern, rel},
		Env:  env,
	}
	if dartUsesFlutter(root, string(contentBytes)) {
		flutterSpec := CommandSpec{
			Dir: root, Path: "flutter",
			Args: []string{"test", "--reporter", "expanded", "--name", pattern, rel},
			Env:  env,
		}
		return []CommandSpec{flutterSpec, dartSpec}, nil
	}
	return []CommandSpec{dartSpec}, nil
}

func elixirTestLine(abs, test string) int {
	data, err := os.ReadFile(abs)
	if err != nil {
		return 0
	}
	quoted := regexp.QuoteMeta(test)
	re := regexp.MustCompile(`(?m)^[ \t]*test\s+['"]` + quoted + `['"]`)
	loc := re.FindIndex(data)
	if loc == nil {
		return 0
	}
	return strings.Count(string(data[:loc[0]]), "\n") + 1
}

func buildElixirProofCommands(root, abs, test string) ([]CommandSpec, error) {
	if existingFile(filepath.Join(root, "mix.exs")) == "" {
		return nil, fmt.Errorf("no mix.exs found in the project root for the Elixir proof test")
	}
	rel := relToRoot(root, abs)
	target := rel
	if line := elixirTestLine(abs, test); line > 0 {
		target = fmt.Sprintf("%s:%d", rel, line)
	}
	return []CommandSpec{{
		Dir: root, Path: "mix",
		Args: []string{"test", target},
		Env:  []string{"MIX_ENV=test", "NO_COLOR=1"},
	}}, nil
}

func buildZigProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	return []CommandSpec{{
		Dir: root, Path: "zig",
		Args: []string{"test", rel, "--test-filter", test},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func splitSolidityTestName(test string) (contract, method string) {
	if i := strings.LastIndex(test, "::"); i > 0 {
		return test[:i], test[i+1:]
	}
	return "", test
}

func buildSolidityProofCommands(root, abs, test string) ([]CommandSpec, error) {
	if existingFile(filepath.Join(root, "foundry.toml")) == "" {
		return nil, fmt.Errorf("no foundry.toml found in the project root for the Solidity proof test")
	}
	contract, method := splitSolidityTestName(test)
	args := []string{"test", "--match-test", "^" + regexp.QuoteMeta(method) + "$", "-vvv"}
	if contract != "" {
		args = append(args, "--match-contract", regexp.QuoteMeta(contract))
	}
	return []CommandSpec{{
		Dir: root, Path: "forge", Args: args,
		Env: []string{"NO_COLOR=1"},
	}}, nil
}

func luaPatternEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`^$()%.[]*+-?`, r) {
			b.WriteByte('%')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func buildLuaProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	return []CommandSpec{{
		Dir: root, Path: "busted",
		Args: []string{"--filter=" + luaPatternEscape(test), rel},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func buildBashProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	return []CommandSpec{{
		Dir: root, Path: "bats",
		Args: []string{"--filter", regexp.QuoteMeta(test), rel},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}
