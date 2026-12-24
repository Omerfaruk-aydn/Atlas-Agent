package claude

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListModels(t *testing.T) {
	t.Parallel()
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/models", r.URL.Path)
		require.Equal(t, "Bearer access", r.Header.Get("Authorization"))
		require.Equal(t, anthropicBeta, r.Header.Get("anthropic-beta"))
		require.Equal(t, "2023-06-01", r.Header.Get("anthropic-version"))
		require.Contains(t, r.Header.Get("User-Agent"), "claude-cli/")
		requests++
		if r.URL.Query().Get("after_id") == "" {
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-known"}],"has_more":true,"last_id":"claude-known"}`))
			return
		}
		require.Equal(t, "claude-known", r.URL.Query().Get("after_id"))
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-known"},{"id":"claude-new"}],"has_more":false}`))
	}))
	defer srv.Close()

	ids, err := ListModels(t.Context(), srv.URL+"/v1", "access")
	require.NoError(t, err)
	require.Equal(t, []string{"claude-known", "claude-new"}, ids)
	require.Equal(t, 2, requests)
}

func TestListModelsRequiresToken(t *testing.T) {
	t.Parallel()
	_, err := ListModels(t.Context(), "https://api.anthropic.com", "")
	require.Error(t, err)
}
