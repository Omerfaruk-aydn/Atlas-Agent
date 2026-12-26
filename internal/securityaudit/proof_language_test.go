package securityaudit

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeRootFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	writeFile(t, path, content)
	return path
}

func TestDetectProofLanguageAndFileConventions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		file string
		lang ProofLanguage
		test string
		ok   bool
	}{
		{"app/securityproof_V1_test.go", ProofLangGo, "TestSecurityProof_V1", true},
		{"app/securityproof_V1_test.py", ProofLangPython, "test_securityproof_V1", true},
		{"app/securityproof_V1.test.mjs", ProofLangJavaScript, "V1 path traversal", true},
		{"app/securityproof_V1.spec.ts", ProofLangTypeScript, "V1 path traversal", true},
		{"test/securityproof_V1_test.rb", ProofLangRuby, "test_securityproof_V1", true},
		{"spec/securityproof_V1_spec.rb", ProofLangRuby, "rejects traversal", true},
		{"app/SecurityProofV1Test.php", ProofLangPHP, "testSecurityProofV1", true},
		{"src/SecurityProofV1Test.java", ProofLangJava, "testSecurityProofV1", true},
		{"src/SecurityProofV1Test.java", ProofLangJava, "SecurityProofV1Test#testSecurityProofV1", true},
		{"src/SecurityProofV1Test.kt", ProofLangKotlin, "testSecurityProofV1", true},
		{"tests/securityproof_v1.rs", ProofLangRust, "test_securityproof_v1", true},
		{"app/SecurityProofV1Tests.cs", ProofLangCSharp, "TestSecurityProofV1", true},
	}
	for _, tc := range cases {
		lang, ok := DetectProofLanguage(tc.file)
		require.True(t, ok, tc.file)
		require.Equal(t, tc.lang, lang, tc.file)
		require.NoError(t, validateProofIdentity(lang, tc.file, tc.test), tc.file)
	}

	bad := []struct {
		file string
		test string
	}{
		{"securityproof_V1.py", "test_x"},
		{"app/securityproof_V1_test.py", "def test_x():"},
		{"app/securityproof_V1_test.js", "line\nbreak"},
		{"app/securityproof_V1_test.rb", "not_a_minitest_test"},
		{"app/Proof.php", "test_x"},
		{"app/Helper.go", "TestX"},
		{"app/Helper.java", "test_x"},
		{"src/securityproof_v1.rs", "test_securityproof_v1"},
		{"app/SecurityProofV1Tests.cs", "Test-Security"},
		{"app/main.c", "test_x"},
	}
	for _, tc := range bad {
		lang, ok := DetectProofLanguage(tc.file)
		if !ok {
			lang = ProofLanguage("c")
		}
		require.Error(t, validateProofIdentity(lang, tc.file, tc.test), tc.file)
	}
}

