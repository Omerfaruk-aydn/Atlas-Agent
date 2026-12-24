package grok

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
		require.Equal(t, "/v1/models", r.URL.Path)
		require.Equal(t, "Bearer access", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"grok-a"},{"id":"grok-b"},{"id":"grok-a"}]}`))
	}))
	defer srv.Close()

	ids, err := ListModels(t.Context(), srv.URL+"/v1", "access")
	require.NoError(t, err)
	require.Equal(t, []string{"grok-a", "grok-b"}, ids)
}
