package securityaudit

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSuiteFailureParsers(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"app/test_a.py::test_one", "app/test_b.py::test_two"}, parsePytestFailures(
		"FAILED app/test_a.py::test_one - AssertionError: boom\n"+
			"ERROR app/test_b.py::test_two - fixture error\n"+
			"1 failed, 1 error\n"))
	require.Equal(t, []string{"test_one (test_mod.T)"}, parseUnittestFailures(
		"FAIL: test_one (test_mod.T)\nTraceback...\n"))
	require.Equal(t, []string{"suite > rejects traversal"}, parseJSSuiteReport(`{"testResults":[{"assertionResults":[
		{"fullName":"suite > rejects traversal","status":"failed"},
		{"fullName":"suite > accepts safe input","status":"passed"}]}]}`))
	require.Equal(t, []string{"TestFoo#test_bar"}, parseMinitestFailures(
		"Failure:\nTestFoo#test_bar [test/foo_test.rb:4]:\nexpected: true\n"))
	require.Equal(t, []string{"Tests\\FooTest::testBar"}, parsePHPUnitFailures(
		"1) Tests\\FooTest::testBar\nFailed asserting that false is true.\n"))
	require.Equal(t, []string{"FooTest > rejects traversal ()"}, parseGradleFailures(
		"FooTest > rejects traversal () FAILED\n"))
	require.Equal(t, []string{"FooTest.testBar"}, parseMavenFailures(
		"[ERROR]   FooTest.testBar:12 expected:<true> but was:<false>\n"))
	require.Equal(t, []string{"test_securityproof_v1"}, parseRustFailures(
		"test test_securityproof_v1 ... FAILED\n"))
	require.Equal(t, []string{"App.Tests.RejectsTraversal"}, parseDotnetFailures(
		"  Failed App.Tests.RejectsTraversal [12 ms]\n"))
	require.Equal(t, []string{"V1 proof"}, parseNodeTestFailures(
		"TAP version 13\n    not ok 2 - V1 proof\n"))
	require.Equal(t, []string{"rejects traversal"}, parseRspecSuiteReport(`{"examples":[
		{"full_description":"rejects traversal","status":"failed"},
		{"full_description":"accepts safe input","status":"passed"}]}`))
}

func TestFilterSuiteFailuresIgnoresProofTests(t *testing.T) {
	t.Parallel()
	ignore := map[string]bool{"test_securityproof_v1": true}
	got := filterSuiteFailures([]string{
		"app/test_proof.py::test_securityproof_v1",
		"app/test_other.py::test_other",
	}, ignore)
	require.False(t, got["app/test_proof.py::test_securityproof_v1"])
	require.True(t, got["app/test_other.py::test_other"])
	require.Len(t, got, 1)
}
