package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/accountlogin"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

// seedCommandCodeProvider adds a Command Code provider to the harness config.
// The harness runs with disable_default_providers, so the embedded catalog is
// off and the provider must exist in the config for the key to be stored on it.
func seedCommandCodeProvider(t *testing.T) func(*Options) {
	return func(*Options) {
		path := config.GlobalConfig()
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var cfg map[string]any
		require.NoError(t, json.Unmarshal(data, &cfg))
		providers, _ := cfg["providers"].(map[string]any)
		if providers == nil {
			providers = map[string]any{}
			cfg["providers"] = providers
		}
		providers["commandcode"] = map[string]any{
			"name":            "Command Code",
			"type":            "commandcode",
			"base_url":        "https://api.commandcode.ai",
			"discover_models": false,
			"models": []any{map[string]any{
				"id": "stealth/glyph-cluster:free", "name": "Glyph Cluster",
				"context_window": 200000, "default_max_tokens": 64000, "can_reason": true,
			}},
		}
		out, err := json.MarshalIndent(cfg, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, out, 0o600))
	}
}

// TestAccountLoginStoresAPlainAPIKey covers the Command Code flow: the
// browser sign-in mints a non-expiring API key, which must be stored as a
// plain string credential (not an OAuth token that the agent would try to
// refresh).
func TestAccountLoginStoresAPlainAPIKey(t *testing.T) {
	h := newHarness(t, seedCommandCodeProvider(t))
	h.gw.logins.supported = func(string) bool { return true }
	h.gw.logins.start = func(context.Context, string) (*accountlogin.Session, error) {
		s := accountlogin.NewSession("https://example.test/auth", "", func(context.Context, func(string)) (*oauth.Token, error) {
			return &oauth.Token{AccessToken: "synthetic"}, nil
		})
		s.APIKey = "cc-key-123"
		return s, nil
	}

	b := h.signIn()
	ws := b.open(h.project)
	path := "/api/workspaces/" + ws.ID + "/providers/commandcode/login"

	require.Equal(t, http.StatusOK, b.json(http.MethodPost, path, map[string]any{}, nil))
	require.Eventually(t, func() bool {
		var now loginView
		b.json(http.MethodGet, path, nil, &now)
		return now.State == loginDone
	}, 10*time.Second, 20*time.Millisecond)

	data, err := os.ReadFile(config.GlobalConfigData())
	require.NoError(t, err)
	var saved struct {
		Providers map[string]struct {
			APIKey string       `json:"api_key"`
			OAuth  *oauth.Token `json:"oauth"`
		} `json:"providers"`
	}
	require.NoError(t, json.Unmarshal(data, &saved))
	require.Equal(t, "cc-key-123", saved.Providers["commandcode"].APIKey)
	require.Nil(t, saved.Providers["commandcode"].OAuth, "must not be stored as an OAuth token")
}
