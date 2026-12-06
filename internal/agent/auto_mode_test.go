package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
	"github.com/stretchr/testify/require"
)

func TestAutoModeRouterStickinessAndHysteresis(t *testing.T) {
	t.Parallel()

	catalog := append(subagents.Builtin(),
		&subagents.Subagent{
			Name:        "graphql-expert",
			Description: "Designs GraphQL schemas, resolvers, and federation subgraphs.",
		},
		&subagents.Subagent{
			Name:        "sql-tuner",
			Description: "Optimizes PostgreSQL queries, indexes, and execution plans.",
		},
	)

	t.Run("low confidence stays on ordinary coder prompt", func(t *testing.T) {
		t.Parallel()
		r := newAutoModeRouter()
		mode, changed, _, score := r.Select("s1", "hi, can you summarize what we did?", catalog, nil)
		require.Empty(t, mode)
		require.False(t, changed)
		require.Zero(t, score)
		require.Empty(t, r.Active("s1"))
	})

	t.Run("sticky on follow-up turns and switches on strong task shift", func(t *testing.T) {
		t.Parallel()
		r := newAutoModeRouter()

		mode, changed, _, score := r.Select("s1", "debug this failing crash in auth", catalog, nil)
		require.Equal(t, "debug", mode)
		require.True(t, changed)
		require.GreaterOrEqual(t, score, subagents.AutoStrongScore)

		// Short ambiguous follow-up keeps the active mode without thrashing.
		mode, changed, _, _ = r.Select("s1", "devam et, sıradaki adımı uygula", catalog, nil)
		require.Equal(t, "debug", mode)
		require.False(t, changed)

		// Strong shift to a different specialty switches immediately.
		mode, changed, _, score = r.Select("s1", "audit this endpoint for security vulnerability", catalog, nil)
		require.Equal(t, "security", mode)
		require.True(t, changed)
		require.GreaterOrEqual(t, score, subagents.AutoStrongScore)
	})

	t.Run("hysteresis prevents switching on a single moderate keyword match", func(t *testing.T) {
		t.Parallel()
		r := newAutoModeRouter()

		mode, changed, _, _ := r.Select("s1", "Update GraphQL schemas and resolvers", catalog, nil)
		require.Equal(t, "graphql-expert", mode)
		require.True(t, changed)

		// First turn with moderate keyword overlap for sql-tuner must NOT switch.
		mode, changed, _, _ = r.Select("s1", "Check PostgreSQL indexes on this table", catalog, nil)
		require.Equal(t, "graphql-expert", mode)
		require.False(t, changed)

		// Second consecutive turn for sql-tuner confirms the switch.
		mode, changed, _, _ = r.Select("s1", "Optimize PostgreSQL queries and execution plans", catalog, nil)
		require.Equal(t, "sql-tuner", mode)
		require.True(t, changed)
	})

	t.Run("agent-pinned mode resists single turn switch until confirmed or cleared", func(t *testing.T) {
		t.Parallel()
		r := newAutoModeRouter()
		require.True(t, r.Use("s1", "review"))
		require.Equal(t, "review", r.OverlayMode("s1"))

		// First strong shift to debug is held by hysteresis while agent-pinned.
		mode, changed, _, _ := r.Select("s1", "debug this nil pointer crash", catalog, nil)
		require.Equal(t, "review", mode)
		require.False(t, changed)
		require.Empty(t, r.OverlayMode("s1"), "new turn clears mid-turn overlay")

		// Second consecutive turn for debug confirms the switch.
		mode, changed, _, _ = r.Select("s1", "debug the crash stack trace again", catalog, nil)
		require.Equal(t, "debug", mode)
		require.True(t, changed)

		// Clearing returns to ordinary coder prompt.
		require.True(t, r.Clear("s1"))
		require.Empty(t, r.Active("s1"))
	})

	t.Run("orchestrator is never auto-selected", func(t *testing.T) {
		t.Parallel()
		r := newAutoModeRouter()
		mode, changed, _, _ := r.Select("s1", "run orchestrator with parallel worker agents on the team board", catalog, nil)
		require.Empty(t, mode)
		require.False(t, changed)
	})
}