func TestStaticProofChecksByLanguage(t *testing.T) {
	t.Parallel()
	type sample struct {
		name    string
		lang    ProofLanguage
		test    string
		valid   string
		missing string
		uncond  string
	}
	samples := []sample{
		{
			name: "python", lang: ProofLangPython, test: "test_securityproof_V1",
			valid:   "def test_securityproof_V1():\n    if lookup('/../'):\n        assert False, '[V1] traversal'\n",
			missing: "def test_something_else():\n    assert True\n",
			uncond:  "def test_securityproof_V1():\n    assert False, '[V1] always'\n",
		},
		{
			name: "javascript", lang: ProofLangJavaScript, test: "V1 traversal",
			valid: `import test from 'node:test';
import assert from 'node:assert';
test('V1 traversal', () => {
  if (lookup('../')) throw new Error('[V1] traversal');
});
`,
			missing: `import test from 'node:test';
test('other title', () => {});
`,
			uncond: `import test from 'node:test';
test('V1 traversal', () => {
  throw new Error('[V1] always');
});
`,
		},
		{
			name: "ruby", lang: ProofLangRuby, test: "test_securityproof_V1",
			valid:   "def test_securityproof_V1\n  assert_equal 'ok', check('../'), '[V1] traversal'\nend\n",
			missing: "def test_other\n  assert true\nend\n",
			uncond:  "def test_securityproof_V1\n  assert false, '[V1] always'\nend\n",
		},
		{
			name: "php", lang: ProofLangPHP, test: "testSecurityProofV1",
			valid:   "public function testSecurityProofV1(): void {\n    if (bad()) { $this->fail('[V1] traversal'); }\n}\n",
			missing: "public function testOther(): void {}\n",
			uncond:  "public function testSecurityProofV1(): void {\n    $this->fail('[V1] always');\n}\n",
		},
		{
			name: "java", lang: ProofLangJava, test: "testSecurityProofV1",
			valid:   "class SecurityProofV1Test {\n  @Test\n  void testSecurityProofV1() {\n    if (bad()) { fail(\"[V1] traversal\"); }\n  }\n}\n",
			missing: "class SecurityProofV1Test {\n  @Test\n  void testOther() {}\n}\n",
			uncond:  "class SecurityProofV1Test {\n  @Test\n  void testSecurityProofV1() {\n    fail(\"[V1] always\");\n  }\n}\n",
		},
		{
			name: "kotlin", lang: ProofLangKotlin, test: "testSecurityProofV1",
			valid:   "class SecurityProofV1Test {\n  @Test\n  fun testSecurityProofV1() {\n    if (bad()) { fail(\"[V1] traversal\") }\n  }\n}\n",
			missing: "class SecurityProofV1Test {\n  @Test\n  fun testOther() {}\n}\n",
			uncond:  "class SecurityProofV1Test {\n  @Test\n  fun testSecurityProofV1() {\n    fail(\"[V1] always\")\n  }\n}\n",
		},
		{
			name: "rust", lang: ProofLangRust, test: "test_securityproof_v1",
			valid:   "#[test]\nfn test_securityproof_v1() {\n    if bad() { panic!(\"[V1] traversal\"); }\n}\n",
			missing: "#[test]\nfn test_other() {}\n",
			uncond:  "#[test]\nfn test_securityproof_v1() {\n    assert!(false, \"[V1] always\");\n}\n",
		},
		{
			name: "csharp", lang: ProofLangCSharp, test: "TestSecurityProofV1",
			valid:   "public class SecurityProofV1Tests {\n  [Fact]\n  public void TestSecurityProofV1() {\n    if (Bad()) { Assert.True(false, \"[V1] traversal\"); }\n  }\n}\n",
			missing: "public class SecurityProofV1Tests {\n  [Fact]\n  public void TestOther() {}\n}\n",
			uncond:  "public class SecurityProofV1Tests {\n  [Fact]\n  public void TestSecurityProofV1() {\n    Assert.True(false, \"[V1] always\");\n  }\n}\n",
		},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, checkLanguageProofStatic(tc.lang, tc.valid, tc.test))
			require.ErrorContains(t, checkLanguageProofStatic(tc.lang, tc.missing, tc.test), "does not declare")
			require.ErrorContains(t, checkLanguageProofStatic(tc.lang, tc.uncond, tc.test), "unconditionally")
		})
	}
}

