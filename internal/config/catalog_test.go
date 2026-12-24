package config

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/env"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelcatalog"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

func TestCatalogOptionResolution(t *testing.T) {
	// Not parallel: mutates environment variables.
	globalDir := t.TempDir()
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", globalDir)
	t.Setenv("ATLAS_CATALOG_URL", "")
	t.Setenv("ATLAS_CATALOG_DISCOVER", "")

	cfg := &Config{Options: &Options{}}
	require.Empty(t, cfg.CatalogRemoteURL(), "tests never contact the network by default")
	require.False(t, cfg.CatalogDiscoveryEnabled(), "test binaries do not probe providers by default")
	require.Equal(t, 24*time.Hour, cfg.catalogTTL())
	require.Equal(t, 8*time.Second, cfg.catalogTimeout())
	require.Equal(t, 12*time.Hour, cfg.catalogDiscoveryTTL())
	require.Equal(t, filepath.Join(globalDir, "catalog"), CatalogCacheDir())

	// Explicit catalog block opts a test/dev process in.
	cfg.Options.Catalog = &CatalogOptions{URL: "https://catalog.example/c.json", TTLHours: 3, TimeoutSeconds: 4, DiscoveryTTLHours: 6}
	require.Equal(t, "https://catalog.example/c.json", cfg.CatalogRemoteURL())
	require.True(t, cfg.CatalogDiscoveryEnabled())
	require.Equal(t, 3*time.Hour, cfg.catalogTTL())
	require.Equal(t, 4*time.Second, cfg.catalogTimeout())
	require.Equal(t, 6*time.Hour, cfg.catalogDiscoveryTTL())

	// Environment URL wins over the option and supports an explicit off switch.
	t.Setenv("ATLAS_CATALOG_URL", "https://env.example/c.json")
	require.Equal(t, "https://env.example/c.json", cfg.CatalogRemoteURL())
	t.Setenv("ATLAS_CATALOG_URL", "off")
	require.Empty(t, cfg.CatalogRemoteURL())

	// Disable switches.
	t.Setenv("ATLAS_CATALOG_URL", "")
	cfg.Options.Catalog = &CatalogOptions{URL: "https://catalog.example/c.json", DisableRemote: true, DisableDiscovery: true}
	require.Empty(t, cfg.CatalogRemoteURL())
	require.False(t, cfg.CatalogDiscoveryEnabled())

	// Discovery env opt-out.
	cfg.Options.Catalog = &CatalogOptions{}
	t.Setenv("ATLAS_CATALOG_DISCOVER", "off")
	require.False(t, cfg.CatalogDiscoveryEnabled())
}

func catalogTestGlobalDir(t *testing.T) string {
	t.Helper()
	globalDir := t.TempDir()
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", globalDir)
	return globalDir
}

func TestApplyLiveCatalogAppliesLocalOverrides(t *testing.T) {
	catalogTestGlobalDir(t)
	cfg := &Config{Options: &Options{Catalog: &CatalogOptions{DisableRemote: true}}}
	dir := CatalogCacheDir()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	overrideDoc := modelcatalog.Document{
		SchemaVersion: modelcatalog.CurrentSchemaVersion,
		Providers: map[string]modelcatalog.Provider{
			"openai": {
				Models: []catwalk.Model{
					{ID: "gpt-local", Name: "GPT Local", ContextWindow: 300000, DefaultMaxTokens: 32768},
					{ID: "gpt-old", Name: "GPT Old", ContextWindow: 1000, DefaultMaxTokens: 100},
				},
				DisabledModels: []string{"gpt-old"},
			},
		},
	}
	require.NoError(t, modelcatalog.SaveDocument(filepath.Join(dir, modelcatalog.OverridesFileName), overrideDoc))

	base := []catwalk.Provider{{
		ID:     "openai",
		Name:   "OpenAI",
		Models: []catwalk.Model{{ID: "gpt-old"}, {ID: "gpt-curated"}},
	}}
	got := applyLiveCatalog(context.Background(), cfg, base)
	require.Len(t, got, 1)
	var ids []string
	for _, m := range got[0].Models {
		ids = append(ids, m.ID)
	}
	require.Equal(t, []string{"gpt-curated", "gpt-local"}, ids)
	require.Equal(t, "OpenAI", got[0].Name, "overrides cannot add providers or change identity")
}

