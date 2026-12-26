package securityaudit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDetectMoreProofLanguageConventions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		file string
		lang ProofLanguage
		test string
	}{
		{"src/securityproof_v1_test.c", ProofLangC, "test_securityproof_v1"},
		{"src/SecurityProofV1Test.cpp", ProofLangCpp, "test_securityProofV1"},
		{"src/SecurityProofV1Test.scala", ProofLangScala, "testSecurityProofV1"},
		{"src/SecurityProofV1Spec.scala", ProofLangScala, "V1 traversal"},
		{"test/SecurityProofV1Spec.groovy", ProofLangGroovy, "V1 traversal"},
		{"tests/SecurityProofV1Tests.fs", ProofLangFSharp, "TestSecurityProofV1"},
		{"tests/SecurityProofV1Tests.fs", ProofLangFSharp, "SecurityProofV1Tests.TestSecurityProofV1"},
		{"tests/SecurityProofV1Tests.vb", ProofLangVisualBasic, "TestSecurityProofV1"},
		{"t/securityproof_v1.t", ProofLangPerl, "test_securityproof_v1"},
		{"t/securityproof_v1.t", ProofLangPerl, "V1 traversal"},
		{"tests/testthat/test-securityproof-v1.R", ProofLangR, "V1 traversal"},
		{"test/securityproof_v1_test.jl", ProofLangJulia, "V1 traversal"},
		{"tests/SecurityProofV1.Tests.ps1", ProofLangPowerShell, "V1 traversal"},
		{"test/securityproof_v1_tests.erl", ProofLangErlang, "securityproof_v1_test"},
		{"test/securityproof_v1_test.clj", ProofLangClojure, "securityproof-v1-test"},
		{"test/securityproof_v1_test.clj", ProofLangClojure, "some.ns/securityproof-v1-test"},
		{"tests/securityproof_v1_test.nim", ProofLangNim, "V1 traversal"},
		{"spec/securityproof_v1_spec.cr", ProofLangCrystal, "V1 traversal"},
		{"test/SecurityProofV1Spec.hs", ProofLangHaskell, "V1 traversal"},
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
		{"src/main.c", "test_x"},
		{"src/proof.cpp", "test_x"},
		{"src/SecurityProofV1.scala", "test_x"},
		{"test/Helper.groovy", "x"},
		{"app/Helper.fs", "TestX"},
		{"app/Helper.vb", "TestX"},
		{"t/helper.pl", "x"},
		{"tests/test-helper.R", ""},
		{"test/helper.jl", "x"},
		{"tests/Helper.ps1", "x"},
		{"src/helper.erl", "x"},
		{"test/sample_tests.erl", "helper"},
		{"src/helper.clj", "x"},
		{"test/helper_test.clj", "bad name"},
		{"tests/helper.nim", "x"},
		{"spec/helper.cr", "x"},
		{"test/Helper.hs", "x"},
	}
	for _, tc := range bad {
		lang, ok := DetectProofLanguage(tc.file)
		if !ok {
			lang = ProofLanguage("c")
		}
		require.Error(t, validateProofIdentity(lang, tc.file, tc.test), tc.file)
	}
}

