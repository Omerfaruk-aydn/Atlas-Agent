package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/annotate"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

type fakeDesktop struct {
	mu                sync.Mutex
	screen            computer.Size
	png               []byte
	cursor            computer.Point
	screenshotErr     error
	actionErr         error
	calls             []string
	lastButton        computer.MouseButton
	lastDrag          [4]int
	lastScroll        [2]int
	lastText          string
	lastKey           string
	lastHotkeyMods    []string
	lastHotkeyKey     string
	automationReqs    []computer.AutomationRequest
	automationReplies map[string]json.RawMessage
	automationErr     error
	blockAutomation   bool
	callDelay         time.Duration
}

func (f *fakeDesktop) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeDesktop) snapshotCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeDesktop) automationRequests() []computer.AutomationRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]computer.AutomationRequest(nil), f.automationReqs...)
}

func (f *fakeDesktop) ScreenSize() (computer.Size, error) {
	f.record("screen_size")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.screen, nil
}

func (f *fakeDesktop) Screenshot() ([]byte, error) {
	f.record("screenshot")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.screenshotErr != nil {
		return nil, f.screenshotErr
	}
	return append([]byte(nil), f.png...), nil
}

func (f *fakeDesktop) CursorPosition() (computer.Point, error) {
	f.record("cursor_position")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cursor, nil
}

func (f *fakeDesktop) MoveTo(x, y int) error {
	f.record("move")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.cursor = computer.Point{X: x, Y: y}
	return nil
}

func (f *fakeDesktop) Click(x, y int, button computer.MouseButton) error {
	f.record("click")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.lastButton = button
	f.cursor = computer.Point{X: x, Y: y}
	return nil
}

func (f *fakeDesktop) DoubleClick(x, y int) error {
	f.record("double_click")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.cursor = computer.Point{X: x, Y: y}
	return nil
}

func (f *fakeDesktop) Drag(x, y, endX, endY int) error {
	f.record("drag")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.lastDrag = [4]int{x, y, endX, endY}
	return nil
}

func (f *fakeDesktop) Scroll(dx, dy int) error {
	f.record("scroll")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.lastScroll = [2]int{dx, dy}
	return nil
}

func (f *fakeDesktop) TypeText(text string) error {
	f.record("type")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.lastText = text
	return nil
}

func (f *fakeDesktop) KeyPress(key string) error {
	f.record("key")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.lastKey = key
	return nil
}

func (f *fakeDesktop) Hotkey(modifiers []string, key string) error {
	f.record("hotkey")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.actionErr != nil {
		return f.actionErr
	}
	f.lastHotkeyMods = append([]string(nil), modifiers...)
	f.lastHotkeyKey = key
	return nil
}

func (f *fakeDesktop) Automation(ctx context.Context, req computer.AutomationRequest) (json.RawMessage, error) {
	f.record("automation")
	f.mu.Lock()
	f.automationReqs = append(f.automationReqs, req)
	block := f.blockAutomation
	err := f.automationErr
	reply := f.automationReplies[req.Action]
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if reply != nil {
		return reply, nil
	}
	switch req.Action {
	case "monitors", "windows":
		return json.RawMessage(`[]`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (f *fakeDesktop) Origin() computer.Point { return computer.Point{} }

// noAutomationBackend only exposes the pixel Backend surface, hiding
// Automation from the server's capability detection.
type noAutomationBackend struct{ computer.Backend }

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.NRGBA{R: 255, G: 64, B: 32, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func startTestServer(t *testing.T, opts Options) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := New(opts)
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, serverTransport) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "mcpserver-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = session.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Error("MCP server did not stop after the client closed")
		}
		cancel()
	})
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.NotNil(t, res)
	return res
}

func textContent(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	t.Fatalf("result has no text content: %#v", res.Content)
	return ""
}

func errorCode(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.True(t, res.IsError, "expected a tool error, got content %#v", res.Content)
	var payload errorPayload
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &payload))
	require.NotEmpty(t, payload.Error)
	require.NotEmpty(t, payload.Code)
	return payload.Code
}

