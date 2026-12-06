package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

func newTestSwarmCoordinator() *coordinator {
	return &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
}

func TestSwarmContextPackPrependsTaskAndSharedPrefix(t *testing.T) {
	t.Parallel()

	c := newTestSwarmCoordinator()
	sessionID := "swarm-ctx-basic"
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "implement shared cache"))

	p1 := &AgentParams{Prompt: "Build the backend handler."}
	p2 := &AgentParams{Prompt: "Write unit tests for the handler."}

	c.applySwarmContextPack(t.Context(), sessionID, p1)
	c.applySwarmContextPack(t.Context(), sessionID, p2)

	require.Contains(t, p1.Prompt, "<swarm_context>\n")
	require.Contains(t, p1.Prompt, "Swarm task: implement shared cache")
	require.Contains(t, p1.Prompt, swarmBoardRulesLine)
	require.Contains(t, p1.Prompt, "<brief>\nBuild the backend handler.\n</brief>")

	// Both workers must receive the exact same <swarm_context> prefix for
	// provider prompt cache hits.
	prefix1, _, ok1 := strings.Cut(p1.Prompt, "\n\n<brief>\n")
	prefix2, _, ok2 := strings.Cut(p2.Prompt, "\n\n<brief>\n")
	require.True(t, ok1)
	require.True(t, ok2)
	require.Equal(t, prefix1, prefix2)
	require.LessOrEqual(t, len(prefix1), maxSwarmContextBytes)
}

func TestSwarmContextPackPinnedPostsFilteringAndOrder(t *testing.T) {
	t.Parallel()

	c := newTestSwarmCoordinator()
	sessionID := "swarm-ctx-pinned"
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "coordinate spec"))

	c.teams.Join(sessionID, "w1")
	c.teams.SetName("w1", "backend")
	teamID := c.teams.TeamFor(sessionID)

	// Ordinary message: should be excluded.
	c.teams.Send(teamID, "w1", "@lead working on handler")
	// Addressed to @all: should be included.
	c.teams.Send(teamID, sessionID, "@all Freeze API v1 schema")
	// Tag prefix (case-insensitive): should be included.
	c.teams.Send(teamID, sessionID, "[SPEC] Response must include status field")
	// Ordinary message with tag in the middle (not at start, no @all): excluded.
	c.teams.Send(teamID, "w1", "@lead see [spec] notes later")
	// Another tag prefix: should be included.
	c.teams.Send(teamID, "w1", "  [Interface] Cache key is session+task")
	// Decision/rule/plan tags: should be included.
	c.teams.Send(teamID, sessionID, "[decision] Use SQLite")
	c.teams.Send(teamID, sessionID, "[rule] No global state")
	c.teams.Send(teamID, sessionID, "[plan] Phase 1 then Phase 2")

	params := &AgentParams{Prompt: "Implement phase 1."}
	c.applySwarmContextPack(t.Context(), sessionID, params)

	require.Contains(t, params.Prompt, "Shared spec and decisions (from the team board; cite by #seq):")
	require.NotContains(t, params.Prompt, "working on handler")
	require.NotContains(t, params.Prompt, "see [spec] notes later")

	expectedInOrder := []string{
		"#2 lead: @all Freeze API v1 schema",
		"#3 lead: [SPEC] Response must include status field",
		"#5 backend: [Interface] Cache key is session+task",
		"#6 lead: [decision] Use SQLite",
		"#7 lead: [rule] No global state",
		"#8 lead: [plan] Phase 1 then Phase 2",
	}
	prevIdx := -1
	for _, needle := range expectedInOrder {
		idx := strings.Index(params.Prompt, needle)
		require.Greater(t, idx, prevIdx, "expected %q in ascending order", needle)
		prevIdx = idx
	}
}

func TestSwarmContextPackPinnedPostsCap(t *testing.T) {
	t.Parallel()

	c := newTestSwarmCoordinator()
	sessionID := "swarm-ctx-cap"
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "large spec board"))

	teamID := c.teams.TeamFor(sessionID)
	payload := strings.Repeat("x", 1800)
	for i := 1; i <= 6; i++ {
		c.teams.Send(teamID, sessionID, fmt.Sprintf("[spec] part-%d %s", i, payload))
	}

	params := &AgentParams{Prompt: "Work on part 6."}
	c.applySwarmContextPack(t.Context(), sessionID, params)

	// Newest posts fit; oldest posts are summarized on the Older pinned posts line.
	require.Contains(t, params.Prompt, "Older pinned posts: #1, #2, #3 (read them with team_read)")
	require.NotContains(t, params.Prompt, "part-1 ")
	require.NotContains(t, params.Prompt, "part-2 ")
	require.NotContains(t, params.Prompt, "part-3 ")
	require.Contains(t, params.Prompt, "#4 lead: [spec] part-4")
	require.Contains(t, params.Prompt, "#5 lead: [spec] part-5")
	require.Contains(t, params.Prompt, "#6 lead: [spec] part-6")

	ctxBlock, _, ok := strings.Cut(params.Prompt, "\n\n<brief>\n")
	require.True(t, ok)
	require.LessOrEqual(t, len(ctxBlock), maxSwarmContextBytes)
}

