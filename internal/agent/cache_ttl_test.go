package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/anthropic"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

func modelOn(provider, id string) Model {
	return Model{ModelCfg: config.SelectedModel{Provider: provider, Model: id}, CatwalkCfg: catwalk.Model{ID: id, CostPer1MIn: 2, CostPer1MInCached: 2.5}}
}

func ttlOf(t *testing.T, options fantasy.ProviderOptions) string {
	t.Helper()
	cc := anthropic.GetCacheControl(options)
	require.NotNil(t, cc)
	return cc.TTL
}

// The tool list and system prompt are cached for an hour on Anthropic, so a
// long generation or a pause between turns does not expire them; the
// history keeps the default lifetime, and gateways are left alone.
func TestStablePrefixIsCachedForAnHourOnAnthropic(t *testing.T) {
	a := &sessionAgent{}
	require.Equal(t, anthropic.CacheTTLHour, ttlOf(t, a.stablePrefixCacheOptions(modelOn("anthropic", "claude-sonnet-5-5"))))
	require.Equal(t, anthropic.CacheTTLHour, ttlOf(t, a.stablePrefixCacheOptions(modelOn("claude", "claude-haiku-5-5"))))
	require.Empty(t, ttlOf(t, a.stablePrefixCacheOptions(modelOn("opencode-go", "claude-sonnet-5-5"))))
	require.Empty(t, ttlOf(t, a.stablePrefixCacheOptions(modelOn("anthropic", "minimax-m3"))))
	require.Empty(t, ttlOf(t, a.getCacheControlOptions()), "history breakpoints keep five minutes")

	t.Setenv("ATLAS_AGENT_DISABLE_ANTHROPIC_LONG_CACHE", "true")
	require.Empty(t, ttlOf(t, a.stablePrefixCacheOptions(modelOn("anthropic", "claude-sonnet-5-5"))))
}

// One-hour writes cost twice the base input price; the catalog lists the
// five-minute write price, so the difference is added on top.
func TestLongCacheWritesAreBilledAtTheirOwnPrice(t *testing.T) {
	t.Parallel()
	m := modelOn("anthropic", "claude-sonnet-5-5").CatwalkCfg
	require.Zero(t, longCacheSurcharge(m, fantasy.Usage{CacheCreationTokens: 1_000_000}))
	require.InDelta(t, 1.5, longCacheSurcharge(m, fantasy.Usage{CacheCreationTokens: 1_000_000, CacheCreationLongTokens: 1_000_000}), 1e-9)
}
