package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func probeCall(tools []string, messages ...fantasy.Message) fantasy.Call {
	call := fantasy.Call{Prompt: messages}
	for _, name := range tools {
		call.Tools = append(call.Tools, fantasy.FunctionTool{Name: name, Description: name, InputSchema: map[string]any{"type": "object"}})
	}
	return call
}

func TestCacheProbeFindsTheFirstChangedSegment(t *testing.T) {
	t.Parallel()
	sys := fantasy.NewSystemMessage("system")
	user := fantasy.NewUserMessage("do it")
	reply := fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.TextPart{Text: "ok"}}}
	p := &cacheProbe{}

	_, broke := p.observe("m", probeCall([]string{"view"}, sys, user))
	require.False(t, broke, "the first call has nothing to compare with")

	// Appending keeps the prefix; cache markers are not content.
	marked := reply
	marked.ProviderOptions = fantasy.ProviderOptions{}
	_, broke = p.observe("m", probeCall([]string{"view"}, sys, user, marked))
	require.False(t, broke)

	b, broke := p.observe("m", probeCall([]string{"view", "edit"}, sys, user, reply))
	require.True(t, broke)
	require.Equal(t, "tools_changed", b.Reason)
	require.Equal(t, "tools +edit", b.Segment, "a break names the tool that changed")

	b, broke = p.observe("m", probeCall([]string{"view", "edit"}, fantasy.NewSystemMessage("system v2"), user, reply))
	require.True(t, broke)
	require.Equal(t, "system_changed", b.Reason)
	require.Equal(t, 0, b.Index)

	b, broke = p.observe("m", probeCall([]string{"view", "edit"}, fantasy.NewSystemMessage("system v2"), fantasy.NewUserMessage("changed"), reply))
	require.True(t, broke)
	require.Equal(t, "history_rewritten", b.Reason)
	require.Equal(t, 1, b.Index)
	require.Equal(t, "user:text part 0 text content", b.Segment)
	require.Positive(t, b.LostBytes)

	// Runtime context appended as a trailing system message and replaced
	// every step is not a history break.
	tail := &cacheProbe{}
	tail.observe("m", probeCall(nil, sys, user, fantasy.NewSystemMessage("step 1 of 40")))
	b, broke = tail.observe("m", probeCall(nil, sys, user, reply, fantasy.NewSystemMessage("step 2 of 40")))
	require.True(t, broke)
	require.Equal(t, "dynamic_tail", b.Reason)

	b, broke = p.observe("other", probeCall([]string{"view", "edit"}, fantasy.NewSystemMessage("system v2")))
	require.True(t, broke)
	require.Equal(t, "model_changed", b.Reason)

	require.False(t, p.settle(500, false))
	require.True(t, p.settle(0, false), "a read that drops to zero with an unchanged prefix is the provider's miss")
	require.False(t, p.settle(0, false))
	require.False(t, (*cacheProbe)(nil).settle(0, false))
}

func TestToolDifferenceNamesTheChange(t *testing.T) {
	t.Parallel()
	sigs := func(call fantasy.Call) []toolSig { return toolSignatures(call.Tools) }
	base := sigs(probeCall([]string{"view", "edit"}))
	require.Equal(t, "-edit", toolDifference(base, sigs(probeCall([]string{"view"}))))
	require.Equal(t, "order at edit", toolDifference(base, sigs(probeCall([]string{"edit", "view"}))))
	changed := probeCall([]string{"view", "edit"})
	changed.Tools[1] = fantasy.FunctionTool{Name: "edit", Description: "new", InputSchema: map[string]any{"type": "object"}}
	require.Equal(t, "edit description", toolDifference(base, sigs(changed)))
}

// A step's results, stored one per message, are sent again as the single
// tool message the running turn sent, so the next turn starts from the same
// cached shape.
func TestStoredToolResultsJoinIntoOneMessage(t *testing.T) {
	t.Parallel()
	result := func(id string) fantasy.Message {
		return fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{ToolCallID: id, Output: fantasy.ToolResultOutputContentText{Text: id}},
		}}
	}
	call := fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
		fantasy.ToolCallPart{ToolCallID: "a", ToolName: "view"}, fantasy.ToolCallPart{ToolCallID: "b", ToolName: "view"},
	}}
	var history []fantasy.Message
	history = append(history, call)
	history = appendToolResults(history, result("a"))
	history = appendToolResults(history, result("b"))
	history = append(history, call)
	history = appendToolResults(history, result("c"))
	require.Len(t, history, 4)
	require.Len(t, history[1].Content, 2)
	require.Equal(t, "b", history[1].Content[1].(fantasy.ToolResultPart).ToolCallID)
	require.Len(t, history[3].Content, 1)
}
