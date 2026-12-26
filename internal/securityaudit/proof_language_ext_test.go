package securityaudit

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDetectExtendedProofLanguageConventions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		file string
		lang ProofLanguage
		test string
	}{
		{"app/SecurityProofV1Tests.swift", ProofLangSwift, "testSecurityProofV1"},
		{"app/SecurityProofV1Tests.swift", ProofLangSwift, "SecurityProofV1Tests.testSecurityProofV1"},
		{"app/SecurityProofV1Tests.swift", ProofLangSwift, "SecurityProofV1Tests/testSecurityProofV1"},
		{"app/securityproof_V1_test.dart", ProofLangDart, "V1 traversal"},
		{"test/securityproof_v1_test.exs", ProofLangElixir, "V1 traversal"},
		{"src/securityproof_v1_test.zig", ProofLangZig, "V1 traversal"},
		{"test/SecurityProofV1.t.sol", ProofLangSolidity, "testSecurityProofV1"},
		{"test/SecurityProofV1Test.sol", ProofLangSolidity, "SecurityProofV1Test::testSecurityProofV1"},
		{"test/securityproof_v1_spec.lua", ProofLangLua, "V1 traversal"},
		{"test/securityproof_v1.bats", ProofLangBash, "V1 traversal"},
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
		{"app/SecurityProofV1.swift", "testSecurityProofV1"},
		{"app/SecurityProofV1Tests.swift", "test-bad"},
		{"app/main.dart", "V1 traversal"},
		{"lib/securityproof_v1_test.ex", "V1 traversal"},
		{"src/main.zig", "V1 traversal"},
		{"src/SecurityProofV1.sol", "testSecurityProofV1"},
		{"lua/main.lua", "V1 traversal"},
		{"scripts/proof.sh", "V1 traversal"},
		{"test/SecurityProofV1.t.sol", "bad name"},
		{"test/securityproof_v1.bats", ""},
	}
	for _, tc := range bad {
		lang, ok := DetectProofLanguage(tc.file)
		if !ok {
			lang = ProofLanguage("c")
		}
		require.Error(t, validateProofIdentity(lang, tc.file, tc.test), tc.file)
	}
}

