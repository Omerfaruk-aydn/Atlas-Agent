package debugger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/go-dap"
)

// Options configures how a Session launches a debug adapter and bounds its
// actions.
type Options struct {
	// DlvPath is the `dlv` binary to run. Empty means "dlv" on PATH.
	DlvPath string
	// PythonPath is the interpreter debugpy runs under. Empty auto-detects
	// the project virtual environment, then PATH.
	PythonPath string
	// NodePath is the node binary used to run js-debug. Empty means PATH.
	NodePath string
	// JSDebugPath points at js-debug's dapDebugServer.js (or an executable
	// wrapper taking "port host"). Empty auto-detects.
	JSDebugPath string
	// ActionTimeout bounds a single request/response round trip
	// (setBreakpoints, evaluate, ...). It does not bound continue/step,
	// which wait for the debuggee to actually stop -- that can take
	// arbitrarily long and is bounded by the caller's context instead.
	ActionTimeout time.Duration
	// ConnectTimeout bounds waiting for the adapter process to start
	// listening. Zero means 15 seconds.
	ConnectTimeout time.Duration
	// LaunchTimeout bounds the launch handshake, which includes compiling
	// the target for Delve. Zero means 2 minutes.
	LaunchTimeout time.Duration
}

func (o Options) withDefaults() Options {
	if o.ActionTimeout <= 0 {
		o.ActionTimeout = 30 * time.Second
	}
	if o.ConnectTimeout <= 0 {
		o.ConnectTimeout = 15 * time.Second
	}
	if o.LaunchTimeout <= 0 {
		o.LaunchTimeout = 2 * time.Minute
	}
	return o
}

// LaunchSpec describes one debug target: which adapter runs it, and the
// DAP launch (or attach) arguments that tell the adapter what to start.
// Build one with ParseLaunch / ResolveLaunch, or by hand for a custom
// target.
type LaunchSpec struct {
	Kind Kind
	// Request is "launch" or "attach".
	Request string
	// Display is a short human description, e.g. "go test ./pkg -run TestX".
	Display string
	// Dir is the working directory of the adapter process and, usually, the
	// debuggee. Empty leaves the agent's own directory.
	Dir string
	// AdapterID is sent in the DAP initialize request.
	AdapterID string
	// Arguments are the adapter-specific launch/attach arguments.
	Arguments map[string]any
	// ExpectChild is set for js-debug, which runs the debuggee in a child
	// DAP session announced through a startDebugging reverse request.
	ExpectChild bool
	// PID is the attached process for an attach spec.
	PID int
}

// StoppedInfo describes where execution is paused.
type StoppedInfo struct {
	Reason      string
	ThreadID    int
	Description string
	Text        string
	File        string
	Line        int
	FuncName    string
}

// OutputEntry is one piece of debuggee or adapter output with whatever
// position the adapter attached to it. Logpoints report their message this
// way.
type OutputEntry struct {
	Seq      int
	Category string
	Text     string
	Source   string
	Line     int
}

const (
	maxOutputBuf     = 1 << 20
	maxOutputEntries = 4000
	maxStderrTail    = 8 << 10
)

// Session owns one debug adapter process debugging one program: launch, set
// breakpoints, step, inspect. It is not safe for concurrent use by more
// than one caller at a time (mirrors a real debugger's single line of
// control), which the debugger tool enforces per chat session.
type Session struct {
	cmd      *exec.Cmd
	procDone chan struct{}
	stderr   *tailBuffer
	// dial opens another connection to the adapter, for child sessions.
	dial func() (net.Conn, error)
	conn net.Conn
	root *client
	opts Options
	spec LaunchSpec
	caps dap.Capabilities
	// adapterLabel overrides the external adapter name in user-facing text
	// when a built-in backend serves the session.
	adapterLabel string

	mu              sync.Mutex
	active          *client
	children        []*client
	currentThreadID int
	closed          bool
	breakpoints     map[string][]dap.SourceBreakpoint
	exceptionSet    []string
	childReady      chan struct{}
	childOnce       sync.Once
	childErr        error

	events    chan Event
	eventsWG  sync.WaitGroup
	lastStop  *StoppedInfo
	lastExit  *int
	lastTerm  bool
	outputBuf strings.Builder
	outLog    []OutputEntry
	outSeq    int
	outMu     sync.Mutex
}

