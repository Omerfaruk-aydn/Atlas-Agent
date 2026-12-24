package agent

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openrouter"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/stretchr/testify/require"
)

type desktopPlanModel struct {
	fantasy.LanguageModel
	calls    []fantasy.Call
	contexts []context.Context
	stream   func(context.Context, int) (fantasy.StreamResponse, error)
}

func (m *desktopPlanModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	m.calls = append(m.calls, call)
	m.contexts = append(m.contexts, ctx)
	return m.stream(ctx, len(m.calls))
}

func (*desktopPlanModel) Generate(context.Context, fantasy.Call) (*fantasy.Response, error) {
	panic("desktop planning must use Stream, never Generate or tools")
}

func (*desktopPlanModel) Provider() string { return "openai" }
func (*desktopPlanModel) Model() string    { return "vision" }

type desktopPlanSelection struct {
	SessionAgent
	selected Model
}

func (a *desktopPlanSelection) Model() Model { return a.selected }

func desktopPlanParts(parts ...fantasy.StreamPart) fantasy.StreamResponse {
	return func(yield func(fantasy.StreamPart) bool) {
		for _, part := range parts {
			if !yield(part) {
				return
			}
		}
	}
}

func desktopPlannerFixture(t *testing.T, lm fantasy.LanguageModel) (*coordinator, session.Session, []byte) {
	t.Helper()
	env := testEnv(t)
	se, err := env.sessions.Create(t.Context(), "Desktop task")
	require.NoError(t, err)
	providers := csync.NewMap[string, config.ProviderConfig]()
	providers.Set("mock", config.ProviderConfig{ID: "mock", Type: catwalk.TypeOpenAI})
	model := Model{
		Model:      lm,
		ModelCfg:   config.SelectedModel{Model: "vision", Provider: "mock", MaxTokens: 1234, ReasoningEffort: "high", Temperature: new(0.25)},
		CatwalkCfg: catwalk.Model{ID: "vision", SupportsImages: true, CanReason: true, ReasoningLevels: []string{"high"}, DefaultMaxTokens: 5000, CostPer1MIn: 10, CostPer1MOut: 20},
	}
	c := &coordinator{
		cfg:      config.NewTestStore(&config.Config{Providers: providers, Options: &config.Options{}}),
		sessions: env.sessions, messages: env.messages,
		currentAgent: &desktopPlanSelection{selected: model},
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil))
	return c, se, buf.Bytes()
}

func TestDesktopPlanRejectsExhaustedSessionBudget(t *testing.T) {
	t.Parallel()
	lm := &desktopPlanModel{}
	c, session, image := desktopPlannerFixture(t, lm)
	c.cfg.Config().Options.MaxSessionCost = 1
	require.NoError(t, c.sessions.UpdateTitleAndUsage(t.Context(), session.ID, session.Title, 0, 0, 2))
	require.ErrorIs(t, c.StreamDesktopPlan(t.Context(), session.ID, "describe", image, func(string) error { return nil }), ErrDesktopPlanBudget)
	require.Empty(t, lm.calls)
}

func TestDesktopPlanStreamsConfiguredModelWithoutToolsAndAccountsUsage(t *testing.T) {
	t.Parallel()
	lm := &desktopPlanModel{stream: func(context.Context, int) (fantasy.StreamResponse, error) {
		return desktopPlanParts(
			fantasy.StreamPart{Type: fantasy.StreamPartTypeReasoningDelta, Delta: "private reasoning"},
			fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, Delta: "move 1", Usage: fantasy.Usage{InputTokens: 10}},
			fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, Delta: " 2\n"},
			fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonStop, Usage: fantasy.Usage{InputTokens: 1000, OutputTokens: 2000}},
		), nil
	}}
	c, se, jpg := desktopPlannerFixture(t, lm)
	se.Cost, se.PromptTokens, se.CompletionTokens = 1.25, 5000, 10
	_, err := c.sessions.Save(t.Context(), se)
	require.NoError(t, err)
	var deltas []string
	require.NoError(t, c.StreamDesktopPlan(t.Context(), se.ID, "Task and previous execution results", jpg, func(text string) error {
		deltas = append(deltas, text)
		return nil
	}))
	require.Equal(t, []string{"move 1", " 2\n"}, deltas)
	require.Len(t, lm.calls, 1)
	call := lm.calls[0]
	require.Nil(t, call.Tools)
	require.Equal(t, fantasy.ToolChoiceNone, *call.ToolChoice)
	require.EqualValues(t, 1234, *call.MaxOutputTokens)
	require.Equal(t, new(0.25), call.Temperature)
	pc, _ := c.cfg.Config().Providers.Get("mock")
	require.Equal(t, getProviderOptions(c.Model(), pc), call.ProviderOptions)
	require.Len(t, call.Prompt, 2)
	require.Equal(t, fantasy.MessageRoleSystem, call.Prompt[0].Role)
	require.Equal(t, desktopPlanSystemPrompt, call.Prompt[0].Content[0].(fantasy.TextPart).Text)
	require.Equal(t, "Task and previous execution results", call.Prompt[1].Content[0].(fantasy.TextPart).Text)
	part := call.Prompt[1].Content[1].(fantasy.FilePart)
	require.Equal(t, "image/jpeg", part.MediaType)
	require.Equal(t, jpg, part.Data)
	require.ErrorIs(t, lm.contexts[0].Err(), context.Canceled)
	got, err := c.sessions.Get(t.Context(), se.ID)
	require.NoError(t, err)
	require.InDelta(t, 1.3, got.Cost, 1e-9, "usage snapshots are not added twice")
	require.Equal(t, se.PromptTokens, got.PromptTokens, "auxiliary requests preserve conversation context counters")
	require.Equal(t, se.CompletionTokens, got.CompletionTokens)
	require.EqualValues(t, 3000, sharedUsageLedger.total(se.ID).tokens)
	messages, err := c.messages.List(t.Context(), se.ID)
	require.NoError(t, err)
	require.Empty(t, messages, "neither screenshot nor prompt is persisted")
}

