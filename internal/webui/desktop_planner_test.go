package webui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/stretchr/testify/require"
)

type desktopPlanUpstream struct {
	calls int
	do    func(context.Context, string, string, io.Reader, http.Header) (*http.Response, error)
}

func (u *desktopPlanUpstream) Do(ctx context.Context, method, path string, _ url.Values, body io.Reader, headers http.Header) (*http.Response, error) {
	u.calls++
	return u.do(ctx, method, path, body, headers)
}

func (*desktopPlanUpstream) ClientID() string { return "desktop-client" }

func desktopPlanGatewayFixture(u Upstream) http.Handler {
	g := &Gateway{opts: Options{Upstream: u}, hubs: map[string]*hub{"alias": {id: "actual-workspace"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/desktop-plan", g.withHub(g.handleDesktopPlan))
	return mux
}

const desktopPlanGatewayBody = `{"prompt":"task and previous results","image":"anBlZw=="}`
const desktopPlanGatewayPath = "/api/workspaces/alias/sessions/session/desktop-plan"

func TestDesktopPlanGatewayRelaysRawStreamThroughResolvedWorkspace(t *testing.T) {
	t.Parallel()
	stream := "data: {\"type\":\"text\",\"text\":\"move 1 2\\n\"}\n\ndata: {\"type\":\"done\"}\n\n"
	body := &desktopPlanChunkReader{data: stream}
	u := &desktopPlanUpstream{do: func(ctx context.Context, method, path string, request io.Reader, headers http.Header) (*http.Response, error) {
		require.Equal(t, http.MethodPost, method)
		require.Equal(t, "/workspaces/actual-workspace/sessions/session/desktop-plan", path)
		data, err := io.ReadAll(request)
		require.NoError(t, err)
		require.Equal(t, desktopPlanGatewayBody, string(data))
		require.Equal(t, "text/event-stream", headers.Get("Accept"))
		require.Equal(t, "application/json", headers.Get("Content-Type"))
		require.Empty(t, headers.Get("Authorization"), "account secrets belong only to the upstream client")
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), agent.DesktopPlanTimeout)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}, Body: body}, nil
	}}
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, desktopPlanGatewayPath, strings.NewReader(desktopPlanGatewayBody))
	desktopPlanGatewayFixture(u).ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, stream, w.Body.String())
	require.True(t, w.Flushed)
	require.True(t, body.closed)
	require.LessOrEqual(t, body.maxRead, 4096)
	require.Equal(t, 1, u.calls)
}

type desktopPlanChunkReader struct {
	data    string
	maxRead int
	closed  bool
}

func (r *desktopPlanChunkReader) Read(p []byte) (int, error) {
	r.maxRead = max(r.maxRead, len(p))
	if r.data == "" {
		return 0, io.EOF
	}
	n := min(len(p), len(r.data), 7)
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func (r *desktopPlanChunkReader) Close() error { r.closed = true; return nil }

func TestDesktopPlanGatewayValidatesRequestAndBoundsBody(t *testing.T) {
	t.Parallel()
	u := &desktopPlanUpstream{do: func(context.Context, string, string, io.Reader, http.Header) (*http.Response, error) {
		t.Fatal("invalid request reached upstream")
		return nil, nil
	}}
	h := desktopPlanGatewayFixture(u)
	for _, body := range []string{"", "null", "[]", "{}", desktopPlanGatewayBody + " {}", `{"prompt":"task","image":"a","system_prompt":"unsafe"}`, strings.Replace(desktopPlanGatewayBody, "task and previous results", strings.Repeat("x", agent.DesktopPlanMaxPromptBytes+1), 1)} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, desktopPlanGatewayPath, strings.NewReader(body)))
		require.Equal(t, http.StatusBadRequest, w.Code)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, desktopPlanGatewayPath, strings.NewReader(strings.Repeat("x", agent.DesktopPlanMaxBodyBytes+1))))
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/workspaces/missing/sessions/session/desktop-plan", strings.NewReader(desktopPlanGatewayBody)))
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Zero(t, u.calls)
}