func inputCalls(calls []string) []string {
	out := make([]string, 0, len(calls))
	for _, call := range calls {
		switch call {
		case "screen_size", "cursor_position", "screenshot", "automation":
			continue
		}
		out = append(out, call)
	}
	return out
}

func toolNames(t *testing.T, session *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	out := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		out[tool.Name] = tool
	}
	return out
}

func TestDefaultModeIsReadOnlyWithGuideOverlay(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{screen: computer.Size{Width: 800, Height: 600}}
	ann := &fakeAnnotator{}
	session := startTestServer(t, Options{Backend: fake, Annotator: ann})

	tools := toolNames(t, session)
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	require.ElementsMatch(t, []string{
		"screenshot", "screen_size", "cursor_position", "monitors", "windows", "inspect", "annotate",
	}, names)
	require.NotContains(t, tools, "move")
	require.NotContains(t, tools, "click")
	require.NotContains(t, tools, "type")

	require.NotNil(t, tools["screenshot"].Annotations)
	require.True(t, tools["screenshot"].Annotations.ReadOnlyHint)
	require.NotNil(t, tools["screenshot"].Annotations.DestructiveHint)
	require.False(t, *tools["screenshot"].Annotations.DestructiveHint)
	for _, name := range []string{"screen_size", "cursor_position", "monitors", "windows", "inspect"} {
		require.True(t, tools[name].Annotations.ReadOnlyHint, name)
	}

	annotateTool := tools["annotate"]
	require.NotNil(t, annotateTool.Annotations)
	require.False(t, annotateTool.Annotations.ReadOnlyHint)
	require.NotNil(t, annotateTool.Annotations.DestructiveHint)
	require.False(t, *annotateTool.Annotations.DestructiveHint)
	inputSchema, err := json.Marshal(annotateTool.InputSchema)
	require.NoError(t, err)
	require.Contains(t, string(inputSchema), "annotations")
	require.Contains(t, string(inputSchema), "arrow")
	require.Contains(t, string(inputSchema), "spotlight")
	require.Contains(t, string(inputSchema), "badge")
}

func TestAllowInputRegistersInputTools(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{screen: computer.Size{Width: 800, Height: 600}}
	session := startTestServer(t, Options{Backend: fake, AllowInput: true, Annotator: &fakeAnnotator{}})
	tools := toolNames(t, session)
	for _, name := range []string{
		"move", "click", "double_click", "right_click", "drag", "scroll", "type", "key", "hotkey",
	} {
		require.Contains(t, tools, name)
		require.NotNil(t, tools[name].Annotations, name)
		require.False(t, tools[name].Annotations.ReadOnlyHint, name)
		require.NotNil(t, tools[name].Annotations.DestructiveHint, name)
		require.True(t, *tools[name].Annotations.DestructiveHint, name)
	}
	require.Contains(t, tools, "screenshot")
}