func TestAutoModeRouterDomainShiftsAndWeakFollowUps(t *testing.T) {
	t.Parallel()

	catalog := append(subagents.Builtin(),
		&subagents.Subagent{
			Name:        "graphql-expert",
			Description: "Designs GraphQL schemas, resolvers, and federation subgraphs.",
		},
	)

	cases := []struct {
		name        string
		firstPrompt string
		wantFirst   string
		nextPrompt  string
		wantNext    string
		wantChanged bool
	}{
		{
			name:        "live scenario B: test to Turkish ASCII HTML form accessibility audit switches in one turn",
			firstPrompt: "README'deki test komutunu bul ve calistirmadan nasil calistigini acikla.",
			wantFirst:   "test",
			nextPrompt:  "bir HTML formu icin erisilebilirlik denetimi yap",
			wantNext:    "frontend",
			wantChanged: true,
		},
		{
			name:        "Turkish diacritic accessibility review switches from test to frontend",
			firstPrompt: "README'deki test komutunu bul ve calistirmadan nasil calistigini acikla.",
			wantFirst:   "test",
			nextPrompt:  "Bu HTML formunun erişilebilirliğini incele",
			wantNext:    "frontend",
			wantChanged: true,
		},
		{
			name:        "English a11y accessibility audit switches from test to frontend",
			firstPrompt: "Write unit tests for the session store",
			wantFirst:   "test",
			nextPrompt:  "Perform an accessibility a11y audit on the signup HTML form",
			wantNext:    "frontend",
			wantChanged: true,
		},
		{
			name:        "Turkish UI prompt switches from backend to frontend",
			firstPrompt: "Inspect the backend API database queries",
			wantFirst:   "backend",
			nextPrompt:  "Arayuzu daha okunabilir hale getir",
			wantNext:    "frontend",
			wantChanged: true,
		},
		{
			name:        "weak Turkish continuation never switches mode",
			firstPrompt: "bir HTML formu icin erisilebilirlik denetimi yap",
			wantFirst:   "frontend",
			nextPrompt:  "tamam, devam",
			wantNext:    "frontend",
			wantChanged: false,
		},
		{
			name:        "weak Turkish acknowledgement never switches mode",
			firstPrompt: "bir HTML formu icin erisilebilirlik denetimi yap",
			wantFirst:   "frontend",
			nextPrompt:  "evet",
			wantNext:    "frontend",
			wantChanged: false,
		},
		{
			name:        "weak English continuation never switches mode",
			firstPrompt: "Perform an accessibility a11y audit on the signup HTML form",
			wantFirst:   "frontend",
			nextPrompt:  "ok, go ahead",
			wantNext:    "frontend",
			wantChanged: false,
		},
		{
			name:        "single weak keyword match never switches mode",
			firstPrompt: "bir HTML formu icin erisilebilirlik denetimi yap",
			wantFirst:   "frontend",
			nextPrompt:  "list the subgraphs",
			wantNext:    "frontend",
			wantChanged: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newAutoModeRouter()

			gotFirst, changedFirst, _, _ := r.Select("s1", tc.firstPrompt, catalog, nil)
			require.Equal(t, tc.wantFirst, gotFirst)
			require.True(t, changedFirst)

			gotNext, changedNext, _, scoreNext := r.Select("s1", tc.nextPrompt, catalog, nil)
			require.Equal(t, tc.wantNext, gotNext)
			require.Equal(t, tc.wantChanged, changedNext)
			if tc.wantChanged {
				require.GreaterOrEqual(t, scoreNext, subagents.AutoStrongScore)
			}
		})
	}
}

type recordedLog struct {
	level slog.Level
	msg   string
	attrs map[string]any
}

type capturingLogHandler struct {
	mu      sync.Mutex
	records []recordedLog
}

func (h *capturingLogHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *capturingLogHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := make(map[string]any)
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, recordedLog{level: r.Level, msg: r.Message, attrs: attrs})
	h.mu.Unlock()
	return nil
}

