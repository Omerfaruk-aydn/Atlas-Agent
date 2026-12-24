package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/stretchr/testify/require"
)

func TestContextInspectorExcludesResultsWithoutMutatingHistory(t *testing.T) {
	t.Parallel()
	store := engineering.NewStore(t.TempDir())
	a := &sessionAgent{engineering: store}
	message := fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{fantasy.ToolResultPart{ToolCallID: "result", Output: fantasy.ToolResultOutputContentText{Text: "original output"}}}}
	var pins []string
	_, err := a.inspectContext(t.Context(), "session", "model", 0, []fantasy.Message{message}, nil, 0, &pins)
	require.NoError(t, err)
	require.NoError(t, store.ContextControl(t.Context(), t.TempDir(), "session", "context_exclude", "result"))
	out, err := a.inspectContext(t.Context(), "session", "model", 1, []fantasy.Message{message}, nil, 0, &pins)
	require.NoError(t, err)
	result, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](out[0].Content[0])
	require.True(t, ok)
	require.Equal(t, "result", result.ToolCallID)
	text, _ := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](result.Output)
	require.Contains(t, text.Text, "excluded by user")
	original, _ := fantasy.AsMessagePart[fantasy.ToolResultPart](message.Content[0])
	originalText, _ := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](original.Output)
	require.Equal(t, "original output", originalText.Text)
	require.Error(t, store.ContextControl(t.Context(), t.TempDir(), "session", "context_exclude", "mandatory-system"))
}

func TestContextPinsAreBoundedAndContained(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "source.txt"), []byte("source"), 0o600))
	store := engineering.NewStore(t.TempDir())
	require.NoError(t, store.ContextControl(t.Context(), root, "session", "context_pin", "source.txt"))
	require.Error(t, store.ContextControl(t.Context(), root, "session", "context_pin", "../outside.txt"))
	_, prefs, err := store.ReadContext(t.Context(), "session")
	require.NoError(t, err)
	require.Equal(t, []string{"source.txt"}, prefs.PinnedPaths)
}

func TestContextInspectorListsInstructionSourcesWithoutDoubleCounting(t *testing.T) {
	t.Parallel()
	store := engineering.NewStore(t.TempDir())
	a := &sessionAgent{engineering: store}
	var pins []string
	input := fantasy.NewSystemMessage(`<project_context><file path="AGENTS.md" origin="project" scope=".">Follow project rules.</file></project_context>`)
	_, err := a.inspectContext(t.Context(), "session", "model", 0, []fantasy.Message{input}, nil, 0, &pins)
	require.NoError(t, err)
	manifest, _, err := store.ReadContext(t.Context(), "session")
	require.NoError(t, err)
	require.Len(t, manifest.Entries, 2)
	require.Equal(t, "AGENTS.md", manifest.Entries[1].Name)
	require.Equal(t, "instruction-source", manifest.Entries[1].Kind)
	require.NotEmpty(t, manifest.Entries[1].ParentID)
	require.Equal(t, manifest.Entries[0].EstimatedTokens, manifest.EstimatedTokens)
}

func TestContextInspectorRecordsSentToolTokens(t *testing.T) {
	t.Parallel()
	store := engineering.NewStore(t.TempDir())
	a := &sessionAgent{engineering: store}
	var pins []string
	messages := []fantasy.Message{
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
			fantasy.ToolCallPart{ToolCallID: "call-1", ToolName: "view", Input: `{"file_path":"README.md"}`},
		}},
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{ToolCallID: "call-1", Output: fantasy.ToolResultOutputContentText{Text: strings.Repeat("x", 400)}},
		}},
	}
	_, err := a.inspectContext(t.Context(), "session", "provider/model", 3, messages, nil, 0, &pins)
	require.NoError(t, err)
	payload, err := store.ReadContextPayload(t.Context(), "session")
	require.NoError(t, err)
	require.Greater(t, payload.ToolCallTokens["call-1"], 0)
	require.Equal(t, 100, payload.ToolResultTokens["call-1"], "400 runes at 4 chars per token")

	// An excluded result is replaced by its short marker in the request.
	require.NoError(t, store.ContextControl(t.Context(), t.TempDir(), "session", "context_exclude", "call-1"))
	_, err = a.inspectContext(t.Context(), "session", "provider/model", 4, messages, nil, 0, &pins)
	require.NoError(t, err)
	payload, err = store.ReadContextPayload(t.Context(), "session")
	require.NoError(t, err)
	require.Less(t, payload.ToolResultTokens["call-1"], 30)
}

