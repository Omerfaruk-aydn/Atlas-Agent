package securityaudit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// ProofLanguage is a source language with a built-in proof-test runner.
type ProofLanguage string

const (
	ProofLangGo          ProofLanguage = "go"
	ProofLangPython      ProofLanguage = "python"
	ProofLangJavaScript  ProofLanguage = "javascript"
	ProofLangTypeScript  ProofLanguage = "typescript"
	ProofLangRuby        ProofLanguage = "ruby"
	ProofLangPHP         ProofLanguage = "php"
	ProofLangJava        ProofLanguage = "java"
	ProofLangKotlin      ProofLanguage = "kotlin"
	ProofLangRust        ProofLanguage = "rust"
	ProofLangCSharp      ProofLanguage = "csharp"
	ProofLangSwift       ProofLanguage = "swift"
	ProofLangDart        ProofLanguage = "dart"
	ProofLangElixir      ProofLanguage = "elixir"
	ProofLangZig         ProofLanguage = "zig"
	ProofLangSolidity    ProofLanguage = "solidity"
	ProofLangLua         ProofLanguage = "lua"
	ProofLangBash        ProofLanguage = "bash"
	ProofLangC           ProofLanguage = "c"
	ProofLangCpp         ProofLanguage = "cpp"
	ProofLangScala       ProofLanguage = "scala"
	ProofLangGroovy      ProofLanguage = "groovy"
	ProofLangFSharp      ProofLanguage = "fsharp"
	ProofLangVisualBasic ProofLanguage = "vbnet"
	ProofLangPerl        ProofLanguage = "perl"
	ProofLangR           ProofLanguage = "r"
	ProofLangJulia       ProofLanguage = "julia"
	ProofLangPowerShell  ProofLanguage = "powershell"
	ProofLangErlang      ProofLanguage = "erlang"
	ProofLangClojure     ProofLanguage = "clojure"
	ProofLangNim         ProofLanguage = "nim"
	ProofLangCrystal     ProofLanguage = "crystal"
	ProofLangHaskell     ProofLanguage = "haskell"
	ProofLangHTML        ProofLanguage = "html"
	ProofLangCSS         ProofLanguage = "css"
)

var proofLanguageNames = []ProofLanguage{
	ProofLangGo, ProofLangPython, ProofLangJavaScript, ProofLangTypeScript,
	ProofLangRuby, ProofLangPHP, ProofLangJava, ProofLangKotlin,
	ProofLangRust, ProofLangCSharp, ProofLangSwift, ProofLangDart,
	ProofLangElixir, ProofLangZig, ProofLangSolidity, ProofLangLua,
	ProofLangBash, ProofLangC, ProofLangCpp, ProofLangScala,
	ProofLangGroovy, ProofLangFSharp, ProofLangVisualBasic, ProofLangPerl,
	ProofLangR, ProofLangJulia, ProofLangPowerShell, ProofLangErlang,
	ProofLangClojure, ProofLangNim, ProofLangCrystal, ProofLangHaskell,
	ProofLangHTML, ProofLangCSS,
}

// SupportedProofLanguages lists the languages whose proof tests are verified,
// for reports, prompts and tool descriptions.
func SupportedProofLanguages() string {
	return "Go, Python, JavaScript/TypeScript, Ruby, PHP, Java/Kotlin, Rust, C#, Swift, Dart, Elixir, Zig, Solidity, Lua, Bash, C, C++, Scala, Groovy, F#, Visual Basic, Perl, R, Julia, PowerShell, Erlang, Clojure, Nim, Crystal, Haskell and HTML/CSS (proven with Playwright, Cypress or DOM tests in JavaScript/TypeScript)"
}

func hasSupportedProofLanguage(languages map[string]int) bool {
	for _, lang := range proofLanguageNames {
		if languages[string(lang)] > 0 {
			return true
		}
	}
	return false
}

// DetectProofLanguage infers the proof language from its file extension.
func DetectProofLanguage(path string) (ProofLanguage, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return ProofLangGo, true
	case ".py":
		return ProofLangPython, true
	case ".js", ".jsx", ".mjs", ".cjs":
		return ProofLangJavaScript, true
	case ".ts", ".tsx", ".mts", ".cts":
		return ProofLangTypeScript, true
	case ".rb":
		return ProofLangRuby, true
	case ".php":
		return ProofLangPHP, true
	case ".java":
		return ProofLangJava, true
	case ".kt", ".kts":
		return ProofLangKotlin, true
	case ".rs":
		return ProofLangRust, true
	case ".cs":
		return ProofLangCSharp, true
	case ".swift":
		return ProofLangSwift, true
	case ".dart":
		return ProofLangDart, true
	case ".ex", ".exs":
		return ProofLangElixir, true
	case ".zig":
		return ProofLangZig, true
	case ".sol":
		return ProofLangSolidity, true
	case ".lua":
		return ProofLangLua, true
	case ".bats":
		return ProofLangBash, true
	case ".c":
		return ProofLangC, true
	case ".cpp", ".cc", ".cxx":
		return ProofLangCpp, true
	case ".scala":
		return ProofLangScala, true
	case ".groovy":
		return ProofLangGroovy, true
	case ".fs":
		return ProofLangFSharp, true
	case ".vb":
		return ProofLangVisualBasic, true
	case ".t":
		return ProofLangPerl, true
	case ".r":
		return ProofLangR, true
	case ".jl":
		return ProofLangJulia, true
	case ".ps1":
		return ProofLangPowerShell, true
	case ".erl":
		return ProofLangErlang, true
	case ".clj", ".cljc":
		return ProofLangClojure, true
	case ".nim":
		return ProofLangNim, true
	case ".cr":
		return ProofLangCrystal, true
	case ".hs", ".lhs":
		return ProofLangHaskell, true
	case ".html", ".htm":
		return ProofLangHTML, true
	case ".css", ".scss", ".sass", ".less":
		return ProofLangCSS, true
	default:
		return "", false
	}
}