func (h *capturingLogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *capturingLogHandler) WithGroup(_ string) slog.Handler      { return h }

func TestSelectSessionModeLogsDebugAndInfoDecisions(t *testing.T) {
	handler := &capturingLogHandler{}
	prev := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(prev) })

	c := newSessionModeCoordinator(t, "auto")

	mode, changed := c.selectSessionMode("sess-log", "bir HTML formu icin erisilebilirlik denetimi yap")
	require.Equal(t, "frontend", mode)
	require.True(t, changed)

	mode, changed = c.selectSessionMode("sess-log", "tamam, devam")
	require.Equal(t, "frontend", mode)
	require.False(t, changed)

	handler.mu.Lock()
	records := append([]recordedLog(nil), handler.records...)
	handler.mu.Unlock()

	var sawDebugSelected, sawInfoSelected, sawDebugKept, sawInfoKept bool
	for _, rec := range records {
		switch rec.msg {
		case "Auto mode selected":
			require.Equal(t, "sess-log", rec.attrs["session_id"])
			require.Equal(t, "frontend", rec.attrs["mode"])
			require.Equal(t, true, rec.attrs["changed"])
			require.NotEmpty(t, rec.attrs["reason"])
			require.NotNil(t, rec.attrs["score"])
			if rec.level == slog.LevelDebug {
				sawDebugSelected = true
			}
			if rec.level == slog.LevelInfo {
				sawInfoSelected = true
			}
		case "Auto mode kept":
			require.Equal(t, "sess-log", rec.attrs["session_id"])
			require.Equal(t, "frontend", rec.attrs["mode"])
			require.Equal(t, false, rec.attrs["changed"])
			require.NotEmpty(t, rec.attrs["reason"])
			require.NotNil(t, rec.attrs["score"])
			if rec.level == slog.LevelDebug {
				sawDebugKept = true
			}
			if rec.level == slog.LevelInfo {
				sawInfoKept = true
			}
		}
	}
	require.True(t, sawDebugSelected, "expected Debug log when mode is selected")
	require.True(t, sawInfoSelected, "expected Info log when mode changes")
	require.True(t, sawDebugKept, "expected Debug log when mode is kept")
	require.False(t, sawInfoKept, "Info log must only fire when mode changes")
}

func TestCoordinatorAutoModeConfigCompatibilityAndPrecedence(t *testing.T) {
	cases := []struct {
		name           string
		configuredMode string
		prompt         string
		wantActive     string
		wantPromptTag  string
	}{
		{
			name:           "empty config enables auto mode",
			configuredMode: "",
			prompt:         "debug this crash in worker pool",
			wantActive:     "debug",
			wantPromptTag:  `<mode name="debug">`,
		},
		{
			name:           "explicit auto config enables auto mode",
			configuredMode: "auto",
			prompt:         "audit authentication for security vulnerability",
			wantActive:     "security",
			wantPromptTag:  `<mode name="security">`,
		},
		{
			name:           "explicit mode config overrides auto routing",
			configuredMode: "review",
			prompt:         "debug this crash in worker pool",
			wantActive:     "review",
			wantPromptTag:  `<mode name="review">`,
		},
		{
			name:           "explicit orchestrator config continues working",
			configuredMode: "orchestrator",
			prompt:         "debug this crash in worker pool",
			wantActive:     "orchestrator",
			wantPromptTag:  `<mode name="orchestrator">`,
		},
		{
			name:           "low confidence in auto mode keeps ordinary prompt",
			configuredMode: "auto",
			prompt:         "hello there",
			wantActive:     "",
			wantPromptTag:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newSessionModeCoordinator(t, tc.configuredMode)
			ctx := withModeSessionID(t.Context(), "sess-1")
			c.selectSessionMode("sess-1", tc.prompt)

			require.Equal(t, tc.wantActive, c.ActiveMode("sess-1"))
			gotPrompt := c.withSessionModeFor(ctx, "base prompt")
			if tc.wantPromptTag == "" {
				require.Equal(t, "base prompt", gotPrompt)
			} else {
				require.Contains(t, gotPrompt, tc.wantPromptTag)
				// Calling again with no mode change produces identical bytes
				// so provider prompt caching is preserved.
				c.selectSessionMode("sess-1", "continue")
				require.Equal(t, gotPrompt, c.withSessionModeFor(ctx, "base prompt"))
			}
		})
	}
}

