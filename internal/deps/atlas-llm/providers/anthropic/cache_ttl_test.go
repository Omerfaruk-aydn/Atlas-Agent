package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestCacheBreakpointsCarryTheirLifetime(t *testing.T) {
	t.Parallel()
	hour := fantasy.ProviderOptions{Name: &ProviderCacheControlOptions{CacheControl: CacheControl{Type: "ephemeral", TTL: CacheTTLHour}}}
	short := fantasy.ProviderOptions{Name: &ProviderCacheControlOptions{CacheControl: CacheControl{Type: "ephemeral"}}}
	system := fantasy.NewSystemMessage("You are a coder.")
	system.ProviderOptions = hour
	user := fantasy.NewUserMessage("build it")
	user.ProviderOptions = short

	systemBlocks, messages, _ := toPrompt(fantasy.Prompt{system, user}, true)
	require.Len(t, systemBlocks, 1)
	data, err := json.Marshal(systemBlocks[0])
	require.NoError(t, err)
	require.Contains(t, string(data), `"cache_control":{"ttl":"1h","type":"ephemeral"}`)

	require.Len(t, messages, 1)
	data, err = json.Marshal(messages[0])
	require.NoError(t, err)
	require.Contains(t, string(data), `"cache_control":{"type":"ephemeral"}`)
	require.NotContains(t, string(data), `"ttl"`)
}