func TestStaticProofChecksForMoreLanguages(t *testing.T) {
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
			name: "c", lang: ProofLangC, test: "test_securityproof_v1",
			valid: `#include <assert.h>
void test_securityproof_v1(void) {
    if (bad_path("/../etc/passwd")) {
        assert(0 && "[V1] traversal");
    }
}
`,
			missing: `void test_other(void) {}
`,
			uncond: `void test_securityproof_v1(void) {
    assert(false);
}
`,
		},
		{
			name: "cpp", lang: ProofLangCpp, test: "SecurityProofV1Test.testSecurityProofV1",
			valid: `#include <gtest/gtest.h>
TEST(SecurityProofV1Test, testSecurityProofV1) {
  if (bad()) {
    FAIL() << "[V1] traversal";
  }
}
`,
			missing: `TEST(SecurityProofV1Test, testOther) {}
`,
			uncond: `TEST(SecurityProofV1Test, testSecurityProofV1) {
  FAIL() << "[V1] always";
}
`,
		},
		{
			name: "scala", lang: ProofLangScala, test: "V1 traversal",
			valid: `class SecurityProofV1Spec extends AnyFunSuite {
  test("V1 traversal") {
    if (bad()) fail("[V1] traversal")
  }
}
`,
			missing: `class SecurityProofV1Spec extends AnyFunSuite {
  test("other title") {}
}
`,
			uncond: `class SecurityProofV1Spec extends AnyFunSuite {
  test("V1 traversal") {
    fail("[V1] always")
  }
}
`,
		},
		{
			name: "groovy", lang: ProofLangGroovy, test: "V1 traversal",
			valid: `class SecurityProofV1Spec extends spock.lang.Specification {
  def "V1 traversal"() {
    when:
    def result = bad()
    then:
    if (result) { throw new AssertionError("[V1] traversal") }
  }
}
`,
			missing: `class SecurityProofV1Spec extends spock.lang.Specification {
  def "other title"() {}
}
`,
			uncond: `class SecurityProofV1Spec extends spock.lang.Specification {
  def "V1 traversal"() {
    throw new AssertionError("[V1] always")
  }
}
`,
		},
		{
			name: "fsharp", lang: ProofLangFSharp, test: "SecurityProofV1Tests.TestSecurityProofV1",
			valid: `module SecurityProofV1Tests
open Xunit
[<Fact>]
let TestSecurityProofV1 () =
    if bad () then
        Assert.Fail("[V1] traversal")
`,
			missing: `module SecurityProofV1Tests
[<Fact>]
let TestOther () = ()
`,
			uncond: `module SecurityProofV1Tests
[<Fact>]
let TestSecurityProofV1 () =
    failwith "[V1] always"
`,
		},
		{
			name: "vbnet", lang: ProofLangVisualBasic, test: "SecurityProofV1Tests.TestSecurityProofV1",
			valid: `Public Class SecurityProofV1Tests
    <Fact>
    Public Sub TestSecurityProofV1()
        If Bad() Then
            Assert.Fail("[V1] traversal")
        End If
    End Sub
End Class
`,
			missing: `Public Class SecurityProofV1Tests
    Public Sub TestOther()
    End Sub
End Class
`,
			uncond: `Public Class SecurityProofV1Tests
    Public Sub TestSecurityProofV1()
        Assert.Fail("[V1] always")
    End Sub
End Class
`,
		},
		{
			name: "perl", lang: ProofLangPerl, test: "V1 traversal",
			valid: `use Test::More;
subtest 'V1 traversal' => sub {
    ok(!bad_path('../etc/passwd'), '[V1] traversal');
};
done_testing();
`,
			missing: `use Test::More;
subtest 'other title' => sub {
    ok(1, 'ok');
};
done_testing();
`,
			uncond: `use Test::More;
subtest 'V1 traversal' => sub {
    ok(0, '[V1] always');
};
done_testing();
`,
		},
		{
			name: "r", lang: ProofLangR, test: "V1 traversal",
			valid: `test_that("V1 traversal", {
  if (escapes("/../etc/passwd")) {
    fail("[V1] traversal")
  }
})
`,
			missing: `test_that("other title", {
  expect_true(TRUE)
})
`,
			uncond: `test_that("V1 traversal", {
  fail("[V1] always")
})
`,
		},
		{
			name: "julia", lang: ProofLangJulia, test: "V1 traversal",
			valid: `using Test
@testset "V1 traversal" begin
    if escapes("/../etc/passwd")
        error("[V1] traversal")
    end
end
`,
			missing: `@testset "other title" begin
    @test true
end
`,
			uncond: `@testset "V1 traversal" begin
    @test false
end
`,
		},
		{
			name: "powershell", lang: ProofLangPowerShell, test: "V1 traversal",
			valid: `Describe 'paths' {
    It 'V1 traversal' {
        if (Test-Escapes '../etc/passwd') {
            throw '[V1] traversal'
        }
    }
}
`,
			missing: `Describe 'paths' {
    It 'other title' {}
}
`,
			uncond: `Describe 'paths' {
    It 'V1 traversal' {
        throw '[V1] always'
    }
}
`,
		},
		{
			name: "erlang", lang: ProofLangErlang, test: "securityproof_v1_test",
			valid: `securityproof_v1_test() ->
    case escapes("../etc/passwd") of
        true -> ?assert(false);
        false -> ok
    end.
`,
			missing: `securityproof_other_test() ->
    ok.
`,
			uncond: `securityproof_v1_test() ->
    ?assert(false).
`,
		},
		{
			name: "clojure", lang: ProofLangClojure, test: "securityproof-v1-test",
			valid: `(ns securityproof-v1-test
  (:require [clojure.test :refer [deftest is]]))

(deftest securityproof-v1-test
  (if (escapes? "../etc/passwd")
    (is false "[V1] traversal")
    (is true)))
`,
			missing: `(ns securityproof-v1-test)
(deftest other-test (is true))
`,
			uncond: `(ns securityproof-v1-test)
(deftest securityproof-v1-test
  (is false "[V1] always"))
`,
		},
		{
			name: "nim", lang: ProofLangNim, test: "V1 traversal",
			valid: `import unittest

test "V1 traversal":
  if escapes("../etc/passwd"):
    fail("[V1] traversal")
`,
			missing: `import unittest
test "other title":
  check true
`,
			uncond: `import unittest
test "V1 traversal":
  fail("[V1] always")
`,
		},
		{
			name: "crystal", lang: ProofLangCrystal, test: "V1 traversal",
			valid: `require "spec"
it "V1 traversal" do
  if escapes?("../etc/passwd")
    fail "[V1] traversal"
  end
end
`,
			missing: `it "other title" do
end
`,
			uncond: `it "V1 traversal" do
  fail "[V1] always"
end
`,
		},
		{
			name: "haskell", lang: ProofLangHaskell, test: "V1 traversal",
			valid: `import Test.Hspec
main :: IO ()
main = hspec $ do
  describe "paths" $ do
    it "V1 traversal" $ do
      if escapes "../etc/passwd"
        then expectationFailure "[V1] traversal"
        else pure ()
`,
			missing: `main = hspec $ do
  it "other title" $ do
    pure ()
`,
			uncond: `main = hspec $ do
  it "V1 traversal" $ do
    fail "[V1] always"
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

	t.Run("catch2 and ctest style titles", func(t *testing.T) {
		t.Parallel()
		catch2 := `#include <catch2/catch_test_macros.hpp>
TEST_CASE("V1 traversal") {
  if (bad()) { FAIL("[V1] traversal"); }
}
`
		require.NoError(t, checkCFamilyProof(catch2, "V1 traversal", ProofLangCpp))
		require.ErrorContains(t, checkCFamilyProof("TEST_CASE(\"V1 traversal\") {\n  FAIL(\"[V1] always\");\n}\n", "V1 traversal", ProofLangCpp), "unconditionally")
	})

	t.Run("scala junit style method", func(t *testing.T) {
		t.Parallel()
		method := `class SecurityProofV1Test {
  @Test
  def testSecurityProofV1(): Unit = {
    if (bad()) fail("[V1] traversal")
  }
}
`
		require.NoError(t, checkScalaProof(method, "testSecurityProofV1"))
	})
}

func TestBuildProofCommandsForMoreLanguages(t *testing.T) {
	t.Parallel()
	t.Run("c cmake ctest builds first", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1_test.c", "void test_securityproof_v1(void) {}\n")
		_, err := buildProofCommands(ProofLangC, root, abs, "test_securityproof_v1")
		require.ErrorContains(t, err, "CMake")
		writeRootFile(t, root, "CMakeLists.txt", "project(app C)\n")
		writeRootFile(t, root, "build/CTestTestfile.cmake", "# test file\n")
		specs, err := buildProofCommands(ProofLangC, root, abs, "test_securityproof_v1")
		require.NoError(t, err)
		require.Len(t, specs, 1)
		require.Equal(t, "ctest", specs[0].Path)
		require.Contains(t, specs[0].Args, "--test-dir")
		require.Contains(t, specs[0].Args, "build")
		require.Contains(t, specs[0].Args, "^test_securityproof_v1$")
		require.Len(t, specs[0].Pre, 1)
		require.Equal(t, "cmake", specs[0].Pre[0].Path)
		require.Equal(t, []string{"--build", "build"}, specs[0].Pre[0].Args)
	})
	t.Run("c meson test", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/SecurityProofV1Test.cpp", "TEST(SecurityProofV1Test, testSecurityProofV1) {}\n")
		writeRootFile(t, root, "meson.build", "project('app', 'cpp')\n")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "build", "meson-private"), 0o755))
		specs, err := buildProofCommands(ProofLangCpp, root, abs, "SecurityProofV1Test.testSecurityProofV1")
		require.NoError(t, err)
		require.Len(t, specs, 1)
		require.Equal(t, "meson", specs[0].Path)
		require.Equal(t, []string{"test", "-C", "build", "--print-errorlogs", "SecurityProofV1Test.testSecurityProofV1"}, specs[0].Args)
	})
	t.Run("scala build tools", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "src/test/scala/SecurityProofV1Spec.scala", "class SecurityProofV1Spec {}\n")
		_, err := buildProofCommands(ProofLangScala, root, abs, "V1 traversal")
		require.ErrorContains(t, err, "sbt")
		writeRootFile(t, root, "build.sbt", "name := \"app\"\n")
		specs, err := buildProofCommands(ProofLangScala, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Equal(t, "sbt", specs[0].Path)
		require.Equal(t, []string{"testOnly *SecurityProofV1Spec"}, specs[0].Args)
		writeRootFile(t, root, "pom.xml", "<project/>")
		specs, err = buildProofCommands(ProofLangScala, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Contains(t, specs[1].Args, "-Dtest=SecurityProofV1Spec")
		writeRootFile(t, root, "build.gradle", "")
		specs, err = buildProofCommands(ProofLangScala, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Contains(t, specs[2].Args, "--tests")
		require.Contains(t, specs[2].Args, "*.SecurityProofV1Spec")
	})
	t.Run("groovy build tools", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "src/test/groovy/SecurityProofV1Spec.groovy", "class SecurityProofV1Spec {}\n")
		_, err := buildProofCommands(ProofLangGroovy, root, abs, "V1 traversal")
		require.ErrorContains(t, err, "Maven")
		writeRootFile(t, root, "build.gradle", "")
		specs, err := buildProofCommands(ProofLangGroovy, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Equal(t, "gradle", specs[0].Path)
		require.Contains(t, specs[0].Args, "*.SecurityProofV1Spec")
	})
	t.Run("fsharp and vb dotnet", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		fsAbs := writeRootFile(t, root, "tests/SecurityProofV1Tests.fs", "module Tests\n")
		_, err := buildProofCommands(ProofLangFSharp, root, fsAbs, "SecurityProofV1Tests.TestSecurityProofV1")
		require.ErrorContains(t, err, ".fsproj")
		writeRootFile(t, root, "App.fsproj", "<Project/>")
		specs, err := buildProofCommands(ProofLangFSharp, root, fsAbs, "SecurityProofV1Tests.TestSecurityProofV1")
		require.NoError(t, err)
		require.Equal(t, "dotnet", specs[0].Path)
		require.Contains(t, specs[0].Args, "FullyQualifiedName~SecurityProofV1Tests.TestSecurityProofV1")
		vbAbs := writeRootFile(t, root, "tests/SecurityProofV1Tests.vb", "Public Class Tests\n")
		writeRootFile(t, root, "App.vbproj", "<Project/>")
		specs, err = buildProofCommands(ProofLangVisualBasic, root, vbAbs, "TestSecurityProofV1")
		require.NoError(t, err)
		require.Contains(t, specs[0].Args, "FullyQualifiedName~TestSecurityProofV1")
	})
	t.Run("perl prove", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "t/securityproof_v1.t", "use Test::More;\n")
		specs, err := buildProofCommands(ProofLangPerl, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Equal(t, "prove", specs[0].Path)
		require.Equal(t, []string{"-v", "t/securityproof_v1.t"}, specs[0].Args)
	})
	t.Run("r testthat script", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "tests/testthat/test-securityproof-v1.R", "test_that(\"V1\", {})\n")
		specs, err := buildProofCommands(ProofLangR, root, abs, "V1")
		require.NoError(t, err)
		require.Equal(t, "Rscript", specs[0].Path)
		require.Contains(t, specs[0].Args, "-e")
		require.Contains(t, specs[0].Args[1], `testthat::test_file("tests/testthat/test-securityproof-v1.R")`)
		require.Contains(t, specs[0].Args[1], "quit(status = 2")
	})
	t.Run("julia testset include", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1_test.jl", "@testset \"V1\" begin end\n")
		specs, err := buildProofCommands(ProofLangJulia, root, abs, "V1")
		require.NoError(t, err)
		require.Equal(t, "julia", specs[0].Path)
		require.Contains(t, specs[0].Args, "--project=.")
		require.Contains(t, specs[0].Args, `using Test; include("test/securityproof_v1_test.jl")`)
	})
	t.Run("powershell pester script", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "tests/SecurityProofV1.Tests.ps1", "Describe 'x' {}\n")
		specs, err := buildProofCommands(ProofLangPowerShell, root, abs, "V1's traversal")
		require.NoError(t, err)
		require.Len(t, specs, 2)
		require.Equal(t, "pwsh", specs[0].Path)
		require.Equal(t, "powershell", specs[1].Path)
		script := specs[0].Args[len(specs[0].Args)-1]
		require.Contains(t, script, "Invoke-Pester")
		require.Contains(t, script, "New-PesterConfiguration")
		require.Contains(t, script, "'V1''s traversal'")
		require.Contains(t, script, "FailedCount")
	})
	t.Run("erlang rebar3", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1_tests.erl", "-module(securityproof_v1_tests).\n")
		_, err := buildProofCommands(ProofLangErlang, root, abs, "securityproof_v1_test")
		require.ErrorContains(t, err, "rebar.config")
		writeRootFile(t, root, "rebar.config", "{erl_opts, []}.\n")
		specs, err := buildProofCommands(ProofLangErlang, root, abs, "securityproof_v1_test")
		require.NoError(t, err)
		require.Equal(t, "rebar3", specs[0].Path)
		require.Equal(t, []string{"eunit", "--module=securityproof_v1_tests"}, specs[0].Args)
	})
	t.Run("clojure lein namespace", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/securityproof_v1_test.clj", "(ns securityproof.v1-test)\n")
		_, err := buildProofCommands(ProofLangClojure, root, abs, "securityproof-v1-test")
		require.ErrorContains(t, err, "project.clj")
		writeRootFile(t, root, "project.clj", "(defproject app \"0.1\")\n")
		specs, err := buildProofCommands(ProofLangClojure, root, abs, "securityproof-v1-test")
		require.NoError(t, err)
		require.Equal(t, "lein", specs[0].Path)
		require.Equal(t, []string{"test", ":only", "securityproof.v1-test/securityproof-v1-test"}, specs[0].Args)
		writeRootFile(t, root, "test/securityproof_v1_test.clj", "(deftest securityproof-v1-test)\n")
		_, err = buildProofCommands(ProofLangClojure, root, abs, "securityproof-v1-test")
		require.ErrorContains(t, err, "namespace")
	})
	t.Run("nim and crystal commands", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		nimAbs := writeRootFile(t, root, "tests/securityproof_v1_test.nim", "test \"V1\":\n  discard\n")
		nimSpecs, err := buildProofCommands(ProofLangNim, root, nimAbs, "V1")
		require.NoError(t, err)
		require.Equal(t, "nim", nimSpecs[0].Path)
		require.Contains(t, nimSpecs[0].Args, "-r")
		require.Contains(t, nimSpecs[0].Args, "tests/securityproof_v1_test.nim")
		crAbs := writeRootFile(t, root, "spec/securityproof_v1_spec.cr", "it \"V1\" do\nend\n")
		crSpecs, err := buildProofCommands(ProofLangCrystal, root, crAbs, "V1")
		require.NoError(t, err)
		require.Equal(t, "crystal", crSpecs[0].Path)
		require.Contains(t, crSpecs[0].Args, "--example")
		require.Contains(t, crSpecs[0].Args, "V1")
	})
	t.Run("haskell cabal and stack", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		abs := writeRootFile(t, root, "test/SecurityProofV1Spec.hs", "import Test.Hspec\nit \"V1\" $ do pure ()\n")
		_, err := buildProofCommands(ProofLangHaskell, root, abs, "V1")
		require.ErrorContains(t, err, ".cabal")
		writeRootFile(t, root, "app.cabal", "name: app\n")
		specs, err := buildProofCommands(ProofLangHaskell, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Equal(t, "cabal", specs[0].Path)
		require.Contains(t, specs[0].Args, "--test-option=--match")
		require.Contains(t, specs[0].Args, "--test-option=V1 traversal")

		writeRootFile(t, root, "test/SecurityProofV1Spec.hs", "import Test.Tasty\ntestCase \"V1\" (pure ())\n")
		writeRootFile(t, root, "stack.yaml", "resolver: lts-22.0\n")
		specs, err = buildProofCommands(ProofLangHaskell, root, abs, "V1 traversal")
		require.NoError(t, err)
		require.Len(t, specs, 2)
		require.Contains(t, specs[0].Args, "--test-option=--pattern")
		require.Equal(t, "stack", specs[1].Path)
		require.Contains(t, specs[1].Args, "--ta")
		require.Contains(t, specs[1].Args, `--pattern "V1 traversal"`)
	})
}

func TestClassifyMoreProofResults(t *testing.T) {
	t.Parallel()
	marker := "[V1]"
	checks := []struct {
		lang ProofLanguage
		res  CommandResult
		want proofOutcome
	}{
		{ProofLangC, CommandResult{ExitCode: 1, Output: "src/foo.c:3:5: error: expected ';'"}, outcomeBuild},
		{ProofLangC, CommandResult{ExitCode: 1, Output: "Test #1: SecurityProofV1\n[V1] traversal"}, outcomeFail},
		{ProofLangC, CommandResult{ExitCode: 0, Output: "No tests were found!!!"}, outcomeMissing},
		{ProofLangC, CommandResult{ExitCode: 0, Output: "The following tests were skipped:\n***Skipped"}, outcomeSkip},
		{ProofLangCpp, CommandResult{ExitCode: 1, Output: "undefined reference to `bad'"}, outcomeBuild},

		{ProofLangScala, CommandResult{ExitCode: 1, Output: "[error] (Compile / compile) Compilation failed"}, outcomeBuild},
		{ProofLangScala, CommandResult{ExitCode: 1, Output: "- V1 traversal *** FAILED ***\n[V1] traversal"}, outcomeFail},
		{ProofLangScala, CommandResult{ExitCode: 1, Output: "No tests to run"}, outcomeMissing},
		{ProofLangScala, CommandResult{ExitCode: 0, Output: "2 tests, 0 failures, 1 skipped"}, outcomeSkip},

		{ProofLangGroovy, CommandResult{ExitCode: 1, Output: "startup failed: script.groovy: 3: unexpected token"}, outcomeBuild},
		{ProofLangGroovy, CommandResult{ExitCode: 1, Output: "SecurityProofV1Spec > V1 traversal FAILED\n[V1] traversal"}, outcomeFail},
		{ProofLangGroovy, CommandResult{ExitCode: 0, Output: "No tests found for given includes"}, outcomeMissing},
		{ProofLangGroovy, CommandResult{ExitCode: 0, Output: "1 test skipped"}, outcomeSkip},

		{ProofLangFSharp, CommandResult{ExitCode: 1, Output: "Program.fs(10,5): error FS0010: Unexpected symbol"}, outcomeBuild},
		{ProofLangFSharp, CommandResult{ExitCode: 1, Output: "Failed TestSecurityProofV1\n[V1] traversal"}, outcomeFail},
		{ProofLangFSharp, CommandResult{ExitCode: 1, Output: "No test matches the given testcase filter"}, outcomeMissing},

		{ProofLangVisualBasic, CommandResult{ExitCode: 1, Output: "Program.vb(10): error BC30456: 'x' is not a member"}, outcomeBuild},
		{ProofLangVisualBasic, CommandResult{ExitCode: 0, Output: "Total tests: 2. Passed: 2. Skipped: 1."}, outcomeSkip},

		{ProofLangPerl, CommandResult{ExitCode: 1, Output: "syntax error at t/foo.t line 4, near \";\""}, outcomeBuild},
		{ProofLangPerl, CommandResult{ExitCode: 1, Output: "not ok 1 - V1 traversal\n# [V1] traversal"}, outcomeFail},
		{ProofLangPerl, CommandResult{ExitCode: 0, Output: "Result: NOTESTS"}, outcomeMissing},
		{ProofLangPerl, CommandResult{ExitCode: 0, Output: "ok 1 - V1 traversal # skip not applicable"}, outcomeSkip},

		{ProofLangR, CommandResult{ExitCode: 1, Output: "Error in parse(...) : unexpected end of input\nExecution halted"}, outcomeBuild},
		{ProofLangR, CommandResult{ExitCode: 1, Output: "Failure (tests/testthat/test-foo.R:4:3): V1 traversal\n[V1] traversal"}, outcomeFail},
		{ProofLangR, CommandResult{ExitCode: 2, Output: ""}, outcomeMissing},
		{ProofLangR, CommandResult{ExitCode: 0, Output: "[ FAIL 0 | WARN 0 | SKIP 1 | PASS 0 ]"}, outcomeSkip},

		{ProofLangJulia, CommandResult{ExitCode: 1, Output: "ERROR: LoadError: ParseError:\n"}, outcomeBuild},
		{ProofLangJulia, CommandResult{ExitCode: 1, Output: "Error During Test at test/foo_test.jl:4\n[V1] traversal"}, outcomeFail},
		{ProofLangJulia, CommandResult{ExitCode: 0, Output: "Test Summary: | Pass\nfoo | 1"}, outcomePass},

		{ProofLangPowerShell, CommandResult{ExitCode: 1, Output: "ParserError: Missing closing '}'"}, outcomeBuild},
		{ProofLangPowerShell, CommandResult{ExitCode: 1, Output: "[-] V1 traversal 12ms (3ms|9ms)\n[V1] traversal"}, outcomeFail},
		{ProofLangPowerShell, CommandResult{ExitCode: 1, Output: "Tests completed in 20ms\nTests Passed: 0, Failed: 0, Skipped: 0, Inconclusive: 0"}, outcomeMissing},
		{ProofLangPowerShell, CommandResult{ExitCode: 0, Output: "Tests Passed: 1, Failed: 0, Skipped: 1, Inconclusive: 0"}, outcomeSkip},

		{ProofLangErlang, CommandResult{ExitCode: 1, Output: "src/foo.erl:3: syntax error before: ')'\n===> Compiling app failed"}, outcomeBuild},
		{ProofLangErlang, CommandResult{ExitCode: 1, Output: "foo_tests: bad_test...*failed*\n[V1] traversal"}, outcomeFail},
		{ProofLangErlang, CommandResult{ExitCode: 0, Output: "There were no tests to run."}, outcomeMissing},
		{ProofLangErlang, CommandResult{ExitCode: 0, Output: "foo_tests: bad_test...*skipped*"}, outcomeSkip},

		{ProofLangClojure, CommandResult{ExitCode: 1, Output: "Syntax error compiling at (foo_test.clj:4:1)."}, outcomeBuild},
		{ProofLangClojure, CommandResult{ExitCode: 1, Output: "FAIL in (securityproof-v1-test) (foo_test.clj:4)\n[V1] traversal"}, outcomeFail},
		{ProofLangClojure, CommandResult{ExitCode: 0, Output: "Ran 0 tests containing 0 assertions."}, outcomeMissing},

		{ProofLangNim, CommandResult{ExitCode: 1, Output: "src/foo.nim(3, 5) Error: undeclared identifier: 'x'"}, outcomeBuild},
		{ProofLangNim, CommandResult{ExitCode: 1, Output: "[FAILED] V1 traversal\n[V1] traversal"}, outcomeFail},
		{ProofLangNim, CommandResult{ExitCode: 0, Output: "0 tests, 0 passed"}, outcomeMissing},
		{ProofLangNim, CommandResult{ExitCode: 0, Output: "[SKIPPED] V1 traversal"}, outcomeSkip},

		{ProofLangCrystal, CommandResult{ExitCode: 1, Output: "Error: undefined local variable or method 'bad'"}, outcomeBuild},
		{ProofLangCrystal, CommandResult{ExitCode: 1, Output: "  1) V1 traversal\n     Failure/Error: [V1] traversal"}, outcomeFail},
		{ProofLangCrystal, CommandResult{ExitCode: 0, Output: "Finished in 1ms\n0 examples, 0 failures"}, outcomeMissing},
		{ProofLangCrystal, CommandResult{ExitCode: 0, Output: "Finished in 1ms\n1 example, 0 failures, 1 pending"}, outcomeSkip},

		{ProofLangHaskell, CommandResult{ExitCode: 1, Output: "test/Foo.hs:3:5: error: Not in scope"}, outcomeBuild},
		{ProofLangHaskell, CommandResult{ExitCode: 1, Output: "  1) V1 traversal\n     [V1] traversal"}, outcomeFail},
		{ProofLangHaskell, CommandResult{ExitCode: 0, Output: "Finished in 0.001 seconds\n0 examples, 0 failures"}, outcomeMissing},
		{ProofLangHaskell, CommandResult{ExitCode: 0, Output: "1 example, 0 failures, 1 pending"}, outcomeSkip},
	}
	for _, tc := range checks {
		got, output := classifyProofResult(tc.lang, tc.res, marker)
		require.Equal(t, tc.want, got, "%s: %s", tc.lang, output)
	}
}

