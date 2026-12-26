package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

// These tests measure the tool list, not the completion gate, so the
// check/diff guards are off; their own tests cover them.
const stableTools = `, "evaluator": {"enabled": false}, "harness": {"stable_tool_array": true, "check_guard": false, "diff_hygiene": false}`

// With a stable list the request advertises every allowed tool from the
// first step and never changes the list within the turn: a tool_search in
// the middle answers with the tool's instructions instead of loading its
// schema into the next request, so the provider's cached prefix survives.
func TestStableToolListStaysIdenticalAcrossATurn(t *testing.T) {
	h := newPayloadCoordinator(t, wireOpenAI, stableTools, "",
		toolCallReply(wireOpenAI, "c1", "tool_search", map[string]any{"names": []string{"project_map"}}),
		toolCallReply(wireOpenAI, "c2", "view", map[string]any{"file_path": "main.go"}),
		toolCallReply(wireOpenAI, "c3", "edit", map[string]any{"file_path": "main.go", "old_string": "old", "new_string": "new"}),
		toolCallReply(wireOpenAI, "c4", "bash", map[string]any{"command": "echo verified", "description": "Run check"}),
		textReply(wireOpenAI, "done"),
	)
	require.NoError(t, os.WriteFile(filepath.Join(h.env.workingDir, "main.go"), []byte("package main // old\n"), 0o644))
	_, err := h.coord.Run(t.Context(), newSession(t, h), "main.go dosyasını düzelt ve doğrula")
	require.NoError(t, err)

	steps := stepTools(t, h)
	require.Len(t, steps, 5)
	require.Contains(t, steps[0], "project_map", "every allowed tool is listed from the first step")
	require.Contains(t, steps[0], "recall")
	for i, step := range steps[1:] {
		require.Equal(t, steps[0], step, "the tool list changed at step %d", i+1)
	}
	// The search answered with the tool's own instructions.
	require.Contains(t, stepBody(t, h, 1), "callable now")
	require.Contains(t, stepBody(t, h, 1), `input_schema`)
	data, err := os.ReadFile(filepath.Join(h.env.workingDir, "main.go"))
	require.NoError(t, err)
	require.Contains(t, string(data), "new")
	require.Contains(t, stepBody(t, h, 4), "verified")
}

// A listed tool called with arguments that break its real schema is refused
// with directions to its instructions, and does not run.
func TestStableToolListChecksTheFullSchemaOfListedTools(t *testing.T) {
	h := newPayloadCoordinator(t, wireOpenAI, stableTools, "",
		toolCallReply(wireOpenAI, "c1", "worktree", map[string]any{"bogus": "guessed"}),
		textReply(wireOpenAI, "ok"),
	)
	_, err := h.coord.Run(t.Context(), newSession(t, h), "make a worktree")
	require.NoError(t, err)
	body := stepBody(t, h, 1)
	require.Contains(t, body, "worktree was NOT run")
	require.Contains(t, body, "tool_search")
	entries, err := os.ReadDir(h.env.workingDir)
	require.NoError(t, err)
	for _, entry := range entries {
		require.NotContains(t, entry.Name(), "guessed")
	}
}

// Listing every tool costs little: tools not loaded carry no schema.
func TestStableToolListStaysSmall(t *testing.T) {
	deferred := runGreeting(t, `, "harness": {"stable_tool_array": false}`, automationTools)
	stable := runGreeting(t, `, "harness": {"stable_tool_array": true}`, automationTools)
	full := runGreeting(t, `, "harness": {"stable_tool_array": false}, "defer_tool_schemas": false`, automationTools)
	require.Equal(t, full.ToolCount, stable.ToolCount, "the stable list names every allowed tool")
	require.Less(t, stable.ToolsBytes-deferred.ToolsBytes, 25_000, "listing the rest must stay cheap")
	require.Less(t, stable.BodyBytes*4, full.BodyBytes)
}

