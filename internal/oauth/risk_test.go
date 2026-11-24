package oauth

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCodingPlanProvidersCarryTheAccountWarning(t *testing.T) {
	t.Parallel()
	for _, id := range []string{
		"alibaba-coding", "alibaba-coding-cn", "alibaba-token-plan-sgp", "alibaba-token-plan-team-cn",
		"kimi-coding", "kimi-coding-global", "minimax-coding", "minimax-m-plan",
		"opencode-go", "qiniu-token-plan", "xiaomi-token-plan-ams", "zhipu-coding",
	} {
		require.True(t, IsCodingPlanProvider(id), id)
	}
	// Pay-per-token providers are not subscriptions.
	for _, id := range []string{"openai", "anthropic", "opencode-zen", "xiaomi", "zai", "minimax"} {
		require.False(t, IsCodingPlanProvider(id), id)
	}
	require.Contains(t, AccountRiskWarning, "terms of service")
}
