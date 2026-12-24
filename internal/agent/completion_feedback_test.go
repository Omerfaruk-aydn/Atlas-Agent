package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/stretchr/testify/require"
)

func TestCompletionFailureCaseFeedsCorpusOncePerRequest(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	root := t.TempDir()
	a := &sessionAgent{
		workingDir:       root,
		harness:          harnessmetrics.New(func() string { return dataDir }),
		evaluatorLedgers: csync.NewMap[string, *evaluatorLedger](),
	}
	a.evaluatorLedgers.Set("s", &evaluatorLedger{root: root, request: "implement the endpoint", files: []string{"a.go"}})
	decision := unifiedDecision{
		Verdict: incompleteVerdict,
		Reasons: []string{"applied work is not verified"},
		Missing: []string{"requirement R1 is missing per independent review"},
	}
	a.saveCompletionFailureCase(t.Context(), "s", decision)
	// A second call for the same request must not duplicate the case.
	a.saveCompletionFailureCase(t.Context(), "s", decision)
	cases, err := harnessmetrics.LoadCases(dataDir)
	require.NoError(t, err)
	require.Len(t, cases, 1)
	require.Equal(t, "completion_incomplete", cases[0].Reason)
	require.Contains(t, cases[0].Findings, "requirement R1 is missing")
	require.Equal(t, "implement the endpoint", cases[0].Request)
}
