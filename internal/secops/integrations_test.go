package secops

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIntegrationsStoreAndSanitize(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	cfg, err := store.LoadIntegrations()
	require.NoError(t, err)
	require.Empty(t, cfg.Notifications)
	require.Equal(t, "127.0.0.1:0", cfg.OOB.Listen)
	require.Equal(t, 1500, cfg.OOB.WaitMS)

	bad := NotificationTarget{ID: "Bad ID", URL: "https://example.com/hook"}
	require.Error(t, bad.Validate())
	bad = NotificationTarget{ID: "ops", Kind: "email", URL: "https://example.com/hook"}
	require.Error(t, bad.Validate())
	bad = NotificationTarget{ID: "ops", URL: "ftp://example.com/hook"}
	require.Error(t, bad.Validate())
	bad = NotificationTarget{ID: "ops", URL: "https://user:pass@example.com/hook"}
	require.Error(t, bad.Validate())
	bad = NotificationTarget{ID: "ops", URL: "https://example.com/hook", Events: []string{"run.nope"}}
	require.Error(t, bad.Validate())

	target := NotificationTarget{
		ID: "Ops_Alerts", Kind: "slack", URL: "https://hooks.example.test/services/T000/B000/SECRETTOKEN",
		Events: []string{"run.completed", "plan.completed"}, MinSeverity: "HIGH", Secret: "signing-secret", Note: "SOC",
	}
	cfg, err = store.UpsertNotification(target)
	require.NoError(t, err)
	require.Len(t, cfg.Notifications, 1)
	saved := cfg.Notifications[0]
	require.Equal(t, "ops_alerts", saved.ID)
	require.Equal(t, "high", saved.MinSeverity)
	require.Equal(t, "https://hooks.example.test/services/T000/B000/SECRETTOKEN", saved.URL)
	require.FileExists(t, store.IntegrationsPath())

	sanitized := cfg.Sanitized()
	require.Equal(t, "https://hooks.example.test/[redacted]", sanitized.Notifications[0].URL)
	require.Equal(t, "[redacted]", sanitized.Notifications[0].Secret)
	require.NotContains(t, sanitized.Notifications[0].URL, "SECRETTOKEN")

	cfg, err = store.UpdateNotification("ops_alerts", func(n *NotificationTarget) error {
		n.Disabled = true
		return nil
	})
	require.NoError(t, err)
	require.True(t, cfg.Notifications[0].Disabled)
	_, err = store.UpdateNotification("missing", func(*NotificationTarget) error { return nil })
	require.ErrorContains(t, err, "not found")
	cfg, err = store.RemoveNotification("ops_alerts")
	require.NoError(t, err)
	require.Empty(t, cfg.Notifications)
	_, err = store.RemoveNotification("ops_alerts")
	require.ErrorContains(t, err, "not found")

	_, err = store.SetOOB(OOBConfig{Listen: "not-an-address"})
	require.Error(t, err)
	_, err = store.SetOOB(OOBConfig{PublicBase: "ftp://example.com"})
	require.Error(t, err)
	_, err = store.SetOOB(OOBConfig{WaitMS: 99999})
	require.Error(t, err)
	cfg, err = store.SetOOB(OOBConfig{Listen: "127.0.0.1:0", WaitMS: 800})
	require.NoError(t, err)
	require.Equal(t, 800, cfg.OOB.WaitMS)
}