func TestStaticProofChecksForExtendedLanguages(t *testing.T) {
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
			name: "swift", lang: ProofLangSwift, test: "SecurityProofV1Tests.testSecurityProofV1",
			valid: `final class SecurityProofV1Tests: XCTestCase {
  func testSecurityProofV1() {
    if bad() { XCTFail("[V1] traversal") }
  }
}
`,
			missing: `final class SecurityProofV1Tests: XCTestCase {
  func testOther() {}
}
`,
			uncond: `final class SecurityProofV1Tests: XCTestCase {
  func testSecurityProofV1() throws {
    XCTFail("[V1] always")
  }
}
`,
		},
		{
			name: "dart", lang: ProofLangDart, test: "V1 traversal",
			valid: `void main() {
  test('V1 traversal', () {
    if (bad()) { fail('[V1] traversal'); }
  });
}
`,
			missing: `void main() {
  test('other title', () {});
}
`,
			uncond: `void main() {
  test('V1 traversal', () {
    fail('[V1] always');
  });
}
`,
		},
		{
			name: "elixir", lang: ProofLangElixir, test: "V1 traversal",
			valid: `defmodule SecurityProofV1Test do
  use ExUnit.Case

  test "V1 traversal" do
    if bad() do
      flunk("[V1] traversal")
    end
  end
end
`,
			missing: `defmodule SecurityProofV1Test do
  test "other title" do
    assert true
  end
end
`,
			uncond: `defmodule SecurityProofV1Test do
  test "V1 traversal" do
    flunk("[V1] always")
  end
end
`,
		},
		{
			name: "zig", lang: ProofLangZig, test: "V1 traversal",
			valid: `test "V1 traversal" {
    if (bad()) {
        std.debug.print("[V1] traversal\n", .{});
        return error.TestUnexpectedResult;
    }
}
`,
			missing: `test "other title" {
    try expect(true);
}
`,
			uncond: `test "V1 traversal" {
    @panic("[V1] always");
}
`,
		},
		{
			name: "solidity", lang: ProofLangSolidity, test: "SecurityProofV1Test::testSecurityProofV1",
			valid: `contract SecurityProofV1Test {
  function testSecurityProofV1() public {
    if (bad()) {
      revert("[V1] traversal");
    }
  }
}
`,
			missing: `contract SecurityProofV1Test {
  function testOther() public {}
}
`,
			uncond: `contract SecurityProofV1Test {
  function testSecurityProofV1() public {
    revert("[V1] always");
  }
}
`,
		},
		{
			name: "lua", lang: ProofLangLua, test: "V1 traversal",
			valid: `describe('vulnerability', function()
  it('V1 traversal', function()
    if bad() then
      error('[V1] traversal')
    end
  end)
end)
`,
			missing: `describe('vulnerability', function()
  it('other title', function() end)
end)
`,
			uncond: `describe('vulnerability', function()
  it('V1 traversal', function()
    error('[V1] always')
  end)
end)
`,
		},
		{
			name: "bash", lang: ProofLangBash, test: "V1 traversal",
			valid: `@test "V1 traversal" {
  run check_path '../etc/passwd'
  if [ "$status" -eq 0 ]; then
    echo "[V1] traversal escaped" >&3
    return 1
  fi
}
`,
			missing: `@test "other title" {
  true
}
`,
			uncond: `@test "V1 traversal" {
  false
}
`,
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

	t.Run("elixir duplicate test title", func(t *testing.T) {
		t.Parallel()
		dup := `test "V1 traversal" do
  assert true
end

test "V1 traversal" do
  assert true
end
`
		require.ErrorContains(t, checkElixirProof(dup, "V1 traversal"), "more than once")
	})
}

