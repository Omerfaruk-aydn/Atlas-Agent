package chatimport

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseClaudeCodeSkipsSyntheticAndSidechain(t *testing.T) {
	t.Parallel()
	data := []byte(`{"type":"summary","summary":"Fix the login flow"}
{"type":"user","timestamp":"2025-03-01T10:00:00Z","cwd":"/work/demo","message":{"role":"user","content":"Please fix the bug"}}
{"type":"assistant","timestamp":"2025-03-01T10:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"I will inspect the files."},{"type":"tool_use","name":"Read","input":{}}]}}
{"type":"user","isMeta":true,"timestamp":"2025-03-01T10:00:06Z","message":{"role":"user","content":"meta"}}
{"type":"user","isSidechain":true,"timestamp":"2025-03-01T10:00:07Z","message":{"role":"user","content":"sidechain"}}
{"type":"user","timestamp":"2025-03-01T10:00:08Z","message":{"role":"user","content":"<system-reminder>hidden</system-reminder>Thanks"}}
{"type":"assistant","timestamp":"2025-03-01T10:00:09Z","message":{"role":"assistant","content":"Done."}}
`)
	conv, err := parseClaudeCode(data, "session.jsonl")
	require.NoError(t, err)
	require.Equal(t, "Fix the login flow", conv.Title)
	require.Equal(t, "/work/demo", conv.Cwd)
	require.Len(t, conv.Messages, 4)
	require.Equal(t, RoleUser, conv.Messages[0].Role)
	require.Equal(t, "Please fix the bug", conv.Messages[0].Text)
	require.Equal(t, RoleAssistant, conv.Messages[1].Role)
	require.Equal(t, "I will inspect the files.", conv.Messages[1].Text)
	require.Equal(t, "Thanks", conv.Messages[2].Text)
	require.Equal(t, "Done.", conv.Messages[3].Text)
	require.Equal(t, int64(1740823200000), conv.CreatedAt)
}

func TestParseCodexUsesResponseItemsAndSkipsEnvironmentContext(t *testing.T) {
	t.Parallel()
	data := []byte(`{"timestamp":"2025-04-02T09:00:00Z","type":"session_meta","payload":{"id":"abc","cwd":"C:\\work\\demo"}}
{"timestamp":"2025-04-02T09:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>cwd</environment_context>"}]}}
{"timestamp":"2025-04-02T09:00:02Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Add tests"}]}}
{"timestamp":"2025-04-02T09:00:03Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Added them."}]}}
{"timestamp":"2025-04-02T09:00:04Z","type":"event_msg","payload":{"type":"agent_message","message":"Added them."}}
`)
	conv, err := parseCodex(data, "rollout.jsonl")
	require.NoError(t, err)
	require.Equal(t, "Add tests", conv.Title)
	require.Equal(t, `C:\work\demo`, conv.Cwd)
	require.Len(t, conv.Messages, 2)
	require.Equal(t, "Add tests", conv.Messages[0].Text)
	require.Equal(t, "Added them.", conv.Messages[1].Text)
}

func TestParseCodexFallsBackToEventMessages(t *testing.T) {
	t.Parallel()
	data := []byte(`{"type":"event_msg","payload":{"type":"user_message","message":"Hello"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"Hi"}}
`)
	conv, err := parseCodex(data, "rollout.jsonl")
	require.NoError(t, err)
	require.Len(t, conv.Messages, 2)
	require.Equal(t, "Hello", conv.Title)
}

func TestParseGemini(t *testing.T) {
	t.Parallel()
	data := []byte(`{"sessionId":"g1","startTime":"2025-05-01T12:00:00Z","messages":[
{"type":"user","timestamp":"2025-05-01T12:00:01Z","content":[{"text":"Explain this error"}]},
{"type":"info","content":"ignored"},
{"type":"gemini","timestamp":"2025-05-01T12:00:02Z","content":"The error means the port is in use."}]}`)
	conv, err := parseGemini(data, "session.json")
	require.NoError(t, err)
	require.Equal(t, "Explain this error", conv.Title)
	require.Len(t, conv.Messages, 2)
	require.Equal(t, RoleAssistant, conv.Messages[1].Role)
}

func TestParseClaudeExportWrapper(t *testing.T) {
	t.Parallel()
	data := []byte(`{"conversations":[{"uuid":"c1","name":"Trip plan","created_at":"2025-01-02T10:00:00Z","updated_at":"2025-01-02T10:01:00Z","chat_messages":[
{"sender":"human","text":"Plan a trip to Rome","created_at":"2025-01-02T10:00:01Z"},
{"sender":"assistant","text":"","content":[{"type":"text","text":"Visit the Colosseum."}],"created_at":"2025-01-02T10:00:02Z"}]}]}`)
	convs, err := parseClaudeExport(data)
	require.NoError(t, err)
	require.Len(t, convs, 1)
	require.Equal(t, "Trip plan", convs[0].Title)
	require.Equal(t, "Visit the Colosseum.", convs[0].Messages[1].Text)
}