func TestApplyLiveCatalogFetchesRemoteAndThenLocalWins(t *testing.T) {
	globalDir := catalogTestGlobalDir(t)
	remoteDoc := modelcatalog.Document{
		SchemaVersion: modelcatalog.CurrentSchemaVersion,
		Revision:      "remote-rev",
		Providers: map[string]modelcatalog.Provider{
			"openai": {Models: []catwalk.Model{{ID: "gpt-remote", Name: "Remote Name", ContextWindow: 200000, DefaultMaxTokens: 16384}}},
		},
	}
	body, err := json.Marshal(remoteDoc)
	require.NoError(t, err)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	t.Setenv("ATLAS_CATALOG_URL", srv.URL)

	cfg := &Config{Options: &Options{Catalog: &CatalogOptions{TTLHours: 1, TimeoutSeconds: 2}}}
	base := []catwalk.Provider{{ID: "openai", Models: []catwalk.Model{{ID: "gpt-embedded"}}}}
	got := applyLiveCatalog(context.Background(), cfg, base)
	require.Len(t, got[0].Models, 2)
	require.Equal(t, "gpt-embedded", got[0].Models[0].ID)
	require.Equal(t, "gpt-remote", got[0].Models[1].ID)
	require.Equal(t, int32(1), hits.Load())

	dir := CatalogCacheDir()
	_, err = os.Stat(filepath.Join(dir, modelcatalog.RemoteFileName))
	require.NoError(t, err)
	require.Equal(t, filepath.Join(globalDir, "catalog"), dir)

	localDoc := modelcatalog.Document{
		SchemaVersion: modelcatalog.CurrentSchemaVersion,
		Providers: map[string]modelcatalog.Provider{
			"openai": {Models: []catwalk.Model{{ID: "gpt-remote", Name: "Local Name", ContextWindow: 200000, DefaultMaxTokens: 16384}}},
		},
	}
	require.NoError(t, modelcatalog.SaveDocument(filepath.Join(dir, modelcatalog.OverridesFileName), localDoc))
	got = applyLiveCatalog(context.Background(), cfg, base)
	require.Len(t, got[0].Models, 2)
	require.Equal(t, "Local Name", got[0].Models[1].Name, "local overrides apply after the remote catalog")
	require.Equal(t, int32(1), hits.Load(), "fresh cache avoids another remote request")
}

