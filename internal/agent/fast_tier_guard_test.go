package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

type fastTierProbeParams struct{}

func newFastTierProbe(ran *int) fantasy.AgentTool {
	return fantasy.NewAgentTool("edit", "probe", func(context.Context, fastTierProbeParams, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		*ran++
		return fantasy.NewTextResponse("ran"), nil
	})
}

// The step context carries over from one step to the next, so a step the
// router moved back to the strong model must clear the fast mark the step
// before it set. Otherwise every later change is handed off forever.
func TestFastTierMarkIsClearedWhenTheRouterMovesBackToStrong(t *testing.T) {
	t.Parallel()

	ran := 0
	tool := fastTierTools([]fantasy.AgentTool{newFastTierProbe(&ran)})[0]
	call := fantasy.ToolCall{ID: "1", Name: "edit", Input: "{}"}

	ctx := context.Background()

	// Step 1 runs on the fast model: the change is handed off.
	ctx = withFastTier(ctx, true)
	resp, err := tool.Run(ctx, call)
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.True(t, strings.HasPrefix(resp.Content, fastTierHandoff))
	require.Zero(t, ran)

	// Step 2 reuses step 1's context and runs on the strong model.
	ctx = withFastTier(ctx, false)
	resp, err = tool.Run(ctx, call)
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Equal(t, "ran", resp.Content)
	require.Equal(t, 1, ran)
}

func TestWithFastTierKeepsTheContextWhenTheMarkIsUnchanged(t *testing.T) {
	t.Parallel()

	base := context.Background()
	require.Equal(t, base, withFastTier(base, false))

	fast := withFastTier(base, true)
	require.True(t, onFastTier(fast))
	require.Equal(t, fast, withFastTier(fast, true))
	require.False(t, onFastTier(withFastTier(fast, false)))
}