var (
	pythonTestNamePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:(?:::|\.)[A-Za-z_][A-Za-z0-9_]*)?$`)
	phpTestNamePattern      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:::[A-Za-z_][A-Za-z0-9_]*)?$`)
	jvmTestNamePattern      = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)*(?:#[A-Za-z_$][A-Za-z0-9_$]*)?$`)
	rustTestNamePattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	csharpTestNamePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	minitestNamePattern     = regexp.MustCompile(`^test_[A-Za-z0-9_]+$`)
	swiftTestNamePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:[./][A-Za-z_][A-Za-z0-9_]*)?$`)
	solidityTestNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:::[A-Za-z_][A-Za-z0-9_]*)?$`)
	dotnetTestNamePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	perlTestNamePattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	erlangTestNamePattern   = regexp.MustCompile(`^[a-z][A-Za-z0-9_]*$`)
	clojureTestNamePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.!?*+<>=-]*(?:/[A-Za-z_][A-Za-z0-9_.!?*+<>=-]*)?$`)
)

// validateProofIdentity checks the proof file naming convention and the test
// name syntax for the language. Both are deliberately strict: a manifest
// cannot point the runner at arbitrary files or pass flags through a name.
func validateProofIdentity(lang ProofLanguage, rel, test string) error {
	base := filepath.Base(rel)
	lowerBase := strings.ToLower(base)
	slashRel := filepath.ToSlash(rel)
	switch lang {
	case ProofLangGo:
		if !strings.HasSuffix(base, "_test.go") {
			return fmt.Errorf("proof file %q is not a _test.go file", rel)
		}
		if !testPattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid top-level Go test name", test)
		}
	case ProofLangPython:
		if !strings.HasPrefix(lowerBase, "test_") && !strings.HasSuffix(lowerBase, "_test.py") {
			return fmt.Errorf("proof file %q is not a Python test file (name it test_*.py or *_test.py)", rel)
		}
		if !pythonTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid Python test function name (use test_name or Class::test_name)", test)
		}
	case ProofLangJavaScript, ProofLangTypeScript:
		if !jsTestFileName(lowerBase) {
			return fmt.Errorf("proof file %q is not a JavaScript/TypeScript test file (use *.test.js, *.spec.ts, etc.)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangRuby:
		if strings.HasSuffix(lowerBase, "_spec.rb") {
			if err := validateTestTitle(test); err != nil {
				return err
			}
		} else if strings.HasSuffix(lowerBase, "_test.rb") {
			if !minitestNamePattern.MatchString(test) {
				return fmt.Errorf("proof test name %q is not a valid Minitest method name (test_*)", test)
			}
		} else {
			return fmt.Errorf("proof file %q is not a Ruby test file (name it *_test.rb or *_spec.rb)", rel)
		}
	case ProofLangPHP:
		if !strings.HasSuffix(base, "Test.php") {
			return fmt.Errorf("proof file %q is not a PHPUnit test file (name it *Test.php)", rel)
		}
		if !phpTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid PHPUnit method name", test)
		}
	case ProofLangJava, ProofLangKotlin:
		ext := ".java"
		if lang == ProofLangKotlin {
			ext = ".kt"
		}
		if !strings.HasSuffix(base, ext) || !(strings.HasSuffix(base, "Test"+ext) || strings.HasSuffix(base, "Tests"+ext)) {
			return fmt.Errorf("proof file %q is not a %s test file (name it *Test%s or *Tests%s)", rel, lang, ext, ext)
		}
		if !jvmTestNamePattern.MatchString(test) || strings.HasSuffix(test, "#") || strings.HasSuffix(test, ".") {
			return fmt.Errorf("proof test name %q is not a valid %s test method name (use method or Class#method)", test, lang)
		}
	case ProofLangRust:
		if !strings.HasSuffix(lowerBase, ".rs") {
			return fmt.Errorf("proof file %q is not a Rust source file", rel)
		}
		parts := strings.Split(strings.TrimPrefix(slashRel, "./"), "/")
		if len(parts) != 2 || parts[0] != "tests" {
			return fmt.Errorf("Rust proof tests must be Cargo integration tests directly under tests/ (got %q)", rel)
		}
		if !rustTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid Rust test function name", test)
		}
	case ProofLangCSharp:
		if !strings.HasSuffix(lowerBase, ".cs") || !(strings.HasSuffix(base, "Test.cs") || strings.HasSuffix(base, "Tests.cs")) {
			return fmt.Errorf("proof file %q is not a C# test file (name it *Test.cs or *Tests.cs)", rel)
		}
		if !csharpTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid C# test method name (use method or Class.method)", test)
		}
	case ProofLangSwift:
		if !strings.HasSuffix(lowerBase, ".swift") || !(strings.HasSuffix(base, "Test.swift") || strings.HasSuffix(base, "Tests.swift")) {
			return fmt.Errorf("proof file %q is not a Swift test file (name it *Test.swift or *Tests.swift)", rel)
		}
		if !swiftTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid Swift test method name (use method, Class.method or Class/method)", test)
		}
	case ProofLangDart:
		if !strings.HasSuffix(lowerBase, "_test.dart") {
			return fmt.Errorf("proof file %q is not a Dart test file (name it *_test.dart)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangElixir:
		if !strings.HasSuffix(lowerBase, "_test.exs") {
			return fmt.Errorf("proof file %q is not an Elixir test file (name it *_test.exs)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangZig:
		if !strings.HasSuffix(lowerBase, "_test.zig") && !strings.HasSuffix(base, "Test.zig") {
			return fmt.Errorf("proof file %q is not a Zig test file (name it *_test.zig or *Test.zig)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangSolidity:
		if !(strings.HasSuffix(base, "Test.sol") || strings.HasSuffix(base, "Tests.sol") || strings.HasSuffix(lowerBase, ".t.sol")) {
			return fmt.Errorf("proof file %q is not a Solidity test file (name it *Test.sol or *.t.sol)", rel)
		}
		if !solidityTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid Solidity test function name (use function or Contract::function)", test)
		}
	case ProofLangLua:
		if !strings.HasSuffix(lowerBase, "_spec.lua") && !strings.HasSuffix(lowerBase, "_test.lua") {
			return fmt.Errorf("proof file %q is not a Lua test file (name it *_spec.lua or *_test.lua)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangBash:
		if !strings.HasSuffix(lowerBase, ".bats") {
			return fmt.Errorf("proof file %q is not a bats test file (name it *.bats)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangC:
		if !strings.HasSuffix(lowerBase, ".c") || !(strings.HasSuffix(lowerBase, "_test.c") || strings.HasSuffix(base, "Test.c") || strings.HasSuffix(base, "Tests.c")) {
			return fmt.Errorf("proof file %q is not a C test file (name it *_test.c, *Test.c or *Tests.c)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangCpp:
		if !isCppTestFileName(base, lowerBase) {
			return fmt.Errorf("proof file %q is not a C++ test file (name it *_test.cpp, *Test.cpp or *.cc/.cxx variants)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangScala:
		if !strings.HasSuffix(lowerBase, ".scala") || !(strings.HasSuffix(base, "Test.scala") || strings.HasSuffix(base, "Tests.scala") || strings.HasSuffix(base, "Spec.scala")) {
			return fmt.Errorf("proof file %q is not a Scala test file (name it *Test.scala, *Tests.scala or *Spec.scala)", rel)
		}
		if !swiftTestNamePattern.MatchString(test) && validateTestTitle(test) != nil {
			return fmt.Errorf("proof test name %q is not a valid Scala test name", test)
		}
	case ProofLangGroovy:
		if !strings.HasSuffix(lowerBase, ".groovy") || !(strings.HasSuffix(base, "Test.groovy") || strings.HasSuffix(base, "Tests.groovy") || strings.HasSuffix(base, "Spec.groovy")) {
			return fmt.Errorf("proof file %q is not a Groovy test file (name it *Test.groovy, *Tests.groovy or *Spec.groovy)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangFSharp:
		if !strings.HasSuffix(lowerBase, ".fs") || !(strings.HasSuffix(base, "Test.fs") || strings.HasSuffix(base, "Tests.fs")) {
			return fmt.Errorf("proof file %q is not an F# test file (name it *Test.fs or *Tests.fs)", rel)
		}
		if !dotnetTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid F# test method name (use method or Namespace.Class.method)", test)
		}
	case ProofLangVisualBasic:
		if !strings.HasSuffix(lowerBase, ".vb") || !(strings.HasSuffix(lowerBase, "test.vb") || strings.HasSuffix(lowerBase, "tests.vb")) {
			return fmt.Errorf("proof file %q is not a Visual Basic test file (name it *Test.vb or *Tests.vb)", rel)
		}
		if !dotnetTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid Visual Basic test method name (use method or Namespace.Class.method)", test)
		}
	case ProofLangPerl:
		if !strings.HasSuffix(lowerBase, ".t") {
			return fmt.Errorf("proof file %q is not a Perl test file (name it *_test.t or *.t)", rel)
		}
		if perlTestNamePattern.MatchString(test) {
			break
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangR:
		if !strings.HasSuffix(lowerBase, ".r") || !(strings.HasPrefix(lowerBase, "test-") || strings.HasPrefix(lowerBase, "test_")) {
			return fmt.Errorf("proof file %q is not an R testthat file (name it test-*.R or test_*.R)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangJulia:
		if !strings.HasSuffix(lowerBase, ".jl") || !(strings.HasPrefix(lowerBase, "test_") || strings.HasSuffix(lowerBase, "_test.jl")) {
			return fmt.Errorf("proof file %q is not a Julia test file (name it test_*.jl or *_test.jl)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangPowerShell:
		if !strings.HasSuffix(lowerBase, ".ps1") || !(strings.HasSuffix(lowerBase, ".tests.ps1") || strings.HasSuffix(lowerBase, "test.ps1") || strings.HasSuffix(lowerBase, "tests.ps1")) {
			return fmt.Errorf("proof file %q is not a Pester test file (name it *.Tests.ps1)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangErlang:
		if !strings.HasSuffix(lowerBase, ".erl") || !(strings.HasSuffix(lowerBase, "_tests.erl") || strings.HasSuffix(lowerBase, "_test.erl")) {
			return fmt.Errorf("proof file %q is not an Erlang EUnit test file (name it *_tests.erl)", rel)
		}
		if !erlangTestNamePattern.MatchString(test) || !(strings.HasSuffix(test, "_test") || strings.Contains(test, "_test_")) {
			return fmt.Errorf("proof test name %q is not a valid EUnit test function (end in _test or contain _test_)", test)
		}
	case ProofLangClojure:
		if !strings.HasSuffix(lowerBase, ".clj") && !strings.HasSuffix(lowerBase, ".cljc") {
			return fmt.Errorf("proof file %q is not a Clojure test file (name it *_test.clj or *_test.cljc)", rel)
		}
		if !strings.HasSuffix(lowerBase, "_test.clj") && !strings.HasSuffix(lowerBase, "_test.cljc") {
			return fmt.Errorf("proof file %q is not a Clojure test file (name it *_test.clj or *_test.cljc)", rel)
		}
		if !clojureTestNamePattern.MatchString(test) {
			return fmt.Errorf("proof test name %q is not a valid Clojure deftest name (use a symbol, optionally namespace/name)", test)
		}
	case ProofLangNim:
		if !strings.HasSuffix(lowerBase, ".nim") || !(strings.HasPrefix(lowerBase, "test_") || strings.HasSuffix(lowerBase, "_test.nim")) {
			return fmt.Errorf("proof file %q is not a Nim test file (name it test_*.nim or *_test.nim)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangCrystal:
		if !strings.HasSuffix(lowerBase, "_spec.cr") {
			return fmt.Errorf("proof file %q is not a Crystal spec file (name it *_spec.cr)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangHaskell:
		if !strings.HasSuffix(lowerBase, ".hs") || !(strings.HasSuffix(base, "Spec.hs") || strings.HasSuffix(base, "Test.hs") || strings.HasSuffix(base, "Tests.hs")) {
			return fmt.Errorf("proof file %q is not a Haskell test file (name it *Spec.hs, *Test.hs or *Tests.hs)", rel)
		}
		if err := validateTestTitle(test); err != nil {
			return err
		}
	case ProofLangHTML, ProofLangCSS:
		return fmt.Errorf("proof file %q is %s markup/style, which has no test runner of its own; prove HTML/CSS findings with a browser or DOM test in JavaScript/TypeScript (Playwright *.spec.ts, Cypress *.cy.ts, or Vitest/Jest/jsdom *.test.ts/*.test.js) and point proof.file at that test file", rel, lang)
	default:
		return fmt.Errorf("no proof runner supports %q; supported languages: %s", lang, SupportedProofLanguages())
	}
	return nil
}

func isCppTestFileName(base, lowerBase string) bool {
	for _, ext := range []string{".cpp", ".cc", ".cxx"} {
		if !strings.HasSuffix(lowerBase, ext) {
			continue
		}
		stem := strings.TrimSuffix(base, ext)
		if strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") {
			return true
		}
	}
	return false
}

func jsTestFileName(lowerBase string) bool {
	for _, marker := range []string{".test.", ".spec.", ".cy.", "_test.", "_spec."} {
		if i := strings.Index(lowerBase, marker); i > 0 {
			ext := lowerBase[i+len(marker)-1:]
			switch ext {
			case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
				return true
			}
		}
	}
	return false
}

func validateTestTitle(test string) error {
	if strings.TrimSpace(test) == "" || len(test) > 200 {
		return fmt.Errorf("proof test name must be a non-empty title of at most 200 characters")
	}
	for _, r := range test {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("proof test name contains control characters")
		}
	}
	return nil
}

// checkLanguageProofStatic validates the proof source statically before it is
// ever executed: the named test must be declared and must not fail
// unconditionally, which would demonstrate nothing.
func checkLanguageProofStatic(lang ProofLanguage, content, test string) error {
	switch lang {
	case ProofLangPython:
		return checkPythonProof(content, test)
	case ProofLangJavaScript, ProofLangTypeScript:
		return checkJSProof(content, test)
	case ProofLangRuby:
		return checkRubyProof(content, test)
	case ProofLangPHP:
		return checkPHPProof(content, test)
	case ProofLangJava, ProofLangKotlin:
		return checkJVMProof(content, test, lang)
	case ProofLangRust:
		return checkRustProof(content, test)
	case ProofLangCSharp:
		return checkCSharpProof(content, test)
	case ProofLangSwift:
		return checkSwiftProof(content, test)
	case ProofLangDart:
		return checkDartProof(content, test)
	case ProofLangElixir:
		return checkElixirProof(content, test)
	case ProofLangZig:
		return checkZigProof(content, test)
	case ProofLangSolidity:
		return checkSolidityProof(content, test)
	case ProofLangLua:
		return checkLuaProof(content, test)
	case ProofLangBash:
		return checkBashProof(content, test)
	case ProofLangC, ProofLangCpp:
		return checkCFamilyProof(content, test, lang)
	case ProofLangScala:
		return checkScalaProof(content, test)
	case ProofLangGroovy:
		return checkGroovyProof(content, test)
	case ProofLangFSharp:
		return checkFSharpProof(content, test)
	case ProofLangVisualBasic:
		return checkVisualBasicProof(content, test)
	case ProofLangPerl:
		return checkPerlProof(content, test)
	case ProofLangR:
		return checkRProof(content, test)
	case ProofLangJulia:
		return checkJuliaProof(content, test)
	case ProofLangPowerShell:
		return checkPowerShellProof(content, test)
	case ProofLangErlang:
		return checkErlangProof(content, test)
	case ProofLangClojure:
		return checkClojureProof(content, test)
	case ProofLangNim:
		return checkNimProof(content, test)
	case ProofLangCrystal:
		return checkCrystalProof(content, test)
	case ProofLangHaskell:
		return checkHaskellProof(content, test)
	default:
		return nil
	}
}

func shortProofTestName(test string) string {
	if i := strings.LastIndex(test, "::"); i >= 0 {
		test = test[i+2:]
	}
	if i := strings.LastIndex(test, "."); i >= 0 {
		test = test[i+1:]
	}
	if i := strings.LastIndex(test, "#"); i >= 0 {
		test = test[i+1:]
	}
	if i := strings.LastIndex(test, "/"); i >= 0 {
		test = test[i+1:]
	}
	return test
}

func checkPythonProof(content, test string) error {
	name := shortProofTestName(test)
	def := regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+` + regexp.QuoteMeta(name) + `\s*\(`)
	loc := def.FindStringIndex(content)
	if loc == nil {
		return fmt.Errorf("proof file does not declare def %s(...)", name)
	}
	if pyUnconditionalFailure(content, loc[0]) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", name)
	}
	return nil
}