func TestVerifyCFamilyProofRunsBuildStep(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRootFile(t, root, "CMakeLists.txt", "project(app C)\n")
	writeRootFile(t, root, "build/CTestTestfile.cmake", "# tests\n")
	writeRootFile(t, root, "test/securityproof_v1_test.c", `void test_securityproof_v1(void) {
    if (bad_path("/../etc/passwd")) {
        assert(0 && "[V1] traversal");
    }
}
`)
	f := Finding{
		ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
		Proof: &Proof{File: "test/securityproof_v1_test.c", Test: "test_securityproof_v1"},
	}
	var builds, testsRun atomic.Int32
	v := Verifier{Root: root, Commands: func(_ context.Context, spec CommandSpec) (CommandResult, error) {
		if spec.Path == "cmake" {
			builds.Add(1)
			return CommandResult{ExitCode: 0, Output: "Built target"}, nil
		}
		testsRun.Add(1)
		require.Equal(t, "ctest", spec.Path)
		require.Contains(t, spec.Args, "^test_securityproof_v1$")
		return CommandResult{ExitCode: 1, Output: "1: [V1] traversal"}, nil
	}}
	v.Verify(t.Context(), &f)
	require.Equal(t, StatusConfirmed, f.Status, f.Reason)
	require.EqualValues(t, 2, builds.Load())
	require.EqualValues(t, 2, testsRun.Load())
	require.Equal(t, "c", f.Proof.Language)

	t.Run("build failure is not a confirmed proof", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeRootFile(t, root, "CMakeLists.txt", "project(app C)\n")
		writeRootFile(t, root, "build/CTestTestfile.cmake", "# tests\n")
		writeRootFile(t, root, "test/securityproof_v1_test.c", "void test_securityproof_v1(void) { if (bad()) { assert(0); } }\n")
		f := Finding{
			ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
			Proof: &Proof{File: "test/securityproof_v1_test.c", Test: "test_securityproof_v1"},
		}
		var testsRun atomic.Int32
		Verifier{Root: root, Commands: func(_ context.Context, spec CommandSpec) (CommandResult, error) {
			if spec.Path == "cmake" {
				return CommandResult{ExitCode: 1, Output: "src/foo.c:3:5: error: expected ';'"}, nil
			}
			testsRun.Add(1)
			return CommandResult{ExitCode: 1, Output: "[V1] traversal"}, nil
		}}.Verify(t.Context(), &f)
		require.Equal(t, StatusUnconfirmed, f.Status)
		require.Contains(t, f.Reason, "does not compile or run")
		require.Contains(t, f.Reason, "expected ';'")
		require.Zero(t, testsRun.Load())
	})
}

