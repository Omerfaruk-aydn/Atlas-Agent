package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestResolveGhostPersonasCatalogAndValidation(t *testing.T) {
	t.Parallel()

	t.Run("defaults when empty", func(t *testing.T) {
		t.Parallel()
		got, err := ResolveGhostPersonas(nil, nil)
		require.NoError(t, err)
		require.Len(t, got, 4)
		require.Equal(t, []string{"novice", "impatient", "keyboard_only", "mobile"}, []string{
			got[0].ID, got[1].ID, got[2].ID, got[3].ID,
		})
		require.Equal(t, 375, got[3].Viewport.Width)
		require.Equal(t, 812, got[3].Viewport.Height)
		require.True(t, got[3].Viewport.Mobile)
		require.Equal(t, 3.0, got[3].Viewport.DeviceScaleFactor)
	})

	t.Run("all built-in personas valid", func(t *testing.T) {
		t.Parallel()
		names := ValidGhostPersonaNames()
		require.Equal(t, []string{"novice", "impatient", "keyboard_only", "screen_reader", "mobile", "adversarial"}, names)
		got, err := ResolveGhostPersonas(names, nil)
		require.NoError(t, err)
		require.Len(t, got, len(names))
		for _, p := range got {
			require.NotEmpty(t, p.Instructions)
			require.NoError(t, p.Viewport.Validate())
		}
	})

	t.Run("custom personas and viewport override", func(t *testing.T) {
		t.Parallel()
		override := &GhostViewport{Width: 1024, Height: 768, Mobile: false}
		got, err := ResolveGhostPersonas([]string{
			"novice",
			"novice",
			"custom: colorblind analyst checking charts",
			"CUSTOM: senior user with zoomed fonts",
		}, override)
		require.NoError(t, err)
		require.Len(t, got, 3)
		require.Equal(t, "novice", got[0].ID)
		require.Equal(t, "custom", got[1].ID)
		require.True(t, got[1].Custom)
		require.Contains(t, got[1].Instructions, "colorblind analyst")
		require.Equal(t, "custom-2", got[2].ID)
		for _, p := range got {
			require.Equal(t, 1024, p.Viewport.Width)
			require.Equal(t, 768, p.Viewport.Height)
			require.Equal(t, 1.0, p.Viewport.DeviceScaleFactor)
		}
	})

	t.Run("unknown persona lists valid names", func(t *testing.T) {
		t.Parallel()
		_, err := ResolveGhostPersonas([]string{"novice", "hacker_man"}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unknown persona")
		for _, valid := range ValidGhostPersonaNames() {
			require.Contains(t, err.Error(), valid)
		}
	})

	t.Run("empty custom description rejected", func(t *testing.T) {
		t.Parallel()
		_, err := ResolveGhostPersonas([]string{"custom:   "}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "requires a description")
	})

	t.Run("too many personas rejected", func(t *testing.T) {
		t.Parallel()
		tooMany := make([]string, ghostUsersMaxPersonas+1)
		for i := range tooMany {
			tooMany[i] = "custom: persona"
		}
		_, err := ResolveGhostPersonas(tooMany, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "too many personas")
	})

	t.Run("invalid viewport rejected", func(t *testing.T) {
		t.Parallel()
		_, err := ResolveGhostPersonas([]string{"novice"}, &GhostViewport{Width: 100, Height: 800})
		require.Error(t, err)
		require.Contains(t, err.Error(), "viewport width")
	})
}

func TestValidateGhostUsersParams(t *testing.T) {
	t.Parallel()

	badURLs := []string{
		"",
		"javascript:alert(1)",
		"data:text/html,<h1>hi</h1>",
		"ftp://example.com/app",
		"chrome://settings",
		"localhost:3000",
		"http://",
		"file://",
	}
	for _, bad := range badURLs {
		_, err := validateGhostUsersParams(GhostUsersParams{URL: bad})
		require.Error(t, err, "expected error for url %q", bad)
	}

	goodURLs := []string{
		"http://127.0.0.1:3000",
		"https://localhost:8443/app",
		"file:///tmp/index.html",
	}
	for _, good := range goodURLs {
		v, err := validateGhostUsersParams(GhostUsersParams{URL: good})
		require.NoError(t, err, "expected valid url %q", good)
		require.Equal(t, ghostUsersDefaultMaxSteps, v.MaxSteps)
	}

	_, err := validateGhostUsersParams(GhostUsersParams{URL: "http://127.0.0.1:3000", MaxStepsPerPersona: 2})
	require.Error(t, err)
	require.Contains(t, err.Error(), "max_steps_per_persona")

	_, err = validateGhostUsersParams(GhostUsersParams{URL: "http://127.0.0.1:3000", MaxStepsPerPersona: 101})
	require.Error(t, err)
	require.Contains(t, err.Error(), "max_steps_per_persona")

	_, err = validateGhostUsersParams(GhostUsersParams{URL: "http://127.0.0.1:3000", MaxStepsPerPersona: -5})
	require.Error(t, err)

	v, err := validateGhostUsersParams(GhostUsersParams{
		URL:                "http://127.0.0.1:3000",
		MaxStepsPerPersona: 25,
		Goals:              []string{"  sign up ", "", "find pricing"},
	})
	require.NoError(t, err)
	require.Equal(t, 25, v.MaxSteps)
	require.Equal(t, []string{"sign up", "find pricing"}, v.Goals)
}

func TestGhostPersonaAllowedToolsEnforcesReadOnlyPlusBrowser(t *testing.T) {
	t.Parallel()

	coderTools := []string{
		"browser", "view", "glob", "grep", "ls", "inspect_file",
		"edit", "multiedit", "write", "bash", "download",
		"agent", "ghost_users", "delegate", "orchestrate", "debate",
		"lsp_rename", "lsp_rename_file", "lsp_replace_symbol",
		"worktree", "undo_feature", "computer", "android",
	}
	allowed := ghostPersonaAllowedTools(coderTools)

	require.Contains(t, allowed, "browser")
	require.Contains(t, allowed, "view")
	require.Contains(t, allowed, "glob")
	require.Contains(t, allowed, "grep")
	require.Contains(t, allowed, "ls")

	forbidden := []string{
		"edit", "multiedit", "write", "bash", "download",
		"agent", "ghost_users", "delegate", "orchestrate", "debate",
		"lsp_rename", "lsp_rename_file", "lsp_replace_symbol",
		"worktree", "undo_feature", "computer", "android",
	}
	for _, f := range forbidden {
		require.NotContains(t, allowed, f, "persona must never receive %q", f)
	}
}

func TestGhostUsersAllowedGating(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	enabled := true
	disabled := false

	mkCoord := func(browserEnabled *bool, disabledTools []string) *coordinator {
		cfg := &config.Config{
			Options: &config.Options{DisabledTools: disabledTools},
			Tools:   config.Tools{Browser: config.ToolBrowser{Enabled: browserEnabled}},
		}
		return &coordinator{cfg: config.NewTestStore(cfg).Scoped(workDir)}
	}

	coder := config.Agent{AllowedTools: []string{AgentToolName, tools.BrowserToolName, "view"}}

	require.True(t, mkCoord(&enabled, nil).ghostUsersAllowed(coder, false))
	require.False(t, mkCoord(&enabled, nil).ghostUsersAllowed(coder, true), "sub-agents must not get ghost_users")
	require.False(t, mkCoord(&disabled, nil).ghostUsersAllowed(coder, false), "disabled browser disables ghost_users")
	require.False(t, mkCoord(&enabled, []string{GhostUsersToolName}).ghostUsersAllowed(coder, false), "disabled_tools disables ghost_users")
	require.False(t, mkCoord(&enabled, nil).ghostUsersAllowed(config.Agent{AllowedTools: []string{"view"}}, false))
}

func TestGhostResultSchemaAndParsing(t *testing.T) {
	t.Parallel()

	compiled, err := compileResultSchema(ghostPersonaResultSchema())
	require.NoError(t, err)
	require.NotNil(t, compiled)

	validReply := `{
		"findings": [{
			"id": "F1",
			"persona": "screen_reader",
			"severity": "major",
			"category": "accessibility",
			"title": "Submit button missing accessible name",
			"steps": ["Open page", "Inspect submit button"],
			"expected": "Button has aria-label or visible text",
			"actual": "Icon-only button has empty accessible name",
			"url": "http://127.0.0.1:3000/signup",
			"screenshot": ".atlas/ghost-users/run-1/screen_reader/shot-001.png",
			"selector": "button.submit-icon"
		}],
		"goals_completed": ["open signup"],
		"goals_failed": ["submit form"],
		"summary": "Found one accessibility issue."
	}`

	clean, problems := compiled.check(validReply)
	require.Empty(t, problems)
	require.NotEmpty(t, clean)

	parsed, err := parseGhostPersonaOutput("Here is the report:\n```json\n"+validReply+"\n```", "screen_reader")
	require.NoError(t, err)
	require.Len(t, parsed.Findings, 1)
	require.Equal(t, "major", parsed.Findings[0].Severity)
	require.Equal(t, "accessibility", parsed.Findings[0].Category)
	require.Equal(t, []string{"open signup"}, parsed.GoalsCompleted)

	_, badProblems := compiled.check(`{"findings": [], "summary": "missing goals"}`)
	require.NotEmpty(t, badProblems)
}

func TestGhostRunIDAndPathSafety(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()

	for _, bad := range []string{"", "../escape", "a/b", `a\b`, "UPPER", "has space", "bad..id"} {
		require.Error(t, validateGhostRunID(bad), "expected invalid run id %q", bad)
		_, err := ghostRunDir(workDir, bad)
		require.Error(t, err)
	}

	runID := newGhostRunID(time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC))
	require.NoError(t, validateGhostRunID(runID))
	runDir, err := ghostRunDir(workDir, runID)
	require.NoError(t, err)

	_, err = ghostPersonaDir(runDir, "../escape")
	require.Error(t, err)
	pDir, err := ghostPersonaDir(runDir, "keyboard_only")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(runDir, "keyboard_only"), pDir)

	// Path traversal in screenshot paths must be rejected.
	require.Equal(t, "", relativeScreenshotPath(workDir, runDir, "../../etc/passwd"))
	require.Equal(t, "", relativeScreenshotPath(workDir, runDir, filepath.Join(workDir, "outside.png")))
	require.Equal(t, "novice/shot-001.png", relativeScreenshotPath(workDir, runDir, filepath.Join(".atlas", "ghost-users", runID, "novice", "shot-001.png")))
	require.Equal(t, "novice/shot-002.png", relativeScreenshotPath(workDir, runDir, "novice/shot-002.png"))
}

