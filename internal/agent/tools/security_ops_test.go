package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/stretchr/testify/require"
)

func setupSecurityToolWorkspace(t *testing.T, target string) string {
	t.Helper()
	root := t.TempDir()
	store := secops.NewStore(root)
	scope := secops.DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(strings.TrimPrefix(target, "http://"), "https://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	return root
}

func TestSecurityRunToolPresetAndFromAgent(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/.env", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("APP_KEY=abc\nDB_PASSWORD=supersecret\n"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		_, _ = w.Write([]byte("<html><title>agent test</title></html>"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	root := setupSecurityToolWorkspace(t, server.URL)
	tool := NewSecurityRunTool(&mockPermissionService{}, root)

	input := `{"preset":"web","target":"` + server.URL + `","active":true}`
	resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "1", Name: SecurityRunToolName, Input: input})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "plan:")
	require.Contains(t, resp.Content, "preset: web")
	require.Contains(t, resp.Content, "templates [completed]")
	require.Contains(t, resp.Content, "nuclei [skipped]")
	require.NotContains(t, resp.Content, "supersecret")

	plans, err := secops.NewStore(root).ListPlans(10)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.Equal(t, secops.PlanPartial, plans[0].Status)
}

func TestSecurityRunToolTemplatesWithHeadersRedactsSecrets(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/debug" && r.Header.Get("Authorization") == "Bearer agent-token-secret" {
			_, _ = w.Write([]byte("AGENT_DEBUG_MARKER"))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	root := setupSecurityToolWorkspace(t, server.URL)
	templateDir := filepath.Join(root, ".atlas", "security", "templates")
	require.NoError(t, os.MkdirAll(templateDir, 0o755))
	custom := `id: agent-auth-check
info:
  name: Agent authenticated debug check
  severity: high
http:
  - method: GET
    path: ["{{BaseURL}}/debug"]
    matchers:
      - type: word
        part: body
        words: ["AGENT_DEBUG_MARKER"]
`
	require.NoError(t, os.WriteFile(filepath.Join(templateDir, "agent.yaml"), []byte(custom), 0o644))

	tool := NewSecurityRunTool(&mockPermissionService{}, root)
	input := `{"adapter":"templates","target":"` + server.URL + `","active":true,"templates":["agent-auth-check"],"headers":{"Authorization":"Bearer agent-token-secret"}}`
	resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "2", Name: SecurityRunToolName, Input: input})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Agent authenticated debug check")
	require.NotContains(t, resp.Content, "agent-token-secret")

	// Persisted run records must not contain the credential.
	store := secops.NewStore(root)
	run, err := store.LoadRun("latest")
	require.NoError(t, err)
	data, err := secops.RenderJSON(run)
	require.NoError(t, err)
	require.NotContains(t, string(data), "agent-token-secret")
}

