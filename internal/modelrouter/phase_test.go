package modelrouter

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func phaseModel(provider, model, effort string, p Prices) PhaseModelInfo {
	return PhaseModelInfo{Provider: provider, Model: model, Effort: effort, Prices: p, LatencyMS: 1000}
}

func TestClassifyPhaseFromToolsAndPrompt(t *testing.T) {
	t.Parallel()
	step := func(names ...string) Step {
		var calls []ToolCall
		for _, name := range names {
			calls = append(calls, ToolCall{Name: name})
		}
		return Step{Calls: calls}
	}
	require.Equal(t, PhaseExploration, ClassifyPhase(PhaseSignal{Steps: []Step{step("view", "grep")}}))
	require.Equal(t, PhaseImplementation, ClassifyPhase(PhaseSignal{Steps: []Step{step("edit")}}))
	require.Equal(t, PhaseImplementation, ClassifyPhase(PhaseSignal{Steps: []Step{step("bash", "write")}}))
	require.Equal(t, PhaseVerification, ClassifyPhase(PhaseSignal{Steps: []Step{step("bash")}}))
	require.Equal(t, PhaseReview, ClassifyPhase(PhaseSignal{Steps: []Step{step("submit_review")}}))
	require.Equal(t, PhasePlanning, ClassifyPhase(PhaseSignal{Steps: []Step{step("plan")}}))
	require.Equal(t, PhasePlanning, ClassifyPhase(PhaseSignal{}))
	require.Equal(t, PhaseReview, ClassifyPhase(PhaseSignal{Prompt: "review the authentication changes"}))
	require.Equal(t, PhaseVerification, ClassifyPhase(PhaseSignal{Prompt: "run the tests and verify the build"}))
	require.Equal(t, PhaseImplementation, ClassifyPhase(PhaseSignal{Prompt: "implement the settings page"}))
	require.Equal(t, PhaseExploration, ClassifyPhase(PhaseSignal{Prompt: "find where sessions are saved"}))
}

func TestHasFailureSignal(t *testing.T) {
	t.Parallel()
	require.False(t, HasFailureSignal(PhaseSignal{}))
	require.False(t, HasFailureSignal(PhaseSignal{Steps: []Step{{Calls: []ToolCall{{Name: "view"}}}}}))
	require.True(t, HasFailureSignal(PhaseSignal{Steps: []Step{{Calls: []ToolCall{{Name: "bash", Failed: true}}}}}))
	require.True(t, HasFailureSignal(PhaseSignal{Steps: []Step{{Calls: []ToolCall{{Name: "bash", Output: "--- FAIL: TestThing\n"}}}}}))
}

func TestPhaseRouterSwitchesWhenCostModelUnknown(t *testing.T) {
	t.Parallel()
	r := NewPhaseRouter(PhaseConfig{})
	cur := phaseModel("one", "writer", "", Prices{})
	cand := phaseModel("two", "reader", "low", Prices{})
	d := r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseExploration, Current: cur, Candidate: cand})
	require.True(t, d.Switch)
	require.Contains(t, d.Reason, "phase role configured")
	again := r.Decide("s", PhaseInput{StepNumber: 1, Phase: PhaseExploration, Current: cand, Candidate: cand})
	require.False(t, again.Switch)
	require.Equal(t, "already on the phase model", again.Reason)
}

func TestPhaseRouterRespectsDwellAndTurnReset(t *testing.T) {
	t.Parallel()
	r := NewPhaseRouter(PhaseConfig{MinDwell: 3})
	cur := phaseModel("one", "writer", "", Prices{})
	cand := phaseModel("two", "reader", "", Prices{})
	d := r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseExploration, Current: cur, Candidate: cand})
	require.True(t, d.Switch)
	// Immediately asking for the other model is held by dwell.
	d = r.Decide("s", PhaseInput{StepNumber: 1, Phase: PhaseImplementation, Current: cand, Candidate: cur})
	require.False(t, d.Switch)
	require.Contains(t, d.Reason, "dwell")
	require.False(t, r.Decide("s", PhaseInput{StepNumber: 2, Phase: PhaseImplementation, Current: cand, Candidate: cur}).Switch)
	d = r.Decide("s", PhaseInput{StepNumber: 3, Phase: PhaseImplementation, Current: cand, Candidate: cur})
	require.True(t, d.Switch)
	// A new turn may enter its phase model without dwell.
	d = r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseExploration, Current: cur, Candidate: cand})
	require.True(t, d.Switch)
	require.Equal(t, 1, d.SwitchesThisTurn)
}

