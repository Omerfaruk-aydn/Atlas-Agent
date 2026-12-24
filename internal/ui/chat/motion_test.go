package chat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

// TestToolOutputTailContent pins the tail-window: collapsed bash shows
// the last lines (where errors are) behind an earlier-lines hint, and
// expanded shows everything.
func TestToolOutputTailContent(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	b.WriteString("FAILURE at end")

	out := ansi.Strip(toolOutputTailContent(&sty, b.String(), 80, false))
	require.Contains(t, out, "FAILURE at end", "tail must include the final line")
	require.Contains(t, out, "earlier lines hidden", "hint must advertise hidden head")
	require.NotContains(t, out, "line 1\n", "head lines are hidden when collapsed")

	full := ansi.Strip(toolOutputTailContent(&sty, b.String(), 80, true))
	require.Contains(t, full, "line 1", "expanded shows the head too")
	require.NotContains(t, full, "earlier lines hidden")
}

// TestThinkingSummaryCollapsed pins the finished collapsed line: only the
// "Thought" label (plus duration) renders — no preview text, no [space]
// hint, no body — and expanding reveals the full box again.
func TestThinkingSummaryCollapsed(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	msg := thinkingMessage("m-sum", "The parser drops empty lines. Then it merges shards.\n\nMore detail here.", "done")
	item := NewAssistantMessageItem(&sty, msg).(*AssistantMessageItem)

	out := ansi.Strip(item.renderThinking(msg.ReasoningContent().Thinking, 100))
	require.Contains(t, out, "Thought", "label is shown")
	require.NotContains(t, out, "The parser drops empty lines.", "preview text is not rendered")
	require.NotContains(t, out, "More detail here.", "collapsed view hides the body")
	require.NotContains(t, out, "[space]", "expand hint is not rendered")
	require.Equal(t, 1, item.thinkingBoxHeight, "single line")

	// Expanding brings the full box back.
	item.ToggleExpanded()
	full := ansi.Strip(item.renderThinking(msg.ReasoningContent().Thinking, 100))
	require.Contains(t, full, "More detail here.", "expanded shows the full thinking")
}

// TestPulseProgressEaseOut pins the entrance-pulse curve: starts at 1,
// ends at 0, and is convex (ease-out cubic), not linear.
func TestPulseProgressEaseOut(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	msg := thinkingMessage("m-pulse", "thinking", "")
	item := NewAssistantMessageItem(&sty, msg).(*AssistantMessageItem)
	item.MarkJustArrived()

	p0 := item.pulseProgress()
	require.Greater(t, p0, 0.9, "pulse starts near full accent")

	// Half-way through the window the ease-out cubic is at 0.125,
	// well below the linear 0.5. Pin bornAt so the test is exact.
	item.bornAt = item.bornAt.Add(-assistantPulseDuration / 2)
	half := item.pulseProgress()
	require.InDelta(t, 0.125, half, 0.01, "ease-out cubic at midpoint")
}
