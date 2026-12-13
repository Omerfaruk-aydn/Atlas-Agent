package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestPrefixCacheStabilizerKeepsPrefixByteIdenticalOnGitDrift(t *testing.T) {
	cache := newSessionPrefixCache()

	turn1 := "<env>\nPlatform: windows\nToday's date: 2026-12-07\n\nGit status (snapshot at conversation start - may be outdated):\nM a.go\n</env>\n\nRules"
	turn2 := "<env>\nPlatform: windows\nToday's date: 2026-12-08\n\nGit status (snapshot at conversation start - may be outdated):\nM a.go\nM b.go\n</env>\n\nRules"

	stable1, delta1 := cache.stabilize("sess-1", "claude-sonnet", turn1)
	require.Equal(t, turn1, stable1)
	require.Empty(t, delta1)

	stable2, delta2 := cache.stabilize("sess-1", "claude-sonnet", turn2)
	require.Equal(t, stable1, stable2, "static prefix must remain byte-identical across turns")
	require.Contains(t, delta2, "<git_status_update>")
	require.Contains(t, delta2, "M b.go")

	stats := cache.Stats()
	require.Equal(t, int64(1), stats.Resets)
	require.Equal(t, int64(1), stats.Hits)
	require.Equal(t, int64(1), stats.VolatileDeltasMoved)
}

func TestSubagentDistillCondensesLargeReportsAndArchivesVerbatim(t *testing.T) {
	dir := t.TempDir()
	short := "OK: 3 files checked."
	require.Equal(t, short, distillSubagentReport(dir, "explore", short))

	var b strings.Builder
	b.WriteString("Summary: found root cause in auth.\n")
	for i := range 200 {
		if i == 50 {
			b.WriteString("internal/auth/token.go:42: error: nil pointer dereference\n")
		} else {
			b.WriteString("verbose log line padding 0123456789abcdef0123456789abcdef\n")
		}
	}
	b.WriteString("Conclusion: fix guard in token.go.\n")
	raw := b.String()

	distilled := distillSubagentReport(dir, "explore", raw)
	require.Less(t, len(distilled), len(raw))
	require.Contains(t, distilled, "<subagent_summary")
	require.Contains(t, distilled, "internal/auth/token.go:42: error: nil pointer dereference")
	require.Contains(t, distilled, "Conclusion: fix guard in token.go.")
	require.Contains(t, distilled, ".atlas/logs/subagent-explore-")

	logs, err := filepath.Glob(filepath.Join(dir, ".atlas", "logs", "subagent-explore-*.md"))
	require.NoError(t, err)
	require.Len(t, logs, 1)
	archived, err := os.ReadFile(logs[0])
	require.NoError(t, err)
	require.Equal(t, raw, string(archived))
}

func TestFormatWorkingSetFilesCapsAndRelativizes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repo")
	files := []string{
		filepath.Join(dir, "a.go"),
		filepath.Join(dir, "pkg", "b.go"),
	}
	block := formatWorkingSetFiles(files, dir)
	require.Contains(t, block, "<working_set>")
	require.Contains(t, block, "a.go, pkg/b.go")
}

func TestMaskStaleObservationsCondensesHugeOldSubagentResults(t *testing.T) {
	bigReport := strings.Repeat("A", 14_000)
	var msgs []fantasy.Message
	// 1st tool call: huge subagent result (stale)
	msgs = append(msgs,
		fantasy.Message{
			Role:    fantasy.MessageRoleAssistant,
			Content: []fantasy.MessagePart{fantasy.ToolCallPart{ToolCallID: "sub-1", ToolName: "agent", Input: `{"agent_name":"explore"}`}},
		},
		fantasy.Message{
			Role:    fantasy.MessageRoleTool,
			Content: []fantasy.MessagePart{fantasy.ToolResultPart{ToolCallID: "sub-1", Output: fantasy.ToolResultOutputContentText{Text: bigReport}}},
		},
	)
	// Add 7 more recent tool calls so sub-1 falls behind textCut (keepRecent=4, batch=4).
	for i := range 7 {
		id := string(rune('a' + i))
		msgs = append(msgs,
			fantasy.Message{
				Role:    fantasy.MessageRoleAssistant,
				Content: []fantasy.MessagePart{fantasy.ToolCallPart{ToolCallID: id, ToolName: "view", Input: `{"file_path":"x.go"}`}},
			},
			fantasy.Message{
				Role:    fantasy.MessageRoleTool,
				Content: []fantasy.MessagePart{fantasy.ToolResultPart{ToolCallID: id, Output: fantasy.ToolResultOutputContentText{Text: "ok"}}},
			},
		)
	}

	out, report := maskStaleObservations(msgs, 4, 2)
	require.Equal(t, 1, report.Text)
	require.Greater(t, report.SavedBytes, 10_000)
	got, ok := toolResultText(out[1].Content[0].(fantasy.ToolResultPart).Output)
	require.True(t, ok)
	require.Contains(t, got, "Older subagent report")
}