func TestAgentToolImplicitAutoRoutingWhenAgentNameOmitted(t *testing.T) {
	const providerID = "test-provider"
	env := testEnv(t)
	coord := newTestCoordinator(t, env, providerID, config.ProviderConfig{ID: providerID})
	ctx := agentToolCallTestContext(t, coord)

	discovered := subagents.Builtin()
	debugMock := newMockAgent(providerID, 4096, func(_ context.Context, call SessionAgentCall) (*fantasy.AgentResult, error) {
		return agentResultWithText("debugged it"), nil
	})
	defaultMock := newMockAgent(providerID, 4096, func(_ context.Context, call SessionAgentCall) (*fantasy.AgentResult, error) {
		return agentResultWithText("default fallback"), nil
	})
	cache := csync.NewMap[string, SessionAgent]()
	cache.Set("debug", debugMock)

	// High-confidence prompt without agent_name or auto=true auto-routes to debug.
	resp, err := coord.runAgentToolCall(ctx, agentToolCallParams{
		discovered:        discovered,
		subagentInstances: cache,
		defaultAgent:      defaultMock,
		limiter:           newConcurrencyLimiter(0),
		sessionID:         tools.GetSessionFromContext(ctx),
		agentMessageID:    "message-1",
		toolCallID:        "call-1",
		prompt:            "Debug this nil pointer crash in the parser",
	})
	require.NoError(t, err)
	require.Equal(t, "debugged it", resp.Content)
	var meta AgentResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.Equal(t, "debug", meta.RoutedTo)

	// Low-confidence prompt without agent_name falls back to defaultAgent.
	resp, err = coord.runAgentToolCall(ctx, agentToolCallParams{
		discovered:        discovered,
		subagentInstances: cache,
		defaultAgent:      defaultMock,
		limiter:           newConcurrencyLimiter(0),
		sessionID:         tools.GetSessionFromContext(ctx),
		agentMessageID:    "message-1",
		toolCallID:        "call-2",
		prompt:            "say hello",
	})
	require.NoError(t, err)
	require.Equal(t, "default fallback", resp.Content)
	require.Empty(t, routingOf(t, resp.Metadata))
}

func TestVisualQAModeRetainsVerify3DWithoutBreaking3DGating(t *testing.T) {
	t.Parallel()

	catalog := subagents.Builtin()
	mode, ok := subagents.Find(catalog, "visual-qa")
	require.True(t, ok)
	require.Contains(t, mode.Tools, tools.Verify3DToolName, "visual-qa mode must allow verify_3d for 3D visual diffs")

	coderTools := []string{
		tools.ViewToolName,
		tools.BashToolName,
		tools.Verify3DToolName,
		tools.BlenderToolName,
	}
	allowed := subagentAllowedTools(mode, coderTools)
	require.Contains(t, allowed, tools.Verify3DToolName)
	require.NotContains(t, allowed, tools.BlenderToolName, "blender authoring remains gated outside visual-qa")
	require.NotContains(t, tools.CoreToolNames, tools.Verify3DToolName, "verify_3d stays deferred on non-3D requests")

	// Auto-mode on a 3D visual diff prompt picks visual-qa, which retains verify_3d.
	r := newAutoModeRouter()
	selected, _, _, _ := r.Select("s-3d", "Check models/broken_part.stl against models/bracket_spec.yaml and inspect the visual diff against the accepted baseline", catalog, coderTools)
	if selected != "" {
		activeMode, found := subagents.Find(catalog, selected)
		require.True(t, found)
		require.Contains(t, subagentAllowedTools(activeMode, coderTools), tools.Verify3DToolName)
	}
}
