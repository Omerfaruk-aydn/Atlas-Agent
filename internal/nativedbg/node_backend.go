package nativedbg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// --- minimal Chrome DevTools Protocol client ---

type cdpMessage struct {
	ID     int             `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params any             `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *cdpError       `json:"error,omitempty"`
}

type cdpInbound struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *cdpError       `json:"error"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpEvent struct {
	Method string
	Params json.RawMessage
}

type cdpClient struct {
	ws      *websocket.Conn
	mu      sync.Mutex
	seq     int
	pending map[int]chan cdpMessage
	events  chan cdpEvent
	closed  chan struct{}
	once    sync.Once
}

func newCDPClient(ws *websocket.Conn) *cdpClient {
	c := &cdpClient{
		ws: ws, pending: map[int]chan cdpMessage{},
		events: make(chan cdpEvent, 256), closed: make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *cdpClient) close() {
	c.once.Do(func() {
		close(c.closed)
		_ = c.ws.Close()
	})
}

func (c *cdpClient) failPending() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

func (c *cdpClient) readLoop() {
	defer c.close()
	defer c.failPending()
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		var msg cdpInbound
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.ID != 0 {
			c.mu.Lock()
			ch, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.mu.Unlock()
			if ok {
				ch <- cdpMessage{ID: msg.ID, Result: msg.Result, Error: msg.Error}
				close(ch)
			}
			continue
		}
		if msg.Method != "" {
			select {
			case c.events <- cdpEvent{Method: msg.Method, Params: msg.Params}:
			case <-c.closed:
				return
			}
		}
	}
}

func (c *cdpClient) call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	c.seq++
	id := c.seq
	ch := make(chan cdpMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	msg := cdpMessage{ID: id, Method: method, Params: params}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := c.ws.WriteMessage(websocket.TextMessage, data); err != nil {
		return err
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return errors.New("inspector connection closed")
		}
		if resp.Error != nil {
			return fmt.Errorf("%s: %s", method, resp.Error.Message)
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("%s: decoding result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		return errors.New("inspector connection closed")
	}
}

// --- CDP payloads ---

type cdpScriptParsed struct {
	ScriptID string `json:"scriptId"`
	URL      string `json:"url"`
}

type cdpLocation struct {
	ScriptID     string `json:"scriptId"`
	LineNumber   int    `json:"lineNumber"`
	ColumnNumber int    `json:"columnNumber"`
}

type cdpScope struct {
	Type   string          `json:"type"`
	Name   string          `json:"name"`
	Object cdpRemoteObject `json:"object"`
}

type cdpCallFrame struct {
	CallFrameID  string      `json:"callFrameId"`
	FunctionName string      `json:"functionName"`
	URL          string      `json:"url"`
	Location     cdpLocation `json:"location"`
	ScopeChain   []cdpScope  `json:"scopeChain"`
}

type cdpRemoteObject struct {
	Type                string          `json:"type"`
	Subtype             string          `json:"subtype"`
	ClassName           string          `json:"className"`
	Value               json.RawMessage `json:"value"`
	UnserializableValue string          `json:"unserializableValue"`
	Description         string          `json:"description"`
	ObjectID            string          `json:"objectId"`
}

type cdpPaused struct {
	CallFrames     []cdpCallFrame `json:"callFrames"`
	Reason         string         `json:"reason"`
	Data           string         `json:"data"`
	HitBreakpoints []string       `json:"hitBreakpoints"`
}

type cdpProperty struct {
	Name  string          `json:"name"`
	Value cdpRemoteObject `json:"value"`
}

type cdpExceptionDetails struct {
	Text      string          `json:"text"`
	Exception cdpRemoteObject `json:"exception"`
}

// --- backend ---

type nodeBP struct {
	fileID       string
	file         string
	line         int
	actualLine   int
	scriptID     string
	breakpointID string
	condition    string
	hitCondition string
	logMessage   string
	hits         int
}

type nodeFrame struct {
	id          int
	callFrameID string
	name        string
	file        string
	line        int
	column      int
	scopes      []cdpScope
}

type nodePausedState struct {
	threadID int
	reason   string
	frames   []nodeFrame
	byID     map[int]*nodeFrame
}

type nodeBackend struct {
	cfg  LaunchConfig
	opts Options

	mu        sync.Mutex
	nodePath  string
	cmd       *exec.Cmd
	outPipes  []*os.File
	cdp       *cdpClient
	client    *http.Client
	stderrBuf *nodeTailBuffer

	scripts       map[string]cdpScriptParsed // scriptID -> info
	scriptPaths   map[string]string          // scriptID -> normalized path
	fileScripts   map[string][]string        // normalized file -> script ids
	breakpoints   map[string][]*nodeBP       // file key -> bps
	bpByCDP       map[string]*nodeBP
	paused        *nodePausedState
	refs          map[int]string // variables ref -> objectId
	nextRef       int
	nextFrameID   int
	firstPause    bool
	firstPauseCh  chan struct{}
	pendingReason string // "", "step", "pause", "continue"
	lastException string
	exited        bool
	exitCh        chan struct{}
	closed        bool
	outputLimit   int
	endpointCh    chan string
}

type nodeTailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *nodeTailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 8<<10 {
		t.buf = t.buf[len(t.buf)-8<<10:]
	}
	return len(p), nil
}

func (t *nodeTailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

func newNodeBackend(cfg LaunchConfig, opts Options) (Backend, error) {
	node := opts.NodePath
	if node == "" {
		p, err := exec.LookPath("node")
		if err != nil {
			return nil, fmt.Errorf("%w: node was not found on PATH", ErrUnsupported)
		}
		node = p
	} else if st, err := os.Stat(node); err != nil || st.IsDir() {
		return nil, fmt.Errorf("%w: node_path %s is not executable", ErrUnsupported, node)
	}
	b := &nodeBackend{
		cfg: cfg, opts: opts, nodePath: node,
		client:       &http.Client{Timeout: 2 * time.Second},
		scripts:      map[string]cdpScriptParsed{},
		scriptPaths:  map[string]string{},
		fileScripts:  map[string][]string{},
		breakpoints:  map[string][]*nodeBP{},
		bpByCDP:      map[string]*nodeBP{},
		refs:         map[int]string{},
		firstPause:   true,
		firstPauseCh: make(chan struct{}),
		exitCh:       make(chan struct{}),
		nextRef:      1,
		nextFrameID:  1,
	}
	if cfg.Request == "attach" {
		return nil, fmt.Errorf("%w: attaching to a Node process by pid is not supported by the built-in backend", ErrUnsupported)
	}
	return b, nil
}

func nodeExeName(path string) string {
	exe := strings.ToLower(filepath.Base(strings.ReplaceAll(path, "\\", "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
		exe = strings.TrimSuffix(exe, ext)
	}
	return exe
}

func isPackageManagerName(name string) bool {
	switch nodeExeName(name) {
	case "npm", "npx", "yarn", "pnpm", "corepack":
		return true
	}
	return false
}

// isPackageManagerScript reports whether a paused script URL belongs to a
// package-manager CLI rather than the user's program. Package managers run
// their own Node process before spawning the actual target, so the adapter
// resumes them and attaches to the next inspector endpoint.
func isPackageManagerScript(rawURL string) bool {
	path := scriptURLToPath(rawURL)
	if path == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(filepath.FromSlash(strings.ReplaceAll(path, "\\", "/"))))
	switch base {
	case "npm-cli.js", "npx-cli.js", "npm.js", "npx.js", "yarn.js", "yarn.cjs", "pnpm.cjs", "pnpm.js":
		return true
	}
	lower := strings.ToLower(filepath.ToSlash(path))
	return strings.Contains(lower, "/node_modules/npm/bin/") || strings.Contains(lower, "/node_modules/corepack/")
}

// lookPathExecutable resolves a runtime executable name or path, preferring
// executable shims over PowerShell scripts on Windows.
func lookPathExecutable(name string) (string, error) {
	if name == "" {
		return "", errors.New("empty executable")
	}
	if strings.ContainsAny(name, `/\`) || filepath.IsAbs(name) {
		if st, err := os.Stat(name); err == nil && !st.IsDir() {
			return name, nil
		}
		return "", fmt.Errorf("executable %s does not exist", name)
	}
	if runtime.GOOS == "windows" {
		for _, ext := range []string{".cmd", ".exe", ".bat", ".com"} {
			if p, err := exec.LookPath(name + ext); err == nil {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("executable %s was not found on PATH", name)
}

func mergeNodeEnv(base []string, extra map[string]any, nodeOptions string) []string {
	norm := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	type entry struct {
		key string
		val string
	}
	idxByKey := map[string]int{}
	var entries []entry
	set := func(k, v string) {
		nk := norm(k)
		if idx, ok := idxByKey[nk]; ok {
			entries[idx].val = v
			return
		}
		idxByKey[nk] = len(entries)
		entries = append(entries, entry{key: k, val: v})
	}
	for _, e := range base {
		if idx := strings.IndexByte(e, '='); idx >= 0 {
			set(e[:idx], e[idx+1:])
		}
	}
	for k, v := range extra {
		if v != nil {
			set(k, fmt.Sprint(v))
		}
	}
	if nodeOptions != "" {
		if idx, ok := idxByKey[norm("NODE_OPTIONS")]; ok && entries[idx].val != "" {
			entries[idx].val = entries[idx].val + " " + nodeOptions
		} else {
			set("NODE_OPTIONS", nodeOptions)
		}
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.key+"="+e.val)
	}
	return out
}

func (b *nodeBackend) Capabilities() Capabilities {
	return Capabilities{
		ConfigurationDone: true,
		Conditional:       true,
		HitConditional:    true,
		LogPoints:         true,
		ExceptionFilters: []ExceptionFilter{
			{Filter: "uncaught", Label: "Uncaught exceptions", Default: true},
			{Filter: "all", Label: "Caught exceptions"},
		},
	}
}

func (b *nodeBackend) Launch(ctx context.Context, cfg LaunchConfig, sink Sink) error {
	b.cfg = cfg
	program := argString(cfg.Arguments, "program")
	runtimeExe := argString(cfg.Arguments, "runtimeExecutable")
	runtimeArgs := argStrings(cfg.Arguments, "runtimeArgs")
	args := argStrings(cfg.Arguments, "args")
	extraEnv, _ := cfg.Arguments["env"].(map[string]any)
	dir := cfg.Dir
	if dir == "" {
		if program != "" {
			dir = filepath.Dir(program)
		} else {
			dir = "."
		}
	}
	if program != "" && !filepath.IsAbs(program) {
		program = filepath.Join(dir, program)
	}
	if runtimeExe == "" || nodeExeName(runtimeExe) == "node" {
		if program != "" {
			return b.launchDirectNode(ctx, sink, program, runtimeArgs, args, dir, extraEnv)
		}
		if runtimeExe == "" {
			return errors.New("node launch needs a program")
		}
	}
	return b.launchViaLauncher(ctx, sink, runtimeExe, runtimeArgs, args, dir, extraEnv)
}

func (b *nodeBackend) launchDirectNode(ctx context.Context, sink Sink, program string, runtimeArgs, args []string, dir string, extraEnv map[string]any) error {
	if st, err := os.Stat(program); err != nil || st.IsDir() {
		return fmt.Errorf("script %s does not exist", program)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("reserving inspector port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	nodeArgs := []string{fmt.Sprintf("--inspect-brk=127.0.0.1:%d", port)}
	nodeArgs = append(nodeArgs, runtimeArgs...)
	nodeArgs = append(nodeArgs, program)
	nodeArgs = append(nodeArgs, args...)
	cmd := exec.Command(b.nodePath, nodeArgs...)
	cmd.Dir = dir
	cmd.Env = mergeNodeEnv(os.Environ(), extraEnv, "")
	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return err
	}
	cmd.Stdout = outW
	cmd.Stderr = errW
	tail := &nodeTailBuffer{}
	b.stderrBuf = tail
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		return fmt.Errorf("starting node: %w", err)
	}
	_ = outW.Close()
	_ = errW.Close()
	b.cmd = cmd
	b.outPipes = []*os.File{outR, errR}
	go b.pumpOutput(outR, sink, "stdout", nil)
	go b.pumpOutput(errR, sink, "stderr", tail)
	go func() {
		_ = cmd.Wait()
		code := 0
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		b.mu.Lock()
		b.exited = true
		b.mu.Unlock()
		close(b.exitCh)
		sink.Exited(code)
		sink.Terminated()
	}()

	wsURL, err := b.discoverInspector(ctx, port)
	if err != nil {
		_ = cmd.Process.Kill()
		if tail := tail.String(); tail != "" {
			return fmt.Errorf("%w\n%s", err, tail)
		}
		return err
	}
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	ws, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		_ = cmd.Process.Kill()
		return fmt.Errorf("connecting to node inspector: %w", err)
	}
	cdp := newCDPClient(ws)
	b.cdp = cdp
	go b.pumpEvents(sink)
	callCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := cdp.call(callCtx, "Debugger.enable", map[string]any{}, nil); err != nil {
		return err
	}
	_ = cdp.call(callCtx, "Runtime.enable", map[string]any{}, nil)
	if err := cdp.call(callCtx, "Runtime.runIfWaitingForDebugger", map[string]any{}, nil); err != nil {
		return err
	}
	select {
	case <-b.firstPauseCh:
		return nil
	case <-b.exitCh:
		return fmt.Errorf("node exited before stopping at the first line%s", tailSuffix(tail.String()))
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return fmt.Errorf("timed out waiting for node to stop at entry: %w", ctx.Err())
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		return errors.New("timed out waiting for node to stop at entry")
	}
}

// launchViaLauncher runs package managers (npm/npx/yarn/pnpm), test runners
// (jest/vitest/mocha) and other Node-based commands with the inspector
// enabled through NODE_OPTIONS. Every Node process in the command tree prints
// its inspector WebSocket URL on stderr; package-manager CLI processes are
// resumed automatically until the actual target program is reached.
func (b *nodeBackend) launchViaLauncher(ctx context.Context, sink Sink, runtimeExe string, runtimeArgs, args []string, dir string, extraEnv map[string]any) error {
	exe := b.nodePath
	if runtimeExe != "" {
		resolved, err := lookPathExecutable(runtimeExe)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
		exe = resolved
	}
	cmdArgs := append([]string{}, runtimeArgs...)
	if runtimeExe == "" {
		cmdArgs = append(cmdArgs, args...)
	} else if len(args) > 0 && !isPackageManagerName(runtimeExe) {
		cmdArgs = append(cmdArgs, args...)
	} else if len(args) > 0 {
		cmdArgs = append(cmdArgs, args...)
	}
	cmd := exec.Command(exe, cmdArgs...)
	cmd.Dir = dir
	cmd.Env = mergeNodeEnv(os.Environ(), extraEnv, "--inspect-brk=127.0.0.1:0")
	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return err
	}
	cmd.Stdout = outW
	cmd.Stderr = errW
	tail := &nodeTailBuffer{}
	b.stderrBuf = tail
	endpoints := make(chan string, 32)
	b.endpointCh = endpoints
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		return fmt.Errorf("starting %s: %w", exe, err)
	}
	_ = outW.Close()
	_ = errW.Close()
	b.cmd = cmd
	b.outPipes = []*os.File{outR, errR}
	go b.pumpOutput(outR, sink, "stdout", nil)
	go b.pumpOutputParsing(errR, sink, "stderr", tail, endpoints)
	go func() {
		_ = cmd.Wait()
		code := 0
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		b.mu.Lock()
		b.exited = true
		b.mu.Unlock()
		close(b.exitCh)
		sink.Exited(code)
		sink.Terminated()
	}()

	pm := runtimeExe == "" || isPackageManagerName(runtimeExe)
	deadline := time.Now().Add(25 * time.Second)
	for {
		select {
		case wsURL := <-endpoints:
			cdp, paused, wsErr := b.probeEndpoint(ctx, wsURL)
			if wsErr != nil {
				continue
			}
			url := ""
			if len(paused.CallFrames) > 0 {
				cf := paused.CallFrames[0]
				url = cf.URL
				if url == "" && cf.Location.ScriptID != "" {
					b.mu.Lock()
					if sp, ok := b.scripts[cf.Location.ScriptID]; ok {
						url = sp.URL
					}
					if url == "" {
						url = b.scriptPaths[cf.Location.ScriptID]
					}
					b.mu.Unlock()
				}
			}
			if debugLog {
				fmt.Fprintf(os.Stderr, "[node] endpoint url=%q pm=%v pkg=%v\n", url, pm, isPackageManagerScript(url))
			}
			if pm && isPackageManagerScript(url) {
				// Resume the package-manager CLI and wait for the child
				// process that actually runs the user's script.
				callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = cdp.call(callCtx, "Debugger.resume", map[string]any{}, nil)
				cancel()
				cdp.close()
				continue
			}
			b.cdp = cdp
			go b.pumpEvents(sink)
			b.onPaused(paused, sink)
			go b.autoResumeExtraEndpoints(endpoints)
			select {
			case <-b.firstPauseCh:
				return nil
			case <-b.exitCh:
				return fmt.Errorf("node exited before stopping at the first line%s", tailSuffix(tail.String()))
			case <-ctx.Done():
				_ = cmd.Process.Kill()
				return fmt.Errorf("timed out waiting for node to stop at entry: %w", ctx.Err())
			}
		case <-b.exitCh:
			return fmt.Errorf("node command exited before an inspector endpoint appeared%s", tailSuffix(tail.String()))
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return fmt.Errorf("timed out waiting for a Node inspector endpoint: %w", ctx.Err())
		case <-time.After(time.Until(deadline)):
			_ = cmd.Process.Kill()
			return fmt.Errorf("timed out waiting for a Node inspector endpoint%s", tailSuffix(tail.String()))
		}
	}
}

// probeEndpoint connects to one Node inspector endpoint, enables debugging
// and resumes it from the --inspect-brk wait state, returning the first pause
// (with the script that is about to run) or releasing the connection.
func (b *nodeBackend) probeEndpoint(ctx context.Context, wsURL string) (*cdpClient, cdpPaused, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	ws, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		return nil, cdpPaused{}, fmt.Errorf("connecting to node inspector: %w", err)
	}
	cdp := newCDPClient(ws)
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := cdp.call(callCtx, "Debugger.enable", map[string]any{}, nil); err != nil {
		cdp.close()
		return nil, cdpPaused{}, err
	}
	_ = cdp.call(callCtx, "Runtime.enable", map[string]any{}, nil)
	if err := cdp.call(callCtx, "Runtime.runIfWaitingForDebugger", map[string]any{}, nil); err != nil {
		cdp.close()
		return nil, cdpPaused{}, err
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev := <-cdp.events:
			switch ev.Method {
			case "Debugger.scriptParsed":
				var sp cdpScriptParsed
				if json.Unmarshal(ev.Params, &sp) == nil && sp.ScriptID != "" {
					b.onScriptParsed(sp)
				}
			case "Debugger.paused":
				var p cdpPaused
				if json.Unmarshal(ev.Params, &p) == nil {
					return cdp, p, nil
				}
			}
		case <-cdp.closed:
			return nil, cdpPaused{}, errors.New("node inspector closed before pausing")
		case <-timer.C:
			// A process that does not pause at entry can still be debugged;
			// treat it as the target with an empty initial pause.
			_ = cdp.call(callCtx, "Debugger.pause", map[string]any{}, nil)
			select {
			case ev := <-cdp.events:
				if ev.Method == "Debugger.paused" {
					var p cdpPaused
					if json.Unmarshal(ev.Params, &p) == nil {
						return cdp, p, nil
					}
				}
			case <-time.After(time.Second):
			}
			return cdp, cdpPaused{}, nil
		case <-ctx.Done():
			cdp.close()
			return nil, cdpPaused{}, ctx.Err()
		}
	}
}

// autoResumeExtraEndpoints prevents worker or helper Node processes that
// inherit NODE_OPTIONS=--inspect-brk from hanging while waiting for a
// debugger; only the main target session is attached for DAP requests.
func (b *nodeBackend) autoResumeExtraEndpoints(endpoints chan string) {
	for wsURL := range endpoints {
		go resumeInspectorEndpoint(wsURL)
	}
}

func resumeInspectorEndpoint(wsURL string) {
	dialer := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	ws, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		return
	}
	cdp := newCDPClient(ws)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = cdp.call(ctx, "Debugger.enable", map[string]any{}, nil)
	_ = cdp.call(ctx, "Runtime.enable", map[string]any{}, nil)
	_ = cdp.call(ctx, "Runtime.runIfWaitingForDebugger", map[string]any{}, nil)
	timer := time.NewTimer(400 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case ev := <-cdp.events:
			if ev.Method == "Debugger.paused" {
				callCtx, c := context.WithTimeout(context.Background(), time.Second)
				_ = cdp.call(callCtx, "Debugger.resume", map[string]any{}, nil)
				c()
				cdp.close()
				return
			}
		case <-timer.C:
			cdp.close()
			return
		case <-cdp.closed:
			return
		}
	}
}

func tailSuffix(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return ": " + s
}

func (b *nodeBackend) discoverInspector(ctx context.Context, port int) (string, error) {
	deadline := time.Now().Add(15 * time.Second)
	url := fmt.Sprintf("http://127.0.0.1:%d/json/list", port)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-b.exitCh:
			return "", errors.New("node exited before the inspector started listening")
		default:
		}
		reqCtx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
		resp, err := b.client.Do(req)
		if err == nil {
			var list []struct {
				WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&list)
			resp.Body.Close()
			cancel()
			if len(list) > 0 && list[0].WebSocketDebuggerURL != "" {
				return list[0].WebSocketDebuggerURL, nil
			}
		} else {
			cancel()
		}
		time.Sleep(80 * time.Millisecond)
	}
	return "", errors.New("timed out waiting for node inspector endpoint")
}

func (b *nodeBackend) pumpOutput(f *os.File, sink Sink, category string, tail *nodeTailBuffer) {
	buf := make([]byte, 4096)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			chunk := string(buf[:n])
			if tail != nil {
				_, _ = tail.Write(buf[:n])
			}
			sink.Output(chunk, category)
		}
		if err != nil {
			return
		}
	}
}

// pumpOutputParsing forwards output and scans stderr for Node inspector
// WebSocket URLs printed by every Node process that inherits NODE_OPTIONS.
func (b *nodeBackend) pumpOutputParsing(f *os.File, sink Sink, category string, tail *nodeTailBuffer, endpoints chan<- string) {
	buf := make([]byte, 4096)
	var pending string
	for {
		n, err := f.Read(buf)
		if n > 0 {
			chunk := string(buf[:n])
			if tail != nil {
				_, _ = tail.Write(buf[:n])
			}
			sink.Output(chunk, category)
			pending += chunk
			for {
				idx := strings.IndexByte(pending, '\n')
				if idx < 0 {
					break
				}
				line := pending[:idx]
				pending = pending[idx+1:]
				if ws := extractInspectorURL(line); ws != "" {
					select {
					case endpoints <- ws:
					default:
					}
				}
			}
			if len(pending) > 4096 {
				pending = pending[len(pending)-4096:]
			}
		}
		if err != nil {
			if ws := extractInspectorURL(pending); ws != "" {
				select {
				case endpoints <- ws:
				default:
				}
			}
			return
		}
	}
}

func extractInspectorURL(line string) string {
	const prefix = "Debugger listening on "
	idx := strings.Index(line, prefix)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(line[idx+len(prefix):])
	if !strings.HasPrefix(rest, "ws://") {
		return ""
	}
	if sp := strings.IndexAny(rest, " \t\r"); sp >= 0 {
		rest = rest[:sp]
	}
	if rest == "" {
		return ""
	}
	return rest
}

func (b *nodeBackend) pumpEvents(sink Sink) {
	for {
		select {
		case ev := <-b.cdp.events:
			if debugLog {
				fmt.Fprintf(os.Stderr, "[dbg] cdp event %s %s\n", ev.Method, truncateDebug(string(ev.Params)))
			}
			switch ev.Method {
			case "Debugger.scriptParsed":
				var p cdpScriptParsed
				if json.Unmarshal(ev.Params, &p) == nil && p.ScriptID != "" {
					b.onScriptParsed(p)
				}
			case "Debugger.paused":
				var p cdpPaused
				if json.Unmarshal(ev.Params, &p) == nil {
					b.onPaused(p, sink)
				}
			case "Debugger.resumed":
				// State is cleared by the command that caused the resume;
				// no action needed here.
			case "Runtime.executionContextDestroyed", "NodeRuntime.waitingForDisconnect":
				// Node keeps an inspected process alive after its main script
				// finishes until the debugger disconnects. Closing the
				// inspector connection lets the process exit normally.
				if b.cdp != nil {
					go b.cdp.close()
				}
			case "Runtime.exceptionThrown":
				var d struct {
					ExceptionDetails cdpExceptionDetails `json:"exceptionDetails"`
				}
				if json.Unmarshal(ev.Params, &d) == nil {
					b.mu.Lock()
					b.lastException = formatException(d.ExceptionDetails)
					b.mu.Unlock()
				}
			}
		case <-b.cdp.closed:
			return
		}
	}
}

func truncateDebug(s string) string {
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

func formatException(d cdpExceptionDetails) string {
	if d.Exception.Description != "" {
		return d.Exception.Description
	}
	if d.Text != "" {
		return d.Text
	}
	return "exception"
}

func nodePathKey(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func scriptURLToPath(raw string) string {
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "file://") {
		u, err := url.Parse(raw)
		if err == nil {
			p := u.Path
			if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
			if unescaped, err := url.PathUnescape(p); err == nil {
				p = unescaped
			}
			return filepath.FromSlash(p)
		}
	}
	if strings.HasPrefix(raw, "/") || (len(raw) > 2 && raw[1] == ':') {
		return filepath.FromSlash(raw)
	}
	return raw
}

func (b *nodeBackend) onScriptParsed(p cdpScriptParsed) {
	if p.URL == "" || strings.HasPrefix(p.URL, "node:") {
		return
	}
	file := scriptURLToPath(p.URL)
	if file == "" {
		return
	}
	key := nodePathKey(file)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.scripts[p.ScriptID] = p
	b.scriptPaths[p.ScriptID] = key
	found := false
	for _, id := range b.fileScripts[key] {
		if id == p.ScriptID {
			found = true
			break
		}
	}
	if !found {
		b.fileScripts[key] = append(b.fileScripts[key], p.ScriptID)
	}
	// Install breakpoints that were requested before this script loaded.
	if debugLog {
		fmt.Fprintf(os.Stderr, "[node] scriptParsed key=%q pendingBPs=%d allKeys=%d\n", key, len(b.breakpoints[key]), len(b.breakpoints))
	}
	for _, bp := range b.breakpoints[key] {
		if bp.breakpointID != "" || bp.scriptID != "" {
			continue
		}
		b.setCDPBreakpointLocked(p.ScriptID, bp)
		if debugLog {
			fmt.Fprintf(os.Stderr, "[node] deferred bp line=%d id=%q\n", bp.line, bp.breakpointID)
		}
	}
}

func (b *nodeBackend) setCDPBreakpointLocked(scriptID string, bp *nodeBP) {
	if b.cdp == nil {
		return
	}
	params := map[string]any{
		"location": map[string]any{
			"scriptId": scriptID, "lineNumber": func() int {
				if bp.line > 1 {
					return bp.line - 1
				}
				return 0
			}(), "columnNumber": 0,
		},
	}
	var res struct {
		BreakpointID   string      `json:"breakpointId"`
		ActualLocation cdpLocation `json:"actualLocation"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.cdp.call(ctx, "Debugger.setBreakpoint", params, &res); err != nil {
		return
	}
	bp.scriptID = scriptID
	bp.breakpointID = res.BreakpointID
	if res.ActualLocation.LineNumber >= 0 {
		bp.actualLine = res.ActualLocation.LineNumber + 1
	}
	b.bpByCDP[res.BreakpointID] = bp
}

func fileURLForPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	slash := filepath.ToSlash(filepath.Clean(path))
	if strings.HasPrefix(slash, "/") {
		return "file://" + slash
	}
	return "file:///" + slash
}

// setCDPBreakpointByURLLocked registers a pending breakpoint for a script
// that has not loaded yet. V8 resolves it synchronously when the script is
// parsed, avoiding the race with code that executes immediately on load.
func (b *nodeBackend) setCDPBreakpointByURLLocked(bp *nodeBP) error {
	if b.cdp == nil {
		return errors.New("node inspector is not connected")
	}
	lineNumber := 0
	if bp.line > 1 {
		lineNumber = bp.line - 1
	}
	params := map[string]any{
		"lineNumber": lineNumber,
		"url":        fileURLForPath(bp.file),
	}
	var res struct {
		BreakpointID string        `json:"breakpointId"`
		Locations    []cdpLocation `json:"locations"`
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.cdp.call(callCtx, "Debugger.setBreakpointByUrl", params, &res); err != nil {
		return err
	}
	if res.BreakpointID == "" {
		return errors.New("inspector returned no breakpoint id")
	}
	bp.breakpointID = res.BreakpointID
	if len(res.Locations) > 0 && res.Locations[0].LineNumber >= 0 {
		bp.actualLine = res.Locations[0].LineNumber + 1
	}
	b.bpByCDP[res.BreakpointID] = bp
	return nil
}

func (b *nodeBackend) SetBreakpoints(ctx context.Context, file string, specs []SourceBreakpoint) ([]BreakpointResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cdp == nil {
		return nil, errors.New("node inspector is not connected")
	}
	key := nodePathKey(file)
	for _, old := range b.breakpoints[key] {
		if old.breakpointID != "" {
			callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = b.cdp.call(callCtx, "Debugger.removeBreakpoint", map[string]any{"breakpointId": old.breakpointID}, nil)
			cancel()
			delete(b.bpByCDP, old.breakpointID)
		}
	}
	delete(b.breakpoints, key)
	var list []*nodeBP
	results := make([]BreakpointResult, 0, len(specs))
	scripts := b.fileScripts[key]
	for _, spec := range specs {
		if spec.Line <= 0 {
			results = append(results, BreakpointResult{Verified: false, Line: spec.Line, Message: "line must be positive"})
			continue
		}
		bp := &nodeBP{
			fileID: key, file: file, line: spec.Line, actualLine: spec.Line,
			condition: spec.Condition, hitCondition: spec.HitCondition, logMessage: spec.LogMessage,
		}
		if len(scripts) > 0 {
			bp.scriptID = scripts[len(scripts)-1]
			b.setCDPBreakpointLocked(bp.scriptID, bp)
			if bp.breakpointID == "" {
				results = append(results, BreakpointResult{
					Verified: false, Line: spec.Line,
					Message: fmt.Sprintf("could not set breakpoint at %s:%d", filepath.Base(file), spec.Line),
				})
				continue
			}
		} else {
			if err := b.setCDPBreakpointByURLLocked(bp); err != nil {
				results = append(results, BreakpointResult{
					Verified: false, Line: spec.Line,
					Message: fmt.Sprintf("could not set breakpoint at %s:%d: %v", filepath.Base(file), spec.Line, err),
				})
				continue
			}
		}
		list = append(list, bp)
		results = append(results, BreakpointResult{Verified: true, Line: bp.actualLine})
	}
	b.breakpoints[key] = list
	return results, nil
}

func (b *nodeBackend) SetExceptionBreakpoints(ctx context.Context, filters []string) error {
	state := "none"
	for _, f := range filters {
		switch strings.ToLower(f) {
		case "all", "caught":
			state = "all"
		case "uncaught":
			if state != "all" {
				state = "uncaught"
			}
		}
	}
	if b.cdp != nil {
		callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = b.cdp.call(callCtx, "Debugger.setPauseOnExceptions", map[string]any{"state": state}, nil)
	}
	return nil
}

func (b *nodeBackend) ConfigurationDone(ctx context.Context) error { return nil }

func (b *nodeBackend) Continue(ctx context.Context, threadID int) error {
	return b.resume(ctx, "continue")
}

func (b *nodeBackend) Next(ctx context.Context, threadID int) error {
	return b.step(ctx, "stepOver", "step")
}

func (b *nodeBackend) StepIn(ctx context.Context, threadID int) error {
	return b.step(ctx, "stepInto", "step")
}

func (b *nodeBackend) StepOut(ctx context.Context, threadID int) error {
	return b.step(ctx, "stepOut", "step")
}

func (b *nodeBackend) step(ctx context.Context, method, reason string) error {
	b.mu.Lock()
	b.pendingReason = reason
	b.paused = nil
	b.mu.Unlock()
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return b.cdp.call(callCtx, "Debugger."+method, map[string]any{}, nil)
}

func (b *nodeBackend) resume(ctx context.Context, reason string) error {
	b.mu.Lock()
	b.pendingReason = reason
	b.paused = nil
	b.mu.Unlock()
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return b.cdp.call(callCtx, "Debugger.resume", map[string]any{}, nil)
}

func (b *nodeBackend) Pause(ctx context.Context, threadID int) error {
	b.mu.Lock()
	b.pendingReason = "pause"
	b.mu.Unlock()
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return b.cdp.call(callCtx, "Debugger.pause", map[string]any{}, nil)
}

func (b *nodeBackend) onPaused(p cdpPaused, sink Sink) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused != nil {
		// A pending pause event while already stopped; ignore duplicates.
	}
	first := b.firstPause
	if first {
		b.firstPause = false
	}
	pending := b.pendingReason
	b.pendingReason = ""

	// Build frame snapshot.
	st := &nodePausedState{threadID: 1, byID: map[int]*nodeFrame{}}
	for _, cf := range p.CallFrames {
		file := b.scriptPaths[cf.Location.ScriptID]
		if file == "" && cf.URL != "" {
			file = scriptURLToPath(cf.URL)
		}
		name := cf.FunctionName
		if name == "" {
			name = "(anonymous)"
		}
		fr := &nodeFrame{
			id: b.nextFrameID, callFrameID: cf.CallFrameID, name: name,
			file: file, line: cf.Location.LineNumber + 1, column: cf.Location.ColumnNumber + 1,
			scopes: append([]cdpScope(nil), cf.ScopeChain...),
		}
		b.nextFrameID++
		st.frames = append(st.frames, *fr)
		st.byID[fr.id] = &st.frames[len(st.frames)-1]
	}
	b.refs = map[int]string{}

	if first {
		st.reason = "entry"
		b.paused = st
		sink.Stopped("entry", 1, "Paused on entry", "The program stopped at its first line.")
		close(b.firstPauseCh)
		return
	}

	// Exception breaks.
	if p.Reason == "exception" || p.Reason == "promiseRejection" || p.Reason == "assert" {
		desc := b.lastException
		if desc == "" {
			desc = p.Reason
		}
		st.reason = "exception"
		b.paused = st
		sink.Stopped("exception", 1, desc, desc)
		return
	}

	// Breakpoints: handle conditions, hit counts and logpoints client-side.
	if len(p.HitBreakpoints) > 0 {
		var stopBP *nodeBP
		for _, id := range p.HitBreakpoints {
			bp := b.bpByCDP[id]
			if bp == nil {
				continue
			}
			bp.hits++
			if !matchHitCondition(bp.hitCondition, bp.hits) {
				continue
			}
			if strings.TrimSpace(bp.condition) != "" {
				ok, err := b.evalConditionLocked(id, p, bp.condition)
				if err == nil && !ok {
					continue
				}
			}
			if strings.TrimSpace(bp.logMessage) != "" {
				msg := renderLogMessage(bp.logMessage, func(expr string) (string, error) {
					return b.evalForLogLocked(p, expr)
				})
				sink.Output(msg+"\n", "stdout")
				continue
			}
			if stopBP == nil {
				stopBP = bp
			}
		}
		if stopBP != nil {
			st.reason = "breakpoint"
			b.paused = st
			desc := fmt.Sprintf("Breakpoint hit at %s:%d", filepath.Base(stopBP.file), stopBP.actualLine)
			sink.Stopped("breakpoint", 1, desc, "")
			return
		}
		// All hit breakpoints were logpoints/false conditions: keep running.
		if b.cdp != nil {
			callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			b.pendingReason = "continue"
			_ = b.cdp.call(callCtx, "Debugger.resume", map[string]any{}, nil)
			cancel()
		}
		return
	}

	// Step / pause stops.
	reason := "pause"
	switch pending {
	case "step":
		reason = "step"
	case "pause":
		reason = "pause"
	case "continue":
		if p.Reason == "other" {
			reason = "pause"
		} else {
			reason = "pause"
		}
	}
	st.reason = reason
	b.paused = st
	desc := "Paused"
	if reason == "step" {
		desc = "Step completed."
	}
	sink.Stopped(reason, 1, desc, "")
}