func TestDesktopPlanGatewaySanitizesDisabledAndUpstreamFailures(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusForbidden, http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusInternalServerError, http.StatusOK} {
		u := &desktopPlanUpstream{do: func(context.Context, string, string, io.Reader, http.Header) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}, "Authorization": {"Bearer secret"}}, Body: io.NopCloser(strings.NewReader(`{"error":"secret https://private/provider/config"}`))}, nil
		}}
		w := httptest.NewRecorder()
		desktopPlanGatewayFixture(u).ServeHTTP(w, httptest.NewRequest(http.MethodPost, desktopPlanGatewayPath, strings.NewReader(desktopPlanGatewayBody)))
		require.GreaterOrEqual(t, w.Code, 400)
		require.NotContains(t, w.Body.String(), "secret")
		require.NotContains(t, w.Body.String(), "https://private")
		require.Empty(t, w.Header().Get("Authorization"))
		require.NotEqual(t, "text/event-stream", w.Header().Get("Content-Type"))
		if status == http.StatusForbidden {
			require.Equal(t, status, w.Code)
			require.Contains(t, w.Body.String(), "explicitly enabled")
		}
	}
	u := &desktopPlanUpstream{do: func(context.Context, string, string, io.Reader, http.Header) (*http.Response, error) {
		return nil, errors.New("secret https://private/config")
	}}
	w := httptest.NewRecorder()
	desktopPlanGatewayFixture(u).ServeHTTP(w, httptest.NewRequest(http.MethodPost, desktopPlanGatewayPath, strings.NewReader(desktopPlanGatewayBody)))
	require.Equal(t, http.StatusBadGateway, w.Code)
	require.NotContains(t, w.Body.String(), "secret")
}

func TestDesktopPlanGatewayBoundsChunksEventsAndTotalStream(t *testing.T) {
	t.Parallel()
	for _, stream := range []string{
		"data: " + strings.Repeat("x", desktopPlanRelayMaxEvent+1000),
		strings.Repeat("data: {}\r\n\r\n", desktopPlanRelayMaxBytes/12+2000),
	} {
		body := &desktopPlanChunkReader{data: stream}
		u := &desktopPlanUpstream{do: func(context.Context, string, string, io.Reader, http.Header) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}, nil
		}}
		w := httptest.NewRecorder()
		desktopPlanGatewayFixture(u).ServeHTTP(w, httptest.NewRequest(http.MethodPost, desktopPlanGatewayPath, strings.NewReader(desktopPlanGatewayBody)))
		require.Equal(t, http.StatusOK, w.Code)
		require.Less(t, w.Body.Len(), len(stream))
		require.LessOrEqual(t, w.Body.Len(), desktopPlanRelayMaxBytes)
		require.True(t, body.closed)
		require.LessOrEqual(t, body.maxRead, 4096)
	}
}

type desktopPlanBlockingBody struct {
	first  string
	closed chan struct{}
	once   sync.Once
}

func (b *desktopPlanBlockingBody) Read(p []byte) (int, error) {
	if b.first != "" {
		n := copy(p, b.first)
		b.first = b.first[n:]
		return n, nil
	}
	<-b.closed
	return 0, io.EOF
}

func (b *desktopPlanBlockingBody) Close() error { b.once.Do(func() { close(b.closed) }); return nil }

func TestDesktopPlanGatewayCancelClosesBlockedUpstreamWithoutLeaks(t *testing.T) {
	t.Parallel()
	body := &desktopPlanBlockingBody{first: "data: {\"type\":\"text\",\"text\":\"wait 1\\n\"}\n\n", closed: make(chan struct{})}
	u := &desktopPlanUpstream{do: func(context.Context, string, string, io.Reader, http.Header) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}, nil
	}}
	done := make(chan struct{})
	handler := desktopPlanGatewayFixture(u)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+desktopPlanGatewayPath, strings.NewReader(desktopPlanGatewayBody))
	require.NoError(t, err)
	rsp, err := srv.Client().Do(r)
	require.NoError(t, err)
	defer rsp.Body.Close()
	buf := make([]byte, 256)
	n, err := rsp.Body.Read(buf)
	require.NoError(t, err)
	require.Contains(t, string(buf[:n]), `"type":"text"`)
	cancel()
	select {
	case <-body.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not close upstream body")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("gateway handler leaked after cancellation")
	}
}