func TestPhaseRouterCacheCostBlocksShortUnprofitableSwitch(t *testing.T) {
	t.Parallel()
	pricesCurrent := Prices{In: 2.0, Out: 8, CacheRead: 2.0, CacheWrite: 2.0}
	pricesCheap := Prices{In: 1.8, Out: 7, CacheRead: 1.7, CacheWrite: 2.0}
	cur := PhaseModelInfo{Provider: "one", Model: "strong", Prices: pricesCurrent, LatencyMS: 1000}
	cand := PhaseModelInfo{Provider: "two", Model: "fast", Prices: pricesCheap, LatencyMS: 1000}
	// One-step horizon: priming the candidate cache (100k * 0.30/M * 1.25
	// cross-provider = $0.0375) outweighs one step of saving (~$0.031).
	r := NewPhaseRouter(PhaseConfig{DefaultHorizon: 1})
	d := r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseExploration, ContextTokens: 100_000, Current: cur, Candidate: cand})
	require.False(t, d.Switch)
	require.Positive(t, d.CachePenaltyUSD)
	require.Contains(t, d.Reason, "keeping the current model")

	// A longer horizon earns the cache write back and switches.
	r = NewPhaseRouter(PhaseConfig{DefaultHorizon: 8})
	d = r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseExploration, ContextTokens: 100_000, Current: cur, Candidate: cand})
	require.True(t, d.Switch)
	require.Greater(t, d.NetBenefitUSD, 0.0)
	require.Positive(t, d.EstimatedSavingUSD)

	// A warm cache on the candidate removes most of the priming penalty.
	r = NewPhaseRouter(PhaseConfig{DefaultHorizon: 1})
	d = r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseExploration, ContextTokens: 100_000, CandidateCachedTokens: 99_000, Current: cur, Candidate: cand})
	require.True(t, d.Switch)
	require.Less(t, d.CachePenaltyUSD, 0.001)
}

func TestPhaseRouterLatencyPenaltyBlocksSlowSwitch(t *testing.T) {
	t.Parallel()
	prices := Prices{In: 2, Out: 8, CacheRead: 1.8, CacheWrite: 2}
	cur := PhaseModelInfo{Provider: "one", Model: "fast", Prices: prices, LatencyMS: 500}
	cand := PhaseModelInfo{Provider: "two", Model: "slow", Prices: prices, LatencyMS: 10000}
	r := NewPhaseRouter(PhaseConfig{
		DefaultHorizon:  1,
		LatencyUSDPerMS: 0.00001,
		PhaseValueUSD:   map[Phase]float64{PhaseVerification: 0.01},
	})
	d := r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseVerification, ContextTokens: 10_000, Current: cur, Candidate: cand})
	require.False(t, d.Switch)
	require.Greater(t, d.LatencyPenaltyUSD, 0.09)
	require.Contains(t, d.Reason, "latency")
}

func TestPhaseRouterEffortChangeDoesNotPayCachePenalty(t *testing.T) {
	t.Parallel()
	prices := Prices{In: 3, Out: 15, CacheRead: 1, CacheWrite: 4}
	cur := PhaseModelInfo{Provider: "one", Model: "writer", Effort: "low", Prices: prices, LatencyMS: 1000}
	cand := PhaseModelInfo{Provider: "one", Model: "writer", Effort: "high", Prices: prices, LatencyMS: 1000}
	r := NewPhaseRouter(PhaseConfig{DefaultHorizon: 1, PhaseValueUSD: map[Phase]float64{PhasePlanning: 0.01}})
	d := r.Decide("s", PhaseInput{NewTurn: true, Phase: PhasePlanning, ContextTokens: 200_000, Current: cur, Candidate: cand})
	require.True(t, d.Switch)
	require.Zero(t, d.CachePenaltyUSD)
	require.Equal(t, "one/writer#high", d.To)
}

func TestPhaseRouterUrgentWaivesDwell(t *testing.T) {
	t.Parallel()
	r := NewPhaseRouter(PhaseConfig{MinDwell: 10})
	cur := phaseModel("one", "writer", "", Prices{})
	cand := phaseModel("two", "checker", "", Prices{})
	require.True(t, r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseExploration, Current: cur, Candidate: cand}).Switch)
	d := r.Decide("s", PhaseInput{StepNumber: 1, Phase: PhaseVerification, Current: cand, Candidate: cur, Urgent: true})
	require.True(t, d.Switch)
}

