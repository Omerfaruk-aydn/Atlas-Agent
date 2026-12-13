package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

type fakeMegaTool struct {
	info fantasy.ToolInfo
}

func (f fakeMegaTool) Info() fantasy.ToolInfo { return f.info }
func (f fakeMegaTool) Run(context.Context, fantasy.ToolCall) (fantasy.ToolResponse, error) {
	return fantasy.NewTextResponse("ok"), nil
}
func (f fakeMegaTool) ProviderOptions() fantasy.ProviderOptions   { return nil }
func (f fakeMegaTool) SetProviderOptions(fantasy.ProviderOptions) {}

func newFakeMegaTool() fantasy.AgentTool {
	params := map[string]any{
		"action": map[string]any{
			"type": "string",
			"enum": []string{"click", "navigate", "screenshot", "type"},
		},
		"url":        map[string]any{"type": "string", "description": "URL for navigate action"},
		"selector":   map[string]any{"type": "string", "description": "CSS selector for click or type"},
		"text":       map[string]any{"type": "string", "description": "Text to type during type action"},
		"full_page":  map[string]any{"type": "boolean", "description": "Capture full page during screenshot"},
		"extra_blob": map[string]any{"type": "string", "description": strings.Repeat("mega schema padding ", 600)},
	}
	return fakeMegaTool{
		info: fantasy.ToolInfo{
			Name:        "mega_browser",
			Description: "Drive browser actions.\n\nclick: click an element.\n\nnavigate: open a URL.\n\nscreenshot: capture pixels.",
			Parameters:  params,
			Required:    []string{"action"},
		},
	}
}

func TestToolSearchCompactAndActionScopedSchemas(t *testing.T) {
	mega := newFakeMegaTool()
	searchTool := NewToolSearchTool(ToolSearchOptions{
		Palette:  func(context.Context) []fantasy.AgentTool { return []fantasy.AgentTool{mega} },
		Deferred: func(context.Context) bool { return true },
		Load:     func(context.Context, []string) error { return nil },
	})

	ctx := WithFullSchemas(context.Background(), []string{})

	// 1. Auto-compact directory mode when loading a >10 KB mega-tool without action.
	dirInput, err := json.Marshal(ToolSearchParams{Names: []string{"mega_browser"}})
	require.NoError(t, err)
	dirResp, err := searchTool.Run(ctx, fantasy.ToolCall{ID: "1", Name: ToolSearchToolName, Input: string(dirInput)})
	require.NoError(t, err)
	require.False(t, dirResp.IsError)
	require.Contains(t, dirResp.Content, `"schema_scope":"compact_directory"`)
	require.Contains(t, dirResp.Content, `"actions":["click","navigate","screenshot","type"]`)
	require.Less(t, len(dirResp.Content), 3000)

	// 2. Action-scoped schema returns only relevant action params.
	actInput, err := json.Marshal(ToolSearchParams{Names: []string{"mega_browser"}, Action: "navigate"})
	require.NoError(t, err)
	actResp, err := searchTool.Run(ctx, fantasy.ToolCall{ID: "2", Name: ToolSearchToolName, Input: string(actInput)})
	require.NoError(t, err)
	require.False(t, actResp.IsError)
	require.Contains(t, actResp.Content, `"schema_scope":"action_scoped"`)
	require.Contains(t, actResp.Content, `"scoped_action":"navigate"`)
	require.NotContains(t, actResp.Content, "extra_blob")
	require.Less(t, len(actResp.Content), 3000)
}
