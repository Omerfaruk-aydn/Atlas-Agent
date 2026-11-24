package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/anthropic"
	"github.com/stretchr/testify/require"
)

// epochSession builds a turn of steps, each reasoning, reading a large file
// and editing it, so the history grows by about 3.5K tokens per step.
func epochSession(steps int) []fantasy.Message {
	msgs := []fantasy.Message{fantasy.NewSystemMessage("system"), fantasy.NewUserMessage("build the island")}
	for i := range steps {
		view, edit := fmt.Sprintf("v%d", i), fmt.Sprintf("e%d", i)
		msgs = append(msgs,
			fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
				fantasy.ReasoningPart{Text: strings.Repeat("think ", 400)},
				fantasy.TextPart{Text: fmt.Sprintf("Step %d: adjusting the jetty.", i)},
				fantasy.ToolCallPart{ToolCallID: view, ToolName: "view", Input: `{"file_path":"index.html"}`},
			}},
			fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
				fantasy.ToolResultPart{ToolCallID: view, Output: fantasy.ToolResultOutputContentText{Text: "<html>\n" + strings.Repeat("line of code\n", 800)}},
			}},
			fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
				fantasy.ToolCallPart{ToolCallID: edit, ToolName: "edit", Input: `{"file_path":"index.html","old_string":"` + strings.Repeat("a", 700) + `","new_string":"b"}`},
			}},
			fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
				fantasy.ToolResultPart{ToolCallID: edit, Output: fantasy.ToolResultOutputContentText{Text: "edited"}},
			}},
		)
	}
	return msgs
}

func TestEpochsWaitForTheThreshold(t *testing.T) {
	t.Parallel()
	msgs := epochSession(3)
	require.Zero(t, planEpochs(msgs, epochTailTokens).boundary)
	out, anchor, fired := (&sessionAgent{}).condenseWith(msgs, epochTailTokens)
	require.Equal(t, msgs, out)
	require.Empty(t, anchor)
	require.False(t, fired)
}

func TestEpochCondensesOlderStepsIntoOneRecord(t *testing.T) {
	t.Parallel()
	msgs := epochSession(40)
	plan := planEpochs(msgs, epochTailTokens)
	require.Positive(t, plan.boundary)
	out := condenseHistory(msgs, plan.boundary)

	require.Less(t, messageTokensAll(out), messageTokensAll(msgs)/2, "condensing must remove most of the history")
	// System and user messages stay first and verbatim.
	require.Equal(t, msgs[0], out[0])
	require.Equal(t, msgs[1], out[1])
	record := out[2]
	require.Equal(t, fantasy.MessageRoleUser, record.Role)
	text := record.Content[0].(fantasy.TextPart).Text
	require.True(t, strings.HasPrefix(text, condensedMarker))
	require.Contains(t, text, "Step 0: adjusting the jetty.")
	// The same read repeated is listed once, with its latest result.
	require.Equal(t, 1, strings.Count(text, `view {"file_path":"index.html"}`))
	require.Regexp(t, `  • view \{"file_path":"index.html"\} \(\d+ times, last shown\) → <html> \(801 lines\) \[call_id v\d+\]`, text)
	require.NotContains(t, text, "[call_id v0]")
	// Successful edits are summed up per file, without their arguments.
	require.Regexp(t, `Files changed in these steps \(their current content is on disk\):\n- index.html: edit ×\d+\n</condensed_steps>$`, text)
	require.NotContains(t, text, "[call_id e0]")
	require.NotContains(t, text, "think think")
	require.NotContains(t, text, strings.Repeat("a", 700))
	// The tail is the original messages from the boundary on, untouched.
	require.Equal(t, msgs[plan.boundary:], out[3:])
	require.Equal(t, fantasy.MessageRoleAssistant, out[3].Role)
	// The recent steps stay whole.
	require.GreaterOrEqual(t, len(stepStarts(out[3:])), epochMinKeepSteps)
	require.Equal(t, 2, lastCondensedRecord(out))
}

// Between condensations every request must extend the previous one byte for
// byte, so the provider can reuse its cached prefix; and condensations must
// be rare.
func TestEpochsKeepThePrefixStableBetweenCondensations(t *testing.T) {
	t.Parallel()
	full := epochSession(120)
	starts := stepStarts(full)
	var previous []fantasy.Message
	fires, lastBoundary := 0, 0
	for n := 1; n < len(starts); n++ {
		end := starts[n]
		plan := planEpochs(full[:end], epochTailTokens)
		request := condenseHistory(full[:end], plan.boundaries...)
		if plan.boundary != lastBoundary {
			require.True(t, plan.fired, "a moved boundary must report the condensation at step %d", n)
			fires++
			lastBoundary = plan.boundary
			// Records are append-only: everything through the previous
			// record is sent again unchanged, so only the new record and
			// the steps after it are written to the cache.
			if previous != nil {
				if at := lastCondensedRecord(previous); at >= 0 {
					require.Equal(t, previous[:at+1], request[:at+1], "condensation at step %d rewrote an earlier record", n)
					require.Equal(t, at+1, lastCondensedRecord(request), "the new record follows the previous one")
				}
			}
		} else if previous != nil {
			require.False(t, plan.fired)
			require.Equal(t, previous, request[:len(previous)], "request at step %d rewrote its prefix", n)
		}
		previous = request
	}
	require.Positive(t, fires)
	require.LessOrEqual(t, fires, len(starts)/epochCooldownSteps+1)
}

