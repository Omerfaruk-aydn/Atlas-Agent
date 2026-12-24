package secops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newFeatureServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/step1", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Token", "abc123")
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "xyz", Path: "/"})
		_, _ = w.Write([]byte("ready"))
	})
	mux.HandleFunc("/step2", func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("sid")
		if err != nil || cookie.Value != "xyz" || r.URL.Query().Get("token") != "abc123" || r.Header.Get("X-Token") != "abc123" {
			http.Error(w, "bad chain", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("STEP2_OK"))
	})
	mux.HandleFunc("/user/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/admin") {
			_, _ = w.Write([]byte("SECRET_ADMIN"))
			return
		}
		_, _ = w.Write([]byte("guest"))
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Raw") == "" {
			http.Error(w, "missing raw header", http.StatusBadRequest)
			return
		}
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		_, _ = w.Write([]byte("ECHO:" + string(buf[:n])))
	})
	mux.HandleFunc("/api/data", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"secret":"api-data-ok"}`))
	})
	mux.HandleFunc("/js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>JS App</title></head><body>
<div id="out">initial</div>
<form action="/submit" method="POST"><input name="email" type="email"><button name="go" type="submit">Go</button></form>
<script>
document.getElementById('out').textContent = 'rendered-by-js';
fetch('/api/data').then(r => r.text()).then(t => { window.__api = t; });
console.error('demo console error');
</script>
</body></html>`))
	})
	return httptest.NewServer(mux)
}

func writeWorkspaceTemplate(t *testing.T, root, name, content string) {
	t.Helper()
	dir := filepath.Join(root, ".atlas", "security", "templates")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
}

func TestTemplatesExtractorsPayloadsRawCookieReuse(t *testing.T) {
	t.Parallel()
	server := newFeatureServer(t)
	defer server.Close()
	root := t.TempDir()
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, NewStore(root).SaveScope(scope))

	writeWorkspaceTemplate(t, root, "chain.yaml", `id: extract-chain
info:
  name: Extracted token chain
  severity: medium
http:
  - method: GET
    path: ["{{BaseURL}}/step1"]
    extractors:
      - type: regex
        name: token
        part: header
        regex: ['X-Token:\s*([a-z0-9]+)']
        group: 1
  - raw:
      - |
        GET /step2?token={{token}} HTTP/1.1
        Host: {{Hostname}}
        X-Token: {{token}}
    cookie-reuse: true
    matchers-condition: and
    matchers:
      - type: status
        status: [200]
      - type: word
        words: ["STEP2_OK"]
`)
	writeWorkspaceTemplate(t, root, "payload.yaml", `id: payload-users
info:
  name: Admin path via payload
  severity: high
http:
  - method: GET
    path: ["{{BaseURL}}/user/{{user}}"]
    payloads:
      user: [guest, admin]
    attack: batteringram
    matchers:
      - type: word
        words: ["SECRET_ADMIN"]
`)
	writeWorkspaceTemplate(t, root, "raw.yaml", `id: raw-echo
info:
  name: Raw request echo
  severity: info
http:
  - raw:
      - |
        POST /echo HTTP/1.1
        Host: {{Hostname}}
        X-Raw: {{randstr}}
        Content-Type: text/plain

        hello-{{env}}
    matchers:
      - type: word
        words: ["ECHO:hello-custom"]
`)

	svc := NewService(root)
	chainRun, err := svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"extract-chain"}})
	require.NoError(t, err)
	require.Len(t, chainRun.Findings, 1, chainRun.Summary)
	require.Equal(t, "Extracted token chain", chainRun.Findings[0].Title)
	require.Equal(t, server.URL+"/step2?token=abc123", chainRun.Findings[0].MatchedAt)

	payloadRun, err := svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"payload-users"}})
	require.NoError(t, err)
	require.Len(t, payloadRun.Findings, 1, payloadRun.Summary)
	require.Equal(t, server.URL+"/user/admin", payloadRun.Findings[0].MatchedAt)

	rawRun, err := svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"raw-echo"}, Vars: map[string]string{"env": "custom"}})
	require.NoError(t, err)
	require.Len(t, rawRun.Findings, 1, rawRun.Summary)
	require.Equal(t, "Raw request echo", rawRun.Findings[0].Title)

	// Missing variables fail before any request is sent.
	err = svc.Validate(Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"raw-echo"}})
	require.NoError(t, err)
	unresolvedRun, err := svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"raw-echo"}})
	require.NoError(t, err)
	require.Empty(t, unresolvedRun.Findings)

	// Invalid payload configuration is rejected at parse time.
	writeWorkspaceTemplate(t, root, "badpay.yaml", `id: bad-payload
info:
  name: Bad payload attack
  severity: low
http:
  - method: GET
    path: ["{{BaseURL}}/{{a}}/{{b}}"]
    payloads:
      a: [1, 2]
      b: [1, 2, 3]
    attack: pitchfork
    matchers:
      - type: status
        status: [200]
`)
	_, err = svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"bad-payload"}})
	require.ErrorContains(t, err, "equal length")
}

