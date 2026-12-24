package secops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuiltinTemplatesLoad(t *testing.T) {
	t.Parallel()
	templates, err := loadAllTemplates(t.TempDir())
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(templates), 20)
	seen := map[string]bool{}
	for _, tpl := range templates {
		require.Equal(t, "builtin", tpl.source)
		require.NotEmpty(t, tpl.name)
		require.True(t, tpl.severity.Valid())
		require.NotEmpty(t, tpl.requests)
		require.False(t, seen[tpl.id], "duplicate template id %s", tpl.id)
		seen[tpl.id] = true
	}
	require.True(t, seen["exposed-env"])
	require.True(t, seen["exposed-git"])

	svc := NewService(t.TempDir())
	infos, err := svc.Templates()
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(infos), 20)
	require.NotEmpty(t, infos[0].RequestCount)
}

func TestTemplateMatchersAndDSL(t *testing.T) {
	t.Parallel()
	resp := templateResponse{
		status:  200,
		headers: http.Header{"Content-Type": []string{"application/json"}, "X-Test": []string{"hello world"}},
		body:    []byte(`{"status":"ok","items":["a","b"]}`),
	}
	parse := func(yamlText string) compiledTemplate {
		t.Helper()
		tpl, err := parseTemplateDocument([]byte(yamlText), "test", "test.yaml")
		require.NoError(t, err)
		return tpl
	}
	base := `
id: matcher-test
info:
  name: Matcher test
  severity: medium
  tags: [test]
http:
  - method: GET
    path: ["{{BaseURL}}/x"]
    matchers-condition: and
    matchers:
`
	tpl := parse(base + `
      - type: status
        status: [200]
      - type: word
        part: header
        words: ["hello"]
      - type: regex
        part: body
        regex: ['"status"\s*:\s*"ok"']
`)
	ok, _ := matchTemplateRequest(tpl.requests[0], resp, nil)
	require.True(t, ok)
	resp.status = 404
	ok, _ = matchTemplateRequest(tpl.requests[0], resp, nil)
	require.False(t, ok)

	resp.status = 200
	dslTpl := parse(base + `
      - type: dsl
        dsl:
          - "status_code == 200 && contains(body, 'ok')"
          - "contains(header, 'Content-Type') && len(body) > 10"
          - "regex('\"status\"\\s*:\\s*\"ok\"', body)"
`)
	ok, _ = matchTemplateRequest(dslTpl.requests[0], resp, nil)
	require.True(t, ok)
	require.True(t, matchTemplateMatcher(dslTpl.requests[0].matchers[0], resp, nil))
	require.False(t, matchTemplateMatcher(compiledMatcher{typ: "dsl", condition: "or", dsl: []string{"status_code == 500"}}, resp, nil))

	// PATCH is accepted for bounded write checks; TRACE and other methods are
	// rejected.
	patchTpl, err := parseTemplateDocument([]byte(strings.Replace(base+`
      - type: status
        status: [200]
`, "method: GET", "method: PATCH", 1)), "test", "patch.yaml")
	require.NoError(t, err)
	require.Equal(t, "PATCH", patchTpl.requests[0].method)
	_, err = parseTemplateDocument([]byte(strings.Replace(base+`
      - type: status
        status: [200]
`, "method: GET", "method: TRACE", 1)), "test", "trace.yaml")
	require.ErrorContains(t, err, "unsupported method TRACE")
	// Bodies are only allowed on GET/HEAD/OPTIONS-free methods.
	_, err = parseTemplateDocument([]byte(strings.Replace(base+`
      - type: status
        status: [200]
`, "method: GET", "method: GET\n    body: \"a=1\"", 1)), "test", "bodyget.yaml")
	require.ErrorContains(t, err, "bodies require POST, PUT, PATCH or DELETE")
	_, err = parseTemplateDocument([]byte(base+`
      - type: regex
        regex: ["["]
`), "test", "badregex.yaml")
	require.Error(t, err)
	_, err = parseTemplateDocument([]byte(base+`
      - type: dsl
        dsl: ["unknown_function(body)"]
`), "test", "baddsl.yaml")
	require.Error(t, err)
}

