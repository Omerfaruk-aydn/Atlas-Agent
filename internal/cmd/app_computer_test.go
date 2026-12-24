package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

type appComputerFake struct {
	mu        sync.Mutex
	size      computer.Size
	png       []byte
	failure   error
	calls     []string
	active    int
	maxActive int
	captures  int
	closed    bool
	started   chan struct{}
	release   chan struct{}
}

func newAppComputerFake() *appComputerFake {
	return &appComputerFake{size: computer.Size{Width: 1920, Height: 1080}}
}

func (b *appComputerFake) ScreenSize() (computer.Size, error) { return b.size, b.failure }

func (b *appComputerFake) Screenshot() ([]byte, error) {
	b.mu.Lock()
	b.captures++
	b.mu.Unlock()
	return b.png, b.failure
}

func (b *appComputerFake) CursorPosition() (computer.Point, error) {
	return computer.Point{X: 0, Y: 17}, b.failure
}

func (b *appComputerFake) native(name string) error {
	b.mu.Lock()
	b.calls = append(b.calls, name)
	first := len(b.calls) == 1
	b.active++
	b.maxActive = max(b.maxActive, b.active)
	b.mu.Unlock()
	if first && b.started != nil {
		close(b.started)
		<-b.release
	}
	b.mu.Lock()
	b.active--
	b.mu.Unlock()
	return b.failure
}

func (b *appComputerFake) MoveTo(x, y int) error {
	return b.native(fmt.Sprintf("move:%d,%d", x, y))
}

func (b *appComputerFake) Click(x, y int, button computer.MouseButton) error {
	return b.native(fmt.Sprintf("click:%d,%d,%s", x, y, button))
}

func (b *appComputerFake) DoubleClick(x, y int) error {
	return b.native(fmt.Sprintf("double:%d,%d", x, y))
}

func (b *appComputerFake) Drag(x, y, x2, y2 int) error {
	return b.native(fmt.Sprintf("drag:%d,%d,%d,%d", x, y, x2, y2))
}

func (b *appComputerFake) Scroll(dx, dy int) error {
	return b.native(fmt.Sprintf("scroll:%d,%d", dx, dy))
}

func (b *appComputerFake) TypeText(text string) error {
	return b.native(fmt.Sprintf("type:%d", len([]rune(text))))
}

func (b *appComputerFake) KeyPress(key string) error { return b.native("press:" + key) }

func (b *appComputerFake) Hotkey(modifiers []string, key string) error {
	return b.native("hotkey:" + strings.Join(append(append([]string{}, modifiers...), key), "+"))
}

func (b *appComputerFake) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}

func (b *appComputerFake) snapshot() ([]string, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string{}, b.calls...), b.maxActive, b.closed
}

func appComputerTestInt(n int) *int { return &n }

func appComputerTestMove() appComputerInput {
	return appComputerInput{Op: "move", X: appComputerTestInt(10), Y: appComputerTestInt(20)}
}

func appComputerTestExecute(command appComputerInput, generation int, mode string) appComputerRequest {
	return appComputerRequest{ID: "execute", Op: "execute", Generation: generation, Mode: mode, Command: command}
}

func appComputerTestAuthorize(t *testing.T, s *appComputerService, generation int, mode string) {
	t.Helper()
	require.True(t, s.authorize(appComputerRequest{Generation: generation, Mode: mode}).OK)
}

func TestAppComputerCapture(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ width, height, wantW, wantH int }{
		{1920, 1080, 1280, 720}, {640, 480, 640, 480}, {2560, 1, 1280, 1},
	} {
		t.Run(fmt.Sprintf("%dx%d", tc.width, tc.height), func(t *testing.T) {
			t.Parallel()
			b := newAppComputerFake()
			b.size = computer.Size{Width: tc.width, Height: tc.height}
			var buffer bytes.Buffer
			require.NoError(t, png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, tc.width, tc.height))))
			b.png = buffer.Bytes()
			s := newAppComputerService(b, nil)
			before := time.Now().UnixMilli()
			result := s.process(context.Background(), appComputerRequest{ID: "frame", Op: "capture"})
			require.True(t, result.OK, result.Error)
			require.Equal(t, tc.wantW, result.Width)
			require.Equal(t, tc.wantH, result.Height)
			require.Equal(t, tc.width, result.ScreenW)
			require.Equal(t, tc.height, result.ScreenH)
			require.GreaterOrEqual(t, result.At, before)
			require.LessOrEqual(t, result.At, time.Now().UnixMilli())
			data, err := base64.StdEncoding.DecodeString(result.Data)
			require.NoError(t, err)
			metadata, err := jpeg.DecodeConfig(bytes.NewReader(data))
			require.NoError(t, err)
			require.Equal(t, tc.wantW, metadata.Width)
			require.Equal(t, tc.wantH, metadata.Height)
		})
	}
}

func TestAppComputerCaptureFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		size computer.Size
		data []byte
	}{
		{"empty", computer.Size{Width: 100, Height: 100}, nil},
		{"invalid PNG", computer.Size{Width: 100, Height: 100}, []byte("not a PNG")},
		{"screen dimension limit", computer.Size{Width: appComputerScreenMax + 1, Height: 1}, nil},
		{"screen pixel limit", computer.Size{Width: 8192, Height: 8192}, nil},
		{"zero screen", computer.Size{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := newAppComputerFake()
			b.size, b.png = tc.size, tc.data
			result := newAppComputerService(b, nil).capture(context.Background(), "frame")
			require.False(t, result.OK)
			require.NotEmpty(t, result.Error)
			require.Empty(t, result.Data)
		})
	}
	t.Run("byte limit", func(t *testing.T) {
		b := newAppComputerFake()
		b.png = make([]byte, appComputerScreenshotMax+1)
		require.Contains(t, newAppComputerService(b, nil).capture(context.Background(), "frame").Error, "byte limits")
	})
	t.Run("resolution changed", func(t *testing.T) {
		b := newAppComputerFake()
		var buffer bytes.Buffer
		require.NoError(t, png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 1, 1))))
		b.png = buffer.Bytes()
		require.Contains(t, newAppComputerService(b, nil).capture(context.Background(), "frame").Error, "dimensions changed")
	})
}

func TestAppComputerDryGuide(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"dry", "guide"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			b := newAppComputerFake()
			s := newAppComputerService(b, nil)
			appComputerTestAuthorize(t, s, 1, mode)
			for _, command := range []appComputerInput{
				appComputerTestMove(),
				{Op: "click", X: appComputerTestInt(10), Y: appComputerTestInt(20), Count: 2},
				{Op: "double", X: appComputerTestInt(10), Y: appComputerTestInt(20)},
				{Op: "drag", X1: appComputerTestInt(1), Y1: appComputerTestInt(2), X2: appComputerTestInt(3), Y2: appComputerTestInt(4)},
				{Op: "scroll", DX: -10, DY: 10},
				{Op: "type", Text: "hello"},
				{Op: "press", Keys: []string{"ctrl", "a"}},
			} {
				result := s.process(context.Background(), appComputerTestExecute(command, 1, mode))
				require.True(t, result.OK, result.Error)
				require.True(t, result.Dry)
			}
			calls, _, _ := b.snapshot()
			require.Empty(t, calls)
		})
	}
}

func TestAppComputerLease(t *testing.T) {
	t.Parallel()
	b := newAppComputerFake()
	s := newAppComputerService(b, nil)
	ctx := context.Background()
	req := appComputerTestExecute(appComputerTestMove(), 1, "drive")
	require.False(t, s.process(ctx, req).OK)
	for _, mode := range []string{"", "DRIVE", "other"} {
		require.False(t, s.authorize(appComputerRequest{Generation: 1, Mode: mode}).OK)
	}
	require.False(t, s.authorize(appComputerRequest{Generation: 0, Mode: "drive"}).OK)
	appComputerTestAuthorize(t, s, 1, "drive")
	s.revoke(1)
	require.False(t, s.process(ctx, req).OK)
	require.False(t, s.authorize(appComputerRequest{Generation: 1, Mode: "drive"}).OK)
	appComputerTestAuthorize(t, s, 2, "dry")
	require.False(t, s.process(ctx, req).OK)
	require.False(t, s.process(ctx, appComputerTestExecute(appComputerTestMove(), 2, "drive")).OK)
	s.revoke(1)
	require.True(t, s.process(ctx, appComputerTestExecute(appComputerTestMove(), 2, "dry")).Dry)
	s.revoke(3)
	require.False(t, s.authorize(appComputerRequest{Generation: 3, Mode: "drive"}).OK)
	calls, _, _ := b.snapshot()
	require.Empty(t, calls)
}

