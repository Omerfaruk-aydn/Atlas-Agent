package agent

import (
	"fmt"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func callStep(names ...string) fantasy.StepResult {
	var content fantasy.ResponseContent
	for i, name := range names {
		content = append(content, fantasy.ToolCallContent{ToolCallID: fmt.Sprintf("c%d", i), ToolName: name, Input: "{}"})
	}
	return fantasy.StepResult{Response: fantasy.Response{Content: content}}
}

func TestBatchingHintFollowsARunOfLoneReads(t *testing.T) {
	t.Parallel()
	steps := []fantasy.StepResult{callStep("view"), callStep("grep")}
	require.Empty(t, batchingHint(steps), "two lone reads are not a pattern yet")

	steps = append(steps, callStep("glob"))
	require.Equal(t, batchingReadHint, batchingHint(steps))

	// The hint is given once: the next step does not repeat it, even if the
	// model keeps reading one file at a time.
	steps = append(steps, callStep("view"))
	require.Empty(t, batchingHint(steps))

	// Parallel reads or a change end the streak.
	require.Empty(t, batchingHint([]fantasy.StepResult{callStep("view"), callStep("view", "grep"), callStep("view"), callStep("view")}))
	require.Empty(t, batchingHint([]fantasy.StepResult{callStep("view"), callStep("edit"), callStep("view"), callStep("view")}))
}

func TestBatchingHintWaitsBetweenHints(t *testing.T) {
	t.Parallel()
	var steps []fantasy.StepResult
	hints := 0
	for range 30 {
		steps = append(steps, callStep("view"))
		if batchingHint(steps) != "" {
			hints++
		}
	}
	require.Equal(t, 1, hints, "a streak that never ends earns one hint")

	steps = nil
	hints = 0
	for i := range 30 {
		if i%4 == 3 {
			steps = append(steps, callStep("edit"))
		} else {
			steps = append(steps, callStep("grep"))
		}
		if batchingHint(steps) != "" {
			hints++
		}
	}
	require.Equal(t, 3, hints, "hints are at least batchingGap steps apart")
}

func TestBatchingHintSuggestsABrowserBatch(t *testing.T) {
	t.Parallel()
	steps := []fantasy.StepResult{callStep("browser"), callStep("browser"), callStep("browser")}
	require.Empty(t, batchingHint(steps))
	steps = append(steps, callStep("browser"))
	require.Equal(t, batchingBrowserHint, batchingHint(steps))

	out := withBatchingHint([]fantasy.Message{fantasy.NewUserMessage("go")}, batchingBrowserHint)
	require.Len(t, out, 2)
	require.Equal(t, fantasy.MessageRoleSystem, out[1].Role)
}