func TestGhostAggregateDeduplicationAndSeverityOrdering(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	runID := "20261202-180000-deadbeef"
	runDir, err := ghostRunDir(workDir, runID)
	require.NoError(t, err)

	raw := []GhostFinding{
		{
			ID: "1", Persona: "novice", Severity: "polish", Category: "copy",
			Title: "Footer copyright year is outdated",
			URL:   "http://127.0.0.1:3000/",
		},
		{
			ID: "2", Persona: "novice", Severity: "major", Category: "functional",
			Title:      "Sign up button does nothing when clicked",
			Steps:      []string{"Open /signup", "Click submit"},
			Expected:   "Form submits",
			Actual:     "Nothing happens",
			URL:        "http://127.0.0.1:3000/signup/",
			Selector:   "button#signup-submit",
			Screenshot: filepath.Join(".atlas", "ghost-users", runID, "novice", "shot-001.png"),
		},
		{
			// Duplicate by same URL + selector; higher severity (blocker) should win.
			ID: "3", Persona: "impatient", Severity: "blocker", Category: "functional",
			Title:      "Submit button unresponsive on double click",
			Steps:      []string{"Open /signup", "Fill email", "Double-click submit"},
			Expected:   "Account created without duplicate error",
			Actual:     "Button freezes and console throws TypeError",
			URL:        "http://127.0.0.1:3000/signup#form",
			Selector:   "BUTTON#signup-submit",
			Screenshot: filepath.Join(".atlas", "ghost-users", runID, "impatient", "shot-001.png"),
		},
		{
			// Duplicate by very similar title on same URL.
			ID: "4", Persona: "mobile", Severity: "minor", Category: "layout",
			Title:      "Horizontal overflow on pricing comparison table",
			URL:        "http://127.0.0.1:3000/pricing",
			Screenshot: "mobile/shot-001.png",
		},
		{
			ID: "5", Persona: "novice", Severity: "major", Category: "layout",
			Title:      "Horizontal overflow on pricing comparison table!",
			URL:        "http://127.0.0.1:3000/pricing",
			Screenshot: "novice/shot-002.png",
		},
	}

	merged := aggregateGhostFindings(workDir, runDir, raw)
	require.Len(t, merged, 3)

	// Finding 1: blocker, hit by impatient & novice.
	require.Equal(t, "GU-001", merged[0].ID)
	require.Equal(t, "blocker", merged[0].Severity)
	require.Equal(t, []string{"impatient", "novice"}, merged[0].Personas)
	require.Len(t, merged[0].Steps, 3)
	require.Equal(t, []string{"novice/shot-001.png", "impatient/shot-001.png"}, merged[0].Screenshots)

	// Finding 2: major (upgraded from minor), hit by mobile & novice.
	require.Equal(t, "GU-002", merged[1].ID)
	require.Equal(t, "major", merged[1].Severity)
	require.Equal(t, []string{"mobile", "novice"}, merged[1].Personas)

	// Finding 3: polish, hit by novice.
	require.Equal(t, "GU-003", merged[2].ID)
	require.Equal(t, "polish", merged[2].Severity)
	require.Equal(t, []string{"novice"}, merged[2].Personas)
}

