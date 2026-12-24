package agent

import (
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelrouter"
	"github.com/stretchr/testify/require"
)

func TestWorkPhaseUsesLatestCompletedToolIntent(t *testing.T) {
	t.Parallel()
	require.Equal(t, "planning", workPhase(nil))
	for name, phase := range map[string]string{"view": "exploration", "edit": "implementation", "bash": "verification"} {
		prompt := fantasy.Prompt{{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.ToolCallPart{ToolName: name}}}}
		require.Equal(t, phase, workPhase(prompt))
	}
}

func TestPhaseRoutingChangesOnlyForConfiguredModels(t *testing.T) {
	t.Parallel()
	primary := Model{Model: fastModel{}}
	primary.ModelCfg.Provider, primary.ModelCfg.Model = "one", "writer"
	fast := Model{Model: fastModel{}}
	fast.ModelCfg.Provider, fast.ModelCfg.Model, fast.ModelCfg.ReasoningEffort = "two", "reader", "low"
	a := &sessionAgent{stageModels: func(phase string) *Model {
		if phase == "exploration" {
			return &fast
		}
		return nil
	}}
	chain := newModelChain(primary, nil, 0)
	prompt := fantasy.Prompt{{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.ToolCallPart{ToolName: "view"}}}}
	a.selectWorkPhase(chain, primary, prompt, "s")
	require.Equal(t, "reader", chain.Current().ModelCfg.Model)
	require.Equal(t, 0, chain.active)
	a.selectWorkPhase(chain, primary, prompt, "s")
	require.Equal(t, "reader", chain.Current().ModelCfg.Model)
	a.selectWorkPhase(chain, primary, nil, "s")
	require.Equal(t, "writer", chain.Current().ModelCfg.Model)
}

func TestDifferentProviderRolePrefersAdvisorThenDeterministicRole(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{Options: &config.Options{ModelRoles: map[string]config.SelectedModel{
		"zeta":      {Provider: "two", Model: "z"},
		"advisor":   {Provider: "two", Model: "a"},
		"alpha":     {Provider: "two", Model: "b"},
		"same":      {Provider: "one", Model: "c"},
		"evaluator": {Provider: "three", Model: "explicit"},
	}}}
	advisor := &Model{}
	advisor.ModelCfg.Provider = "two"
	role, ok := differentProviderRole(cfg, "one", advisor)
	require.True(t, ok)
	require.Equal(t, "advisor", role)
	delete(cfg.Options.ModelRoles, "advisor")
	role, ok = differentProviderRole(cfg, "one", nil)
	require.True(t, ok)
	require.Equal(t, "alpha", role)
	sameOnly := &config.Config{Options: &config.Options{ModelRoles: map[string]config.SelectedModel{"same": {Provider: "one", Model: "c"}}}}
	_, ok = differentProviderRole(sameOnly, "one", nil)
	require.False(t, ok)
}

func TestOracleBudgetIsBoundedAndResets(t *testing.T) {
	t.Parallel()
	c := &coordinator{}
	now := time.Now()
	for range oracleMaxCallsPerHour {
		require.True(t, c.reserveOracle("s", now))
	}
	require.False(t, c.reserveOracle("s", now.Add(time.Minute)))
	require.True(t, c.reserveOracle("s", now.Add(time.Hour)))
	require.True(t, c.reserveOracle("other", now))
}

func TestRoutePhaseStepWeighsCacheCostAndRecordsDecision(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	recorder := harnessmetrics.New(func() string { return root })
	primary := routerTestModel("anthropic", "strong", 2.0, 8)
	primary.CatwalkCfg.CostPer1MInCached = 2.0
	primary.CatwalkCfg.CostPer1MOutCached = 2.0
	cheap := routerTestModel("openai", "cheap", 1.8, 7)
	cheap.CatwalkCfg.CostPer1MInCached = 2.0
	cheap.CatwalkCfg.CostPer1MOutCached = 1.7
	a := &sessionAgent{
		stageModels: func(phase string) *Model {
			if phase == "exploration" {
				return &cheap
			}
			return nil
		},
	}
	a.harness = recorder
	a.traceRuns.Store("s", &turnTrace{trace: recorder.BeginTrace("s")})
	viewStep := fantasy.StepResult{Response: fantasy.Response{Content: fantasy.ResponseContent{
		fantasy.ToolCallContent{ToolCallID: "c1", ToolName: "view"},
		fantasy.ToolResultContent{ToolCallID: "c1", ToolName: "view", Result: fantasy.ToolResultOutputContentText{Text: "ok"}},
	}}}
	chain := newModelChain(primary, nil, 0)
	a.phaseRouter = modelrouter.NewPhaseRouter(modelrouter.PhaseConfig{DefaultHorizon: 1})
	// One-step horizon with a large context cannot pay the cache priming
	// penalty, so the router keeps the primary model.
	managed := a.routePhaseStep(chain, primary, phaseStepContext{
		SessionID: "s", Prompt: "look at the file", Steps: []fantasy.StepResult{viewStep},
		StepNumber: 0, ContextTokens: 100_000,
	})
	require.Equal(t, "strong", chain.Current().ModelCfg.Model)
	// With a longer configured horizon the cheaper phase model wins.
	a.phaseRouter = modelrouter.NewPhaseRouter(modelrouter.PhaseConfig{DefaultHorizon: 8})
	managed = a.routePhaseStep(chain, primary, phaseStepContext{
		SessionID: "s", Prompt: "look at the file", Steps: []fantasy.StepResult{viewStep},
		StepNumber: 0, ContextTokens: 100_000,
	})
	require.True(t, managed)
	require.Equal(t, "cheap", chain.Current().ModelCfg.Model)
	events, err := harnessmetrics.LoadTrace(root, "s", 0)
	require.NoError(t, err)
	stats := harnessmetrics.SummarizePhases(events)
	require.Equal(t, 2, stats.Decisions)
	require.Equal(t, 1, stats.Switches)
	require.Equal(t, 1, stats.Kept)
	require.Positive(t, stats.CachePenaltyUSD)
}

func TestRoutePhaseStepClearsFastRouterOverrideOnPhaseSwitch(t *testing.T) {
	t.Parallel()
	primary := routerTestModel("anthropic", "strong", 10, 30)
	small := routerTestModel("anthropic", "small", 1, 4)
	phaseModel := routerTestModel("anthropic", "phase-writer", 5, 15)
	a := &sessionAgent{stageModels: func(phase string) *Model {
		if phase == "implementation" {
			return &phaseModel
		}
		return nil
	}}
	a.phaseRouter = modelrouter.NewPhaseRouter(modelrouter.PhaseConfig{PhaseValueUSD: map[modelrouter.Phase]float64{modelrouter.PhaseImplementation: 1}})
	chain := newModelChain(primary, nil, 0)
	chain.Route(&small) // a fast/strong router decision from an earlier step
	editStep := fantasy.StepResult{Response: fantasy.Response{Content: fantasy.ResponseContent{
		fantasy.ToolCallContent{ToolCallID: "e1", ToolName: "edit"},
		fantasy.ToolResultContent{ToolCallID: "e1", ToolName: "edit", Result: fantasy.ToolResultOutputContentText{Text: "done"}},
	}}}
	managed := a.routePhaseStep(chain, primary, phaseStepContext{
		SessionID: "s", Prompt: "edit the file", Steps: []fantasy.StepResult{editStep},
		StepNumber: 1, ContextTokens: 1000,
	})
	require.True(t, managed)
	require.Equal(t, "phase-writer", chain.Current().ModelCfg.Model)
}
