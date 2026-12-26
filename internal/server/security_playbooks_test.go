package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/stretchr/testify/require"
)

func TestSecurityPlaybookOpplanChainAuditAndKillSwitchEndpoints(t *testing.T) {
	h := newE2EHarness(t)
	wsPath := h.workspace.Path
	h.workspace.Cfg = config.NewTestStore(&config.Config{Options: &config.Options{}}).Scoped(wsPath)
	base := h.httpSrv.URL + "/v1/workspaces/" + h.workspace.ID + "/security"
	client := h.httpSrv.Client()

	call := func(method, path, body string) (int, string) {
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
		defer rsp.Body.Close()
		data, _ := io.ReadAll(rsp.Body)
		return rsp.StatusCode, string(data)
	}
	get := func(path string) (int, string) { return call(http.MethodGet, path, "") }
	post := func(path, body string) (int, string) { return call(http.MethodPost, path, body) }

	status, body := get("/playbooks")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"library"`)
	require.Contains(t, body, "pb-sql-injection")
	require.Contains(t, body, `"candidates"`)

	status, body = post("/playbooks/feedback", `{"playbook_id":"pb-xss","result":"confirmed","target":"https://app.example","asset_type":"web","phase":"testing","severity":"high"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"wins":1`)

	status, body = post("/playbooks/select", `{"phase":"testing","asset_type":"web","tags":["xss"],"limit":2}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"selections"`)
	require.Contains(t, body, `"pb-xss"`)

	for i := 0; i < 3; i++ {
		status, body = post("/playbooks/feedback", `{"playbook_id":"pb-graphql","result":"no_finding","target":"https://api.example/graphql","note":"introspection disabled"}`)
		require.Equal(t, http.StatusOK, status, body)
	}
	status, body = get("/playbooks/evolve")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"refine"`)
	require.Contains(t, body, `"pb-graphql"`)

	// Save a custom playbook, update it, then roll back through the API.
	custom := `{"id":"pb-custom-check","title":"Custom check","description":"Custom playbook for API tests.","category":"API","phase":"testing","rationale":"manual test need","checks":["Check endpoint authorization."],"validation":["Confirm ownership enforcement."]}`
	status, body = post("/playbooks/save", custom)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"version":1`)
	customV2 := strings.Replace(custom, `"Check endpoint authorization."`, `"Check endpoint authorization.","Check tenant isolation."`, 1)
	status, body = post("/playbooks/save", customV2)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"version":2`)
	status, body = post("/playbooks/pb-custom-check/rollback", `{"version":1}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"version":3`)

	// Candidate lifecycle endpoints.
	store := secops.NewStore(wsPath)
	candidatePB := secops.Playbook{
		ID: "pb-candidate-api", Title: "Candidate API", Description: "Candidate from API test.",
		Category: "API", Phase: secops.PlaybookPhaseTesting,
		Rationale: "manual candidate", Checks: []string{"Check auth."}, Validation: []string{"Confirm auth."},
	}
	candidate, err := store.SavePlaybookCandidate(candidatePB, nil)
	require.NoError(t, err)
	require.True(t, candidate.Evaluation.Passed)
	status, body = get("/playbooks/candidates")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "pb-candidate-api")
	status, body = post("/playbooks/candidates/pb-candidate-api/promote", `{}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"pb-candidate-api"`)

	rejectPB := candidatePB
	rejectPB.ID = "pb-candidate-reject"
	_, err = store.SavePlaybookCandidate(rejectPB, nil)
	require.NoError(t, err)
	status, body = post("/playbooks/candidates/pb-candidate-reject/reject", `{"reason":"duplicate"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"rejected"`)

	status, body = get("/playbooks/benchmark?rounds=50&seed=7")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"ucb_total_reward"`)

	// Scope, OPPLAN, chains, audit and kill switch.
	status, body = call(http.MethodPut, "/scope", `{"targets":["app.example"],"allow_active":true,"note":"ticket #7"}`)
	require.Equal(t, http.StatusOK, status, body)

	status, body = get("/opplan")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "recon-authorization")
	require.Contains(t, body, `"current_phase"`)

	status, body = post("/opplan/update", `{"objective_id":"report","status":"done","evidence":"report.md"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"evidence":["report.md"]`)
	status, body = post("/opplan/refresh", `{}`)
	require.Equal(t, http.StatusOK, status, body)
	status, body = post("/opplan/build", `{"goal":"Assess app"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "Assess app")

	status, body = get("/chains")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"chains"`)
	require.Contains(t, body, `"stats"`)

	status, body = get("/audit")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "scope_saved")
	require.Contains(t, body, "playbook_saved")

	status, body = get("/kill-switch")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"active":false`)
	status, body = post("/kill-switch", `{"active":true}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"active":true`)
	status, body = post("/run", `{"adapter":"web","target":"app.example","active":true}`)
	require.Equal(t, http.StatusForbidden, status, body)
	require.Contains(t, body, "kill switch")
	status, _ = post("/kill-switch", `{"active":false}`)
	require.Equal(t, http.StatusOK, status)
	status, body = post("/kill-switch", `{}`)
	require.Equal(t, http.StatusBadRequest, status, body)

	// The playbook response shape matches the domain type for clients.
	status, body = get("/playbooks")
	require.Equal(t, http.StatusOK, status)
	var payload struct {
		Library []secops.Playbook `json:"library"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &payload))
	require.NotEmpty(t, payload.Library)
}
