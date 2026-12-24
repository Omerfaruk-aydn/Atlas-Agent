package webui

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func TestManageImportUploadCreatesVisibleSession(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	content := `{"type":"user","message":{"role":"user","content":"Hello from Claude Code"}}
{"type":"assistant","message":{"role":"assistant","content":"Welcome to Atlas"}}`
	status, body := b.raw(http.MethodPost, wsPath(ws.ID, "/import/upload"), map[string]any{"filename": "chat.jsonl", "content": content})
	require.Equal(t, http.StatusOK, status, body)
	var result proto.ChatImportResponse
	require.NoError(t, json.Unmarshal([]byte(body), &result))
	require.Len(t, result.Imported, 1)
	require.Empty(t, result.Errors)
	require.Equal(t, "Hello from Claude Code", result.Imported[0].Title)
	require.Equal(t, 2, result.Imported[0].Messages)

	var sessions []proto.Session
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/sessions"), nil, &sessions))
	require.Len(t, sessions, 1)
	require.Equal(t, result.Imported[0].ID, sessions[0].ID)

	var messages []proto.Message
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/sessions", "/", sessions[0].ID, "/messages"), nil, &messages))
	require.Len(t, messages, 2)

	status, body = b.raw(http.MethodPost, wsPath(ws.ID, "/import/upload"), map[string]any{"filename": "notes.txt", "content": "hello"})
	require.Equal(t, http.StatusBadRequest, status, body)

	var sources []proto.ChatImportSource
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/import/sources"), nil, &sources))
	require.NotEmpty(t, sources)
}

func TestManageAgentsAndMCPCRUD(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	save := map[string]any{
		"subagent": map[string]any{
			"name": "reviewer", "description": "Reviews changes carefully.", "instructions": "Review the diff.", "read_only": true,
		},
		"user_scope": false,
	}
	status, body := b.raw(http.MethodPost, wsPath(ws.ID, "/agents"), save)
	require.Equal(t, http.StatusOK, status, body)

	var agents []proto.Subagent
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/agents"), nil, &agents))
	found := false
	for _, agent := range agents {
		if agent.Name == "reviewer" {
			found = true
			require.True(t, agent.ReadOnly)
		}
	}
	require.True(t, found, "saved agent must be listed")

	status, body = b.raw(http.MethodDelete, wsPath(ws.ID, "/agents/reviewer"), nil)
	require.Equal(t, http.StatusOK, status, body)
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/agents"), nil, &agents))
	for _, agent := range agents {
		require.NotEqual(t, "reviewer", agent.Name)
	}

	mcp := map[string]any{"type": "stdio", "command": "npx", "args": []string{"-y", "example-mcp"}, "timeout": 15}
	status, body = b.raw(http.MethodPut, wsPath(ws.ID, "/mcp/demo"), mcp)
	require.Equal(t, http.StatusOK, status, body)
	var servers []mcpServerView
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/mcp/servers"), nil, &servers))
	require.Len(t, servers, 1)
	require.Equal(t, "demo", servers[0].Name)
	require.Equal(t, "npx", servers[0].Command)
	require.Equal(t, 15, servers[0].Timeout)

	status, body = b.raw(http.MethodDelete, wsPath(ws.ID, "/mcp/demo"), nil)
	require.Equal(t, http.StatusNoContent, status, body)
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/mcp/servers"), nil, &servers))
	require.Empty(t, servers)
}

func TestManageProjectEnvironmentDeveloper(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	var project map[string]any
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/project"), nil, &project))
	require.Equal(t, h.project, project["path"])

	var env map[string]any
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/environment"), nil, &env))
	require.NotEmpty(t, env["os"])

	status, body := b.raw(http.MethodPost, wsPath(ws.ID, "/environment"), map[string]any{"detect_toolchains": false})
	require.Equal(t, http.StatusOK, status, body)

	var dev map[string]any
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/developer"), nil, &dev))
	require.Equal(t, false, dev["debug"])
	status, body = b.raw(http.MethodPost, wsPath(ws.ID, "/developer"), map[string]any{"debug": false, "debug_lsp": false})
	require.Equal(t, http.StatusOK, status, body)

	var usage map[string]any
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/usage"), nil, &usage))
	require.Equal(t, float64(0), usage["sessions"])
}
