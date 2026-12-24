package codex

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListModels(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/models", r.URL.Path)
		require.Equal(t, modelsClientVersion, r.URL.Query().Get("client_version"))
		require.Equal(t, "Bearer access", r.Header.Get("Authorization"))
		require.Equal(t, "chatgpt-account-1", r.Header.Get("chatgpt-account-id"))
		require.Equal(t, "codex_cli_rs", r.Header.Get("originator"))
		_, _ = w.Write([]byte(`{"models":[
			{"slug":"gpt-visible","visibility":"list","supported_in_api":true},
			{"slug":"gpt-hidden","visibility":"hide","supported_in_api":true},
			{"slug":"gpt-no-api","visibility":"list","supported_in_api":false},
			{"slug":"gpt-visible","visibility":"list"}
		]}`))
	}))
	defer srv.Close()

	ids, err := ListModels(t.Context(), srv.URL, "access", "chatgpt-account-1")
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-visible"}, ids)
}
