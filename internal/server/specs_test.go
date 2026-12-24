package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceSpecsHTTPLifecycle(t *testing.T) {
	h := newE2EHarness(t)
	base := h.httpSrv.URL + "/v1/workspaces/" + h.workspace.ID + "/specs"
	ws := h.workspace.Path
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "internal", "health"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "internal", "health", "health.go"), []byte("package health\n"), 0o644))

	spec := speccore.Spec{
		ID:    "health-endpoint",
		Title: "Health endpoint",
		Goal:  "GET /healthz returns 200 with JSON.",
		Requirements: []speccore.Requirement{{
			ID: "R1", Title: "Healthz route", Text: "GET /healthz responds 200 with JSON.",
			Priority:   speccore.PriorityMust,
			Acceptance: []string{"GET /healthz returns HTTP 200 with {\"status\":\"ok\"}"},
			Verify:     []string{"go test ./internal/health/..."},
			Paths:      []string{"internal/health/health.go"},
		}},
		Verify: []string{"go test ./internal/health/..."},
	}

	doJSON := func(method, url string, body any) (int, map[string]any) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			data, err := json.Marshal(body)
			require.NoError(t, err)
			reader = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, url, reader)
		require.NoError(t, err)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		var payload map[string]any
		if len(bytes.TrimSpace(data)) > 0 {
			require.NoError(t, json.Unmarshal(data, &payload), string(data))
		}
		return resp.StatusCode, payload
	}

	status, created := doJSON(http.MethodPost, base, map[string]any{"spec": spec})
	require.Equal(t, http.StatusCreated, status, created)
	require.Equal(t, "health-endpoint", created["spec"].(map[string]any)["id"])
	require.Equal(t, "draft", created["summary"].(map[string]any)["status"])

	status, list := doJSON(http.MethodGet, base, nil)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, float64(1), list["count"])

	status, detail := doJSON(http.MethodGet, base+"/health-endpoint", nil)
	require.Equal(t, http.StatusOK, status)
	drift := detail["drift"].(map[string]any)
	require.Equal(t, true, drift["unverified"])
	specObj := detail["spec"].(map[string]any)
	digest := specObj["digest"].(string)
	require.NotEmpty(t, digest)

	// Review then approve.
	status, reviewed := doJSON(http.MethodPost, base+"/health-endpoint/review", map[string]any{
		"digest": digest, "verdict": "pass", "reviewer": "review",
	})
	require.Equal(t, http.StatusOK, status, reviewed)
	require.Equal(t, "in_review", reviewed["summary"].(map[string]any)["status"])

	status, approved := doJSON(http.MethodPost, base+"/health-endpoint/approve", map[string]any{"digest": digest})
	require.Equal(t, http.StatusOK, status, approved)
	require.Equal(t, "approved", approved["summary"].(map[string]any)["status"])

	status, seeded := doJSON(http.MethodGet, base+"/health-endpoint/seed-plan", nil)
	require.Equal(t, http.StatusOK, status, seeded)
	planReqs := seeded["plan"].(map[string]any)["requirements"].([]any)
	require.Len(t, planReqs, 1)
	require.Equal(t, "R1", planReqs[0].(map[string]any)["id"])

	status, trace := doJSON(http.MethodGet, base+"/health-endpoint/trace", nil)
	require.Equal(t, http.StatusOK, status, trace)
	require.Equal(t, float64(0), trace["covered"])

	status, implemented := doJSON(http.MethodPost, base+"/health-endpoint/implement", nil)
	require.Equal(t, http.StatusOK, status, implemented)
	require.Equal(t, "implementing", implemented["summary"].(map[string]any)["status"])

	status, verified := doJSON(http.MethodPost, base+"/health-endpoint/verify", map[string]any{
		"evidence": []map[string]any{{"kind": "test", "command": "go test ./internal/health/...", "result": "pass", "detail": "ok"}},
	})
	require.Equal(t, http.StatusOK, status, verified)
	require.Equal(t, "verified", verified["summary"].(map[string]any)["status"])

	status, driftDetail := doJSON(http.MethodGet, base+"/health-endpoint/drift", nil)
	require.Equal(t, http.StatusOK, status)
	report := driftDetail["report"].(map[string]any)
	require.Equal(t, true, report["verified"])
	require.Equal(t, false, report["stale"])

	// Revise via PUT with a reason on a verified specification.
	revisedSpec := spec
	revisedSpec.Goal = "GET /healthz returns 200 with JSON and uptime."
	status, revised := doJSON(http.MethodPut, base+"/health-endpoint", map[string]any{"spec": revisedSpec, "reason": "add uptime"})
	require.Equal(t, http.StatusOK, status, revised)
	summary := revised["summary"].(map[string]any)
	require.Equal(t, "draft", summary["status"])
	require.Equal(t, float64(2), summary["version"])

	status, history := doJSON(http.MethodGet, base+"/health-endpoint/history", nil)
	require.Equal(t, http.StatusOK, status, history)
	require.Equal(t, float64(2), history["current_version"])
	require.Len(t, history["archived_versions"], 1)

	status, old := doJSON(http.MethodGet, base+"/health-endpoint/history?version=1", nil)
	require.Equal(t, http.StatusOK, status, old)
	require.Equal(t, "verified", old["summary"].(map[string]any)["status"])

	// Missing spec is 404; invalid request is 400.
	status, _ = doJSON(http.MethodGet, base+"/missing", nil)
	require.Equal(t, http.StatusNotFound, status)
	status, _ = doJSON(http.MethodPost, base, map[string]any{"replace": false})
	require.Equal(t, http.StatusBadRequest, status)
	status, _ = doJSON(http.MethodPost, base, map[string]any{"spec": spec, "unknown": true})
	require.Equal(t, http.StatusBadRequest, status)
}