type fakeImageTool struct {
	name string
	resp fantasy.ToolResponse
}

func (f *fakeImageTool) Info() fantasy.ToolInfo {
	return fantasy.ToolInfo{Name: f.name}
}

func (f *fakeImageTool) Run(_ context.Context, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
	return f.resp, nil
}

func (f *fakeImageTool) ProviderOptions() fantasy.ProviderOptions { return nil }
func (f *fakeImageTool) SetProviderOptions(fantasy.ProviderOptions) {
}

func TestGhostBrowserCaptureToolPersistsScreenshots(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	runID := "20261202-180000-11223344"
	runDir, err := ghostRunDir(workDir, runID)
	require.NoError(t, err)
	personaDir, err := ghostPersonaDir(runDir, "mobile")
	require.NoError(t, err)

	recorder := newGhostScreenshotRecorder(workDir, runDir, personaDir)
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-data")
	inner := &fakeImageTool{
		name: tools.BrowserToolName,
		resp: func() fantasy.ToolResponse {
			r := fantasy.NewImageResponse(pngBytes, "image/png")
			r.Content = "Clean screenshot."
			return r
		}(),
	}

	wrapped := wrapGhostPersonaTools([]fantasy.AgentTool{inner}, recorder)
	require.Len(t, wrapped, 1)

	resp, err := wrapped[0].Run(t.Context(), fantasy.ToolCall{ID: "c1", Name: tools.BrowserToolName})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "Saved screenshot: .atlas/ghost-users/"+runID+"/mobile/shot-001.png")

	savedFile := filepath.Join(personaDir, "shot-001.png")
	gotBytes, err := os.ReadFile(savedFile)
	require.NoError(t, err)
	require.Equal(t, pngBytes, gotBytes)
	require.Equal(t, []string{"mobile/shot-001.png"}, recorder.Paths())
}

