package config

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/env"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

func modelIDs(models []catwalk.Model) []string {
	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	return ids
}

func accountProvider(id string, ids ...string) ProviderConfig {
	p := ProviderConfig{
		ID:         id,
		OAuthToken: &oauth.Token{AccessToken: "access", RefreshToken: "refresh"},
	}
	for _, m := range ids {
		p.Models = append(p.Models, catwalk.Model{ID: m})
	}
	return p
}

func accountStore(t *testing.T, answer accountModels, err error) (*ConfigStore, *int) {
	t.Helper()
	calls := new(int)
	return &ConfigStore{
		globalDataPath: filepath.Join(t.TempDir(), "atlas.json"),
		accountModels: func(context.Context, string, string, oauth.Token, string) (accountModels, error) {
			*calls++
			return answer, err
		},
	}, calls
}

func TestRestrictToAccount(t *testing.T) {
	t.Parallel()
	antigravityCatalog := []string{"gemini-4-neon", "gemini-4-carbon", "gemini-4-hydrogen", "claude-opus-5-5"}
	for name, test := range map[string]struct {
		provider string
		catalog  []string
		answer   accountModels
		err      error
		want     []string
		narrowed bool
	}{
		"copilot student gets Auto only": {
			provider: "copilot",
			catalog:  []string{"claude-fable-5.1", "gpt-6-luna"},
			answer:   accountModels{AutoOnly: true},
			want:     []string{"auto"},
			narrowed: true,
		},
		"copilot paid plan keeps entitled models": {
			provider: "copilot",
			catalog:  []string{"claude-fable-5.1", "gpt-6-luna"},
			answer:   accountModels{Models: []string{"gpt-6-luna", "unlisted"}},
			want:     []string{"gpt-6-luna"},
			narrowed: true,
		},
		"copilot lookup failure keeps catalog": {
			provider: "copilot",
			catalog:  []string{"claude-fable-5.1", "gpt-6-luna"},
			err:      errors.New("offline"),
			want:     []string{"claude-fable-5.1", "gpt-6-luna"},
		},
		"copilot unmatched list keeps catalog": {
			provider: "copilot",
			catalog:  []string{"gpt-6-luna"},
			answer:   accountModels{Models: []string{"unlisted"}},
			want:     []string{"gpt-6-luna"},
		},
		"antigravity matches effort routes": {
			provider: "antigravity",
			catalog:  antigravityCatalog,
			answer:   accountModels{Models: []string{"gemini-4-hydrogen-low", "claude-opus-5-5"}, Tier: "g1-pro-tier"},
			want:     []string{"gemini-4-hydrogen", "claude-opus-5-5"},
			narrowed: true,
		},
		"antigravity free tier hides paid models": {
			provider: "antigravity",
			catalog:  antigravityCatalog,
			answer:   accountModels{Models: antigravityCatalog, Tier: "free-tier"},
			want:     []string{"gemini-4-hydrogen"},
			narrowed: true,
		},
		"antigravity free tier without a list": {
			provider: "antigravity",
			catalog:  antigravityCatalog,
			answer:   accountModels{Tier: "free-tier"},
			want:     []string{"gemini-4-hydrogen"},
			narrowed: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store, _ := accountStore(t, test.answer, test.err)
			provider := accountProvider(test.provider, test.catalog...)
			store.restrictToAccount(t.Context(), &provider, nil)
			require.Equal(t, test.want, modelIDs(provider.Models))
			require.Equal(t, test.narrowed, provider.AccountModels)
		})
	}
}

// TestRestrictToAccountCombinesTheAccounts: a free main account next to a
// Pro one still lists the Pro models, and each account's own list is kept
// so requests go only to accounts whose plan has the model.
func TestRestrictToAccountSupportsSubscriptionProviders(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"claude", "chatgpt", "grok-web", "muse"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			store, _ := accountStore(t, accountModels{Models: []string{"known-model", "brand-new-model"}}, nil)
			store.accountDiscovery = true
			providerCfg := accountProvider(provider, "known-model", "hidden-model")
			store.restrictToAccount(t.Context(), &providerCfg, nil)
			require.Equal(t, []string{"known-model", "brand-new-model"}, modelIDs(providerCfg.Models))
			require.True(t, providerCfg.AccountModels)
			require.Equal(t, []string{"known-model", "brand-new-model"}, providerCfg.AccountModelIDs[PrimaryAccountSlot])
		})
	}
}

