package config

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestArbitrageDefaultsAndValidation(t *testing.T) {
	t.Parallel()

	var nilCfg *Arbitrage
	require.False(t, nilCfg.IsEnabled())
	require.False(t, nilCfg.ShouldPersist())
	require.NoError(t, nilCfg.Validate())

	cfg := &Arbitrage{
		Enabled: true,
		EquivalenceClasses: map[string][]ArbitrageCandidate{
			"strong": {
				{Provider: "anthropic", Model: "claude-sonnet-4"},
				{Provider: "openai", Model: "gpt-5", Accounts: []string{"primary", "account-2"}},
			},
		},
		HysteresisFraction:     0.20,
		MinSavingsUSD:          0.001,
		AmortizeSteps:          4,
		DefaultCacheTTLSeconds: 600,
	}
	require.True(t, cfg.IsEnabled())
	require.True(t, cfg.ShouldPersist())
	require.NoError(t, cfg.Validate())

	arbCfg := cfg.ToArbiterConfig()
	require.InDelta(t, 0.20, arbCfg.HysteresisFraction, 1e-9)
	require.InDelta(t, 0.001, arbCfg.MinSavingsUSD, 1e-9)
	require.Equal(t, 4, arbCfg.AmortizeSteps)
	require.Equal(t, 10*time.Minute, arbCfg.DefaultCacheTTL)

	// JSON round trip.
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	var decoded Arbitrage
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, *cfg, decoded)

	// Invalid cases.
	require.Error(t, (&Arbitrage{HysteresisFraction: 1.5}).Validate())
	require.Error(t, (&Arbitrage{MinSavingsUSD: -0.01}).Validate())
	require.Error(t, (&Arbitrage{MaxErrorRate: 2.0}).Validate())
	require.Error(t, (&Arbitrage{
		EquivalenceClasses: map[string][]ArbitrageCandidate{
			"strong": {{Provider: "anthropic", Model: ""}},
		},
	}).Validate())
}