func TestNotificationDeliveryEventsAndFilters(t *testing.T) {
	t.Parallel()
	type received struct {
		path    string
		headers http.Header
		body    string
	}
	var (
		mu      sync.Mutex
		got     []received
		webhook = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			got = append(got, received{path: r.URL.Path, headers: r.Header.Clone(), body: string(data)})
			mu.Unlock()
			if r.URL.Path == "/redirect" {
				http.Redirect(w, r, "/elsewhere", http.StatusFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
	)
	defer webhook.Close()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=()")
		_, _ = w.Write([]byte("<html><title>notify</title></html>"))
	}))
	defer target.Close()

	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(target.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	svc := NewService(root)

	// Minimum severity above anything the web baseline reports skips the event.
	_, err = store.UpsertNotification(NotificationTarget{
		ID: "generic", URL: webhook.URL + "/hook", Secret: "topsecret", Events: []string{EventRunCompleted}, MinSeverity: "critical",
	})
	require.NoError(t, err)
	run, err := svc.Run(context.Background(), Request{Adapter: "web", Target: target.URL, Active: true, MaxDurationSeconds: 20})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	mu.Lock()
	require.Empty(t, got, "min severity filter should skip low severity runs")
	mu.Unlock()

	// Disable the filter and verify payload, signature and event header.
	_, err = store.UpdateNotification("generic", func(n *NotificationTarget) error {
		n.MinSeverity = ""
		return nil
	})
	require.NoError(t, err)
	run, err = svc.Run(context.Background(), Request{Adapter: "web", Target: target.URL, Active: true, MaxDurationSeconds: 20})
	require.NoError(t, err)
	mu.Lock()
	require.Len(t, got, 1)
	first := got[0]
	mu.Unlock()
	require.Equal(t, "/hook", first.path)
	require.Equal(t, EventRunCompleted, first.headers.Get("X-Atlas-Event"))
	require.True(t, strings.HasPrefix(first.headers.Get("X-Atlas-Signature"), "sha256="))
	var envelope map[string]any
	require.NoError(t, json.Unmarshal([]byte(first.body), &envelope))
	require.Equal(t, EventRunCompleted, envelope["event"])
	require.Contains(t, envelope["text"], run.Adapter)

	// Slack and Discord targets get their native payload shapes; redirects
	// are not followed.
	_, err = store.UpsertNotification(NotificationTarget{ID: "slack", Kind: "slack", URL: webhook.URL + "/slack", Events: []string{EventRunCompleted}})
	require.NoError(t, err)
	_, err = store.UpsertNotification(NotificationTarget{ID: "discord", Kind: "discord", URL: webhook.URL + "/discord", Events: []string{EventRunCompleted}})
	require.NoError(t, err)
	_, err = store.UpsertNotification(NotificationTarget{ID: "redirect", URL: webhook.URL + "/redirect", Events: []string{EventRunCompleted}})
	require.NoError(t, err)
	results := svc.notifyRun(context.Background(), run)
	mu.Lock()
	byPath := map[string]received{}
	for _, item := range got {
		byPath[item.path] = item
	}
	mu.Unlock()
	require.Contains(t, byPath, "/slack")
	require.Contains(t, byPath, "/discord")
	require.NotContains(t, byPath, "/elsewhere", "redirects must not be followed")
	var slackBody map[string]string
	require.NoError(t, json.Unmarshal([]byte(byPath["/slack"].body), &slackBody))
	require.Contains(t, slackBody["text"], "[Atlas security]")
	var discordBody map[string]string
	require.NoError(t, json.Unmarshal([]byte(byPath["/discord"].body), &discordBody))
	require.Contains(t, discordBody["content"], "[Atlas security]")
	failed := false
	for _, result := range results {
		if result.TargetID == "redirect" {
			failed = result.Status == "failed"
		}
	}
	require.True(t, failed, "3xx responses are delivery failures and are not followed")

	// A failing run notifies run.failed even when minimum severity is set.
	target.Close()
	_, err = store.UpdateNotification("generic", func(n *NotificationTarget) error {
		n.Events = []string{EventRunFailed}
		n.MinSeverity = "critical"
		return nil
	})
	require.NoError(t, err)
	failedRun, err := svc.Run(context.Background(), Request{Adapter: "web", Target: target.URL, Active: true, MaxDurationSeconds: 20})
	require.Error(t, err)
	require.Equal(t, RunFailed, failedRun.Status)
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, item := range got {
			if item.path == "/hook" && item.headers.Get("X-Atlas-Event") == EventRunFailed {
				return true
			}
		}
		return false
	}, 2*time.Second, 20*time.Millisecond)
}