func TestRestrictToAccountCombinesTheAccounts(t *testing.T) {
	t.Parallel()
	catalog := []string{"gemini-4-neon", "gemini-4-carbon", "gemini-4-hydrogen", "gpt-oss-120b"}
	store := &ConfigStore{
		globalDataPath: filepath.Join(t.TempDir(), "atlas.json"),
		accountModels: func(_ context.Context, _, _ string, token oauth.Token, _ string) (accountModels, error) {
			switch token.RefreshToken {
			case "pro":
				return accountModels{Models: catalog, Tier: "g1-pro-tier"}, nil
			case "free":
				return accountModels{Models: catalog, Tier: "free-tier"}, nil
			}
			return accountModels{}, errors.New("offline")
		},
	}
	provider := accountProvider("antigravity", catalog...)
	provider.OAuthToken = &oauth.Token{AccessToken: "a", RefreshToken: "free", PlanType: "free-tier"}
	provider.Accounts = map[string]ProviderAccount{
		"account-2": {OAuthToken: &oauth.Token{AccessToken: "b", RefreshToken: "pro", PlanType: "g1-pro-tier"}},
		"account-3": {OAuthToken: &oauth.Token{AccessToken: "c", RefreshToken: "unknown"}, Disable: true},
	}
	store.restrictToAccount(t.Context(), &provider, nil)

	require.Equal(t, catalog, modelIDs(provider.Models), "the Pro account's models stay listed, in catalog order")
	require.True(t, provider.AccountModels)
	require.Equal(t, map[string][]string{
		PrimaryAccountSlot: {"gemini-4-hydrogen", "gpt-oss-120b"},
		"account-2":        catalog,
	}, provider.AccountModelIDs)
	require.False(t, provider.AccountAllows(PrimaryAccountSlot, "gemini-4-carbon"))
	require.True(t, provider.AccountAllows("account-2", "gemini-4-carbon"))
	require.True(t, provider.AccountAllows("account-9", "gemini-4-carbon"), "an unknown account may use every model")
}

func TestRestrictToAccountKeepsDeclaredModelsAndCaches(t *testing.T) {
	t.Parallel()
	store, calls := accountStore(t, accountModels{AutoOnly: true}, nil)
	declared := []catwalk.Model{{ID: "mine"}}
	for range 2 {
		provider := accountProvider("copilot", "mine", "gpt-6-luna")
		store.restrictToAccount(t.Context(), &provider, declared)
		require.Equal(t, []string{"auto", "mine"}, modelIDs(provider.Models))
	}
	require.Equal(t, 1, *calls)

	// A restarted process reads the saved answer instead of asking again.
	restarted := &ConfigStore{globalDataPath: store.globalDataPath, accountModels: store.accountModels}
	provider := accountProvider("copilot", "gpt-6-luna")
	restarted.restrictToAccount(t.Context(), &provider, nil)
	require.Equal(t, []string{"auto"}, modelIDs(provider.Models))
	require.Equal(t, 1, *calls)
}

func TestAccountSelectionFallsBackToAnEntitledModel(t *testing.T) {
	t.Parallel()
	known := []catwalk.Provider{{
		ID:                  catwalk.InferenceProviderCopilot,
		APIKey:              "key",
		APIEndpoint:         "https://api.githubcopilot.com",
		DefaultLargeModelID: "claude-fable-5.1",
		DefaultSmallModelID: "gpt-6-luna",
		Models:              []catwalk.Model{{ID: "claude-fable-5.1"}, {ID: "gpt-6-luna"}},
	}}
	cfg := &Config{
		Models: map[SelectedModelType]SelectedModel{
			SelectedModelTypeLarge: {Provider: "copilot", Model: "claude-fable-5.1"},
		},
	}
	cfg.setDefaults(t.TempDir(), "")
	cfg.Providers.Set("copilot", ProviderConfig{
		APIKey:     "key",
		OAuthToken: &oauth.Token{AccessToken: "key", RefreshToken: "refresh"},
	})
	store, _ := accountStore(t, accountModels{AutoOnly: true}, nil)
	store.config = cfg
	environment := env.NewFromMap(map[string]string{})
	require.NoError(t, cfg.configureProviders(t.Context(), store, environment, NewShellVariableResolver(environment), known))

	resolved, err := resolveSelectedModels(cfg, known)
	require.NoError(t, err)
	require.True(t, resolved.LargeFallback)
	require.Equal(t, "auto", resolved.Large.Model)
	require.Equal(t, "auto", resolved.Small.Model)
}
