package antigravity

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListAccountModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer token", r.Header.Get("Authorization"))
		switch {
		case r.URL.Path == "/v1internal:loadCodeAssist":
			_, _ = w.Write([]byte(`{"currentTier":{"id":"free-tier"}}`))
		case strings.Contains(r.Header.Get("User-Agent"), "antigravity/cli"):
			_, _ = w.Write([]byte(`{"models":{"gemini-4-hydrogen-low":{}}}`))
		default:
			_, _ = w.Write([]byte(`{"models":{"gemini-3.8-flash-low":{},"hidden":{"isInternal":true},"old-disabled":{}}}`))
		}
	}))
	defer server.Close()
	models, assist := modelsEndpoint, codeAssistEndpoint
	modelsEndpoint, codeAssistEndpoint = server.URL, server.URL
	defer func() { modelsEndpoint, codeAssistEndpoint = models, assist }()

	got, err := ListAccountModels(t.Context(), "token", "project")
	require.NoError(t, err)
	require.Equal(t, "free-tier", got.Tier)
	require.Equal(t, []string{"gemini-3.8-flash-low", "gemini-4-hydrogen-low"}, got.IDs)
}
