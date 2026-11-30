package agent

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

// TestProviderAccountsTakeOverOnQuotaOverHTTP drives a real provider
// client: the first account's key answers 429 with a quota body, and the
// same request is answered by the second account's key in the same call.
func TestProviderAccountsTakeOverOnQuotaOverHTTP(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		seen = append(seen, auth)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if auth == "Bearer key-one" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"from two"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer server.Close()

	pc := config.ProviderConfig{
		ID: "pool-test", Type: catwalk.TypeOpenAICompat, BaseURL: server.URL + "/v1",
		APIKey:   "key-one",
		Accounts: map[string]config.ProviderAccount{"account-2": {APIKey: "key-two", Label: "second"}},
	}
	p, err := coord.buildProvider(pc, config.SelectedModel{Model: "m"}, false)
	require.NoError(t, err)
	lm, err := p.LanguageModel(t.Context(), "m")
	require.NoError(t, err)
	_, pooled := lm.(*accountPool)
	require.True(t, pooled)

	resp, err := lm.Generate(t.Context(), fantasy.Call{Prompt: fantasy.Prompt{fantasy.NewUserMessage("hello")}})
	require.NoError(t, err)
	require.Equal(t, "from two", resp.Content.Text())

	resp, err = lm.Generate(t.Context(), fantasy.Call{Prompt: fantasy.Prompt{fantasy.NewUserMessage("again")}})
	require.NoError(t, err)
	require.Equal(t, "from two", resp.Content.Text())
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"Bearer key-one", "Bearer key-two", "Bearer key-two"}, seen, "the exhausted key is not asked again")
}

func TestSingleAccountProviderIsNotPooled(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	p, err := coord.buildProvider(config.ProviderConfig{ID: "solo", Type: catwalk.TypeOpenAICompat, BaseURL: "http://127.0.0.1:1/v1", APIKey: "k"}, config.SelectedModel{Model: "m"}, false)
	require.NoError(t, err)
	lm, err := p.LanguageModel(t.Context(), "m")
	require.NoError(t, err)
	_, pooled := lm.(*accountPool)
	require.False(t, pooled)
}
