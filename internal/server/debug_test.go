package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/stretchr/testify/require"
)

func TestDebugEndpointsWorkflow(t *testing.T) {
	h := newE2EHarness(t)
	wsPath := h.workspace.Path
	h.workspace.Cfg = config.NewTestStore(&config.Config{Options: &config.Options{}}).Scoped(wsPath)
	base := h.httpSrv.URL + "/v1/workspaces/" + h.workspace.ID + "/debug"
	client := h.httpSrv.Client()
	send := func(method, path, body string) (int, string) {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, base+path, reader)
		require.NoError(t, err)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rsp, err := client.Do(req)
		require.NoError(t, err)
		data, _ := io.ReadAll(rsp.Body)
		_ = rsp.Body.Close()
		return rsp.StatusCode, string(data)
	}

	// Empty overview and reference.
	status, body := send(http.MethodGet, "", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"store_dir"`)
	status, body = send(http.MethodGet, "/reference?query=deadlock", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "Deadlocks")
	status, body = send(http.MethodGet, "/reference/nil-deref", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "Nil, null and undefined")
	status, _ = send(http.MethodGet, "/reference/nope", "")
	require.Equal(t, http.StatusNotFound, status)

	// Create a case with a trace.
	trace := "panic: runtime error: invalid memory address or nil pointer dereference\ngoroutine 1 [running]:\nmain.load()\n\t/srv/app/main.go:12 +0x10\n"
	createBody, _ := json.Marshal(map[string]any{
		"title": "Nil dereference in load", "severity": "high", "language": "go", "error": trace, "component": "api",
	})
	status, body = send(http.MethodPost, "/cases", string(createBody))
	require.Equal(t, http.StatusCreated, status, body)
	var created debugops.Case
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	require.NotEmpty(t, created.ID)
	require.True(t, strings.HasPrefix(created.Signature, "B-"))

	// List and filter.
	status, body = send(http.MethodGet, "/cases?status=open&severity=high", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, created.ID)

	// Run analyze against the case.
	runBody, _ := json.Marshal(map[string]any{"kind": "analyze", "text": trace})
	status, body = send(http.MethodPost, "/cases/"+created.ID+"/runs", string(runBody))
	require.Equal(t, http.StatusOK, status, body)
	var outcome debugops.RunOutcome
	require.NoError(t, json.Unmarshal([]byte(body), &outcome))
	require.Equal(t, debugops.RunCompleted, outcome.Run.Status)
	require.NotNil(t, outcome.Run.Analysis)
	require.Equal(t, "nil-deref", outcome.Run.Analysis.Category)
	require.NotEmpty(t, outcome.Run.EvidenceIDs)
	evID := outcome.Run.EvidenceIDs[0]

	// Show case includes analysis evidence.
	status, body = send(http.MethodGet, "/cases/"+created.ID, "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, evID)

	// Hypothesis add + decide with evidence.
	status, body = send(http.MethodPost, "/cases/"+created.ID+"/hypotheses", `{"statement":"value is nil before dereference","prediction":"breakpoint shows nil","test_plan":"inspect main.go:12"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"id":"h1"`)
	status, body = send(http.MethodPut, "/cases/"+created.ID+"/hypotheses/h1", `{"status":"supported","summary":"trace confirms nil","evidence_ids":["`+evID+`"],"confidence":80}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"status":"supported"`)
	status, body = send(http.MethodPut, "/cases/"+created.ID+"/hypotheses/h1", `{"status":"supported","summary":"no evidence"}`)
	require.Equal(t, http.StatusBadRequest, status, body)

	// Root cause and fix.
	rcBody, _ := json.Marshal(map[string]any{"summary": "load dereferences nil user", "mechanism": "fetch error ignored", "category": "nil-deref", "file": "main.go", "line": 12, "confirmed": true, "evidence_ids": []string{evID}})
	status, body = send(http.MethodPut, "/cases/"+created.ID+"/root-cause", string(rcBody))
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"status":"root_cause_found"`)
	status, body = send(http.MethodPut, "/cases/"+created.ID+"/fix", `{"summary":"return error before dereference","files":["main.go"],"applied":true}`)
	require.Equal(t, http.StatusOK, status, body)

	// Verify with a passing shell command.
	status, body = send(http.MethodPost, "/cases/"+created.ID+"/runs", `{"kind":"verify","shell":"echo ok"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"status":"passed"`)
	require.Contains(t, body, `"status":"verified"`)

	// Case update, note, evidence, runs, report, similar.
	status, body = send(http.MethodPut, "/cases/"+created.ID, `{"tags":["api","nil"],"status":"verified"}`)
	require.Equal(t, http.StatusOK, status, body)
	status, body = send(http.MethodPost, "/cases/"+created.ID+"/notes", `{"text":"note token=secret should be redacted"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.NotContains(t, body, "secret")
	status, body = send(http.MethodPost, "/cases/"+created.ID+"/evidence", `{"kind":"source","summary":"load.go snippet","excerpt":"var user *User"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"evidence"`)
	status, body = send(http.MethodGet, "/runs?case_id="+created.ID, "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, outcome.Run.ID)
	status, body = send(http.MethodGet, "/runs/"+outcome.Run.ID, "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, outcome.Run.ID)
	status, body = send(http.MethodGet, "/cases/"+created.ID+"/similar", "")
	require.Equal(t, http.StatusOK, status, body)
	for _, format := range []string{"md", "html", "json"} {
		status, body = send(http.MethodGet, "/cases/"+created.ID+"/report?format="+format, "")
		require.Equal(t, http.StatusOK, status, body)
		if format == "md" {
			require.Contains(t, body, "# Debug case: Nil dereference in load")
			require.Contains(t, body, "Root cause")
		}
	}
	status, body = send(http.MethodGet, "/dap", "")
	require.Equal(t, http.StatusOK, status, body)

	// Invalid inputs.
	status, _ = send(http.MethodPost, "/cases", `{"title":""}`)
	require.Equal(t, http.StatusBadRequest, status)
	status, _ = send(http.MethodGet, "/cases/case-20260101-000000-ffffff", "")
	require.Equal(t, http.StatusNotFound, status)
	status, _ = send(http.MethodPost, "/cases/"+created.ID+"/runs", `{"kind":"nope"}`)
	require.Equal(t, http.StatusBadRequest, status)

	// Auto-created analyze run (no case id).
	status, body = send(http.MethodPost, "/runs", `{"kind":"logs","text":"2026-01-01T00:00:00Z ERROR connection refused\n"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"case_id":"case-`)

	// Delete.
	status, body = send(http.MethodDelete, "/cases/"+created.ID, "")
	require.Equal(t, http.StatusOK, status, body)
	status, _ = send(http.MethodGet, "/cases/"+created.ID, "")
	require.Equal(t, http.StatusNotFound, status)
}
