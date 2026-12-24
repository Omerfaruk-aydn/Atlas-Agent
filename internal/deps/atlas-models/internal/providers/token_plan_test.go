package providers

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

func TestAlibabaTokenPlanContextAndReasoning(t *testing.T) {
	t.Parallel()

	p := providerByID(t, catwalk.InferenceProvider("alibaba-token-plan-sgp"))
	byID := map[string]catwalk.Model{}
	for _, m := range p.Models {
		byID[m.ID] = m
	}
	for _, id := range []string{
		"deepseek-v4.1-flash",
		"deepseek-v4.1-flash-1017",
		"deepseek-v4.1-flash-1214",
		"qwen3.8-max",
		"qwen4-max",
		"glm-5.4",
	} {
		m, ok := byID[id]
		require.True(t, ok, id)
		require.GreaterOrEqual(t, m.ContextWindow, int64(1000000), id)
		require.True(t, m.CanReason, id)
		if m.DefaultReasoningEffort != "" {
			require.Contains(t, m.ReasoningLevels, m.DefaultReasoningEffort, id)
		}
	}
	for _, id := range []string{"deepseek-v4.1-flash-1017", "deepseek-v4.1-flash-1214"} {
		m := byID[id]
		require.Equal(t, []string{"low", "high", "max"}, m.ReasoningLevels, id)
		require.Equal(t, "high", m.DefaultReasoningEffort, id)
	}
	qwen := byID["qwen4-max"]
	require.Equal(t, []string{"none", "low", "high", "xhigh"}, qwen.ReasoningLevels)
	glm := byID["glm-5.4"]
	require.Equal(t, []string{"low", "high", "max"}, glm.ReasoningLevels)
}

func TestCommandCodeDropsDiscontinuedFreeModel(t *testing.T) {
	t.Parallel()

	p := providerByID(t, catwalk.InferenceProvider("commandcode"))
	for _, m := range p.Models {
		require.NotEqual(t, "meta/muse-ember-1.1:free", m.ID)
	}
}
