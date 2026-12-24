package harnessmetrics

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestImprovementPlanCombinesCorpusGatesPhasesAndHistory(t *testing.T) {
	t.Parallel()
	cases := []Case{
		{ID: "c1", Request: "fix the broken parser somehow", Reason: "completion_incomplete", Findings: "tests failed: expected 1 got 2", Checks: []string{"go test ./..."}},
		{ID: "c2", Request: "fix the parser somehow again", Reason: "completion_incomplete", Findings: "tests failed: expected 1 got 2", Checks: []string{"go test ./..."}},
	}
	events := make([]TraceEvent, 0, 40)
	for range 25 {
		events = append(events, TraceEvent{
			Kind: "gate", Name: "mutation", Outcome: "pass", InputTokens: 10, OutputTokens: 2, DurationMS: 3, Cost: 0.001,
		})
	}
	for i := range 12 {
		outcome := "switch"
		meta := map[string]string{
			"model_to": "p/fast", "cache_penalty_usd": "0.010", "latency_penalty_usd": "0.002",
			"saving_usd": "0.003", "quality_value_usd": "0.001", "net_benefit_usd": "-0.008",
		}
		if i%2 == 1 {
			outcome = "keep"
		}
		events = append(events, TraceEvent{Kind: string(PhaseRoute), Name: "exploration", Outcome: outcome, Reason: "test", Meta: meta})
	}
	events = append(events, TraceEvent{Kind: "gate", Name: "evaluator", Outcome: "unverified", Reason: "unavailable"})
	runs := []ImprovementRun{{
		Time: 1700000000000, Suite: "bench/mined", Model: "mock", CandidateDigest: "sha256:abc",
		Verdict: "improved", Wins: 4, Losses: 1, Ties: 1, PairedTasks: 6, ScoreDelta: 12.5,
	}}
	plan := BuildImprovementPlan(cases, events, runs, time.Unix(1700000100, 0))
	require.Equal(t, 2, plan.CorpusCases)
	require.NotEmpty(t, plan.PriorRuns)
	require.Contains(t, plan.Policy, "No proposal is applied automatically")
	kinds := map[string]bool{}
	clusters := map[string]bool{}
	for _, p := range plan.Proposals {
		kinds[p.Kind] = true
		clusters[p.Cluster] = true
		require.True(t, p.ABRequired)
		require.False(t, p.AutoApply)
	}
	require.True(t, kinds["gate_ablation"], "mutation gate never changed an outcome and enough samples exist")
	require.True(t, kinds["phase_routing"], "high switch rate with negative net benefit proposes tuning")
	require.True(t, kinds["rule"], "evaluator unverified outcome proposes a review")
	require.True(t, clusters["gate:mutation"])
	require.True(t, len(plan.Gates) >= 2)
	text := FormatImprovementPlan(plan)
	require.Contains(t, text, "Improvement plan")
	require.Contains(t, text, "prior A/B")
}

func TestImprovementRunHistoryRoundTrip(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	runs, err := LoadImprovementRuns(root)
	require.NoError(t, err)
	require.Empty(t, runs)
	first := ImprovementRun{Time: 100, Suite: "s", Verdict: "improved", Wins: 2, PairedTasks: 2}
	require.NoError(t, SaveImprovementRun(root, first))
	require.NoError(t, SaveImprovementRun(root, ImprovementRun{Verdict: "regressed", Losses: 3, PairedTasks: 3}))
	runs, err = LoadImprovementRuns(root)
	require.NoError(t, err)
	require.Len(t, runs, 2)
	require.Equal(t, "improved", runs[0].Verdict)
	require.Equal(t, "regressed", runs[1].Verdict)
	require.NotZero(t, runs[1].Time)
}
