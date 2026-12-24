package providers

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

// providerByID loads one embedded provider config by its id.
func providerByID(t testing.TB, id catwalk.InferenceProvider) catwalk.Provider {
	t.Helper()
	for _, entry := range catalogEntries() {
		if entry.id == id {
			return loadProviderFromConfig(entry.data)
		}
	}
	t.Fatalf("embedded provider %q not found", id)
	return catwalk.Provider{}
}