// tailBuffer keeps the last few KiB written to it; used to surface an
// adapter's stderr when it fails to start.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > maxStderrTail {
		t.buf = t.buf[len(t.buf)-maxStderrTail:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// Start launches `dlv dap`, connects to it, and runs the Go program under
// the debugger with an initial breakpoint at entry so the caller can set
// real breakpoints before anything actually executes.
func Start(ctx context.Context, opts Options, program string, args []string) (*Session, error) {
	spec := LaunchSpec{
		Kind:      KindGo,
		Request:   "launch",
		Display:   strings.TrimSpace(program + " " + strings.Join(args, " ")),
		Dir:       programDir(program),
		AdapterID: "atlas-agent",
		Arguments: map[string]any{
			"mode":        "debug",
			"program":     program,
			"args":        args,
			"stopOnEntry": true,
			// "local" (Delve's default) connects the debuggee's stdout/stderr
			// straight to dlv's own, which atlas-agent never reads. "remote"
			// relays it as DAP output events instead, which DrainOutput
			// surfaces to the tool -- otherwise the debuggee could deadlock
			// waiting for a doomed write to a closed pipe, and its output
			// would be invisible either way.
			"outputMode": "remote",
		},
	}
	if len(args) == 0 {
		delete(spec.Arguments, "args")
	}
	return StartSpec(ctx, opts, spec)
}

// StartSpec starts the adapter for spec.Kind, performs the DAP handshake,
// and returns once the debuggee is launched (or attached) and the adapter
// has been told configuration is done. The debuggee is normally paused at
// its entry point; call WaitStopped to observe that.
func StartSpec(ctx context.Context, opts Options, spec LaunchSpec) (*Session, error) {
	opts = opts.withDefaults()
	adapter, err := resolveAdapter(ctx, spec.Kind, opts, spec.Dir)
	if err != nil {
		var missing *AdapterMissingError
		if errors.As(err, &missing) {
			if native, used, nerr := startNativeSession(ctx, opts, spec); used {
				if nerr != nil {
					return nil, nerr
				}
				return native, nil
			}
		}
		return nil, err
	}
	if adapter.Python != "" && spec.Kind == KindPython {
		if _, ok := spec.Arguments["python"]; !ok {
			spec.Arguments["python"] = adapter.Python
		}
	}

	addr, ln, err := reserveLoopbackAddr(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to reserve a port for the %s adapter: %w", spec.Kind.AdapterName(), err)
	}
	host, port, _ := net.SplitHostPort(addr)
	ln.Close() // the adapter needs the port free to bind it itself

	args := make([]string, len(adapter.Args))
	for i, a := range adapter.Args {
		a = strings.ReplaceAll(a, "{host}", host)
		a = strings.ReplaceAll(a, "{port}", port)
		args[i] = a
	}

	// context.Background(), not ctx: the adapter process must outlive this
	// call (it runs for the whole debug session, well past Start
	// returning), the same reason shell.BackgroundShellManager starts
	// commands detached from the calling request's context.
	cmd := exec.CommandContext(context.Background(), adapter.Path, args...)
	// For Delve the build runs from the adapter's cwd; left at whatever
	// directory atlas-agent happens to be running in -- almost always a
	// different Go module -- that fails with "directory ... outside main
	// module". Running from the project directory fixes that for every
	// adapter.
	if spec.Dir != "" {
		cmd.Dir = spec.Dir
	}
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	cmd.Stdout = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start %s: %w", adapter.Path, err)
	}
	procDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(procDone)
	}()

	conn, err := dialWithRetry(ctx, addr, opts.ConnectTimeout, procDone)
	if err != nil {
		_ = cmd.Process.Kill()
		<-procDone
		if tail := stderr.String(); tail != "" {
			return nil, fmt.Errorf("failed to connect to the %s adapter: %w\nadapter output: %s", spec.Kind.AdapterName(), err, tail)
		}
		return nil, fmt.Errorf("failed to connect to the %s adapter: %w", spec.Kind.AdapterName(), err)
	}

	s := newSession(conn, opts, spec)
	s.cmd = cmd
	s.procDone = procDone
	s.stderr = stderr
	s.dial = func() (net.Conn, error) {
		return dialWithRetry(context.Background(), addr, opts.ConnectTimeout, procDone)
	}

	if err := s.launch(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// newSession wires a Session around an established adapter connection. It
// does not start any process, so tests can drive it against a fake adapter.
func newSession(conn net.Conn, opts Options, spec LaunchSpec) *Session {
	s := &Session{
		conn:        conn,
		opts:        opts.withDefaults(),
		spec:        spec,
		events:      make(chan Event, 256),
		breakpoints: map[string][]dap.SourceBreakpoint{},
		childReady:  make(chan struct{}),
	}
	s.root = s.newPeer(conn)
	s.active = s.root
	return s
}

// newPeer builds a client for conn with the reverse-request handler and the
// event pump attached.
func (s *Session) newPeer(conn net.Conn) *client {
	cl := newClient(conn)
	cl.setReverseHandler(s.handleReverse)
	s.eventsWG.Add(1)
	go s.pumpEvents(cl)
	return cl
}

// programDir returns the directory dlv's `go build` should run from for
// program: program itself if it is already a directory, otherwise its
// parent. Empty (and thus "leave cmd.Dir alone") if program can't be
// stat'd -- an unresolvable program is reported clearly enough by the
// launch request itself.
func programDir(program string) string {
	info, err := os.Stat(program)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return program
	}
	return filepath.Dir(program)
}

