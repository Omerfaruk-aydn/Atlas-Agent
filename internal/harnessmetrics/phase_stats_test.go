package harnessmetrics

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSummarizePhasesAndTrace(t *testing.T) {
	t.Parallel()
	events := []TraceEvent{
		{Kind: "turn_start"},
		{Kind: string(PhaseRoute), Name: "exploration", Outcome: "switch", Reason: "phase exploration: net benefit", Meta: map[string]string{
			"model_to": "p/cheap", "cache_penalty_usd": "0.002", "latency_penalty_usd": "0.000", "saving_usd": "0.010", "quality_value_usd": "0.000", "net_benefit_usd": "0.008",
		}},
		{Kind: string(PhaseRoute), Name: "implementation", Outcome: "keep", Reason: "dwell keeps the prompt cache warm", Meta: map[string]string{
			"model_to": "p/cheap", "cache_penalty_usd": "0.004", "latency_penalty_usd": "0.001", "saving_usd": "0.001", "quality_value_usd": "0.030", "net_benefit_usd": "-0.003",
		}},
		{Kind: "gate", Name: "evaluator", Outcome: "pass", InputTokens: 10, OutputTokens: 5, CacheReadTokens: 7, Cost: 0.01},
		{Kind: "turn_end", Outcome: "finished", DurationMS: 1200},
		{Kind: "turn_end", Outcome: "error", DurationMS: 300},
	}
	phases := SummarizePhases(events)
	require.Equal(t, 2, phases.Decisions)
	require.Equal(t, 1, phases.Switches)
	require.Equal(t, 1, phases.Kept)
	require.InDelta(t, 0.5, phases.SwitchRate(), 1e-9)
	require.Equal(t, map[string]int{"exploration": 1, "implementation": 1}, phases.ByPhase)
	require.Equal(t, map[string]int{"p/cheap": 2}, phases.ByModel)
	require.InDelta(t, 0.006, phases.CachePenaltyUSD, 1e-9)
	require.InDelta(t, 0.001, phases.LatencyPenaltyUSD, 1e-9)
	require.InDelta(t, 0.011, phases.EstimatedSavingUSD, 1e-9)
	require.InDelta(t, 0.030, phases.QualityValueUSD, 1e-9)
	require.InDelta(t, 0.005, phases.NetBenefitUSD, 1e-9)
	require.Contains(t, FormatPhases(phases), "Phase model routing")
	require.Equal(t, "", FormatPhases(PhaseStats{}))

	trace := SummarizeTrace(events)
	require.Equal(t, 1, trace.TurnsStarted)
	require.Equal(t, 2, trace.TurnsFinished)
	require.Equal(t, 1, trace.TurnsErrored)
	require.Equal(t, 1, trace.GateEvents)
	require.Equal(t, 1, trace.PhaseSwitches)
	require.EqualValues(t, 22, trace.Tokens)
	require.EqualValues(t, 7, trace.CacheRead)
	require.InDelta(t, 0.01, trace.CostUSD, 1e-9)
	require.EqualValues(t, 1500, trace.TurnDurationMS)
	require.Contains(t, FormatTraceSummary(trace), "Turn traces")
	require.Equal(t, "", FormatTraceSummary(TraceSummary{}))
}

func TestLoadTraceEventsReadsRotatedGenerations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	r := New(func() string { return root })
	trace := r.BeginTrace("loaded")
	trace.Record(TraceEvent{Kind: "gate", Name: "review", Outcome: "pass"})
	path := tracePath(root, "loaded")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, Dir, "traces", "other.jsonl.1"), data, 0o600))
	events, err := LoadTraceEvents(context.Background(), root, time.Unix(0, 0))
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(events), 3)
}
