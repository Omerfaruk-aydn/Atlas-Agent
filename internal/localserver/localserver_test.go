package localserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func TestParseHostURL(t *testing.T) {
	t.Parallel()

	u, err := ParseHostURL("tcp://127.0.0.1:8080/base")
	require.NoError(t, err)
	require.Equal(t, "tcp", u.Scheme)
	require.Equal(t, "127.0.0.1:8080", u.Host)
	require.Equal(t, "/base", u.Path)

	u, err = ParseHostURL("unix:///tmp/atlas.sock")
	require.NoError(t, err)
	require.Equal(t, "unix", u.Scheme)
	require.Equal(t, "/tmp/atlas.sock", u.Host)

	u, err = ParseHostURL("npipe:////./pipe/atlas.sock")
	require.NoError(t, err)
	require.Equal(t, "npipe", u.Scheme)
	require.Equal(t, "//./pipe/atlas.sock", u.Host)

	_, err = ParseHostURL("not-a-host")
	require.Error(t, err)
}

func TestReadToken_PrecedenceAndLoopbackFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", dir)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("ATLAS_SERVER_TOKEN", "")

	// No token file yet -> empty, no error.
	tok, err := ReadToken("tcp", "127.0.0.1:4321")
	require.NoError(t, err)
	require.Empty(t, tok)

	// Non-loopback host returns empty without touching disk.
	tok, err = ReadToken("tcp", "example.com:4321")
	require.NoError(t, err)
	require.Empty(t, tok)

	// Write a valid 64-hex loopback token file at TokenPath("4321").
	fileTok := strings.Repeat("ab", 32)
	p := TokenPath("4321")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(fileTok), 0o600))

	tok, err = ReadToken("tcp", "127.0.0.1:4321")
	require.NoError(t, err)
	require.Equal(t, fileTok, tok)

	// localhost resolves to the same port token file.
	tok, err = ReadToken("tcp", "localhost:4321")
	require.NoError(t, err)
	require.Equal(t, fileTok, tok)

	// ATLAS_SERVER_TOKEN takes precedence over the file.
	t.Setenv("ATLAS_SERVER_TOKEN", "env-override-token")
	tok, err = ReadToken("tcp", "127.0.0.1:4321")
	require.NoError(t, err)
	require.Equal(t, "env-override-token", tok)
}

func TestSwarmClient_RoundTrip(t *testing.T) {
	t.Setenv("ATLAS_SERVER_TOKEN", "secret-tok")

	var gotAuth string
	var gotStoppedWorker, gotSentMsg string
	var gotStoppedSwarm bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			_ = json.NewEncoder(w).Encode([]proto.Workspace{{ID: "ws-1", Path: "/work/atlas"}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces/ws-1/agent/swarms":
			_ = json.NewEncoder(w).Encode([]proto.ActiveSwarm{{
				SessionID: "s-1",
				Status:    proto.SwarmStatus{Active: true, Task: "ship it"},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces/ws-1/agent/sessions/s-1/swarm":
			_ = json.NewEncoder(w).Encode(proto.SwarmStatus{Active: true, Task: "ship it"})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/workspaces/ws-1/agent/sessions/s-1/swarm/workers/agent-9":
			gotStoppedWorker = "agent-9"
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/workspaces/ws-1/agent/sessions/s-1/swarm/messages":
			var req proto.AgentSwarmMessageRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			gotSentMsg = req.Text
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/workspaces/ws-1/agent/sessions/s-1/swarm":
			var req proto.AgentSwarmRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			gotStoppedSwarm = req.Task == ""
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	c := NewSwarmClient("tcp", strings.TrimPrefix(ts.URL, "http://"))

	ws, err := c.ListWorkspaces(t.Context())
	require.NoError(t, err)
	require.Len(t, ws, 1)
	require.Equal(t, "Bearer secret-tok", gotAuth)

	swarms, err := c.ListActiveSwarms(t.Context(), "ws-1")
	require.NoError(t, err)
	require.Len(t, swarms, 1)
	require.Equal(t, "s-1", swarms[0].SessionID)
	require.Equal(t, "ship it", swarms[0].Status.Task)

	st, err := c.GetSwarm(t.Context(), "ws-1", "s-1")
	require.NoError(t, err)
	require.True(t, st.Active)

	require.NoError(t, c.StopSwarmWorker(t.Context(), "ws-1", "s-1", "agent-9"))
	require.Equal(t, "agent-9", gotStoppedWorker)

	require.NoError(t, c.SendSwarmMessage(t.Context(), "ws-1", "s-1", "pause tests"))
	require.Equal(t, "pause tests", gotSentMsg)

	require.NoError(t, c.StopSwarm(t.Context(), "ws-1", "s-1"))
	require.True(t, gotStoppedSwarm)
}