func TestAppComputerInvalidInputs(t *testing.T) {
	t.Parallel()
	for _, command := range []appComputerInput{
		{Op: "type", Text: strings.Repeat("界", 1001)},
		{Op: "press", Keys: []string{"ctrl", "alt", "shift", "win", "a"}},
		{Op: "press", Keys: []string{"not-a-key"}},
		{Op: "press", Keys: []string{"super", "a"}},
		{Op: "press", Keys: []string{strings.Repeat("x", 33)}},
		{Op: "press"},
		{Op: "type", Count: -1},
		{Op: "type", Count: 3},
		{Op: "scroll", DX: 11},
		{Op: "scroll", DY: -11},
		{Op: "click", X: appComputerTestInt(-1), Y: appComputerTestInt(0)},
		{Op: "move", X: appComputerTestInt(1920), Y: appComputerTestInt(0)},
		{Op: "move", X: appComputerTestInt(0), Y: appComputerTestInt(1080)},
		{Op: "move", X: appComputerTestInt(0)},
		{Op: "click", X: appComputerTestInt(0), Y: appComputerTestInt(0), Button: "extra"},
		{Op: "drag", X1: appComputerTestInt(0), Y1: appComputerTestInt(0), X2: appComputerTestInt(1920), Y2: appComputerTestInt(0)},
		{Op: "double", X: appComputerTestInt(0), Y: appComputerTestInt(0), Count: 2},
		{Op: "double", X: appComputerTestInt(0), Y: appComputerTestInt(0), Button: "right"},
		{Op: "shell", Text: "do not execute"},
	} {
		b := newAppComputerFake()
		s := newAppComputerService(b, nil)
		appComputerTestAuthorize(t, s, 1, "drive")
		result := s.process(context.Background(), appComputerTestExecute(command, 1, "drive"))
		require.False(t, result.OK, "%+v", command)
		require.NotEmpty(t, result.Error)
		calls, _, _ := b.snapshot()
		require.Empty(t, calls)
	}
	for _, value := range []string{
		`{"op":"move","x":1.5,"y":0}`, `{"op":"move","x":1e100,"y":0}`,
		`{"op":"move","x":null,"y":0}`, `{"op":"scroll","dx":null}`,
		`{"op":"move","x":NaN,"y":0}`, `{"op":"move","x":Infinity,"y":0}`,
	} {
		var command appComputerInput
		require.Error(t, json.Unmarshal([]byte(value), &command), value)
	}
}

func TestAppComputerNativeCommands(t *testing.T) {
	t.Parallel()
	b := newAppComputerFake()
	s := newAppComputerService(b, nil)
	appComputerTestAuthorize(t, s, 1, "drive")
	for _, command := range []appComputerInput{
		appComputerTestMove(),
		{Op: "click", X: appComputerTestInt(10), Y: appComputerTestInt(20), Count: 2, Button: "right"},
		{Op: "double", X: appComputerTestInt(10), Y: appComputerTestInt(20)},
		{Op: "drag", X1: appComputerTestInt(1), Y1: appComputerTestInt(2), X2: appComputerTestInt(3), Y2: appComputerTestInt(4)},
		{Op: "scroll", DX: -10, DY: 10},
		{Op: "type", Text: strings.Repeat("界", 1000)},
		{Op: "press", Keys: []string{"enter"}, Count: 2},
		{Op: "press", Keys: []string{"ctrl", "alt", "shift", "a"}},
	} {
		require.True(t, s.process(context.Background(), appComputerTestExecute(command, 1, "drive")).OK)
	}
	calls, maxActive, _ := b.snapshot()
	require.Equal(t, []string{
		"move:10,20", "click:10,20,right", "click:10,20,right", "double:10,20", "drag:1,2,3,4",
		"scroll:-10,10", "type:1000", "press:enter", "press:enter", "hotkey:ctrl+alt+shift+a",
	}, calls)
	require.Equal(t, 1, maxActive)
}