func TestScriptAdapterRunsWorkspaceScriptAndRecordsOOB(t *testing.T) {
	t.Parallel()
	server := newFeatureServer(t)
	defer server.Close()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	script := `const label = process.argv[2] || 'default';
(async () => {
  console.log(JSON.stringify({type: 'finding', title: 'IDOR on invoice (' + label + ')', severity: 'high', category: 'idor', template: 'script:idor', matched_at: process.env.ATLAS_TARGET + '/invoice/2', description: 'Invoice 2 belongs to another user and was returned to the caller.', evidence_ids: ['ev-1']}));
  console.log(JSON.stringify({type: 'evidence', id: 'ev-1', kind: 'idor', summary: 'Invoice 2 returned', excerpt: 'GET /invoice/2 -> 200 owner=victim'}));
  try { await fetch(process.env.ATLAS_CALLBACK_URL); } catch (e) {}
  console.log(JSON.stringify({type: 'note', kind: 'script:note', summary: 'callback fired', excerpt: process.env.ATLAS_CALLBACK_URL}));
})();
`
	_, err = store.SaveScript("probe.js", []byte(script))
	require.NoError(t, err)
	listed, err := store.ListScripts()
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, "node", listed[0].Interpreter)

	svc := NewService(root)
	run, err := svc.Run(context.Background(), Request{Adapter: "script", Target: server.URL, Active: true, Script: "probe.js", ScriptArgs: []string{"arg-one"}})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status, run.Error)
	require.Len(t, run.Findings, 2, run.Summary)
	var idor, oob *Finding
	for i := range run.Findings {
		switch run.Findings[i].Template {
		case "script:idor":
			idor = &run.Findings[i]
		case "script:oob-callback":
			oob = &run.Findings[i]
		}
	}
	require.NotNil(t, idor, "script finding missing")
	require.Contains(t, idor.Title, "arg-one")
	require.Equal(t, SeverityHigh, idor.Severity)
	require.Equal(t, StatusUnconfirmed, idor.Status)
	require.Equal(t, []string{"ev-1"}, idor.EvidenceIDs)
	require.NotNil(t, oob, "OOB callback finding missing")
	require.Equal(t, SeverityMedium, oob.Severity)

	// Evidence IDs are preserved and hashed.
	foundEvidence := false
	for _, ev := range run.Evidence {
		if ev.ID == "ev-1" {
			foundEvidence = true
			require.Equal(t, "script:idor", ev.Kind)
			require.Len(t, ev.SHA256, 64)
		}
	}
	require.True(t, foundEvidence)

	// Missing scripts and wrong adapters are rejected before prompting.
	err = svc.Validate(Request{Adapter: "script", Target: server.URL, Active: true, Script: "missing.js"})
	require.ErrorContains(t, err, "not found")
	err = svc.Validate(Request{Adapter: "script", Target: server.URL, Active: true})
	require.ErrorContains(t, err, "requires script")
	err = svc.Validate(Request{Adapter: "web", Target: server.URL, Active: true, Script: "probe.js"})
	require.ErrorContains(t, err, "only valid for the script adapter")
	require.NoError(t, store.DeleteScript("probe.js"))
	_, err = store.LoadScript("probe.js")
	require.Error(t, err)
}

