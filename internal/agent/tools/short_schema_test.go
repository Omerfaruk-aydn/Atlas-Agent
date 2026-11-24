package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/db"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/stretchr/testify/require"
)

type shortSchemaParams struct {
	URL     string   `json:"url" description:"The page to open; must be an absolute http or https URL."`
	Actions []string `json:"actions,omitempty" description:"Steps to run after the page loads."`
	Mode    string   `json:"mode,omitempty" enum:"fast,full" description:"How thoroughly to load."`
}

func TestShortSchemaListsTheToolAndChecksTheFullContract(t *testing.T) {
	t.Parallel()
	ran := 0
	tool := fantasy.NewAgentTool("browser", "Drive a real browser.\n\nLong instructions follow here with many details.", func(context.Context, shortSchemaParams, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		ran++
		return fantasy.NewTextResponse("done"), nil
	})
	short := ShortSchemaTool(tool)
	info := short.Info()

	require.Equal(t, "browser", info.Name)
	require.NotContains(t, info.Description, "Long instructions")
	// The description is the tool's one-line hint; the capability index says
	// once that arguments come from tool_search, and a call without them is
	// refused with that pointer.
	require.Equal(t, ToolHint("browser", tool.Info().Description), info.Description)
	require.NotEmpty(t, info.Description)
	// Required arguments stay by name, so a model does not take the tool
	// for one without arguments; types and descriptions do not.
	require.Equal(t, map[string]any{"url": map[string]any{}}, info.Parameters)
	require.Empty(t, info.Required)
	encoded, err := json.Marshal(info)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "absolute http")
	require.Less(t, len(encoded), 300, "a listed tool must stay small")
	// The original definition is untouched.
	require.Contains(t, fmt.Sprint(tool.Info().Parameters), "absolute http")

	// The advertised schema accepts anything, so the tool checks its own.
	require.NoError(t, fantasy.ValidateToolInput(info, `{"url":1}`))
	refused, err := short.Run(t.Context(), fantasy.ToolCall{Input: `{"mode":"slow"}`})
	require.NoError(t, err)
	require.True(t, refused.IsError)
	require.Contains(t, refused.Content, "browser was NOT run")
	require.Contains(t, refused.Content, `tool_search {"names":["browser"]}`)
	require.Zero(t, ran)

	response, err := short.Run(t.Context(), fantasy.ToolCall{Input: `{"url":"https://example.com","mode":"fast"}`})
	require.NoError(t, err)
	require.Equal(t, "done", response.Content)
	require.Equal(t, 1, ran)
}

func TestToolSearchReturnsFullInstructionsWhenTheListIsStable(t *testing.T) {
	t.Parallel()
	browser := fantasy.NewAgentTool("browser", "Drive a real browser.\n\nFull procedure: snapshot first.", func(context.Context, shortSchemaParams, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse("unused"), nil
	})
	view := fantasy.NewAgentTool("view", "Read a file.", func(context.Context, shortSchemaParams, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse("unused"), nil
	})
	var loaded []string
	search := NewToolSearchTool(ToolSearchOptions{
		Palette:  func(context.Context) []fantasy.AgentTool { return []fantasy.AgentTool{browser, view} },
		Deferred: func(context.Context) bool { return true },
		Load:     func(_ context.Context, names []string) error { loaded = append(loaded, names...); return nil },
		Protocol: func(name string) string {
			if name == "browser" {
				return "BROWSER PROTOCOL"
			}
			return ""
		},
	})
	ctx := WithFullSchemas(t.Context(), []string{"view"})
	r, err := search.Run(ctx, fantasy.ToolCall{Input: `{"names":["browser","view"]}`})
	require.NoError(t, err)
	require.False(t, r.IsError, r.Content)
	var reply struct {
		Next    string                    `json:"next"`
		Details map[string]map[string]any `json:"details"`
	}
	require.NoError(t, json.Unmarshal([]byte(r.Content), &reply))
	require.Contains(t, reply.Next, "callable now")
	require.Contains(t, reply.Details["browser"]["description"], "Full procedure: snapshot first.")
	require.Equal(t, "BROWSER PROTOCOL", reply.Details["browser"]["protocol"])
	require.NotNil(t, reply.Details["browser"]["input_schema"])
	require.NotContains(t, reply.Details, "view", "a tool already advertised in full is not repeated")
	require.ElementsMatch(t, []string{"browser", "view"}, loaded)

	// Without a stable list the reply keeps the load-on-next-step contract.
	r, err = search.Run(t.Context(), fantasy.ToolCall{Input: `{"names":["browser"]}`})
	require.NoError(t, err)
	require.Contains(t, r.Content, "next step")
	require.NotContains(t, r.Content, "Full procedure")
}

func TestRecallReturnsStoredOutputInPages(t *testing.T) {
	t.Parallel()
	conn, err := db.Connect(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	q := db.New(conn)
	sessions := session.NewService(q, conn)
	messages := message.NewService(q)
	current, err := sessions.Create(t.Context(), "today")
	require.NoError(t, err)
	_, err = messages.Create(t.Context(), current.ID, message.CreateMessageParams{Role: message.Assistant, Parts: []message.ContentPart{
		message.ToolCall{ID: "v1", Name: "view", Input: `{"file_path":"index.html"}`, Finished: true},
		message.ToolCall{ID: "b1", Name: "bash", Input: `{"command":"make"}`, Finished: true},
	}})
	require.NoError(t, err)
	body := ""
	for i := range 1000 {
		body += fmt.Sprintf("line %d\n", i)
	}
	_, err = messages.Create(t.Context(), current.ID, message.CreateMessageParams{Role: message.Tool, Parts: []message.ContentPart{
		message.ToolResult{ToolCallID: "v1", Name: "view", Content: body},
		message.ToolResult{ToolCallID: "b1", Name: "bash", Content: "make: *** failed", IsError: true},
	}})
	require.NoError(t, err)

	tool := NewRecallTool(messages, func(context.Context) string { return current.ID })
	run := func(input string) fantasy.ToolResponse {
		r, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "r", Name: RecallToolName, Input: input})
		require.NoError(t, err)
		return r
	}
	first := run(`{"call_id":"v1"}`)
	require.False(t, first.IsError)
	require.Contains(t, first.Content, "Stored output of view call v1")
	require.Contains(t, first.Content, "line 0\n")
	require.Contains(t, first.Content, "line 399")
	require.NotContains(t, first.Content, "line 400\n")
	require.Contains(t, first.Content, "Continue with offset 400.")
	page := run(`{"call_id":"v1","offset":990,"limit":50}`)
	require.Contains(t, page.Content, "line 999")
	require.NotContains(t, page.Content, "Continue with offset")
	failed := run(`{"call_id":"b1"}`)
	require.True(t, failed.IsError)
	require.Contains(t, failed.Content, "make: *** failed")
	require.True(t, run(`{"call_id":"missing"}`).IsError)
}
