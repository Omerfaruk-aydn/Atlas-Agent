package harnesstune

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/evaluation"
	"github.com/stretchr/testify/require"
)

func TestDecisionTable(t *testing.T) {
	t.Parallel()
	policy := DefaultPolicy()
	// Candidate passes where the baseline fails on the first n tasks.
	partial := func(n int) func(int, int) bool { return func(task, _ int) bool { return task < n } }
	tests := []struct {
		name     string
		evidence Evidence
		want     Outcome
	}{
		{"win", evidenceFor(10, 3, no, yes, 1, 1), OutcomeAdopt},
		{"lose", evidenceFor(10, 3, yes, no, 1, 1), OutcomeRejectLoss},
		{"tie not cheaper", evidenceFor(10, 3, partial(5), partial(5), 1, 1), OutcomeRejectNoGain},
		{"tie cheaper", evidenceFor(10, 3, partial(5), partial(5), 1, 0.5), OutcomeAdoptCheaper},
		{"tie slightly cheaper", evidenceFor(10, 3, partial(5), partial(5), 1, 0.95), OutcomeRejectNoGain},
		{"insufficient tasks", evidenceFor(4, 3, no, yes, 1, 1), OutcomeInsufficient},
		{"insufficient repeats", evidenceFor(10, 2, no, yes, 1, 1), OutcomeInsufficient},
		{"no data", Evidence{}, OutcomeInsufficient},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := Decide(tt.evidence, policy)
			require.Equal(t, tt.want, d.Outcome, d.Reason)
			require.NotEmpty(t, d.Reason)
		})
	}
}

func TestDecisionRegressionBeatsCostSavings(t *testing.T) {
	t.Parallel()
	// Cheaper but the candidate fails one repeat more often on a few tasks
	// without the difference being significant: a lower pass rate still blocks.
	baseline := func(task, attempt int) bool { return task < 8 || attempt > 0 }
	candidate := func(task, attempt int) bool { return task < 8 }
	e := evidenceFor(10, 3, baseline, candidate, 1, 0.1)
	require.Less(t, e.Comparison.Candidate.PassRate, e.Comparison.Baseline.PassRate)
	d := Decide(e, DefaultPolicy())
	require.Contains(t, []Outcome{OutcomeRejectRegression, OutcomeRejectLoss}, d.Outcome, d.Reason)
}

func TestDecisionWinWithLowerPassRateIsRejected(t *testing.T) {
	t.Parallel()
	e := evidenceFor(10, 3, no, yes, 1, 1)
	require.Equal(t, evaluation.VerdictImproved, e.Comparison.Verdict)
	e.Comparison.Candidate.PassRate = e.Comparison.Baseline.PassRate - 0.1
	require.Equal(t, OutcomeRejectRegression, Decide(e, DefaultPolicy()).Outcome)
}

func TestDecisionCheaperTieNeedsLatencyAndSafetyMargins(t *testing.T) {
	t.Parallel()
	tie := func(task, _ int) bool { return task < 5 }
	e := evidenceFor(10, 3, tie, tie, 1, 0.5)
	require.Equal(t, OutcomeAdoptCheaper, Decide(e, DefaultPolicy()).Outcome)

	slow := e
	slow.CandidateLatencyMS = 3000
	require.Equal(t, OutcomeRejectNoGain, Decide(slow, DefaultPolicy()).Outcome)

	risky := e
	risky.Comparison.DeltaLow = -25
	require.Equal(t, OutcomeRejectNoGain, Decide(risky, DefaultPolicy()).Outcome)

	worse := e
	worse.Comparison.Losses, worse.Comparison.Wins = 3, 1
	require.Equal(t, OutcomeRejectNoGain, Decide(worse, DefaultPolicy()).Outcome)
}

func TestSavingsFallBackToTokensWhenNoCostIsReported(t *testing.T) {
	t.Parallel()
	e := evidenceFor(10, 3, yes, yes, 0, 0)
	e.Comparison.TokensDelta = -30
	require.InDelta(t, 30, e.SavingsPct(), 0.001)
}

func TestMeanLatencyIgnoresUnusableRuns(t *testing.T) {
	t.Parallel()
	records := []evaluation.BenchRecord{
		{Variant: "a", DurationMS: 100},
		{Variant: "a", DurationMS: 300},
		{Variant: "a", DurationMS: 99999, ErrorKind: evaluation.ErrorProvider},
		{Variant: "b", DurationMS: 5},
	}
	require.InDelta(t, 200, MeanLatencyMS(records, "a"), 0.001)
	require.Zero(t, MeanLatencyMS(records, "missing"))
}