func TestEpochKeepsUserMessagesAndCannotSplitAStep(t *testing.T) {
	t.Parallel()
	msgs := epochSession(20)
	// A second user turn in the middle and a step with two assistant
	// messages in a row.
	mid := 2 + 4*10
	msgs = append(msgs[:mid:mid], append([]fantasy.Message{fantasy.NewUserMessage("also add gulls")}, msgs[mid:]...)...)
	msgs = append(msgs[:mid+1:mid+1], append([]fantasy.Message{{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.TextPart{Text: "thinking aloud"}}}}, msgs[mid+1:]...)...)
	for _, start := range stepStarts(msgs) {
		require.NotEqual(t, fantasy.MessageRoleAssistant, msgs[start-1].Role)
	}
	plan := planEpochs(msgs, 8_000)
	require.Greater(t, plan.boundary, mid)
	out := condenseHistory(msgs, plan.boundary)
	var users []string
	for _, msg := range out[:len(out)-len(msgs[plan.boundary:])] {
		require.NotEqual(t, fantasy.MessageRoleTool, msg.Role, "tool messages before the boundary are folded into the record")
		if msg.Role == fantasy.MessageRoleUser {
			text := msg.Content[0].(fantasy.TextPart).Text
			if !strings.HasPrefix(text, condensedMarker) {
				users = append(users, text)
			}
		}
	}
	require.Equal(t, []string{"build the island", "also add gulls"}, users)
	// Every call kept whole still has its result.
	results := map[string]bool{}
	for _, msg := range out {
		for _, part := range msg.Content {
			if r, ok := toolResultPart(part); ok {
				results[r.ToolCallID] = true
			}
		}
	}
	for _, msg := range out {
		for _, part := range msg.Content {
			if c, ok := toolCallPart(part); ok {
				require.True(t, results[c.ToolCallID], c.ToolCallID)
			}
		}
	}
}

func TestCondensedRecordKeepsWhatCannotBeRecreated(t *testing.T) {
	t.Parallel()
	msgs := []fantasy.Message{
		fantasy.NewUserMessage("go"),
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
			fantasy.ToolCallPart{ToolCallID: "q", ToolName: "question", Input: `{"question":"Which color?"}`},
			fantasy.ToolCallPart{ToolCallID: "b", ToolName: "bash", Input: `{"command":"go test ./..."}`},
			fantasy.ToolCallPart{ToolCallID: "s", ToolName: "browser", Input: `{"action":"screenshot"}`},
		}},
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{ToolCallID: "q", Output: fantasy.ToolResultOutputContentText{Text: "Use a warm red for the lighthouse stripes."}},
			fantasy.ToolResultPart{ToolCallID: "b", Output: fantasy.ToolResultOutputContentError{Error: fmt.Errorf("\n--- FAIL: TestJetty\nmore")}},
			fantasy.ToolResultPart{ToolCallID: "s", Output: fantasy.ToolResultOutputContentMedia{Data: "AAAA", MediaType: "image/png", Text: "Captured at 1920x1080"}},
		}},
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.TextPart{Text: "next"}}},
	}
	text := condenseHistory(msgs, 3)[1].Content[0].(fantasy.TextPart).Text
	require.Contains(t, text, "→ Use a warm red for the lighthouse stripes. [call_id q]")
	require.Contains(t, text, "→ error: --- FAIL: TestJetty [call_id b]")
	require.Contains(t, text, "→ image/png; Captured at 1920x1080 [call_id s]")
}

func messageTokensAll(msgs []fantasy.Message) int {
	total := 0
	for _, msg := range msgs {
		total += messageTokens(msg)
	}
	return total
}

// Steps that each write a large file must not keep the context large: the
// kept steps are chosen by size, so the condensation still shrinks it.
func TestEpochKeepsRecentStepsWithinABudget(t *testing.T) {
	t.Parallel()
	msgs := []fantasy.Message{fantasy.NewUserMessage("build")}
	for i := range 30 {
		id := fmt.Sprintf("w%d", i)
		msgs = append(msgs,
			fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
				fantasy.ToolCallPart{ToolCallID: id, ToolName: "write", Input: `{"file_path":"index.html","content":"` + strings.Repeat("x", 48_000) + `"}`},
			}},
			fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
				fantasy.ToolResultPart{ToolCallID: id, Output: fantasy.ToolResultOutputContentText{Text: "written"}},
			}},
		)
	}
	starts := stepStarts(msgs)
	fires, largest := 0, 0
	for n := 1; n <= len(starts); n++ {
		end := len(msgs)
		if n < len(starts) {
			end = starts[n]
		}
		plan := planEpochs(msgs[:end], epochTailTokensBreakpoints)
		out := condenseHistory(msgs[:end], plan.boundary)
		largest = max(largest, messageTokensAll(out))
		if plan.fired {
			fires++
			require.Equal(t, epochMinKeepSteps, len(stepStarts(out)), "only what fits the budget stays whole")
		}
	}
	require.Positive(t, fires)
	require.Less(t, largest, 4*epochTailTokensBreakpoints, "the context must stay bounded")
}

// Reasoning signatures are replayed and billed, so they count toward the
// tail that starts a condensation.
func TestEpochCountsReasoningSignatures(t *testing.T) {
	t.Parallel()
	plain := fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.ReasoningPart{Text: "short"}}}
	signed := fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.ReasoningPart{
		Text:            "short",
		ProviderOptions: fantasy.ProviderOptions{anthropic.Name: &anthropic.ReasoningOptionMetadata{Signature: strings.Repeat("s", 8000)}},
	}}}
	require.Greater(t, messageTokens(signed), messageTokens(plain)+1900)
}