func TestScreenshotDownscalesWithCoordinateMetadata(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{
		screen: computer.Size{Width: 4, Height: 2},
		png:    testPNG(t, 4, 2),
	}
	session := startTestServer(t, Options{Backend: fake, Annotator: &fakeAnnotator{}})

	res := callTool(t, session, "screenshot", map[string]any{})
	require.False(t, res.IsError, textContent(t, res))
	require.Len(t, res.Content, 2)
	img, ok := res.Content[0].(*mcp.ImageContent)
	require.True(t, ok, "first content should be image: %#v", res.Content[0])
	require.Equal(t, "image/png", img.MIMEType)
	cfg, err := png.DecodeConfig(bytes.NewReader(img.Data))
	require.NoError(t, err)
	require.Equal(t, 4, cfg.Width)
	require.Equal(t, 2, cfg.Height)

	var meta struct {
		ScreenSize      computer.Size `json:"screen_size"`
		ImageSize       computer.Size `json:"image_size"`
		ScaleFactor     float64       `json:"scale_factor"`
		Downscaled      bool          `json:"downscaled"`
		CoordinateSpace string        `json:"coordinate_space"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &meta))
	require.Equal(t, computer.Size{Width: 4, Height: 2}, meta.ScreenSize)
	require.Equal(t, computer.Size{Width: 4, Height: 2}, meta.ImageSize)
	require.Equal(t, float64(1), meta.ScaleFactor)
	require.False(t, meta.Downscaled)
	require.Equal(t, computer.CoordinateSpacePhysical, meta.CoordinateSpace)

	// A max_width smaller than the capture downscales and reports the factor
	// callers multiply image coordinates by.
	res = callTool(t, session, "screenshot", map[string]any{"max_width": 2})
	require.False(t, res.IsError, textContent(t, res))
	img = res.Content[0].(*mcp.ImageContent)
	cfg, err = png.DecodeConfig(bytes.NewReader(img.Data))
	require.NoError(t, err)
	require.Equal(t, 2, cfg.Width)
	require.Equal(t, 1, cfg.Height)
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &meta))
	require.Equal(t, computer.Size{Width: 2, Height: 1}, meta.ImageSize)
	require.Equal(t, float64(2), meta.ScaleFactor)
	require.True(t, meta.Downscaled)

	// Invalid widths fail before touching the desktop.
	before := len(fake.snapshotCalls())
	res = callTool(t, session, "screenshot", map[string]any{"max_width": MaxScreenshotMaxWidth + 1})
	require.Equal(t, "invalid_argument", errorCode(t, res))
	require.Len(t, fake.snapshotCalls(), before)
}

func TestReadOnlyObservationTools(t *testing.T) {
	t.Parallel()

	monitors := []computer.MonitorObservation{
		{Name: "left", X: -1920, Y: 0, Width: 1920, Height: 1080, DPI: 96, ScaleFactor: 1, CoordinateSpace: computer.CoordinateSpacePhysical},
		{Name: "primary", Primary: true, X: 0, Y: 0, Width: 2560, Height: 1440, DPI: 144, ScaleFactor: 1.5, CoordinateSpace: computer.CoordinateSpacePhysical},
	}
	monitorRaw, err := json.Marshal(monitors)
	require.NoError(t, err)
	fake := &fakeDesktop{
		screen:   computer.Size{Width: 4480, Height: 1440},
		cursor:   computer.Point{X: 12, Y: 34},
		lastKey:  "",
		lastText: "",
		automationReplies: map[string]json.RawMessage{
			"monitors": monitorRaw,
			"windows":  json.RawMessage(`[{"window_id":123,"title":"Demo","foreground":true}]`),
			"inspect":  json.RawMessage(`{"window_id":"123","truncated":false,"elements":[{"element_id":"1:2","name":"OK"}]}`),
		},
	}
	session := startTestServer(t, Options{Backend: fake, Annotator: &fakeAnnotator{}})

	res := callTool(t, session, "screen_size", nil)
	require.False(t, res.IsError)
	var sizeOut struct {
		Width           int    `json:"width"`
		Height          int    `json:"height"`
		CoordinateSpace string `json:"coordinate_space"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &sizeOut))
	require.Equal(t, 4480, sizeOut.Width)
	require.Equal(t, 1440, sizeOut.Height)
	require.Equal(t, computer.CoordinateSpacePhysical, sizeOut.CoordinateSpace)

	res = callTool(t, session, "cursor_position", nil)
	require.False(t, res.IsError)
	var cursorOut struct {
		X               int    `json:"x"`
		Y               int    `json:"y"`
		CoordinateSpace string `json:"coordinate_space"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &cursorOut))
	require.Equal(t, 12, cursorOut.X)
	require.Equal(t, 34, cursorOut.Y)
	require.Equal(t, computer.CoordinateSpacePhysical, cursorOut.CoordinateSpace)

	res = callTool(t, session, "monitors", nil)
	require.False(t, res.IsError, textContent(t, res))
	var monOut struct {
		Monitors      []computer.MonitorObservation `json:"monitors"`
		ScreenOrigin  computer.Point                `json:"screen_origin"`
		VirtualBounds computer.Size                 `json:"virtual_bounds"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &monOut))
	require.Len(t, monOut.Monitors, 2)
	require.Equal(t, computer.Point{X: -1920, Y: 0}, monOut.ScreenOrigin)
	require.Equal(t, computer.Size{Width: 4480, Height: 1440}, monOut.VirtualBounds)

	res = callTool(t, session, "windows", nil)
	require.False(t, res.IsError, textContent(t, res))
	var winOut struct {
		Windows []map[string]any `json:"windows"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &winOut))
	require.Len(t, winOut.Windows, 1)
	require.Equal(t, float64(123), winOut.Windows[0]["window_id"])

	res = callTool(t, session, "inspect", map[string]any{"window_id": "123", "max_elements": 25})
	require.False(t, res.IsError, textContent(t, res))
	var inspectOut struct {
		WindowID string `json:"window_id"`
		Result   struct {
			Truncated bool `json:"truncated"`
			Elements  []struct {
				ElementID string `json:"element_id"`
				Name      string `json:"name"`
			} `json:"elements"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &inspectOut))
	require.Equal(t, "123", inspectOut.WindowID)
	require.Len(t, inspectOut.Result.Elements, 1)
	require.Equal(t, "OK", inspectOut.Result.Elements[0].Name)

	reqs := fake.automationRequests()
	require.Len(t, reqs, 3)
	require.Equal(t, "monitors", reqs[0].Action)
	require.Equal(t, "windows", reqs[1].Action)
	require.Equal(t, "inspect", reqs[2].Action)
	require.Equal(t, "123", reqs[2].WindowID)
	require.Equal(t, 25, reqs[2].MaxElements)

	// Non-numeric window ids are rejected before PowerShell is started.
	res = callTool(t, session, "inspect", map[string]any{"window_id": "Calculator"})
	require.Equal(t, "invalid_target", errorCode(t, res))
	require.Len(t, fake.automationRequests(), 3)

	res = callTool(t, session, "inspect", map[string]any{"window_id": "123", "max_elements": 501})
	require.Equal(t, "invalid_argument", errorCode(t, res))
	require.Len(t, fake.automationRequests(), 3)
}

