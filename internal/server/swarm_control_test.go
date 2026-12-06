package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

type swarmControlCoordinator struct {
	*runCoordinator
	stopWorkerFn  func(ctx context.Context, sessionID, workerID string) error
	sendMessageFn func(ctx context.Context, sessionID, text string) error
	activeSwarms  []proto.ActiveSwarm
}

func (s *swarmControlCoordinator) StopSwarmWorker(ctx context.Context, sessionID, workerID string) error {
	if s.stopWorkerFn != nil {
		return s.stopWorkerFn(ctx, sessionID, workerID)
	}
	return nil
}

func (s *swarmControlCoordinator) SendSwarmMessage(ctx context.Context, sessionID, text string) error {
	if s.sendMessageFn != nil {
		return s.sendMessageFn(ctx, sessionID, text)
	}
	return nil
}

func (s *swarmControlCoordinator) ActiveSwarms() []proto.ActiveSwarm {
	return s.activeSwarms
}

func TestGetWorkspaceAgentSwarms_Handler(t *testing.T) {
	t.Parallel()

	coord := &swarmControlCoordinator{
		runCoordinator: newRunCoordinator(func(context.Context) error { return nil }),
		activeSwarms: []proto.ActiveSwarm{{
			SessionID: "s-active",
			Status:    proto.SwarmStatus{Active: true, Task: "refactor auth"},
		}},
	}
	c, wsID := buildAgentWorkspace(t, coord)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces/"+wsID+"/agent/swarms", nil)
	req.SetPathValue("id", wsID)
	rec := httptest.NewRecorder()
	c.handleGetWorkspaceAgentSwarms(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var got []proto.ActiveSwarm
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
	require.Len(t, got, 1)
	require.Equal(t, "s-active", got[0].SessionID)
	require.Equal(t, "refactor auth", got[0].Status.Task)

	// Unknown workspace returns 404.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces/nope/agent/swarms", nil)
	req.SetPathValue("id", "nope")
	rec = httptest.NewRecorder()
	c.handleGetWorkspaceAgentSwarms(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestDeleteSwarmWorker_Handlers(t *testing.T) {
	t.Parallel()

	var gotSID, gotWID string
	coord := &swarmControlCoordinator{
		runCoordinator: newRunCoordinator(func(context.Context) error { return nil }),
		stopWorkerFn: func(_ context.Context, sid, wid string) error {
			gotSID, gotWID = sid, wid
			switch wid {
			case "missing":
				return agent.ErrSwarmWorkerNotFound
			case "done":
				return agent.ErrSwarmWorkerFinished
			default:
				return nil
			}
		},
	}
	c, wsID := buildAgentWorkspace(t, coord)

	// 200 OK
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/workspaces/"+wsID+"/agent/sessions/s1/swarm/workers/agent-abc", nil)
	req.SetPathValue("id", wsID)
	req.SetPathValue("sid", "s1")
	req.SetPathValue("wid", "agent-abc")
	rec := httptest.NewRecorder()
	c.handleDeleteWorkspaceAgentSessionSwarmWorker(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "s1", gotSID)
	require.Equal(t, "agent-abc", gotWID)

	// 404 Not Found
	req = httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/workspaces/"+wsID+"/agent/sessions/s1/swarm/workers/missing", nil)
	req.SetPathValue("id", wsID)
	req.SetPathValue("sid", "s1")
	req.SetPathValue("wid", "missing")
	rec = httptest.NewRecorder()
	c.handleDeleteWorkspaceAgentSessionSwarmWorker(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// 409 Conflict for finished worker
	req = httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/workspaces/"+wsID+"/agent/sessions/s1/swarm/workers/done", nil)
	req.SetPathValue("id", wsID)
	req.SetPathValue("sid", "s1")
	req.SetPathValue("wid", "done")
	rec = httptest.NewRecorder()
	c.handleDeleteWorkspaceAgentSessionSwarmWorker(rec, req)
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestPostSwarmMessage_Handlers(t *testing.T) {
	t.Parallel()

	var gotSID, gotText string
	coord := &swarmControlCoordinator{
		runCoordinator: newRunCoordinator(func(context.Context) error { return nil }),
		sendMessageFn: func(_ context.Context, sid, text string) error {
			gotSID, gotText = sid, text
			if sid == "inactive" {
				return agent.ErrSwarmNotActive
			}
			if text == "" {
				return agent.ErrSwarmInvalidInput
			}
			return nil
		},
	}
	c, wsID := buildAgentWorkspace(t, coord)

	// 200 OK
	body, err := json.Marshal(proto.AgentSwarmMessageRequest{Text: "focus on tests"})
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/agent/sessions/s1/swarm/messages", bytes.NewReader(body))
	req.SetPathValue("id", wsID)
	req.SetPathValue("sid", "s1")
	rec := httptest.NewRecorder()
	c.handlePostWorkspaceAgentSessionSwarmMessage(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "s1", gotSID)
	require.Equal(t, "focus on tests", gotText)

	// 400 Bad Request on invalid JSON
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/agent/sessions/s1/swarm/messages", bytes.NewReader([]byte("{bad")))
	req.SetPathValue("id", wsID)
	req.SetPathValue("sid", "s1")
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceAgentSessionSwarmMessage(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// 409 Conflict on inactive swarm
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/agent/sessions/inactive/swarm/messages", bytes.NewReader(body))
	req.SetPathValue("id", wsID)
	req.SetPathValue("sid", "inactive")
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceAgentSessionSwarmMessage(rec, req)
	require.Equal(t, http.StatusConflict, rec.Code)
}
