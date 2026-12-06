package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/stretchr/testify/require"
)

func TestBuildArbitrageCandidatesAndRecordDecision(t *testing.T) {
	t.Parallel()

	providers := csync.NewMap[string, config.ProviderConfig]()
	providers.Set("anthropic", config.ProviderConfig{
		ID:     "anthropic",
		APIKey: "sk-ant-1",
		Models: []catwalk.Model{
			{
				ID:                 "claude-sonnet-4",
				CostPer1MIn:        3.0,
				CostPer1MOut:       15.0,
				CostPer1MInCached:  3.75,
				CostPer1MOutCached: 0.30,
				ContextWindow:      200_000,
				SupportsImages:     true,
			},
		},
	})
	providers.Set("custom", config.ProviderConfig{
		ID:     "custom",
		APIKey: "sk-custom",
		Models: []catwalk.Model{
			{
				ID:            "unpriced-model",
				ContextWindow: 128_000,
			},
		},
	})

	cfg := &config.Config{Providers: providers}
	arbCfg := &config.Arbitrage{
		Enabled: true,
		EquivalenceClasses: map[string][]config.ArbitrageCandidate{
			"strong": {
				{Provider: "anthropic", Model: "claude-sonnet-4"},
				{Provider: "custom", Model: "unpriced-model"},
			},
		},
	}

	tracker := credentials.NewAccounts()
	cands := buildArbitrageCandidates(cfg, arbCfg, tracker, "strong")
	require.Len(t, cands, 2)
	require.True(t, cands[0].Prices.Known())
	require.False(t, cands[1].Prices.Known(), "unknown price must remain unknown, never invented")

	dir := t.TempDir()
	rec := harnessmetrics.New(func() string { return dir })
	arb := buildArbiter(dir, arbCfg)
	require.NotNil(t, arb)

	dec := arb.Decide(arbitrage.StepRequest{
		SessionID:             "sess-1",
		Tier:                  "strong",
		Candidates:            cands,
		EstimatedInputTokens:  10_000,
		EstimatedOutputTokens: 1_000,
		Now:                   time.Now(),
	})
	require.True(t, dec.Found)
	require.Equal(t, "anthropic", dec.Selected.Provider)

	recordArbitrageDecision(rec, "sess-1", "strong", arbitrage.CandidateKey{}, dec)
	events, err := harnessmetrics.Load(dir, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, harnessmetrics.ArbitrageDecision, events[0].Kind)
}

func TestArbitrageStatusTool(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store := arbitrage.LoadMarketStore(filepath.Join(dir, arbitrage.MarketStateFileName))
	store.Observe(arbitrage.RequestObservation{
		Key:       arbitrage.CandidateKey{Provider: "openai", Account: "primary", Model: "gpt-5"},
		Latency:   350 * time.Millisecond,
		Succeeded: true,
		Now:       time.Now(),
	})

	tools := newArbitrageTools(dir, &config.Arbitrage{Enabled: true})
	require.Len(t, tools, 1)
	require.Equal(t, ArbitrageStatusToolName, tools[0].Info().Name)

	resp, err := tools[0].Run(context.Background(), fantasy.ToolCall{
		ID:    "tc-1",
		Name:  ArbitrageStatusToolName,
		Input: `{"days": 7}`,
	})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "Model arbitrage: enabled")
	require.Contains(t, resp.Content, "openai/primary/gpt-5")
}