func TestSwarmContextPackIdempotentAndModes(t *testing.T) {
	t.Parallel()

	c := newTestSwarmCoordinator()
	sessionID := "swarm-ctx-modes"
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "ship feature"))

	// Idempotent on retries.
	p := &AgentParams{Prompt: "Do task A."}
	c.applySwarmContextPack(t.Context(), sessionID, p)
	once := p.Prompt
	c.applySwarmContextPack(t.Context(), sessionID, p)
	require.Equal(t, once, p.Prompt)
	require.Equal(t, 1, strings.Count(p.Prompt, "<swarm_context>"))

	// Batch mode untouched.
	batch := &AgentParams{Mode: "batch", Prompt: "Process {{item}}"}
	c.applySwarmContextPack(t.Context(), sessionID, batch)
	require.Equal(t, "Process {{item}}", batch.Prompt)

	// architect_edit mode still prepends.
	arch := &AgentParams{Mode: "architect_edit", Prompt: "Refactor auth."}
	c.applySwarmContextPack(t.Context(), sessionID, arch)
	require.Contains(t, arch.Prompt, "<swarm_context>")
	require.Contains(t, arch.Prompt, "<brief>\nRefactor auth.\n</brief>")

	// Non-swarm session untouched.
	nonSwarm := &AgentParams{Prompt: "Regular subagent task."}
	c.applySwarmContextPack(t.Context(), "not-a-swarm", nonSwarm)
	require.Equal(t, "Regular subagent task.", nonSwarm.Prompt)

	// Nil safety.
	var nilCoord *coordinator
	nilCoord.applySwarmContextPack(t.Context(), sessionID, nonSwarm)
	c.applySwarmContextPack(t.Context(), sessionID, nil)
}

func TestSwarmContextProjectOverviewDeterministicAndFiltered(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, sub := range []string{".git", ".hidden", "node_modules", "vendor", "dist", "build", "tmp", "cmd", "internal"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, sub), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Agents\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("# Claude\n"), 0o644))

	var readmeLines []string
	for i := 1; i <= 60; i++ {
		readmeLines = append(readmeLines, fmt.Sprintf("README line %02d", i))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte(strings.Join(readmeLines, "\n")), 0o644))

	ov1 := buildSwarmProjectOverview(dir)
	ov2 := buildSwarmProjectOverview(dir)
	require.Equal(t, ov1, ov2)
	require.LessOrEqual(t, len(ov1), maxSwarmOverviewBytes)

	require.Contains(t, ov1, "Top-level: cmd/, internal/, AGENTS.md, CLAUDE.md, README.md, go.mod")
	require.Contains(t, ov1, "Context files: AGENTS.md, CLAUDE.md")
	require.Contains(t, ov1, "README line 01")
	require.Contains(t, ov1, "README line 40")
	require.NotContains(t, ov1, "README line 41")
	for _, skipped := range []string{".git", ".hidden", "node_modules", "vendor", "dist", "build", "tmp"} {
		require.NotContains(t, ov1, skipped)
	}
}

func TestSwarmContextOverviewCachedAndInvalidated(t *testing.T) {
	for _, name := range []string{"GLOBAL_CONFIG", "GLOBAL_DATA", "CACHE_DIR"} {
		t.Setenv("ATLAS_AGENT_"+name, t.TempDir())
	}

	dir := t.TempDir()
	atlasJSON := `{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {
    "mock": {
      "id": "mock",
      "name": "Mock",
      "type": "openai",
      "base_url": "http://127.0.0.1:9/v1",
      "api_key": "test-key",
      "models": [{"id": "mock-model", "name": "Mock", "context_window": 8192, "default_max_tokens": 128}]
    }
  },
  "models": {
    "large": {"provider": "mock", "model": "mock-model"},
    "small": {"provider": "mock", "model": "mock-model"}
  }
}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atlas.json"), []byte(atlasJSON), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "alpha.go"), []byte("package main\n"), 0o644))

	cfg, err := config.Init(dir, "", false)
	require.NoError(t, err)

	c := &coordinator{
		cfg:    cfg,
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
	sessionID := "swarm-ctx-cache-" + t.Name()
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "first swarm"))

	p1 := &AgentParams{Prompt: "worker 1"}
	c.applySwarmContextPack(t.Context(), sessionID, p1)
	require.Contains(t, p1.Prompt, "Project overview:\n")
	require.Contains(t, p1.Prompt, "alpha.go")
	require.NotContains(t, p1.Prompt, "beta.go")

	// Add a new file on disk while the same swarm is active: cache must still
	// return the original overview so workers get byte-identical context.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "beta.go"), []byte("package main\n"), 0o644))
	p2 := &AgentParams{Prompt: "worker 2"}
	c.applySwarmContextPack(t.Context(), sessionID, p2)
	require.NotContains(t, p2.Prompt, "beta.go")

	prefix1, _, _ := strings.Cut(p1.Prompt, "\n\n<brief>\n")
	prefix2, _, _ := strings.Cut(p2.Prompt, "\n\n<brief>\n")
	require.Equal(t, prefix1, prefix2)

	// StopSwarm + StartSwarm invalidates the cached overview.
	require.NoError(t, c.StopSwarm(t.Context(), sessionID))
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "first swarm"))

	p3 := &AgentParams{Prompt: "worker 3"}
	c.applySwarmContextPack(t.Context(), sessionID, p3)
	require.Contains(t, p3.Prompt, "beta.go")
}

func TestWorkerBriefStripsSharedContext(t *testing.T) {
	t.Parallel()

	require.Equal(t, "plain prompt", workerBrief("plain prompt"))
	wrapped := "<swarm_context>\nSwarm task: x\n</swarm_context>\n\n<brief>\nBuild the parser\nmore\n</brief>"
	require.Equal(t, "Build the parser\nmore", workerBrief(wrapped))
	require.Equal(t, "<swarm_context>\nno brief", workerBrief("<swarm_context>\nno brief"))
}