func TestPlanCompletionNotificationAndTestDelivery(t *testing.T) {
	t.Parallel()
	received := make(chan string, 8)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		received <- r.Header.Get("X-Atlas-Event") + "|" + string(data)
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		_, _ = w.Write([]byte("<html><title>plan</title></html>"))
	}))
	defer target.Close()

	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(target.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	svc := NewService(root)
	svc.runner.LookPath = func(string) (string, error) { return "", context.Canceled }
	_, err = store.UpsertNotification(NotificationTarget{
		ID: "plan-hook", URL: webhook.URL, Events: []string{EventPlanPartial, EventRunCompleted},
	})
	require.NoError(t, err)

	plan, err := svc.CreatePlan(PlanRequest{Preset: "web", Request: Request{Target: target.URL, Active: true, MaxDurationSeconds: 20}})
	require.NoError(t, err)
	final, err := svc.RunPlan(context.Background(), plan.ID)
	require.NoError(t, err)
	require.Equal(t, PlanPartial, final.Status)
	select {
	case payload := <-received:
		require.True(t, strings.HasPrefix(payload, EventPlanPartial+"|"), payload)
		require.Contains(t, payload, plan.ID)
	case <-time.After(2 * time.Second):
		t.Fatal("expected a plan.partial notification")
	}
	select {
	case extra := <-received:
		t.Fatalf("plan steps must not send per-run notifications, got %s", extra)
	case <-time.After(100 * time.Millisecond):
	}

	result, err := svc.SendTestNotification(context.Background(), "plan-hook")
	require.NoError(t, err)
	require.Equal(t, "sent", result.Status)
	require.Equal(t, 200, result.HTTPStatus)
	select {
	case payload := <-received:
		require.True(t, strings.HasPrefix(payload, "test|"), payload)
	case <-time.After(2 * time.Second):
		t.Fatal("expected a test notification")
	}
	_, err = svc.SendTestNotification(context.Background(), "missing")
	require.ErrorContains(t, err, "not found")
}

func TestOOBTemplateCallbackAndPostBody(t *testing.T) {
	t.Parallel()
	var (
		mu         sync.Mutex
		postBodies []string
	)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ssrf":
			url := r.URL.Query().Get("url")
			if url != "" {
				_, _ = http.Get(url) //nolint:gosec // test helper simulating a server-side fetch
			}
			_, _ = w.Write([]byte("fetched"))
		case "/echo":
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			postBodies = append(postBodies, string(data))
			mu.Unlock()
			if r.Method == http.MethodPost && strings.Contains(string(data), "probe=") {
				_, _ = w.Write([]byte("POST_MARKER"))
				return
			}
			http.Error(w, "no", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer target.Close()

	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(target.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	_, err = store.SetOOB(OOBConfig{WaitMS: 800})
	require.NoError(t, err)
	templateDir := store.Dir() + "/templates"
	require.NoError(t, writeTemplateForTest(templateDir, "oob-ssrf.yaml", `id: oob-ssrf
info:
  name: Blind callback probe
  severity: high
http:
  - method: GET
    path: ["{{BaseURL}}/ssrf?url={{CallbackURL}}"]
    matchers:
      - type: oob
`))
	require.NoError(t, writeTemplateForTest(templateDir, "post-echo.yaml", `id: post-echo
info:
  name: POST body echo
  severity: medium
http:
  - method: POST
    path: ["{{BaseURL}}/echo"]
    headers:
      Content-Type: application/x-www-form-urlencoded
    body: "probe={{Host}}"
    matchers:
      - type: status
        status: [200]
      - type: word
        part: body
        words: ["POST_MARKER"]
    matchers-condition: and
`))
	svc := NewService(root)
	run, err := svc.Run(context.Background(), Request{
		Adapter: "templates", Target: target.URL, Active: true, MaxDurationSeconds: 20,
		Templates: []string{"oob-ssrf", "post-echo"},
	})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	var titles []string
	for _, finding := range run.Findings {
		titles = append(titles, finding.Template+":"+finding.Title)
	}
	require.Contains(t, titles, "template:oob-ssrf:Blind callback probe")
	require.Contains(t, titles, "template:post-echo:POST body echo")
	var oobEvidence *Evidence
	for i := range run.Evidence {
		if run.Evidence[i].Kind == "template:oob-ssrf" {
			oobEvidence = &run.Evidence[i]
		}
	}
	require.NotNil(t, oobEvidence)
	require.Contains(t, oobEvidence.Excerpt, "callback: GET /")
	mu.Lock()
	require.NotEmpty(t, postBodies)
	require.True(t, strings.HasPrefix(postBodies[0], "probe="))
	mu.Unlock()

	templates, err := svc.Templates()
	require.NoError(t, err)
	foundCallback := false
	for _, tpl := range templates {
		if tpl.ID == "oob-ssrf" {
			foundCallback = tpl.UsesCallback
		}
	}
	require.True(t, foundCallback)
}

func writeTemplateForTest(dir, name, content string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(dir+"/"+name, []byte(content), 0o644)
}

func itoa(v int) string { return strconv.Itoa(v) }

func TestPortsAdapterNativeScan(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	// Pick a closed port by opening and closing a listener.
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	require.NoError(t, closedLn.Close())

	expr := itoa(port) + "," + itoa(closedPort)
	result, err := portsAdapter{}.Execute(context.Background(), Request{Adapter: "ports", Target: "127.0.0.1", Active: true, Ports: expr}, nil)
	require.NoError(t, err)
	require.Len(t, result.Findings, 1)
	require.Equal(t, "ports:"+itoa(port)+"/tcp", result.Findings[0].Template)
	require.Equal(t, "127.0.0.1:"+itoa(port), result.Findings[0].MatchedAt)
	require.Equal(t, SeverityInfo, result.Findings[0].Severity)
	require.Len(t, result.Evidence, 1)
	require.Contains(t, result.Evidence[0].Excerpt, `"port": `+itoa(port))

	_, err = parsePortExpression("1-2000")
	require.ErrorContains(t, err, "more than 1024")
	_, err = parsePortExpression("abc")
	require.Error(t, err)
	ports, err := parsePortExpression("")
	require.NoError(t, err)
	require.NotEmpty(t, ports)

	// Scope still applies when an authorizer is provided.
	_, err = portsAdapter{}.Execute(context.Background(), Request{Adapter: "ports", Target: "127.0.0.1", Active: true, Ports: itoa(port)}, func(string) error {
		return ErrOutOfScope
	})
	require.ErrorIs(t, err, ErrOutOfScope)
}

func TestCrawlAdapterSameOriginOnly(t *testing.T) {
	t.Parallel()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("external"))
	}))
	defer other.Close()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><head><title>Home</title><script src="/app.js"></script></head><body>