type appComputerHarness struct {
	input   *io.PipeWriter
	output  *io.PipeReader
	encoder *json.Encoder
	replies chan appComputerReply
	done    chan error
	cancel  context.CancelFunc
}

func newAppComputerHarness(t *testing.T, s *appComputerService) *appComputerHarness {
	t.Helper()
	input, writer := io.Pipe()
	reader, output := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	h := &appComputerHarness{
		input: writer, output: reader, encoder: json.NewEncoder(writer),
		replies: make(chan appComputerReply, 64), done: make(chan error, 1), cancel: cancel,
	}
	go func() {
		h.done <- s.run(ctx, input, output)
		_ = output.Close()
	}()
	go func() {
		defer close(h.replies)
		decoder := json.NewDecoder(reader)
		for {
			var result appComputerReply
			if decoder.Decode(&result) != nil {
				return
			}
			h.replies <- result
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = writer.Close()
		_ = reader.Close()
	})
	return h
}

func (h *appComputerHarness) send(t *testing.T, req appComputerRequest) {
	t.Helper()
	require.NoError(t, h.encoder.Encode(req))
}

func (h *appComputerHarness) receive(t *testing.T) appComputerReply {
	t.Helper()
	select {
	case result, ok := <-h.replies:
		require.True(t, ok, "protocol ended before reply")
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("protocol reply timed out")
		return appComputerReply{}
	}
}

func (h *appComputerHarness) wait(t *testing.T) {
	t.Helper()
	select {
	case err := <-h.done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("service did not tear down")
	}
}

func TestAppComputerSerialDispatch(t *testing.T) {
	t.Parallel()
	b := newAppComputerFake()
	h := newAppComputerHarness(t, newAppComputerService(b, nil))
	h.send(t, appComputerRequest{ID: "auth", Op: "authorize", Generation: 1, Mode: "drive"})
	require.True(t, h.receive(t).OK)
	for index := range 10 {
		req := appComputerTestExecute(appComputerInput{Op: "move", X: appComputerTestInt(index), Y: appComputerTestInt(0)}, 1, "drive")
		req.ID = fmt.Sprint(index)
		h.send(t, req)
	}
	for index := range 10 {
		result := h.receive(t)
		require.Equal(t, fmt.Sprint(index), result.ID)
		require.True(t, result.OK, result.Error)
	}
	require.NoError(t, h.input.Close())
	h.wait(t)
	calls, maxActive, closed := b.snapshot()
	require.Len(t, calls, 10)
	require.Equal(t, 1, maxActive)
	require.True(t, closed)
}

func TestAppComputerCancelOvertakesQueue(t *testing.T) {
	t.Parallel()
	b := newAppComputerFake()
	b.started, b.release = make(chan struct{}), make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(b.release)
		}
	}()
	h := newAppComputerHarness(t, newAppComputerService(b, nil))
	h.send(t, appComputerRequest{ID: "auth", Op: "authorize", Generation: 1, Mode: "drive"})
	require.True(t, h.receive(t).OK)
	first := appComputerTestExecute(appComputerInput{Op: "click", X: appComputerTestInt(0), Y: appComputerTestInt(0), Count: 2}, 1, "drive")
	first.ID = "active"
	h.send(t, first)
	select {
	case <-b.started:
	case <-time.After(5 * time.Second):
		t.Fatal("native dispatch did not start")
	}
	for index := range appComputerQueueSize + 1 {
		req := appComputerTestExecute(appComputerTestMove(), 1, "drive")
		req.ID = fmt.Sprint(index)
		h.send(t, req)
	}
	overflow := h.receive(t)
	require.Equal(t, fmt.Sprint(appComputerQueueSize), overflow.ID)
	require.Contains(t, overflow.Error, "queue is full")
	h.send(t, appComputerRequest{ID: "cancel", Op: "cancel", Generation: 1})
	canceled := h.receive(t)
	require.Equal(t, "cancel", canceled.ID)
	require.True(t, canceled.OK)
	h.send(t, appComputerTestExecute(appComputerTestMove(), 1, "drive"))
	require.False(t, h.receive(t).OK)
	close(b.release)
	released = true
	for range appComputerQueueSize + 1 {
		require.False(t, h.receive(t).OK)
	}
	h.send(t, appComputerRequest{ID: "replay", Op: "authorize", Generation: 1, Mode: "drive"})
	require.False(t, h.receive(t).OK)
	require.NoError(t, h.input.Close())
	h.wait(t)
	calls, maxActive, closed := b.snapshot()
	require.Equal(t, []string{"click:0,0,left"}, calls)
	require.Equal(t, 1, maxActive)
	require.True(t, closed)
}

