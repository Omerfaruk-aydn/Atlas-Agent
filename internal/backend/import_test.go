package backend_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/backend"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func newImportBackend(t *testing.T) (*backend.Backend, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	wd := t.TempDir()
	srvCfg, err := config.Init(wd, "", false)
	require.NoError(t, err)
	b := backend.New(t.Context(), srvCfg, nil)
	clientID := uuid.New().String()
	ws, _, err := b.CreateWorkspace(proto.Workspace{ClientID: clientID, Path: wd, DataDir: filepath.Join(wd, ".atlas")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.DeleteWorkspace(ws.ID, clientID) })
	return b, ws.ID
}

func TestBackendImportUploadWritesSessionAndMessages(t *testing.T) {
	b, wsID := newImportBackend(t)
	data := []byte(`{"conversations":[{"uuid":"c1","name":"Window fix","chat_messages":[
{"sender":"human","text":"Why does the window close?"},
{"sender":"assistant","text":"A panicking goroutine exits the process."}]}]}`)
	imported, failures, err := b.ImportUploadedConversations(t.Context(), wsID, "conversations.json", data)
	require.NoError(t, err)
	require.Empty(t, failures)
	require.Len(t, imported, 1)
	require.Equal(t, "Window fix", imported[0].Title)
	require.Equal(t, 2, imported[0].Messages)

	sessions, err := b.ListSessions(t.Context(), wsID)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	require.Equal(t, imported[0].ID, sessions[0].ID)
	require.Contains(t, sessions[0].Tags, "imported")
	require.Contains(t, sessions[0].Tags, "imported:claude-export")

	messages, err := b.ListSessionMessages(t.Context(), wsID, imported[0].ID)
	require.NoError(t, err)
	require.Len(t, messages, 2)
	require.Equal(t, message.User, messages[0].Role)
	require.Equal(t, "Why does the window close?", messages[0].Content().Text)
	require.Equal(t, message.Assistant, messages[1].Role)
	require.Equal(t, "A panicking goroutine exits the process.", messages[1].Content().Text)
}

func TestBackendImportDiscoversLocalClaudeCode(t *testing.T) {
	b, wsID := newImportBackend(t)
	home := t.TempDir()
	t.Setenv("ATLAS_CHAT_IMPORT_HOME", home)
	dir := filepath.Join(home, ".claude", "projects", "demo")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	path := filepath.Join(dir, "session.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(`{"type":"user","timestamp":"2025-03-01T10:00:00Z","cwd":"/work/demo","message":{"role":"user","content":"Fix the bug"}}
{"type":"assistant","timestamp":"2025-03-01T10:00:05Z","message":{"role":"assistant","content":"Done."}}`), 0o644))

	sources, err := b.ImportSources(wsID)
	require.NoError(t, err)
	var claudeCount int
	for _, src := range sources {
		if src.ID == "claude-code" {
			require.True(t, src.Available)
			claudeCount = src.Conversations
		}
	}
	require.Equal(t, 1, claudeCount)

	list, err := b.ImportConversations(wsID, "claude-code")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "Fix the bug", list[0].Title)

	imported, failures, err := b.ImportSelectedConversations(t.Context(), wsID, "claude-code", []string{list[0].ID})
	require.NoError(t, err)
	require.Empty(t, failures)
	require.Len(t, imported, 1)
	require.Equal(t, 2, imported[0].Messages)
	require.Equal(t, "claude-code", imported[0].Source)
}

func TestBackendImportRejectsUnrecognizedFile(t *testing.T) {
	b, wsID := newImportBackend(t)
	_, _, err := b.ImportUploadedConversations(t.Context(), wsID, "notes.txt", []byte("not a chat export"))
	require.Error(t, err)
}
