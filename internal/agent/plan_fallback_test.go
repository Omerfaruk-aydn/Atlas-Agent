package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/stretchr/testify/require"
)

// planServer answers like a subscription service with a Pro and a free
// account: the Pro key's quota for "pro-model" is used up, the free key
// has no access to "pro-model" at all, and both may use "free-model".
type planServer struct {
	mu   sync.Mutex
	seen []string // "key model" per request
}

func (s *planServer) handler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	key := r.Header.Get("Authorization")
	s.mu.Lock()
	s.seen = append(s.seen, key+" "+body.Model)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case body.Model == "pro-model" && key == "Bearer pro-key":
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"You exceeded your current quota. Try again in 2 hours.","type":"insufficient_quota","code":"insufficient_quota"}}`))
	case body.Model == "pro-model":
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"model not available on your plan","type":"not_found"}}`))
	default:
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"` + body.Model + `","choices":[{"index":0,"message":{"role":"assistant","content":"answer from ` + body.Model + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}
}

func (s *planServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

func planProvider(baseURL string) config.ProviderConfig {
	return config.ProviderConfig{
		ID: "plan-test", Type: catwalk.TypeOpenAICompat, BaseURL: baseURL,
		APIKey:   "pro-key",
		Accounts: map[string]config.ProviderAccount{"account-2": {APIKey: "free-key", Label: "free"}},
		Models: []catwalk.Model{
			{ID: "pro-model", Name: "Pro Model", ContextWindow: 8192, DefaultMaxTokens: 128},
			{ID: "free-model", Name: "Free Model", ContextWindow: 8192, DefaultMaxTokens: 128},
		},
		AccountModelIDs: map[string][]string{
			config.PrimaryAccountSlot: {"pro-model", "free-model"},
			"account-2":               {"free-model"},
		},
	}
}

func TestPlanFallbackModels(t *testing.T) {
	t.Parallel()
	pc := planProvider("http://127.0.0.1:1/v1")
	require.Equal(t, []string{"free-model"}, modelIDsOf(planFallbackModels(pc, "pro-model")))
	require.Empty(t, planFallbackModels(pc, "free-model"), "every account may use it")

	pc.AccountModelIDs = nil
	require.Empty(t, planFallbackModels(pc, "pro-model"), "nothing is known about the plans")
}

func TestPlanFallbackConfigKeepsOnlySupportedSettings(t *testing.T) {
	t.Parallel()
	temp := 0.2
	selected := config.SelectedModel{Provider: "p", Model: "big", ReasoningEffort: "xhigh", Think: true, Temperature: &temp, MaxTokens: 9000}
	got := planFallbackConfig(selected, catwalk.Model{ID: "small", CanReason: true, ReasoningLevels: []string{"low", "high"}})
	require.Equal(t, config.SelectedModel{Provider: "p", Model: "small", Think: true}, got)
	got = planFallbackConfig(config.SelectedModel{Provider: "p", Model: "big", ReasoningEffort: "high"}, catwalk.Model{ID: "small", CanReason: true, ReasoningLevels: []string{"low", "high"}})
	require.Equal(t, "high", got.ReasoningEffort)
	got = planFallbackConfig(selected, catwalk.Model{ID: "plain"})
	require.False(t, got.Think)
}

func modelIDsOf(models []catwalk.Model) []string {
	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	return ids
}

// TestPlanFallbackContinuesOnTheFreeAccount drives real provider clients:
// a Pro-only model never goes to the free account, and once the Pro
// account's quota is used up the turn moves to the strongest model the
// free account has, without asking the exhausted account again.
func TestPlanFallbackContinuesOnTheFreeAccount(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	srv := &planServer{}
	server := httptest.NewServer(http.HandlerFunc(srv.handler))
	defer server.Close()
	pc := planProvider(server.URL + "/v1")
	coord.cfg.Config().Providers.Set(pc.ID, pc)

	selected := config.SelectedModel{Provider: pc.ID, Model: "pro-model"}
	provider, err := coord.buildProvider(pc, selected, false)
	require.NoError(t, err)
	lm, err := provider.LanguageModel(t.Context(), "pro-model")
	require.NoError(t, err)
	pool, ok := lm.(*accountPool)
	require.True(t, ok, "a provider with several accounts is pooled even when one account has the model")
	require.Len(t, pool.members, 1, "the free account is left out of the Pro-only model")
	pool.deps.tracker = credentials.NewAccounts()

	primary := Model{Model: lm, CatwalkCfg: pc.Models[0], ModelCfg: selected}
	fallbacks := coord.withPlanFallbacks(t.Context(), primary, nil, false)
	require.Len(t, fallbacks, 1)
	require.True(t, fallbacks[0].planFallback)
	require.Equal(t, "free-model", fallbacks[0].ModelCfg.Model)
	require.True(t, pool.planFallback.Load())
	fallbacks[0].Model.(*accountPool).deps.tracker = pool.deps.tracker

	call := fantasy.Call{Prompt: fantasy.Prompt{fantasy.NewUserMessage("hello")}}
	_, err = lm.Generate(t.Context(), call)
	var pe *fantasy.ProviderError
	require.ErrorAs(t, err, &pe)
	require.True(t, pe.IsRetryable(), "the retry loop must hand the next attempt to the chain")
	var exhausted *accountsExhaustedError
	require.ErrorAs(t, err, &exhausted)
	require.WithinDuration(t, time.Now().Add(2*time.Hour), exhausted.until, time.Minute, "the reset time the provider reported")

	chain := newModelChain(primary, fallbacks, 0)
	require.True(t, chain.HandleRetrySafely(pe, false))
	require.Equal(t, "free-model", chain.Current().ModelCfg.Model)
	resp, err := chain.Current().Model.Generate(t.Context(), call)
	require.NoError(t, err)
	require.Equal(t, "answer from free-model", resp.Content.Text())

	// The next turn starts on the selected model again; while its account
	// waits, the pool says so without another request.
	before := len(srv.requests())
	_, err = lm.Generate(t.Context(), call)
	require.ErrorAs(t, err, &exhausted)
	require.Len(t, srv.requests(), before, "the exhausted account is not asked again")

	for _, r := range srv.requests() {
		require.NotEqual(t, "Bearer free-key pro-model", r, "the free account is never asked for the Pro-only model")
	}

	// Once the quota resets, the selected model is used again.
	pool.deps.tracker.Reset(pc.ID)
	_, err = lm.Generate(t.Context(), call)
	require.Error(t, err)
	require.Equal(t, "Bearer pro-key pro-model", srv.requests()[len(srv.requests())-1])
}

// TestPlanFallbackNoteInTheTurn runs a whole turn: the Pro account is out,
// the answer comes from the plan fallback, and the step says so once.
func TestPlanFallbackNoteInTheTurn(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	pro := &poolFake{name: "primary", errs: []error{quotaErr()}}
	pool := newTestPool(t, credentials.NewAccounts(), pro)
	pool.planFallback.Store(true)
	cat := catwalk.Model{ContextWindow: 200000, DefaultMaxTokens: 10000}
	a := NewSessionAgent(SessionAgentOptions{
		LargeModel: Model{Model: pool, CatwalkCfg: withName(cat, "Gemini 4 Carbon"), ModelCfg: config.SelectedModel{Provider: "antigravity", Model: "m"}},
		LargeModelFallbacks: []Model{{
			Model:        &finishStreamModel{text: "answer from hydrogen"},
			CatwalkCfg:   withName(cat, "Gemini 4 Hydrogen"),
			ModelCfg:     config.SelectedModel{Provider: "antigravity", Model: "gemini-4-hydrogen"},
			planFallback: true,
		}},
		SmallModel:   Model{Model: &finishStreamModel{text: "title"}, CatwalkCfg: cat},
		SystemPrompt: "system",
		IsYolo:       true,
		Sessions:     env.sessions,
		Messages:     env.messages,
	})
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)
	_, err = a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "hello", MaxOutputTokens: 1000})
	require.NoError(t, err)

	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	var notes []*message.ModelFallback
	var text string
	for _, m := range msgs {
		if m.Role != message.Assistant {
			continue
		}
		text += m.Content().Text
		if f := m.FinishPart(); f != nil && f.Fallback != nil {
			notes = append(notes, f.Fallback)
		}
	}
	require.Equal(t, "answer from hydrogen", text)
	require.Len(t, notes, 1)
	require.Equal(t, "Gemini 4 Carbon", notes[0].From)
	require.Equal(t, "Gemini 4 Hydrogen", notes[0].To)
	require.WithinDuration(t, time.Now().Add(time.Hour), time.Unix(notes[0].Until, 0), time.Minute)
	require.Equal(t, 1, pro.calls, "the exhausted account is asked once")
}