// reserveLoopbackAddr picks a free loopback port by binding to :0. The
// listener is returned still open so the caller controls exactly when the
// port is released, narrowing (not eliminating) the window in which
// something else could grab it before the adapter does.
func reserveLoopbackAddr(ctx context.Context) (string, net.Listener, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	return ln.Addr().String(), ln, nil
}

func dialWithRetry(ctx context.Context, addr string, timeout time.Duration, procDone <-chan struct{}) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var dialer net.Dialer
	var lastErr error
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if procDone != nil {
			select {
			case <-procDone:
				return nil, errors.New("the adapter process exited before it started listening")
			default:
			}
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		conn, err := dialer.DialContext(attemptCtx, "tcp", addr)
		cancel()
		if err == nil {
			return conn, nil
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("timed out waiting for the adapter to listen on %s: %w", addr, lastErr)
}

// pumpEvents keeps the latest stop/exit/terminate state and appends
// program output, so a request handler (which runs on whatever goroutine
// the tool calls it from) can read consistent state without racing the
// client's read loop.
func (s *Session) pumpEvents(cl *client) {
	defer s.eventsWG.Done()
	for ev := range cl.Events() {
		switch ev.Kind {
		case "stopped":
			s.mu.Lock()
			s.currentThreadID = ev.ThreadID
			if s.active != cl && cl != s.root {
				s.active = cl
			}
			s.mu.Unlock()
			// The stopped event alone doesn't carry a file/line -- that
			// needs a stackTrace call, done lazily by whoever is waiting
			// on this stop (see WaitStopped), not here, so pumpEvents
			// never blocks on a request of its own.
			s.forward(ev)
		case "terminated", "exited":
			s.forward(ev)
		case "output":
			s.recordOutput(ev)
		}
	}
}

func (s *Session) forward(ev Event) {
	select {
	case s.events <- ev:
	default:
	}
}

func (s *Session) recordOutput(ev Event) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	s.outputBuf.WriteString(ev.Output)
	if s.outputBuf.Len() > maxOutputBuf {
		keep := s.outputBuf.String()
		keep = keep[len(keep)-maxOutputBuf/2:]
		s.outputBuf.Reset()
		s.outputBuf.WriteString(keep)
	}
	s.outSeq++
	s.outLog = append(s.outLog, OutputEntry{Seq: s.outSeq, Category: ev.Category, Text: ev.Output, Source: ev.Source, Line: ev.Line})
	if len(s.outLog) > maxOutputEntries {
		s.outLog = append([]OutputEntry(nil), s.outLog[len(s.outLog)-maxOutputEntries/2:]...)
	}
}