func TestBuildProofCommandsForExtendedLanguages(t *testing.T) {
	t.Parallel()
	t.Run("swift swiftpm filter", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "Tests/AppTests/SecurityProofV1Tests.swift", "final class SecurityProofV1Tests {}\n")
		_, err := buildProofCommands(ProofLangSwift, root, abs, "testSecurityProofV1")
		require.ErrorContains(t, err, "Package.swift")
		writeRootFile(t, root, "Package.swift", "// swift-tools-version:6.0\n")
		specs, err := buildProofCommands(ProofLangSwift, root, abs, "testSecurityProofV1")
		require.NoError(t, err)
		require.Equal(t, "swift", specs[0].Path)
		require.Contains(t, specs[0].Args, "--filter")
		require.Contains(t, specs[0].Args, "SecurityProofV1Tests/testSecurityProofV1")
		specs, err = buildProofCommands(ProofLangSwift, root, abs, "CustomTests.example")
		require.NoError(t, err)
		require.Contains(t, specs[0].Args, "CustomTests/example")
	})
	t.Run("dart and flutter", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1_test.dart", "void main() { test('V1 traversal', () {}); }\n")
		_, err := buildProofCommands(ProofLangDart, root, abs, "V1 traversal")
		require.ErrorContains(t, err, "pubspec.yaml")
		writeRootFile(t, root, "pubspec.yaml", "name: app\nenvironment:\n  sdk: '>=3.0.0 <4.0.0'\n")
		specs, err := buildProofCommands(ProofLangDart, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Len(t, specs, 1)
		require.Equal(t, "dart", specs[0].Path)
		require.Contains(t, specs[0].Args, "--name")
		require.Contains(t, specs[0].Args, "V1 traversal")

		writeRootFile(t, root, "test/securityproof_v1_test.dart", "import 'package:flutter_test/flutter_test.dart';\nvoid main() { testWidgets('V1 traversal', (t) async {}); }\n")
		specs, err = buildProofCommands(ProofLangDart, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Len(t, specs, 2)
		require.Equal(t, "flutter", specs[0].Path)
		require.Equal(t, "dart", specs[1].Path)
	})
	t.Run("elixir targets the test line", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1_test.exs", `defmodule SecurityProofV1Test do
  use ExUnit.Case

  test "V1 traversal" do
    flunk("[V1] traversal")
  end
end
`)
		_, err := buildProofCommands(ProofLangElixir, root, abs, "V1 traversal")
		require.ErrorContains(t, err, "mix.exs")
		writeRootFile(t, root, "mix.exs", "defmodule App.MixProject do end\n")
		specs, err := buildProofCommands(ProofLangElixir, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Equal(t, "mix", specs[0].Path)
		require.Contains(t, specs[0].Args, "test/securityproof_v1_test.exs:4")
	})
	t.Run("zig test filter", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "src/securityproof_v1_test.zig", "test \"V1 traversal\" {}\n")
		specs, err := buildProofCommands(ProofLangZig, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Equal(t, "zig", specs[0].Path)
		require.Equal(t, []string{"test", "src/securityproof_v1_test.zig", "--test-filter", "V1 traversal"}, specs[0].Args)
	})
	t.Run("solidity foundry filters", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/SecurityProofV1.t.sol", "contract SecurityProofV1Test {}\n")
		_, err := buildProofCommands(ProofLangSolidity, root, abs, "testSecurityProofV1")
		require.ErrorContains(t, err, "foundry.toml")
		writeRootFile(t, root, "foundry.toml", "[profile.default]\n")
		specs, err := buildProofCommands(ProofLangSolidity, root, abs, "testSecurityProofV1")
		require.NoError(t, err)
		require.Equal(t, "forge", specs[0].Path)
		require.Contains(t, specs[0].Args, "--match-test")
		require.Contains(t, specs[0].Args, "^testSecurityProofV1$")
		require.NotContains(t, specs[0].Args, "--match-contract")
		specs, err = buildProofCommands(ProofLangSolidity, root, abs, "SecurityProofV1Test::testSecurityProofV1")
		require.NoError(t, err)
		require.Contains(t, specs[0].Args, "--match-contract")
		require.Contains(t, specs[0].Args, "SecurityProofV1Test")
	})
	t.Run("lua busted filter escapes patterns", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1_spec.lua", "it('V1 a-b.c', function() end)\n")
		require.Equal(t, `V1 a%-b%.c`, luaPatternEscape("V1 a-b.c"))
		specs, err := buildProofCommands(ProofLangLua, root, abs, "V1 a-b.c")
		require.NoError(t, err)
		require.Equal(t, "busted", specs[0].Path)
		require.Contains(t, specs[0].Args, "--filter=V1 a%-b%.c")
	})
	t.Run("bash bats filter", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1.bats", "@test \"V1 (a+b)\" { true; }\n")
		specs, err := buildProofCommands(ProofLangBash, root, abs, "V1 (a+b)")
		require.NoError(t, err)
		require.Equal(t, "bats", specs[0].Path)
		require.Contains(t, specs[0].Args, "--filter")
		require.Contains(t, specs[0].Args, `V1 \(a\+b\)`)
	})
}

func TestClassifyExtendedProofResults(t *testing.T) {
	t.Parallel()
	marker := "[V1]"
	type check struct {
		lang ProofLanguage
		res  CommandResult
		want proofOutcome
	}
	checks := []check{
		{ProofLangSwift, CommandResult{ExitCode: 1, Output: "Sources/App/Foo.swift:3:5: error: cannot find 'x' in scope"}, outcomeBuild},
		{ProofLangSwift, CommandResult{ExitCode: 1, Output: "SecurityProofV1Tests.swift:12: error: -[SecurityProofV1Tests testSecurityProofV1] : [V1] traversal"}, outcomeFail},
		{ProofLangSwift, CommandResult{ExitCode: 0, Output: "Executed 0 tests, with 0 failures (0 unexpected)"}, outcomeMissing},
		{ProofLangSwift, CommandResult{ExitCode: 0, Output: "Executed 1 test, with 0 failures (1 test skipped)"}, outcomeSkip},

		{ProofLangDart, CommandResult{ExitCode: 1, Output: "lib/foo.dart:3:5: Error: Undefined name 'x'."}, outcomeBuild},
		{ProofLangDart, CommandResult{ExitCode: 1, Output: "00:00 +0 -1: V1 traversal [E]\n  Expected: false\n  Actual: true\n  [V1] traversal"}, outcomeFail},
		{ProofLangDart, CommandResult{ExitCode: 1, Output: `No tests match regular expression "V1"`}, outcomeMissing},
		{ProofLangDart, CommandResult{ExitCode: 0, Output: "00:00 +0 ~1: V1 traversal (skipped)"}, outcomeSkip},

		{ProofLangElixir, CommandResult{ExitCode: 1, Output: "** (CompileError) lib/foo.ex:3: undefined function bad/0"}, outcomeBuild},
		{ProofLangElixir, CommandResult{ExitCode: 1, Output: "  1) test V1 traversal (SecurityProofV1Test)\n     ** (ExUnit.AssertionError) [V1] traversal"}, outcomeFail},
		{ProofLangElixir, CommandResult{ExitCode: 0, Output: "Finished in 0.01 seconds\n0 tests, 0 failures"}, outcomeMissing},
		{ProofLangElixir, CommandResult{ExitCode: 0, Output: "2 tests, 0 failures, 1 skipped"}, outcomeSkip},

		{ProofLangZig, CommandResult{ExitCode: 1, Output: "src/main.zig:5:10: error: expected ';' after statement"}, outcomeBuild},
		{ProofLangZig, CommandResult{ExitCode: 1, Output: "1/1 securityproof_v1_test.test.V1 traversal...FAIL (TestUnexpectedResult)\n[V1] traversal\n"}, outcomeFail},
		{ProofLangZig, CommandResult{ExitCode: 0, Output: "All 0 tests passed."}, outcomeMissing},
		{ProofLangZig, CommandResult{ExitCode: 0, Output: "1/1 securityproof_v1_test.test.V1 traversal...SKIP"}, outcomeSkip},

		{ProofLangSolidity, CommandResult{ExitCode: 1, Output: "Error: Compiler run failed:\nError (9585): ..."}, outcomeBuild},
		{ProofLangSolidity, CommandResult{ExitCode: 1, Output: "[FAIL: [V1] traversal] testSecurityProofV1() (gas: 1024)"}, outcomeFail},
		{ProofLangSolidity, CommandResult{ExitCode: 0, Output: "No tests match the provided pattern"}, outcomeMissing},
		{ProofLangSolidity, CommandResult{ExitCode: 0, Output: "Suite result: ok. 0 passed; 0 failed; 1 skipped"}, outcomeSkip},

		{ProofLangLua, CommandResult{ExitCode: 1, Output: "luajit: test/foo_spec.lua:4: ')' expected near end"}, outcomeBuild},
		{ProofLangLua, CommandResult{ExitCode: 1, Output: "Failure -> test/foo_spec.lua:5: [V1] traversal"}, outcomeFail},
		{ProofLangLua, CommandResult{ExitCode: 0, Output: "0 successes / 0 failures / 0 errors / 0 pending"}, outcomeMissing},
		{ProofLangLua, CommandResult{ExitCode: 0, Output: "1 success / 0 failures / 0 errors / 1 pending"}, outcomeSkip},

		{ProofLangBash, CommandResult{ExitCode: 1, Output: "test/foo.bats: line 4: syntax error near unexpected token `done'"}, outcomeBuild},
		{ProofLangBash, CommandResult{ExitCode: 1, Output: "not ok 1 V1 traversal\n# [V1] traversal"}, outcomeFail},
		{ProofLangBash, CommandResult{ExitCode: 0, Output: "1..0"}, outcomeMissing},
		{ProofLangBash, CommandResult{ExitCode: 0, Output: "ok 1 V1 traversal # skip not applicable"}, outcomeSkip},
	}
	for _, tc := range checks {
		got, output := classifyProofResult(tc.lang, tc.res, marker)
		require.Equal(t, tc.want, got, "%s: %s", tc.lang, output)
	}
}

