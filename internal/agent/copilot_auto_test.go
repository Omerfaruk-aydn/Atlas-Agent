package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

// The Auto model must never reach Copilot by name: the request carries the
// session's model and token.
func TestCopilotAutoRequest(t *testing.T) {
	var gotModel, gotToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/models/session":
			_, _ = w.Write([]byte(`{"session_token":"session","available_models":["picked-model"],"expires_at":` +
				strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10) + `}`))
		case "/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"picked-model","supported_endpoints":["/chat/completions"]}]}`))
		case "/chat/completions":
			var body struct {
				Model string `json:"model"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			gotModel, gotToken = body.Model, r.Header.Get("Copilot-Session-Token")
			_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"picked-model","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	coord := hermeticSubagentCoordinator(t)
	provider, err := coord.buildProvider(config.ProviderConfig{
		ID:      "copilot",
		Type:    catwalk.TypeOpenAICompat,
		APIKey:  "token",
		BaseURL: server.URL,
	}, config.SelectedModel{Model: "auto"}, false)
	require.NoError(t, err)
	model, err := provider.LanguageModel(t.Context(), "auto")
	require.NoError(t, err)
	require.Equal(t, "auto", model.Model())

	resp, err := model.Generate(t.Context(), fantasy.Call{Prompt: fantasy.Prompt{fantasy.NewUserMessage("hi")}})
	require.NoError(t, err)
	require.Equal(t, "OK", resp.Content.Text())
	require.Equal(t, "picked-model", gotModel)
	require.Equal(t, "session", gotToken)
}
