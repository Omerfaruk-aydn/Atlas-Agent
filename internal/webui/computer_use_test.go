package webui

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/stretchr/testify/require"
)

type computerUseUpstreamCall struct {
	method string
	path   string
	body   string
}

type computerUseRecordingUpstream struct {
	Upstream
	mu    sync.Mutex
	calls []computerUseUpstreamCall
}

func (u *computerUseRecordingUpstream) Do(ctx context.Context, method, path string, query url.Values, body io.Reader, headers http.Header) (*http.Response, error) {
	if strings.HasSuffix(path, "/computer-use") {
		var data []byte
		if body != nil {
			var err error
			data, err = io.ReadAll(body)
			if err != nil {
				return nil, err
			}
			body = bytes.NewReader(data)
		}
		u.mu.Lock()
		u.calls = append(u.calls, computerUseUpstreamCall{method: method, path: path, body: string(data)})
		u.mu.Unlock()
	}
	return u.Upstream.Do(ctx, method, path, query, body, headers)
}

func (u *computerUseRecordingUpstream) snapshot() []computerUseUpstreamCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]computerUseUpstreamCall(nil), u.calls...)
}

func TestComputerUseGatewayLifecycleUsesExistingAgentAndPaths(t *testing.T) {
	var upstream *computerUseRecordingUpstream
	h := newHarness(t, func(opts *Options) {
		upstream = &computerUseRecordingUpstream{Upstream: opts.Upstream}
		opts.Upstream = upstream
	})
	b := h.signIn()
	ws := b.open(h.project)
	path := wsPath(ws.ID, "/computer-use")
	backendWS, err := h.srv.Backend().GetWorkspace(ws.ID)
	require.NoError(t, err)
	original := backendWS.Cfg.Config()

	require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/permission-mode"), map[string]string{"mode": "plan"}, nil))
	for _, step := range []struct {
		method string
		body   any
		want   computerUseState
	}{
		{http.MethodGet, nil, computerUseState{Enabled: true}},
		{http.MethodPost, map[string]bool{"enabled": true}, computerUseState{Enabled: true, Runtime: true}},
		{http.MethodGet, nil, computerUseState{Enabled: true, Runtime: true}},
		{http.MethodPost, map[string]bool{"enabled": false}, computerUseState{Runtime: true}},
		{http.MethodDelete, nil, computerUseState{Enabled: true}},
	} {
		var got map[string]bool
		require.Equal(t, http.StatusOK, b.json(step.method, path, step.body, &got))
		require.Equal(t, map[string]bool{"enabled": step.want.Enabled, "runtime": step.want.Runtime}, got, "only safe state fields reach the renderer")
		require.Equal(t, permission.ModePlan, backendWS.Permissions.Mode())
		allowed, err := backendWS.Permissions.Request(t.Context(), permission.CreatePermissionRequest{
			ToolName: "computer", Action: "click", Safe: true,
		})
		require.NoError(t, err)
		require.False(t, allowed, "plan mode continues to deny desktop execution")
	}
	require.Nil(t, original.Tools.Computer.Enabled)
	require.Nil(t, backendWS.Cfg.Config().Tools.Computer.Enabled)
	calls := upstream.snapshot()
	require.Len(t, calls, 5)
	for _, call := range calls {
		require.Equal(t, "/workspaces/"+ws.ID+"/computer-use", call.path)
		if call.method == http.MethodPost {
			require.Contains(t, []string{`{"enabled":true}`, `{"enabled":false}`}, call.body)
		} else {
			require.Empty(t, call.body)
		}
	}

	sess := b.newSession(ws.ID)
	b.prompt(ws.ID, sess.ID, "[[slow]]")
	require.Eventually(t, backendWS.AgentCoordinator.IsBusy, 30*time.Second, 20*time.Millisecond)
	require.Equal(t, http.StatusConflict, b.json(http.MethodPost, path, map[string]bool{"enabled": true}, nil))
	require.Equal(t, http.StatusOK, b.json(http.MethodPost, path, map[string]bool{"enabled": false}, nil))
	require.False(t, backendWS.Cfg.Config().Tools.Computer.IsEnabled())
	require.Equal(t, http.StatusOK, b.json(http.MethodDelete, path, nil, nil))
	require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/sessions/", sess.ID, "/cancel"), nil, nil))
	h.waitIdle(ws.ID, sess.ID, 30*time.Second)
}

func TestComputerUseGatewayGuardsAndValidation(t *testing.T) {
	var upstream *computerUseRecordingUpstream
	h := newHarness(t, func(opts *Options) {
		upstream = &computerUseRecordingUpstream{Upstream: opts.Upstream}
		opts.Upstream = upstream
	})
	b := h.signIn()
	ws := b.open(h.project)
	path := wsPath(ws.ID, "/computer-use")
	request := func(method, target, body, origin, csrf string, signedIn bool) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, h.base+target, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Origin", origin)
		req.Header.Set(csrfHeader, csrf)
		client := http.DefaultClient
		if signedIn {
			client = b.http
		}
		rsp, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, rsp.Body.Close())
		return rsp
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		require.Equal(t, http.StatusUnauthorized, request(method, path, `{"enabled":true}`, h.base, b.csrf, false).StatusCode)
		require.Equal(t, http.StatusForbidden, request(method, path, `{"enabled":true}`, "https://other.test", b.csrf, true).StatusCode)
		if method != http.MethodGet {
			require.Equal(t, http.StatusForbidden, request(method, path, `{"enabled":true}`, "", b.csrf, true).StatusCode)
			require.Equal(t, http.StatusForbidden, request(method, path, `{"enabled":true}`, h.base, "wrong", true).StatusCode)
		}
		require.Equal(t, http.StatusNotFound, request(method, wsPath("missing", "/computer-use"), `{"enabled":true}`, h.base, b.csrf, true).StatusCode)
	}
	for _, body := range []string{
		"", "{}", "null", "[]", `{"enabled":null}`, `{"enabled":"true"}`,
		`{"enabled":1}`, `{"enabled":true`, `{"enabled":true} {}`,
		`{"enabled":true} trailing`, `{"enabled":true,"key":"tools.computer.enabled"}`,
		`{"enabled":true}` + strings.Repeat(" ", 1024),
	} {
		require.Equal(t, http.StatusBadRequest, request(http.MethodPost, path, body, h.base, b.csrf, true).StatusCode, body)
	}
	require.Empty(t, upstream.snapshot(), "invalid or unauthenticated requests never reach the server")
}
