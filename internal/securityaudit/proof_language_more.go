package securityaudit

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func checkCFamilyProof(content, test string, lang ProofLanguage) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	titleQuoted := regexp.QuoteMeta(test)
	funcDecl := regexp.MustCompile(`(?m)^[ \t]*(?:[\w:<>,*&~]+\s+)+` + quoted + `\s*\(`).MatchString(content)
	macroIdent := regexp.MustCompile(`\bTEST(?:_F|_P)?\s*\([^)\n]*\b` + quoted + `\s*\)`).MatchString(content)
	macroTitle := regexp.MustCompile(`\b(?:TEST_CASE|SCENARIO)\s*\(\s*"`+titleQuoted+`"`).MatchString(content) ||
		regexp.MustCompile(`\b(?:TEST_CASE|SCENARIO)\s*\(\s*"`+quoted+`"`).MatchString(content)
	if !funcDecl && !macroIdent && !macroTitle {
		return fmt.Errorf("proof file does not declare test function %s(...) or TEST/TEST_CASE for %q", method, test)
	}
	unconditional := regexp.MustCompile(`(?s)(?:` + quoted + `\s*\([^)]*\)\s*\{|TEST(?:_F|_P)?\s*\([^)]*\)\s*\{|TEST_CASE\s*\(\s*"` + titleQuoted + `"\s*\)\s*\{)\s*(?:assert\s*\(\s*(?:false|0)\s*\)|abort\s*\(|FAIL\s*\(|ASSERT_(?:TRUE|FALSE)\s*\(\s*(?:false|true)\s*\)|REQUIRE(?:_FALSE)?\s*\(\s*false\b|fail\s*\(|throw\b|return\s+[1-9]\b)`)
	mainFail := regexp.MustCompile(`(?s)\bint\s+main\s*\([^)]*\)\s*\{\s*(?:return\s+[1-9]\b|assert\s*\(\s*(?:false|0)\s*\)|abort\s*\(|FAIL\s*\(|fail\s*\()`)
	if unconditional.MatchString(content) || mainFail.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	_ = lang
	return nil
}

func checkScalaProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	method := shortProofTestName(test)
	quotedMethod := regexp.QuoteMeta(method)
	quotedDecl := regexp.MustCompile(`(?m)(?:\b(?:test|it)\s*\(\s*"` + quoted + `"\s*\)|"` + quoted + `"\s+in\b)`)
	methodDecl := regexp.MustCompile(`(?m)^[ \t]*(?:(?:override|final|private|protected|public)\s+)*def\s+` + quotedMethod + `\s*(?:\([^)]*\))?\s*(?::\s*[^=\n]+)?=`)
	if !quotedDecl.MatchString(content) && !methodDecl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test(%q), it(%q) or def %s", test, test, method)
	}
	unconditional := regexp.MustCompile(`(?s)(?:(?:\b(?:test|it)\s*\(\s*"` + quoted + `"\s*\)|"` + quoted + `"\s+in)\s*[^\n{]*\{\s*|def\s+` + quotedMethod + `\s*(?:\([^)]*\))?\s*(?::\s*[^=\n]+)?=\s*\{?\s*)(?:fail\s*\(|Assertions\.fail\s*\(|assert\s*\(\s*false\b|throw\s+new\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkGroovyProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	method := shortProofTestName(test)
	quotedMethod := regexp.QuoteMeta(method)
	quotedDecl := regexp.MustCompile(`(?m)\bdef\s+['"]` + quoted + `['"]\s*\(\s*\)\s*\{`)
	methodDecl := regexp.MustCompile(`(?m)^[ \t]*(?:(?:public|protected|private|static|final)\s+)*(?:def|void)\s+` + quotedMethod + `\s*\([^)]*\)\s*(?:throws[^\n{]*)?\{`)
	if !quotedDecl.MatchString(content) && !methodDecl.MatchString(content) {
		return fmt.Errorf("proof file does not declare def %q() { ... } or method %s()", test, method)
	}
	unconditional := regexp.MustCompile(`(?s)(?:\bdef\s+['"]` + quoted + `['"]\s*\(\s*\)\s*\{\s*|(?:def|void)\s+` + quotedMethod + `\s*\([^)]*\)\s*(?:throws[^\n{]*)?\{\s*)(?:throw\s+new\b|assert\s+false\b|fail\s*\(|AssertionError\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkFSharpProof(content, test string) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	decl := regexp.MustCompile(`(?m)(?:\blet\s+(?:rec\s+)?` + quoted + `\b|\bmember\s+(?:this|_)\.` + quoted + `\b)\s*\(`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare let %s() or member this.%s()", method, method)
	}
	unconditional := regexp.MustCompile(`(?s)(?:\blet\s+(?:rec\s+)?` + quoted + `\s*\([^)]*\)\s*=|\bmember\s+(?:this|_)\.` + quoted + `\s*\([^)]*\)\s*=)\s*(?:failwithf?\b|Assert\.Fail\s*\(|Assert\.True\s*\(\s*false\b|Assert\.False\s*\(\s*true\b|raise\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

func checkVisualBasicProof(content, test string) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	decl := regexp.MustCompile(`(?im)^[ \t]*(?:(?:Public|Private|Protected|Friend|Shared|Async|Overrides|Overridable|NotOverridable|MustOverride)\s+)*(?:Sub|Function)\s+` + quoted + `\s*\(`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare Sub %s() or Function %s()", method, method)
	}
	unconditional := regexp.MustCompile(`(?is)(?:Sub|Function)\s+` + quoted + `\s*\([^)]*\)[^\n]*\s+(?:Assert\.Fail\s*\(|Assert\.True\s*\(\s*False\b|Assert\.False\s*\(\s*True\b|Throw\b|Fail\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

func checkPerlProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	subtest := regexp.MustCompile(`(?m)\bsubtest\s+['"]` + quoted + `['"]`)
	sub := regexp.MustCompile(`(?m)^[ \t]*sub\s+` + quoted + `\b`)
	named := regexp.MustCompile(`(?m)\b(?:ok|is|isnt|like|unlike|cmp_ok|is_deeply)\s*\([^\n]*,\s*['"]` + quoted + `['"]\s*\)`)
	if !subtest.MatchString(content) && !sub.MatchString(content) && !named.MatchString(content) {
		return fmt.Errorf("proof file does not declare subtest %q, sub %s or a named Test::More assertion", test, test)
	}
	unconditional := regexp.MustCompile(`(?s)(?:\bsubtest\s+['"]` + quoted + `['"]\s*(?:=>\s*)?sub\s*\{\s*|\bsub\s+` + quoted + `\s*\{\s*)(?:fail\s*\(|ok\s*\(\s*0\b|is\s*\(\s*1\s*,\s*0\b|die\b|BAIL_OUT\b)`)
	namedFail := regexp.MustCompile(`(?m)^[ \t]*(?:ok\s*\(\s*0\b|is\s*\(\s*1\s*,\s*0\b|fail\s*\()[^\n]*['"]` + quoted + `['"]`)
	if unconditional.MatchString(content) || namedFail.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkRProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)\btest_that\s*\(\s*['"]` + quoted + `['"]\s*,`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test_that(%q, ...)", test)
	}
	unconditional := regexp.MustCompile(`(?s)\btest_that\s*\(\s*['"]` + quoted + `['"]\s*,\s*\{\s*(?:fail\s*\(|stop\s*\(|abort\s*\(|expect_true\s*\(\s*FALSE\b|expect_false\s*\(\s*TRUE\b|expect_equal\s*\(\s*1\s*,\s*0\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkJuliaProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)@testset\s+["']` + quoted + `["']\s+begin\b`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare @testset %q begin", test)
	}
	unconditional := regexp.MustCompile(`(?s)@testset\s+["']` + quoted + `["']\s+begin\b\s*(?:@test\s+false\b|error\s*\(|throw\s*\(|fail\s*\()`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkPowerShellProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?im)\bIt\s+['"]` + quoted + `['"]\s*\{`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare It %q { ... }", test)
	}
	unconditional := regexp.MustCompile(`(?is)\bIt\s+['"]` + quoted + `['"]\s*\{\s*(?:throw\b|fail\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkErlangProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)^[ \t]*` + quoted + `\s*\(\s*\)\s*->`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare %s() ->", test)
	}
	unconditional := regexp.MustCompile(`(?s)` + quoted + `\s*\(\s*\)\s*->\s*(?:\?assert\s*\(\s*false\b|\?assertEqual\s*\(\s*true\s*,\s*false\b|\?assertNot\s*\(\s*true\b|erlang:error\s*\(|exit\s*\()`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkClojureProof(content, test string) error {
	method := shortProofTestName(test)
	quoted := regexp.QuoteMeta(method)
	decl := regexp.MustCompile(`(?m)\(\s*deftest\s+` + quoted + `\b`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare (deftest %s ...)", method)
	}
	unconditional := regexp.MustCompile(`(?s)\(\s*deftest\s+` + quoted + `\s+\(\s*(?:is\s+false\b|throw\b|fail\b|assert\s+false\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %s fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", method)
	}
	return nil
}

func checkNimProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)^[ \t]*test\s+"` + quoted + `"\s*:`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare test %q:", test)
	}
	unconditional := regexp.MustCompile(`(?s)test\s+"` + quoted + `"\s*:\s*(?:check\s+false\b|doAssert\s+false\b|fail\s*\(|assert\s+false\b|quit\s*\()`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkCrystalProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)\bit\s+['"]` + quoted + `['"]\s*(?:do\b|\{)`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare it %q do ... end", test)
	}
	unconditional := regexp.MustCompile(`(?s)\bit\s+['"]` + quoted + `['"]\s*(?:do|\{)\s*(?:fail\b|raise\b|raise\s*\()`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func checkHaskellProof(content, test string) error {
	quoted := regexp.QuoteMeta(test)
	decl := regexp.MustCompile(`(?m)\b(?:it|specify|testCase)\s+"` + quoted + `"`)
	if !decl.MatchString(content) {
		return fmt.Errorf("proof file does not declare it %q, specify %q or testCase %q", test, test, test)
	}
	unconditional := regexp.MustCompile(`(?s)\b(?:it|specify|testCase)\s+"` + quoted + `"\s*\$\s*(?:do\s+)?(?:fail\b|expectationFailure\b|assertFailure\b|error\b|throwIO\b)`)
	if unconditional.MatchString(content) {
		return fmt.Errorf("proof test %q fails unconditionally and demonstrates nothing; it must exercise the vulnerable code and fail only when the weakness is present", test)
	}
	return nil
}

func jvmClassFromTest(test, fileBase string) string {
	class, _ := splitJVMTestName(test, fileBase)
	return class
}

func buildJVMBuildClassCommands(root, class string, allowSbt bool) ([]CommandSpec, error) {
	var specs []CommandSpec
	if allowSbt && existingFile(filepath.Join(root, "build.sbt")) != "" {
		specs = append(specs, CommandSpec{
			Dir: root, Path: "sbt",
			Args: []string{"testOnly *" + class},
			Env:  []string{"NO_COLOR=1"},
		})
	}
	if existingFile(filepath.Join(root, "pom.xml")) != "" {
		path, baseArgs := mavenCommand(root)
		args := append(append([]string{}, baseArgs...), "-q", "-Dtest="+class, "-DfailIfNoTests=true", "test")
		specs = append(specs, CommandSpec{Dir: root, Path: path, Args: args, Env: []string{"NO_COLOR=1"}})
	}
	if existingFile(filepath.Join(root, "build.gradle")) != "" || existingFile(filepath.Join(root, "build.gradle.kts")) != "" {
		path, baseArgs := gradleCommand(root)
		pattern := class
		if !strings.Contains(pattern, ".") {
			pattern = "*." + pattern
		}
		args := append(append([]string{}, baseArgs...), "test", "--tests", pattern)
		specs = append(specs, CommandSpec{Dir: root, Path: path, Args: args, Env: []string{"NO_COLOR=1"}})
	}
	return specs, nil
}

func buildScalaProofCommands(root, abs, test string) ([]CommandSpec, error) {
	class := jvmClassFromTest(test, filepath.Base(abs))
	specs, err := buildJVMBuildClassCommands(root, class, true)
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no sbt (build.sbt), Maven (pom.xml) or Gradle project found for the %s proof test", ProofLangScala)
	}
	return specs, nil
}

func buildGroovyProofCommands(root, abs, test string) ([]CommandSpec, error) {
	class := jvmClassFromTest(test, filepath.Base(abs))
	specs, err := buildJVMBuildClassCommands(root, class, false)
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no Maven (pom.xml) or Gradle project found for the %s proof test", ProofLangGroovy)
	}
	return specs, nil
}

func buildDotnetLanguageProofCommands(lang ProofLanguage, root, abs, test string) ([]CommandSpec, error) {
	if !hasDotnetProject(root) {
		return nil, fmt.Errorf("no .sln, .fsproj or .vbproj found in the project root for the %s proof test", lang)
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

func buildPerlProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	return []CommandSpec{{
		Dir: root, Path: "prove",
		Args: []string{"-v", rel},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func buildRProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := strings.ReplaceAll(relToRoot(root, abs), `\`, `/`)
	script := `res <- testthat::test_file("` + rel + `"); df <- as.data.frame(res); ` +
		`if (nrow(df) == 0) quit(status = 2, save = "no"); ` +
		`if (any(df$failed > 0) || any(df$error)) quit(status = 1, save = "no")`
	return []CommandSpec{{
		Dir: root, Path: "Rscript",
		Args: []string{"-e", script},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func buildJuliaProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	script := `using Test; include("` + rel + `")`
	return []CommandSpec{{
		Dir: root, Path: "julia",
		Args: []string{"--startup-file=no", "--project=.", "-e", script},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func buildPowerShellProofCommands(root, abs, test string) ([]CommandSpec, error) {
	script := "$ErrorActionPreference = 'Stop'\n" +
		"$p = '*' + [System.Management.Automation.WildcardPattern]::Escape(" + psQuote(test) + ") + '*'\n" +
		"if (Get-Command New-PesterConfiguration -ErrorAction SilentlyContinue) {\n" +
		"  $c = New-PesterConfiguration\n" +
		"  $c.Run.Path = " + psQuote(abs) + "\n" +
		"  $c.Filter.FullName = $p\n" +
		"  $c.Run.PassThru = $true\n" +
		"  $c.Output.Verbosity = 'Detailed'\n" +
		"  $r = Invoke-Pester -Configuration $c\n" +
		"} else {\n" +
		"  $r = Invoke-Pester -Script " + psQuote(abs) + " -TestName $p -PassThru\n" +
		"}\n" +
		"if ($null -eq $r -or $r.FailedCount -gt 0 -or $r.TotalCount -eq 0) { exit 1 } else { exit 0 }"
	specs := []CommandSpec{{
		Dir: root, Path: "pwsh",
		Args: []string{"-NoProfile", "-NonInteractive", "-Command", script},
		Env:  []string{"NO_COLOR=1"},
	}}
	specs = append(specs, CommandSpec{
		Dir: root, Path: "powershell",
		Args: []string{"-NoProfile", "-NonInteractive", "-Command", script},
		Env:  []string{"NO_COLOR=1"},
	})
	return specs, nil
}

func buildErlangProofCommands(root, abs, test string) ([]CommandSpec, error) {
	if existingFile(filepath.Join(root, "rebar.config")) == "" {
		return nil, fmt.Errorf("no rebar.config found in the project root for the Erlang proof test")
	}
	module := strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
	return []CommandSpec{{
		Dir: root, Path: "rebar3",
		Args: []string{"eunit", "--module=" + module},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func clojureNamespace(abs string) string {
	data, err := os.ReadFile(abs)
	if err != nil {
		return ""
	}
	match := regexp.MustCompile(`(?m)\(\s*ns\s+([A-Za-z0-9_.-]+)`).FindSubmatch(data)
	if match == nil {
		return ""
	}
	return string(match[1])
}

func buildClojureProofCommands(root, abs, test string) ([]CommandSpec, error) {
	if existingFile(filepath.Join(root, "project.clj")) == "" {
		return nil, fmt.Errorf("no project.clj (Leiningen) found in the project root for the Clojure proof test")
	}
	namespace := clojureNamespace(abs)
	if namespace == "" {
		return nil, fmt.Errorf("cannot determine the Clojure namespace for %q; add an (ns ...) form to the proof file", relToRoot(root, abs))
	}
	qualified := test
	if !strings.Contains(test, "/") {
		qualified = namespace + "/" + test
	}
	return []CommandSpec{{
		Dir: root, Path: "lein",
		Args: []string{"test", ":only", qualified},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func buildNimProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	return []CommandSpec{{
		Dir: root, Path: "nim",
		Args: []string{"c", "-r", "--hints:off", "--path:.", "--nimcache:.atlas/security/nimcache", rel},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func buildCrystalProofCommands(root, abs, test string) ([]CommandSpec, error) {
	rel := relToRoot(root, abs)
	return []CommandSpec{{
		Dir: root, Path: "crystal",
		Args: []string{"spec", rel, "--example", test},
		Env:  []string{"NO_COLOR=1"},
	}}, nil
}

func hasCabalProject(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.ToLower(entry.Name())
		if strings.HasSuffix(name, ".cabal") || name == "cabal.project" {
			return true
		}
	}
	return false
}

func buildHaskellProofCommands(root, abs, test string) ([]CommandSpec, error) {
	contentBytes, _ := os.ReadFile(abs)
	tasty := strings.Contains(string(contentBytes), "Test.Tasty") || strings.Contains(string(contentBytes), "tasty")
	var specs []CommandSpec
	if hasCabalProject(root) {
		args := []string{"test", "--test-show-details=direct"}
		if tasty {
			args = append(args, "--test-option=--pattern", "--test-option="+test)
		} else {
			args = append(args, "--test-option=--match", "--test-option="+test)
		}
		specs = append(specs, CommandSpec{Dir: root, Path: "cabal", Args: args, Env: []string{"NO_COLOR=1"}})
	}
	if existingFile(filepath.Join(root, "stack.yaml")) != "" {
		quotedTitle := `"` + strings.ReplaceAll(test, `"`, `\"`) + `"`
		ta := "--match " + quotedTitle
		if tasty {
			ta = "--pattern " + quotedTitle
		}
		specs = append(specs, CommandSpec{Dir: root, Path: "stack", Args: []string{"test", "--ta", ta}, Env: []string{"NO_COLOR=1"}})
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no .cabal, cabal.project or stack.yaml found in the project root for the Haskell proof test")
	}
	return specs, nil
}

var cFamilyBuildCandidates = []string{
	"build", "cmake-build-debug", "cmake-build-release", "cmake-build-relwithdebinfo",
	"cmake-build-minsizerel", "out/build", "meson-build", ".atlas/build",
}

func findCMakeBuildDir(root string) string {
	for _, rel := range append([]string{"."}, cFamilyBuildCandidates...) {
		dir := filepath.Join(root, filepath.FromSlash(rel))
		if existingFile(filepath.Join(dir, "CTestTestfile.cmake")) != "" {
			return rel
		}
	}
	return ""
}

func findMesonBuildDir(root string) string {
	for _, rel := range cFamilyBuildCandidates {
		dir := filepath.Join(root, filepath.FromSlash(rel))
		if info, err := os.Stat(filepath.Join(dir, "meson-private")); err == nil && info.IsDir() {
			return rel
		}
	}
	return ""
}

func buildCFamilyProofCommands(lang ProofLanguage, root, abs, test string) ([]CommandSpec, error) {
	var specs []CommandSpec
	if existingFile(filepath.Join(root, "CMakeLists.txt")) != "" {
		if dir := findCMakeBuildDir(root); dir != "" {
			buildStep := CommandSpec{
				Dir: root, Path: "cmake",
				Args:    []string{"--build", dir},
				Env:     []string{"NO_COLOR=1"},
				Timeout: 5 * time.Minute,
			}
			specs = append(specs, CommandSpec{
				Dir: root, Path: "ctest",
				Args: []string{"--test-dir", dir, "--output-on-failure", "-R", "^" + regexp.QuoteMeta(test) + "$"},
				Env:  []string{"NO_COLOR=1"},
				Pre:  []CommandSpec{buildStep},
			})
		}
	}
	if existingFile(filepath.Join(root, "meson.build")) != "" {
		if dir := findMesonBuildDir(root); dir != "" {
			specs = append(specs, CommandSpec{
				Dir: root, Path: "meson",
				Args: []string{"test", "-C", dir, "--print-errorlogs", test},
				Env:  []string{"NO_COLOR=1"},
			})
		}
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no configured CMake or Meson build directory found for the %s proof test; build the project first (for example cmake -S . -B build && cmake --build build)", lang)
	}
	return specs, nil
}