// OutputSince returns every output entry recorded after sequence number
// after (0 for all retained entries) and the newest sequence number seen.
// Unlike DrainOutput it does not consume anything, so several readers
// (the investigation recorder and the agent's own output action) coexist.
func (s *Session) OutputSince(after int) ([]OutputEntry, int) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	var out []OutputEntry
	for _, e := range s.outLog {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out, s.outSeq
}

// handleReverse answers requests the adapter sends to the client.
func (s *Session) handleReverse(command string, args json.RawMessage) (any, error) {
	switch command {
	case "startDebugging":
		var a struct {
			Request       string         `json:"request"`
			Configuration map[string]any `json:"configuration"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, fmt.Errorf("invalid startDebugging arguments: %w", err)
		}
		if a.Request == "" {
			a.Request = "launch"
		}
		go s.adoptChild(a.Request, a.Configuration)
		return map[string]any{}, nil
	case "runInTerminal":
		return nil, errors.New("runInTerminal is not supported: the debuggee runs on the adapter's internal console")
	}
	return nil, fmt.Errorf("unsupported request %q", command)
}

// adoptChild opens a second connection to the adapter for a child debug
// session (js-debug spawns one per debuggee target), replays the stored
// breakpoints into it and makes it the active session.
func (s *Session) adoptChild(request string, cfg map[string]any) {
	fail := func(err error) {
		s.mu.Lock()
		s.childErr = err
		s.mu.Unlock()
		s.childOnce.Do(func() { close(s.childReady) })
	}
	if s.dial == nil {
		fail(errors.New("adapter requested a child debug session but cannot open another connection"))
		return
	}
	conn, err := s.dial()
	if err != nil {
		fail(fmt.Errorf("opening child debug session: %w", err))
		return
	}
	cl := s.newPeer(conn)
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.LaunchTimeout)
	defer cancel()
	if err := s.handshake(ctx, cl, request, cfg, s.spec.AdapterID, nil); err != nil {
		_ = cl.Close()
		fail(fmt.Errorf("starting child debug session: %w", err))
		return
	}
	s.mu.Lock()
	s.children = append(s.children, cl)
	s.active = cl
	s.mu.Unlock()
	s.childOnce.Do(func() { close(s.childReady) })
}

// cl returns the client requests should go to: the child session when the
// adapter created one, otherwise the primary connection.
func (s *Session) cl() *client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *Session) launch(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, s.opts.LaunchTimeout)
	defer cancel()

	var caps dap.Capabilities
	if err := s.handshake(ctx, s.root, s.spec.Request, s.spec.Arguments, s.spec.AdapterID, &caps); err != nil {
		return err
	}
	s.mu.Lock()
	s.caps = caps
	s.mu.Unlock()

	if s.spec.ExpectChild {
		select {
		case <-s.childReady:
			s.mu.Lock()
			err := s.childErr
			s.mu.Unlock()
			if err != nil {
				return err
			}
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for the adapter to start the debuggee session: %w", ctx.Err())
		}
	}
	return nil
}

// handshake performs initialize, launch/attach, breakpoint replay and
// configurationDone in the order the DAP specification requires, which
// differs from "send each and wait": launch's response may only arrive
// after configurationDone, and breakpoints must be sent between the
// "initialized" event and configurationDone.
func (s *Session) handshake(ctx context.Context, cl *client, request string, args map[string]any, adapterID string, capsOut *dap.Capabilities) error {
	if adapterID == "" {
		adapterID = "atlas-agent"
	}
	initReq := &dap.InitializeRequest{
		Request: dap.Request{Command: "initialize"},
		Arguments: dap.InitializeRequestArguments{
			ClientID:                      "atlas-agent",
			ClientName:                    "Atlas Agent",
			AdapterID:                     adapterID,
			LinesStartAt1:                 true,
			ColumnsStartAt1:               true,
			PathFormat:                    "path",
			SupportsVariableType:          true,
			SupportsStartDebuggingRequest: true,
		},
	}
	var initResp dap.InitializeResponse
	if err := cl.send(ctx, initReq, &initResp); err != nil {
		return fmt.Errorf("initialize failed: %w", s.withAdapterOutput(err))
	}
	if capsOut != nil {
		*capsOut = initResp.Body
	}

	rawArgs, err := json.Marshal(args)
	if err != nil {
		return err
	}
	var req dap.RequestMessage
	if request == "attach" {
		req = &dap.AttachRequest{Request: dap.Request{Command: "attach"}, Arguments: rawArgs}
	} else {
		req = &dap.LaunchRequest{Request: dap.Request{Command: "launch"}, Arguments: rawArgs}
	}
	lp, err := cl.call(req)
	if err != nil {
		return err
	}

	launched := false
	select {
	case <-cl.Initialized():
	case msg, ok := <-lp.Response():
		if err := lp.finish(msg, ok, nil); err != nil {
			return s.launchFailure(request, err)
		}
		launched = true
		// Some adapters answer launch first and announce "initialized"
		// right after; others never send it. Give it a short grace window.
		select {
		case <-cl.Initialized():
		case <-time.After(3 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	case <-ctx.Done():
		return fmt.Errorf("timed out waiting for the debug adapter to accept the %s request: %w", request, ctx.Err())
	}

	if err := s.replayBreakpoints(ctx, cl); err != nil {
		return err
	}
	if initResp.Body.SupportsConfigurationDoneRequest || !launched {
		confReq := &dap.ConfigurationDoneRequest{Request: dap.Request{Command: "configurationDone"}}
		if err := cl.send(ctx, confReq, nil); err != nil {
			return fmt.Errorf("configurationDone failed: %w", err)
		}
	}
	if !launched {
		if err := lp.wait(ctx, nil); err != nil {
			return s.launchFailure(request, err)
		}
	}
	return nil
}

// replayBreakpoints sends every stored breakpoint and exception filter to
// cl; used for the first configuration phase and for child sessions.
func (s *Session) replayBreakpoints(ctx context.Context, cl *client) error {
	s.mu.Lock()
	files := make(map[string][]dap.SourceBreakpoint, len(s.breakpoints))
	for f, b := range s.breakpoints {
		files[f] = append([]dap.SourceBreakpoint(nil), b...)
	}
	filters := append([]string(nil), s.exceptionSet...)
	s.mu.Unlock()

	for file, bps := range files {
		if _, err := s.sendBreakpoints(ctx, cl, file, bps); err != nil {
			return fmt.Errorf("setting breakpoints in %s: %w", file, err)
		}
	}
	if len(filters) > 0 {
		req := &dap.SetExceptionBreakpointsRequest{
			Request:   dap.Request{Command: "setExceptionBreakpoints"},
			Arguments: dap.SetExceptionBreakpointsArguments{Filters: filters},
		}
		if err := cl.send(ctx, req, nil); err != nil {
			return fmt.Errorf("setting exception breakpoints: %w", err)
		}
	}
	return nil
}

// launchFailure folds whatever the adapter printed into a launch error: a
// launch failure is almost always a build error, and the actual compiler
// output only ever arrives as "output" events, never in the response
// itself.
func (s *Session) launchFailure(request string, err error) error {
	time.Sleep(200 * time.Millisecond)
	return fmt.Errorf("%s failed: %w", request, s.withAdapterOutput(err))
}

func (s *Session) withAdapterOutput(err error) error {
	out := strings.TrimSpace(s.DrainOutput())
	if out == "" && s.stderr != nil {
		out = s.stderr.String()
	}
	if out == "" {
		return err
	}
	return fmt.Errorf("%w\n%s", err, out)
}

// WaitStopped blocks until the debuggee stops, exits, or the session
// terminates, returning which of those happened. Call it after Start,
// Continue, Next, StepIn, or StepOut, all of which resume or begin
// execution without waiting for it to pause again themselves.
func (s *Session) WaitStopped(ctx context.Context) (*StoppedInfo, *int, error) {
	select {
	case ev, ok := <-s.events:
		if !ok {
			return nil, nil, fmt.Errorf("debugger connection closed")
		}
		switch ev.Kind {
		case "stopped":
			info, err := s.describeStop(ctx, ev)
			if err != nil {
				return nil, nil, err
			}
			s.mu.Lock()
			s.lastStop = info
			s.mu.Unlock()
			return info, nil, nil
		case "exited":
			code := ev.ExitCode
			s.mu.Lock()
			s.lastExit = &code
			s.mu.Unlock()
			return nil, &code, nil
		case "terminated":
			s.mu.Lock()
			s.lastTerm = true
			s.mu.Unlock()
			return nil, nil, nil
		default:
			return nil, nil, fmt.Errorf("unexpected event %q while waiting for a stop", ev.Kind)
		}
	case <-s.root.done:
		// The connection died; surface any event that raced the close.
		select {
		case ev, ok := <-s.events:
			if ok && ev.Kind == "exited" {
				code := ev.ExitCode
				return nil, &code, nil
			}
		default:
		}
		return nil, nil, fmt.Errorf("debugger connection closed")
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

func (s *Session) describeStop(ctx context.Context, ev Event) (*StoppedInfo, error) {
	info := &StoppedInfo{Reason: ev.Reason, ThreadID: ev.ThreadID, Description: ev.Description, Text: ev.Text}
	frames, err := s.StackTrace(ctx, ev.ThreadID, 1)
	if err != nil || len(frames) == 0 {
		// The location is best-effort context, not the point of the
		// stop -- report the stop itself even if the frame lookup fails.
		return info, nil
	}
	top := frames[0]
	info.FuncName = top.Name
	if top.Source != nil {
		info.File = top.Source.Path
	}
	info.Line = top.Line
	return info, nil
}

// SelectThread makes id the thread that stack, step and continue requests
// refer to.
func (s *Session) SelectThread(id int) {
	s.mu.Lock()
	s.currentThreadID = id
	s.mu.Unlock()
}

func (s *Session) currentThread() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.currentThreadID
}

func (s *Session) actionCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.opts.ActionTimeout)
}

// Capabilities returns what the adapter advertised in its initialize
// response (logpoint and conditional breakpoint support, exception
// filters, ...).
func (s *Session) Capabilities() dap.Capabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps
}

// Spec returns the launch specification the session was started with.
func (s *Session) Spec() LaunchSpec { return s.spec }

// AdapterLabel names the adapter serving the session (built-in or external).
func (s *Session) AdapterLabel() string {
	if s.adapterLabel != "" {
		return s.adapterLabel
	}
	return s.spec.Kind.AdapterName()
}

// SetBreakpoints replaces all breakpoints in file with ones at lines.
// Passing an empty lines clears every breakpoint in that file.
func (s *Session) SetBreakpoints(ctx context.Context, file string, lines []int) ([]dap.Breakpoint, error) {
	bps := make([]dap.SourceBreakpoint, 0, len(lines))
	for _, l := range lines {
		bps = append(bps, dap.SourceBreakpoint{Line: l})
	}
	return s.SetSourceBreakpoints(ctx, file, bps)
}

// SetSourceBreakpoints replaces all breakpoints in file, including
// conditions, hit conditions and logpoint messages. An empty bps clears the
// file. The set is remembered so it is replayed into child sessions.
func (s *Session) SetSourceBreakpoints(ctx context.Context, file string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	out, err := s.sendBreakpoints(ctx, s.cl(), file, bps)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if len(bps) == 0 {
		delete(s.breakpoints, file)
	} else {
		s.breakpoints[file] = append([]dap.SourceBreakpoint(nil), bps...)
	}
	s.mu.Unlock()
	return out, nil
}

// sendBreakpoints issues one setBreakpoints request. The stored set is
// updated by the callers; this is also used during replay, when the stored
// set is already correct.
func (s *Session) sendBreakpoints(ctx context.Context, cl *client, file string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	req := &dap.SetBreakpointsRequest{
		Request: dap.Request{Command: "setBreakpoints"},
		Arguments: dap.SetBreakpointsArguments{
			Source:      dap.Source{Path: file},
			Breakpoints: bps,
		},
	}
	for _, b := range bps {
		req.Arguments.Lines = append(req.Arguments.Lines, b.Line)
	}
	var resp dap.SetBreakpointsResponse
	if err := cl.send(ctx, req, &resp); err != nil {
		return nil, err
	}
	return resp.Body.Breakpoints, nil
}

// ExceptionFilters lists the exception breakpoint filters the adapter
// advertises.
func (s *Session) ExceptionFilters() []dap.ExceptionBreakpointsFilter {
	return s.Capabilities().ExceptionBreakpointFilters
}

// SetExceptionBreakpoints replaces the active exception breakpoint filters
// (ids from ExceptionFilters). An empty list disables them.
func (s *Session) SetExceptionBreakpoints(ctx context.Context, filters []string) error {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.SetExceptionBreakpointsRequest{
		Request:   dap.Request{Command: "setExceptionBreakpoints"},
		Arguments: dap.SetExceptionBreakpointsArguments{Filters: append([]string{}, filters...)},
	}
	if err := s.cl().send(ctx, req, nil); err != nil {
		return err
	}
	s.mu.Lock()
	s.exceptionSet = append([]string(nil), filters...)
	s.mu.Unlock()
	return nil
}

// Continue resumes the current thread. Call WaitStopped afterward to learn
// what happens next.
func (s *Session) Continue(ctx context.Context) error {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.ContinueRequest{
		Request:   dap.Request{Command: "continue"},
		Arguments: dap.ContinueArguments{ThreadId: s.currentThread()},
	}
	return s.cl().send(ctx, req, nil)
}

// Next steps over the current line.
func (s *Session) Next(ctx context.Context) error {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.NextRequest{
		Request:   dap.Request{Command: "next"},
		Arguments: dap.NextArguments{ThreadId: s.currentThread()},
	}
	return s.cl().send(ctx, req, nil)
}

// StepIn steps into the call on the current line.
func (s *Session) StepIn(ctx context.Context) error {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.StepInRequest{
		Request:   dap.Request{Command: "stepIn"},
		Arguments: dap.StepInArguments{ThreadId: s.currentThread()},
	}
	return s.cl().send(ctx, req, nil)
}

// StepOut runs until the current function returns.
func (s *Session) StepOut(ctx context.Context) error {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.StepOutRequest{
		Request:   dap.Request{Command: "stepOut"},
		Arguments: dap.StepOutArguments{ThreadId: s.currentThread()},
	}
	return s.cl().send(ctx, req, nil)
}

// Threads lists the debuggee's threads.
func (s *Session) Threads(ctx context.Context) ([]dap.Thread, error) {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	var resp dap.ThreadsResponse
	if err := s.cl().send(ctx, &dap.ThreadsRequest{Request: dap.Request{Command: "threads"}}, &resp); err != nil {
		return nil, err
	}
	return resp.Body.Threads, nil
}

// Pause asks the running debuggee to stop; a "stopped" event with reason
// "pause" follows, observable through WaitStopped. It is how a hung or
// looping program is inspected.
func (s *Session) Pause(ctx context.Context) error {
	threadID := s.currentThread()
	if threadID == 0 {
		threads, err := s.Threads(ctx)
		if err == nil && len(threads) > 0 {
			threadID = threads[0].Id
		}
	}
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.PauseRequest{
		Request:   dap.Request{Command: "pause"},
		Arguments: dap.PauseArguments{ThreadId: threadID},
	}
	return s.cl().send(ctx, req, nil)
}

// StackTrace returns up to levels frames (0 for "all") of threadID, or the
// currently stopped thread if threadID is 0.
func (s *Session) StackTrace(ctx context.Context, threadID, levels int) ([]dap.StackFrame, error) {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	if threadID == 0 {
		threadID = s.currentThread()
	}
	req := &dap.StackTraceRequest{
		Request:   dap.Request{Command: "stackTrace"},
		Arguments: dap.StackTraceArguments{ThreadId: threadID, Levels: levels},
	}
	var resp dap.StackTraceResponse
	if err := s.cl().send(ctx, req, &resp); err != nil {
		return nil, err
	}
	return resp.Body.StackFrames, nil
}

// Scopes returns the variable scopes (locals, arguments, ...) for a frame.
func (s *Session) Scopes(ctx context.Context, frameID int) ([]dap.Scope, error) {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.ScopesRequest{
		Request:   dap.Request{Command: "scopes"},
		Arguments: dap.ScopesArguments{FrameId: frameID},
	}
	var resp dap.ScopesResponse
	if err := s.cl().send(ctx, req, &resp); err != nil {
		return nil, err
	}
	return resp.Body.Scopes, nil
}

// Variables returns the children of a variables reference, as returned by
// Scopes or by a structured Variable's own VariablesReference.
func (s *Session) Variables(ctx context.Context, variablesReference int) ([]dap.Variable, error) {
	return s.VariablesPage(ctx, variablesReference, 0, 0)
}

// VariablesPage is Variables limited to count children from start (count 0
// means all), so a huge array or map is not pulled across the wire whole.
func (s *Session) VariablesPage(ctx context.Context, variablesReference, start, count int) ([]dap.Variable, error) {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.VariablesRequest{
		Request:   dap.Request{Command: "variables"},
		Arguments: dap.VariablesArguments{VariablesReference: variablesReference, Start: start, Count: count},
	}
	var resp dap.VariablesResponse
	if err := s.cl().send(ctx, req, &resp); err != nil {
		return nil, err
	}
	return resp.Body.Variables, nil
}

// Evaluate runs expression in the context of frameID (0 for the global/
// default context).
func (s *Session) Evaluate(ctx context.Context, expression string, frameID int) (dap.EvaluateResponseBody, error) {
	ctx, cancel := s.actionCtx(ctx)
	defer cancel()
	req := &dap.EvaluateRequest{
		Request:   dap.Request{Command: "evaluate"},
		Arguments: dap.EvaluateArguments{Expression: expression, FrameId: frameID, Context: "repl"},
	}
	var resp dap.EvaluateResponse
	if err := s.cl().send(ctx, req, &resp); err != nil {
		return dap.EvaluateResponseBody{}, err
	}
	return resp.Body, nil
}

// DrainOutput returns everything the debuggee has printed since the last
// call and clears the buffer, the same pattern bash/job_output use for
// captured process output.
func (s *Session) DrainOutput() string {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	out := s.outputBuf.String()
	s.outputBuf.Reset()
	return out
}

// PID returns the adapter process ID (0 when the session has no process of
// its own, as in tests).
func (s *Session) PID() int {
	if s.cmd != nil && s.cmd.Process != nil {
		return s.cmd.Process.Pid
	}
	return 0
}

// Close disconnects from the adapter and kills its process. A launched
// debuggee is terminated; an attached process is left running. Safe to call
// more than once.
func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	clients := append([]*client{}, s.children...)
	clients = append(clients, s.root)
	s.mu.Unlock()

	terminate := s.spec.Request != "attach"
	for _, cl := range clients {
		disconnectCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		req := &dap.DisconnectRequest{
			Request:   dap.Request{Command: "disconnect"},
			Arguments: &dap.DisconnectArguments{TerminateDebuggee: terminate},
		}
		_ = cl.send(disconnectCtx, req, nil)
		cancel()
		_ = cl.Close()
	}
	_ = s.conn.Close()
	s.eventsWG.Wait()

	if s.cmd != nil && s.cmd.Process != nil {
		select {
		case <-s.procDone:
		case <-time.After(3 * time.Second):
			_ = s.cmd.Process.Kill()
			<-s.procDone
		}
	}
}

// ExeSuffix is the extension `dlv` needs appended to its bare name to be
// found via exec.LookPath / os.Stat on this platform ("" everywhere but
// Windows). Exported so callers resolving a dlv path (config defaults,
// doctor, tests) share one answer instead of each guessing separately.
func ExeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