func TestSecurityScopeToolManagesNotificationsAndOOB(t *testing.T) {
	t.Parallel()
	received := make(chan string, 4)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		received <- string(data)
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()
	root := t.TempDir()
	scopeTool := NewSecurityScopeTool(&mockPermissionService{}, root)

	addInput := `{"action":"notify_add","notification":{"id":"soc","kind":"slack","url":"` + webhook.URL + `/services/T000/SECRETTOKEN","events":["run.completed"],"min_severity":"high"}}`
	resp, err := scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "n1", Name: SecurityScopeToolName, Input: addInput})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"id": "soc"`)
	require.Contains(t, resp.Content, "[redacted]")
	require.NotContains(t, resp.Content, "SECRETTOKEN")

	list, err := NewSecurityResultsTool(root).Run(context.Background(), fantasy.ToolCall{ID: "n2", Name: SecurityResultsToolName, Input: `{"action":"notifications"}`})
	require.NoError(t, err)
	require.False(t, list.IsError, list.Content)
	require.Contains(t, list.Content, "soc")
	require.NotContains(t, list.Content, "SECRETTOKEN")

	testResp, err := scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "n3", Name: SecurityScopeToolName, Input: `{"action":"notify_test","notification":{"id":"soc"}}`})
	require.NoError(t, err)
	require.False(t, testResp.IsError, testResp.Content)
	require.Contains(t, testResp.Content, `"status": "sent"`)
	select {
	case payload := <-received:
		require.Contains(t, payload, "Atlas security test notification")
	case <-time.After(2 * time.Second):
		t.Fatal("expected test notification delivery")
	}

	disable, err := scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "n4", Name: SecurityScopeToolName, Input: `{"action":"notify_disable","notification":{"id":"soc"}}`})
	require.NoError(t, err)
	require.False(t, disable.IsError, disable.Content)
	require.Contains(t, disable.Content, `"disabled": true`)

	oobSet, err := scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "n5", Name: SecurityScopeToolName, Input: `{"action":"oob_set","oob":{"listen":"127.0.0.1:0","wait_ms":700}}`})
	require.NoError(t, err)
	require.False(t, oobSet.IsError, oobSet.Content)
	require.Contains(t, oobSet.Content, `"wait_ms": 700`)

	remove, err := scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "n6", Name: SecurityScopeToolName, Input: `{"action":"notify_remove","notification":{"id":"soc"}}`})
	require.NoError(t, err)
	require.False(t, remove.IsError, remove.Content)
	require.NotContains(t, remove.Content, `"id": "soc"`)
}

func TestSecurityProgramScriptValidationAndTriageTools(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.env" {
			_, _ = w.Write([]byte("APP_KEY=base64:demo\nDB_PASSWORD=secretvalue\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	root := t.TempDir()
	store := secops.NewStore(root)
	scope := secops.DefaultScope()
	scope.AllowActive = true
	require.NoError(t, store.SaveScope(scope))
	scopeTool := NewSecurityScopeTool(&mockPermissionService{}, root)
	runTool := NewSecurityRunTool(&mockPermissionService{}, root)
	resultsTool := NewSecurityResultsTool(root)

	// Program profile + sync into scope.
	programAdd := `{"action":"program_set","program":{"name":"Local Program","platform":"private","handle":"local","url":"https://example.test/program","rate_limit":5}}`
	resp, err := scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "p1", Name: SecurityScopeToolName, Input: programAdd})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Local Program")
	programAsset := `{"action":"program_add","program":{"asset":{"target":"` + strings.TrimPrefix(server.URL, "http://") + `","type":"web","note":"local"}}}`
	resp, err = scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "p2", Name: SecurityScopeToolName, Input: programAsset})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	resp, err = scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "p3", Name: SecurityScopeToolName, Input: `{"action":"program_sync"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	loadedScope, err := store.LoadScope()
	require.NoError(t, err)
	require.Contains(t, loadedScope.Targets, strings.TrimPrefix(server.URL, "http://"))
	require.True(t, loadedScope.AllowActive, "sync must keep allow_active")

	// Workspace script saved through the scope tool and run through security_run.
	script := `console.log(JSON.stringify({type:'finding', title:'Exposed env file', severity:'high', template:'script:env', matched_at: process.env.ATLAS_TARGET + '/.env', description:'The script found APP_KEY in the response.', evidence_ids:['ev-env']}));
console.log(JSON.stringify({type:'evidence', id:'ev-env', kind:'exposure', summary:'APP_KEY exposed', excerpt:'GET /.env returned APP_KEY=base64:demo'}));`
	resp, err = scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "s1", Name: SecurityScopeToolName, Input: `{"action":"script_save","script":{"name":"check-env.js","content":` + jsonString(t, script) + `}}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"interpreter": "node"`)
	resp, err = scopeTool.Run(context.Background(), fantasy.ToolCall{ID: "s2", Name: SecurityScopeToolName, Input: `{"action":"scripts"}`})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "check-env.js")

	runInput := `{"adapter":"script","target":"` + server.URL + `","active":true,"script":"check-env.js","script_args":["one"]}`
	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "r1", Name: SecurityRunToolName, Input: runInput})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Exposed env file")
	run, err := store.LoadRun("latest")
	require.NoError(t, err)
	require.Len(t, run.Findings, 1)
	findingID := run.Findings[0].ID
	key := secops.FindingKey(run.Target, run.Findings[0])

	// Findings view exposes the key and supports triage through security_run.
	findingsResp, err := resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "f1", Name: SecurityResultsToolName, Input: `{"action":"findings","run_id":"` + run.ID + `"}`})
	require.NoError(t, err)
	require.False(t, findingsResp.IsError, findingsResp.Content)
	require.Contains(t, findingsResp.Content, key)

	triageInput := `{"action":"triage","run_id":"` + run.ID + `","finding_id":"` + findingID + `","triage":{"status":"confirmed","cvss":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H","impact":"Credentials exposed.","steps":"GET /.env","notes":"internal"}}`
	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "t1", Name: SecurityRunToolName, Input: triageInput})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"cvss_score": 9.8`)
	require.Contains(t, resp.Content, `"status": "confirmed"`)

	// Validation through the run tool records evidence and keeps the finding confirmed.
	validateInput := `{"action":"validate","run_id":"` + run.ID + `","finding_id":"` + findingID + `","validation":{"kind":"request","method":"GET","url":"` + server.URL + `/.env","expect_status":[200],"body_contains":["APP_KEY="]}}`
	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "v1", Name: SecurityRunToolName, Input: validateInput})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"status": "confirmed"`)
	require.Contains(t, resp.Content, "All expectations matched")

	// Bounty report format works through security_results.
	reportResp, err := resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "b1", Name: SecurityResultsToolName, Input: `{"action":"report","run_id":"` + run.ID + `","format":"bounty"}`})
	require.NoError(t, err)
	require.False(t, reportResp.IsError, reportResp.Content)
	require.Contains(t, reportResp.Content, "# Local Program")
	require.Contains(t, reportResp.Content, "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H")
	require.Contains(t, reportResp.Content, "Credentials exposed.")

	// Retest runs the script again and keeps the finding present.
	retestResp, err := runTool.Run(context.Background(), fantasy.ToolCall{ID: "rt1", Name: SecurityRunToolName, Input: `{"action":"retest","run_id":"` + run.ID + `"}`})
	require.NoError(t, err)
	require.False(t, retestResp.IsError, retestResp.Content)
	require.Contains(t, retestResp.Content, "Still present (1)")

	// Traffic/scripts program views are available from results.
	for _, action := range []string{"triage", "program", "scripts", "traffic"} {
		viewResp, runErr := resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "view-" + action, Name: SecurityResultsToolName, Input: `{"action":"` + action + `"}`})
		require.NoError(t, runErr)
		require.False(t, viewResp.IsError, viewResp.Content)
	}
}

func jsonString(t *testing.T, value string) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}