func TestVerifyElixirProofWithFakeRunner(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRootFile(t, root, "mix.exs", "defmodule App.MixProject do end\n")
	writeRootFile(t, root, "test/securityproof_v1_test.exs", `defmodule SecurityProofV1Test do
  use ExUnit.Case

  test "V1 path traversal" do
    if bad() do
      flunk("[V1] traversal")
    end
  end
end
`)
	f := Finding{
		ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
		Proof: &Proof{File: "test/securityproof_v1_test.exs", Test: "V1 path traversal"},
	}
	var runs atomic.Int32
	v := Verifier{Root: root, Commands: func(_ context.Context, spec CommandSpec) (CommandResult, error) {
		runs.Add(1)
		require.Equal(t, "mix", spec.Path)
		require.Equal(t, []string{"test", "test/securityproof_v1_test.exs:4"}, spec.Args)
		return CommandResult{ExitCode: 1, Output: "  1) test V1 path traversal (SecurityProofV1Test)\n     ** (ExUnit.AssertionError) [V1] traversal\n"}, nil
	}}
	v.Verify(t.Context(), &f)
	require.Equal(t, StatusConfirmed, f.Status, f.Reason)
	require.EqualValues(t, 2, runs.Load())
	require.Equal(t, "elixir", f.Proof.Language)
}