func TestContextInspectorRecordsSentMessageInventory(t *testing.T) {
	t.Parallel()
	store := engineering.NewStore(t.TempDir())
	a := &sessionAgent{engineering: store}
	var pins []string
	messages := []fantasy.Message{
		fantasy.NewSystemMessage("system prompt"),
		fantasy.NewUserMessage("hello"),
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
			fantasy.ReasoningPart{Text: strings.Repeat("r", 40)},
			fantasy.TextPart{Text: "answer"},
			fantasy.ToolCallPart{ToolCallID: "call-1", ToolName: "bash", Input: `{"command":"echo hi"}`},
		}},
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{ToolCallID: "call-1", Output: fantasy.ToolResultOutputContentText{Text: strings.Repeat("x", 400)}},
		}},
	}
	_, err := a.inspectContext(t.Context(), "session", "provider/model", 3, messages, nil, 0, &pins)
	require.NoError(t, err)
	payload, err := store.ReadContextPayload(t.Context(), "session")
	require.NoError(t, err)
	require.Len(t, payload.Messages, 4)
	require.Equal(t, "system", payload.Messages[0].Role)
	require.Equal(t, "text", payload.Messages[1].Parts[0].Kind)
	assistant := payload.Messages[2].Parts
	require.Len(t, assistant, 3)
	require.Equal(t, "reasoning", assistant[0].Kind)
	require.Equal(t, 10, assistant[0].Tokens)
	require.Equal(t, "text", assistant[1].Kind)
	require.Equal(t, "tool_call", assistant[2].Kind)
	require.Equal(t, "bash", assistant[2].ToolName)
	require.Equal(t, "call-1", assistant[2].ToolCallID)
	result := payload.Messages[3].Parts[0]
	require.Equal(t, "tool_result", result.Kind)
	require.Equal(t, "call-1", result.ToolCallID)
	require.Equal(t, "bash", result.ToolName, "results are linked back to their tool call")
	require.Equal(t, 100, result.Tokens)
	require.Len(t, result.Text, 400)
}

func TestContextInspectorRecordsRawSystemAndToolPayload(t *testing.T) {
	t.Parallel()
	store := engineering.NewStore(t.TempDir())
	a := &sessionAgent{engineering: store}
	var pins []string
	input := []fantasy.Message{
		fantasy.NewSystemMessage("You are Atlas."),
		fantasy.NewSystemMessage("Project rules apply."),
		fantasy.NewUserMessage("hi"),
	}
	tool := fantasy.NewAgentTool("echo", "Echo text.", func(_ context.Context, in struct {
		Text string `json:"text"`
	}, _ fantasy.ToolCall,
	) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(in.Text), nil
	})
	_, err := a.inspectContext(t.Context(), "session", "provider/model", 2, input, []fantasy.AgentTool{tool}, 0, &pins)
	require.NoError(t, err)
	payload, err := store.ReadContextPayload(t.Context(), "session")
	require.NoError(t, err)
	require.Equal(t, "session", payload.SessionID)
	require.Equal(t, 2, payload.Step)
	require.Len(t, payload.System, 2)
	require.Equal(t, "You are Atlas.", payload.System[0].Text)
	require.Equal(t, "Project rules apply.", payload.System[1].Text)
	require.Len(t, payload.Tools, 1)
	require.Equal(t, "echo", payload.Tools[0].Name)
	require.Equal(t, "Echo text.", payload.Tools[0].Description)
	require.Contains(t, string(payload.Tools[0].InputSchema), `"text"`)
}