func TestObservationToolsReportUnavailableAutomation(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{screen: computer.Size{Width: 800, Height: 600}}
	session := startTestServer(t, Options{
		Backend:   noAutomationBackend{Backend: fake},
		Annotator: &fakeAnnotator{},
	})
	for _, name := range []string{"monitors", "windows"} {
		res := callTool(t, session, name, nil)
		require.Equal(t, "unsupported_platform", errorCode(t, res), name)
	}
	res := callTool(t, session, "inspect", map[string]any{"window_id": "123"})
	require.Equal(t, "unsupported_platform", errorCode(t, res))

	// Pixel-only observation still works without automation.
	res = callTool(t, session, "screen_size", nil)
	require.False(t, res.IsError, textContent(t, res))
}

func TestInputToolsValidateAndDispatch(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{screen: computer.Size{Width: 200, Height: 100}}
	session := startTestServer(t, Options{Backend: fake, AllowInput: true, Annotator: &fakeAnnotator{}})

	res := callTool(t, session, "move", map[string]any{"x": 10, "y": 20})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, computer.Point{X: 10, Y: 20}, fake.cursor)

	// Out-of-bounds coordinates and half-open bounds are rejected before
	// any backend input call. ScreenSize is still read to validate them.
	before := len(inputCalls(fake.snapshotCalls()))
	for _, args := range []map[string]any{
		{"x": -1, "y": 0},
		{"x": 200, "y": 0},
		{"x": 0, "y": 100},
	} {
		res = callTool(t, session, "move", args)
		require.Equal(t, "invalid_coordinates", errorCode(t, res), fmt.Sprint(args))
	}
	require.Len(t, inputCalls(fake.snapshotCalls()), before)

	res = callTool(t, session, "click", map[string]any{"x": 30, "y": 40})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, computer.ButtonLeft, fake.lastButton)
	require.Equal(t, computer.Point{X: 30, Y: 40}, fake.cursor)

	res = callTool(t, session, "click", map[string]any{"x": 31, "y": 41, "button": "middle"})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, computer.ButtonMiddle, fake.lastButton)

	res = callTool(t, session, "right_click", map[string]any{"x": 30, "y": 40})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, computer.ButtonRight, fake.lastButton)

	res = callTool(t, session, "double_click", map[string]any{"x": 30, "y": 40})
	require.False(t, res.IsError, textContent(t, res))

	res = callTool(t, session, "drag", map[string]any{"x": 1, "y": 2, "end_x": 3, "end_y": 4})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, [4]int{1, 2, 3, 4}, fake.lastDrag)

	before = len(inputCalls(fake.snapshotCalls()))
	res = callTool(t, session, "drag", map[string]any{"x": 1, "y": 2, "end_x": 300, "end_y": 4})
	require.Equal(t, "invalid_coordinates", errorCode(t, res))
	require.Len(t, inputCalls(fake.snapshotCalls()), before)

	res = callTool(t, session, "scroll", map[string]any{})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, [2]int{0, 3}, fake.lastScroll)

	res = callTool(t, session, "scroll", map[string]any{"dx": -2, "dy": 5})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, [2]int{-2, 5}, fake.lastScroll)

	before = len(inputCalls(fake.snapshotCalls()))
	res = callTool(t, session, "scroll", map[string]any{"dy": MaxScrollNotches + 1})
	require.Equal(t, "invalid_argument", errorCode(t, res))
	require.Len(t, inputCalls(fake.snapshotCalls()), before)

	text := "hello\nworld"
	res = callTool(t, session, "type", map[string]any{"text": text})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, text, fake.lastText)

	before = len(inputCalls(fake.snapshotCalls()))
	res = callTool(t, session, "type", map[string]any{"text": ""})
	require.Equal(t, "invalid_argument", errorCode(t, res))
	require.Len(t, inputCalls(fake.snapshotCalls()), before)

	res = callTool(t, session, "key", map[string]any{"key": "ENTER"})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, "enter", fake.lastKey)

	res = callTool(t, session, "key", map[string]any{"key": "A"})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, "A", fake.lastKey)

	before = len(inputCalls(fake.snapshotCalls()))
	res = callTool(t, session, "key", map[string]any{"key": "not-a-key"})
	require.Equal(t, "invalid_argument", errorCode(t, res))
	require.Len(t, inputCalls(fake.snapshotCalls()), before)

	res = callTool(t, session, "hotkey", map[string]any{"modifiers": "ctrl+shift", "key": "T"})
	require.False(t, res.IsError, textContent(t, res))
	require.Equal(t, []string{"ctrl", "shift"}, fake.lastHotkeyMods)
	require.Equal(t, "T", fake.lastHotkeyKey)

	before = len(inputCalls(fake.snapshotCalls()))
	for _, args := range []map[string]any{
		{"modifiers": "", "key": "t"},
		{"modifiers": "ctrl+meta", "key": "t"},
		{"modifiers": "ctrl+", "key": "t"},
	} {
		res = callTool(t, session, "hotkey", args)
		require.Equal(t, "invalid_argument", errorCode(t, res), fmt.Sprint(args))
	}
	require.Len(t, inputCalls(fake.snapshotCalls()), before)

	// Missing required coordinates are rejected by the MCP input schema
	// before the handler sees them.
	res = callTool(t, session, "click", map[string]any{"x": 10})
	require.True(t, res.IsError)
}

