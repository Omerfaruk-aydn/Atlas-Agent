package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnesstune"
	"github.com/stretchr/testify/require"
)

func harnessTuneRun(t *testing.T, tool fantasy.AgentTool, params HarnessTuneParams) fantasy.ToolResponse {
	t.Helper()
	input, err := json.Marshal(params)
	require.NoError(t, err)
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "tc", Name: HarnessTuneToolName, Input: string(input)})
	require.NoError(t, err)
	return resp
}

func newHarnessTuneTestTool(t *testing.T, autotune *config.HarnessAutotune) (fantasy.AgentTool, string) {
	t.Helper()
	work := t.TempDir()
	tools := NewHarnessTuneTools(HarnessTuneDeps{
		WorkDir:  work,
		Autotune: func() *config.HarnessAutotune { return autotune },
		Runs:     newBackgroundRuns(),
	})
	require.Len(t, tools, 1)
	require.Equal(t, HarnessTuneToolName, tools[0].Info().Name)
	return tools[0], work
}

func TestHarnessTuneStatusHistoryAdoptRollback(t *testing.T) {
	t.Parallel()
	tool, work := newHarnessTuneTestTool(t, nil)

	status := harnessTuneRun(t, tool, HarnessTuneParams{Action: "status"})
	require.False(t, status.IsError)
	require.Contains(t, status.Content, "Harness auto-tuner: off")

	require.Contains(t, harnessTuneRun(t, tool, HarnessTuneParams{Action: "history"}).Content, "No tuned profile changes")
	adopt := harnessTuneRun(t, tool, HarnessTuneParams{Action: "adopt"})
	require.True(t, adopt.IsError)
	require.Contains(t, adopt.Content, "no pending proposal")

	// A change made through the store is visible and reversible via the tool.
	_, err := harnesstune.NewStore(work).Adopt(harnesstune.Overrides{"harness.red_green": true}, "test", "", "")
	require.NoError(t, err)
	require.Contains(t, harnessTuneRun(t, tool, HarnessTuneParams{Action: "history"}).Content, "harness.red_green")
	rollback := harnessTuneRun(t, tool, HarnessTuneParams{Action: "rollback"})
	require.False(t, rollback.IsError, rollback.Content)
	profile, err := harnesstune.NewStore(work).Load()
	require.NoError(t, err)
	require.Empty(t, profile.Overrides)
	require.True(t, harnessTuneRun(t, tool, HarnessTuneParams{Action: "rollback"}).IsError)
}

func TestHarnessTuneRunNeedsAModelAndRejectsUnknownActions(t *testing.T) {
	t.Parallel()
	tool, _ := newHarnessTuneTestTool(t, &config.HarnessAutotune{})
	resp := harnessTuneRun(t, tool, HarnessTuneParams{Action: "run"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "harness_autotune.model")
	require.True(t, harnessTuneRun(t, tool, HarnessTuneParams{Action: "bogus"}).IsError)
}

func TestHarnessTuneRunWaitReportsAnEmptyCorpusWithoutSpending(t *testing.T) {
	t.Parallel()
	on := true
	tool, work := newHarnessTuneTestTool(t, &config.HarnessAutotune{Enabled: &on, Model: "test/model"})
	resp := harnessTuneRun(t, tool, HarnessTuneParams{Action: "run", Wait: true, MaxTokens: 10})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "valid tasks")
	paths := harnesstune.Paths{WorkDir: work, DataDir: filepath.Join(work, ".atlas")}
	require.Equal(t, "not started", paths.LoadState().LastStatus)
}

func TestHarnessTuneBudgetArgumentsOnlyLowerTheConfiguredBudget(t *testing.T) {
	t.Parallel()
	on := true
	work := t.TempDir()
	tool := NewHarnessTuneTools(HarnessTuneDeps{
		WorkDir: work,
		Autotune: func() *config.HarnessAutotune {
			return &config.HarnessAutotune{Enabled: &on, Model: "m", MaxTokens: 1000, MaxCostUSD: 2}
		},
		Runs: newBackgroundRuns(),
		Tuner: func(cfg config.HarnessAutotune) *harnesstune.Tuner {
			return &harnesstune.Tuner{
				Paths: harnesstune.Paths{WorkDir: work, DataDir: filepath.Join(work, ".atlas")}, Config: cfg,
				Source: func(context.Context) ([]harnessmetrics.Case, error) { return nil, nil },
			}
		},
	})[0]
	lowered := harnessTuneRun(t, tool, HarnessTuneParams{Action: "run", Wait: true, MaxTokens: 500, MaxCostUSD: 0.5})
	require.Contains(t, lowered.Content, "budget 500 tokens, $0.50")
	raised := harnessTuneRun(t, tool, HarnessTuneParams{Action: "run", Wait: true, MaxTokens: 5000, MaxCostUSD: 50})
	require.Contains(t, raised.Content, "budget 1000 tokens, $2.00")
}

func TestHarnessTuneCapabilities(t *testing.T) {
	t.Parallel()
	require.Empty(t, HarnessTuneCapabilities(nil))
	cfg := &config.Config{Options: &config.Options{ModelRoles: map[string]config.SelectedModel{"advisor": {}, "fast": {}}}}
	caps := HarnessTuneCapabilities(cfg)
	require.True(t, caps[harnesstune.CapAdvisor])
	require.True(t, caps[harnesstune.CapRouter])
	require.False(t, caps[harnesstune.CapEscalator])
}
