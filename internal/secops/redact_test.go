package secops

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testNow() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

func TestRedactSecretsRemovesCredentials(t *testing.T) {
	t.Parallel()
	input := strings.Join([]string{
		"GET /admin?token=abc123&keep=1 HTTP/1.1",
		"Authorization: Bearer supersecrettokenvalue",
		"Cookie: session=secret-cookie-value",
		"Set-Cookie: sid=another-secret; Path=/; HttpOnly",
		`{"password":"hunter2","api_key":"sk-1234567890abcdefghij","name":"demo"}`,
		"https://user:pass@example.com/path",
		"github token ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ012345",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnopqrstuvwxyz",
		"-----BEGIN RSA PRIVATE KEY-----",
		"secret-key-material",
		"-----END RSA PRIVATE KEY-----",
	}, "\n")
	out := RedactSecrets(input)
	for _, secret := range []string{
		"abc123", "supersecrettokenvalue", "secret-cookie-value", "another-secret",
		"hunter2", "sk-1234567890abcdefghij", "user:pass", "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ012345",
		"eyJhbGciOiJIUzI1NiJ9", "secret-key-material",
	} {
		require.NotContains(t, out, secret)
	}
	require.Contains(t, out, "keep=1")
	require.Equal(t, out, RedactSecrets(out))
}

func TestRedactHeadersMasksCookieValues(t *testing.T) {
	t.Parallel()
	headers := map[string][]string{
		"Set-Cookie": {"sid=topsecret; Path=/; HttpOnly; SameSite=Lax"},
		"Cookie":     {"a=b"},
		"Server":     {"demo"},
	}
	out := RedactHeaders(headers)
	require.NotContains(t, out, "topsecret")
	require.NotContains(t, out, "a=b")
	require.Contains(t, out, "sid=[redacted]; Path=/; HttpOnly; SameSite=Lax")
	require.Contains(t, out, "Server: demo")
}

func TestEvidenceIsRedactedBeforeHashing(t *testing.T) {
	t.Parallel()
	ev := newEvidence("http-headers", "test", "secret response", "Set-Cookie: sid=topsecret; Path=/\nAuthorization: Bearer abcdefghijklmnop")
	require.NotContains(t, ev.Excerpt, "topsecret")
	require.NotContains(t, ev.Excerpt, "abcdefghijklmnop")
	require.Equal(t, HashString(ev.Excerpt), ev.SHA256)

	raw := []Evidence{{Kind: "http-headers", Source: "test", Summary: "raw", Excerpt: "https://example.test/cb?password=supersecret&token=abc123"}}
	_, clean := normalizeFindings("web", "https://example.com", testNow(), nil, raw)
	require.Len(t, clean, 1)
	require.NotContains(t, clean[0].Excerpt, "supersecret")
	require.NotContains(t, clean[0].Excerpt, "abc123")
	require.Equal(t, HashString(clean[0].Excerpt), clean[0].SHA256)
}

func TestDiffRuns(t *testing.T) {
	t.Parallel()
	base := Run{ID: "run-a", Adapter: "web", Target: "https://example.com", Findings: []Finding{
		{ID: "F-1", Tool: "web", Template: "web:hsts", Title: "Missing HSTS header", Severity: SeverityMedium, Status: StatusUnconfirmed, MatchedAt: "https://example.com"},
		{ID: "F-2", Tool: "nuclei", Template: "xss", Title: "XSS", Severity: SeverityHigh, Status: StatusUnconfirmed, MatchedAt: "https://example.com/x"},
	}}
	target := Run{ID: "run-b", Adapter: "web", Target: "https://example.com", Findings: []Finding{
		{ID: "F-3", Tool: "web", Template: "web:hsts", Title: "Missing HSTS header", Severity: SeverityMedium, Status: StatusUnconfirmed, MatchedAt: "https://example.com"},
		{ID: "F-4", Tool: "web", Template: "web:csp", Title: "Missing Content-Security-Policy", Severity: SeverityMedium, Status: StatusUnconfirmed, MatchedAt: "https://example.com"},
	}}
	diff := DiffRuns(base, target)
	require.Len(t, diff.Unchanged, 1)
	require.Equal(t, "F-3", diff.Unchanged[0].ID)
	require.Len(t, diff.Added, 1)
	require.Equal(t, "Missing Content-Security-Policy", diff.Added[0].Title)
	require.Len(t, diff.Removed, 1)
	require.Equal(t, "XSS", diff.Removed[0].Title)
	md := RenderDiffMarkdown(diff)
	require.Contains(t, md, "**Added:** 1")
	require.Contains(t, md, "## Removed (1)")
}

