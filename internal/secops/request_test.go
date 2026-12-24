package secops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRequestHeadersValidationAndSanitization(t *testing.T) {
	t.Parallel()
	req := normalizeRequestHeaders(Request{Headers: map[string]string{"authorization": "Bearer supersecret", "x-custom": "value"}, Cookies: "sid=secret"})
	require.NoError(t, validateRequestHeaders(req))
	clean := sanitizeRequest(req)
	require.Equal(t, "[redacted]", clean.Headers["Authorization"])
	require.Equal(t, "value", clean.Headers["X-Custom"])
	require.Equal(t, "[redacted]", clean.Cookies)
	require.NotContains(t, clean.Headers["Authorization"], "supersecret")

	bad := []Request{
		{Headers: map[string]string{"Bad Header": "x"}},
		{Headers: map[string]string{"Host": "evil.test"}},
		{Headers: map[string]string{"X-Test": "a\r\nInjected: yes"}},
		{Headers: map[string]string{"X-Test": ""}},
		{Cookies: "a=b\nc=d"},
	}
	for _, candidate := range bad {
		require.Error(t, validateRequestHeaders(normalizeRequestHeaders(candidate)))
	}
}

func TestServiceRejectsHeadersOnExternalAdapters(t *testing.T) {
	t.Parallel()
	svc, _ := testService(t, func(context.Context, string, []string, string) (ExecResult, error) {
		t.Fatal("exec must not run")
		return ExecResult{}, nil
	})
	_, err := svc.Run(context.Background(), Request{Adapter: "nuclei", Target: "https://example.com", Active: true, Headers: map[string]string{"Authorization": "Bearer x"}})
	require.ErrorIs(t, err, ErrInvalidRun)
	require.Contains(t, err.Error(), "native web, templates, crawl and browser")
}

func TestWebAdapterAppliesAuthAndPersistsRedactedOptions(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer auth-token-secret" || !strings.Contains(r.Header.Get("Cookie"), "session=cookie-secret") {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><title>auth ok</title></html>"))
	}))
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
		Adapter: "web", Target: server.URL, Active: true,
		Headers: map[string]string{"Authorization": "Bearer auth-token-secret"},
		Cookies: "session=cookie-secret",
	})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	// Missing headers findings should not include unauthorized/redirect errors.
	for _, f := range run.Findings {
		require.NotEqual(t, "Missing Content-Security-Policy", f.Title, "authorized response should be audited")
	}
	loaded, err := store.LoadRun(run.ID)
	require.NoError(t, err)
	require.Equal(t, "[redacted]", loaded.Options.Headers["Authorization"])
	require.Equal(t, "[redacted]", loaded.Options.Cookies)
	raw, err := RenderJSON(loaded)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "auth-token-secret")
	require.NotContains(t, string(raw), "cookie-secret")
	for _, ev := range loaded.Evidence {
		require.NotContains(t, ev.Excerpt, "auth-token-secret")
		require.NotContains(t, ev.Excerpt, "cookie-secret")
	}
}