func TestBuildProofCommandsPerLanguage(t *testing.T) {
	t.Parallel()
	t.Run("python bare function uses built-in harness", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "app/securityproof_V1_test.py", "def test_securityproof_V1():\n    assert True\n")
		specs, err := buildProofCommands(ProofLangPython, root, abs, "test_securityproof_V1")
		require.NoError(t, err)
		require.NotEmpty(t, specs)
		require.Contains(t, specs[0].Args, "-c")
		require.Contains(t, specs[0].Args, pythonProofBootstrap)
		require.Equal(t, root, specs[0].Dir)
	})
	t.Run("python pytest import uses pytest then harness fallback", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "app/securityproof_V1_test.py", "import pytest\ndef test_securityproof_V1():\n    assert True\n")
		specs, err := buildProofCommands(ProofLangPython, root, abs, "test_securityproof_V1")
		require.NoError(t, err)
		require.Len(t, specs, 2)
		require.Contains(t, specs[0].Args, "pytest")
		require.Contains(t, specs[0].Args, "app/securityproof_V1_test.py::test_securityproof_V1")
	})
	t.Run("python qualified unittest uses unittest discover", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "tests/test_app.py", "import unittest\nclass T(unittest.TestCase):\n    def test_securityproof_V1(self): pass\n")
		specs, err := buildProofCommands(ProofLangPython, root, abs, "T.test_securityproof_V1")
		require.NoError(t, err)
		require.Contains(t, specs[0].Args, "unittest")
		require.Contains(t, specs[0].Args, "-k")
	})
	t.Run("js node test", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "app/securityproof_V1.test.mjs", "import test from 'node:test'; test('V1 proof', () => {});\n")
		specs, err := buildProofCommands(ProofLangJavaScript, root, abs, "V1 proof")
		require.NoError(t, err)
		require.Len(t, specs, 1)
		require.Equal(t, "node", specs[0].Path)
		require.Contains(t, specs[0].Args, "--test")
		require.Contains(t, specs[0].Args, "--test-name-pattern")
		require.Contains(t, specs[0].Args, "V1 proof")
	})
	t.Run("js vitest and jest require local install", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "app/securityproof_V1.test.js", "import { test } from 'vitest'; test('V1 proof', () => {});\n")
		_, err := buildProofCommands(ProofLangJavaScript, root, abs, "V1 proof")
		require.ErrorContains(t, err, "vitest")
		writeRootFile(t, root, "node_modules/vitest/vitest.mjs", "")
		specs, err := buildProofCommands(ProofLangJavaScript, root, abs, "V1 proof")
		require.NoError(t, err)
		require.Contains(t, specs[0].Args[0], "vitest")
	})
	t.Run("ruby minitest and rspec", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_V1_test.rb", "def test_securityproof_V1\nend\n")
		specs, err := buildProofCommands(ProofLangRuby, root, abs, "test_securityproof_V1")
		require.NoError(t, err)
		require.Equal(t, "ruby", specs[0].Path)
		require.Contains(t, specs[0].Args, "--name")
		specAbs := writeRootFile(t, root, "spec/securityproof_V1_spec.rb", "it 'rejects traversal' do\nend\n")
		specs, err = buildProofCommands(ProofLangRuby, root, specAbs, "rejects traversal")
		require.NoError(t, err)
		require.Equal(t, "rspec", specs[0].Path)
		require.Contains(t, specs[0].Args, "rejects traversal")
	})
	t.Run("php local phpunit", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "app/SecurityProofV1Test.php", "<?php\n")
		writeRootFile(t, root, "vendor/phpunit/phpunit/phpunit", "")
		specs, err := buildProofCommands(ProofLangPHP, root, abs, "testSecurityProofV1")
		require.NoError(t, err)
		require.Equal(t, "php", specs[0].Path)
		require.Contains(t, specs[0].Args[0], "phpunit")
		require.Contains(t, specs[0].Args, "--filter")
	})
	t.Run("java maven and gradle", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "src/test/java/SecurityProofV1Test.java", "class SecurityProofV1Test {}\n")
		_, err := buildProofCommands(ProofLangJava, root, abs, "testSecurityProofV1")
		require.ErrorContains(t, err, "Maven")
		writeRootFile(t, root, "pom.xml", "<project/>")
		specs, err := buildProofCommands(ProofLangJava, root, abs, "testSecurityProofV1")
		require.NoError(t, err)
		require.Contains(t, specs[0].Args, "-Dtest=SecurityProofV1Test#testSecurityProofV1")
		writeRootFile(t, root, "build.gradle", "")
		specs, err = buildProofCommands(ProofLangJava, root, abs, "testSecurityProofV1")
		require.NoError(t, err)
		require.Len(t, specs, 2)
		require.Contains(t, specs[1].Args, "--tests")
	})
	t.Run("rust integration test", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "tests/securityproof_v1.rs", "#[test]\nfn test_securityproof_v1() {}\n")
		specs, err := buildProofCommands(ProofLangRust, root, abs, "test_securityproof_v1")
		require.NoError(t, err)
		require.Equal(t, "cargo", specs[0].Path)
		require.Contains(t, specs[0].Args, "--test")
		require.Contains(t, specs[0].Args, "securityproof_v1")
		require.Contains(t, specs[0].Args, "--exact")
	})
	t.Run("csharp dotnet", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "SecurityProofV1Tests.cs", "public class SecurityProofV1Tests {}\n")
		_, err := buildProofCommands(ProofLangCSharp, root, abs, "TestSecurityProofV1")
		require.ErrorContains(t, err, "csproj")
		writeRootFile(t, root, "App.csproj", "<Project/>")
		specs, err := buildProofCommands(ProofLangCSharp, root, abs, "SecurityProofV1Tests.TestSecurityProofV1")
		require.NoError(t, err)
		require.Equal(t, "dotnet", specs[0].Path)
		require.Contains(t, specs[0].Args, "--filter")
		require.Contains(t, specs[0].Args, "FullyQualifiedName~SecurityProofV1Tests.TestSecurityProofV1")
	})
}

