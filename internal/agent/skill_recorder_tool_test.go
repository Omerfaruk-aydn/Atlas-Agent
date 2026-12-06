package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skillcompiler"
	"github.com/stretchr/testify/require"
)

type stubToolBrowserDriver struct {
	url   string
	title string
	fills map[string]string
}

func (s *stubToolBrowserDriver) Navigate(_ context.Context, u string) error { s.url = u; return nil }

func (s *stubToolBrowserDriver) Click(_ context.Context, _ skillcompiler.SelectorChain) error {
	return nil
}

func (s *stubToolBrowserDriver) Fill(_ context.Context, sel skillcompiler.SelectorChain, v string) error {
	if s.fills == nil {
		s.fills = map[string]string{}
	}
	s.fills[sel.PrimaryLabel()] = v
	return nil
}

func (s *stubToolBrowserDriver) Select(_ context.Context, _ skillcompiler.SelectorChain, _ string) error {
	return nil
}

func (s *stubToolBrowserDriver) Submit(_ context.Context, _ skillcompiler.SelectorChain) error {
	return nil
}

func (s *stubToolBrowserDriver) PressKey(_ context.Context, _ skillcompiler.SelectorChain, _ string) error {
	return nil
}

func (s *stubToolBrowserDriver) WaitVisible(_ context.Context, _ skillcompiler.SelectorChain, _ time.Duration) error {
	return nil
}

func (s *stubToolBrowserDriver) CurrentURL(_ context.Context) (string, error) { return s.url, nil }

func (s *stubToolBrowserDriver) CurrentTitle(_ context.Context) (string, error) { return s.title, nil }

func (s *stubToolBrowserDriver) Diagnostics(_ context.Context, _ bool) skillcompiler.BrowserDiagnostics {
	return skillcompiler.BrowserDiagnostics{URL: s.url, Title: s.title}
}

