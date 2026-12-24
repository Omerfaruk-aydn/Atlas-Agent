package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/backend"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/stretchr/testify/require"
)

type desktopPlanHTTPModel struct{ fantasy.LanguageModel }

type desktopPlanHTTPCoordinator struct {
	*stubCoordinator
	calls int
	plan  func(context.Context, string, string, []byte, func(string) error) error
}

func (*desktopPlanHTTPCoordinator) Model() agent.Model {
	return agent.Model{Model: &desktopPlanHTTPModel{}, CatwalkCfg: catwalk.Model{SupportsImages: true}}
}

func (c *desktopPlanHTTPCoordinator) StreamDesktopPlan(ctx context.Context, sid, prompt string, image []byte, emit func(string) error) error {
	c.calls++
	return c.plan(ctx, sid, prompt, image, emit)
}

type desktopPlanHTTPSessions struct{ session.Service }

func (*desktopPlanHTTPSessions) Get(_ context.Context, sid string) (session.Session, error) {
	if sid != "session" {
		return session.Session{}, errors.New("private session store")
	}
	return session.Session{ID: sid}, nil
}

func desktopPlanHTTPFixture(t *testing.T) (*controllerV1, *backend.Workspace, *desktopPlanHTTPCoordinator, string) {
	t.Helper()
	coord := &desktopPlanHTTPCoordinator{stubCoordinator: &stubCoordinator{}}
	c, id := buildAgentWorkspace(t, coord)
	ws, err := c.backend.GetWorkspace(id)
	require.NoError(t, err)
	ws.Sessions = &desktopPlanHTTPSessions{}
	ws.Cfg = config.NewTestStore(&config.Config{Tools: config.Tools{Computer: config.ToolComputer{Enabled: new(true)}}}).Scoped(ws.Path)
	var jpg bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil))
	body, err := json.Marshal(map[string]string{"prompt": "task and previous results", "image": base64.StdEncoding.EncodeToString(jpg.Bytes())})
	require.NoError(t, err)
	return c, ws, coord, string(body)
}

func desktopPlanHTTPMux(c *controllerV1) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/desktop-plan", c.handlePostWorkspaceDesktopPlan)
	return tokenAuth(mux, "desktop-test-token")
}

func desktopPlanHTTPRequest(t *testing.T, c *controllerV1, ws *backend.Workspace, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+ws.ID+"/sessions/session/desktop-plan", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer desktop-test-token")
	w := httptest.NewRecorder()
	desktopPlanHTTPMux(c).ServeHTTP(w, r)
	return w
}

func TestDesktopPlanHTTPStreamsJSONAndSafeTerminalErrors(t *testing.T) {
	t.Parallel()
	for _, failure := range []bool{false, true} {
		c, ws, coord, body := desktopPlanHTTPFixture(t)
		coord.plan = func(ctx context.Context, sid, prompt string, image []byte, emit func(string) error) error {
			require.Equal(t, "session", sid)
			require.Equal(t, "task and previous results", prompt)
			require.NotEmpty(t, image)
			if err := emit("say \"hello\"\n"); err != nil {
				return err
			}
			if failure {
				return errors.New("credential secret https://private/account/config")
			}
			return emit("done \"ok\"\n")
		}
		w := desktopPlanHTTPRequest(t, c, ws, body)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.True(t, w.Flushed)
		require.Contains(t, w.Body.String(), `"type":"text"`)
		require.NotContains(t, w.Body.String(), "secret")
		require.NotContains(t, w.Body.String(), "https://private")
		if failure {
			require.Contains(t, w.Body.String(), `"type":"error"`)
			require.NotContains(t, w.Body.String(), `"type":"done"`)
		} else {
			require.True(t, strings.HasSuffix(w.Body.String(), "data: {\"type\":\"done\"}\n\n"))
		}
		require.Equal(t, 1, coord.calls)
	}
}