func TestBuildThreatModelRecognizesExtendedLanguages(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRootFile(t, root, "app/lib.swift", "import Foundation\nfunc run() { _ = Process() }\n")
	writeRootFile(t, root, "app/lib.dart", "import 'dart:io';\nvoid run() { Process.run('sh', []); }\n")
	writeRootFile(t, root, "app/lib.ex", "defmodule Lib do\n  def run, do: System.cmd(\"sh\", [])\nend\n")
	writeRootFile(t, root, "src/lib.zig", "const std = @import(\"std\");\npub fn run() void { _ = std.process.Child; }\n")
	writeRootFile(t, root, "contracts/Lib.sol", "contract Lib { function run() public { payable(msg.sender).transfer(1); } }\n")
	writeRootFile(t, root, "lua/lib.lua", "local function run() os.execute(\"sh\") end\n")
	writeRootFile(t, root, "scripts/deploy.sh", "#!/bin/bash\ncurl \"$URL\"\n")
	writeRootFile(t, root, "test/deploy.bats", "@test \"deploys safely\" { true; }\n")
	writeRootFile(t, root, "app/lib_test.dart", "void main() {}\n")

	model, err := BuildThreatModel(t.Context(), root, "")
	require.NoError(t, err)
	require.Equal(t, 1, model.Languages["swift"])
	require.Equal(t, 2, model.Languages["dart"])
	require.Equal(t, 1, model.Languages["elixir"])
	require.Equal(t, 1, model.Languages["zig"])
	require.Equal(t, 1, model.Languages["solidity"])
	require.Equal(t, 1, model.Languages["lua"])
	require.Equal(t, 2, model.Languages["bash"], "both the shell script and the bats test are counted")
	kinds := map[string]bool{}
	for _, sig := range model.Sinks {
		kinds[sig.Kind] = true
	}
	for _, entry := range model.EntryPoints {
		kinds[entry.Kind] = true
	}
	for _, want := range []string{"command-exec", "file-write", "outbound-request"} {
		require.True(t, kinds[want], "expected a %s signal", want)
	}
	require.Contains(t, strings.Join(model.Assumptions, "\n"), "Solidity")
}