func TestAppComputerShutdownDrainsQueue(t *testing.T) {
	t.Parallel()
	for _, stop := range []string{"EOF", "context"} {
		t.Run(stop, func(t *testing.T) {
			t.Parallel()
			b := newAppComputerFake()
			b.started, b.release = make(chan struct{}), make(chan struct{})
			released := false
			defer func() {
				if !released {
					close(b.release)
				}
			}()
			s := newAppComputerService(b, nil)
			h := newAppComputerHarness(t, s)
			h.send(t, appComputerRequest{ID: "auth", Op: "authorize", Generation: 1, Mode: "drive"})
			require.True(t, h.receive(t).OK)
			h.send(t, appComputerTestExecute(appComputerTestMove(), 1, "drive"))
			select {
			case <-b.started:
			case <-time.After(5 * time.Second):
				t.Fatal("native dispatch did not start")
			}
			h.send(t, appComputerTestExecute(appComputerTestMove(), 1, "drive"))
			if stop == "EOF" {
				require.NoError(t, h.input.Close())
			} else {
				h.cancel()
			}
			require.Eventually(t, func() bool { return s.lease.Load().mode == "" }, 5*time.Second, time.Millisecond)
			close(b.release)
			released = true
			require.False(t, h.receive(t).OK)
			require.False(t, h.receive(t).OK)
			h.wait(t)
			calls, _, closed := b.snapshot()
			require.Len(t, calls, 1)
			require.True(t, closed)
		})
	}
}

func TestAppComputerPositionAndProtocol(t *testing.T) {
	t.Parallel()
	b := newAppComputerFake()
	h := newAppComputerHarness(t, newAppComputerService(b, nil))
	require.NoError(t, h.encoder.Encode(json.RawMessage(`{"id":"bad","op":"execute","command":{"op":"move","x":1.5,"y":0}}`)))
	invalid := h.receive(t)
	require.Equal(t, "bad", invalid.ID)
	require.Contains(t, invalid.Error, "invalid request JSON")
	h.send(t, appComputerRequest{ID: "pos", Op: "pos"})
	result := h.receive(t)
	require.True(t, result.OK)
	require.Equal(t, 0, *result.X)
	require.Equal(t, 17, *result.Y)
	h.send(t, appComputerRequest{ID: "cancel", Op: "cancel", Generation: 0})
	require.False(t, h.receive(t).OK)
	require.NoError(t, h.input.Close())
	h.wait(t)
}