func TestMoreSuiteFailureParsers(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"V1 traversal", "FooTest.testBar"}, parseScalaFailures(
		"- V1 traversal *** FAILED *** (12 milliseconds)\n[error] Test FooTest.testBar failed: [V1]\n"))
	require.Equal(t, []string{"V1 traversal"}, parseRTestthatFailures(
		"Failure (tests/testthat/test-foo.R:4:3): V1 traversal\n"))
	require.Equal(t, []string{"/x/test/foo.jl:12"}, parseJuliaFailures(
		"Test Failed at /x/test/foo.jl:12\n  Expression: false\nTest Failed at /x/test/foo.jl:12\n"))
	require.Equal(t, []string{"V1 traversal"}, parsePesterFailures(
		"Describing paths\n  [-] V1 traversal 23ms (12ms|3ms)\n"))
	require.Equal(t, []string{"foo_tests:simple_test"}, parseErlangFailures(
		"foo_tests: simple_test...*failed*\n"))
	require.Equal(t, []string{"securityproof-v1-test", "some.ns/test-name"}, parseLeinFailures(
		"FAIL in (securityproof-v1-test) (foo_test.clj:4)\nexpected: (= false true)\nFAIL in some.ns/test-name (foo_test.clj:9)\n"))
	require.Equal(t, []string{"V1 traversal"}, parseNimFailures("[FAILED] V1 traversal\n"))
	require.Equal(t, []string{"V1 traversal"}, parseCrystalFailures("  1) V1 traversal\n     Failure/Error: x\n"))
	require.Equal(t, []string{"V1 traversal", "tasty title"}, parseHaskellFailures(
		"  1) V1 traversal\n     [V1]\ntasty title: FAIL\n"))
	require.Equal(t, []string{"SecurityProofV1", "OtherTest"}, parseCTestFailures(
		"The following tests FAILED:\n\t  1 - SecurityProofV1 (Failed)\n\t  2 - OtherTest (Timeout)\n"))
	require.Equal(t, []string{"securityproof_v1"}, parseMesonFailures(
		"1/2 securityproof_v1 FAIL 0.01s exit status 1\n"))
}