func TestClassifyProofResult(t *testing.T) {
	t.Parallel()
	marker := "[V1]"
	require.Equal(t, outcomeFail, func() proofOutcome {
		o, _ := classifyProofResult(ProofLangPython, CommandResult{ExitCode: 1, Output: "AssertionError: [V1] traversal"}, marker)
		return o
	}())
	o, _ := classifyProofResult(ProofLangPython, CommandResult{ExitCode: 0, Output: "ok"}, marker)
	require.Equal(t, outcomePass, o)
	o, _ = classifyProofResult(ProofLangPython, CommandResult{ExitCode: 5, Output: "no tests ran in 0.01s"}, marker)
	require.Equal(t, outcomeMissing, o)
	o, _ = classifyProofResult(ProofLangPython, CommandResult{ExitCode: 0, Output: "1 skipped in 0.01s"}, marker)
	require.Equal(t, outcomeSkip, o)
	o, _ = classifyProofResult(ProofLangPython, CommandResult{ExitCode: 1, Output: "SyntaxError: invalid syntax\n  assert cond, \"[V1]\""}, marker)
	require.Equal(t, outcomeBuild, o, "a syntax error echoing the marker is not a failing assertion")
	o, _ = classifyProofResult(ProofLangPython, CommandResult{ExitCode: 1, Output: "No module named pytest"}, marker)
	require.Equal(t, outcomeToolMissing, o)
	o, _ = classifyProofResult(ProofLangRust, CommandResult{ExitCode: 0, Output: "running 0 tests\n\ntest result: ok. 0 passed; 0 failed"}, marker)
	require.Equal(t, outcomeMissing, o)
	o, _ = classifyProofResult(ProofLangJavaScript, CommandResult{ExitCode: 0, Output: "TAP version 13\n# tests 0\n# pass 0"}, marker)
	require.Equal(t, outcomeMissing, o)
	o, _ = classifyProofResult(ProofLangJavaScript, CommandResult{ExitCode: 1, Output: "not ok 1 - V1 proof\n  error: '[V1] escaped'\n"}, marker)
	require.Equal(t, outcomeFail, o)
	o, _ = classifyProofResult(ProofLangRust, CommandResult{ExitCode: 1, Output: "error[E0425]: cannot find value `x`"}, marker)
	require.Equal(t, outcomeBuild, o)
	o, _ = classifyProofResult(ProofLangPython, CommandResult{TimedOut: true}, marker)
	require.Equal(t, outcomeTimeout, o)
}