func TestAppComputerProviders(t *testing.T) {
	t.Setenv("ATLAS_COMPUTER_TEST_KEY", "fake-private-key-not-real")
	t.Setenv("ATLAS_COMPUTER_MISSING_KEY", "")
	t.Setenv("ATLAS_COMPUTER_TEST_ENDPOINT", "https://api.openai.com/v1/")
	providers := csync.NewMapFrom(map[string]config.ProviderConfig{
		"google":      {Name: "My Gemini", Type: catwalk.TypeGoogle, BaseURL: "https://generativelanguage.googleapis.com", APIKey: "$ATLAS_COMPUTER_TEST_KEY"},
		"openai":      {Type: catwalk.TypeOpenAI, BaseURL: "$ATLAS_COMPUTER_TEST_ENDPOINT", APIKey: "fake-openai-key"},
		"disabled":    {Type: catwalk.TypeOpenAI, BaseURL: "https://api.openai.com/v1", APIKey: "fake", Disable: true},
		"empty":       {Type: catwalk.TypeOpenAI, BaseURL: "https://api.openai.com/v1"},
		"unset":       {Type: catwalk.TypeGoogle, BaseURL: "https://generativelanguage.googleapis.com", APIKey: "$ATLAS_COMPUTER_MISSING_KEY"},
		"oauth":       {Type: catwalk.TypeOpenAI, BaseURL: "https://api.openai.com/v1", APIKey: "fake-oauth-access", OAuthToken: &oauth.Token{AccessToken: "fake-oauth-access"}},
		"proxy":       {Type: catwalk.TypeOpenAI, BaseURL: "https://proxy.example/v1", APIKey: "fake"},
		"compat":      {Type: catwalk.TypeOpenAICompat, BaseURL: "https://api.openai.com/v1", APIKey: "fake"},
		"vertex":      {Type: catwalk.TypeVertexAI, BaseURL: "https://generativelanguage.googleapis.com", APIKey: "fake"},
		"lookalike":   {Type: catwalk.TypeOpenAI, BaseURL: "https://api.openai.com.evil.example/v1", APIKey: "fake"},
		"userinfo":    {Type: catwalk.TypeOpenAI, BaseURL: "https://api.openai.com@evil.example/v1", APIKey: "fake"},
		"custom-path": {Type: catwalk.TypeGoogle, BaseURL: "https://generativelanguage.googleapis.com/custom", APIKey: "fake"},
		"http":        {Type: catwalk.TypeOpenAI, BaseURL: "http://api.openai.com/v1", APIKey: "fake"},
		"bad-key":     {Type: catwalk.TypeOpenAI, BaseURL: "https://api.openai.com/v1", APIKey: "$"},
	})
	store := config.NewTestStore(&config.Config{Providers: providers})
	s := newAppComputerService(newAppComputerFake(), func() (appComputerConfig, error) { return store, nil })
	result := s.process(context.Background(), appComputerRequest{ID: "providers", Op: "providers"})
	require.True(t, result.OK, result.Error)
	require.Equal(t, []appComputerProvider{
		{ID: "google", Name: "My Gemini", Protocol: "gemini", Model: "gemini-live-1"},
		{ID: "openai", Name: "OpenAI", Protocol: "openai", Model: "gpt-realtime-2.1"},
	}, *result.Items)
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "fake-private")
	require.NotContains(t, string(encoded), "fake-openai")
	require.Empty(t, result.Key)
	for id, protocol := range map[string]string{"google": "gemini", "openai": "openai"} {
		credentials := s.process(context.Background(), appComputerRequest{ID: "credentials", Op: "credentials", Provider: id})
		require.True(t, credentials.OK)
		require.Equal(t, protocol, credentials.Protocol)
		require.NotEmpty(t, credentials.Key)
		require.Nil(t, credentials.Items)
	}
	for _, id := range []string{"oauth", "proxy", "missing", "bad-key"} {
		credentials := s.process(context.Background(), appComputerRequest{ID: "credentials", Op: "credentials", Provider: id})
		require.False(t, credentials.OK)
		require.Empty(t, credentials.Key)
		require.NotContains(t, credentials.Error, "fake")
	}
}

func TestAppComputerSanitizedFailures(t *testing.T) {
	t.Parallel()
	b := newAppComputerFake()
	b.failure = errors.New("fake-secret-never-echo")
	s := newAppComputerService(b, func() (appComputerConfig, error) { return nil, b.failure })
	appComputerTestAuthorize(t, s, 1, "drive")
	for _, req := range []appComputerRequest{
		{ID: "pos", Op: "pos"},
		{ID: "capture", Op: "capture"},
		{ID: "providers", Op: "providers"},
		appComputerTestExecute(appComputerInput{Op: "type", Text: "hello"}, 1, "drive"),
	} {
		result := s.process(context.Background(), req)
		require.False(t, result.OK)
		require.NotContains(t, result.Error, "fake-secret")
	}
}

func TestAppComputerCommandAndProviderSnapshot(t *testing.T) {
	t.Parallel()
	require.True(t, appComputerCmd.Hidden)
	require.Equal(t, appCmd, appComputerCmd.Parent())
	cfg, err := loadAppComputerConfig(t.TempDir(), t.TempDir())
	require.NoError(t, err)
	require.NotNil(t, cfg)
}
