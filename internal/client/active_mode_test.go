package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func TestGetActiveMode(t *testing.T) {
	t.Parallel()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/workspaces/ws-1/agent", r.URL.Path)
		mode := "debug"
		switch r.URL.Query().Get("session_id") {
		case "s1":
			mode = "security"
		case "s2":
			mode = ""
		}
		_ = json.NewEncoder(w).Encode(proto.AgentInfo{IsReady: true, ActiveMode: mode})
	}))
	t.Cleanup(ts.Close)

	addr := strings.TrimPrefix(ts.URL, "http://")
	cli, err := NewClient(t.TempDir(), "tcp", addr)
	require.NoError(t, err)

	gotDefault, err := cli.GetActiveMode(t.Context(), "ws-1", "")
	require.NoError(t, err)
	require.Equal(t, "debug", gotDefault)

	gotS1, err := cli.GetActiveMode(t.Context(), "ws-1", "s1")
	require.NoError(t, err)
	require.Equal(t, "security", gotS1)

	gotS2, err := cli.GetActiveMode(t.Context(), "ws-1", "s2")
	require.NoError(t, err)
	require.Equal(t, "", gotS2)
}
