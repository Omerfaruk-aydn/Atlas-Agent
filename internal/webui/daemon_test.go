package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/daemon"
	"github.com/stretchr/testify/require"
)

func TestDaemonMissionControlHandlers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "daemon")
	t.Setenv("ATLAS_AGENT_DAEMON_DIR", dir)
	t.Setenv("ATLAS_AGENT_DAEMON_ADDR", "")
	t.Setenv("ATLAS_AGENT_DAEMON_TOKEN", "")
	ws := t.TempDir()
	exec := daemon.ExecutorFunc(func(ctx context.Context, job daemon.Job, _ func(daemon.ProgressUpdate)) (daemon.Result, error) {
		return daemon.Result{ExitCode: 0, Response: "mc ok", SessionID: "sess-mc", Tokens: 7}, nil
	})
	d, err := daemon.New(daemon.Config{
		Dir: dir, Addr: "127.0.0.1:0", MaxConcurrent: 2, PollInterval: 15 * time.Millisecond,
		Executor: exec, RetryDelay: func(int) time.Duration { return 0 },
	})
	require.NoError(t, err)
	require.NoError(t, d.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.Stop(ctx)
	})
	g := &Gateway{}

	rec := httptest.NewRecorder()
	g.handleDaemonStatus(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/daemon/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var status struct {
		Running bool         `json:"running"`
		Stats   daemon.Stats `json:"stats"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	require.True(t, status.Running)
	require.Equal(t, 2, status.Stats.MaxConcurrent)

	body, err := json.Marshal(daemon.SubmitRequest{Workspace: ws, Prompt: "hello", Permissions: daemon.PermissionsReadOnly})
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/daemon/jobs", bytes.NewReader(body))
	g.handleDaemonSubmitJob(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var submitted struct {
		Job     daemon.Job `json:"job"`
		Created bool       `json:"created"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &submitted))
	require.True(t, submitted.Created)
	require.NotEmpty(t, submitted.Job.ID)

	finished, err := daemon.DrainWait(t.Context(), d.Store(), submitted.Job.ID, 5*time.Second)
	require.NoError(t, err)
	require.Equal(t, daemon.StatusSucceeded, finished.Status)

	rec = httptest.NewRecorder()
	g.handleDaemonGetJob(rec, requestWithPathValue(t, http.MethodGet, "/api/daemon/jobs/"+finished.ID, "jid", finished.ID))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "mc ok")

	rec = httptest.NewRecorder()
	g.handleDaemonListJobs(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/daemon/jobs?status=succeeded", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var listed struct {
		Count int `json:"count"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listed))
	require.Equal(t, 1, listed.Count)

	rec = httptest.NewRecorder()
	g.handleDaemonEvents(rec, requestWithPathValue(t, http.MethodGet, "/api/daemon/jobs/"+finished.ID+"/events", "jid", finished.ID))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "succeeded")

	rec = httptest.NewRecorder()
	g.handleDaemonLogs(rec, requestWithPathValue(t, http.MethodGet, "/api/daemon/jobs/"+finished.ID+"/logs", "jid", finished.ID))
	require.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	g.handleDaemonDeleteJob(rec, requestWithPathValue(t, http.MethodDelete, "/api/daemon/jobs/"+finished.ID, "jid", finished.ID))
	require.Equal(t, http.StatusNoContent, rec.Code)

	// Unknown job maps daemon 404 through the gateway.
	rec = httptest.NewRecorder()
	g.handleDaemonGetJob(rec, requestWithPathValue(t, http.MethodGet, "/api/daemon/jobs/missing", "jid", "missing"))
	require.Equal(t, http.StatusNotFound, rec.Code)

	// Invalid submit body maps to 400.
	rec = httptest.NewRecorder()
	badReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/daemon/jobs", bytes.NewReader([]byte(`{"workspace":`)))
	g.handleDaemonSubmitJob(rec, badReq)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestDaemonMissionControlReportsUnavailable(t *testing.T) {
	t.Setenv("ATLAS_AGENT_DAEMON_DIR", filepath.Join(t.TempDir(), "none"))
	t.Setenv("ATLAS_AGENT_DAEMON_ADDR", "")
	t.Setenv("ATLAS_AGENT_DAEMON_TOKEN", "")
	g := &Gateway{}
	rec := httptest.NewRecorder()
	g.handleDaemonStatus(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/daemon/status", nil))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, rec.Body.String(), "daemon")
}

func requestWithPathValue(t *testing.T, method, target, name, value string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	req.SetPathValue(name, value)
	return req
}
