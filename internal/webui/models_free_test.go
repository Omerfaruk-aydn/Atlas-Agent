package webui

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

// TestBuildCatalogCarriesFreeFlag pins the app free-model search: the
// catalog must carry each model's Free flag so "free" queries match.
func TestBuildCatalogCarriesFreeFlag(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{Providers: csync.NewMap[string, config.ProviderConfig]()}
	cfg.Providers.Set("commandcode", config.ProviderConfig{
		ID:   "commandcode",
		Name: "Command Code",
		Models: []catwalk.Model{
			{ID: "meta/muse-ember-1.1:free", Name: "Muse Ember 1.1 (FREE)", Free: true},
			{ID: "deepseek/deepseek-v4-pro", Name: "DeepSeek V4 Pro"},
		},
	})

	cat := buildCatalog(cfg, nil)
	require.Len(t, cat.Providers, 1)
	found := false
	for _, m := range cat.Providers[0].Models {
		if m.ID == "meta/muse-ember-1.1:free" {
			found = true
			require.True(t, m.Free, "free flag must reach the browser catalog")
		}
		if m.ID == "deepseek/deepseek-v4-pro" {
			require.False(t, m.Free)
		}
	}
	require.True(t, found)
}
