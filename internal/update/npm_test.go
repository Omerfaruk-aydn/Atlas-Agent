package update

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLatestNPMVersion(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/@atlas-coder/atlas-agent", r.URL.EscapedPath())
		require.Equal(t, "application/vnd.npm.install-v1+json", r.Header.Get("Accept"))
		_ = json.NewEncoder(w).Encode(map[string]any{"dist-tags": map[string]string{"latest": "0.23.4"}})
	}))
	defer server.Close()

	version, err := LatestNPMVersion(t.Context(), server.URL)
	require.NoError(t, err)
	require.Equal(t, "0.23.4", version)
}

func TestLatestNPMVersionReportsRegistryErrors(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	_, err := LatestNPMVersion(t.Context(), server.URL)
	require.ErrorContains(t, err, "status 404")
}

func TestNPMRegistryHonoursEnvironment(t *testing.T) {
	t.Setenv("NPM_CONFIG_REGISTRY", "https://registry.example.com///")
	require.Equal(t, "https://registry.example.com", NPMRegistry())
}