func withName(m catwalk.Model, name string) catwalk.Model {
	m.Name = name
	return m
}

func TestOrdinaryRateLimitSkipsThePlanFallback(t *testing.T) {
	t.Parallel()
	primary := Model{ModelCfg: config.SelectedModel{Provider: "p", Model: "pro"}}
	plan := Model{ModelCfg: config.SelectedModel{Provider: "p", Model: "free"}, planFallback: true}
	other := Model{ModelCfg: config.SelectedModel{Provider: "q", Model: "other"}}

	chain := newModelChain(primary, []Model{plan}, 0)
	require.False(t, chain.HandleRetrySafely(&fantasy.ProviderError{StatusCode: http.StatusTooManyRequests}, false))
	require.Equal(t, "pro", chain.Current().ModelCfg.Model)

	chain = newModelChain(primary, []Model{plan, other}, 0)
	require.True(t, chain.HandleRetrySafely(&fantasy.ProviderError{StatusCode: http.StatusTooManyRequests}, false))
	require.Equal(t, "other", chain.Current().ModelCfg.Model, "a configured fallback still takes a rate limit")

	chain = newModelChain(primary, []Model{other, plan}, 0)
	exhausted := &fantasy.ProviderError{StatusCode: http.StatusTooManyRequests, Cause: &accountsExhaustedError{provider: "p", model: "pro"}}
	require.True(t, chain.HandleRetrySafely(exhausted, false))
	require.Equal(t, "free", chain.Current().ModelCfg.Model, "running out of accounts goes to the plan fallback first")
}
