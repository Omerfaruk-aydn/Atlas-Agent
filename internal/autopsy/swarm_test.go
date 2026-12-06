package autopsy

import (
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func TestEvaluateGateConditions(t *testing.T) {
	t.Parallel()

	t1 := time.Date(2026, 4, 5, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Minute)
	t4 := t3.Add(time.Minute)

	passingSwarm := &proto.SwarmStatus{
		Active: true,
		Workers: []proto.SwarmWorker{
			{ID: "w1", Kind: "author", State: "done", StartedAt: t1.Format(time.RFC3339), FinishedAt: t2.Format(time.RFC3339)},
			{ID: "w2", Kind: "verifier", State: "done", StartedAt: t3.Format(time.RFC3339), FinishedAt: t4.Format(time.RFC3339), Verdict: "pass"},
		},
	}

	base := GateInput{
		ReproExitCode:        0,
		ExistingTestExits:    map[string]int{"go test ./internal/billing/...": 0},
		ChangedFiles:         []string{"internal/billing/invoice.go", "internal/billing/invoice_repro_test.go"},
		AllowedScopePrefixes: []string{"internal/billing/"},
		ReproFilePath:        "internal/billing/invoice_repro_test.go",
		RequireVerifier:      true,
		SwarmStatus:          passingSwarm,
	}

	// All conditions satisfied -> PASS.
	res := EvaluateGate(base)
	require.True(t, res.Passed)
	require.True(t, res.ReproPassed)
	require.True(t, res.ExistingTestsPassed)
	require.True(t, res.NoUnrelatedChanges)
	require.True(t, res.VerifierPassed)

	// Repro still failing -> FAIL.
	failRepro := base
	failRepro.ReproExitCode = 1
	res = EvaluateGate(failRepro)
	require.False(t, res.Passed)
	require.False(t, res.ReproPassed)

	// Existing test failed -> FAIL.
	failTests := base
	failTests.ExistingTestExits = map[string]int{"go test ./internal/billing/...": 1}
	res = EvaluateGate(failTests)
	require.False(t, res.Passed)
	require.False(t, res.ExistingTestsPassed)

	// Unrelated file changed -> FAIL.
	unrelated := base
	unrelated.ChangedFiles = append([]string{}, base.ChangedFiles...)
	unrelated.ChangedFiles = append(unrelated.ChangedFiles, "README.md")
	res = EvaluateGate(unrelated)
	require.False(t, res.Passed)
	require.False(t, res.NoUnrelatedChanges)
	require.Equal(t, []string{"README.md"}, res.UnrelatedFiles)

	// Verifier requested changes -> FAIL.
	badVerifier := base
	badVerifier.SwarmStatus = &proto.SwarmStatus{
		Active: true,
		Workers: []proto.SwarmWorker{
			{ID: "w1", Kind: "author", State: "done", StartedAt: t1.Format(time.RFC3339), FinishedAt: t2.Format(time.RFC3339)},
			{ID: "w2", Kind: "verifier", State: "done", StartedAt: t3.Format(time.RFC3339), FinishedAt: t4.Format(time.RFC3339), Verdict: "changes_required"},
		},
	}
	res = EvaluateGate(badVerifier)
	require.False(t, res.Passed)
	require.False(t, res.VerifierPassed)
}

func TestExtractBoardFindings(t *testing.T) {
	t.Parallel()

	msgs := []proto.SwarmMessage{
		{Name: "hyp-1", Text: "[hypothesis] H1: Invoice.Total dereferences nil receiver\n[evidence] H1: internal/billing/invoice.go:88 accesses inv.Items without nil check\n[verdict: confirmed] H1: Confirmed via repro stack"},
		{Name: "hyp-2", Text: "[hypothesis] H2: Race condition in cache\n[verdict: refuted] H2: Repro runs single-threaded"},
		{Name: "fixer", Text: "[root_cause] Missing nil guard on *Invoice receiver in Invoice.Total\n[residual_risk] Callers passing nil *Invoice now receive 0 instead of an error"},
	}

	hyps, rc, risks := ExtractBoardFindings(msgs)
	require.Len(t, hyps, 2)
	require.Equal(t, "H1", hyps[0].ID)
	require.Equal(t, VerdictConfirmed, hyps[0].Verdict)
	require.Equal(t, "hyp-1", hyps[0].Owner)
	require.Equal(t, VerdictRefuted, hyps[1].Verdict)
	require.Contains(t, rc.Summary, "nil guard")
	require.Len(t, risks, 1)
}
