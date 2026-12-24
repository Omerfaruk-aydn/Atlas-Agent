package secmcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func startTestServer(t *testing.T, opts Options) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := New(opts)
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "secmcp-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = session.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Error("MCP security server did not stop after the client closed")
		}
		cancel()
	})
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.NotNil(t, res)
	return res
}

func resultText(res *mcp.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	if text, ok := res.Content[0].(*mcp.TextContent); ok {
		return text.Text
	}
	return ""
}

func TestSecurityMCPServerReadOnlyAndScopedRun(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		_, _ = w.Write([]byte("<html><title>mcp test</title></html>"))
	}))
	defer server.Close()
	root := t.TempDir()
	store := secops.NewStore(root)
	scope := secops.DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	session := startTestServer(t, Options{Root: root})

	// Read-only reference lookup.
	res := callTool(t, session, "security_reference", map[string]any{"action": "search", "query": "ssrf"})
	require.False(t, res.IsError)
	require.Contains(t, resultText(res), "ssrf")

	// Scope mutation is refused without --allow-write.
	res = callTool(t, session, "security_scope", map[string]any{"action": "add", "targets": []string{"example.com"}})
	require.True(t, res.IsError)
	require.Contains(t, resultText(res), "allow-write")

	// Scope show works.
	res = callTool(t, session, "security_scope", map[string]any{"action": "show"})
	require.False(t, res.IsError)
	require.Contains(t, resultText(res), "allow_active")

	// Running an active adapter without active=true is rejected.
	res = callTool(t, session, "security_run", map[string]any{"adapter": "web", "target": server.URL})
	require.True(t, res.IsError)
	require.Contains(t, resultText(res), "active=true")

	// Authorized active web run succeeds and persists findings.
	res = callTool(t, session, "security_run", map[string]any{"adapter": "web", "target": server.URL, "active": true})
	require.False(t, res.IsError, resultText(res))
	var run secops.Run
	require.NoError(t, json.Unmarshal([]byte(resultText(res)), &run))
	require.Equal(t, secops.RunCompleted, run.Status)
	require.NotEmpty(t, run.Findings)

	// Results and coverage read from the same store.
	res = callTool(t, session, "security_results", map[string]any{"action": "list"})
	require.False(t, res.IsError)
	runs, ok := res.StructuredContent.([]any)
	require.True(t, ok, "expected structured list, got %T", res.StructuredContent)
	require.NotEmpty(t, runs)

	res = callTool(t, session, "security_results", map[string]any{"action": "coverage"})
	require.False(t, res.IsError)
	require.Contains(t, resultText(res), "total_runs")

	res = callTool(t, session, "security_results", map[string]any{"action": "assets"})
	require.False(t, res.IsError)
	require.Contains(t, resultText(res), "assets")

	res = callTool(t, session, "security_results", map[string]any{"action": "report", "run_id": run.ID, "format": "html"})
	require.False(t, res.IsError)
	require.Contains(t, resultText(res), "<!doctype html>")

	// Unknown adapter surfaces a clear error.
	res = callTool(t, session, "security_run", map[string]any{"adapter": "nope", "target": server.URL, "active": true})
	require.True(t, res.IsError)
	require.Contains(t, resultText(res), "unknown adapter")
}

func TestSecurityMCPServerAllowWriteScopeMutation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	session := startTestServer(t, Options{Root: root, AllowWrite: true})
	res := callTool(t, session, "security_scope", map[string]any{"action": "add", "targets": []string{"https://example.com"}, "allow_active": true, "note": "owner approved"})
	require.False(t, res.IsError, resultText(res))
	scope, err := secops.NewStore(root).LoadScope()
	require.NoError(t, err)
	require.Contains(t, scope.Targets, "example.com")
	require.True(t, scope.AllowActive)
	require.Equal(t, "owner approved", scope.Note)

	res = callTool(t, session, "security_plan", map[string]any{"action": "presets"})
	require.False(t, res.IsError)
	require.Contains(t, resultText(res), "network")
}