func TestApplyLiveCatalogAppliesUpstreamMetadata(t *testing.T) {
	catalogTestGlobalDir(t)
	payload := map[string]any{
		"alibaba-token-plan": map[string]any{
			"id": "alibaba-token-plan",
			"models": map[string]any{
				"deepseek-v4.1-flash-1214": map[string]any{
					"id": "deepseek-v4.1-flash-1214", "name": "DeepSeek V4.1 Flash 1214",
					"reasoning": true, "attachment": true,
					"reasoning_options": []map[string]any{
						{"type": "toggle"},
						{"type": "effort", "values": []string{"low", "high", "max"}},
					},
					"limit": map[string]any{"context": 1000000, "output": 384000},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	t.Setenv("ATLAS_CATALOG_URL", "off")
	t.Setenv("ATLAS_CATALOG_UPSTREAM_URL", srv.URL)

	cfg := &Config{Options: &Options{Catalog: &CatalogOptions{}}}
	base := []catwalk.Provider{{
		ID:     "alibaba-token-plan-sgp",
		Models: []catwalk.Model{{ID: "deepseek-v4.1-flash-1214", ContextWindow: 128000, DefaultMaxTokens: 4096}},
	}}
	got := applyLiveCatalog(context.Background(), cfg, base)
	require.Len(t, got, 1)
	byID := map[string]catwalk.Model{}
	for _, m := range got[0].Models {
		byID[m.ID] = m
	}
	model := byID["deepseek-v4.1-flash-1214"]
	require.Equal(t, int64(1000000), model.ContextWindow)
	require.Equal(t, int64(384000), model.DefaultMaxTokens)
	require.True(t, model.CanReason)
	require.Equal(t, []string{"low", "high", "max"}, model.ReasoningLevels)
	require.Equal(t, "high", model.DefaultReasoningEffort)
	require.True(t, model.SupportsImages)
}

func TestApplyLiveCatalogInvalidRemoteKeepsEmbeddedFloor(t *testing.T) {
	catalogTestGlobalDir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"schema_version":1,"providers":{"openai":{"models":[{"id":"bad model"}]}}}`))
	}))
	defer srv.Close()
	t.Setenv("ATLAS_CATALOG_URL", srv.URL)
	cfg := &Config{Options: &Options{Catalog: &CatalogOptions{TimeoutSeconds: 2}}}
	base := []catwalk.Provider{{ID: "openai", Models: []catwalk.Model{{ID: "keep"}}}}
	got := applyLiveCatalog(context.Background(), cfg, base)
	require.Equal(t, []catwalk.Model{{ID: "keep"}}, got[0].Models)
	require.True(t, strings.Contains(modelcatalog.LoadRemoteMeta(CatalogCacheDir()).LastError, "whitespace"))
}

func TestRestrictToAccountDiscoversAccountListedModels(t *testing.T) {
	globalDir := catalogTestGlobalDir(t)
	store := &ConfigStore{
		globalDataPath:   filepath.Join(globalDir, "atlas.json"),
		accountDiscovery: true,
		accountModels: func(context.Context, string, string, oauth.Token, string) (accountModels, error) {
			return accountModels{Models: []string{"gpt-known", "gpt-brand-new"}}, nil
		},
	}
	provider := accountProvider("copilot", "gpt-known", "gpt-old")
	store.restrictToAccount(t.Context(), &provider, nil)
	require.Equal(t, []string{"gpt-known", "gpt-brand-new"}, modelIDs(provider.Models))
	require.True(t, provider.AccountModels)
	require.Equal(t, []string{"gpt-known", "gpt-brand-new"}, provider.AccountModelIDs[PrimaryAccountSlot])
	fresh := provider.Models[1]
	require.Equal(t, int64(128000), fresh.ContextWindow)
	require.Equal(t, int64(16384), fresh.DefaultMaxTokens)

	// Explicit discover_models: false opts a provider out even when the
	// global switch is on.
	disabled := false
	provider = accountProvider("copilot", "gpt-known", "gpt-old")
	provider.AutoDiscoverModels = &disabled
	store.restrictToAccount(t.Context(), &provider, nil)
	require.Equal(t, []string{"gpt-known"}, modelIDs(provider.Models))
}

func TestRestrictToAccountDiscoversAntigravityRoutes(t *testing.T) {
	globalDir := catalogTestGlobalDir(t)
	store := &ConfigStore{
		globalDataPath:   filepath.Join(globalDir, "atlas.json"),
		accountDiscovery: true,
		accountModels: func(context.Context, string, string, oauth.Token, string) (accountModels, error) {
			return accountModels{Models: []string{"gemini-old-low", "gemini-5-new-high"}, Tier: "g1-pro-tier"}, nil
		},
	}
	provider := accountProvider("antigravity", "gemini-old")
	store.restrictToAccount(t.Context(), &provider, nil)
	require.Equal(t, []string{"gemini-old", "gemini-5-new"}, modelIDs(provider.Models))
}

func TestKnownProviderDiscoveryHidesAndRestoresMissingModels(t *testing.T) {
	globalDir := catalogTestGlobalDir(t)
	t.Setenv("ATLAS_TEST_CATALOG_KEY", "secret")
	var omitRetiring atomic.Bool
	omitRetiring.Store(true)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if omitRetiring.Load() {
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-existing","context_window":1000,"max_completion_tokens":100}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":"gpt-existing","context_window":1000,"max_completion_tokens":100},
			{"id":"gpt-retiring","context_window":2000,"max_completion_tokens":200}
		]}`))
	}))
	defer srv.Close()

	environment := env.NewFromMap(map[string]string{"ATLAS_TEST_CATALOG_KEY": "secret"})
	resolver := NewShellVariableResolver(environment)
	known := []catwalk.Provider{{
		ID:                  "openai",
		Name:                "OpenAI",
		Type:                catwalk.TypeOpenAI,
		APIKey:              "$ATLAS_TEST_CATALOG_KEY",
		APIEndpoint:         srv.URL,
		DefaultLargeModelID: "gpt-existing",
		DefaultSmallModelID: "gpt-existing",
		Models: []catwalk.Model{
			{ID: "gpt-existing", Name: "Existing", ContextWindow: 1000, DefaultMaxTokens: 100},
			{ID: "gpt-retiring", Name: "Retiring", ContextWindow: 2000, DefaultMaxTokens: 200},
		},
	}}
	loadConfig := func() *Config {
		cfg := &Config{}
		cfg.setDefaults(t.TempDir(), t.TempDir())
		cfg.Options.Catalog = &CatalogOptions{DiscoveryTTLHours: 12}
		store := &ConfigStore{
			config:           cfg,
			workingDir:       t.TempDir(),
			globalDataPath:   filepath.Join(globalDir, "atlas.json"),
			accountDiscovery: true,
		}
		require.NoError(t, cfg.configureProviders(t.Context(), store, environment, resolver, known))
		return cfg
	}
	staleDiscoveryCache := func() {
		path := modelcatalog.DiscoveryPath(CatalogCacheDir())
		entries, err := modelcatalog.LoadDiscoveryFile(path)
		require.NoError(t, err)
		for key, entry := range entries {
			entry.FetchedAt = time.Now().Add(-13 * time.Hour)
			entries[key] = entry
		}
		data, err := json.Marshal(modelcatalog.DiscoveryFile{
			SchemaVersion: modelcatalog.CurrentSchemaVersion,
			Entries:       entries,
		})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0o600))
	}

	// The first omitting listing is not enough to remove a curated model.
	cfg := loadConfig()
	pc, ok := cfg.Providers.Get("openai")
	require.True(t, ok)
	require.Equal(t, []string{"gpt-existing", "gpt-retiring"}, modelIDs(pc.Models))
	require.Equal(t, int32(1), requests.Load())

	// A second consecutive listing without gpt-retiring hides it.
	staleDiscoveryCache()
	cfg = loadConfig()
	pc, ok = cfg.Providers.Get("openai")
	require.True(t, ok)
	require.Equal(t, []string{"gpt-existing"}, modelIDs(pc.Models))
	require.Equal(t, int32(2), requests.Load())

	// The fresh cache applies the hidden decision without another request.
	cfg = loadConfig()
	pc, ok = cfg.Providers.Get("openai")
	require.True(t, ok)
	require.Equal(t, []string{"gpt-existing"}, modelIDs(pc.Models))
	require.Equal(t, int32(2), requests.Load())

	// A later listing that reports the model again restores it.
	omitRetiring.Store(false)
	staleDiscoveryCache()
	cfg = loadConfig()
	pc, ok = cfg.Providers.Get("openai")
	require.True(t, ok)
	require.Equal(t, []string{"gpt-existing", "gpt-retiring"}, modelIDs(pc.Models))
	require.Equal(t, int32(3), requests.Load())
}