func TestDesktopPlanHTTPValidatesBoundedJPEGRequest(t *testing.T) {
	t.Parallel()
	c, ws, coord, valid := desktopPlanHTTPFixture(t)
	var wide bytes.Buffer
	require.NoError(t, jpeg.Encode(&wide, image.NewGray(image.Rect(0, 0, agent.DesktopPlanMaxDimension+1, 1)), nil))
	wideBody, err := json.Marshal(map[string]string{"prompt": "task", "image": base64.StdEncoding.EncodeToString(wide.Bytes())})
	require.NoError(t, err)
	for _, body := range []string{
		"", "null", "[]", "{}", `{"prompt":"task","image":"not base64"}`,
		`{"prompt":"task","image":"aGVsbG8="}`, `{"prompt":"task","image":"aGVs\nbG8="}`,
		valid + " {}", valid + " trailing", strings.Replace(valid, "task and previous results", strings.Repeat("a", agent.DesktopPlanMaxPromptBytes+1), 1),
		strings.Replace(valid, `"prompt":`, `"system_prompt":"unsafe","prompt":`, 1), string(wideBody),
	} {
		w := desktopPlanHTTPRequest(t, c, ws, body)
		require.Equal(t, http.StatusBadRequest, w.Code, "invalid body length %d", len(body))
		require.NotEqual(t, "text/event-stream", w.Header().Get("Content-Type"))
	}
	w := desktopPlanHTTPRequest(t, c, ws, strings.Repeat(" ", agent.DesktopPlanMaxBodyBytes+1))
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	require.Zero(t, coord.calls)
}

func TestDesktopPlanHTTPPreflightRejectsDisabledAndUnknownSessionBeforeSSE(t *testing.T) {
	t.Parallel()
	c, ws, coord, body := desktopPlanHTTPFixture(t)
	ws.Cfg.SetRuntimeComputerUse(new(false))
	w := desktopPlanHTTPRequest(t, c, ws, body)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.False(t, w.Flushed)
	require.NotEqual(t, "text/event-stream", w.Header().Get("Content-Type"))
	ws.Cfg.SetRuntimeComputerUse(new(true))
	r := httptest.NewRequest(http.MethodPost, "/v1/workspaces/"+ws.ID+"/sessions/foreign/desktop-plan", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer desktop-test-token")
	w = httptest.NewRecorder()
	desktopPlanHTTPMux(c).ServeHTTP(w, r)
	require.Equal(t, http.StatusNotFound, w.Code)
	require.NotContains(t, w.Body.String(), "private")
	r.Header.Del("Authorization")
	w = httptest.NewRecorder()
	desktopPlanHTTPMux(c).ServeHTTP(w, r)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Zero(t, coord.calls)
}

func TestDesktopPlanHTTPCancelStopsPlannerAndFlushesEarly(t *testing.T) {
	t.Parallel()
	c, ws, coord, body := desktopPlanHTTPFixture(t)
	stopped := make(chan struct{})
	coord.plan = func(ctx context.Context, _, _ string, _ []byte, emit func(string) error) error {
		defer close(stopped)
		if err := emit("wait 1\n"); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	srv := httptest.NewServer(desktopPlanHTTPMux(c))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/workspaces/"+ws.ID+"/sessions/session/desktop-plan", strings.NewReader(body))
	require.NoError(t, err)
	r.Header.Set("Authorization", "Bearer desktop-test-token")
	rsp, err := srv.Client().Do(r)
	require.NoError(t, err)
	defer rsp.Body.Close()
	buf := make([]byte, 64)
	n, err := rsp.Body.Read(buf)
	require.NoError(t, err)
	require.Contains(t, string(buf[:n]), `"type":"text"`)
	cancel()
	_, _ = io.ReadAll(rsp.Body)
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("planner did not stop on client cancellation")
	}
}

func TestDesktopPlanHTTPBoundsIndividualStreamEventsAndOutput(t *testing.T) {
	t.Parallel()
	c, ws, coord, body := desktopPlanHTTPFixture(t)
	coord.plan = func(_ context.Context, _, _ string, _ []byte, emit func(string) error) error {
		if err := emit(strings.Repeat("é", 5000)); err != nil {
			return err
		}
		return emit(strings.Repeat("x", agent.DesktopPlanMaxTextBytes))
	}
	w := desktopPlanHTTPRequest(t, c, ws, body)
	require.Equal(t, http.StatusOK, w.Code)
	for _, event := range strings.Split(strings.TrimSpace(w.Body.String()), "\n\n") {
		require.Less(t, len(event), 8192)
		var decoded map[string]string
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(event, "data: ")), &decoded))
	}
	require.Contains(t, w.Body.String(), `"type":"error"`)
	require.NotContains(t, w.Body.String(), `"type":"done"`)
}