func TestSecurityMCPServerPlan(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	root := t.TempDir()
	store := secops.NewStore(root)
	scope := secops.DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	session := startTestServer(t, Options{Root: root})
	res := callTool(t, session, "security_plan", map[string]any{"action": "create", "preset": "web", "target": server.URL, "active": true})
	require.False(t, res.IsError, resultText(res))
	var plan secops.Plan
	require.NoError(t, json.Unmarshal([]byte(resultText(res)), &plan))
	require.Len(t, plan.Steps, 3)
	require.Equal(t, secops.PlanPending, plan.Status)

	res = callTool(t, session, "security_plan", map[string]any{"action": "run", "plan_id": plan.ID})
	require.False(t, res.IsError, resultText(res))
	var finished secops.Plan
	require.NoError(t, json.Unmarshal([]byte(resultText(res)), &finished))
	require.Equal(t, secops.PlanPartial, finished.Status, "nuclei missing is skipped by default")
	require.Equal(t, secops.StepCompleted, finished.Steps[0].Status)
}

func TestSecurityMCPBountyTool(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.env" {
			_, _ = w.Write([]byte("APP_KEY=base64:demo\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	root := t.TempDir()
	store := secops.NewStore(root)
	hostPort := strings.TrimPrefix(server.URL, "http://")
	scope := secops.DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(hostPort)
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	// Read-only server can read program/scripts/traffic/triage but cannot mutate.
	readOnly := startTestServer(t, Options{Root: root})
	res := callTool(t, readOnly, "security_bounty", map[string]any{"action": "program_show"})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, readOnly, "security_bounty", map[string]any{"action": "scripts"})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, readOnly, "security_bounty", map[string]any{"action": "traffic_list"})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, readOnly, "security_bounty", map[string]any{"action": "script_save", "script": map[string]any{"name": "x.js", "content": "console.log(1)"}})
	require.True(t, res.IsError)
	require.Contains(t, resultText(res), "allow-write")

	writable := startTestServer(t, Options{Root: root, AllowWrite: true})
	res = callTool(t, writable, "security_bounty", map[string]any{"action": "program_set", "program": map[string]any{"name": "MCP Program", "platform": "private", "handle": "mcp"}})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, writable, "security_bounty", map[string]any{"action": "program_add", "program": map[string]any{"asset": map[string]any{"target": hostPort, "type": "web"}}})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, writable, "security_bounty", map[string]any{"action": "program_exclude", "targets": []string{"excluded.example"}})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, writable, "security_bounty", map[string]any{"action": "program_sync"})
	require.False(t, res.IsError, resultText(res))
	synced, err := store.LoadScope()
	require.NoError(t, err)
	require.Contains(t, synced.Targets, hostPort)
	require.Contains(t, synced.Exclude, "excluded.example")
	require.True(t, synced.AllowActive)

	res = callTool(t, writable, "security_bounty", map[string]any{"action": "script_save", "script": map[string]any{"name": "probe.js", "content": "console.log(JSON.stringify({type:'finding',title:'MCP script finding',severity:'low'}));"}})
	require.False(t, res.IsError, resultText(res))

	// Run templates through security_run, then validate and triage via security_bounty.
	res = callTool(t, writable, "security_run", map[string]any{"adapter": "templates", "target": server.URL, "active": true, "templates": []string{"exposed-env"}})
	require.False(t, res.IsError, resultText(res))
	var run secops.Run
	require.NoError(t, json.Unmarshal([]byte(resultText(res)), &run))
	require.Len(t, run.Findings, 1)
	findingID := run.Findings[0].ID

	res = callTool(t, writable, "security_results", map[string]any{"action": "findings", "run_id": run.ID})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), "K-")

	res = callTool(t, writable, "security_bounty", map[string]any{"action": "triage_set", "run_id": run.ID, "finding_id": findingID, "triage": map[string]any{"status": "confirmed", "cvss": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), `"cvss_score":9.8`)

	res = callTool(t, writable, "security_bounty", map[string]any{"action": "validate", "run_id": run.ID, "finding_id": findingID, "validation": map[string]any{"kind": "request", "method": "GET", "url": server.URL + "/.env", "expect_status": []int{200}, "body_contains": []string{"APP_KEY="}}})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), `"status":"confirmed"`)

	res = callTool(t, writable, "security_bounty", map[string]any{"action": "validate"})
	require.True(t, res.IsError)
	require.Contains(t, res.Content[0].(*mcp.TextContent).Text, "finding_id")

	res = callTool(t, writable, "security_bounty", map[string]any{"action": "traffic_show", "traffic_id": "missing"})
	require.True(t, res.IsError)
	res = callTool(t, writable, "security_bounty", map[string]any{"action": "nope"})
	require.True(t, res.IsError)
}