func TestBackendErrorsBecomeJSONToolErrors(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{
		screen:        computer.Size{Width: 200, Height: 100},
		screenshotErr: fmt.Errorf("password_protected: screen capture denied"),
		actionErr:     fmt.Errorf("send input failed"),
	}
	session := startTestServer(t, Options{Backend: fake, AllowInput: true, Annotator: &fakeAnnotator{}})

	res := callTool(t, session, "screenshot", map[string]any{})
	require.Equal(t, "password_protected", errorCode(t, res))
	require.Contains(t, textContent(t, res), "screen capture denied")

	res = callTool(t, session, "move", map[string]any{"x": 10, "y": 10})
	require.Equal(t, "failed", errorCode(t, res))
	require.Contains(t, textContent(t, res), "send input failed")

	// A failed call does not wedge the server: later calls still run.
	fake.mu.Lock()
	fake.screenshotErr = nil
	fake.actionErr = nil
	fake.mu.Unlock()
	res = callTool(t, session, "move", map[string]any{"x": 10, "y": 10})
	require.False(t, res.IsError, textContent(t, res))
}

func TestAutomationTimeoutReturnsTimeoutCode(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{screen: computer.Size{Width: 200, Height: 100}, blockAutomation: true}
	session := startTestServer(t, Options{
		Backend:   fake,
		Timeout:   40 * time.Millisecond,
		Annotator: &fakeAnnotator{},
	})
	started := time.Now()
	res := callTool(t, session, "windows", nil)
	require.Equal(t, "timeout", errorCode(t, res))
	require.Less(t, time.Since(started), 2000*time.Millisecond)
}