var pyFailStatement = regexp.MustCompile(`^(?:assert\s+False\b|raise\s+AssertionError\b|(?:pytest\.)?fail\s*\(|self\.fail\s*\()`)

func pyUnconditionalFailure(content string, defOffset int) bool {
	lineStart := strings.LastIndex(content[:defOffset], "\n") + 1
	defIndent := leadingIndent(content[lineStart:defOffset])
	lines := strings.Split(content[defOffset:], "\n")
	baseIndent := -1
	for i := 1; i < len(lines); i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingIndent(raw)
		if indent <= defIndent {
			break
		}
		if baseIndent < 0 {
			baseIndent = indent
		}
		if indent == baseIndent && pyFailStatement.MatchString(trimmed) {
			return true
		}
	}
	return false
}

func leadingIndent(line string) int {
	n := 0
	for _, r := range line {
		if r == ' ' || r == '\t' {
			n++
			continue
		}
		break
	}
	return n
}

func checkJSProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	const jsQuote = `['"\x60]`
	decl := regexp.MustCompile(`(?m)\b(?:test|it)(?:\.(?:only|concurrent|todo|skip|each\s*\([^)]*\)))?\s*\(\s*` + jsQuote + quoted + jsQuote + `\s*,`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test or it with title %q", test)
	}
	unconditional := regexp.MustCompile(`(?s)\b(?:test|it)\s*\(\s*` + jsQuote + quoted + jsQuote + `\s*,\s*(?:async\s*)?\([^)]*\)\s*=>\s*\{\s*(?:throw\s+new\s+Error\b|assert(?:\.\w+)?\s*\(\s*false\b|fail\s*\(|expect\s*\(\s*(?:true|false)\s*\)\.toBe\s*\(\s*(?:false|true)\s*\))`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkRubyProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	// The caller chose the naming convention from the file suffix.
	if regexp.MustCompile(`(?m)\b(?:it|example|scenario)\s+(['"])` + quoted + `['"]\s*(?:do|\{)`).MatchString(content) {
		return nil
	}
	def := regexp.MustCompile(`(?m)^\s*def\s+` + quoted + `\s*(?:\(|$)`)
	loc := def.FindStringIndex(content)
	if loc == nil {
		return fmt.Errorf("proof file does not declare def %s (Minitest) or it %q (RSpec)", test, test)
	}
	rest := content[loc[1]:]
	lines := strings.Split(rest, "\n")
	for i := 1; i < len(lines) && i <= 3; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "flunk") || strings.HasPrefix(trimmed, "raise ") || trimmed == "raise" ||
			strings.HasPrefix(trimmed, "fail ") || strings.HasPrefix(trimmed, "assert false") {
			return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
		}
		break
	}
	return nil
}

