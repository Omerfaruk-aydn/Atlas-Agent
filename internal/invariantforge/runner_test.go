package invariantforge

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParsePytestCRLF(t *testing.T) {
	t.Parallel()

	stdout := "F..\r\n" +
		"=========================== short test summary info ===========================\r\n" +
		"PASSED test_textutil.py::test_normalize\r\n" +
		"PASSED test_textutil_forge.py::test_forge_no_exception[0]\r\n" +
		"FAILED test_textutil_forge.py::test_forge_idempotent - AssertionError: assert 'a  b' == 'a b'\r\n" +
		"1 failed, 2 passed in 0.12s\r\n"

	var res RunResult
	parsePytest(&res, stdout, 1)

	require.False(t, res.BuildFailed)
	require.ElementsMatch(t, []string{"test_textutil_forge.py::test_forge_idempotent"}, res.Failed)
	require.ElementsMatch(t, []string{
		"test_textutil.py::test_normalize",
		"test_textutil_forge.py::test_forge_no_exception",
	}, res.Passed)

	// Direct regex matching against raw CRLF output must also work.
	matches := pytestLineRE.FindAllStringSubmatch(stdout, -1)
	require.Len(t, matches, 3)
}

func TestParsePytestErrorCRLF(t *testing.T) {
	t.Parallel()

	stdout := "ERROR test_broken_forge.py\r\n"
	var res RunResult
	parsePytest(&res, stdout, 2)
	require.True(t, res.BuildFailed)
}

func TestParseJSRunCRLF(t *testing.T) {
	t.Parallel()

	stdout := "{\r\n" +
		"  \"numTotalTestSuites\": 1,\r\n" +
		"  \"testResults\": [\r\n" +
		"    {\r\n" +
		"      \"name\": \"textutil.test.ts\",\r\n" +
		"      \"status\": \"failed\",\r\n" +
		"      \"assertionResults\": [\r\n" +
		"        {\"title\": \"normalize basic\", \"status\": \"passed\"},\r\n" +
		"        {\"title\": \"forge idempotent\", \"status\": \"failed\"}\r\n" +
		"      ]\r\n" +
		"    }\r\n" +
		"  ]\r\n" +
		"}\r\n"

	var res RunResult
	parseJSRun(&res, []byte(stdout))

	require.False(t, res.BuildFailed)
	require.Equal(t, []string{"normalize basic"}, res.Passed)
	require.Equal(t, []string{"forge idempotent"}, res.Failed)
}

func TestRunningTestsCRLF(t *testing.T) {
	t.Parallel()

	out := "panic: test timed out after 10s\r\n" +
		"running tests:\r\n" +
		"\tTestNormalize (10s)\r\n" +
		"\tTestForgeIdempotent/sub (9s)\r\n"

	names := runningTests(out)
	require.Equal(t, []string{"TestNormalize", "TestForgeIdempotent"}, names)
}