// A computer tool listed without its schema is not loaded: the pipeline
// keeps its browser scope instead of growing the desktop recipes.
func TestStableToolListKeepsThePipelineScopedForBrowserWork(t *testing.T) {
	sizes := map[bool]int{}
	for _, stable := range []bool{false, true} {
		options := `, "harness": {"stable_tool_array": false}`
		if stable {
			options = `, "harness": {"stable_tool_array": true}`
		}
		h := newPayloadCoordinator(t, wireOpenAI, options, automationTools)
		_, err := h.coord.Run(t.Context(), newSession(t, h), "Tarayıcıda example.com sayfasını aç ve başlığı doğrula")
		require.NoError(t, err)
		requests := h.recorder.stepRequests()
		require.NotEmpty(t, requests)
		for _, tool := range measurePayload(t, requests[0]).Largest {
			if tool.Name == "tool_pipeline" {
				sizes[stable] = tool.Bytes
			}
		}
	}
	require.Positive(t, sizes[false])
	require.Equal(t, sizes[false], sizes[true])
}

// stepToolsJSON is the tool array each main-loop request sent, schemas
// included.
func stepToolsJSON(t *testing.T, h payloadHarness) []string {
	t.Helper()
	var out []string
	for _, body := range h.recorder.stepRequests() {
		data, err := json.Marshal(body["tools"])
		require.NoError(t, err)
		out = append(out, string(data))
	}
	return out
}

// A new turn and a condensation leave the tool list as it was while its
// cache is warm: rebuilding it rewrote the whole cached prefix (tools,
// system prompt and every condensed record) at the start of measured turns.
func TestStableToolListOutlivesTheTurn(t *testing.T) {
	h := newPayloadCoordinator(t, wireOpenAI, stableTools, "",
		toolCallReply(wireOpenAI, "c1", "tool_search", map[string]any{"names": []string{"project_map"}}),
		toolCallReply(wireOpenAI, "c2", "view", map[string]any{"file_path": "main.go"}),
		textReply(wireOpenAI, "read"),
		textReply(wireOpenAI, "thanks"),
	)
	require.NoError(t, os.WriteFile(filepath.Join(h.env.workingDir, "main.go"), []byte("package main\n"), 0o644))
	id := newSession(t, h)
	_, err := h.coord.Run(t.Context(), id, "main.go dosyasını oku ve düzelt")
	require.NoError(t, err)
	_, err = h.coord.Run(t.Context(), id, "teşekkürler")
	require.NoError(t, err)

	steps := stepToolsJSON(t, h)
	require.Len(t, steps, 4)
	require.Equal(t, steps[2], steps[3], "the next turn changed the tool list")
}

// Once the cached prefix has expired, the next request chooses its full
// schemas again: rewriting the list then costs nothing extra.
func TestStableToolListIsChosenAgainOnceItsCacheExpired(t *testing.T) {
	t.Parallel()
	a := &sessionAgent{}
	_, ok := a.heldToolList("s", time.Hour)
	require.False(t, ok, "a session without a list has nothing to hold")

	a.stableToolLists.Store("s", heldToolList{full: []string{"view"}, at: time.Now().Add(-10 * time.Minute)})
	held, ok := a.heldToolList("s", time.Hour)
	require.True(t, ok)
	require.Equal(t, []string{"view"}, held.full)
	_, ok = a.heldToolList("s", 5*time.Minute)
	require.False(t, ok, "a list older than the cache lifetime is chosen again")
}

