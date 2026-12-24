package secops

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func proxyClient(t *testing.T, proxy *RecordingProxy, tlsConfig *tls.Config) *http.Client {
	t.Helper()
	proxyURL, err := url.Parse(proxy.URL())
	require.NoError(t, err)
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: tlsConfig}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func TestRecordingProxyRecordsRedactedTrafficAndBlocksOutOfScope(t *testing.T) {
	t.Parallel()
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "sid=topsecret; Path=/; HttpOnly; Secure")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"request_header":"` + r.Header.Get("X-Demo") + `"}`))
	}))
	defer inside.Close()
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("out-of-scope server must not be reached through the proxy")
		w.WriteHeader(http.StatusOK)
	}))
	defer outside.Close()

	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	_, err := scope.Add(strings.TrimPrefix(inside.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	proxy, err := StartRecordingProxy(context.Background(), root, scope.Check, ProxyOptions{CaptureBodies: true, MaxRecords: 20})
	require.NoError(t, err)
	defer func() { _ = proxy.Close() }()
	require.FileExists(t, proxy.CAFile())

	client := proxyClient(t, proxy, nil)
	req, err := http.NewRequest(http.MethodPost, inside.URL+"/hello?token=supersecret", strings.NewReader("name=atlas&password=hunter2"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer abcdefghijklmnop")
	req.Header.Set("X-Demo", "visible")
	resp, err := client.Do(req)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, string(body), `"ok":true`)

	// Out-of-scope targets are blocked before any connection is made.
	resp, err = client.Get(outside.URL + "/secret")
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	log := proxy.Log()
	require.Len(t, log.Records, 2)
	first := log.Records[0]
	require.Equal(t, http.StatusOK, first.Status)
	require.Equal(t, "POST", first.Method)
	require.NotContains(t, first.URL, "supersecret")
	require.NotContains(t, first.ReqHeaders.Get("Authorization"), "abcdefghijklmnop")
	require.NotContains(t, first.ReqBody, "hunter2")
	require.NotContains(t, first.RespHeaders.Get("Set-Cookie"), "topsecret")
	require.NotContains(t, first.RespBody, "topsecret")
	require.Contains(t, first.ReqBody, "atlas")

	second := log.Records[1]
	require.True(t, second.Blocked)
	require.Contains(t, second.BlockReason, "not covered by any authorized target")
	require.Equal(t, http.StatusForbidden, second.Status)

	// Evidence from a traffic record is hashed and redacted.
	ev := first.Evidence()
	require.Len(t, ev.SHA256, 64)
	require.NotContains(t, ev.Excerpt, "hunter2")
	require.NotContains(t, ev.Excerpt, "supersecret")

	// Persisted traffic logs round-trip.
	require.NoError(t, store.SaveTrafficLog(log))
	logs, err := store.ListTrafficLogs(10)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	require.Equal(t, 2, logs[0].Requests)
	require.Equal(t, 1, logs[0].Blocked)
	loaded, err := store.LoadTrafficLog(log.ID)
	require.NoError(t, err)
	require.Len(t, loaded.Records, 2)
	require.Contains(t, RenderTrafficLogMarkdown(loaded, 10), "Traffic log")
	require.NoError(t, store.DeleteTrafficLog(log.ID))
	_, err = store.LoadTrafficLog(log.ID)
	require.Error(t, err)
}

func TestRecordingProxyInterceptsHTTPSForAuthorizedHost(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("tls-ok:" + r.URL.Path))
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	_, err = scope.Add(upstreamURL.Host)
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	serverTransport := upstream.Client().Transport.(*http.Transport).Clone()
	proxy, err := StartRecordingProxy(context.Background(), root, scope.Check, ProxyOptions{CaptureBodies: true, Transport: serverTransport})
	require.NoError(t, err)
	defer func() { _ = proxy.Close() }()

	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(proxy.CAPEM()))
	client := proxyClient(t, proxy, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12})
	resp, err := client.Get(upstream.URL + "/secure")
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, string(body), "tls-ok:/secure")
	require.NoError(t, proxy.Close())

	log := proxy.Log()
	require.Len(t, log.Records, 1)
	require.Equal(t, "https://"+upstreamURL.Host+"/secure", log.Records[0].URL)
	require.Contains(t, log.Records[0].RespBody, "tls-ok:/secure")

	// The persisted CA is reused across sessions.
	proxy2, err := StartRecordingProxy(context.Background(), root, scope.Check, ProxyOptions{})
	require.NoError(t, err)
	_ = proxy2.Close()
	require.Equal(t, proxy.CAFile(), proxy2.CAFile())
}

func TestRecordingProxyRequiresLoopbackListen(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	scope := DefaultScope()
	_, err := StartRecordingProxy(context.Background(), root, scope.Check, ProxyOptions{Listen: "0.0.0.0:0"})
	require.ErrorContains(t, err, "loopback")
	if _, err := StartRecordingProxy(context.Background(), root, nil, ProxyOptions{}); err == nil {
		t.Fatal("expected authorization callback requirement")
	}
}