func checkPHPProof(content, test string) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	decl := regexp.MustCompile(`(?m)^\s*(?:(?:public|protected|private)\s+)?(?:static\s+)?function\s+` + quoted + `\s*\(`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare function %s()", method)
	}
	unconditional := regexp.MustCompile(`(?s)function\s+` + quoted + `\s*\([^)]*\)\s*(?::\s*[^{]+)?\{\s*(?:\$this->fail\s*\(|fail\s*\(|throw\s+new\s+|\$this->assert(?:True|False)\s*\(\s*(?:false|true)\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

func checkJVMProof(content, test string, lang ProofLanguage) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	var decl *regexp.Regexp
	if lang == ProofLangKotlin {
		decl = regexp.MustCompile(`(?m)^\s*(?:(?:public|protected|private|internal|override|open|suspend)\s+)*fun\s+(?:<[^>]+>\s*)?` + quoted + `\s*\(`)
	} else {
		decl = regexp.MustCompile(`(?m)^\s*(?:(?:public|protected|private|static|final|synchronized)\s+)*(?:void|[A-Za-z_$][A-Za-z0-9_$<>\[\], .?]*)\s+` + quoted + `\s*\(`)
	}
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test method %s(...)", method)
	}
	unconditional := regexp.MustCompile(`(?s)` + quoted + `\s*\([^)]*\)\s*(?::\s*[^{]+)?\{\s*(?:fail\s*\(|Assert\.fail\s*\(|Assertions\.fail\s*\(|throw\s+new\s+|assert(?:True|False)\s*\(\s*(?:false|true)\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

func checkRustProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?s)#\[\s*(?:tokio::)?test\b[^\]]*\]\s*(?:#\[[^\]]*\]\s*)*(?:pub\s+)?(?:async\s+)?fn\s+` + quoted + `\s*\(`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare fn %s() with #[test]", test)
	}
	unconditional := regexp.MustCompile(`(?s)fn\s+` + quoted + `\s*\([^)]*\)\s*(?:->\s*[^{]+)?\{\s*(?:panic!\s*\(|assert!\s*\(\s*false\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkCSharpProof(content, test string) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	decl := regexp.MustCompile(`(?m)^\s*(?:(?:public|private|protected|internal|static|async|sealed|override|virtual)\s+)*(?:void|Task(?:<[^>]+>)?)\s+` + quoted + `\s*\(`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test method %s(...)", method)
	}
	unconditional := regexp.MustCompile(`(?s)` + quoted + `\s*\([^)]*\)\s*\{\s*(?:Assert\.Fail\s*\(|throw\s+new\s+|Assert\.(?:True|False)\s*\(\s*(?:false|true)\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

// buildProofCommands returns the ordered candidate commands for running one
// non-Go proof. A later candidate is tried only when an earlier one cannot
// run at all (missing toolchain or module), never when it reports a test
// failure.
func buildProofCommands(lang ProofLanguage, root, abs, test string) ([]CommandSpec, error) {
	switch lang {
	case ProofLangPython:
		return buildPythonProofCommands(root, abs, test)
	case ProofLangJavaScript, ProofLangTypeScript:
		return buildJSProofCommands(lang, root, abs, test)
	case ProofLangRuby:
		return buildRubyProofCommands(root, abs, test)
	case ProofLangPHP:
		return buildPHPProofCommands(root, abs, test)
	case ProofLangJava, ProofLangKotlin:
		return buildJVMProofCommands(lang, root, abs, test)
	case ProofLangRust:
		return buildRustProofCommands(root, abs, test)
	case ProofLangCSharp:
		return buildCSharpProofCommands(root, abs, test)
	case ProofLangSwift:
		return buildSwiftProofCommands(root, abs, test)
	case ProofLangDart:
		return buildDartProofCommands(root, abs, test)
	case ProofLangElixir:
		return buildElixirProofCommands(root, abs, test)
	case ProofLangZig:
		return buildZigProofCommands(root, abs, test)
	case ProofLangSolidity:
		return buildSolidityProofCommands(root, abs, test)
	case ProofLangLua:
		return buildLuaProofCommands(root, abs, test)
	case ProofLangBash:
		return buildBashProofCommands(root, abs, test)
	case ProofLangC, ProofLangCpp:
		return buildCFamilyProofCommands(lang, root, abs, test)
	case ProofLangScala:
		return buildScalaProofCommands(root, abs, test)
	case ProofLangGroovy:
		return buildGroovyProofCommands(root, abs, test)
	case ProofLangFSharp, ProofLangVisualBasic:
		return buildDotnetLanguageProofCommands(lang, root, abs, test)
	case ProofLangPerl:
		return buildPerlProofCommands(root, abs, test)
	case ProofLangR:
		return buildRProofCommands(root, abs, test)
	case ProofLangJulia:
		return buildJuliaProofCommands(root, abs, test)
	case ProofLangPowerShell:
		return buildPowerShellProofCommands(root, abs, test)
	case ProofLangErlang:
		return buildErlangProofCommands(root, abs, test)
	case ProofLangClojure:
		return buildClojureProofCommands(root, abs, test)
	case ProofLangNim:
		return buildNimProofCommands(root, abs, test)
	case ProofLangCrystal:
		return buildCrystalProofCommands(root, abs, test)
	case ProofLangHaskell:
		return buildHaskellProofCommands(root, abs, test)
	default:
		return nil, fmt.Errorf("no proof runner supports %q", lang)
	}
}

func relToRoot(root, abs string) string {
	if realRoot, err := filepath.EvalSymlinks(root); err == nil {
		root = realRoot
	}
	if realAbs, err := filepath.EvalSymlinks(abs); err == nil {
		abs = realAbs
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(rel)
}

func existingFile(path string) string {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return path
	}
	return ""
}

func firstExisting(root string, names ...string) string {
	for _, name := range names {
		if p := existingFile(filepath.Join(root, filepath.FromSlash(name))); p != "" {
			return p
		}
	}
	return ""
}

func fileContains(path, needle string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), needle)
}

func packageJSONMentions(root, name string) bool {
	return fileContains(filepath.Join(root, "package.json"), `"`+name+`"`)
}

func pythonProjectUsesPytest(root string) bool {
	return firstExisting(root, "pytest.ini", "tox.ini", "conftest.py") != "" || projectHasAnyText(root, "pytest")
}

func projectHasAnyText(root string, needles ...string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.ToLower(entry.Name())
		if !strings.HasSuffix(name, ".toml") && !strings.HasSuffix(name, ".ini") && !strings.HasSuffix(name, ".cfg") &&
			!strings.HasSuffix(name, ".txt") && name != "conftest.py" && name != "setup.py" && name != "package.json" {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(root, entry.Name()))
		if readErr != nil {
			continue
		}
		text := string(data)
		for _, needle := range needles {
			if strings.Contains(text, needle) {
				return true
			}
		}
	}
	return false
}

const pythonProofBootstrap = `import asyncio, importlib.util, inspect, os, sys
path, name = sys.argv[1], sys.argv[2]
sys.path.insert(0, os.path.dirname(path))
sys.path.insert(0, os.getcwd())
spec = importlib.util.spec_from_file_location("securityproof", path)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)
fn = getattr(mod, name, None)
if fn is None or not callable(fn):
    print("Security proof test %s was not found in %s" % (name, path), file=sys.stderr)
    sys.exit(3)
result = fn()
if inspect.isawaitable(result):
    asyncio.run(result)
`

func pythonExecutable(root string) string {
	for _, rel := range []string{
		".venv/Scripts/python.exe", ".venv/bin/python",
		"venv/Scripts/python.exe", "venv/bin/python",
		"env/Scripts/python.exe", "env/bin/python",
	} {
		if p := existingFile(filepath.Join(root, filepath.FromSlash(rel))); p != "" {
			return p
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("python"); err == nil {
			return "python"
		}
		if _, err := exec.LookPath("py"); err == nil {
			return "py"
		}
		return "python"
	}
	if _, err := exec.LookPath("python3"); err == nil {
		return "python3"
	}
	return "python"
}

func pythonUsesPytest(content string) bool {
	return regexp.MustCompile(`(?m)(?:^|\s)(?:import\s+pytest\b|from\s+pytest\b|@pytest\.|pytest\.)`).MatchString(content)
}

func pythonUsesUnittest(content string) bool {
	return strings.Contains(content, "unittest")
}

func normalizePytestName(test string) string {
	if strings.Contains(test, "::") {
		return test
	}
	return strings.Replace(test, ".", "::", 1)
}

func buildPythonProofCommands(root, abs, test string) ([]CommandSpec, error) {
	contentBytes, _ := os.ReadFile(abs)
	content := string(contentBytes)
	py := pythonExecutable(root)
	rel := relToRoot(root, abs)
	env := []string{"PYTHONDONTWRITEBYTECODE=1"}
	plain := !strings.Contains(test, "::") && !strings.Contains(test, ".")
	short := shortProofTestName(test)
	var specs []CommandSpec

	pytestSpec := CommandSpec{
		Dir: root, Path: py, Env: env,
		Args: []string{"-m", "pytest", "-q", "-p", "no:cacheprovider", rel + "::" + normalizePytestName(test)},
	}
	unittestSpec := CommandSpec{
		Dir: root, Path: py, Env: env,
		Args: []string{"-m", "unittest", "discover", "-s", filepath.ToSlash(filepath.Dir(rel)), "-p", filepath.Base(rel), "-k", short},
	}
	bootstrapSpec := CommandSpec{
		Dir: root, Path: py, Env: env,
		Args: []string{"-c", pythonProofBootstrap, abs, short},
	}

	switch {
	case plain && (pythonUsesPytest(content) || pythonProjectUsesPytest(root)):
		specs = append(specs, pytestSpec, bootstrapSpec)
	case plain:
		specs = append(specs, bootstrapSpec)
	case pythonUsesUnittest(content):
		specs = append(specs, unittestSpec)
		if pythonUsesPytest(content) {
			specs = append(specs, pytestSpec)
		}
	default:
		specs = append(specs, pytestSpec)
	}
	return specs, nil
}

func buildJSProofCommands(lang ProofLanguage, root, abs, test string) ([]CommandSpec, error) {
	contentBytes, _ := os.ReadFile(abs)
	content := string(contentBytes)
	rel := relToRoot(root, abs)
	pattern := regexp.QuoteMeta(test)
	env := []string{"NO_COLOR=1", "CI=1"}
	vitest := firstExisting(root, "node_modules/vitest/vitest.mjs")
	jest := firstExisting(root, "node_modules/jest/bin/jest.js")
	tsx := firstExisting(root, "node_modules/tsx/dist/cli.mjs")
	playwright := firstExisting(root, "node_modules/@playwright/test/cli.js", "node_modules/playwright/cli.js")
	cypress := firstExisting(root, "node_modules/cypress/bin/cypress")
	viteConfig := firstExisting(root, "vitest.config.ts", "vitest.config.js", "vitest.config.mjs", "vitest.config.mts")
	jestConfig := firstExisting(root, "jest.config.js", "jest.config.cjs", "jest.config.mjs", "jest.config.ts")
	playwrightConfig := firstExisting(root, "playwright.config.ts", "playwright.config.js", "playwright.config.mjs", "playwright.config.cjs")
	cypressConfig := firstExisting(root, "cypress.config.ts", "cypress.config.js", "cypress.config.cjs", "cypress.config.mjs")
	usesVitest := strings.Contains(content, "vitest")
	usesJest := strings.Contains(content, "@jest/globals") || strings.Contains(content, "jest.")
	usesNodeTest := strings.Contains(content, "node:test")
	usesPlaywright := strings.Contains(content, "@playwright/test") || strings.Contains(content, "playwright/test")
	lowerBase := strings.ToLower(filepath.Base(abs))
	usesCypress := strings.Contains(lowerBase, ".cy.") ||
		strings.Contains(content, "from 'cypress'") || strings.Contains(content, `from "cypress"`) ||
		strings.Contains(content, "require('cypress')") || strings.Contains(content, `require("cypress")`) ||
		(cypressConfig != "" && strings.Contains(content, "cy."))

	var specs []CommandSpec
	addPlaywright := func() error {
		if playwright == "" {
			return fmt.Errorf("the proof uses Playwright but @playwright/test is not installed; install project dependencies first")
		}
		specs = append(specs, CommandSpec{
			Dir: root, Path: "node", Env: env,
			Args: []string{playwright, "test", rel, "--grep", pattern, "--reporter=line", "--workers=1"},
		})
		return nil
	}
	addCypress := func() error {
		if cypress == "" {
			return fmt.Errorf("the proof uses Cypress but node_modules/cypress is not installed; install project dependencies first")
		}
		specs = append(specs, CommandSpec{
			Dir: root, Path: "node", Env: env,
			Args: []string{cypress, "run", "--spec", rel, "--config", "video=false"},
		})
		return nil
	}
	addVitest := func() error {
		if vitest == "" {
			return fmt.Errorf("the proof imports vitest but node_modules/vitest is not installed; install project dependencies first")
		}
		specs = append(specs, CommandSpec{
			Dir: root, Path: "node", Env: env,
			Args: []string{vitest, "run", rel, "-t", pattern, "--reporter=verbose", "--no-color"},
		})
		return nil
	}
	addJest := func() error {
		if jest == "" {
			return fmt.Errorf("the proof imports Jest but node_modules/jest is not installed; install project dependencies first")
		}
		specs = append(specs, CommandSpec{
			Dir: root, Path: "node", Env: env,
			Args: []string{jest, "--runTestsByPath", abs, "--runInBand", "--no-cache", "--testNamePattern", pattern, "--colors=false"},
		})
		return nil
	}
	addNodeTest := func() {
		if lang == ProofLangTypeScript {
			if tsx != "" {
				specs = append(specs, CommandSpec{
					Dir: root, Path: "node", Env: env,
					Args: []string{"--import", tsx, "--test", "--test-name-pattern", pattern, rel},
				})
			}
			specs = append(specs, CommandSpec{
				Dir: root, Path: "node", Env: env,
				Args: []string{"--experimental-strip-types", "--test", "--test-name-pattern", pattern, rel},
			})
			return
		}
		specs = append(specs, CommandSpec{
			Dir: root, Path: "node", Env: env,
			Args: []string{"--test", "--test-name-pattern", pattern, rel},
		})
	}

	switch {
	case usesPlaywright:
		if err := addPlaywright(); err != nil {
			return nil, err
		}
	case usesCypress:
		if err := addCypress(); err != nil {
			return nil, err
		}
	case usesVitest:
		if err := addVitest(); err != nil {
			return nil, err
		}
	case usesJest:
		if err := addJest(); err != nil {
			return nil, err
		}
	case usesNodeTest:
		addNodeTest()
	case playwright != "" && playwrightConfig != "" && !usesVitest && !usesJest && !usesNodeTest &&
		(strings.Contains(content, "page.") || strings.Contains(content, "{ page }")):
		if err := addPlaywright(); err != nil {
			return nil, err
		}
	case vitest != "" && (viteConfig != "" || packageJSONMentions(root, "vitest")):
		if err := addVitest(); err != nil {
			return nil, err
		}
	case jest != "" && (jestConfig != "" || packageJSONMentions(root, "jest")):
		if err := addJest(); err != nil {
			return nil, err
		}
	default:
		addNodeTest()
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no JavaScript/TypeScript test runner is available (use node:test, or install Vitest, Jest, Playwright or Cypress)")
	}
	return specs, nil
}

func buildRubyProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	env := []string{"NO_COLOR=1"}
	if strings.HasSuffix(strings.ToLower(abs), "_spec.rb") {
		return []CommandSpec{
			{Dir: root, Path: "rspec", Args: []string{rel, "-e", test, "--format", "documentation", "--no-color"}, Env: env},
			{Dir: root, Path: "bundle", Args: []string{"exec", "rspec", rel, "-e", test, "--format", "documentation", "--no-color"}, Env: env},
		}, nil
	}
	name := "/^" + regexp.QuoteMeta(test) + "$/"
	return []CommandSpec{
		{Dir: root, Path: "ruby", Args: []string{"-Ilib", "-Itest", rel, "--name", name}, Env: env},
	}, nil
}

func buildPHPProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	method := shortProofTestName(test)
	filter := "/::" + regexp.QuoteMeta(method) + "$/"
	args := []string{rel, "--filter", filter, "--colors=never"}
	if local := firstExisting(root, "vendor/phpunit/phpunit/phpunit"); local != "" {
		return []CommandSpec{{Dir: root, Path: "php", Args: append([]string{local}, args...), Env: []string{"NO_COLOR=1"}}}, nil
	}
	return []CommandSpec{{Dir: root, Path: "phpunit", Args: args, Env: []string{"NO_COLOR=1"}}}, nil
}

func splitJVMTestName(test, fileBase string) (class, method string) {
	class = strings.TrimSuffix(fileBase, filepath.Ext(fileBase))
	if i := strings.Index(test, "#"); i >= 0 {
		if i > 0 {
			class = test[:i]
		}
		return class, test[i+1:]
	}
	if i := strings.LastIndex(test, "."); i >= 0 {
		return test[:i], test[i+1:]
	}
	return class, test
}

func splitDotTestName(test string) (class, method string) {
	if i := strings.LastIndex(test, "."); i >= 0 {
		return test[:i], test[i+1:]
	}
	return "", test
}

func batchCommand(path string, args ...string) (string, []string) {
	lower := strings.ToLower(path)
	if runtime.GOOS == "windows" && (strings.HasSuffix(lower, ".bat") || strings.HasSuffix(lower, ".cmd")) {
		return "cmd.exe", append([]string{"/c", path}, args...)
	}
	return path, args
}

func mavenCommand(root string) (string, []string) {
	if runtime.GOOS == "windows" {
		if p := existingFile(filepath.Join(root, "mvnw.cmd")); p != "" {
			return batchCommand(p)
		}
	} else if p := existingFile(filepath.Join(root, "mvnw")); p != "" {
		return p, nil
	}
	return batchCommand("mvn")
}

func gradleCommand(root string) (string, []string) {
	if runtime.GOOS == "windows" {
		if p := existingFile(filepath.Join(root, "gradlew.bat")); p != "" {
			return batchCommand(p)
		}
	} else if p := existingFile(filepath.Join(root, "gradlew")); p != "" {
		return p, nil
	}
	return batchCommand("gradle")
}

func buildJVMProofCommands(lang ProofLanguage, root, abs, test string) ([]CommandSpec, error) {
	class, method := splitJVMTestName(test, filepath.Base(abs))
	var specs []CommandSpec
	if existingFile(filepath.Join(root, "pom.xml")) != "" {
		path, baseArgs := mavenCommand(root)
		args := append(append([]string{}, baseArgs...), "-q", "-Dtest="+class+"#"+method, "-DfailIfNoTests=true", "test")
		specs = append(specs, CommandSpec{Dir: root, Path: path, Args: args, Env: []string{"NO_COLOR=1"}})
	}
	if existingFile(filepath.Join(root, "build.gradle")) != "" || existingFile(filepath.Join(root, "build.gradle.kts")) != "" {
		path, baseArgs := gradleCommand(root)
		pattern := class + "." + method
		if !strings.Contains(class, ".") {
			pattern = "*." + pattern
		}
		args := append(append([]string{}, baseArgs...), "test", "--tests", pattern)
		specs = append(specs, CommandSpec{Dir: root, Path: path, Args: args, Env: []string{"NO_COLOR=1"}})
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no Maven (pom.xml) or Gradle (build.gradle) project found for the %s proof test", lang)
	}
	return specs, nil
}

func buildRustProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := strings.TrimPrefix(relToRoot(root, abs), "./")
	parts := strings.Split(rel, "/")
	if len(parts) != 2 || parts[0] != "tests" {
		return nil, fmt.Errorf("Rust proof tests must be Cargo integration tests directly under tests/ (got %q)", rel)
	}
	stem := strings.TrimSuffix(parts[1], filepath.Ext(parts[1]))
	return []CommandSpec{{
		Dir: root, Path: "cargo",
		Args: []string{"test", "--test", stem, test, "--", "--exact", "--nocapture"},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func hasDotnetProject(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if strings.HasSuffix(lower, ".sln") || strings.HasSuffix(lower, ".csproj") || strings.HasSuffix(lower, ".slnx") ||
			strings.HasSuffix(lower, ".fsproj") || strings.HasSuffix(lower, ".vbproj") {
			return true
		}
	}
	return false
}

func buildCSharpProofCommands(root, abs, test string) ([]CommandSpec, error) {
	if !hasDotnetProject(root) {
		return nil, fmt.Errorf("no .sln or .csproj found in the project root for the C# proof test")
	}
	class, method := splitDotTestName(test)
	filter := "FullyQualifiedName~" + method
	if class != "" {
		filter = "FullyQualifiedName~" + class + "." + method
	}
	return []CommandSpec{{
		Dir: root, Path: "dotnet",
		Args: []string{"test", "--nologo", "--filter", filter},
		Env:  []string{"NO_COLOR=1", "DOTNET_NOLOGO=1"},
	}}, nil
}

// classifyProofResult translates one command outcome into the verifier's
// outcome classes. Build/tool errors are checked before the marker so a
// compiler diagnostic that echoes a source line containing "[ID]" cannot be
// mistaken for a failing assertion.
func classifyProofResult(lang ProofLanguage, res CommandResult, marker string) (proofOutcome, string) {
	out := res.Output
	if res.TimedOut {
		return outcomeTimeout, "the proof run hit its timeout"
	}
	if toolMissingPattern.MatchString(out) {
		if toolMissingLanguage(lang, out) {
			return outcomeToolMissing, clip(strings.TrimSpace(out), 400)
		}
	}
	if langBuildErrorPattern(lang).MatchString(out) {
		return outcomeBuild, clip(strings.TrimSpace(out), 400)
	}
	if res.ExitCode == 0 {
		if proofMissingInOutput(lang, out) {
			return outcomeMissing, ""
		}
		if proofSkippedInOutput(lang, out) {
			return outcomeSkip, out
		}
		return outcomePass, ""
	}
	if lang == ProofLangPython && res.ExitCode == 5 {
		return outcomeMissing, ""
	}
	if lang == ProofLangR && res.ExitCode == 2 {
		return outcomeMissing, ""
	}
	if proofMissingInOutput(lang, out) {
		return outcomeMissing, ""
	}
	return outcomeFail, out
}

var toolMissingPattern = regexp.MustCompile(`(?i)(?:no module named ['"]?(?:pytest|unittest)|unknown option [^\n]*(?:strip-types|experimental)|bad option: [^\n]*|cannot find module ['"][^'"]*(?:vitest|jest|tsx)|is not recognized as an internal or external command|executable file not found|command not found)`)

func toolMissingLanguage(lang ProofLanguage, out string) bool {
	lower := strings.ToLower(out)
	if strings.Contains(lower, "unknown option") || strings.Contains(lower, "bad option") {
		return lang == ProofLangTypeScript || lang == ProofLangJavaScript
	}
	return true
}

func langBuildErrorPattern(lang ProofLanguage) *regexp.Regexp {
	switch lang {
	case ProofLangPython:
		return regexp.MustCompile(`(?i)(?:SyntaxError|IndentationError|TabError|ModuleNotFoundError|ImportError|NameError: name ['"]pytest['"])`)
	case ProofLangJavaScript, ProofLangTypeScript:
		return regexp.MustCompile(`(?i)(?:SyntaxError|error TS\d+|Cannot find module|ReferenceError: (?:test|it|expect) is not defined|cannot be found)`)
	case ProofLangRuby:
		return regexp.MustCompile(`(?i)(?:SyntaxError|LoadError|cannot load such file)`)
	case ProofLangPHP:
		return regexp.MustCompile(`(?i)(?:Parse error:|Fatal error:|Cannot declare class|Class ['"][^'"]+['"] not found)`)
	case ProofLangJava, ProofLangKotlin:
		return regexp.MustCompile(`(?i)(?:(?:^|\n)\s*\[ERROR\]\s+COMPILATION ERROR|error: |BUILD FAILURE|Compilation failed|Unresolved reference|error CS)`)
	case ProofLangRust:
		return regexp.MustCompile(`(?i)(?:error\[E\d+\]|could not compile|error: expected|error: cannot find)`)
	case ProofLangCSharp, ProofLangFSharp, ProofLangVisualBasic:
		return regexp.MustCompile(`(?i)(?:error (?:CS|FS|BC)\d+|Build FAILED|MSBUILD : error)`)
	case ProofLangSwift:
		return regexp.MustCompile(`(?m)[^\n]*\.swift:\d+:\d+:\s*(?:error|fatal error):|^error:\s*(?:could not|unable|failed|no such module|invalid|unexpected)`)
	case ProofLangDart:
		return regexp.MustCompile(`(?m)[^\n]*\.dart:\d+:\d+:\s*Error:|^Error:\s*(?:Failed to load|[Cc]ould not|[Nn]ot found)|^Failed to load ["']?`)
	case ProofLangElixir:
		return regexp.MustCompile(`(?m)\*\* \((?:CompileError|SyntaxError|TokenMissingError|MismatchedDelimiterError|Mix)\)|^== Compilation error`)
	case ProofLangZig:
		return regexp.MustCompile(`(?m)[^\n]*\.zig:\d+:\d+:\s*error:|^error:\s*(?:failed to|unable to|could not|no module|unknown|unrecognized|invalid|the following command failed)`)
	case ProofLangSolidity:
		return regexp.MustCompile(`(?im)(?:Compiler run failed|Error \(\d+\)|Compilation failed|Failed to compile|error\[[A-Za-z0-9]+\]|^Error: )`)
	case ProofLangLua:
		return regexp.MustCompile(`(?im)(?:^|\n)[^\n]*\.lua:\d+:\s*(?:syntax error|unexpected symbol|'.+' expected|near )|module ['"][^'"]+['"] not found|failed to load module`)
	case ProofLangBash:
		return regexp.MustCompile(`(?m)[^\n]*\.bats:\s*line\s+\d+:\s*(?:syntax error|unexpected)|^bash:\s*(?:line\s+\d+:\s*)?syntax error|^bats:\s+.*No such file`)
	case ProofLangC, ProofLangCpp:
		return regexp.MustCompile(`(?m)(?:^|\n)[^\n]*\.(?:c|cc|cpp|cxx|h|hpp):\d+:\d*:?\s*(?:fatal )?error:|^CMake Error|^ninja: build stopped|^make(?:\[\d+\])?: \*\*\*|undefined reference to|ld returned \d+ exit status|collect2: error|error LNK\d+|\.(?:c|cc|cpp|cxx|h|hpp)\(\d+\):\s*(?:fatal )?error [A-Z]+\d+:`)
	case ProofLangScala:
		return regexp.MustCompile(`(?m)\[error\]\s+\([^)]*\.scala:\d+\)|\[error\]\s+\S+\.scala:\d+:\s*error:|^\[error\]\s+Error compiling|error: not found: value|Compilation failed`)
	case ProofLangGroovy:
		return regexp.MustCompile(`(?m)(?:^|\n)[^\n]*\.groovy:\s*\d+:\s*syntax error|startup failed:|Compilation failed|unable to resolve class|MultipleCompilationErrorsException`)
	case ProofLangPerl:
		return regexp.MustCompile(`(?i)(?:^|\n)(?:syntax error at \S+ line \d+|can't locate \S+ in @inc|begin failed--compilation aborted|global symbol .* requires explicit package name|bareword .* not allowed)`)
	case ProofLangR:
		return regexp.MustCompile(`(?m)^Error(?:\s+in\s+|\s*:)|^Execution halted\b`)
	case ProofLangJulia:
		return regexp.MustCompile(`(?m)^ERROR: LoadError:|^ERROR:\s*(?:ParseError|SyntaxError|ArgumentError: Package .* not found|could not open file)|^ParseError:`)
	case ProofLangPowerShell:
		return regexp.MustCompile(`(?im)(?:ParserError|Missing closing ['"}\]\)]|Unexpected token|The string is missing the terminator|TerminatorExpectedAtEndOfString)`)
	case ProofLangErlang:
		return regexp.MustCompile(`(?m)[^\n]*\.erl:\d+:\s*(?:syntax error|illegal|undefined|redefinition|bad attribute|variable .* is unbound)|===> Compiling .* failed|\*\*\* ERROR(?: compiling|:)?`)
	case ProofLangClojure:
		return regexp.MustCompile(`(?i)(?:Syntax error (?:compiling|reading)|Unable to resolve symbol|Could not locate \S+|CompilerException|FileNotFoundException|ClassNotFoundException)`)
	case ProofLangNim:
		return regexp.MustCompile(`(?m)[^\n]*\.nim\(\d+,\s*\d+\)\s+(?:Error|SyntaxError):|^Error:\s*(?:cannot open file|execution of an external program failed|compilation)`)
	case ProofLangCrystal:
		return regexp.MustCompile(`(?m)^Error:\s+|^Syntax error in .*\.cr:\d+|^In .*\.cr:\d+:\d+\s*$`)
	case ProofLangHaskell:
		return regexp.MustCompile(`(?m)[^\n]*\.hs:\d+:\d+:\s*error:|^Error: cabal:|^Error: \[S-\d+\]|^Failed to build|Could not find module`)
	default:
		return regexp.MustCompile(`$^`)
	}
}

func proofMissingInOutput(lang ProofLanguage, out string) bool {
	lower := strings.ToLower(out)
	switch lang {
	case ProofLangPython:
		if strings.Contains(out, "was not found in") || strings.Contains(lower, "no tests ran") ||
			strings.Contains(lower, "collected 0 items") || strings.Contains(lower, "error: not found:") ||
			strings.Contains(out, "Ran 0 tests") {
			return true
		}
	case ProofLangJavaScript, ProofLangTypeScript:
		if strings.Contains(lower, "no tests found") || strings.Contains(lower, "no test files found") ||
			strings.Contains(lower, "no spec files were found") ||
			strings.Contains(lower, "tests:       0 total") || strings.Contains(lower, "tests 0 total") ||
			regexp.MustCompile(`(?m)^# tests 0\s*$`).MatchString(out) ||
			regexp.MustCompile(`(?m)^# pass 0\s*$`).MatchString(out) && !strings.Contains(out, "# fail 1") ||
			strings.Contains(lower, "0 total") || strings.Contains(lower, "no tests ran") {
			return true
		}
	case ProofLangRuby:
		if strings.Contains(lower, "0 runs, 0 assertions") || strings.Contains(lower, "0 examples, 0 failures") ||
			strings.Contains(lower, "no examples found") {
			return true
		}
	case ProofLangPHP:
		if strings.Contains(lower, "no tests executed") || strings.Contains(lower, "ok (0 tests") {
			return true
		}
	case ProofLangJava, ProofLangKotlin:
		if strings.Contains(lower, "no tests were executed") || strings.Contains(lower, "no tests found") ||
			strings.Contains(lower, "no test matches") || strings.Contains(lower, "no tests matching") {
			return true
		}
	case ProofLangRust:
		if strings.Contains(lower, "running 0 tests") || strings.Contains(lower, "0 passed; 0 failed") {
			return true
		}
	case ProofLangCSharp, ProofLangFSharp, ProofLangVisualBasic:
		if strings.Contains(lower, "no test matches") || strings.Contains(lower, "no test is available") ||
			strings.Contains(lower, "no tests found") {
			return true
		}
	case ProofLangSwift:
		if strings.Contains(lower, "no matching test cases were run") || strings.Contains(lower, "executed 0 tests") ||
			strings.Contains(lower, "no tests found") {
			return true
		}
	case ProofLangDart:
		if strings.Contains(lower, "no tests match") || strings.Contains(lower, "no tests ran") ||
			regexp.MustCompile(`\b0 tests ran\b`).MatchString(lower) {
			return true
		}
	case ProofLangElixir:
		if regexp.MustCompile(`(?m)^\s*0 tests?,`).MatchString(lower) || strings.Contains(lower, "there are no tests to run") {
			return true
		}
	case ProofLangZig:
		if regexp.MustCompile(`(?i)\ball 0 tests passed\b|\b0 passed; 0 failed\b`).MatchString(lower) ||
			strings.Contains(lower, "no tests found") || strings.Contains(lower, "no tests ran") {
			return true
		}
	case ProofLangSolidity:
		if strings.Contains(lower, "no tests match") ||
			regexp.MustCompile(`(?m)\bran 0 tests\b|\b0 tests passed\b`).MatchString(lower) {
			return true
		}
	case ProofLangLua:
		if strings.Contains(lower, "0 successes / 0 failures") || strings.Contains(lower, "no tests found") {
			return true
		}
	case ProofLangBash:
		if regexp.MustCompile(`(?m)^1\.\.0\s*$`).MatchString(out) || strings.Contains(lower, "no test files found") {
			return true
		}
	case ProofLangC, ProofLangCpp:
		if strings.Contains(lower, "no tests were found") || strings.Contains(lower, "no tests defined") ||
			strings.Contains(lower, "no matching test") || strings.Contains(lower, "no testfiles found") {
			return true
		}
	case ProofLangScala:
		if regexp.MustCompile(`\b0 tests? (?:ran|were run)\b`).MatchString(lower) ||
			strings.Contains(lower, "no tests to run") || strings.Contains(lower, "no tests were executed") ||
			strings.Contains(lower, "no tests found") || strings.Contains(lower, "ran 0 tests") {
			return true
		}
	case ProofLangGroovy:
		if strings.Contains(lower, "no tests found") || strings.Contains(lower, "0 tests completed") ||
			strings.Contains(lower, "no tests were executed") || strings.Contains(lower, "no test matches") {
			return true
		}
	case ProofLangPerl:
		if strings.Contains(lower, "no tests run") || strings.Contains(lower, "no subtests run") ||
			strings.Contains(lower, "result: notests") || strings.Contains(lower, "tests 0") {
			return true
		}
	case ProofLangR:
		if strings.Contains(lower, "no tests found") || strings.Contains(lower, "no test files found") {
			return true
		}
	case ProofLangJulia:
		if strings.Contains(lower, "no tests found") || strings.Contains(lower, "0 tests passed") {
			return true
		}
	case ProofLangPowerShell:
		if regexp.MustCompile(`(?im)Tests Passed:\s*0,\s*Failed:\s*0,\s*Skipped:\s*0`).MatchString(out) ||
			strings.Contains(lower, "no tests found") || strings.Contains(lower, "no test files were found") ||
			strings.Contains(lower, "no tests ran") {
			return true
		}
	case ProofLangErlang:
		if strings.Contains(lower, "there were no tests to run") || strings.Contains(lower, "0 tests passed") {
			return true
		}
	case ProofLangClojure:
		if strings.Contains(lower, "ran 0 tests") || strings.Contains(lower, "no tests to run") ||
			strings.Contains(lower, "no tests found") {
			return true
		}
	case ProofLangNim:
		if strings.Contains(lower, "0 tests") && strings.Contains(lower, "0 passed") {
			return true
		}
	case ProofLangCrystal:
		if strings.Contains(lower, "0 examples, 0 failures") || strings.Contains(lower, "no examples found") {
			return true
		}
	case ProofLangHaskell:
		if regexp.MustCompile(`(?m)\b0 examples, 0 failures\b|\b0 tests passed\b|\b0 tests, 0 failures\b`).MatchString(lower) ||
			strings.Contains(lower, "no tests to run") || strings.Contains(lower, "no tests found") {
			return true
		}
	}
	return false
}

func proofSkippedInOutput(lang ProofLanguage, out string) bool {
	lower := strings.ToLower(out)
	switch lang {
	case ProofLangPython:
		return regexp.MustCompile(`(?m)\b[1-9]\d*\s+skipped\b`).MatchString(lower)
	case ProofLangJavaScript, ProofLangTypeScript:
		return strings.Contains(out, "# SKIP") || regexp.MustCompile(`(?m)\b[1-9]\d*\s+skipped\b`).MatchString(lower) ||
			regexp.MustCompile(`(?m)todo\b`).MatchString(lower)
	case ProofLangRuby:
		return regexp.MustCompile(`(?m)\b[1-9]\d*\s+skips?\b`).MatchString(lower) || strings.Contains(lower, "pending")
	case ProofLangPHP:
		return regexp.MustCompile(`(?m)\bskipped:\s*[1-9]`).MatchString(lower)
	case ProofLangRust:
		return regexp.MustCompile(`(?m)test\s+\S+\s+\.\.\.\s+ignored`).MatchString(out)
	case ProofLangJava, ProofLangKotlin, ProofLangCSharp, ProofLangFSharp, ProofLangVisualBasic:
		return regexp.MustCompile(`(?im)\bskipped:\s*[1-9]`).MatchString(out) || regexp.MustCompile(`(?m)\b[1-9]\d*\s+skipped\b`).MatchString(lower)
	case ProofLangC, ProofLangCpp:
		return regexp.MustCompile(`(?i)\*\*\*Skipped|\b[1-9]\d*\s+tests?\s+skipped\b|\(\s*skipped\s*\)`).MatchString(out)
	case ProofLangScala:
		return regexp.MustCompile(`(?i)\b[1-9]\d*\s+(?:skipped|canceled)\b|\b[1-9]\d*\s+pending\b`).MatchString(out)
	case ProofLangPerl:
		return regexp.MustCompile(`(?im)#\s*skip\b`).MatchString(out)
	case ProofLangR:
		return regexp.MustCompile(`(?i)\bskip\s+[1-9]\d*|\b[1-9]\d*\s+skipped\b`).MatchString(out)
	case ProofLangGroovy, ProofLangErlang, ProofLangPowerShell, ProofLangClojure, ProofLangNim, ProofLangCrystal, ProofLangHaskell:
		return regexp.MustCompile(`(?i)\b[1-9]\d*\s+(?:tests?\s+)?(?:skipped|pending|excluded)\b|\bskipped:\s*[1-9]|\*skipped\*|\[SKIPPED\]`).MatchString(out)
	case ProofLangSwift:
		return regexp.MustCompile(`(?i)\([1-9]\d*\s+tests?\s+skipped\)`).MatchString(out)
	case ProofLangDart:
		return regexp.MustCompile(`(?m)\+\d+\s+~[1-9]\d*:`).MatchString(out) || regexp.MustCompile(`\b[1-9]\d*\s+skipped\b`).MatchString(lower)
	case ProofLangElixir:
		return regexp.MustCompile(`\b[1-9]\d*\s+(?:skipped|excluded)\b`).MatchString(lower)
	case ProofLangZig:
		return regexp.MustCompile(`\.\.\.\s*SKIP\b`).MatchString(out) || regexp.MustCompile(`\b[1-9]\d*\s+skipped\b`).MatchString(lower)
	case ProofLangSolidity:
		return strings.Contains(out, "[SKIP]") || regexp.MustCompile(`\b[1-9]\d*\s+skipped\b`).MatchString(lower)
	case ProofLangLua:
		return regexp.MustCompile(`\b[1-9]\d*\s+pending\b`).MatchString(lower)
	case ProofLangBash:
		return regexp.MustCompile(`(?im)#\s*skip\b`).MatchString(out)
	}
	return false
}