func TestDesktopPlanRejectsInputAndUnsupportedImagesBeforeProvider(t *testing.T) {
	t.Parallel()
	lm := &desktopPlanModel{}
	c, se, jpg := desktopPlannerFixture(t, lm)
	for _, input := range []struct {
		prompt string
		image  []byte
	}{
		{"", jpg}, {" ", jpg}, {strings.Repeat("x", DesktopPlanMaxPromptBytes+1), jpg},
		{"task", nil}, {"task", []byte("not jpeg")}, {"task", make([]byte, DesktopPlanMaxImageBytes+1)},
	} {
		require.ErrorIs(t, c.StreamDesktopPlan(t.Context(), se.ID, input.prompt, input.image, func(string) error { return nil }), ErrDesktopPlanInput)
	}
	c.currentAgent.(*desktopPlanSelection).selected.CatwalkCfg.SupportsImages = false
	require.ErrorIs(t, c.StreamDesktopPlan(t.Context(), se.ID, "task", jpg, func(string) error { return nil }), ErrDesktopPlanImages)
	require.Empty(t, lm.calls)
}

func TestDesktopPlanRefusesEveryToolStreamPartAndToolFinish(t *testing.T) {
	t.Parallel()
	for _, kind := range []fantasy.StreamPartType{fantasy.StreamPartTypeToolInputStart, fantasy.StreamPartTypeToolInputDelta, fantasy.StreamPartTypeToolInputEnd, fantasy.StreamPartTypeToolCall, fantasy.StreamPartTypeToolResult, fantasy.StreamPartTypeFinish} {
		t.Run(string(kind), func(t *testing.T) {
			lm := &desktopPlanModel{stream: func(context.Context, int) (fantasy.StreamResponse, error) {
				return desktopPlanParts(fantasy.StreamPart{Type: kind, ToolCallName: "bash", ToolCallInput: "secret", FinishReason: fantasy.FinishReasonToolCalls}), nil
			}}
			c, se, jpg := desktopPlannerFixture(t, lm)
			err := c.StreamDesktopPlan(t.Context(), se.ID, "task", jpg, func(string) error { t.Fatal("tool call emitted text"); return nil })
			require.ErrorIs(t, err, ErrDesktopPlanToolCall)
			require.Len(t, lm.calls, 1)
		})
	}
}

func TestDesktopPlanCancellationStopsIteratorAndTransport(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := false
	lm := &desktopPlanModel{stream: func(ctx context.Context, _ int) (fantasy.StreamResponse, error) {
		return func(yield func(fantasy.StreamPart) bool) {
			defer func() { stopped = true }()
			if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, Delta: "wait 1\n"}) {
				return
			}
			<-ctx.Done()
		}, nil
	}}
	c, se, jpg := desktopPlannerFixture(t, lm)
	err := c.StreamDesktopPlan(ctx, se.ID, "task", jpg, func(string) error { cancel(); return nil })
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, stopped)
	require.ErrorIs(t, lm.contexts[0].Err(), context.Canceled)
	err = c.StreamDesktopPlan(ctx, se.ID, "task", jpg, func(string) error { return nil })
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, lm.calls, 1, "already canceled requests never reach provider")
}

