package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/stretchr/testify/require"
)

func TestSecurityReferenceEndpoints(t *testing.T) {
	t.Parallel()

	controller := &controllerV1{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/workspaces/{id}/security/reference", controller.handleGetSecurityReference)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/reference/{topic}", controller.handleGetSecurityReferenceTopic)

	req := httptest.NewRequest(http.MethodGet, "/v1/workspaces/ws/security/reference?q=ssrf&limit=3", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var topics []secops.Topic
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &topics))
	require.NotEmpty(t, topics)
	require.Equal(t, "ssrf", topics[0].ID)

	req = httptest.NewRequest(http.MethodGet, "/v1/workspaces/ws/security/reference/xss", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var topic secops.Topic
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &topic))
	require.Equal(t, "xss", topic.ID)
	require.NotEmpty(t, topic.Checks)

	req = httptest.NewRequest(http.MethodGet, "/v1/workspaces/ws/security/reference/no-such-topic", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestDecodeSecurityJSONRejectsUnknownFields(t *testing.T) {
	t.Parallel()

	var out secops.Scope
	req := httptest.NewRequest(http.MethodPut, "/", jsonReader(`{"targets":["example.com"],"unknown":true}`))
	rec := httptest.NewRecorder()
	err := decodeSecurityJSON(rec, req, &out)
	require.Error(t, err)

	req = httptest.NewRequest(http.MethodPut, "/", jsonReader(`{"targets":["example.com"],"allow_active":true}`))
	rec = httptest.NewRecorder()
	require.NoError(t, decodeSecurityJSON(rec, req, &out))
	require.Equal(t, []string{"example.com"}, out.Targets)
	require.True(t, out.AllowActive)
}

func jsonReader(s string) *strings.Reader { return strings.NewReader(s) }

func TestSecurityIntegrationEndpoints(t *testing.T) {
	h := newE2EHarness(t)
	wsPath := h.workspace.Path
	h.workspace.Cfg = config.NewTestStore(&config.Config{Options: &config.Options{}}).Scoped(wsPath)

	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()
	base := h.httpSrv.URL + "/v1/workspaces/" + h.workspace.ID + "/security"
	client := h.httpSrv.Client()

	post := func(path, body string) (*http.Response, string) {
		rsp, err := client.Post(base+path, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		data, _ := io.ReadAll(rsp.Body)
		_ = rsp.Body.Close()
		return rsp, string(data)
	}

	rsp, body := post("/notifications", `{"id":"soc","kind":"slack","url":"`+webhook.URL+`/services/T000/TOPSECRET","events":["run.completed"],"min_severity":"high"}`)
	require.Equal(t, http.StatusOK, rsp.StatusCode, body)
	require.Contains(t, body, "[redacted]")
	require.NotContains(t, body, "TOPSECRET")

	rsp, err := client.Get(base + "/integrations")
	require.NoError(t, err)
	data, _ := io.ReadAll(rsp.Body)
	_ = rsp.Body.Close()
	require.Equal(t, http.StatusOK, rsp.StatusCode)
	require.Contains(t, string(data), "soc")
	require.NotContains(t, string(data), "TOPSECRET")
	require.NotContains(t, body, "TOPSECRET")

	rsp, body = post("/notifications/soc/test", `{}`)
	require.Equal(t, http.StatusOK, rsp.StatusCode, body)
	require.Contains(t, body, `"status":"sent"`)

	rsp, body = post("/notifications/soc/disable", `{}`)
	require.Equal(t, http.StatusOK, rsp.StatusCode, body)
	require.Contains(t, body, `"disabled":true`)

	req, err := http.NewRequest(http.MethodPut, base+"/oob", strings.NewReader(`{"listen":"127.0.0.1:0","wait_ms":900}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	rsp, err = client.Do(req)
	require.NoError(t, err)
	oobBody, _ := io.ReadAll(rsp.Body)
	_ = rsp.Body.Close()
	require.Equal(t, http.StatusOK, rsp.StatusCode, string(oobBody))
	require.Contains(t, string(oobBody), `"wait_ms":900`)

	req, err = http.NewRequest(http.MethodDelete, base+"/notifications/soc", nil)
	require.NoError(t, err)
	rsp, err = client.Do(req)
	require.NoError(t, err)
	delBody, _ := io.ReadAll(rsp.Body)
	_ = rsp.Body.Close()
	require.Equal(t, http.StatusOK, rsp.StatusCode, string(delBody))
	require.NotContains(t, string(delBody), `"id":"soc"`)
}

func TestSecurityPlanGraphCoverageEndpoints(t *testing.T) {
	h := newE2EHarness(t)
	wsPath := h.workspace.Path
	h.workspace.Cfg = config.NewTestStore(&config.Config{Options: &config.Options{}}).Scoped(wsPath)
	scope := secops.DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add("example.com")
	require.NoError(t, err)
	require.NoError(t, secops.NewStore(wsPath).SaveScope(scope))

	base := h.httpSrv.URL + "/v1/workspaces/" + h.workspace.ID + "/security"

	// Create a plan.
	body := bytes.NewReader([]byte(`{"preset":"web","target":"example.com","active":true,"max_duration_seconds":30}`))
	rsp, err := h.httpSrv.Client().Post(base+"/plans", "application/json", body)
	require.NoError(t, err)
	defer rsp.Body.Close()
	createBody, _ := io.ReadAll(rsp.Body)
	require.Equal(t, http.StatusCreated, rsp.StatusCode, string(createBody))
	var plan secops.Plan
	require.NoError(t, json.Unmarshal(createBody, &plan))
	require.Equal(t, secops.PlanPending, plan.Status)
	require.Len(t, plan.Steps, 3)

	// List, show.
	rsp, err = h.httpSrv.Client().Get(base + "/plans")
	require.NoError(t, err)
	defer rsp.Body.Close()
	require.Equal(t, http.StatusOK, rsp.StatusCode)
	var plans []secops.Plan
	require.NoError(t, json.NewDecoder(rsp.Body).Decode(&plans))
	require.Len(t, plans, 1)

	rsp, err = h.httpSrv.Client().Get(base + "/plans/" + plan.ID)
	require.NoError(t, err)
	defer rsp.Body.Close()
	require.Equal(t, http.StatusOK, rsp.StatusCode)
	var fetched secops.Plan
	require.NoError(t, json.NewDecoder(rsp.Body).Decode(&fetched))
	require.Equal(t, plan.ID, fetched.ID)

	// Coverage includes the uncovered authorized target.
	rsp, err = h.httpSrv.Client().Get(base + "/coverage")
	require.NoError(t, err)
	defer rsp.Body.Close()
	require.Equal(t, http.StatusOK, rsp.StatusCode)
	var coverage secops.CoverageReport
	require.NoError(t, json.NewDecoder(rsp.Body).Decode(&coverage))
	require.Contains(t, coverage.Uncovered, "example.com")

	// Graph and templates.
	rsp, err = h.httpSrv.Client().Get(base + "/graph")
	require.NoError(t, err)
	defer rsp.Body.Close()
	graphBody, _ := io.ReadAll(rsp.Body)
	require.Equal(t, http.StatusOK, rsp.StatusCode, string(graphBody))
	var graph secops.Graph
	require.NoError(t, json.Unmarshal(graphBody, &graph))
	require.NotNil(t, graph.Assets)

	rsp, err = h.httpSrv.Client().Get(base + "/templates")
	require.NoError(t, err)
	defer rsp.Body.Close()
	require.Equal(t, http.StatusOK, rsp.StatusCode)
	var templates []secops.TemplateInfo
	require.NoError(t, json.NewDecoder(rsp.Body).Decode(&templates))
	require.GreaterOrEqual(t, len(templates), 20)

	// Missing plan is 404.
	rsp, err = h.httpSrv.Client().Get(base + "/plans/plan-missing")
	require.NoError(t, err)
	defer rsp.Body.Close()
	require.Equal(t, http.StatusNotFound, rsp.StatusCode)

	// Cancel on a non-running plan is 409.
	rsp, err = h.httpSrv.Client().Post(base+"/plans/"+plan.ID+"/cancel", "application/json", strings.NewReader(`{}`))
	require.NoError(t, err)
	defer rsp.Body.Close()
	require.Equal(t, http.StatusConflict, rsp.StatusCode)
}

func TestSecurityProgramTriageValidationRetestEndpoints(t *testing.T) {
	h := newE2EHarness(t)
	wsPath := h.workspace.Path
	h.workspace.Cfg = config.NewTestStore(&config.Config{Options: &config.Options{}}).Scoped(wsPath)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.env" {
			_, _ = w.Write([]byte("APP_KEY=base64:abc\nDB_PASSWORD=secret\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer target.Close()
	hostPort := strings.TrimPrefix(target.URL, "http://")

	base := h.httpSrv.URL + "/v1/workspaces/" + h.workspace.ID + "/security"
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

	status, body := send(http.MethodPut, "/scope", `{"targets":["`+hostPort+`"],"allow_active":true,"timeout_seconds":30}`)
	require.Equal(t, http.StatusOK, status, body)

	status, body = send(http.MethodPut, "/program?sync=1", `{"name":"Acme Bounty","platform":"hackerone","handle":"acme","url":"https://hackerone.com/acme","in_scope":[{"target":"`+hostPort+`","type":"web"}],"out_of_scope":["excluded.example"]}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "Acme Bounty")
	require.Contains(t, body, "excluded.example")

	status, body = send(http.MethodPut, "/scripts/probe.js", `{"content":"console.log(JSON.stringify({type:'finding',title:'Script finding',severity:'low'}));"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "probe.js")
	status, body = send(http.MethodGet, "/scripts", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "probe.js")
	status, body = send(http.MethodDelete, "/scripts/probe.js", "")
	require.Equal(t, http.StatusOK, status, body)
	require.NotContains(t, body, `"name":"probe.js"`)

	status, body = send(http.MethodPost, "/run", `{"adapter":"templates","target":"`+target.URL+`","active":true,"templates":["exposed-env"]}`)
	require.Equal(t, http.StatusAccepted, status, body)
	var created secops.Run
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	require.NotEmpty(t, created.ID)

	var run secops.Run
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, body = send(http.MethodGet, "/runs/"+created.ID, "")
		require.Equal(t, http.StatusOK, status, body)
		require.NoError(t, json.Unmarshal([]byte(body), &run))
		if run.Status == secops.RunCompleted || run.Status == secops.RunFailed || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.Equal(t, secops.RunCompleted, run.Status, run.Error)
	require.Len(t, run.Findings, 1)

	status, body = send(http.MethodGet, "/runs/"+run.ID+"/findings", "")
	require.Equal(t, http.StatusOK, status, body)
	var views []secops.FindingView
	require.NoError(t, json.Unmarshal([]byte(body), &views))
	require.Len(t, views, 1)
	findingID, key := views[0].ID, views[0].Key
	require.NotEmpty(t, key)

	status, body = send(http.MethodPut, "/runs/"+run.ID+"/findings/"+findingID+"/triage", `{"status":"confirmed","cvss":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H","impact":"Credentials leak.","steps":"GET /.env"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"cvss_score":9.8`)

	status, body = send(http.MethodPost, "/runs/"+run.ID+"/findings/"+findingID+"/validate", `{"kind":"request","method":"GET","url":"`+target.URL+`/.env","expect_status":[200],"body_contains":["APP_KEY="]}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"status":"confirmed"`)
	require.Contains(t, body, "All expectations matched")

	status, body = send(http.MethodGet, "/triage?status=confirmed", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, key)

	status, body = send(http.MethodPost, "/runs/"+run.ID+"/retest", `{}`)
	require.Equal(t, http.StatusOK, status, body)
	var retest secops.RetestResult
	require.NoError(t, json.Unmarshal([]byte(body), &retest))
	require.Len(t, retest.StillPresent, 1)
	require.Equal(t, secops.RunCompleted, retest.Status)

	status, body = send(http.MethodGet, "/runs/"+run.ID+"/report?format=bounty", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "# Acme Bounty")
	require.Contains(t, body, key)
	status, body = send(http.MethodGet, "/traffic", "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "[")
}