func TestWebAdapterAuditFindsBaselineIssues(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") == corsProbeOrigin {
			w.Header().Set("Access-Control-Allow-Origin", corsProbeOrigin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Server", "demo-server/1.0")
		w.Header().Set("Set-Cookie", "sid=supersecretcookie; Path=/")
		_, _ = w.Write([]byte(`<html><head><title>Index of /</title></head></html>`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	res, err := webAdapter{}.Execute(context.Background(), Request{Adapter: "web", Target: server.URL, Active: true}, nil)
	require.NoError(t, err)
	require.NotEmpty(t, res.Findings)
	titles := map[string]bool{}
	for _, f := range res.Findings {
		require.Equal(t, StatusUnconfirmed, f.Status)
		require.Equal(t, "web", f.Tool)
		titles[f.Title] = true
	}
	require.True(t, titles["Missing Content-Security-Policy"], titles)
	require.True(t, titles["Missing X-Content-Type-Options: nosniff"], titles)
	require.True(t, titles["Missing clickjacking protection"], titles)
	require.True(t, titles["Server technology disclosed"], titles)
	require.True(t, titles["Cookie sid missing HttpOnly flag"], titles)
	require.True(t, titles["CORS reflects arbitrary origin with credentials"], titles)
	require.True(t, titles["Directory listing appears enabled"], titles)
	// HTTP target must not report HSTS, which only applies to HTTPS.
	require.False(t, titles["Missing HSTS header"], titles)
	for _, ev := range res.Evidence {
		require.NotContains(t, ev.Excerpt, "supersecretcookie")
	}
}

func TestWebAdapterDoesNotFollowOutOfScopeRedirect(t *testing.T) {
	t.Parallel()
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("out-of-scope redirect target must not be requested")
	}))
	defer outside.Close()
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, outside.URL+"/secret", http.StatusFound)
	}))
	defer inside.Close()

	authorize := func(raw string) error {
		if strings.Contains(raw, outside.URL) {
			return ErrOutOfScope
		}
		return nil
	}
	res, err := webAdapter{}.Execute(context.Background(), Request{Adapter: "web", Target: inside.URL, Active: true}, authorize)
	require.NoError(t, err)
	found := false
	for _, f := range res.Findings {
		if f.Title == "Redirect target leaves authorized scope (not followed)" {
			found = true
			require.Equal(t, SeverityMedium, f.Severity)
		}
	}
	require.True(t, found)
}

func TestWebAdapterTLSExpiryAndVersionEvidence(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	res, err := webAdapter{}.Execute(context.Background(), Request{Adapter: "web", Target: server.URL, Active: true}, nil)
	require.NoError(t, err)
	// Production client rejects the httptest certificate, then inspects TLS
	// without trusting it for the remaining checks.
	titles := map[string]bool{}
	for _, f := range res.Findings {
		titles[f.Title] = true
	}
	require.True(t, titles["TLS certificate validation failed"], titles)
	require.True(t, titles["Missing X-Content-Type-Options: nosniff"], titles)
	// A trusted client gets normal TLS details without the trust finding.
	res2, err := runWebAudit(context.Background(), Request{Adapter: "web", Target: server.URL, Active: true}, nil, server.Client())
	require.NoError(t, err)
	foundTLS := false
	for _, ev := range res2.Evidence {
		if ev.Kind == "tls" {
			foundTLS = true
			var doc map[string]any
			require.NoError(t, json.Unmarshal([]byte(ev.Excerpt), &doc))
			require.Equal(t, "TLS 1.3", doc["tls_version"])
		}
	}
	require.True(t, foundTLS)
	for _, f := range res2.Findings {
		require.NotEqual(t, "TLS certificate validation failed", f.Title)
	}
}

type fakeDNSResolver struct {
	ips []net.IP
	mx  []*net.MX
	ns  []*net.NS
	txt map[string][]string
	err error
}

func (f fakeDNSResolver) LookupIP(_ context.Context, _, _ string) ([]net.IP, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.ips, nil
}
func (f fakeDNSResolver) LookupCNAME(context.Context, string) (string, error) {
	return "example.com.", nil
}
func (f fakeDNSResolver) LookupMX(context.Context, string) ([]*net.MX, error) { return f.mx, nil }
func (f fakeDNSResolver) LookupNS(context.Context, string) ([]*net.NS, error) { return f.ns, nil }
func (f fakeDNSResolver) LookupTXT(_ context.Context, host string) ([]string, error) {
	return f.txt[host], nil
}

func TestDNSAdapterFindsMissingPolicies(t *testing.T) {
	t.Parallel()
	fake := fakeDNSResolver{
		ips: []net.IP{net.ParseIP("93.184.216.34"), net.ParseIP("2606:2800:220:1:248:1893:25c8:1946")},
		mx:  []*net.MX{{Host: "mail.example.com.", Pref: 10}},
		ns:  []*net.NS{{Host: "ns1.example.com."}},
		txt: map[string][]string{"example.com": {"v=spf1 +all"}},
	}
	res, err := dnsAdapter{resolver: fake}.Execute(context.Background(), Request{Adapter: "dns", Target: "https://example.com"}, nil)
	require.NoError(t, err)
	titles := map[string]bool{}
	for _, f := range res.Findings {
		titles[f.Title] = true
		require.Equal(t, "dns", f.Tool)
		require.Equal(t, StatusUnconfirmed, f.Status)
	}
	require.True(t, titles["DNS address records"], titles)
	require.True(t, titles["DNS mail exchangers"], titles)
	require.True(t, titles["Permissive SPF policy (+all)"], titles)
	require.True(t, titles["Missing DMARC record"], titles)

	_, err = dnsAdapter{resolver: fake}.Execute(context.Background(), Request{Adapter: "dns", Target: "93.184.216.34"}, nil)
	require.Error(t, err)
	_, err = dnsAdapter{resolver: fakeDNSResolver{err: &net.DNSError{Err: "no such host", Name: "example.com"}}}.Execute(context.Background(), Request{Adapter: "dns", Target: "example.com"}, nil)
	require.Error(t, err)
}

