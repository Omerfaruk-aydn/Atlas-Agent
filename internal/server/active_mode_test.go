package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/app"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/backend"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type activeModeCoordinator struct {
	stubCoordinator
	modes map[string]string
}

func (a *activeModeCoordinator) ActiveMode(sessionID string) string {
	if m, ok := a.modes[sessionID]; ok {
		return m
	}
	return a.modes[""]
}

func TestGetWorkspaceAgentExposesActiveMode(t *testing.T) {
	t.Parallel()

	coord := &activeModeCoordinator{
		modes: map[string]string{
			"":   "debug",
			"s1": "security",
			"s2": "",
		},
	}

	b := backend.New(context.Background(), nil, nil)
	wsID := uuid.NewString()
	ws := &backend.Workspace{
		ID:   wsID,
		Path: t.TempDir(),
		App: &app.App{
			AgentCoordinator: coord,
		},
	}
	backend.InsertWorkspaceForTest(b, ws)

	ctrl := &controllerV1{backend: b, server: &Server{backend: b}}

	cases := []struct {
		name     string
		query    string
		wantMode string
	}{
		{name: "workspace default active_mode", query: "", wantMode: "debug"},
		{name: "session s1 active_mode", query: "?session_id=s1", wantMode: "security"},
		{name: "session s2 empty active_mode", query: "?session_id=s2", wantMode: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces/"+wsID+"/agent"+tc.query, nil)
			req.SetPathValue("id", wsID)
			rec := httptest.NewRecorder()
			ctrl.handleGetWorkspaceAgent(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)

			var info proto.AgentInfo
			require.NoError(t, json.NewDecoder(rec.Body).Decode(&info))
			require.Equal(t, tc.wantMode, info.ActiveMode)
		})
	}
}
