package nativedbg

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type agentConn struct {
	conn    net.Conn
	mu      sync.Mutex
	seq     int
	pending map[int]chan agentResponse
	events  chan agentEvent
	closed  chan struct{}
	once    sync.Once
}

type agentResponse struct {
	OK     bool
	Error  string
	Result json.RawMessage
}

type agentThread struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type agentEvent struct {
	Event       string
	Reason      string
	Thread      int
	Text        string
	Category    string
	Description string
	Pid         int
	Child       bool
	Threads     []agentThread
}

type agentMessage struct {
	ID          *int            `json:"id"`
	OK          bool            `json:"ok"`
	Error       string          `json:"error"`
	Result      json.RawMessage `json:"result"`
	Event       string          `json:"event"`
	Reason      string          `json:"reason"`
	Thread      int             `json:"thread"`
	Text        string          `json:"text"`
	Category    string          `json:"category"`
	Description string          `json:"description"`
	Pid         int             `json:"pid"`
	Child       bool            `json:"child"`
	Threads     []agentThread   `json:"threads"`
}

func newAgentConn(conn net.Conn) *agentConn {
	a := &agentConn{
		conn: conn, pending: map[int]chan agentResponse{},
		events: make(chan agentEvent, 128), closed: make(chan struct{}),
	}
	go a.readLoop()
	return a
}

func (a *agentConn) close() {
	a.once.Do(func() {
		close(a.closed)
		_ = a.conn.Close()
	})
}

