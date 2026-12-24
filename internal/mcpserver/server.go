// Package mcpserver exposes ATLAS desktop computer-use to external agents
// over the Model Context Protocol. Observation tools and the click-through
// guide overlay are available by default; mouse and keyboard input tools
// require an explicit AllowInput opt-in so a server started for read-only
// guidance never moves the user's pointer or types into their applications.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/annotate"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DefaultCallTimeout bounds one tool call when Options.Timeout is zero.
const DefaultCallTimeout = 30 * time.Second

// Annotator is the guide overlay used by the annotate tool. The process
// overlay service implements it; tests may inject a fake.
type Annotator interface {
	Show(annotate.Request) (annotate.State, error)
	Hide() error
	State() annotate.State
}

// Options configures an MCP desktop server.
type Options struct {
	// Backend drives the local desktop. The CLI passes computer.Open();
	// tests inject a fake. A nil Backend makes every desktop tool return a
	// clear unsupported-platform error.
	Backend computer.Backend
	// Automation supplies read-only accessibility observations such as
	// monitors, windows and inspect. When nil, a Backend implementing
	// computer.AutomationBackend is used automatically.
	Automation computer.AutomationBackend
	// Annotator draws the guide overlay. When nil, annotate.Shared() is
	// opened on first use so this server and the agent tool share one
	// overlay window.
	Annotator Annotator
	// AllowInput registers mouse and keyboard input tools. It is false by
	// default, leaving only observation and guide tools.
	AllowInput bool
	// Timeout bounds each tool call. Zero selects DefaultCallTimeout.
	Timeout time.Duration
	// Logger receives server lifecycle messages. Protocol stdout is never
	// used for logs; the CLI passes a stderr logger.
	Logger *slog.Logger
	// Version is reported as the server implementation version. Empty
	// falls back to the build version.
	Version string
}

// Server is an MCP server for the local desktop. A single mutex serializes
// backend calls so concurrent tool requests cannot interleave pointer
// movement, input and captures.
type Server struct {
	backend    computer.Backend
	automation computer.AutomationBackend
	annotator  Annotator
	allowInput bool
	timeout    time.Duration
	logger     *slog.Logger
	// desktop is a one-slot semaphore; acquiring it through a select lets a
	// queued call respect its deadline instead of waiting out the current
	// call and overrunning its own timeout.
	desktop chan struct{}
	mcp     *mcp.Server
}

// New builds the MCP server and registers its tools.
func New(opts Options) *Server {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	automation := opts.Automation
	if automation == nil && opts.Backend != nil {
		if auto, ok := opts.Backend.(computer.AutomationBackend); ok {
			automation = auto
		}
	}
	ver := opts.Version
	if ver == "" {
		ver = version.Version
	}
	instructions := "Control and explain the user's local Windows desktop. Coordinates are virtual-screen physical pixels in the same space as screenshots: (0, 0) is the top-left of the full virtual-screen capture and screen_size reports its dimensions. Screenshots may be downscaled; multiply image pixels by scale_factor to obtain screen coordinates. Prefer read-only tools to inspect first, then act precisely. The annotate tool draws a click-through guide overlay that never takes focus and is not a click target."
	if !opts.AllowInput {
		instructions += " This server is in read-only guide mode: mouse and keyboard input tools are not available. The user can enable them by starting the server with `atlas mcp serve --allow-input`."
	}
	s := &Server{
		backend:    opts.Backend,
		automation: automation,
		annotator:  opts.Annotator,
		allowInput: opts.AllowInput,
		timeout:    timeout,
		logger:     logger,
		desktop:    make(chan struct{}, 1),
	}
	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name:    "atlas-desktop",
		Title:   "ATLAS Desktop",
		Version: ver,
	}, &mcp.ServerOptions{
		Instructions: instructions,
		Logger:       logger,
	})
	s.registerObserveTools()
	s.registerAnnotateTool()
	if opts.AllowInput {
		s.registerInputTools()
	}
	return s
}