func TestKnownProviderDiscoveryKeepsUserDeclaredModels(t *testing.T) {
	globalDir := catalogTestGlobalDir(t)
	t.Setenv("ATLAS_TEST_CATALOG_KEY", "secret")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-existing","context_window":1000,"max_completion_tokens":100}]}`))
	}))
	defer srv.Close()

	environment := env.NewFromMap(map[string]string{"ATLAS_TEST_CATALOG_KEY": "secret"})
	resolver := NewShellVariableResolver(environment)
	known := []catwalk.Provider{{
		ID:                  "openai",
		Name:                "OpenAI",
		Type:                catwalk.TypeOpenAI,
		APIKey:              "$ATLAS_TEST_CATALOG_KEY",
		APIEndpoint:         srv.URL,
		DefaultLargeModelID: "gpt-existing",
		DefaultSmallModelID: "gpt-existing",
		Models: []catwalk.Model{
			{ID: "gpt-existing", Name: "Existing", ContextWindow: 1000, DefaultMaxTokens: 100},
			{ID: "gpt-retiring", Name: "Retiring", ContextWindow: 2000, DefaultMaxTokens: 200},
		},
	}}
	loadConfig := func() *Config {
		cfg := &Config{}
		cfg.setDefaults(t.TempDir(), t.TempDir())
		cfg.Options.Catalog = &CatalogOptions{DiscoveryTTLHours: 1}
		cfg.Providers.Set("openai", ProviderConfig{
			Models: []catwalk.Model{{ID: "gpt-retiring", Name: "Pinned"}},
		})
		store := &ConfigStore{
			config:           cfg,
			workingDir:       t.TempDir(),
			globalDataPath:   filepath.Join(globalDir, "atlas.json"),
			accountDiscovery: true,
		}
		require.NoError(t, cfg.configureProviders(t.Context(), store, environment, resolver, known))
		return cfg
	}
	ageCache := func() {
		path := modelcatalog.DiscoveryPath(CatalogCacheDir())
		entries, err := modelcatalog.LoadDiscoveryFile(path)
		require.NoError(t, err)
		for key, entry := range entries {
			entry.FetchedAt = time.Now().Add(-2 * time.Hour)
			entries[key] = entry
		}
		data, err := json.Marshal(modelcatalog.DiscoveryFile{
			SchemaVersion: modelcatalog.CurrentSchemaVersion,
			Entries:       entries,
		})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0o600))
	}

	for i := range 2 {
		if i > 0 {
			ageCache()
		}
		cfg := loadConfig()
		pc, ok := cfg.Providers.Get("openai")
		require.True(t, ok)
		require.Equal(t, []string{"gpt-retiring", "gpt-existing"}, modelIDs(pc.Models),
			"a model the user declared explicitly must not be hidden by discovery")
	}
}