func TestParseChatGPTExportFollowsCurrentBranch(t *testing.T) {
	t.Parallel()
	data := []byte(`[{"id":"chat1","title":"Explain channels","create_time":1735790400.5,"update_time":1735790460,"current_node":"a2","mapping":{
"root":{"id":"root","parent":null,"children":["u1"]},
"u1":{"id":"u1","parent":"root","children":["a1","a2"],"message":{"author":{"role":"user"},"content":{"content_type":"text","parts":["What is a channel?"]},"create_time":1735790401}},
"a1":{"id":"a1","parent":"u1","children":[],"message":{"author":{"role":"assistant"},"content":{"content_type":"text","parts":["Old answer"]},"create_time":1735790402}},
"a2":{"id":"a2","parent":"u1","children":[],"message":{"author":{"role":"assistant"},"content":{"content_type":"text","parts":["A channel sends values between goroutines."]},"create_time":1735790403}}}}]`)
	convs, err := parseChatGPTExport(data)
	require.NoError(t, err)
	require.Len(t, convs, 1)
	require.Equal(t, "Explain channels", convs[0].Title)
	require.Len(t, convs[0].Messages, 2)
	require.Equal(t, "A channel sends values between goroutines.", convs[0].Messages[1].Text)
}

func TestDiscoveryAndLoad(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "projects", "demo")
	require.NoError(t, os.MkdirAll(claudeDir, 0o755))
	claudeFile := filepath.Join(claudeDir, "abc.jsonl")
	line := `{"type":"user","timestamp":"2025-03-01T10:00:00Z","cwd":"/work/demo","message":{"role":"user","content":"Fix the bug"}}
{"type":"assistant","timestamp":"2025-03-01T10:00:05Z","message":{"role":"assistant","content":"Done."}}`
	require.NoError(t, os.WriteFile(claudeFile, []byte(line), 0o644))
	// Subagent transcripts live beside conversations but are not user chats.
	subagentDir := filepath.Join(claudeDir, "subagents")
	require.NoError(t, os.MkdirAll(subagentDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(subagentDir, "side.jsonl"), []byte(line), 0o644))
	codexDir := filepath.Join(home, ".codex", "sessions", "2025", "04")
	require.NoError(t, os.MkdirAll(codexDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(codexDir, "rollout-1.jsonl"), []byte(`{"type":"session_meta","payload":{"id":"1","timestamp":"2025-04-02T09:00:00Z","cwd":"/work/codex"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"text","text":"Codex task"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"text","text":"Codex done"}]}}`), 0o644))

	sources := Sources(home)
	byID := map[string]Source{}
	for _, s := range sources {
		byID[s.ID] = s
	}
	require.True(t, byID[string(SourceClaudeCode)].Available)
	require.Equal(t, 1, byID[string(SourceClaudeCode)].Conversations)
	require.Equal(t, 1, byID[string(SourceCodex)].Conversations)
	require.False(t, byID[string(SourceGemini)].Available)

	list, err := Conversations(home, string(SourceClaudeCode))
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, claudeFile, list[0].ID)
	require.Equal(t, "demo", list[0].Project)

	conv, err := Load(home, string(SourceClaudeCode), claudeFile)
	require.NoError(t, err)
	require.Len(t, conv.Messages, 2)

	_, err = Load(home, string(SourceClaudeCode), filepath.Join(home, "outside.jsonl"))
	require.Error(t, err)
}

func TestParseUploadDetectsFormats(t *testing.T) {
	t.Parallel()
	claudeCode := []byte(`{"type":"user","message":{"role":"user","content":"Hello"}}
{"type":"assistant","message":{"role":"assistant","content":"Hi"}}`)
	source, convs, err := ParseUpload("chat.jsonl", claudeCode)
	require.NoError(t, err)
	require.Equal(t, string(SourceClaudeCode), source)
	require.Len(t, convs, 1)
	require.Equal(t, "Hello", convs[0].Title)

	claudeExport := []byte(`{"conversations":[{"uuid":"u1","name":"Exported","chat_messages":[{"sender":"human","text":"Question"},{"sender":"assistant","text":"Answer"}]}]}`)
	source, convs, err = ParseUpload("conversations.json", claudeExport)
	require.NoError(t, err)
	require.Equal(t, string(SourceClaudeExport), source)
	require.Equal(t, "Exported", convs[0].Title)

	atlasExport := []byte(`{"format":"atlas.export","version":1,"sessions":[{"title":"Atlas chat","messages":[{"role":"user","text":"One"},{"role":"assistant","text":"Two"}]}]}`)
	source, convs, err = ParseUpload("atlas.json", atlasExport)
	require.NoError(t, err)
	require.Equal(t, string(SourceAtlasExport), source)
	require.Len(t, convs, 1)
	require.Equal(t, "Atlas chat", convs[0].Title)

	_, _, err = ParseUpload("notes.txt", []byte("just some prose"))
	require.Error(t, err)
}
