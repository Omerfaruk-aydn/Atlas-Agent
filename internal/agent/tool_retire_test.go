package agent

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

// stubPalette stands in for advertised tools; only their names matter here.
func stubPalette(names ...string) []fantasy.AgentTool {
	out := make([]fantasy.AgentTool, 0, len(names))
	for _, name := range names {
		out = append(out, tools.NewDeferredToolStub(name, nil))
	}
	return out
}

// A tool unused for idleRetireSteps steps leaves the request; a tool that is
// used, core, state-bound, a companion of an advertised tool or tool_search
// stays. The retired tool gets its refusal recovery back for later.
func TestRetireIdleSchemasAfterUnusedSteps(t *testing.T) {
	t.Parallel()
	var forgotten []string
	d := &toolDeferral{
		pinned:     []string{"workflow", "todos", "agent"},
		stateBound: []string{"todos"},
		since:      map[string]int{},
		attempts:   map[string]int{"agent": 1},
		forget: func(_ context.Context, names []string) error {
			forgotten = append(forgotten, names...)
			return nil
		},
	}
	call := func(id, name string) fantasy.ToolCallContent {
		return fantasy.ToolCallContent{ToolCallID: id, ToolName: name, Input: "{}"}
	}
	var steps []fantasy.StepResult
	for i := range 30 {
		step := fantasy.StepResult{}
		step.Content = append(step.Content, call(fmt.Sprint("b", i), "bash"), call(fmt.Sprint("r", i), "browser"))
		if i == 2 {
			step.Content = append(step.Content, call("a", "agent"))
		}
		steps = append(steps, step)
		var live []fantasy.AgentTool
		for _, tool := range stubPalette("bash", "browser", "tool_pipeline", "workflow", "agent", "todos", "tool_search") {
			if !slices.Contains(forgotten, tool.Info().Name) {
				live = append(live, tool)
			}
		}
		d.retireIdle(t.Context(), steps, live)
	}
	require.ElementsMatch(t, []string{"agent", "workflow"}, forgotten)
	require.NotContains(t, d.pinned, "workflow")
	require.NotContains(t, d.pinned, "agent")
	require.Contains(t, d.pinned, "todos", "state-bound pins stay")
	require.NotContains(t, d.attempts, "agent", "a retired tool may be recovered again")
}

// The companion of an advertised primary is never retired while that primary
// is advertised, even when the companion itself goes unused.
func TestRetireIdleKeepsCompanionOfAdvertisedPrimary(t *testing.T) {
	t.Parallel()
	var forgotten []string
	d := &toolDeferral{
		since: map[string]int{},
		forget: func(_ context.Context, names []string) error {
			forgotten = append(forgotten, names...)
			return nil
		},
	}
	steps := make([]fantasy.StepResult, 40)
	for i := range steps {
		steps[i] = fantasy.StepResult{}
		steps[i].Content = append(steps[i].Content, fantasy.ToolCallContent{ToolCallID: fmt.Sprint(i), ToolName: "bash", Input: "{}"})
		d.retireIdle(t.Context(), steps[:i+1], stubPalette("bash", "browser", "tool_pipeline"))
	}
	require.NotContains(t, forgotten, "tool_pipeline")
	require.Contains(t, forgotten, "browser", "an idle primary is retired like any other tool")
}