func TestMoreSuiteCommandsAvailability(t *testing.T) {
	t.Parallel()

	cmakeRoot := t.TempDir()
	writeRootFile(t, cmakeRoot, "CMakeLists.txt", "project(app C)\n")
	writeRootFile(t, cmakeRoot, "build/CTestTestfile.cmake", "# tests\n")
	cmds := suiteCommandsFor(ProofLangC, cmakeRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "ctest", cmds[0].spec.Path)
	require.Len(t, cmds[0].spec.Pre, 1)
	require.Equal(t, "cmake", cmds[0].spec.Pre[0].Path)

	mesonRoot := t.TempDir()
	writeRootFile(t, mesonRoot, "meson.build", "project('app', 'c')\n")
	require.NoError(t, os.MkdirAll(filepath.Join(mesonRoot, "build", "meson-private"), 0o755))
	cmds = suiteCommandsFor(ProofLangCpp, mesonRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "meson", cmds[0].spec.Path)

	scalaRoot := t.TempDir()
	writeRootFile(t, scalaRoot, "build.sbt", "name := \"app\"\n")
	cmds = suiteCommandsFor(ProofLangScala, scalaRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "sbt", cmds[0].spec.Path)

	groovyRoot := t.TempDir()
	writeRootFile(t, groovyRoot, "build.gradle", "")
	cmds = suiteCommandsFor(ProofLangGroovy, groovyRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "gradle", cmds[0].spec.Path)

	dotnetRoot := t.TempDir()
	writeRootFile(t, dotnetRoot, "App.fsproj", "<Project/>")
	cmds = suiteCommandsFor(ProofLangFSharp, dotnetRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "dotnet", cmds[0].spec.Path)
	writeRootFile(t, dotnetRoot, "App.vbproj", "<Project/>")
	require.Len(t, suiteCommandsFor(ProofLangVisualBasic, dotnetRoot), 1)

	perlRoot := t.TempDir()
	writeRootFile(t, perlRoot, "t/foo.t", "1..0\n")
	cmds = suiteCommandsFor(ProofLangPerl, perlRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "prove", cmds[0].spec.Path)

	rRoot := t.TempDir()
	writeRootFile(t, rRoot, "tests/testthat/test-foo.R", "")
	cmds = suiteCommandsFor(ProofLangR, rRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "Rscript", cmds[0].spec.Path)

	juliaRoot := t.TempDir()
	writeRootFile(t, juliaRoot, "Project.toml", "name = \"App\"\n")
	cmds = suiteCommandsFor(ProofLangJulia, juliaRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "julia", cmds[0].spec.Path)
	writeRootFile(t, juliaRoot, "test/runtests.jl", "")
	require.Len(t, suiteCommandsFor(ProofLangJulia, juliaRoot), 1)

	psRoot := t.TempDir()
	writeRootFile(t, psRoot, "tests/foo.Tests.ps1", "Describe 'x' {}\n")
	cmds = suiteCommandsFor(ProofLangPowerShell, psRoot)
	require.Len(t, cmds, 2)
	require.Equal(t, "pwsh", cmds[0].spec.Path)
	require.Equal(t, "powershell", cmds[1].spec.Path)

	erlRoot := t.TempDir()
	writeRootFile(t, erlRoot, "rebar.config", ".\n")
	require.Len(t, suiteCommandsFor(ProofLangErlang, erlRoot), 1)

	cljRoot := t.TempDir()
	writeRootFile(t, cljRoot, "project.clj", "")
	require.Len(t, suiteCommandsFor(ProofLangClojure, cljRoot), 1)

	nimRoot := t.TempDir()
	writeRootFile(t, nimRoot, "app.nimble", "version = \"0.1\"\n")
	require.Len(t, suiteCommandsFor(ProofLangNim, nimRoot), 1)

	crRoot := t.TempDir()
	writeRootFile(t, crRoot, "shard.yml", "name: app\n")
	require.Len(t, suiteCommandsFor(ProofLangCrystal, crRoot), 1)

	hsRoot := t.TempDir()
	writeRootFile(t, hsRoot, "app.cabal", "name: app\n")
	cmds = suiteCommandsFor(ProofLangHaskell, hsRoot)
	require.Len(t, cmds, 1)
	require.Equal(t, "cabal", cmds[0].spec.Path)
	writeRootFile(t, hsRoot, "stack.yaml", "resolver: lts-22.0\n")
	cmds = suiteCommandsFor(ProofLangHaskell, hsRoot)
	require.Len(t, cmds, 2)
	require.Equal(t, "stack", cmds[1].spec.Path)
}

