package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func newProviderTestCmd(t *testing.T, dataDir string) *cobra.Command {
	t.Helper()
	c := &cobra.Command{RunE: runProviderTest}
	c.Flags().String("data-dir", dataDir, "")
	c.Flags().Bool("debug", false, "")
	c.SetContext(t.Context())
	return c
}

// TestProviderTestUnknownProvider exercises runProviderTest's own logic:
// resolving a name against the loaded config and reporting clearly when it
// is not there. It needs no provider configured and no network access.
func TestProviderTestUnknownProvider(t *testing.T) {
	dataDir := t.TempDir()
	c := newProviderTestCmd(t, dataDir)

	err := c.RunE(c, []string{"no-such-provider"})

	require.Error(t, err)
	require.Contains(t, err.Error(), "no provider named")
}

// The rest of runProviderTest is three lines of glue over
// ProviderConfig.TestConnection, which is pre-existing and does the actual
// network round-trip; these tests exercise that call directly against a
// local server rather than re-deriving CLI-level fixtures for it.

func TestProviderConnectionSucceedsOn200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	providerCfg := config.ProviderConfig{
		ID:      "local",
		Type:    catwalk.TypeOpenAICompat,
		BaseURL: server.URL,
		APIKey:  "test-key",
	}

	require.NoError(t, providerCfg.TestConnection(config.IdentityResolver()))
}

func TestProviderConnectionFailsOn401(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)

	providerCfg := config.ProviderConfig{
		ID:      "local",
		Type:    catwalk.TypeOpenAICompat,
		BaseURL: server.URL,
		APIKey:  "wrong-key",
	}

	require.Error(t, providerCfg.TestConnection(config.IdentityResolver()))
}

func TestProviderTestAllReportsEachOne(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ok.Close)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(bad.Close)

	dataDir := t.TempDir()
	cfg, err := config.Init(dataDir, dataDir, false)
	require.NoError(t, err)
	cfg.Config().Providers.Set("good", config.ProviderConfig{ID: "good", Type: catwalk.TypeOpenAICompat, BaseURL: ok.URL, APIKey: "k"})
	cfg.Config().Providers.Set("bad", config.ProviderConfig{ID: "bad", Type: catwalk.TypeOpenAICompat, BaseURL: bad.URL, APIKey: "k"})
	cfg.Config().Providers.Set("disabled", config.ProviderConfig{ID: "disabled", Type: catwalk.TypeOpenAICompat, BaseURL: bad.URL, Disable: true})

	c := &cobra.Command{}
	var out bytes.Buffer
	c.SetOut(&out)

	err = testAllProviders(c, cfg)

	require.Error(t, err, "one of the two enabled providers failed, so the run as a whole failed")
	require.Contains(t, out.String(), "good: ok")
	require.Contains(t, out.String(), "bad: failed")
	require.NotContains(t, out.String(), "disabled", "a disabled provider is not tested")
}

func TestProviderTestAllSucceedsWhenEveryoneIsHealthy(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ok.Close)

	dataDir := t.TempDir()
	cfg, err := config.Init(dataDir, dataDir, false)
	require.NoError(t, err)
	cfg.Config().Providers.Set("good", config.ProviderConfig{ID: "good", Type: catwalk.TypeOpenAICompat, BaseURL: ok.URL, APIKey: "k"})
	// The embedded catalog may contribute keyless providers (e.g. OpenCode
	// Zen free tier); this test is about the one healthy mock server, so
	// disable every other enabled provider instead of probing the network.
	var others []string
	for id, p := range cfg.Config().Providers.Seq2() {
		if id != "good" && !p.Disable {
			others = append(others, id)
		}
	}
	for _, id := range others {
		if p, ok := cfg.Config().Providers.Get(id); ok {
			p.Disable = true
			cfg.Config().Providers.Set(id, p)
		}
	}

	c := &cobra.Command{}
	var out bytes.Buffer
	c.SetOut(&out)

	require.NoError(t, testAllProviders(c, cfg))
}

func TestProviderListShowsKeyStatus(t *testing.T) {
	dataDir := t.TempDir()
	cfg, err := config.Init(dataDir, dataDir, false)
	require.NoError(t, err)
	cfg.Config().Providers.Set("keyed", config.ProviderConfig{
		ID: "keyed", Type: catwalk.TypeOpenAICompat, APIKey: "sk-abc",
		Models: []catwalk.Model{{ID: "m1"}, {ID: "m2"}},
	})
	cfg.Config().Providers.Set("keyless", config.ProviderConfig{
		ID: "keyless", Type: catwalk.TypeOpenAICompat,
	})
	cfg.Config().Providers.Set("off", config.ProviderConfig{
		ID: "off", Type: catwalk.TypeOpenAICompat, APIKey: "sk-abc", Disable: true,
	})

	c := &cobra.Command{}
	var out bytes.Buffer
	c.SetOut(&out)

	require.NoError(t, listProviders(c, cfg))

	require.Contains(t, out.String(), "keyed (openai-compat): 2 models, API key set")
	require.Contains(t, out.String(), "keyless (openai-compat): 0 models, no API key")
	require.Contains(t, out.String(), "off (openai-compat): 0 models, disabled")
}

func TestProviderListJSON(t *testing.T) {
	providerListJSON = true
	t.Cleanup(func() { providerListJSON = false })

	dataDir := t.TempDir()
	cfg, err := config.Init(dataDir, dataDir, false)
	require.NoError(t, err)
	for name := range cfg.Config().Providers.Seq2() {
		cfg.Config().Providers.Del(name)
	}
	cfg.Config().Providers.Set("keyed", config.ProviderConfig{
		ID: "keyed", Type: catwalk.TypeOpenAICompat, APIKey: "sk-abc",
		Models: []catwalk.Model{{ID: "m1"}, {ID: "m2"}},
	})

	c := &cobra.Command{}
	var out bytes.Buffer
	c.SetOut(&out)

	require.NoError(t, listProviders(c, cfg))

	var got []jsonProvider
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Equal(t, []jsonProvider{
		{Name: "keyed", Type: "openai-compat", Models: 2, Status: "API key set"},
	}, got)
}

func TestProviderListEmpty(t *testing.T) {
	c := &cobra.Command{}
	var out bytes.Buffer
	c.SetOut(&out)

	cfg, err := config.Init(t.TempDir(), t.TempDir(), false)
	require.NoError(t, err)
	// Clear whatever the embedded catalog seeded so the empty-state
	// message is actually exercised.
	for name := range cfg.Config().Providers.Seq2() {
		cfg.Config().Providers.Del(name)
	}

	require.NoError(t, listProviders(c, cfg))
	require.Contains(t, out.String(), "No providers configured.")
}
