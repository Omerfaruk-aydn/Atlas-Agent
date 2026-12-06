package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/db"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/stretchr/testify/require"
)

func runTodos(t *testing.T, ctx context.Context, tool fantasy.AgentTool, raw string) fantasy.ToolResponse {
	t.Helper()
	response, err := tool.Run(ctx, fantasy.ToolCall{ID: "c", Name: TodosToolName, Input: raw})
	require.NoError(t, err)
	return response
}

func TestTodosDependsOn(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { require.NoError(t, db.Release(dir)) })
	conn, err := db.Connect(t.Context(), dir)
	require.NoError(t, err)
	sessions := session.NewService(db.New(conn), conn)
	created, err := sessions.Create(t.Context(), "Deps")
	require.NoError(t, err)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, created.ID)
	tool := NewTodosTool(sessions)

	// Backward compatible: no id and no depends_on at all.
	flat := runTodos(t, ctx, tool, `{"todos":[{"content":"Plain","status":"pending","active_form":"Doing"}]}`)
	require.False(t, flat.IsError, flat.Content)

	ok := runTodos(t, ctx, tool, `{"todos":[
		{"id":"api","content":"API","status":"pending","active_form":"A"},
		{"id":"ui","content":"UI","status":"pending","active_form":"U","depends_on":["api"]}]}`)
	require.False(t, ok.IsError, ok.Content)
	got, err := sessions.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"api"}, got.Todos[1].DependsOn)

	unknown := runTodos(t, ctx, tool, `{"todos":[
		{"id":"api","content":"API","status":"pending","active_form":"A"},
		{"id":"ui","content":"UI","status":"pending","active_form":"U","depends_on":["nope"]}]}`)
	require.True(t, unknown.IsError)
	require.Contains(t, unknown.Content, "unknown")

	cycle := runTodos(t, ctx, tool, `{"todos":[
		{"id":"a","content":"A","status":"pending","active_form":"A","depends_on":["b"]},
		{"id":"b","content":"B","status":"pending","active_form":"B","depends_on":["a"]}]}`)
	require.True(t, cycle.IsError)
	require.Contains(t, cycle.Content, "cycle")

	// The rejected updates left the saved list alone.
	after, err := sessions.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, got.Todos, after.Todos)
}

func TestTodoJSONWithoutDependsOn(t *testing.T) {
	var item TodoItem
	require.NoError(t, json.Unmarshal([]byte(`{"content":"x","status":"pending","active_form":"y"}`), &item))
	require.Nil(t, item.DependsOn)
	out, err := json.Marshal(item)
	require.NoError(t, err)
	require.NotContains(t, string(out), "depends_on")
}