<a href="/about">About</a><a href="/deep">Deep</a><a href="#frag">Frag</a><a href="mailto:x@example.com">mail</a>
<form action="/submit"></form><a href="` + other.URL + `/external">External</a></body></html>`))
		case "/about":
			_, _ = w.Write([]byte(`<html><title>About</title><a href="/deep">Deep</a></html>`))
		case "/deep":
			_, _ = w.Write([]byte(`<html><title>Deep</title><a href="/too-deep">Too deep</a></html>`))
		case "/too-deep":
			_, _ = w.Write([]byte(`<html><title>Too deep</title><a href="/beyond">Beyond</a></html>`))
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer server.Close()

	result, err := crawlAdapter{}.Execute(context.Background(), Request{Adapter: "crawl", Target: server.URL, Active: true}, nil)
	require.NoError(t, err)
	urls := map[string]bool{}
	for _, finding := range result.Findings {
		urls[finding.MatchedAt] = true
	}
	require.True(t, urls[server.URL] || urls[server.URL+"/"], "start URL should be recorded")
	require.True(t, urls[server.URL+"/about"])
	require.True(t, urls[server.URL+"/deep"])
	require.True(t, urls[server.URL+"/too-deep"])
	require.NotContains(t, urls, server.URL+"/beyond", "depth 2 links are not followed")
	for discovered := range urls {
		require.False(t, strings.HasPrefix(discovered, other.URL), "must stay on the same origin: %s", discovered)
	}
	require.NotEmpty(t, result.Evidence)
	require.Contains(t, result.Evidence[0].Excerpt, `"url"`)

	// An authorizer refusal on the start URL fails the crawl.
	_, err = crawlAdapter{}.Execute(context.Background(), Request{Adapter: "crawl", Target: server.URL, Active: true}, func(string) error {
		return ErrOutOfScope
	})
	require.ErrorIs(t, err, ErrOutOfScope)
}