func (a *agentConn) readLoop() {
	defer a.close()
	defer func() {
		a.mu.Lock()
		for id, ch := range a.pending {
			close(ch)
			delete(a.pending, id)
		}
		a.mu.Unlock()
	}()
	br := bufio.NewReaderSize(a.conn, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return
		}
		var msg agentMessage
		if jerr := json.Unmarshal(line, &msg); jerr == nil {
			if msg.ID != nil {
				a.mu.Lock()
				ch, ok := a.pending[*msg.ID]
				if ok {
					delete(a.pending, *msg.ID)
				}
				a.mu.Unlock()
				if ok {
					ch <- agentResponse{OK: msg.OK, Error: msg.Error, Result: msg.Result}
					close(ch)
				}
			} else if msg.Event != "" {
				select {
				case a.events <- agentEvent{
					Event: msg.Event, Reason: msg.Reason, Thread: msg.Thread,
					Text: msg.Text, Category: msg.Category, Description: msg.Description,
					Pid: msg.Pid, Child: msg.Child,
					Threads: append([]agentThread(nil), msg.Threads...),
				}:
				case <-a.closed:
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (a *agentConn) call(ctx context.Context, cmd string, args any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	a.mu.Lock()
	a.seq++
	id := a.seq
	ch := make(chan agentResponse, 1)
	a.pending[id] = ch
	a.mu.Unlock()
	payload, err := json.Marshal(map[string]any{"id": id, "cmd": cmd, "args": args})
	if err != nil {
		return err
	}
	a.mu.Lock()
	_, err = a.conn.Write(append(payload, '\n'))
	a.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return errors.New("Python debug agent connection closed")
		}
		if !resp.OK {
			if resp.Error == "" {
				resp.Error = "command failed"
			}
			return errors.New(resp.Error)
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decoding %s result: %w", cmd, err)
			}
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-a.closed:
		return errors.New("Python debug agent connection closed")
	}
}

const pyIDStride = 1000000

func pyGlobalID(slot, local int) int {
	if slot == 0 {
		return local
	}
	return slot*pyIDStride + local
}

func pyDecodeID(id int) (slot, local int) {
	if id < pyIDStride {
		return 0, id
	}
	return id / pyIDStride, id % pyIDStride
}

type pyProc struct {
	slot int

	mu      sync.Mutex
	pid     int
	child   bool
	ready   bool
	closed  bool
	threads []ThreadInfo // local thread ids
	conn    *agentConn
}

type pyBreakpointFile struct {
	file  string
	specs []SourceBreakpoint
}

type pythonBackend struct {
	cfg      LaunchConfig
	opts     Options
	python   string
	tempDir  string
	cmd      *exec.Cmd
	outPipes []*os.File
	listener net.Listener
	exited   chan struct{}
	attach   bool

	mu     sync.Mutex
	closed bool

	procsMu  sync.Mutex
	procs    map[int]*pyProc
	nextSlot int
	agent    *agentConn // main process connection

	bpMu             sync.Mutex
	breakpoints      map[string]pyBreakpointFile
	exceptionFilters []string

	stopMu           sync.Mutex
	activeStopSlot   int
	stopThreadGlobal int

	firstStopCh   chan struct{}
	firstStopOnce sync.Once
}

func resolvePythonInterpreter(opts Options, cwd string) (string, error) {
	if opts.PythonPath != "" {
		if st, err := os.Stat(opts.PythonPath); err == nil && !st.IsDir() {
			return opts.PythonPath, nil
		}
		if p, err := exec.LookPath(opts.PythonPath); err == nil {
			return p, nil
		}
		return "", fmt.Errorf("python_path %s does not exist", opts.PythonPath)
	}
	venvBin, exe := "bin", "python3"
	if runtime.GOOS == "windows" {
		venvBin, exe = "Scripts", "python.exe"
	}
	var venvs []string
	if v := os.Getenv("VIRTUAL_ENV"); v != "" {
		venvs = append(venvs, v)
	}
	if cwd != "" {
		venvs = append(venvs, filepath.Join(cwd, ".venv"), filepath.Join(cwd, "venv"))
	}
	for _, v := range venvs {
		candidate := filepath.Join(v, venvBin, exe)
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	names := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		names = []string{"python", "python3", "py"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Python interpreter found on PATH")
}

func newPythonBackend(cfg LaunchConfig, opts Options) (Backend, error) {
	if cfg.Request == "attach" {
		return newPythonAttachBackend(cfg, opts)
	}
	python, err := resolvePythonInterpreter(opts, cfg.Dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	return &pythonBackend{
		cfg: cfg, opts: opts, python: python, exited: make(chan struct{}),
		procs: map[int]*pyProc{}, breakpoints: map[string]pyBreakpointFile{},
		activeStopSlot: -1, firstStopCh: make(chan struct{}),
	}, nil
}

func (b *pythonBackend) Capabilities() Capabilities {
	return Capabilities{
		ConfigurationDone: true,
		Conditional:       true,
		HitConditional:    true,
		LogPoints:         true,
		ExceptionFilters: []ExceptionFilter{
			{Filter: "uncaught", Label: "Uncaught exceptions", Default: true},
		},
	}
}

func (b *pythonBackend) Launch(ctx context.Context, cfg LaunchConfig, sink Sink) error {
	b.cfg = cfg
	if cfg.Request == "attach" {
		return b.launchAttach(ctx, cfg, sink)
	}
	program := argString(cfg.Arguments, "program")
	module := argString(cfg.Arguments, "module")
	if program == "" && module == "" {
		return errors.New("Python launch needs a program or module")
	}
	cwd := argString(cfg.Arguments, "cwd")
	if cwd == "" {
		cwd = cfg.Dir
	}
	if cwd == "" {
		cwd = "."
	}
	cwd, _ = filepath.Abs(cwd)
	mode, target := "program", program
	if program == "" {
		mode, target = "module", module
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	stopOnEntry := true
	if _, ok := cfg.Arguments["stopOnEntry"]; ok {
		stopOnEntry = argBool(cfg.Arguments, "stopOnEntry")
	}
	tempDir, err := os.MkdirTemp("", "atlas-pydbg-*")
	if err != nil {
		return err
	}
	b.tempDir = tempDir
	agentPath := filepath.Join(tempDir, "atlas_pyagent.py")
	if err := os.WriteFile(agentPath, []byte(pythonAgentScript), 0o700); err != nil {
		_ = os.RemoveAll(tempDir)
		return err
	}
	if err := os.WriteFile(filepath.Join(tempDir, "sitecustomize.py"), []byte(pythonSiteCustomizeScript), 0o700); err != nil {
		_ = os.RemoveAll(tempDir)
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	cfgJSON, _ := json.Marshal(map[string]any{
		"cwd": cwd, "mode": mode, "target": target,
		"args": argStrings(cfg.Arguments, "args"), "stopOnEntry": stopOnEntry,
	})
	cmd := exec.Command(b.python, "-u", agentPath, "127.0.0.1", strconv.Itoa(port))
	cmd.Dir = cwd
	cmd.Env = pythonChildEnv(tempDir, string(cfgJSON))
	outR, outW, err := os.Pipe()
	if err != nil {
		ln.Close()
		_ = os.RemoveAll(tempDir)
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		ln.Close()
		_ = os.RemoveAll(tempDir)
		return err
	}
	cmd.Stdout = outW
	cmd.Stderr = errW
	tail := &nodeTailBuffer{}
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		ln.Close()
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("starting Python: %w", err)
	}
	_ = outW.Close()
	_ = errW.Close()
	b.cmd = cmd
	b.outPipes = []*os.File{outR, errR}
	b.listener = ln
	go b.pumpOutput(outR, sink, "stdout", nil)
	go b.pumpOutput(errR, sink, "stderr", tail)
	go func() {
		_ = cmd.Wait()
		code := 0
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		sink.Exited(code)
		sink.Terminated()
		close(b.exited)
	}()

	if tcpLn, ok := ln.(*net.TCPListener); ok {
		_ = tcpLn.SetDeadline(time.Now().Add(15 * time.Second))
	}
	conn, err := ln.Accept()
	if err != nil {
		_ = cmd.Process.Kill()
		if t := tail.String(); t != "" {
			return fmt.Errorf("Python debug agent did not connect: %w\n%s", err, t)
		}
		return fmt.Errorf("Python debug agent did not connect: %w", err)
	}
	if tcpLn, ok := ln.(*net.TCPListener); ok {
		_ = tcpLn.SetDeadline(time.Time{})
	}
	mainProc := b.addProc(0, newAgentConn(conn))
	b.agent = mainProc.conn
	go b.watchProc(mainProc, sink)
	go b.acceptLoop(ln, sink)

	select {
	case <-b.firstStopCh:
		return nil
	case <-b.exited:
		if t := tail.String(); t != "" {
			return fmt.Errorf("Python exited before reaching the first line\n%s", t)
		}
		return errors.New("Python exited before reaching the first line")
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return fmt.Errorf("timed out waiting for Python to stop at entry: %w", ctx.Err())
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		return errors.New("timed out waiting for Python to stop at entry")
	}
}

func pythonChildEnv(tempDir, cfgJSON string) []string {
	var env []string
	for _, e := range os.Environ() {
		key := e
		if idx := strings.IndexByte(e, '='); idx >= 0 {
			key = e[:idx]
		}
		switch strings.ToUpper(key) {
		case "ATLAS_PY_ATTACH", "ATLAS_PY_AGENT_CONFIG", "PYTHONPATH":
			continue
		}
		env = append(env, e)
	}
	pyPath := tempDir
	if old := os.Getenv("PYTHONPATH"); old != "" {
		pyPath += string(os.PathListSeparator) + old
	}
	env = append(env,
		"ATLAS_PY_AGENT_CONFIG="+cfgJSON,
		"PYTHONUNBUFFERED=1",
		"PYTHONIOENCODING=utf-8",
		"PYTHONPATH="+pyPath,
	)
	return env
}

func (b *pythonBackend) addProc(slot int, conn *agentConn) *pyProc {
	p := &pyProc{
		slot: slot, conn: conn,
		threads: []ThreadInfo{{ID: 1, Name: "MainThread"}},
	}
	b.procsMu.Lock()
	b.procs[slot] = p
	if slot >= b.nextSlot {
		b.nextSlot = slot + 1
	}
	b.procsMu.Unlock()
	return p
}

func (b *pythonBackend) acceptLoop(ln net.Listener, sink Sink) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		b.procsMu.Lock()
		slot := b.nextSlot
		b.nextSlot++
		b.procsMu.Unlock()
		p := b.addProc(slot, newAgentConn(conn))
		go b.watchProc(p, sink)
	}
}

func (b *pythonBackend) procBySlot(slot int) *pyProc {
	b.procsMu.Lock()
	defer b.procsMu.Unlock()
	return b.procs[slot]
}

func (b *pythonBackend) allProcs() []*pyProc {
	b.procsMu.Lock()
	defer b.procsMu.Unlock()
	slots := make([]int, 0, len(b.procs))
	for slot := range b.procs {
		slots = append(slots, slot)
	}
	sort.Ints(slots)
	out := make([]*pyProc, 0, len(slots))
	for _, slot := range slots {
		out = append(out, b.procs[slot])
	}
	return out
}

func (b *pythonBackend) removeProc(p *pyProc) {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	b.procsMu.Lock()
	if b.procs[p.slot] == p {
		delete(b.procs, p.slot)
	}
	b.procsMu.Unlock()
	b.stopMu.Lock()
	if b.activeStopSlot == p.slot {
		b.activeStopSlot = -1
	}
	b.stopMu.Unlock()
}

func threadInfosFromAgent(list []agentThread) []ThreadInfo {
	out := make([]ThreadInfo, 0, len(list))
	for _, t := range list {
		if t.ID <= 0 {
			continue
		}
		name := t.Name
		if name == "" {
			name = fmt.Sprintf("Thread %d", t.ID)
		}
		out = append(out, ThreadInfo{ID: t.ID, Name: name})
	}
	return out
}

func (b *pythonBackend) watchProc(p *pyProc, sink Sink) {
	for {
		select {
		case ev := <-p.conn.events:
			switch ev.Event {
			case "hello":
				p.mu.Lock()
				if ev.Pid > 0 {
					p.pid = ev.Pid
				}
				p.child = ev.Child
				if len(ev.Threads) > 0 {
					p.threads = threadInfosFromAgent(ev.Threads)
				}
				isChild := p.child
				p.mu.Unlock()
				if isChild {
					b.initializeChild(p)
				} else {
					p.mu.Lock()
					p.ready = true
					p.mu.Unlock()
				}
			case "stopped":
				p.mu.Lock()
				if len(ev.Threads) > 0 {
					p.threads = threadInfosFromAgent(ev.Threads)
				}
				p.mu.Unlock()
				b.handleProcStopped(p, ev, sink)
			case "output":
				cat := ev.Category
				if cat == "" {
					cat = "stdout"
				}
				if sink != nil {
					sink.Output(ev.Text, cat)
				}
			case "processExited":
				b.removeProc(p)
			}
		case <-p.conn.closed:
			b.removeProc(p)
			return
		}
	}
}

// initializeChild pushes the current breakpoints and exception filters to a
// newly attached child Python process and waits for it to apply them before
// its target script starts executing.
func (b *pythonBackend) initializeChild(p *pyProc) {
	b.bpMu.Lock()
	entries := make([]map[string]any, 0, len(b.breakpoints))
	files := make([]string, 0, len(b.breakpoints))
	for k := range b.breakpoints {
		files = append(files, k)
	}
	sort.Strings(files)
	for _, k := range files {
		entry := b.breakpoints[k]
		specs := make([]map[string]any, 0, len(entry.specs))
		for _, sp := range entry.specs {
			specs = append(specs, map[string]any{
				"line": sp.Line, "condition": sp.Condition,
				"hitCondition": sp.HitCondition, "logMessage": sp.LogMessage,
			})
		}
		entries = append(entries, map[string]any{"file": entry.file, "breakpoints": specs})
	}
	filters := append([]string(nil), b.exceptionFilters...)
	args := map[string]any{"breakpoints": entries, "exceptionFilters": filters}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := p.conn.call(ctx, "init", args, nil)
	cancel()
	if err == nil {
		p.mu.Lock()
		p.ready = true
		p.mu.Unlock()
	}
	b.bpMu.Unlock()
}

func (b *pythonBackend) handleProcStopped(p *pyProc, ev agentEvent, sink Sink) {
	tidLocal := ev.Thread
	if tidLocal <= 0 {
		tidLocal = 1
	}
	gtid := pyGlobalID(p.slot, tidLocal)
	b.stopMu.Lock()
	if b.activeStopSlot >= 0 {
		b.stopMu.Unlock()
		// Another process is already stopped. Let this one continue so a
		// stopped child never blocks on its adapter connection.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = p.conn.call(ctx, "continue", map[string]any{}, nil)
		}()
		return
	}
	b.activeStopSlot = p.slot
	b.stopThreadGlobal = gtid
	b.stopMu.Unlock()
	if p.slot == 0 {
		b.firstStopOnce.Do(func() { close(b.firstStopCh) })
	}
	reason := ev.Reason
	if reason == "" {
		reason = "pause"
	}
	if sink != nil {
		sink.Stopped(reason, gtid, ev.Description, ev.Text)
	}
}

func (b *pythonBackend) pumpOutput(f *os.File, sink Sink, category string, tail *nodeTailBuffer) {
	buf := make([]byte, 4096)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if tail != nil {
				_, _ = tail.Write(buf[:n])
			}
			sink.Output(string(buf[:n]), category)
		}
		if err != nil {
			return
		}
	}
}

func (b *pythonBackend) activeStopProc() (*pyProc, int) {
	b.stopMu.Lock()
	slot := b.activeStopSlot
	b.stopMu.Unlock()
	if slot < 0 {
		return nil, 0
	}
	return b.procBySlot(slot), slot
}

func (b *pythonBackend) SetBreakpoints(ctx context.Context, file string, bps []SourceBreakpoint) ([]BreakpointResult, error) {
	key := strings.ToLower(filepath.Clean(file))
	specs := make([]map[string]any, 0, len(bps))
	for _, bp := range bps {
		specs = append(specs, map[string]any{
			"line": bp.Line, "condition": bp.Condition,
			"hitCondition": bp.HitCondition, "logMessage": bp.LogMessage,
		})
	}
	b.bpMu.Lock()
	b.breakpoints[key] = pyBreakpointFile{file: file, specs: append([]SourceBreakpoint(nil), bps...)}
	procs := b.allProcs()
	b.bpMu.Unlock()

	var firstRes []BreakpointResult
	var mainErr error
	gotResult := false
	for _, p := range procs {
		p.mu.Lock()
		ready := p.ready || p.slot == 0
		p.mu.Unlock()
		if !ready {
			continue
		}
		var res struct {
			Breakpoints []struct {
				Verified bool   `json:"verified"`
				Line     int    `json:"line"`
				Message  string `json:"message"`
			} `json:"breakpoints"`
		}
		if err := p.conn.call(ctx, "setBreakpoints", map[string]any{"file": file, "breakpoints": specs}, &res); err != nil {
			if p.slot == 0 {
				mainErr = err
			}
			continue
		}
		out := make([]BreakpointResult, 0, len(res.Breakpoints))
		for _, bp := range res.Breakpoints {
			out = append(out, BreakpointResult{Verified: bp.Verified, Line: bp.Line, Message: bp.Message})
		}
		if p.slot == 0 {
			firstRes = out
			gotResult = true
		} else if !gotResult {
			firstRes = out
			gotResult = true
		}
	}
	if gotResult {
		return firstRes, nil
	}
	if mainErr != nil {
		return nil, mainErr
	}
	return nil, errors.New("Python debug agent is not connected")
}

func (b *pythonBackend) SetExceptionBreakpoints(ctx context.Context, filters []string) error {
	b.bpMu.Lock()
	b.exceptionFilters = append([]string(nil), filters...)
	procs := b.allProcs()
	b.bpMu.Unlock()
	var lastErr error
	for _, p := range procs {
		p.mu.Lock()
		ready := p.ready || p.slot == 0
		p.mu.Unlock()
		if !ready {
			continue
		}
		if err := p.conn.call(ctx, "setExceptionBreakpoints", map[string]any{"filters": filters}, nil); err != nil {
			if p.slot == 0 {
				lastErr = err
			}
		}
	}
	return lastErr
}

func (b *pythonBackend) ConfigurationDone(ctx context.Context) error {
	if b.agent == nil {
		return errors.New("Python debug agent is not connected")
	}
	return b.agent.call(ctx, "configurationDone", map[string]any{}, nil)
}

func (b *pythonBackend) resumeCommand(ctx context.Context, cmd string, threadID int) error {
	p, slot := b.activeStopProc()
	if p == nil {
		if threadID != 0 {
			slot, _ = pyDecodeID(threadID)
			p = b.procBySlot(slot)
		}
		if p == nil {
			p = b.procBySlot(0)
		}
	}
	if p == nil {
		return errors.New("Python debug agent is not connected")
	}
	if cmd == "continue" || cmd == "next" || cmd == "stepIn" || cmd == "stepOut" {
		b.stopMu.Lock()
		if b.activeStopSlot == p.slot {
			b.activeStopSlot = -1
		}
		b.stopMu.Unlock()
	}
	if err := p.conn.call(ctx, cmd, map[string]any{}, nil); err != nil {
		if cmd != "pause" {
			b.stopMu.Lock()
			if b.activeStopSlot < 0 {
				b.activeStopSlot = p.slot
			}
			b.stopMu.Unlock()
		}
		return err
	}
	return nil
}

func (b *pythonBackend) Continue(ctx context.Context, threadID int) error {
	return b.resumeCommand(ctx, "continue", threadID)
}

func (b *pythonBackend) Next(ctx context.Context, threadID int) error {
	return b.resumeCommand(ctx, "next", threadID)
}

func (b *pythonBackend) StepIn(ctx context.Context, threadID int) error {
	return b.resumeCommand(ctx, "stepIn", threadID)
}

func (b *pythonBackend) StepOut(ctx context.Context, threadID int) error {
	return b.resumeCommand(ctx, "stepOut", threadID)
}

func (b *pythonBackend) Pause(ctx context.Context, threadID int) error {
	procs := b.allProcs()
	if len(procs) == 0 {
		return errors.New("Python debug agent is not connected")
	}
	var wg sync.WaitGroup
	for _, p := range procs {
		wg.Add(1)
		go func(p *pyProc) {
			defer wg.Done()
			callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			_ = p.conn.call(callCtx, "pause", map[string]any{}, nil)
		}(p)
	}
	wg.Wait()
	return nil
}

func (b *pythonBackend) Threads(ctx context.Context) ([]ThreadInfo, error) {
	procs := b.allProcs()
	if len(procs) == 0 {
		return nil, errors.New("Python debug agent is not connected")
	}
	var out []ThreadInfo
	for _, p := range procs {
		p.mu.Lock()
		threads := append([]ThreadInfo(nil), p.threads...)
		pid, child := p.pid, p.child
		p.mu.Unlock()
		if len(threads) == 0 {
			threads = []ThreadInfo{{ID: 1, Name: "MainThread"}}
		}
		for _, t := range threads {
			name := t.Name
			if child && pid > 0 {
				name = fmt.Sprintf("%s (pid %d)", name, pid)
			}
			out = append(out, ThreadInfo{ID: pyGlobalID(p.slot, t.ID), Name: name})
		}
	}
	return out, nil
}

func (b *pythonBackend) StackTrace(ctx context.Context, threadID, start, levels int) ([]FrameInfo, error) {
	if threadID == 0 {
		p, _ := b.activeStopProc()
		if p == nil {
			return nil, errors.New("the program is not stopped")
		}
		threadID = pyGlobalID(p.slot, 0)
	}
	slot, local := pyDecodeID(threadID)
	p := b.procBySlot(slot)
	if p == nil {
		return nil, errors.New("Python debug agent is not connected")
	}
	var res struct {
		Frames []struct {
			ID     int    `json:"id"`
			Name   string `json:"name"`
			File   string `json:"file"`
			Line   int    `json:"line"`
			Column int    `json:"column"`
		} `json:"frames"`
	}
	if err := p.conn.call(ctx, "stackTrace", map[string]any{"thread": local, "start": start, "levels": levels}, &res); err != nil {
		return nil, err
	}
	out := make([]FrameInfo, 0, len(res.Frames))
	for _, f := range res.Frames {
		out = append(out, FrameInfo{
			ID: pyGlobalID(slot, f.ID), Name: f.Name, File: f.File,
			Line: f.Line, Column: f.Column,
		})
	}
	return out, nil
}

func (b *pythonBackend) Scopes(ctx context.Context, frameID int) ([]ScopeInfo, error) {
	slot, local := pyDecodeID(frameID)
	var p *pyProc
	if slot == 0 && frameID == 0 {
		p, _ = b.activeStopProc()
		if p != nil {
			slot = p.slot
		}
	}
	if p == nil {
		p = b.procBySlot(slot)
	}
	if p == nil {
		return nil, errors.New("Python debug agent is not connected")
	}
	var res struct {
		Scopes []struct {
			Name               string `json:"name"`
			VariablesReference int    `json:"variablesReference"`
		} `json:"scopes"`
	}
	if err := p.conn.call(ctx, "scopes", map[string]any{"frameId": local}, &res); err != nil {
		return nil, err
	}
	out := make([]ScopeInfo, 0, len(res.Scopes))
	for _, sc := range res.Scopes {
		out = append(out, ScopeInfo{
			Name: sc.Name, VariablesReference: pyGlobalID(slot, sc.VariablesReference),
		})
	}
	return out, nil
}

func (b *pythonBackend) Variables(ctx context.Context, ref, start, count int) ([]VariableInfo, error) {
	slot, local := pyDecodeID(ref)
	p := b.procBySlot(slot)
	if p == nil {
		return nil, errors.New("Python debug agent is not connected")
	}
	var res struct {
		Variables []struct {
			Name               string `json:"name"`
			Value              string `json:"value"`
			Type               string `json:"type"`
			VariablesReference int    `json:"variablesReference"`
		} `json:"variables"`
	}
	if err := p.conn.call(ctx, "variables", map[string]any{"variablesReference": local, "start": start, "count": count}, &res); err != nil {
		return nil, err
	}
	out := make([]VariableInfo, 0, len(res.Variables))
	for _, v := range res.Variables {
		childRef := 0
		if v.VariablesReference > 0 {
			childRef = pyGlobalID(slot, v.VariablesReference)
		}
		out = append(out, VariableInfo{Name: v.Name, Value: v.Value, Type: v.Type, VariablesReference: childRef})
	}
	return out, nil
}

func (b *pythonBackend) Evaluate(ctx context.Context, expr string, frameID int) (EvalInfo, error) {
	slot, local := pyDecodeID(frameID)
	var p *pyProc
	if frameID == 0 {
		p, _ = b.activeStopProc()
		if p == nil {
			p = b.procBySlot(0)
		}
		if p != nil {
			slot = p.slot
		}
	} else {
		p = b.procBySlot(slot)
	}
	if p == nil {
		return EvalInfo{}, errors.New("Python debug agent is not connected")
	}
	var res struct {
		Result             string `json:"result"`
		Type               string `json:"type"`
		VariablesReference int    `json:"variablesReference"`
	}
	if err := p.conn.call(ctx, "evaluate", map[string]any{"expression": expr, "frameId": local}, &res); err != nil {
		return EvalInfo{}, err
	}
	ref := 0
	if res.VariablesReference > 0 {
		ref = pyGlobalID(slot, res.VariablesReference)
	}
	return EvalInfo{Result: res.Result, Type: res.Type, VariablesReference: ref}, nil
}

func (b *pythonBackend) Disconnect(ctx context.Context, terminate bool) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	cmd := b.cmd
	pipes := b.outPipes
	tempDir := b.tempDir
	ln := b.listener
	b.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	procs := b.allProcs()
	for _, p := range procs {
		go func(p *pyProc) {
			callCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			_ = p.conn.call(callCtx, "disconnect", map[string]any{}, nil)
		}(p)
	}
	for _, p := range procs {
		p.conn.close()
	}
	if cmd != nil && cmd.Process != nil {
		if terminate {
			_ = cmd.Process.Kill()
		}
		for _, p := range pipes {
			_ = p.Close()
		}
		select {
		case <-b.exited:
		case <-time.After(2 * time.Second):
		}
	}
	if tempDir != "" {
		_ = os.RemoveAll(tempDir)
	}
	return nil
}