func TestGhostUsersToolEndToEndReportAndBackground(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	fixedNow := time.Date(2026, 12, 2, 18, 30, 0, 0, time.UTC)
	runs := newBackgroundRuns()

	var active atomic.Int32
	var maxSeen atomic.Int32

	fakeRunner := func(ctx context.Context, req ghostPersonaRunRequest) ghostPersonaRunResult {
		cur := active.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer active.Add(-1)

		// Verify safety rules are present in persona prompt.
		require.Contains(t, req.Prompt, "NEVER enter real credentials")
		require.Contains(t, req.Prompt, "STOP immediately before any real payment")

		// Simulate a real screenshot file written by the browser capture wrapper.
		shotPath := filepath.Join(req.PersonaDir, "shot-001.png")
		require.NoError(t, os.WriteFile(shotPath, []byte("png"), 0o644))
		relShot := filepath.ToSlash(filepath.Join(".atlas", "ghost-users", req.RunID, req.Persona.ID, "shot-001.png"))

		switch req.Persona.ID {
		case "novice":
			return ghostPersonaRunResult{
				Screenshots: []string{"novice/shot-001.png"},
				Output: GhostPersonaOutput{
					Findings: []GhostFinding{
						{
							ID:         "N1",
							Persona:    "novice",
							Severity:   "major",
							Category:   "accessibility",
							Title:      "Icon button has no label",
							Steps:      []string{"Open home page", "Look at top-right icon"},
							Expected:   "Button shows clear label or tooltip",
							Actual:     "Unlabeled icon button",
							URL:        req.TargetURL,
							Screenshot: relShot,
							Selector:   "button.icon-only",
						},
					},
					GoalsCompleted: []string{"find pricing"},
					GoalsFailed:    []string{},
					Summary:        "Found one unlabeled icon button.",
				},
			}
		case "screen_reader":
			return ghostPersonaRunResult{
				Screenshots: []string{"screen_reader/shot-001.png"},
				Output: GhostPersonaOutput{
					Findings: []GhostFinding{
						{
							ID:         "SR1",
							Persona:    "screen_reader",
							Severity:   "blocker",
							Category:   "accessibility",
							Title:      "Unlabeled button in accessibility tree",
							Steps:      []string{"Open home page", "Inspect ARIA snapshot"},
							Expected:   "Button exposes accessible name",
							Actual:     "Button has empty accessible name",
							URL:        req.TargetURL,
							Screenshot: relShot,
							Selector:   "button.icon-only",
						},
					},
					GoalsCompleted: []string{},
					GoalsFailed:    []string{"find pricing"},
					Summary:        "Blocked by unlabeled button.",
				},
			}
		default:
			return ghostPersonaRunResult{
				Output: GhostPersonaOutput{
					Summary: "No issues.",
				},
			}
		}
	}

	tool, err := newGhostUsersTool(ghostUsersToolDeps{
		workDir: workDir,
		limiter: newConcurrencyLimiter(2),
		runs:    runs,
		now:     func() time.Time { return fixedNow },
		runner:  fakeRunner,
	})
	require.NoError(t, err)

	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "sess-ghost-1")
	ctx = context.WithValue(ctx, tools.MessageIDContextKey, "msg-ghost-1")

	inputBytes, err := json.Marshal(GhostUsersParams{
		URL:      "http://127.0.0.1:4173",
		Personas: []string{"novice", "screen_reader"},
		Goals:    []string{"find pricing"},
	})
	require.NoError(t, err)

	resp, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-1",
		Name:  GhostUsersToolName,
		Input: string(inputBytes),
	})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.LessOrEqual(t, maxSeen.Load(), int32(2))

	var meta GhostUsersResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.Equal(t, 1, meta.TotalFindings, "duplicate selector findings should merge into 1")
	require.Equal(t, []string{"novice", "screen_reader"}, meta.Personas)

	// Verify report.md exact content expectations.
	mdBytes, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(meta.ReportMarkdown)))
	require.NoError(t, err)
	md := string(mdBytes)
	require.Contains(t, md, "# Ghost Users UX Report")
	require.Contains(t, md, "## Persona Summary")
	require.Contains(t, md, "| `novice` | 1280x800 | completed | 1 | 1 | 0 |")
	require.Contains(t, md, "| `screen_reader` | 1280x800 | completed | 1 | 0 | 1 |")
	require.Contains(t, md, "### GU-001 [BLOCKER] (accessibility)")
	require.Contains(t, md, "- **Personas:** novice, screen_reader")
	require.Contains(t, md, "- **Selector:** `button.icon-only`")
	require.Contains(t, md, "![GU-001](novice/shot-001.png)")
	require.Contains(t, md, "![GU-001](screen_reader/shot-001.png)")

	// Verify report.json exact structure.
	jsonBytes, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(meta.ReportJSON)))
	require.NoError(t, err)
	var report GhostReport
	require.NoError(t, json.Unmarshal(jsonBytes, &report))
	require.Equal(t, meta.RunID, report.RunID)
	require.Equal(t, 1, report.Summary.TotalFindings)
	require.Equal(t, 2, report.Summary.RawFindings)
	require.Equal(t, 1, report.Summary.DeduplicatedCount)
	require.Equal(t, 1, report.Summary.BySeverity["blocker"])
	require.Len(t, report.Findings, 1)
	require.Equal(t, []string{"novice", "screen_reader"}, report.Findings[0].Personas)

	// Verify background mode works through agent_result.
	bgInput, err := json.Marshal(GhostUsersParams{
		URL:        "http://127.0.0.1:4173",
		Personas:   []string{"novice"},
		Background: true,
	})
	require.NoError(t, err)

	bgResp, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-bg",
		Name:  GhostUsersToolName,
		Input: string(bgInput),
	})
	require.NoError(t, err)
	require.False(t, bgResp.IsError)
	require.Contains(t, bgResp.Content, "Started ghost_users in the background as agent-")

	resultTool := newAgentResultTool(runs)
	waitResp, err := resultTool.Run(ctx, fantasy.ToolCall{
		ID:    "call-wait",
		Name:  AgentResultToolName,
		Input: `{"wait":true,"wait_timeout":10}`,
	})
	require.NoError(t, err)
	require.False(t, waitResp.IsError, waitResp.Content)
	require.Contains(t, waitResp.Content, "Ghost Users run")
	require.Contains(t, waitResp.Content, "report.md")
}

func TestGhostUsersToolDescriptionSafetyRules(t *testing.T) {
	t.Parallel()

	require.Contains(t, ghostUsersToolDescription, "localhost")
	require.Contains(t, ghostUsersToolDescription, "127.0.0.1")
	require.Contains(t, ghostUsersToolDescription, "file://")
	require.Contains(t, ghostUsersToolDescription, "real credentials")
}