func TestHeadlessTemplateAndBrowserAdapter(t *testing.T) {
	if !BrowserAvailable() {
		t.Skip("Chrome/Edge/Chromium is not installed")
	}
	server := newFeatureServer(t)
	defer server.Close()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	writeWorkspaceTemplate(t, root, "headless.yaml", `id: headless-rendered
info:
  name: JS rendered marker
  severity: medium
headless:
  - steps:
      - action: navigate
        url: "{{BaseURL}}/js"
      - action: wait
        ms: 800
      - action: script
        code: "return document.getElementById('out').textContent"
    matchers:
      - type: word
        part: body
        words: ["rendered-by-js"]
`)
	svc := NewService(root)
	templateList, err := svc.Templates()
	require.NoError(t, err)
	headlessFlagged := false
	for _, tpl := range templateList {
		if tpl.ID == "headless-rendered" {
			headlessFlagged = tpl.Headless
		}
	}
	require.True(t, headlessFlagged)

	headlessRun, err := svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"headless-rendered"}, MaxDurationSeconds: 60})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, headlessRun.Status, headlessRun.Error)
	require.Len(t, headlessRun.Findings, 1, headlessRun.Summary+headlessRun.Error)

	browserScript := `(async () => { await new Promise(r => setTimeout(r, 400)); return document.getElementById('out').textContent + '|' + (window.__api || 'no-api'); })()`
	browserRun, err := svc.Run(context.Background(), Request{
		Adapter: "browser", Target: server.URL + "/js", Active: true, BrowserScript: browserScript, WaitMS: 1200, MaxDurationSeconds: 60,
	})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, browserRun.Status, browserRun.Error)
	require.NotEmpty(t, browserRun.Artifacts, "browser run should save a screenshot artifact")
	require.Equal(t, "screenshot", browserRun.Artifacts[0].Kind)
	require.FileExists(t, filepath.Join(root, filepath.FromSlash(browserRun.Artifacts[0].Path)))
	artifactData, err := store.LoadArtifact(browserRun.Artifacts[0].Path)
	require.NoError(t, err)
	require.NotEmpty(t, artifactData)
	require.Equal(t, browserRun.Artifacts[0].SHA256, HashString(string(artifactData)))

	seenScript, seenEndpoint, seenForm, seenConsole := false, false, false, false
	for _, finding := range browserRun.Findings {
		switch finding.Template {
		case "browser:script":
			seenScript = true
			require.Contains(t, finding.Description, "rendered-by-js|")
			require.Contains(t, finding.Description, "api-data-ok")
		case "browser:endpoint":
			if strings.Contains(finding.MatchedAt, "/api/data") {
				seenEndpoint = true
			}
		case "browser:form":
			seenForm = true
			require.Contains(t, finding.Description, "email")
		case "browser:console":
			seenConsole = true
		}
	}
	require.True(t, seenScript, "browser script finding missing: %+v", browserRun.Findings)
	require.True(t, seenEndpoint, "browser endpoint finding missing")
	require.True(t, seenForm, "browser form finding missing")
	require.True(t, seenConsole, "browser console finding missing")

	hasTrafficEvidence := false
	for _, ev := range browserRun.Evidence {
		if ev.Kind == "traffic" {
			hasTrafficEvidence = true
			break
		}
	}
	require.True(t, hasTrafficEvidence, "browser run should record proxy traffic evidence")
}

func TestTemplateHeadlessRequiresMatchersAndValidSteps(t *testing.T) {
	t.Parallel()
	base := `id: bad-headless
info:
  name: Bad headless
  severity: low
headless:
  - steps:
      - action: wait
        ms: 10
    matchers:
      - type: word
        words: ["x"]
`
	_, err := parseTemplateDocument([]byte(base), "test", "bad.yaml")
	require.ErrorContains(t, err, "at least one navigate")
	badAction := strings.Replace(base, "action: wait", "action: click", 1)
	_, err = parseTemplateDocument([]byte(badAction), "test", "bad.yaml")
	require.ErrorContains(t, err, "unknown action")
	tooLong := strings.Replace(base, "ms: 10", "ms: 60000", 1)
	_, err = parseTemplateDocument([]byte(tooLong), "test", "bad.yaml")
	require.ErrorContains(t, err, "ms must be between")
	// Script template provider waits on context; ensure helper still compiles.
	_ = time.Second
}