func TestTemplatesAdapterRunsAgainstScopedTestServer(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/.env", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "test-key" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("APP_KEY=base64:demo\nDB_PASSWORD=secretvalue\nDEBUG=true\n"))
	})
	mux.HandleFunc("/.git/HEAD", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ref: refs/heads/main\n"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	svc := NewService(root)
	run, err := svc.Run(context.Background(), Request{
		Adapter: "templates", Target: server.URL, Active: true,
		Templates: []string{"exposed-env", "exposed-git"},
		Headers:   map[string]string{"X-API-Key": "test-key"},
	})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	require.GreaterOrEqual(t, len(run.Findings), 2)
	titles := map[string]bool{}
	for _, f := range run.Findings {
		require.Equal(t, "templates", f.Tool)
		require.Equal(t, StatusUnconfirmed, f.Status)
		require.NotEmpty(t, f.EvidenceIDs)
		titles[f.Title] = true
	}
	require.True(t, titles["Exposed .env configuration file"])
	require.True(t, titles["Exposed Git metadata"])
	require.NotContains(t, string(mustJSON(t, store, run.ID)), "secretvalue")
	require.NotContains(t, string(mustJSON(t, store, run.ID)), "test-key")

	// Severity and tag filters narrow the selection.
	run2, err := svc.Run(context.Background(), Request{
		Adapter: "templates", Target: server.URL, Active: true, Tags: []string{"git"},
	})
	require.NoError(t, err)
	require.NotEmpty(t, run2.Findings)
	for _, f := range run2.Findings {
		require.Equal(t, "Exposed Git metadata", f.Title)
	}
}

func mustJSON(t *testing.T, store *Store, id string) []byte {
	t.Helper()
	run, err := store.LoadRun(id)
	require.NoError(t, err)
	data, err := RenderJSON(run)
	require.NoError(t, err)
	return data
}

func TestTemplatesAdapterLoadsWorkspaceTemplateAndHonorsHeaders(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	templateDir := filepath.Join(root, ".atlas", "security", "templates")
	require.NoError(t, os.MkdirAll(templateDir, 0o755))
	custom := `id: custom-auth-check
info:
  name: Authenticated debug page exposed
  severity: high
  tags: [custom, debug]
  classification:
    cwe-id: CWE-489
http:
  - method: GET
    path: ["{{BaseURL}}/debug"]
    matchers-condition: and
    matchers:
      - type: status
        status: [200]
      - type: word
        part: body
        words: ["ATLAS_DEBUG_PANEL"]
`
	require.NoError(t, os.WriteFile(filepath.Join(templateDir, "custom.yaml"), []byte(custom), 0o644))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/debug" && r.Header.Get("Authorization") == "Bearer token123" {
			_, _ = w.Write([]byte("<h1>ATLAS_DEBUG_PANEL</h1>"))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	svc := NewService(root)
	run, err := svc.Run(context.Background(), Request{
		Adapter: "templates", Target: server.URL, Active: true,
		Templates: []string{".atlas/security/templates/custom.yaml"},
		Headers:   map[string]string{"Authorization": "Bearer token123"},
	})
	require.NoError(t, err)
	require.Len(t, run.Findings, 1)
	require.Equal(t, "Authenticated debug page exposed", run.Findings[0].Title)
	require.Equal(t, []string{"CWE-489"}, run.Findings[0].CWE)
	raw := string(mustJSON(t, store, run.ID))
	require.NotContains(t, raw, "token123")

	// Unknown template selector fails with a clear error.
	err = svc.Validate(Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"missing"}})
	require.NoError(t, err)
	_, err = svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"missing"}})
	require.ErrorContains(t, err, "unknown template")
}

func TestTemplatesAdapterRefusesOutOfScopeRedirect(t *testing.T) {
	t.Parallel()
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("out-of-scope redirect target must not be requested")
	}))
	defer outside.Close()
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, outside.URL+"/secret", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer inside.Close()

	root := t.TempDir()
	templateDir := filepath.Join(root, ".atlas", "security", "templates")
	require.NoError(t, os.MkdirAll(templateDir, 0o755))
	custom := `id: redirect-check
info:
  name: Redirect check
  severity: low
  tags: [redirect]
http:
  - method: GET
    path: ["{{BaseURL}}/redirect"]
    redirects: true
    matchers:
      - type: status
        status: [200]
`
	require.NoError(t, os.WriteFile(filepath.Join(templateDir, "redirect.yaml"), []byte(custom), 0o644))
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(inside.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	run, err := NewService(root).Run(context.Background(), Request{
		Adapter: "templates", Target: inside.URL, Active: true, Templates: []string{"redirect-check"},
	})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	found := false
	for _, f := range run.Findings {
		if f.Template == "template:redirect-out-of-scope" {
			found = true
		}
	}
	require.True(t, found)
}