func TestCompletedCallPastDeadlineIsReportedAsSuccess(t *testing.T) {
	t.Parallel()

	server := New(Options{Backend: &fakeDesktop{screen: computer.Size{Width: 200, Height: 100}}, Timeout: 10 * time.Millisecond})
	err := server.onDesktop(context.Background(), func(context.Context) error {
		time.Sleep(35 * time.Millisecond)
		return nil
	})
	require.NoError(t, err, "input that already completed must not be reported as a timeout that invites a retry")
}

func TestQueuedCallTimesOutWhileWaitingForDesktop(t *testing.T) {
	t.Parallel()

	server := New(Options{Backend: &fakeDesktop{screen: computer.Size{Width: 200, Height: 100}}, Timeout: 30 * time.Millisecond})
	started := make(chan struct{})
	release := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- server.onDesktop(context.Background(), func(context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started

	queued := make(chan error, 1)
	go func() {
		queued <- server.onDesktop(context.Background(), func(context.Context) error {
			t.Error("queued call must not reach the backend after its deadline")
			return nil
		})
	}()
	select {
	case err := <-queued:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(2 * time.Second):
		t.Fatal("queued call did not honor its deadline while waiting for the desktop lock")
	}
	close(release)
	require.NoError(t, <-firstDone)
}

func TestBackendCallsAreSerialized(t *testing.T) {
	t.Parallel()

	fake := &fakeDesktop{screen: computer.Size{Width: 200, Height: 100}}
	server := New(Options{Backend: fake, Timeout: 2 * time.Second})

	var active, maxActive int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := server.onDesktop(context.Background(), func(context.Context) error {
				mu.Lock()
				active++
				if active > maxActive {
					maxActive = active
				}
				mu.Unlock()
				time.Sleep(15 * time.Millisecond)
				mu.Lock()
				active--
				mu.Unlock()
				return nil
			})
			require.NoError(t, err)
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, maxActive, "desktop backend calls must not overlap")
}

func TestAnnotateToolLifecycle(t *testing.T) {
	t.Parallel()

	ann := &fakeAnnotator{}
	session := startTestServer(t, Options{Annotator: ann})

	res := callTool(t, session, "annotate", map[string]any{"action": "state"})
	require.False(t, res.IsError, textContent(t, res))
	var out struct {
		OK    bool           `json:"ok"`
		State annotate.State `json:"state"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &out))
	require.True(t, out.OK)
	require.False(t, out.State.Visible)

	showArgs := map[string]any{
		"action":       "show",
		"auto_hide_ms": 4000,
		"annotations": []map[string]any{
			{"type": "arrow", "x": 10, "y": 20, "end_x": 100, "end_y": 120, "color": "yellow"},
			{"type": "text", "x": 20, "y": 30, "text": "Click here"},
			{"type": "badge", "x": 60, "y": 60, "text": "1", "color": "blue"},
			{"type": "spotlight", "x": 40, "y": 40, "width": 120, "height": 80, "fill": "#00000066"},
		},
	}
	res = callTool(t, session, "annotate", showArgs)
	require.False(t, res.IsError, textContent(t, res))
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &out))
	require.True(t, out.State.Visible)
	require.Equal(t, 4, out.State.Count)
	require.Equal(t, 4000, out.State.AutoHideMS)
	require.Len(t, ann.shown, 1)
	require.Equal(t, 4000, ann.shown[0].AutoHideMS)
	// Defaults are normalized before the overlay sees the request.
	require.Equal(t, annotate.DefaultStroke, ann.shown[0].Annotations[0].StrokeWidth)
	require.Equal(t, annotate.DefaultFontSize, ann.shown[0].Annotations[1].FontSize)
	require.Equal(t, annotate.DefaultBadgeRadius, ann.shown[0].Annotations[2].Radius)
	require.Equal(t, annotate.DefaultSpotlightCorner, ann.shown[0].Annotations[3].CornerRadius)
	require.NotNil(t, ann.shown[0].Annotations[0].EndX)
	require.Equal(t, 100, *ann.shown[0].Annotations[0].EndX)

	// An empty annotation list hides the overlay.
	res = callTool(t, session, "annotate", map[string]any{"action": "show", "annotations": []any{}})
	require.False(t, res.IsError, textContent(t, res))
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &out))
	require.False(t, out.State.Visible)
	require.Equal(t, 1, ann.hidden)

	res = callTool(t, session, "annotate", map[string]any{"action": "hide"})
	require.False(t, res.IsError, textContent(t, res))
	require.NoError(t, json.Unmarshal([]byte(textContent(t, res)), &out))
	require.False(t, out.State.Visible)
	require.Equal(t, 2, ann.hidden)

	// Invalid shapes and options are rejected before the overlay is called.
	shownBefore := len(ann.shown)
	res = callTool(t, session, "annotate", map[string]any{
		"action":      "show",
		"annotations": []map[string]any{{"type": "arrow", "x": 10, "y": 20}},
	})
	require.Equal(t, "invalid_annotation", errorCode(t, res))
	require.Len(t, ann.shown, shownBefore)

	res = callTool(t, session, "annotate", map[string]any{"action": "show", "auto_hide_ms": annotate.MaxAutoHideMS + 1})
	require.Equal(t, "invalid_annotation", errorCode(t, res))
	require.Len(t, ann.shown, shownBefore)

	res = callTool(t, session, "annotate", map[string]any{"action": "draw"})
	require.Equal(t, "invalid_action", errorCode(t, res))
	require.Len(t, ann.shown, shownBefore)
}

func TestAnnotateToolReportsOverlayErrors(t *testing.T) {
	t.Parallel()

	ann := &fakeAnnotator{err: fmt.Errorf("UpdateLayeredWindow failed")}
	session := startTestServer(t, Options{Annotator: ann})
	res := callTool(t, session, "annotate", map[string]any{
		"action":      "show",
		"annotations": []map[string]any{{"type": "rect", "x": 1, "y": 2, "width": 10, "height": 20}},
	})
	require.True(t, res.IsError)
	require.Contains(t, textContent(t, res), "UpdateLayeredWindow failed")
}

type fakeAnnotator struct {
	mu     sync.Mutex
	state  annotate.State
	shown  []annotate.Request
	hidden int
	err    error
}

func (f *fakeAnnotator) Show(req annotate.Request) (annotate.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.state, f.err
	}
	if len(req.Annotations) == 0 {
		f.hidden++
		f.state = annotate.State{}
		return f.state, nil
	}
	f.shown = append(f.shown, req)
	f.state = annotate.State{
		Visible:    len(req.Annotations) > 0,
		Count:      len(req.Annotations),
		AutoHideMS: req.AutoHideMS,
	}
	return f.state, nil
}

func (f *fakeAnnotator) Hide() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hidden++
	f.state.Visible = false
	f.state.Count = 0
	f.state.AutoHideMS = 0
	return nil
}

func (f *fakeAnnotator) State() annotate.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func TestNormalizeKeyAndModifiers(t *testing.T) {
	t.Parallel()

	key, err := normalizeKey(" Enter ")
	require.NoError(t, err)
	require.Equal(t, "enter", key)
	key, err = normalizeKey("!")
	require.NoError(t, err)
	require.Equal(t, "!", key)
	_, err = normalizeKey("")
	require.Error(t, err)
	_, err = normalizeKey("not-a-key")
	require.Error(t, err)

	mods, err := parseHotkeyModifiers(" Ctrl + Shift ")
	require.NoError(t, err)
	require.Equal(t, []string{"ctrl", "shift"}, mods)
	for _, bad := range []string{"", "ctrl+", "+alt", "ctrl+meta"} {
		_, err := parseHotkeyModifiers(bad)
		require.Error(t, err, strings.TrimSpace(bad))
	}
}