func TestDesktopPlanBoundsOutputAndNeverReplaysEmittedCommands(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"oversized", "late auth", "writer auth", "truncated", "sensitive error"} {
		t.Run(mode, func(t *testing.T) {
			unauthorized := &fantasy.ProviderError{StatusCode: http.StatusUnauthorized, Message: "credential https://private/token"}
			lm := &desktopPlanModel{stream: func(context.Context, int) (fantasy.StreamResponse, error) {
				parts := []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, Delta: "move 1 2\n"}}
				switch mode {
				case "oversized":
					parts = append(parts, fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, Delta: strings.Repeat("x", DesktopPlanMaxTextBytes)})
				case "late auth", "writer auth":
					parts = append(parts, fantasy.StreamPart{Type: fantasy.StreamPartTypeError, Error: unauthorized})
				case "sensitive error":
					return nil, errors.New("raw secret https://private/token")
				}
				return desktopPlanParts(parts...), nil
			}}
			c, se, jpg := desktopPlannerFixture(t, lm)
			pc, _ := c.cfg.Config().Providers.Get("mock")
			pc.APIKeyTemplate = "$UNAVAILABLE_DESKTOP_TEST_KEY"
			c.cfg.Config().Providers.Set("mock", pc)
			var text strings.Builder
			err := c.StreamDesktopPlan(t.Context(), se.ID, "task", jpg, func(delta string) error {
				text.WriteString(delta)
				if mode == "writer auth" {
					return unauthorized
				}
				return nil
			})
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private")
			require.NotContains(t, err.Error(), "raw secret")
			require.LessOrEqual(t, text.Len(), DesktopPlanMaxTextBytes)
			require.Len(t, lm.calls, 1)
			if mode == "oversized" {
				require.ErrorIs(t, err, ErrDesktopPlanOutputLimit)
			}
		})
	}
}

func TestDesktopPlanRetainsConfiguredAccountPoolAuthAdapter(t *testing.T) {
	t.Parallel()
	lm := &desktopPlanModel{stream: func(_ context.Context, attempt int) (fantasy.StreamResponse, error) {
		if attempt == 1 {
			return nil, &fantasy.ProviderError{StatusCode: http.StatusUnauthorized}
		}
		return desktopPlanParts(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, Delta: "done \"ok\"\n"}, fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonStop}), nil
	}}
	refreshes := 0
	pool := newAccountPool(accountPoolDeps{
		providerID: "mock", modelID: "vision", tracker: credentials.NewAccounts(),
		refresh: func(context.Context, string) (config.Credential, error) { refreshes++; return config.Credential{}, nil },
		build:   func(context.Context, config.Credential) (fantasy.LanguageModel, error) { return lm, nil },
	}, []*poolMember{{slot: "pro-account", model: lm}})
	c, se, jpg := desktopPlannerFixture(t, pool)
	var deltas []string
	require.NoError(t, c.StreamDesktopPlan(t.Context(), se.ID, "task", jpg, func(text string) error { deltas = append(deltas, text); return nil }))
	require.Equal(t, 1, refreshes)
	require.Len(t, lm.calls, 2)
	require.Equal(t, []string{"done \"ok\"\n"}, deltas)
	for _, call := range lm.calls {
		require.Nil(t, call.Tools)
		require.Equal(t, fantasy.ToolChoiceNone, *call.ToolChoice)
	}
}

type desktopPlanFailingUsage struct{ session.Service }

func (*desktopPlanFailingUsage) UpdateTitleAndUsage(context.Context, string, string, int64, int64, float64) error {
	return errors.New("credential secret https://private/database")
}

func TestDesktopPlanUsageFailureIsSafeAndNotReportedAsSuccess(t *testing.T) {
	t.Parallel()
	lm := &desktopPlanModel{stream: func(context.Context, int) (fantasy.StreamResponse, error) {
		return desktopPlanParts(
			fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, Delta: "wait 1\n"},
			fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonStop, Usage: fantasy.Usage{InputTokens: 1000}},
		), nil
	}}
	c, se, jpg := desktopPlannerFixture(t, lm)
	c.sessions = &desktopPlanFailingUsage{Service: c.sessions}
	err := c.StreamDesktopPlan(t.Context(), se.ID, "task", jpg, func(string) error { return nil })
	require.ErrorIs(t, err, ErrDesktopPlanUsage)
	require.NotContains(t, err.Error(), "secret")
	require.NotContains(t, err.Error(), "https://private")
}

func TestDesktopPlanFlatRateMissingUsageAndProviderCost(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"flat", "missing", "provider"} {
		t.Run(mode, func(t *testing.T) {
			usage := fantasy.Usage{InputTokens: 1000, OutputTokens: 2000}
			if mode == "missing" {
				usage = fantasy.Usage{}
			}
			metadata := fantasy.ProviderMetadata{}
			if mode == "provider" {
				metadata[openrouter.Name] = &openrouter.ProviderMetadata{Usage: openrouter.UsageAccounting{Cost: 0.75}}
			}
			lm := &desktopPlanModel{stream: func(context.Context, int) (fantasy.StreamResponse, error) {
				return desktopPlanParts(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, Delta: "wait 1\n"}, fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonStop, Usage: usage, ProviderMetadata: metadata}), nil
			}}
			c, se, jpg := desktopPlannerFixture(t, lm)
			c.currentAgent.(*desktopPlanSelection).selected.FlatRate = mode == "flat"
			require.NoError(t, c.StreamDesktopPlan(t.Context(), se.ID, "task", jpg, func(string) error { return nil }))
			got, err := c.sessions.Get(t.Context(), se.ID)
			require.NoError(t, err)
			if mode == "provider" {
				require.Equal(t, 0.75, got.Cost)
			} else {
				require.Zero(t, got.Cost)
			}
			if mode == "missing" {
				require.Zero(t, sharedUsageLedger.total(se.ID).tokens, "do not invent screenshot token usage")
			}
		})
	}
}