func TestSkillRecorderToolLifecycle(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	drv := &stubToolBrowserDriver{title: "Search"}

	disabled := false
	require.Empty(t, newSkillRecorderTools(SkillRecorderDeps{
		WorkingDir: root,
		Options:    config.SkillCompilerOptions{Enabled: &disabled},
	}))

	toolList := newSkillRecorderTools(SkillRecorderDeps{
		WorkingDir: root,
		Options:    config.DefaultSkillCompilerOptions(),
		BrowserDriver: func(_ context.Context, _ string) (skillcompiler.BrowserDriver, error) {
			return drv, nil
		},
	})
	require.Len(t, toolList, 1)
	tool := toolList[0]
	require.Equal(t, SkillRecorderToolName, tool.Info().Name)

	callTool := func(params SkillRecorderParams) fantasy.ToolResponse {
		raw, err := json.Marshal(params)
		require.NoError(t, err)
		resp, err := tool.Run(context.Background(), fantasy.ToolCall{
			ID:    "call-1",
			Name:  SkillRecorderToolName,
			Input: string(raw),
		})
		require.NoError(t, err)
		return resp
	}

	// Start -> Status -> Stop.
	resp := callTool(SkillRecorderParams{Action: "start", RecordingID: "rec-tool-1", Source: "browser", Name: "Search Flow"})
	require.False(t, resp.IsError, resp.Content)

	resp = callTool(SkillRecorderParams{Action: "status"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"active": true`)

	resp = callTool(SkillRecorderParams{Action: "stop"})
	require.False(t, resp.IsError, resp.Content)

	// Seed a recording with actionable events for compile + list + replay.
	store, err := skillcompiler.NewStore(root, "", "", "")
	require.NoError(t, err)
	_, err = store.SaveRecording(skillcompiler.Recording{
		ID:     "rec-seeded",
		Name:   "Search Flow",
		Source: skillcompiler.SourceBrowser,
		Events: []skillcompiler.RecordedEvent{
			{Seq: 1, Source: skillcompiler.SourceBrowser, Kind: skillcompiler.EventNavigate, URL: "https://docs.example.com/search", Title: "Search"},
			{Seq: 2, Source: skillcompiler.SourceBrowser, Kind: skillcompiler.EventInput, URL: "https://docs.example.com/search", Selector: skillcompiler.SelectorChain{TestID: "q", AccessibleName: "Query", Tag: "input"}, Value: "golang"},
			{Seq: 3, Source: skillcompiler.SourceBrowser, Kind: skillcompiler.EventClick, URL: "https://docs.example.com/search", Selector: skillcompiler.SelectorChain{TestID: "go", Role: "button", AccessibleName: "Go", Tag: "button"}},
		},
	})
	require.NoError(t, err)

	// Compile.
	resp = callTool(SkillRecorderParams{Action: "compile", RecordingID: "rec-seeded", WorkflowID: "docs-search"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"workflow_id": "docs-search"`)

	// List.
	resp = callTool(SkillRecorderParams{Action: "list"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "docs-search")
	require.Contains(t, resp.Content, "rec-seeded")

	// Replay with parameter override.
	resp = callTool(SkillRecorderParams{
		Action:     "replay",
		WorkflowID: "docs-search",
		Params:     map[string]string{"query": "atlas-agent"},
	})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"success": true`)
	require.Contains(t, resp.Content, `"llm_repair_calls": 0`)
	require.Equal(t, "atlas-agent", drv.fills["Query"])

	// Invalid action returns tool error response.
	resp = callTool(SkillRecorderParams{Action: "invalid"})
	require.True(t, resp.IsError)
}

func TestSkillRecorderToolSurvivesToolRebuildAcrossTurns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	deps := SkillRecorderDeps{
		WorkingDir: root,
		Options:    config.DefaultSkillCompilerOptions(),
	}

	call := func(tool fantasy.AgentTool, ctx context.Context, params SkillRecorderParams) fantasy.ToolResponse {
		t.Helper()
		raw, err := json.Marshal(params)
		require.NoError(t, err)
		resp, err := tool.Run(ctx, fantasy.ToolCall{
			ID:    "call-rebuild",
			Name:  SkillRecorderToolName,
			Input: string(raw),
		})
		require.NoError(t, err)
		return resp
	}

	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "sess-turn-1")

	// Turn 1: start recording on the first tool instance.
	tool1 := NewSkillRecorderTool(deps)
	resp := call(tool1, ctx, SkillRecorderParams{
		Action:      "start",
		RecordingID: "rec-cross-turn",
		Source:      "terminal",
		Name:        "Build Release",
	})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"active": true`)

	// Turn 2: rebuild the tool (simulating buildTools across turns) and check status + stop.
	tool2 := NewSkillRecorderTool(deps)
	resp = call(tool2, ctx, SkillRecorderParams{Action: "status"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"active": true`)
	require.Contains(t, resp.Content, `"recording_id": "rec-cross-turn"`)

	resp = call(tool2, ctx, SkillRecorderParams{Action: "stop"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"recording_id": "rec-cross-turn"`)

	// Persisted active state is cleaned up after stop.
	store, err := skillcompiler.NewStore(root, "", "", "")
	require.NoError(t, err)
	active, err := store.LoadActiveRecording()
	require.NoError(t, err)
	require.Nil(t, active)

	// Start another recording and verify CleanupSkillRecording discards it cleanly.
	resp = call(tool2, ctx, SkillRecorderParams{
		Action:      "start",
		RecordingID: "rec-abandoned",
		Source:      "terminal",
	})
	require.False(t, resp.IsError, resp.Content)
	require.NoError(t, CleanupSkillRecording(ctx, root, deps.Options, "sess-turn-1"))

	resp = call(tool2, ctx, SkillRecorderParams{Action: "status"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"active": false`)
}

type driftingBrowserDriver struct {
	stubToolBrowserDriver
	domHTML       string
	screenshotPNG []byte
	clickedTestID string
}

func (d *driftingBrowserDriver) Click(_ context.Context, sel skillcompiler.SelectorChain) error {
	if sel.TestID == "submit-invoice-v2" {
		d.clickedTestID = sel.TestID
		return nil
	}
	return errors.New("element not found: " + sel.PrimaryLabel())
}

func (d *driftingBrowserDriver) Diagnostics(_ context.Context, includeScreenshot bool) skillcompiler.BrowserDiagnostics {
	diag := skillcompiler.BrowserDiagnostics{
		URL:        d.url,
		Title:      d.title,
		DOMExcerpt: d.domHTML,
	}
	if includeScreenshot {
		diag.Screenshot = d.screenshotPNG
	}
	return diag
}

type repairStubLanguageModel struct {
	calls    int
	sawImage bool
	reply    string
}

func (m *repairStubLanguageModel) Generate(_ context.Context, call fantasy.Call) (*fantasy.Response, error) {
	m.calls++
	for _, msg := range call.Prompt {
		for _, part := range msg.Content {
			if _, ok := fantasy.AsMessagePart[fantasy.FilePart](part); ok {
				m.sawImage = true
			}
		}
	}
	// Split across multiple TextContent chunks (as streamed providers return).
	mid := len(m.reply) / 2
	return &fantasy.Response{
		Content: fantasy.ResponseContent{
			fantasy.TextContent{Text: m.reply[:mid]},
			fantasy.TextContent{Text: m.reply[mid:]},
		},
	}, nil
}

func (m *repairStubLanguageModel) Stream(_ context.Context, _ fantasy.Call) (fantasy.StreamResponse, error) {
	return nil, errors.New("not implemented")
}

func (m *repairStubLanguageModel) GenerateObject(_ context.Context, _ fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	return nil, errors.New("not implemented")
}

func (m *repairStubLanguageModel) StreamObject(_ context.Context, _ fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	return nil, errors.New("not implemented")
}

func (m *repairStubLanguageModel) Provider() string { return "stub" }
func (m *repairStubLanguageModel) Model() string    { return "stub-repair" }

func TestSkillRepairAgentRepairsDriftedStepAndReplays(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store, err := skillcompiler.NewStore(root, "", "", "")
	require.NoError(t, err)

	_, err = store.SaveWorkflow(skillcompiler.CompiledWorkflow{
		ID:      "invoice-drift",
		Name:    "Invoice Drift",
		Version: 1,
		Source:  skillcompiler.SourceBrowser,
		Steps: []skillcompiler.WorkflowStep{
			{
				ID:     "step_01_navigate",
				Source: skillcompiler.SourceBrowser,
				Action: "navigate",
				Intent: "Open invoice form",
				URL:    "http://127.0.0.1/form.html",
			},
			{
				ID:       "step_02_click",
				Source:   skillcompiler.SourceBrowser,
				Action:   "click",
				Intent:   "Click Submit button",
				Selector: skillcompiler.SelectorChain{TestID: "old-submit-btn", Tag: "button"},
			},
		},
	})
	require.NoError(t, err)

	drv := &driftingBrowserDriver{
		stubToolBrowserDriver: stubToolBrowserDriver{title: "Invoice Form"},
		domHTML:               `<form><button data-testid="submit-invoice-v2" type="submit">Submit</button></form>`,
		screenshotPNG:         []byte("fake-png"),
	}
	stubLM := &repairStubLanguageModel{
		reply: "```json\n{\"selector\":{\"test_id\":\"submit-invoice-v2\",\"tag\":\"button\",\"text\":\"Submit\"},\"reason\":\"submit button test_id renamed\"}\n```",
	}
	repairAgent := newSkillRepairAgent(func(context.Context) (Model, error) {
		return Model{
			Model:      stubLM,
			CatwalkCfg: catwalk.Model{SupportsImages: true},
		}, nil
	})

	tool := NewSkillRecorderTool(SkillRecorderDeps{
		WorkingDir: root,
		Options:    config.DefaultSkillCompilerOptions(),
		BrowserDriver: func(_ context.Context, _ string) (skillcompiler.BrowserDriver, error) {
			return drv, nil
		},
		RepairAgent: repairAgent,
	})

	raw, err := json.Marshal(SkillRecorderParams{Action: "replay", WorkflowID: "invoice-drift"})
	require.NoError(t, err)
	// Use a dedicated session: the vault treats an empty session as sensitive
	// whenever any parallel test registered a secret, which hides screenshots.
	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "skill-repair-drift")
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "replay-1", Name: SkillRecorderToolName, Input: string(raw)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"success": true`)
	require.Contains(t, resp.Content, `"llm_repair_calls": 1`)
	require.Contains(t, resp.Content, `"final_version": 2`)
	require.Equal(t, 1, stubLM.calls)
	require.True(t, stubLM.sawImage)
	require.Equal(t, "submit-invoice-v2", drv.clickedTestID)

	// Second replay runs deterministically with zero LLM repair calls.
	resp, err = tool.Run(ctx, fantasy.ToolCall{ID: "replay-2", Name: SkillRecorderToolName, Input: string(raw)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"llm_repair_calls": 0`)
	require.Equal(t, 1, stubLM.calls)
}
