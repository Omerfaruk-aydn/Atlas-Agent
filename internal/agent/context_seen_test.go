package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

// writeStep is one step that writes a file of size bytes, and its result.
func writeStep(id string, size int, failed bool) []fantasy.Message {
	var output fantasy.ToolResultOutputContent = fantasy.ToolResultOutputContentText{Text: "written"}
	if failed {
		output = fantasy.ToolResultOutputContentError{Error: fmt.Errorf("permission denied")}
	}
	return []fantasy.Message{
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
			fantasy.ToolCallPart{ToolCallID: id, ToolName: "write", Input: `{"file_path":"index.html","content":"` + strings.Repeat("x", size) + `"}`},
		}},
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{ToolCallID: id, Output: output},
		}},
	}
}

// viewStep is one step that reads a file of size bytes.
func viewStep(id string, size int) []fantasy.Message {
	return []fantasy.Message{
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
			fantasy.ToolCallPart{ToolCallID: id, ToolName: "view", Input: `{"file_path":"` + id + `.js"}`},
		}},
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{ToolCallID: id, Output: fantasy.ToolResultOutputContentText{Text: strings.Repeat("const value = 1;\n", size/17)}},
		}},
	}
}

func resultText(msg fantasy.Message) string {
	text, _ := toolResultText(msg.Content[0].(fantasy.ToolResultPart).Output)
	return text
}

// The older kept steps lose the large outputs the model already read; the
// two most recent steps, the model's own calls and small outputs stay.
func TestCondensationReducesTheOlderKeptSteps(t *testing.T) {
	t.Parallel()
	msgs := []fantasy.Message{fantasy.NewUserMessage("build")}
	msgs = append(msgs, writeStep("big", 40_000, false)...)   // 1
	msgs = append(msgs, writeStep("failed", 40_000, true)...) // 3
	msgs = append(msgs, writeStep("small", 1_000, false)...)  // 5
	msgs = append(msgs, viewStep("read", 20_000)...)          // 7
	msgs = append(msgs, writeStep("recent", 40_000, false)...)
	msgs = append(msgs, viewStep("latest", 20_000)...)
	plan := epochPlan{boundary: 1, boundaries: []int{1}, firedAt: len(msgs)}

	out := reduceKeptSteps(msgs, plan)
	// A file body in the model's own call is never replaced: the model
	// imitated such notes in its next writes.
	require.Equal(t, msgs[1:8], out[1:8])
	require.Contains(t, resultText(out[8]), "Call recall with call_id read to read them again")
	require.Less(t, len(resultText(out[8])), 1000)
	require.Equal(t, msgs[9:], out[9:], "the two most recent steps stay whole")
	require.Greater(t, len(resultText(msgs[8])), 19_000, "the caller's messages are not changed")

	require.Equal(t, msgs, reduceKeptSteps(msgs, epochPlan{}), "nothing is reduced without a condensation")
}

// The whole pipeline must keep every request a byte-for-byte extension of
// the one before it between condensations, and leave earlier records as
// they were at a condensation, while the older kept outputs shrink.
func TestReductionsKeepThePrefixStable(t *testing.T) {
	t.Parallel()
	full := []fantasy.Message{fantasy.NewSystemMessage("system"), fantasy.NewUserMessage("build the island")}
	for i := range 80 {
		full = append(full, viewStep(fmt.Sprintf("v%d", i), 12_000)...)
		if i%10 == 0 {
			full = append(full, writeStep(fmt.Sprintf("w%d", i), 30_000, false)...)
		}
	}
	agent := &sessionAgent{}
	starts := stepStarts(full)
	var previous []fantasy.Message
	fires, largest := 0, 0
	for n := 1; n <= len(starts); n++ {
		end := len(full)
		if n < len(starts) {
			end = starts[n]
		}
		request, anchor, fired := agent.condenseWith(full[:end], epochTailTokensBreakpoints)
		largest = max(largest, messageTokensAll(request))
		if fired {
			fires++
			require.Equal(t, condensedAnchor, anchor)
			if at := lastCondensedRecord(previous); at >= 0 {
				require.Equal(t, previous[:at+1], request[:at+1], "condensation at step %d rewrote an earlier record", n)
			}
			kept := request[lastCondensedRecord(request)+1:]
			keptStarts := stepStarts(kept)
			recent := keptStarts[len(keptStarts)-seenKeepSteps]
			for i, msg := range kept {
				for _, part := range msg.Content {
					if call, ok := toolCallPart(part); ok && call.ToolName == "write" {
						require.Greater(t, len(call.Input), 30_000, "the model's own writes stay whole")
					}
					if result, ok := toolResultPart(part); ok && strings.HasPrefix(result.ToolCallID, "v") {
						text, _ := toolResultText(result.Output)
						if i < recent {
							require.Contains(t, text, "Call recall with call_id "+result.ToolCallID)
						} else {
							require.Greater(t, len(text), trimSeenMinBytes, "a recent result stays whole")
						}
					}
				}
			}
		} else if previous != nil {
			require.Equal(t, previous, request[:len(previous)], "request at step %d rewrote its prefix", n)
		}
		previous = request
	}
	require.Positive(t, fires)
	require.Less(t, largest, 3*epochTailTokensBreakpoints, "the context must stay bounded")
}
