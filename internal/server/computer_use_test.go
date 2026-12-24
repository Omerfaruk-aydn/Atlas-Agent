package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/backend"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

type computerUseHTTPCoordinator struct {
	*stubCoordinator
	busy    bool
	updates int
}

func (c *computerUseHTTPCoordinator) IsBusy() bool { return c.busy }

func (c *computerUseHTTPCoordinator) UpdateModels(context.Context) error {
	c.updates++
	return nil
}

func computerUseHTTPServer(t *testing.T, baseline *bool) (*Server, *backend.Workspace, *computerUseHTTPCoordinator) {
	t.Helper()
	t.Setenv("ATLAS_SERVER_TOKEN", "computer-use-token")
	coord := &computerUseHTTPCoordinator{stubCoordinator: &stubCoordinator{}}
	controller, id := buildAgentWorkspace(t, coord)
	ws, err := controller.backend.GetWorkspace(id)
	require.NoError(t, err)
	ws.Cfg = config.NewTestStore(&config.Config{
		Tools: config.Tools{Computer: config.ToolComputer{Enabled: baseline}},
	}).Scoped(ws.Path)
	controller.server.installHandler()
	return controller.server, ws, coord
}

func computerUseHTTPRequest(t *testing.T, s *Server, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestComputerUseHTTPAuthenticationAndLifecycle(t *testing.T) {
	s, ws, coord := computerUseHTTPServer(t, nil)
	path := "/v1/workspaces/" + ws.ID + "/computer-use"
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		for _, token := range []string{"", "wrong"} {
			w := computerUseHTTPRequest(t, s, method, path, `{"enabled":true}`, token)
			require.Equal(t, http.StatusUnauthorized, w.Code)
		}
	}
	require.Zero(t, coord.updates)
	for _, step := range []struct {
		method string
		body   string
		want   backend.ComputerUseState
	}{
		{http.MethodGet, "", backend.ComputerUseState{Enabled: true}},
		{http.MethodPost, `{"enabled":true}`, backend.ComputerUseState{Enabled: true, Runtime: true}},
		{http.MethodGet, "", backend.ComputerUseState{Enabled: true, Runtime: true}},
		{http.MethodPost, `{"enabled":false}`, backend.ComputerUseState{Runtime: true}},
		{http.MethodDelete, "", backend.ComputerUseState{Enabled: true}},
	} {
		w := computerUseHTTPRequest(t, s, step.method, path, step.body, "computer-use-token")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		var got backend.ComputerUseState
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.Equal(t, step.want, got)
	}
	require.Equal(t, 3, coord.updates)
	require.Nil(t, ws.Cfg.Config().Tools.Computer.Enabled)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		w := computerUseHTTPRequest(t, s, method, "/v1/workspaces/missing/computer-use", `{"enabled":true}`, "computer-use-token")
		require.Equal(t, http.StatusNotFound, w.Code)
	}
}

func TestComputerUseHTTPRejectsInvalidBodies(t *testing.T) {
	s, ws, coord := computerUseHTTPServer(t, nil)
	path := "/v1/workspaces/" + ws.ID + "/computer-use"
	for _, body := range []string{
		"", "{}", "null", "[]", `{"enabled":null}`, `{"enabled":"true"}`,
		`{"enabled":1}`, `{"enabled":true`, `{"enabled":true} {}`,
		`{"enabled":true} trailing`, `{"enabled":true,"key":"tools.computer.enabled"}`,
		`{"enabled":true}` + strings.Repeat(" ", 1024),
	} {
		w := computerUseHTTPRequest(t, s, http.MethodPost, path, body, "computer-use-token")
		require.Equal(t, http.StatusBadRequest, w.Code, body)
	}
	require.Nil(t, ws.Cfg.Config().Tools.Computer.Enabled)
	require.Zero(t, coord.updates)
}

func TestComputerUseHTTPBusyRejectsEnableAndClearRestoresDisk(t *testing.T) {
	s, ws, coord := computerUseHTTPServer(t, new(true))
	path := "/v1/workspaces/" + ws.ID + "/computer-use"
	coord.busy = true
	w := computerUseHTTPRequest(t, s, http.MethodPost, path, `{"enabled":true}`, "computer-use-token")
	require.Equal(t, http.StatusConflict, w.Code)
	w = computerUseHTTPRequest(t, s, http.MethodPost, path, `{"enabled":false}`, "computer-use-token")
	require.Equal(t, http.StatusOK, w.Code)
	require.False(t, ws.Cfg.Config().Tools.Computer.IsEnabled())
	w = computerUseHTTPRequest(t, s, http.MethodDelete, path, "", "computer-use-token")
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"enabled":true,"runtime":false}`, w.Body.String())
	require.Zero(t, coord.updates)
}
