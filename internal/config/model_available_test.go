package config

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

// TestIsModelAvailableRequiresCredential pins the fix for the silent
// switch to an unusable provider: a model that exists in the catalog
// but whose provider has no credential (meta-api without
// MODEL_API_KEY) must not be reported available, or session restore
// switches the user onto it and every turn fails with an auth error.
func TestIsModelAvailableRequiresCredential(t *testing.T) {
	t.Parallel()

	cfg := &Config{}
	cfg.Providers = csync.NewMap[string, ProviderConfig]()
	cfg.Providers.Set("meta-api", ProviderConfig{
		ID:     "meta-api",
		Models: []catwalk.Model{{ID: "muse-spark-1.3-contributor"}},
	})
	require.False(t, cfg.IsModelAvailable("meta-api", "muse-spark-1.3-contributor"),
		"catalog model without any credential is not available")

	cfg.Providers.Set("meta-api", ProviderConfig{
		ID:     "meta-api",
		APIKey: "$MODEL_API_KEY",
		Models: []catwalk.Model{{ID: "muse-spark-1.3-contributor"}},
	})
	require.True(t, cfg.IsModelAvailable("meta-api", "muse-spark-1.3-contributor"),
		"with a credential configured the same model is available")

	require.False(t, cfg.IsModelAvailable("meta-api", "no-such-model"))
	require.False(t, cfg.IsModelAvailable("no-such-provider", "muse-spark-1.3-contributor"))

	// Credential presence is the gate, regardless of provider type:
	// a credentialed muse/OAuth provider counts as available (its
	// billing state is a runtime matter, handled by plan fallbacks),
	// while the same provider without any credential does not.
	cfg.Providers.Set("muse", ProviderConfig{
		ID:     "muse",
		Type:   catwalk.TypeMuse,
		APIKey: "minted-key",
		Models: []catwalk.Model{{ID: "muse-spark-1.3-contributor"}},
	})
	require.True(t, cfg.IsModelAvailable("muse", "muse-spark-1.3-contributor"),
		"credentialed provider of any type is available")
}
