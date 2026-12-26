package securityaudit

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExtendedSuiteFailureParsers(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{
		"AppTests.SecurityProofV1Tests/testSecurityProofV1",
		"V1 traversal",
	}, parseSwiftFailures(`Test Case 'AppTests.SecurityProofV1Tests/testSecurityProofV1' failed (0.01 seconds).
✘ Test "V1 traversal" failed after 0.002 seconds with 1 issue.
`))

	require.Equal(t, []string{"V1 traversal"}, parseDartSuiteReport(`Observatory listening on http://127.0.0.1:1234
{"type":"testStart","test":{"id":1,"name":"loading test/foo_test.dart"}}
{"type":"testStart","test":{"id":2,"name":"V1 traversal"}}
{"type":"testStart","test":{"id":3,"name":"skipped test"}}
{"type":"testDone","testID":3,"result":"success","skipped":true}
{"type":"testDone","testID":2,"result":"failure","skipped":false}
{"type":"testDone","testID":1,"result":"success","skipped":false}
`))

	require.Equal(t, []string{"V1 traversal (SecurityProofV1Test)"}, parseExUnitFailures(`
  1) test V1 traversal (SecurityProofV1Test)
     test/securityproof_v1_test.exs:4
     ** (ExUnit.AssertionError)
`))

	require.Equal(t, []string{"securityproof_v1_test.test.V1 traversal"}, parseZigFailures(
		"1/2 securityproof_v1_test.test.V1 traversal...FAIL (TestUnexpectedResult)\n"))

	require.Equal(t, []string{"SecurityProofV1Test::testSecurityProofV1"}, parseForgeFailures(
		`Ran 1 test for test/SecurityProofV1.t.sol:SecurityProofV1Test
[FAIL: [V1] traversal] testSecurityProofV1() (gas: 1024)
Suite result: failed. 0 passed; 1 failed; 0 skipped
`))

	require.Equal(t, []string{"V1 traversal", "bash test"}, parseTAPFailures(
		"1..2\nnot ok 1 - V1 traversal\nnot ok 2 bash test\n"))
}

func TestExtendedSuiteCommandsAvailability(t *testing.T) {
	t.Parallel()

	swiftRoot := t.TempDir()
	require.Empty(t, suiteCommandsFor(ProofLangSwift, swiftRoot))
	writeRootFile(t, swiftRoot, "Package.swift", "// swift-tools-version:6.0\n")
	require.Len(t, suiteCommandsFor(ProofLangSwift, swiftRoot), 1)

	dartRoot := t.TempDir()
	require.Empty(t, suiteCommandsFor(ProofLangDart, dartRoot))
	writeRootFile(t, dartRoot, "pubspec.yaml", "name: app\n")
	cmds := suiteCommandsFor(ProofLangDart, dartRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "dart", cmds[0].spec.Path)
	writeRootFile(t, dartRoot, "pubspec.yaml", "name: app\ndependencies:\n  flutter:\n    sdk: flutter\n")
	cmds = suiteCommandsFor(ProofLangDart, dartRoot)
	require.Len(t, cmds, 2)
	require.Equal(t, "flutter", cmds[0].spec.Path)

	elixirRoot := t.TempDir()
	require.Empty(t, suiteCommandsFor(ProofLangElixir, elixirRoot))
	writeRootFile(t, elixirRoot, "mix.exs", "defmodule App.MixProject do end\n")
	require.Len(t, suiteCommandsFor(ProofLangElixir, elixirRoot), 1)

	zigRoot := t.TempDir()
	require.Empty(t, suiteCommandsFor(ProofLangZig, zigRoot))
	writeRootFile(t, zigRoot, "build.zig", "const std = @import(\"std\");\n")
	require.Len(t, suiteCommandsFor(ProofLangZig, zigRoot), 1)

	forgeRoot := t.TempDir()
	require.Empty(t, suiteCommandsFor(ProofLangSolidity, forgeRoot))
	writeRootFile(t, forgeRoot, "foundry.toml", "[profile.default]\n")
	require.Len(t, suiteCommandsFor(ProofLangSolidity, forgeRoot), 1)

	luaRoot := t.TempDir()
	require.Empty(t, suiteCommandsFor(ProofLangLua, luaRoot))
	writeRootFile(t, luaRoot, "spec/lib_spec.lua", "it('x', function() end)\n")
	require.Len(t, suiteCommandsFor(ProofLangLua, luaRoot), 1)

	bashRoot := t.TempDir()
	require.Empty(t, suiteCommandsFor(ProofLangBash, bashRoot))
	writeRootFile(t, bashRoot, "test/a.bats", "@test \"a\" { true; }\n")
	writeRootFile(t, bashRoot, "scripts/run.sh", "#!/bin/bash\n")
	writeRootFile(t, bashRoot, "node_modules/x/skip.bats", "@test \"skip\" { true; }\n")
	cmds = suiteCommandsFor(ProofLangBash, bashRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "bats", cmds[0].spec.Path)
	require.Contains(t, cmds[0].spec.Args, "test/a.bats")
	require.NotContains(t, cmds[0].spec.Args, "node_modules/x/skip.bats")
	require.NotContains(t, cmds[0].spec.Args, "scripts/run.sh")
}
