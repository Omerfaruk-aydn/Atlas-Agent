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

func TestClient_SwarmControlRoundTrip(t *testing.T) {
	t.Parallel()

	var deletedPath string
	var postedPath string
	var postedReq proto.AgentSwarmMessageRequest

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/agent/swarms"):
			_ = json.NewEncoder(w).Encode([]proto.ActiveSwarm{{
				SessionID: "s-1",
				Status:    proto.SwarmStatus{Active: true, Task: "ship it"},
			}})
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/swarm/workers/agent-42"):
			deletedPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/swarm/workers/missing"):
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(proto.Error{Message: "swarm worker not found"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/swarm/messages"):
			postedPath = r.URL.Path
			require.NoError(t, json.NewDecoder(r.Body).Decode(&postedReq))
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	addr := strings.TrimPrefix(ts.URL, "http://")
	c, err := NewClient(t.TempDir(), "tcp", addr)
	require.NoError(t, err)

	swarms, err := c.ListAgentSwarms(t.Context(), "ws-1")
	require.NoError(t, err)
	require.Len(t, swarms, 1)
	require.Equal(t, "s-1", swarms[0].SessionID)
	require.Equal(t, "ship it", swarms[0].Status.Task)

	require.NoError(t, c.StopAgentSwarmWorker(t.Context(), "ws-1", "s-1", "agent-42"))
	require.Equal(t, "/v1/workspaces/ws-1/agent/sessions/s-1/swarm/workers/agent-42", deletedPath)

	err = c.StopAgentSwarmWorker(t.Context(), "ws-1", "s-1", "missing")
	require.Error(t, err)
	require.Contains(t, err.Error(), "swarm worker not found")

	require.NoError(t, c.SendAgentSwarmMessage(t.Context(), "ws-1", "s-1", "wrap up"))
	require.Equal(t, "/v1/workspaces/ws-1/agent/sessions/s-1/swarm/messages", postedPath)
	require.Equal(t, "wrap up", postedReq.Text)
}