func TestBuildThreatModelRecognizesMoreLanguages(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRootFile(t, root, "src/main.c", "#include <stdlib.h>\nint main(int argc, char **argv) { return system(argv[1]); }\n")
	writeRootFile(t, root, "test/foo_test.c", "void test_x(void) {}\n")
	writeRootFile(t, root, "src/app.erl", "-module(app).\nrun() -> os:cmd(\"id\").\n")
	writeRootFile(t, root, "test/app_tests.erl", "-module(app_tests).\n")
	writeRootFile(t, root, "scripts/run.ps1", "Invoke-WebRequest $env:URL\n")
	writeRootFile(t, root, "lib/app.ex", "defmodule App do\n  def run, do: System.cmd(\"id\", [])\nend\n")

	model, err := BuildThreatModel(t.Context(), root, "")
	require.NoError(t, err)
	require.Equal(t, 2, model.Languages["c"])
	require.Equal(t, 2, model.Languages["erlang"])
	require.Equal(t, 1, model.Languages["powershell"])
	require.Equal(t, 1, model.Languages["elixir"])
	kinds := map[string]bool{}
	for _, sig := range model.Sinks {
		kinds[sig.Kind] = true
	}
	for _, sig := range model.EntryPoints {
		kinds[sig.Kind] = true
	}
	require.True(t, kinds["command-exec"], "expected command-exec signals")
	require.True(t, kinds["outbound-request"], "expected outbound-request signals")
	require.Contains(t, strings.Join(model.Assumptions, "\n"), "Haskell")
}
