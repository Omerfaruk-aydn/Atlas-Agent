package muse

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
		require.Equal(t, "2023-06-01", r.Header.Get("anthropic-version"))
		_, _ = w.Write([]byte(`{"data":[{"id":"muse-wonder-1.0"},{"id":"muse-spark-new"}],"has_more":false}`))
	}))
	defer srv.Close()

	ids, err := ListModels(t.Context(), srv.URL, "access")
	require.NoError(t, err)
	require.Equal(t, []string{"muse-wonder-1.0", "muse-spark-new"}, ids)
}