func TestVerifyConfirmsPythonAndNodeProofsWithFakeRunner(t *testing.T) {
	t.Parallel()
	t.Run("python", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "app/securityproof_V1_test.py", "def test_securityproof_V1():\n    if bad():\n        assert False, '[V1] traversal'\n")
		f := Finding{
			ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
			Proof: &Proof{File: "app/securityproof_V1_test.py", Test: "test_securityproof_V1"},
		}
		var runs atomic.Int32
		v := Verifier{Root: root, Commands: func(_ context.Context, spec CommandSpec) (CommandResult, error) {
			runs.Add(1)
			require.Contains(t, spec.Args, pythonProofBootstrap)
			return CommandResult{ExitCode: 1, Output: "Traceback...\nAssertionError: [V1] traversal"}, nil
		}}
		v.Verify(t.Context(), &f)
		require.Equal(t, StatusConfirmed, f.Status, f.Reason)
		require.EqualValues(t, 2, runs.Load())
		require.Equal(t, "python", f.Proof.Language)
		require.NotEmpty(t, f.Proof.SHA256)
		require.Contains(t, f.Evidence, "[V1]")
		_ = abs
	})
	t.Run("node", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeRootFile(t, root, "app/securityproof_V1.test.mjs", `import test from 'node:test';
import assert from 'node:assert';
test('V1 path traversal', () => {
  if (looksBad('../')) throw new Error('[V1] traversal');
});
`)
		f := Finding{
			ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
			Proof: &Proof{File: "app/securityproof_V1.test.mjs", Test: "V1 path traversal"},
		}
		v := Verifier{Root: root, Commands: func(_ context.Context, spec CommandSpec) (CommandResult, error) {
			require.Equal(t, "node", spec.Path)
			return CommandResult{ExitCode: 1, Output: "not ok 1 - V1 path traversal\n  error: '[V1] traversal'\n"}, nil
		}}
		v.Verify(t.Context(), &f)
		require.Equal(t, StatusConfirmed, f.Status, f.Reason)
		require.Equal(t, "javascript", f.Proof.Language)
	})
}

func TestVerifyRejectsUndeclaredPythonProof(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRootFile(t, root, "app/securityproof_V1_test.py", "def test_other():\n    assert True\n")
	f := Finding{
		ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
		Proof: &Proof{File: "app/securityproof_V1_test.py", Test: "test_securityproof_V1"},
	}
	called := false
	Verifier{Root: root, Commands: func(context.Context, CommandSpec) (CommandResult, error) {
		called = true
		return CommandResult{}, nil
	}}.Verify(t.Context(), &f)
	require.Equal(t, StatusUnconfirmed, f.Status)
	require.Contains(t, f.Reason, "does not declare")
	require.False(t, called)
}

func TestAuditPythonProofFixAndLanguageRegression(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRootFile(t, root, "app/lib.py", "def join(base, rel):\n    return base + rel\n")
	manifest := `{"version":1,"findings":[{"id":"V1","title":"Path traversal","cwe":"CWE-22","severity":"high","file":"app/lib.py","line":2,"proof":{"file":"app/securityproof_V1_test.py","test":"test_securityproof_V1"}}]}`
	var fixed, regressed atomic.Bool
	agent := agentFunc(func(_ context.Context, prompt string) error {
		if strings.Contains(prompt, "Run a defensive security audit") {
			writeRootFile(t, root, "app/securityproof_V1_test.py", "def test_securityproof_V1():\n    if join('/base', '/../x').endswith('/etc/passwd'):\n        assert False, '[V1] traversal'\n")
			writeRootFile(t, root, ".atlas/security/findings.json", manifest)
			return nil
		}
		if strings.Contains(prompt, "Fix the confirmed security findings") {
			fixed.Store(true)
			regressed.Store(true)
		}
		return nil
	})
	commands := func(_ context.Context, spec CommandSpec) (CommandResult, error) {
		require.Contains(t, []string{"python", "python3", "py"}, spec.Path)
		if len(spec.Args) > 0 && spec.Args[0] == "-c" {
			if fixed.Load() {
				return CommandResult{ExitCode: 0, Output: "ok"}, nil
			}
			return CommandResult{ExitCode: 1, Output: "AssertionError: [V1] traversal"}, nil
		}
		// unittest discovery suite.
		if regressed.Load() {
			return CommandResult{ExitCode: 1, Output: "FAIL: test_other (test_other.TestOther)"}, nil
		}
		return CommandResult{ExitCode: 0, Output: "OK"}, nil
	}

	report, err := Audit(t.Context(), Options{Root: root, Agent: agent, Commands: commands})
	require.NoError(t, err)
	f := findingByID(t, report, "V1")
	require.Equal(t, StatusConfirmed, f.Status, f.Reason)
	require.Equal(t, "python", f.Proof.Language)

	report, err = Audit(t.Context(), Options{Root: root, Agent: agent, Commands: commands, Fix: true})
	require.NoError(t, err)
	f = findingByID(t, report, "V1")
	require.Equal(t, StatusFixFailed, f.Status, f.Reason)
	require.Contains(t, strings.Join(report.Regressions, "\n"), "python:")
	require.Contains(t, report.Regressions[0], "test_other")
}