func TestKnownProviderDiscoveryMergesAndCaches(t *testing.T) {
	globalDir := catalogTestGlobalDir(t)
	t.Setenv("ATLAS_TEST_CATALOG_KEY", "secret")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		require.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[
			{"id":"gpt-existing","context_window":1000,"max_completion_tokens":100},
			{"id":"gpt-fresh","context_window":256000,"max_completion_tokens":32000},
			{"id":"text-embedding-3-small"}
		]}`))
	}))
	defer srv.Close()

	cfg := &Config{}
	cfg.setDefaults(t.TempDir(), t.TempDir())
	cfg.Options.Catalog = &CatalogOptions{DiscoveryTTLHours: 12}
	known := []catwalk.Provider{{
		ID:                  "openai",
		Name:                "OpenAI",
		Type:                catwalk.TypeOpenAI,
		APIKey:              "$ATLAS_TEST_CATALOG_KEY",
		APIEndpoint:         srv.URL,
		DefaultLargeModelID: "gpt-existing",
		DefaultSmallModelID: "gpt-existing",
		Models:              []catwalk.Model{{ID: "gpt-existing", Name: "Existing", ContextWindow: 1000, DefaultMaxTokens: 100}},
	}}
	store := &ConfigStore{
		config:           cfg,
		workingDir:       t.TempDir(),
		globalDataPath:   filepath.Join(globalDir, "atlas.json"),
		accountDiscovery: true,
	}
	environment := env.NewFromMap(map[string]string{"ATLAS_TEST_CATALOG_KEY": "secret"})
	resolver := NewShellVariableResolver(environment)
	require.NoError(t, cfg.configureProviders(t.Context(), store, environment, resolver, known))

	pc, ok := cfg.Providers.Get("openai")
	require.True(t, ok)
	require.Equal(t, []string{"gpt-existing", "gpt-fresh"}, modelIDs(pc.Models))
	require.Equal(t, "Existing", pc.Models[0].Name, "curated metadata is preserved")
	require.Equal(t, int64(256000), pc.Models[1].ContextWindow)
	require.Equal(t, "gpt-fresh", pc.Models[1].Name)
	require.Equal(t, int32(1), requests.Load())

	entries, err := modelcatalog.LoadDiscoveryFile(modelcatalog.DiscoveryPath(CatalogCacheDir()))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	for _, entry := range entries {
		require.Equal(t, "openai", entry.ProviderID)
	}

	// A second configuration load reuses the fresh cache without probing.
	cfg2 := &Config{}
	cfg2.setDefaults(t.TempDir(), t.TempDir())
	cfg2.Options.Catalog = &CatalogOptions{DiscoveryTTLHours: 12}
	store2 := &ConfigStore{config: cfg2, workingDir: t.TempDir(), globalDataPath: filepath.Join(globalDir, "atlas.json")}
	require.NoError(t, cfg2.configureProviders(t.Context(), store2, environment, resolver, known))
	pc2, ok := cfg2.Providers.Get("openai")
	require.True(t, ok)
	require.Equal(t, []string{"gpt-existing", "gpt-fresh"}, modelIDs(pc2.Models))
	require.Equal(t, int32(1), requests.Load(), "fresh discovery cache avoids a second probe")
}
