package copilot

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func decodeModels(t *testing.T, data string) []Model {
	t.Helper()
	var models []Model
	require.NoError(t, json.Unmarshal([]byte(data), &models))
	return models
}

func TestEntitled(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		models string
		want   Entitlement
		ok     bool
	}{
		"paid plan": {
			models: `[
				{"id":"a","model_picker_enabled":true},
				{"id":"b","model_picker_enabled":true,"policy":{"state":"enabled"}},
				{"id":"c","model_picker_enabled":true,"policy":{"state":"unconfigured"}},
				{"id":"d","model_picker_enabled":false},
				{"id":"e","model_picker_enabled":true,"capabilities":{"type":"embeddings"}}]`,
			want: Entitlement{Models: []string{"a", "b"}},
			ok:   true,
		},
		"student plan has no picker": {
			models: `[{"id":"a","model_picker_enabled":false},{"id":"b","model_picker_enabled":false}]`,
			want:   Entitlement{AutoOnly: true},
			ok:     true,
		},
		"unknown listing":  {models: `[{"id":"a"}]`},
		"all unconfigured": {models: `[{"id":"a","model_picker_enabled":true,"policy":{"state":"disabled"}}]`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, ok := Entitled(decodeModels(t, test.models))
			require.Equal(t, test.ok, ok)
			require.Equal(t, test.want, got)
		})
	}
}

func TestAutoRouter(t *testing.T) {
	t.Parallel()
	var sessions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer token", r.Header.Get("Authorization"))
		require.NotEmpty(t, r.Header.Get("X-GitHub-Api-Version"))
		switch r.URL.Path {
		case "/models/session":
			sessions.Add(1)
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"auto_mode":{"model_hints":["auto"]}}`, string(body))
			_, _ = w.Write([]byte(`{"session_token":"s","selected_model":"messages-only","available_models":["responses-only"],"expires_at":` +
				strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10) + `}`))
		case "/models":
			_, _ = w.Write([]byte(`{"data":[
				{"id":"messages-only","supported_endpoints":["/v1/messages"]},
				{"id":"responses-only","supported_endpoints":["/responses"]}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	var router AutoRouter
	for range 2 {
		route, err := router.Route(t.Context(), server.Client(), server.URL, "token")
		require.NoError(t, err)
		require.Equal(t, "responses-only", route.Model)
		require.True(t, route.ResponsesOnly)
		require.Equal(t, "s", route.Headers["Copilot-Session-Token"])
	}
	require.Equal(t, int32(1), sessions.Load())
}

func TestAutoRouterReportsStatus(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	var router AutoRouter
	_, err := router.Route(t.Context(), server.Client(), server.URL, "token")
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
}