// Run serves MCP on transport until the client disconnects or ctx ends.
func (s *Server) Run(ctx context.Context, transport mcp.Transport) error {
	return s.mcp.Run(ctx, transport)
}

var (
	errNoBackend    = fmt.Errorf("computer-use: desktop backend is unavailable on this platform: %w", computer.ErrUnsupportedPlatform)
	errNoAutomation = fmt.Errorf("computer-use: desktop accessibility observation is unavailable on this platform: %w", computer.ErrUnsupportedPlatform)
)

// onDesktop runs fn while holding the desktop lock, bounded by the call
// timeout and the caller context. Backend methods without a context argument
// are synchronous, so cancellation is honored before the call; a call that
// already dispatched and completed is reported as success rather than as a
// timeout, because reporting an error could make a client retry input that
// was already sent.
func (s *Server) onDesktop(ctx context.Context, fn func(context.Context) error) error {
	if s.backend == nil {
		return errNoBackend
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	select {
	case s.desktop <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.desktop }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(ctx)
}

// inputError marks errors caused by invalid tool arguments rather than a
// failed desktop operation.
type inputError struct{ msg string }

func (e *inputError) Error() string { return e.msg }

func inputErrorf(format string, args ...any) error {
	return &inputError{msg: fmt.Sprintf(format, args...)}
}

type errorPayload struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func success(v any) (*mcp.CallToolResult, any, error) {
	encoded, err := json.Marshal(v)
	if err != nil {
		return failure(err)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: v,
	}, nil, nil
}

func failure(err error) (*mcp.CallToolResult, any, error) {
	if err == nil {
		err = errors.New("unknown error")
	}
	payload := errorPayload{Error: err.Error(), Code: classifyError(err)}
	encoded, _ := json.Marshal(payload)
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: payload,
	}, nil, nil
}

// classifyError maps backend and validation errors to a stable short code
// alongside the original message so agents can branch on the cause.
func classifyError(err error) string {
	switch {
	case err == nil:
		return "failed"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, computer.ErrUnsupportedPlatform), errors.Is(err, annotate.ErrUnsupportedPlatform):
		return "unsupported_platform"
	}
	var invalid *inputError
	if errors.As(err, &invalid) {
		switch {
		case strings.HasPrefix(invalid.msg, "unknown action"):
			return "invalid_action"
		case strings.HasPrefix(invalid.msg, "annotations["),
			strings.HasPrefix(invalid.msg, "too many annotations"),
			strings.HasPrefix(invalid.msg, "auto_hide_ms"):
			return "invalid_annotation"
		}
		return "invalid_argument"
	}
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "invalid screen coordinates"):
		return "invalid_coordinates"
	case strings.HasPrefix(msg, "computer-use: unknown key"), strings.HasPrefix(msg, "unknown key"),
		strings.HasPrefix(msg, "unknown modifier"):
		return "invalid_key"
	case strings.HasPrefix(msg, "computer-use: nothing to type"):
		return "invalid_argument"
	case strings.HasPrefix(msg, "annotations["), strings.Contains(msg, "virtual screen"):
		return "invalid_annotation"
	}
	if prefix, rest, ok := strings.Cut(msg, ":"); ok {
		prefix = strings.TrimSpace(prefix)
		if isCodeToken(prefix) && strings.TrimSpace(rest) != "" {
			return prefix
		}
	}
	return "failed"
}

func isCodeToken(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func boolPtr(v bool) *bool { return &v }

// readOnlyAnnotations marks passive desktop observation tools.
func readOnlyAnnotations(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		DestructiveHint: boolPtr(false),
		IdempotentHint:  true,
		OpenWorldHint:   boolPtr(false),
	}
}

// inputAnnotations marks tools that move the pointer or send keyboard input.
func inputAnnotations(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    false,
		DestructiveHint: boolPtr(true),
		IdempotentHint:  false,
		OpenWorldHint:   boolPtr(true),
	}
}

// guideAnnotations marks the non-destructive overlay tool.
func guideAnnotations(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    false,
		DestructiveHint: boolPtr(false),
		IdempotentHint:  true,
		OpenWorldHint:   boolPtr(false),
	}
}