func TestAdditionalAdapterParsersAndArgs(t *testing.T) {
	t.Parallel()
	// Subfinder
	args, err := subfinderAdapter{}.BuildArgs(Request{Target: "https://example.com"}, t.TempDir())
	require.NoError(t, err)
	require.Contains(t, args, "-json")
	_, err = subfinderAdapter{}.BuildArgs(Request{Target: "93.184.216.34"}, t.TempDir())
	require.Error(t, err)
	subOut := `{"host":"api.example.com","input":"example.com","source":"crtsh"}
{"host":"api.example.com","input":"example.com","source":"crtsh"}
{"host":"www.example.com","input":"example.com","source":"passive"}`
	res, err := subfinderAdapter{}.Parse(context.Background(), Request{Target: "example.com"}, t.TempDir(), []byte(subOut), nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 2)
	require.Equal(t, "Subdomain api.example.com", res.Findings[0].Title)
	require.Equal(t, "recon", subfinderAdapter{}.Info().Category)
	require.False(t, subfinderAdapter{}.Info().Active)

	// httpx
	args, err = httpxAdapter{}.BuildArgs(Request{Target: "example.com", RateLimit: 20}, t.TempDir())
	require.NoError(t, err)
	require.Contains(t, args, "https://example.com")
	require.Contains(t, args, "-json")
	httpOut := `{"url":"https://example.com","status_code":200,"title":"Example","webserver":"nginx","tech":["React","Nginx"]}
{"url":"https://example.com","status_code":200,"title":"Example"}`
	res, err = httpxAdapter{}.Parse(context.Background(), Request{Target: "example.com"}, t.TempDir(), []byte(httpOut), nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 1)
	require.Equal(t, "Live endpoint https://example.com", res.Findings[0].Title)
	require.Contains(t, res.Findings[0].Description, "React")

	// katana
	args, err = katanaAdapter{}.BuildArgs(Request{Target: "https://example.com", RateLimit: 5}, t.TempDir())
	require.NoError(t, err)
	require.Contains(t, args, "-jsonl")
	katanaOut := `{"url":"https://example.com/login","method":"GET","status_code":200,"content_length":120,"content_type":"text/html"}
{"url":"https://example.com/api/users","method":"POST","status_code":201,"content_length":10}
not json`
	res, err = katanaAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), []byte(katanaOut), nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 2)
	require.Equal(t, "Endpoint POST https://example.com/api/users", res.Findings[1].Title)
	require.Equal(t, "katana:post", res.Findings[1].Template)
}

func TestServiceRunsNativeWebAdapterAndRejectsWrongScope(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("Content-Type", "text/plain")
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
	run, err := svc.Run(context.Background(), Request{Adapter: "web", Target: server.URL, Active: true})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	require.NotEmpty(t, run.Command)
	require.Equal(t, "atlas-native", run.Command[0])
	require.NotEmpty(t, run.Findings)

	tools := svc.Tools()
	foundNative := false
	for _, tool := range tools {
		if tool.ID == "web" || tool.ID == "dns" {
			foundNative = true
			require.True(t, tool.Native)
			require.True(t, tool.Installed)
			require.Equal(t, "built-in", tool.Path)
		}
	}
	require.True(t, foundNative)

	_, err = svc.Run(context.Background(), Request{Adapter: "web", Target: "https://evil.test", Active: true})
	require.ErrorIs(t, err, ErrOutOfScope)
}

func TestServiceCancelAsyncRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add("example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	svc := NewService(root)
	started := make(chan struct{})
	svc.runner = &Runner{
		LookPath: func(string) (string, error) { return "nuclei", nil },
		Now:      testNow,
		Exec: func(ctx context.Context, _ string, _ []string, _ string) (ExecResult, error) {
			close(started)
			<-ctx.Done()
			return ExecResult{}, ctx.Err()
		},
	}
	queued, err := svc.Start(Request{Adapter: "nuclei", Target: "https://example.com", Active: true})
	require.NoError(t, err)
	<-started
	require.NoError(t, svc.Cancel(queued.ID))
	require.Eventually(t, func() bool {
		run, loadErr := store.LoadRun(queued.ID)
		return loadErr == nil && run.Status == RunFailed && strings.Contains(run.Error, "canceled")
	}, 5*time.Second, 10*time.Millisecond)
	require.Error(t, svc.Cancel("missing-run"))
}