func (b *nodeBackend) evalConditionLocked(id string, p cdpPaused, cond string) (bool, error) {
	if len(p.CallFrames) == 0 || b.cdp == nil {
		return true, errors.New("no call frame")
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var res struct {
		Result           cdpRemoteObject      `json:"result"`
		ExceptionDetails *cdpExceptionDetails `json:"exceptionDetails"`
	}
	err := b.cdp.call(callCtx, "Debugger.evaluateOnCallFrame", map[string]any{
		"callFrameId":   p.CallFrames[0].CallFrameID,
		"expression":    "Boolean((" + cond + "))",
		"returnByValue": true,
		"silent":        true,
	}, &res)
	if err != nil {
		return true, err
	}
	if res.ExceptionDetails != nil {
		return true, errors.New(formatException(*res.ExceptionDetails))
	}
	var val bool
	if res.Result.Type == "boolean" {
		_ = json.Unmarshal(res.Result.Value, &val)
	}
	return val, nil
}

func (b *nodeBackend) evalForLogLocked(p cdpPaused, expr string) (string, error) {
	if len(p.CallFrames) == 0 || b.cdp == nil {
		return "", errors.New("no call frame")
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var res struct {
		Result           cdpRemoteObject      `json:"result"`
		ExceptionDetails *cdpExceptionDetails `json:"exceptionDetails"`
	}
	if err := b.cdp.call(callCtx, "Debugger.evaluateOnCallFrame", map[string]any{
		"callFrameId":     p.CallFrames[0].CallFrameID,
		"expression":      expr,
		"generatePreview": true,
	}, &res); err != nil {
		return "", err
	}
	if res.ExceptionDetails != nil {
		return "", errors.New(formatException(*res.ExceptionDetails))
	}
	disp, _ := b.formatRemoteObjectLocked(res.Result)
	return disp, nil
}

func (b *nodeBackend) formatRemoteObjectLocked(o cdpRemoteObject) (string, int) {
	ref := 0
	if o.ObjectID != "" {
		ref = b.nextRef
		b.nextRef++
		b.refs[ref] = o.ObjectID
	}
	if o.UnserializableValue != "" {
		return o.UnserializableValue, 0
	}
	switch o.Type {
	case "undefined":
		return "undefined", 0
	case "string":
		var s string
		if json.Unmarshal(o.Value, &s) == nil {
			return s, ref
		}
	case "number", "boolean":
		if len(o.Value) > 0 {
			return strings.TrimSpace(string(o.Value)), ref
		}
	case "object":
		if string(o.Value) == "null" {
			return "null", 0
		}
		if o.Subtype == "null" || o.Subtype == "error" || o.Subtype == "array" || o.Subtype == "object" || o.Subtype == "promise" {
			if o.Description != "" {
				return o.Description, ref
			}
			return "null", 0
		}
		if o.Subtype == "regexp" || o.Subtype == "date" {
			if o.Description != "" {
				return o.Description, ref
			}
		}
	case "function", "symbol", "bigint":
		if o.Description != "" {
			return o.Description, 0
		}
	}
	if o.Description != "" {
		return o.Description, ref
	}
	return o.Type, ref
}

func (b *nodeBackend) Threads(ctx context.Context) ([]ThreadInfo, error) {
	return []ThreadInfo{{ID: 1, Name: "main"}}, nil
}

func (b *nodeBackend) StackTrace(ctx context.Context, threadID, start, levels int) ([]FrameInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused == nil {
		return nil, errors.New("the program is not stopped")
	}
	if start < 0 {
		start = 0
	}
	if start >= len(b.paused.frames) {
		return []FrameInfo{}, nil
	}
	end := len(b.paused.frames)
	if levels > 0 && start+levels < end {
		end = start + levels
	}
	out := make([]FrameInfo, 0, end-start)
	for _, f := range b.paused.frames[start:end] {
		out = append(out, FrameInfo{ID: f.id, Name: f.name, File: f.file, Line: f.line, Column: f.column})
	}
	return out, nil
}

func (b *nodeBackend) Scopes(ctx context.Context, frameID int) ([]ScopeInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused == nil {
		return nil, errors.New("the program is not stopped")
	}
	frame := b.findFrameLocked(frameID)
	if frame == nil {
		return nil, fmt.Errorf("unknown frame id %d", frameID)
	}
	var out []ScopeInfo
	for _, sc := range frame.scopes {
		name := scopeDisplayName(sc.Type, sc.Name)
		ref := 0
		if sc.Object.ObjectID != "" {
			ref = b.nextRef
			b.nextRef++
			b.refs[ref] = sc.Object.ObjectID
		}
		out = append(out, ScopeInfo{Name: name, VariablesReference: ref})
	}
	return out, nil
}

func scopeDisplayName(typ, name string) string {
	switch typ {
	case "local":
		return "Local"
	case "closure":
		return "Closure"
	case "block":
		return "Block"
	case "script":
		return "Script"
	case "module":
		return "Module"
	case "catch":
		return "Catch"
	case "with":
		return "With"
	case "global":
		return "Global"
	}
	if name != "" {
		return name
	}
	return "Scope"
}

func (b *nodeBackend) findFrameLocked(frameID int) *nodeFrame {
	if b.paused == nil {
		return nil
	}
	if f, ok := b.paused.byID[frameID]; ok {
		return f
	}
	return nil
}

func (b *nodeBackend) Variables(ctx context.Context, ref, start, count int) ([]VariableInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	objID, ok := b.refs[ref]
	if !ok || b.cdp == nil {
		return []VariableInfo{}, nil
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var res struct {
		Result []cdpProperty `json:"result"`
	}
	if err := b.cdp.call(callCtx, "Runtime.getProperties", map[string]any{
		"objectId": objID, "ownProperties": true, "generatePreview": true,
	}, &res); err != nil {
		return nil, err
	}
	props := make([]cdpProperty, 0, len(res.Result))
	for _, p := range res.Result {
		if p.Value.Type == "" && p.Value.ObjectID == "" && p.Value.Description == "" {
			continue
		}
		props = append(props, p)
	}
	sort.SliceStable(props, func(i, j int) bool {
		// Keep declaration order for named properties but sort numeric keys.
		ni, nj := props[i].Name, props[j].Name
		if isNumericKey(ni) && isNumericKey(nj) {
			return len(ni) < len(nj) || (len(ni) == len(nj) && ni < nj)
		}
		return i < j
	})
	if start < 0 {
		start = 0
	}
	if start >= len(props) {
		return []VariableInfo{}, nil
	}
	end := len(props)
	if count > 0 && start+count < end {
		end = start + count
	}
	out := make([]VariableInfo, 0, end-start)
	for _, p := range props[start:end] {
		disp, childRef := b.formatRemoteObjectLocked(p.Value)
		typ := p.Value.Type
		if p.Value.ClassName != "" {
			typ = p.Value.ClassName
		}
		out = append(out, VariableInfo{Name: p.Name, Value: disp, Type: typ, VariablesReference: childRef})
	}
	return out, nil
}

func isNumericKey(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (b *nodeBackend) Evaluate(ctx context.Context, expr string, frameID int) (EvalInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused == nil {
		return EvalInfo{}, errors.New("the program is not stopped")
	}
	if b.cdp == nil {
		return EvalInfo{}, errors.New("node inspector is not connected")
	}
	frame := b.findFrameLocked(frameID)
	if frame == nil {
		if len(b.paused.frames) == 0 {
			return EvalInfo{}, errors.New("no frame available")
		}
		frame = &b.paused.frames[0]
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var res struct {
		Result           cdpRemoteObject      `json:"result"`
		ExceptionDetails *cdpExceptionDetails `json:"exceptionDetails"`
	}
	if err := b.cdp.call(callCtx, "Debugger.evaluateOnCallFrame", map[string]any{
		"callFrameId": frame.callFrameID, "expression": expr,
		"generatePreview": true,
	}, &res); err != nil {
		return EvalInfo{}, err
	}
	if res.ExceptionDetails != nil {
		return EvalInfo{}, errors.New(formatException(*res.ExceptionDetails))
	}
	disp, ref := b.formatRemoteObjectLocked(res.Result)
	return EvalInfo{Result: disp, Type: res.Result.Type, VariablesReference: ref}, nil
}

func (b *nodeBackend) Disconnect(ctx context.Context, terminate bool) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	cdp := b.cdp
	cmd := b.cmd
	pipes := b.outPipes
	b.mu.Unlock()
	if cdp != nil {
		callCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if terminate {
			_ = cdp.call(callCtx, "Debugger.resume", map[string]any{}, nil)
		}
		_ = cdp.call(callCtx, "Debugger.disable", map[string]any{}, nil)
		cancel()
		cdp.close()
	}
	if terminate && cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	for _, p := range pipes {
		_ = p.Close()
	}
	select {
	case <-b.exitCh:
	case <-time.After(2 * time.Second):
	}
	return nil
}