func TestPhaseRouterOscillationGuardAndBudget(t *testing.T) {
	t.Parallel()
	r := NewPhaseRouter(PhaseConfig{MinDwell: 1, MaxSwitches: 10, OscillationWindow: 6, OscillationLimit: 2, HysteresisUSD: 0, PhaseValueUSD: map[Phase]float64{PhaseVerification: 0}})
	prices := Prices{In: 2, Out: 8, CacheRead: 1.8, CacheWrite: 2}
	a := PhaseModelInfo{Provider: "one", Model: "a", Prices: prices, LatencyMS: 1000}
	b := PhaseModelInfo{Provider: "one", Model: "b", Prices: prices, LatencyMS: 1000}
	// Same price and quality zero: no reason to switch at all.
	require.False(t, r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseVerification, ContextTokens: 5000, Current: a, Candidate: b}).Switch)
	// With positive quality value the first switches happen; after the pair
	// has reversed enough times the guard holds one back.
	r = NewPhaseRouter(PhaseConfig{MinDwell: 1, MaxSwitches: 10, OscillationWindow: 6, OscillationLimit: 2, PhaseValueUSD: map[Phase]float64{PhaseVerification: 0.0015}})
	switched := 0
	for i := range 6 {
		cur, cand := a, b
		if i%2 == 1 {
			cur, cand = b, a
		}
		if r.Decide("s", PhaseInput{StepNumber: i, Phase: PhaseVerification, ContextTokens: 5000, Current: cur, Candidate: cand}).Switch {
			switched++
		}
	}
	require.Less(t, switched, 6, "oscillation guard must stop the pair from bouncing every step")

	r = NewPhaseRouter(PhaseConfig{MinDwell: 1, MaxSwitches: 2, PhaseValueUSD: map[Phase]float64{PhaseVerification: 0.5}})
	require.True(t, r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseVerification, ContextTokens: 5000, Current: a, Candidate: b}).Switch)
	require.True(t, r.Decide("s", PhaseInput{StepNumber: 1, Phase: PhaseVerification, ContextTokens: 5000, Current: b, Candidate: a}).Switch)
	d := r.Decide("s", PhaseInput{StepNumber: 2, Phase: PhaseVerification, ContextTokens: 5000, Current: a, Candidate: b})
	require.False(t, d.Switch)
	require.Contains(t, d.Reason, "budget")
}

func TestPhaseRouterLearnedLatencyAndContextWindow(t *testing.T) {
	t.Parallel()
	r := NewPhaseRouter(PhaseConfig{DefaultHorizon: 3, PhaseValueUSD: map[Phase]float64{PhaseImplementation: 0.05}})
	prices := Prices{In: 2, Out: 8, CacheRead: 1.8, CacheWrite: 2}
	cur := PhaseModelInfo{Provider: "one", Model: "fast", Prices: prices, LatencyMS: 1000, Window: 200_000}
	cand := PhaseModelInfo{Provider: "two", Model: "capable", Prices: prices, Window: 4000}
	d := r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseImplementation, ContextTokens: 10_000, Current: cur, Candidate: cand})
	require.False(t, d.Switch)
	require.Contains(t, d.Reason, "window")

	cand.Window = 400_000
	cand.LatencyMS = 0
	r.ObserveLatency("two/capable", 50_000)
	d = r.Decide("s", PhaseInput{NewTurn: true, Phase: PhaseImplementation, ContextTokens: 10_000, Current: cur, Candidate: cand})
	require.False(t, d.Switch, "a learned slow latency participates in the decision")
	require.Contains(t, d.Reason, "latency")
}

func TestPhaseRouterDwellAndConfigKeys(t *testing.T) {
	t.Parallel()
	require.Equal(t, "p/m", PhaseModelInfo{Provider: "p", Model: "m"}.ModelKey())
	require.Equal(t, "p/m#high", PhaseModelInfo{Provider: "p", Model: "m", Effort: "high"}.ConfigKey())
	require.True(t, PhaseModelInfo{}.Empty())
	require.True(t, PhaseExploration.Valid())
	require.False(t, Phase("unknown").Valid())
}