// A palette rebuilt in another order, with a tool added and one removed,
// leaves the held list as it was apart from the removed tool. The added tool
// still runs, but is not advertised until the list is chosen again.
func TestStableToolListKeepsItsOrderWhenThePaletteChanges(t *testing.T) {
	t.Parallel()
	a := &sessionAgent{}
	a.stableToolLists.Store("s", heldToolList{
		full:  []string{"view"},
		order: []string{"view", "grep", "fetch", "glob"},
		at:    time.Now(),
	})
	d := &toolDeferral{sessionID: "s", stable: true}
	palette := []fantasy.AgentTool{&funcTool{name: "mcp_new"}, &funcTool{name: "glob"}, &funcTool{name: "view"}, &funcTool{name: "grep"}}

	advertised, late, full, err := d.stableTools(t.Context(), a, palette, time.Hour)
	require.NoError(t, err)
	require.Equal(t, []string{"view", "grep", "glob"}, paletteNames(advertised))
	require.Equal(t, []string{"view"}, full)
	require.Equal(t, []string{"mcp_new"}, paletteNames(late))
	_, short := advertised[1].(interface{ Unwrap() fantasy.AgentTool })
	require.True(t, short, "a tool without a full schema is listed short")
}

// prefixBudget bounds the fixed part of a browser task's first request with
// a stable tool list: the tool array, the system messages, and the largest
// schemas within them. Every byte of it is sent, and cached, on each step;
// these limits keep a change that grows it from passing unnoticed. Raise one
// only with the measured reason in the commit.
//
// The tools budget was raised from 74.0 to 75.0 KB after adding the three
// native security tools (security_scope, security_run, security_reference):
// measured at 74,531 bytes for 120 tools, with the security entries carrying
// only short schema hints and required argument names. It was raised to 76.0
// KB after adding the native debug lab tools (debug_case, debug_run,
// debug_results): measured at 75,349 bytes for 124 tools. It was raised to
// 77.0 KB after adding the adaptive security playbook and engagement plan
// tools (security_playbook, security_opplan): measured at 76,330 bytes for
// 129 tools.
//
// Measured when they were set: tools 71.4 KB (100 tools), system 47.5 KB
// (68.6 KB after automatic mode selection folds the matching browser-operator
// mode and its role skill into the cached system prompt),
// capability index 2.1 KB, tool_pipeline 13.5 KB, browser 23.7 KB. Before
// the pipeline wrote the browser request out once and the short schemas
// carried their own hints, the same request had tools 81 KB, pipeline
// 23.8 KB and index 6.6 KB.
var prefixBudget = struct {
	tools, system, index, pipeline, browser int
}{tools: 77_000, system: 72_000, index: 2_400, pipeline: 14_000, browser: 24_500}

func TestStablePrefixStaysWithinBudget(t *testing.T) {
	h := newPayloadCoordinator(t, wireOpenAI, stableTools, automationToolsBrowserOnly,
		toolCallReply(wireOpenAI, "c1", "tool_search", map[string]any{"names": []string{"browser", "tool_pipeline"}}),
		textReply(wireOpenAI, "ready"),
	)
	_, err := h.coord.Run(t.Context(), newSession(t, h), "Open http://localhost:8080 in the browser and check the page title")
	require.NoError(t, err)
	requests := h.recorder.stepRequests()
	m := measurePayload(t, requests[len(requests)-1])
	sizes := map[string]int{}
	for _, tool := range m.Largest {
		sizes[tool.Name] = tool.Bytes
	}
	t.Logf("tools=%d (%d tools) system=%d index=%d pipeline=%d browser=%d",
		m.ToolsBytes, m.ToolCount, m.SystemBytes, m.Sections["deferred_tools"], sizes["tool_pipeline"], sizes["browser"])
	require.Positive(t, sizes["tool_pipeline"], "the pipeline is listed in full")
	require.Positive(t, sizes["browser"], "the browser is listed in full")
	require.LessOrEqual(t, m.ToolsBytes, prefixBudget.tools, "tool array")
	require.LessOrEqual(t, m.SystemBytes, prefixBudget.system, "system messages")
	require.LessOrEqual(t, m.Sections["deferred_tools"], prefixBudget.index, "capability index")
	require.LessOrEqual(t, sizes["tool_pipeline"], prefixBudget.pipeline, "tool_pipeline schema")
	require.LessOrEqual(t, sizes["browser"], prefixBudget.browser, "browser schema")
}

const automationToolsBrowserOnly = `, "tools": {"browser": {"enabled": true}}`
