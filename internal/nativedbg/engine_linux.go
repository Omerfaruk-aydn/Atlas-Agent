//go:build linux && (amd64 || arm64)

package nativedbg

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/binsym"
	"golang.org/x/sys/unix"
)

type engineCmd struct {
	fn   func() (any, error)
	resp chan cmdResult
}

type cmdResult struct {
	val any
	err error
}

type linuxEngine struct {
	opts          goEngineStart
	sink          Sink
	sym           *binsym.BinarySymbolizer
	preferredBase uint64
	runtimeBase   uint64
	exePath       string
	attach        bool
	attachPID     int
	pid           int
	entryRVA      uint64

	cmd      *exec.Cmd
	outPipes []*os.File
	memFile  *os.File

	cmds      chan engineCmd
	loopDone  chan struct{}
	ready     chan struct{}
	readyOnce sync.Once
	readyErr  error

	loopStarted      bool
	tmap             map[int]bool
	bpByAddr         map[uint64]*engineBP
	fileBPs          map[string][]*engineBP
	modules          []nativeModule
	moduleSyms       map[string]*binsym.BinarySymbolizer
	moduleTried      map[string]bool
	goroutines       []binsym.GoGoroutine
	nextBPID         int
	pendingBP        *engineBP
	bpToReinsert     *engineBP
	step             *stepState
	ssTID            int
	stop             *stopSnap
	stoppedTID       int
	stopRegs         *archRegs
	held             map[int]bool
	exited           bool
	exitCode         int
	exitLoop         bool
	started          bool
	configured       bool
	pauseRequested   bool
	exceptionFilters []string
}

func newGoEngine() (goEngine, error) {
	return &linuxEngine{
		cmds:        make(chan engineCmd, 32),
		loopDone:    make(chan struct{}),
		ready:       make(chan struct{}),
		tmap:        map[int]bool{},
		bpByAddr:    map[uint64]*engineBP{},
		fileBPs:     map[string][]*engineBP{},
		moduleSyms:  map[string]*binsym.BinarySymbolizer{},
		moduleTried: map[string]bool{},
	}, nil
}

func nativeProcessImage(pid int) (string, error) {
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return "", err
	}
	return exe, nil
}

func (e *linuxEngine) start(ctx context.Context, opts goEngineStart) error {
	e.opts = opts
	e.sink = opts.sink
	e.sym = opts.sym
	e.preferredBase = opts.preferredBase
	e.entryRVA = opts.entryRVA
	if opts.attachPID > 0 {
		return e.startAttach(ctx, opts)
	}
	e.exePath = opts.exePath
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
	cmd := exec.Command(opts.exePath, opts.args...)
	if opts.dir != "" {
		cmd.Dir = opts.dir
	}
	if len(opts.env) > 0 {
		cmd.Env = opts.env
	}
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Ptrace: true}
	e.cmd = cmd
	e.outPipes = []*os.File{outR, errR}
	e.loopStarted = true
	go e.threadMain(opts, outW, errW)
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	select {
	case <-e.ready:
		if e.readyErr != nil {
			_ = e.disconnect(true)
			return e.readyErr
		}
		return nil
	case <-e.loopDone:
		if e.readyErr != nil {
			return e.readyErr
		}
		return errors.New("debug loop ended before the program started")
	case <-waitCtx.Done():
		_ = e.disconnect(true)
		return fmt.Errorf("timed out waiting for the debuggee to stop at entry: %w", waitCtx.Err())
	}
}

func (e *linuxEngine) startAttach(ctx context.Context, opts goEngineStart) error {
	e.attach = true
	e.attachPID = opts.attachPID
	e.exePath = opts.attachExe
	e.loopStarted = true
	go e.threadMain(opts, nil, nil)
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	select {
	case <-e.ready:
		if e.readyErr != nil {
			_ = e.disconnect(false)
			return e.readyErr
		}
		return nil
	case <-e.loopDone:
		if e.readyErr != nil {
			return e.readyErr
		}
		return errors.New("debug loop ended before attaching")
	case <-waitCtx.Done():
		_ = e.disconnect(false)
		return fmt.Errorf("timed out attaching to process %d: %w", opts.attachPID, waitCtx.Err())
	}
}

func (e *linuxEngine) threadMain(opts goEngineStart, outW, errW *os.File) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(e.loopDone)
	if opts.attachPID > 0 {
		if err := e.attachInThread(opts); err != nil {
			e.signalReady(err)
			return
		}
		e.loop()
		e.cleanupAfterLoop()
		return
	}
	if err := e.cmd.Start(); err != nil {
		_ = outW.Close()
		_ = errW.Close()
		for _, p := range e.outPipes {
			_ = p.Close()
		}
		e.signalReady(fmt.Errorf("starting debuggee: %w", err))
		return
	}
	_ = outW.Close()
	_ = errW.Close()
	e.pid = e.cmd.Process.Pid
	if len(e.outPipes) >= 2 {
		go e.pumpPipe(e.outPipes[0], "stdout")
		go e.pumpPipe(e.outPipes[1], "stderr")
	}
	// Wait for the initial post-exec SIGTRAP stop.
	var ws unix.WaitStatus
	for {
		wpid, err := unix.Wait4(e.pid, &ws, 0x40000000, nil)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			e.signalReady(fmt.Errorf("waiting for initial stop: %w", err))
			return
		}
		if wpid == e.pid {
			break
		}
	}
	if !ws.Stopped() {
		code := 0
		if ws.Exited() {
			code = ws.ExitStatus()
		}
		e.signalReady(fmt.Errorf("debuggee exited before reaching its entry point (exit code %d)", code))
		return
	}
	_ = unix.PtraceSetOptions(e.pid, unix.PTRACE_O_TRACECLONE|unix.PTRACE_O_EXITKILL)
	regs, err := fetchRegs(e.pid)
	if err != nil {
		e.signalReady(fmt.Errorf("reading entry registers: %w", err))
		return
	}
	entryRVA := e.entryRVA
	if entryRVA == 0 {
		entryRVA = regs.pc() - e.preferredBase
	}
	e.runtimeBase = regs.pc() - entryRVA
	e.tmap[e.pid] = true
	e.stoppedTID = e.pid
	e.stopRegs = regs
	e.enterStop(e.pid, "entry", "Paused on entry", "The program stopped at its entry point.")
	e.loop()
	e.cleanupAfterLoop()
}

func (e *linuxEngine) attachInThread(opts goEngineStart) error {
	e.attach = true
	e.attachPID = opts.attachPID
	e.pid = opts.attachPID
	e.runtimeBase = e.locateRuntimeBase(opts.attachPID, opts.attachExe)
	tids, err := listTasks(opts.attachPID)
	if err != nil {
		return err
	}
	if len(tids) == 0 {
		tids = []int{opts.attachPID}
	}
	attached := map[int]bool{}
	for _, tid := range tids {
		if err := unix.PtraceAttach(tid); err != nil {
			continue
		}
		attached[tid] = true
		e.tmap[tid] = true
	}
	if len(attached) == 0 {
		return fmt.Errorf("could not attach to any thread of process %d", opts.attachPID)
	}
	// Wait for the SIGSTOP stop of every attached thread.
	stopped := map[int]bool{}
	deadline := time.Now().Add(10 * time.Second)
	for len(stopped) < len(attached) && time.Now().Before(deadline) {
		var ws unix.WaitStatus
		wpid, werr := unix.Wait4(-1, &ws, 0x40000000, nil)
		if werr == unix.EINTR {
			continue
		}
		if werr != nil {
			break
		}
		if wpid <= 0 {
			continue
		}
		if !attached[wpid] {
			continue
		}
		stopped[wpid] = true
		if ws.Stopped() {
			_ = unix.PtraceSetOptions(wpid, unix.PTRACE_O_TRACECLONE)
		}
	}
	if len(stopped) == 0 {
		return fmt.Errorf("attached but did not receive a stop from process %d", opts.attachPID)
	}
	if !e.tmap[e.pid] {
		for tid := range e.tmap {
			e.pid = tid
			break
		}
	}
	e.stoppedTID = e.pid
	e.held = map[int]bool{}
	for tid := range e.tmap {
		if tid != e.pid {
			e.held[tid] = true
		}
	}
	regs, rerr := fetchRegs(e.pid)
	if rerr == nil {
		e.stopRegs = regs
	}
	e.enterStop(e.pid, "pause", "Paused", "Attached to process")
	return nil
}

func listTasks(pid int) ([]int, error) {
	entries, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
	if err != nil {
		return nil, err
	}
	var out []int
	for _, ent := range entries {
		var tid int
		if _, serr := fmt.Sscanf(ent.Name(), "%d", &tid); serr == nil && tid > 0 {
			out = append(out, tid)
		}
	}
	sort.Ints(out)
	return out, nil
}

func (e *linuxEngine) locateRuntimeBase(pid int, exePath string) uint64 {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return e.preferredBase
	}
	want := filepath.Clean(exePath)
	fallback := uint64(0)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		path := fields[len(fields)-1]
		if filepath.Clean(path) != want {
			continue
		}
		dash := strings.IndexByte(fields[0], '-')
		if dash < 0 {
			continue
		}
		var start uint64
		if _, serr := fmt.Sscanf(fields[0][:dash], "%x", &start); serr != nil {
			continue
		}
		if fallback == 0 {
			fallback = start
		}
		if fields[2] == "00000000" {
			return start
		}
	}
	if fallback == 0 {
		return e.preferredBase
	}
	return fallback
}

func (e *linuxEngine) pumpPipe(f *os.File, category string) {
	buf := make([]byte, 4096)
	for {
		n, err := f.Read(buf)
		if n > 0 && e.sink != nil {
			e.sink.Output(string(buf[:n]), category)
		}
		if err != nil {
			return
		}
	}
}

func (e *linuxEngine) signalReady(err error) {
	e.readyOnce.Do(func() {
		e.readyErr = err
		close(e.ready)
	})
}

func (e *linuxEngine) do(ctx context.Context, fn func() (any, error)) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	resp := make(chan cmdResult, 1)
	select {
	case e.cmds <- engineCmd{fn: fn, resp: resp}:
	case <-e.loopDone:
		return nil, errors.New("debuggee is no longer attached")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case r := <-resp:
		return r.val, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.loopDone:
		select {
		case r := <-resp:
			return r.val, r.err
		default:
		}
		return nil, errors.New("debuggee is no longer attached")
	}
}

func (e *linuxEngine) loop() {
	for {
		if e.exitLoop {
			return
		}
		if e.exited || e.stoppedTID > 0 {
			cmd := <-e.cmds
			e.execCmd(cmd)
			continue
		}
		select {
		case cmd := <-e.cmds:
			e.execCmd(cmd)
			continue
		default:
		}
		var ws unix.WaitStatus
		wpid, err := unix.Wait4(-1, &ws, unix.WNOHANG|0x40000000, nil)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			if err == unix.ECHILD {
				if !e.exited {
					e.onExit(0)
				}
				continue
			}
			if debugLog {
				fmt.Fprintf(os.Stderr, "[dbg] wait4 error: %v\n", err)
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if wpid == 0 {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		e.handleWait(wpid, ws)
	}
}

func (e *linuxEngine) execCmd(cmd engineCmd) {
	val, err := cmd.fn()
	select {
	case cmd.resp <- cmdResult{val: val, err: err}:
	default:
	}
}

func (e *linuxEngine) memTID() int {
	if e.stoppedTID > 0 && e.tmap[e.stoppedTID] {
		return e.stoppedTID
	}
	for tid := range e.tmap {
		return tid
	}
	return 0
}

func (e *linuxEngine) openMem() *os.File {
	if e.memFile != nil {
		return e.memFile
	}
	path := fmt.Sprintf("/proc/%d/mem", e.pid)
	if e.pid <= 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	e.memFile = f
	return f
}

func (e *linuxEngine) readMem(addr uint64, n int) ([]byte, bool) {
	if n <= 0 {
		return nil, false
	}
	buf := make([]byte, n)
	if f := e.openMem(); f != nil {
		if _, err := f.ReadAt(buf, int64(addr)); err == nil {
			return buf, true
		}
	}
	if tid := e.memTID(); tid > 0 {
		if _, err := unix.PtracePeekData(tid, uintptr(addr), buf); err == nil {
			return buf, true
		}
	}
	return nil, false
}

func (e *linuxEngine) writeMem(addr uint64, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if tid := e.memTID(); tid > 0 {
		if _, err := unix.PtracePokeData(tid, uintptr(addr), data); err == nil {
			return nil
		}
	}
	if f := e.openMem(); f != nil {
		if _, err := f.WriteAt(data, int64(addr)); err == nil {
			return nil
		}
	}
	return fmt.Errorf("could not write %d bytes at 0x%x", len(data), addr)
}

func (e *linuxEngine) readU64(addr uint64) (uint64, bool) {
	b, ok := e.readMem(addr, 8)
	if !ok {
		return 0, false
	}
	return binary.LittleEndian.Uint64(b), true
}

func (e *linuxEngine) inMainModule(pc uint64) bool {
	if e.runtimeBase == 0 || pc < e.runtimeBase {
		return false
	}
	return e.sym.IsCodeRVA(pc - e.runtimeBase)
}

func (e *linuxEngine) handleWait(tid int, ws unix.WaitStatus) {
	if ws.Exited() || ws.Signaled() {
		code := 0
		if ws.Exited() {
			code = ws.ExitStatus()
		} else if ws.Signaled() {
			code = 128 + int(ws.Signal())
		}
		delete(e.tmap, tid)
		if e.stoppedTID == tid {
			e.stoppedTID = 0
			e.stopRegs = nil
		}
		if tid == e.pid || len(e.tmap) == 0 {
			e.onExit(code)
		}
		return
	}
	if !ws.Stopped() {
		return
	}
	sig := ws.StopSignal()
	cause := ws.TrapCause()
	if debugLog {
		fmt.Fprintf(os.Stderr, "[dbg] wait tid=%d sig=%v cause=%d\n", tid, sig, cause)
	}
	if cause == unix.PTRACE_EVENT_CLONE {
		msg, err := unix.PtraceGetEventMsg(tid)
		if err == nil && msg != 0 {
			newTID := int(msg)
			e.tmap[newTID] = true
		}
		_ = unix.PtraceCont(tid, 0)
		return
	}
	if sig == syscall.SIGSTOP {
		if !e.tmap[tid] && tid != e.pid {
			// A newly cloned thread may report its initial SIGSTOP before
			// the parent's PTRACE_EVENT_CLONE notification is processed.
			e.tmap[tid] = true
		}
		if e.tmap[tid] {
			_ = unix.PtraceCont(tid, 0)
		}
		return
	}
	if sig == syscall.SIGTRAP {
		if tid == e.ssTID {
			e.ssTID = 0
			regs, err := fetchRegs(tid)
			if err != nil {
				_ = unix.PtraceCont(tid, 0)
				return
			}
			e.handleSingleStep(tid, regs)
			return
		}
		regs, err := fetchRegs(tid)
		if err != nil {
			_ = unix.PtraceCont(tid, 0)
			return
		}
		pc := regs.pc()
		bp := e.findBPAtOrBefore(tid, pc)
		if bp != nil {
			e.handleBreakpointHit(tid, regs, bp)
			return
		}
		if e.pauseRequested {
			e.pauseRequested = false
			e.stoppedTID = tid
			e.stopRegs = regs
			e.enterStop(tid, "pause", "Paused", "Paused by request")
			return
		}
		e.pauseRequested = false
		e.stoppedTID = tid
		e.stopRegs = regs
		e.enterStop(tid, "pause", "Paused", "Breakpoint instruction")
		return
	}
	// Deliver real signals (SIGURG for Go preemption, SIGSEGV/SIGABRT for
	// panics, etc.) to the process's own handlers.
	_ = unix.PtraceCont(tid, int(sig))
}

func (e *linuxEngine) findBPAtOrBefore(tid int, pc uint64) *engineBP {
	// Linux ptrace may report the PC at the trap instruction or after it
	// depending on architecture; check the instruction address first.
	for _, off := range []uint64{0, 1, 4} {
		if pc < off {
			continue
		}
		addr := pc - off
		if bp := e.bpByAddr[addr]; bp != nil {
			return bp
		}
	}
	return nil
}

func (e *linuxEngine) createBP(addr uint64, file string, line int) (*engineBP, error) {
	if existing := e.bpByAddr[addr]; existing != nil {
		return existing, nil
	}
	insn := softwareBreakpoint()
	orig, ok := e.readMem(addr, len(insn))
	if !ok {
		return nil, fmt.Errorf("reading code at 0x%x", addr)
	}
	if err := e.writeMem(addr, insn); err != nil {
		return nil, fmt.Errorf("writing breakpoint at 0x%x: %w", addr, err)
	}
	e.nextBPID++
	bp := &engineBP{
		id: e.nextBPID, file: file, line: line, runtimeAddr: addr,
		origData: append([]byte(nil), orig...), written: true,
	}
	if len(orig) > 0 {
		bp.origByte = orig[0]
	}
	e.bpByAddr[addr] = bp
	return bp, nil
}

func (e *linuxEngine) addTempBP(addr uint64) (*engineBP, error) {
	if existing := e.bpByAddr[addr]; existing != nil {
		return existing, nil
	}
	insn := softwareBreakpoint()
	orig, ok := e.readMem(addr, len(insn))
	if !ok {
		return nil, fmt.Errorf("reading code at 0x%x", addr)
	}
	if len(orig) > 0 && orig[0] == 0xCC && !arm64Arch() {
		return nil, errors.New("address already holds an int3 instruction")
	}
	if err := e.writeMem(addr, insn); err != nil {
		return nil, err
	}
	e.nextBPID++
	bp := &engineBP{
		id: e.nextBPID, runtimeAddr: addr, origData: append([]byte(nil), orig...),
		written: true, temp: true, removeAfterStep: true,
	}
	if len(orig) > 0 {
		bp.origByte = orig[0]
	}
	e.bpByAddr[addr] = bp
	return bp, nil
}

func (e *linuxEngine) restoreBP(bp *engineBP) {
	if !bp.written || len(bp.origData) == 0 {
		return
	}
	_ = e.writeMem(bp.runtimeAddr, bp.origData)
	bp.written = false
}

func (e *linuxEngine) writeBP(bp *engineBP) {
	if bp.written {
		return
	}
	if err := e.writeMem(bp.runtimeAddr, softwareBreakpoint()); err == nil {
		bp.written = true
	}
}

func (e *linuxEngine) handleBreakpointHit(tid int, regs *archRegs, bp *engineBP) {
	e.pauseRequested = false
	// Rewind PC to the breakpoint instruction and restore the original code.
	regs.setPC(bp.runtimeAddr)
	if err := applyRegs(tid, regs); err != nil && debugLog {
		fmt.Fprintf(os.Stderr, "[dbg] set regs at bp failed: %v\n", err)
	}
	e.restoreBP(bp)
	e.pendingBP = bp
	e.stoppedTID = tid
	e.stopRegs = regs

	if bp.temp {
		delete(e.bpByAddr, bp.runtimeAddr)
		bp.removeAfterStep = true
		e.step = nil
		e.enterStop(tid, "step", "Paused", "Step completed.")
		e.pendingBP = bp
		return
	}
	// If this temporary return breakpoint belongs to an active user step,
	// report the step completion.
	if e.step != nil && e.step.returnBP == bp {
		e.step = nil
		e.enterStop(tid, "step", "Paused", "Step completed.")
		e.pendingBP = bp
		return
	}
	bp.hits++
	if !matchHitCondition(bp.hitCondition, bp.hits) {
		e.autoContinueFromBP(tid, regs, bp)
		return
	}
	frame := e.frameAtContext(tid, regs, bp.runtimeAddr)
	if strings.TrimSpace(bp.condition) != "" {
		fv := e.frameVars(frame)
		if fv == nil {
			e.autoContinueFromBP(tid, regs, bp)
			return
		}
		val, err := fv.Eval(bp.condition)
		if err != nil {
			e.enterStop(tid, "breakpoint", "Paused on breakpoint", "Breakpoint condition error: "+err.Error())
			e.pendingBP = bp
			return
		}
		if !val.Truthy() {
			e.autoContinueFromBP(tid, regs, bp)
			return
		}
	}
	if strings.TrimSpace(bp.logMessage) != "" {
		msg := renderLogMessage(bp.logMessage, func(expr string) (string, error) {
			fr := e.frameAtContext(tid, regs, bp.runtimeAddr)
			fv := e.frameVars(fr)
			if fv == nil {
				return "", errors.New("no frame context")
			}
			val, err := fv.Eval(expr)
			if err != nil {
				return "", err
			}
			return val.Text(), nil
		})
		if e.sink != nil {
			e.sink.Output(msg+"\n", "stdout")
		}
		e.autoContinueFromBP(tid, regs, bp)
		return
	}
	desc := fmt.Sprintf("Breakpoint hit at %s:%d", filepath.Base(bp.file), bp.line)
	if bp.actualLine > 0 && bp.actualLine != bp.line {
		desc = fmt.Sprintf("Breakpoint hit at %s:%d", filepath.Base(bp.file), bp.actualLine)
	}
	e.enterStop(tid, "breakpoint", desc, "")
	e.pendingBP = bp
}

func (e *linuxEngine) autoContinueFromBP(tid int, regs *archRegs, bp *engineBP) {
	e.step = &stepState{mode: goResumeContinue, autoContinue: true}
	if bp.removeAfterStep {
		e.bpToReinsert = nil
	} else {
		e.bpToReinsert = bp
	}
	e.pendingBP = nil
	e.stoppedTID = 0
	e.stopRegs = nil
	e.ssTID = tid
	if err := unix.PtraceSingleStep(tid); err != nil {
		// Best effort continue if single-step fails.
		_ = unix.PtraceCont(tid, 0)
	}
}

func (e *linuxEngine) handleSingleStep(tid int, regs *archRegs) {
	if bp := e.bpToReinsert; bp != nil {
		e.bpToReinsert = nil
		if bp.removeAfterStep {
			delete(e.bpByAddr, bp.runtimeAddr)
		} else if e.bpByAddr[bp.runtimeAddr] == bp && !bp.written {
			e.writeBP(bp)
		}
	}
	st := e.step
	if st == nil {
		_ = unix.PtraceCont(tid, 0)
		return
	}
	if st.autoContinue {
		e.step = nil
		_ = unix.PtraceCont(tid, 0)
		return
	}
	info := e.locationAt(regs.pc())
	rsp := regs.sp()
	switch st.mode {
	case goResumeContinue:
		e.step = nil
		_ = unix.PtraceCont(tid, 0)
	case goResumeStepIn:
		if info.line > 0 && (info.line != st.line || !samePathText(info.file, st.file)) {
			e.finishStepStop(tid, regs)
			return
		}
		if info.line == 0 && info.funcName != st.funcName && info.funcName != "" {
			e.finishStepStop(tid, regs)
			return
		}
		e.singleStepAgain(tid, st)
	case goResumeNext:
		if st.returnBP != nil {
			_ = unix.PtraceCont(tid, 0)
			return
		}
		if info.funcName != "" && info.funcName != st.funcName && rsp < st.startRSP {
			if ret, ok := e.readU64(rsp); ok && ret != 0 && e.inMainModule(ret) {
				if retBP, berr := e.addTempBP(ret); berr == nil {
					st.returnAddr = ret
					st.returnBP = retBP
					e.step = st
					_ = unix.PtraceCont(tid, 0)
					return
				}
			}
		}
		if info.line > 0 && (info.line != st.line || !samePathText(info.file, st.file)) && (info.funcName == st.funcName || rsp >= st.startRSP) {
			e.finishStepStop(tid, regs)
			return
		}
		e.singleStepAgain(tid, st)
	case goResumeStepOut:
		if st.returnBP != nil {
			_ = unix.PtraceCont(tid, 0)
			return
		}
		if info.line > 0 && rsp > st.startRSP && info.funcName != st.funcName {
			e.finishStepStop(tid, regs)
			return
		}
		e.singleStepAgain(tid, st)
	}
}

func (e *linuxEngine) singleStepAgain(tid int, st *stepState) {
	e.step = st
	e.ssTID = tid
	if err := unix.PtraceSingleStep(tid); err != nil {
		_ = unix.PtraceCont(tid, 0)
	}
}

func (e *linuxEngine) finishStepStop(tid int, regs *archRegs) {
	e.step = nil
	e.stoppedTID = tid
	e.stopRegs = regs
	e.enterStop(tid, "step", "Paused", "Step completed.")
}

func (e *linuxEngine) locationAt(pc uint64) locInfo {
	if pc < e.runtimeBase {
		return locInfo{}
	}
	rf, ok := e.sym.ResolveImageOffset(pc - e.runtimeBase)
	if !ok {
		return locInfo{}
	}
	return locInfo{funcName: rf.Func, file: rf.File, line: rf.Line}
}

func (e *linuxEngine) refreshGoroutines() {
	if e.sym == nil || e.runtimeBase == 0 {
		e.goroutines = nil
		return
	}
	e.goroutines = e.sym.GoGoroutines(e.runtimeBase, e.preferredBase, e.readMem)
}

func (e *linuxEngine) knownPC(pc uint64) bool {
	return pc != 0 && e.inMainModule(pc)
}

func (e *linuxEngine) enterStop(tid int, reason, desc, text string) {
	e.refreshGoroutines()
	e.stoppedTID = tid
	e.step = nil
	e.ssTID = 0
	e.stop = &stopSnap{
		threadID: uint32(tid), reason: reason, description: desc, text: text,
		frames:    map[uint32][]*goFrame{},
		goFrames:  map[int64][]*goFrame{},
		frameByID: map[int]*goFrame{},
		scopeVars: map[int][]VariableInfo{},
		nextRef:   1,
	}
	ids := make([]int, 0, len(e.tmap))
	for id := range e.tmap {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	ordered := make([]uint32, 0, len(ids))
	ordered = append(ordered, uint32(tid))
	for _, id := range ids {
		if id != tid {
			ordered = append(ordered, uint32(id))
		}
	}
	e.stop.threads = ordered
	if e.sink != nil {
		e.sink.Stopped(reason, tid, desc, text)
	}
	if !e.started {
		e.started = true
		e.signalReady(nil)
	}
}

func (e *linuxEngine) onExit(code int) {
	e.exited = true
	e.exitCode = code
	e.stoppedTID = 0
	e.stopRegs = nil
	e.pendingBP = nil
	e.bpToReinsert = nil
	e.step = nil
	e.ssTID = 0
	e.stop = nil
	if e.memFile != nil {
		_ = e.memFile.Close()
		e.memFile = nil
	}
	if e.sink != nil {
		e.sink.Exited(code)
		e.sink.Terminated()
	}
	if !e.started {
		e.started = true
		e.signalReady(fmt.Errorf("debuggee exited before reaching its entry point (exit code %d)", code))
	}
}

func (e *linuxEngine) cleanupAfterLoop() {
	if e.memFile != nil {
		_ = e.memFile.Close()
		e.memFile = nil
	}
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Release()
	}
}

func (e *linuxEngine) resumeLocked(mode goResumeMode, threadID int) error {
	if e.exited {
		return errors.New("the program has exited")
	}
	if e.stoppedTID == 0 {
		return errors.New("the program is already running")
	}
	tid := e.stoppedTID
	if threadID > 0 && e.tmap[threadID] {
		if _, err := fetchRegs(threadID); err == nil {
			tid = threadID
		}
	}
	regs, err := fetchRegs(tid)
	if err != nil {
		return fmt.Errorf("reading thread registers for %d: %w", tid, err)
	}
	info := e.locationAt(regs.pc())
	st := &stepState{mode: mode, file: info.file, line: info.line, funcName: info.funcName, startRSP: regs.sp()}

	// Threads that were stopped by the initial attach are resumed together
	// with the first continue/step action.
	if len(e.held) > 0 {
		for heldTID := range e.held {
			if heldTID != tid {
				_ = unix.PtraceCont(heldTID, 0)
			}
		}
		e.held = nil
	}

	if e.pendingBP != nil {
		bp := e.pendingBP
		e.pendingBP = nil
		if bp.removeAfterStep {
			e.bpToReinsert = nil
		} else {
			e.bpToReinsert = bp
		}
		if mode == goResumeContinue {
			st.autoContinue = true
		}
		if mode == goResumeStepOut {
			if ret, ok := e.returnAddressFromRegs(regs); ok {
				if rbp, berr := e.addTempBP(ret); berr == nil {
					st.returnAddr = ret
					st.returnBP = rbp
				}
			}
		}
		e.step = st
		e.stoppedTID = 0
		e.stopRegs = nil
		e.stop = nil
		e.ssTID = tid
		if serr := unix.PtraceSingleStep(tid); serr != nil {
			e.step = nil
			return fmt.Errorf("single-stepping over breakpoint: %w", serr)
		}
		return nil
	}

	if mode == goResumeContinue {
		e.step = nil
		e.stoppedTID = 0
		e.stopRegs = nil
		e.stop = nil
		if cerr := unix.PtraceCont(tid, 0); cerr != nil {
			return fmt.Errorf("continuing thread %d: %w", tid, cerr)
		}
		return nil
	}
	if mode == goResumeStepOut {
		if ret, ok := e.returnAddressFromRegs(regs); ok {
			if bp, berr := e.addTempBP(ret); berr == nil {
				st.returnAddr = ret
				st.returnBP = bp
				e.step = st
				e.stoppedTID = 0
				e.stopRegs = nil
				e.stop = nil
				if cerr := unix.PtraceCont(tid, 0); cerr != nil {
					e.step = nil
					return fmt.Errorf("continuing thread %d: %w", tid, cerr)
				}
				return nil
			}
		}
	}
	st.single = true
	e.step = st
	e.stoppedTID = 0
	e.stopRegs = nil
	e.stop = nil
	e.ssTID = tid
	if serr := unix.PtraceSingleStep(tid); serr != nil {
		e.step = nil
		return fmt.Errorf("single-stepping thread %d: %w", tid, serr)
	}
	return nil
}

func (e *linuxEngine) returnAddressFromRegs(regs *archRegs) (uint64, bool) {
	pc := regs.pc()
	sp := regs.sp()
	bp := regs.bp()
	if arm64Arch() {
		if lr := regs.lr(); lr != 0 && e.inMainModule(lr) {
			return lr, true
		}
		if bp != 0 {
			if ret, ok := e.readU64(bp + 8); ok && ret != 0 && e.inMainModule(ret) {
				return ret, true
			}
		}
		return 0, false
	}
	if pc >= e.runtimeBase {
		if callerRegs, ret, _, ok := e.sym.UnwindFrame(pc-e.runtimeBase, regs.dwarfRegs(), e.readMem); ok && ret != 0 && e.inMainModule(ret) {
			_ = callerRegs
			return ret, true
		}
	}
	if bp != 0 {
		if ret, ok := e.readU64(bp + 8); ok && ret != 0 && e.inMainModule(ret) {
			return ret, true
		}
	}
	if ret, ok := e.readU64(sp); ok && ret != 0 && e.inMainModule(ret) {
		return ret, true
	}
	return 0, false
}

// --- frame construction and variables ---

func (e *linuxEngine) frameAtContext(tid int, regs *archRegs, pc uint64) *goFrame {
	rf, _ := e.sym.ResolveImageOffset(pc - e.runtimeBase)
	dregs := regs.dwarfRegs()
	sp := regs.sp()
	bp := regs.bp()
	cfa := sp
	if bp != 0 {
		cfa = bp + 16
	}
	if _, _, uCFA, ok := e.sym.UnwindFrame(pc-e.runtimeBase, dregs, e.readMem); ok {
		cfa = uCFA
	}
	return &goFrame{
		pc: pc, linkPC: e.preferredBase + (pc - e.runtimeBase),
		rsp: sp, rbp: bp, cfa: cfa, regs: dregs,
		funcName: rf.Func, file: rf.File, line: rf.Line,
		threadID: uint32(tid), mainSym: true, sym: e.sym,
	}
}

func (e *linuxEngine) frameVars(f *goFrame) *binsym.FrameVars {
	if f == nil {
		return nil
	}
	if f.fv != nil {
		return f.fv
	}
	if !f.mainSym {
		return nil
	}
	regs := f.regs
	regsFn := func(reg int) (uint64, bool) {
		v, ok := regs[reg]
		return v, ok
	}
	memFn := func(addr uint64, n int) ([]byte, bool) {
		return e.readMem(addr, n)
	}
	f.fv = e.sym.FrameVariables(f.linkPC, f.cfa, regsFn, memFn)
	return f.fv
}

func (e *linuxEngine) framesForThread(tid int) []*goFrame {
	if e.stop == nil || e.exited {
		return nil
	}
	if cached, ok := e.stop.frames[uint32(tid)]; ok {
		return cached
	}
	regs := e.stopRegs
	if tid != e.stoppedTID || regs == nil {
		var err error
		regs, err = fetchRegs(tid)
		if err != nil {
			e.stop.frames[uint32(tid)] = nil
			return nil
		}
	}
	frames := e.walkFrames(regs.pc(), regs.sp(), regs.bp(), regs.dwarfRegs(), false, tid)
	e.stop.frames[uint32(tid)] = frames
	return frames
}

func (e *linuxEngine) framesForGoroutine(goid int64) []*goFrame {
	if e.stop == nil {
		return nil
	}
	if cached, ok := e.stop.goFrames[goid]; ok {
		return cached
	}
	var g *binsym.GoGoroutine
	for i := range e.goroutines {
		if e.goroutines[i].ID == goid {
			g = &e.goroutines[i]
			break
		}
	}
	if g == nil || g.PC == 0 || g.SP == 0 {
		e.stop.goFrames[goid] = nil
		return nil
	}
	regs := map[int]uint64{}
	if arm64Arch() {
		regs[29] = g.BP
		regs[31] = g.SP
		regs[30] = g.PC
	} else {
		regs[6] = g.BP
		regs[7] = g.SP
		regs[16] = g.PC
	}
	frames := e.walkFrames(g.PC, g.SP, g.BP, regs, true, 0)
	e.stop.goFrames[goid] = frames
	return frames
}

func (e *linuxEngine) walkFrames(pc, rsp, rbp uint64, regs map[int]uint64, topReturn bool, threadID int) []*goFrame {
	var frames []*goFrame
	seen := map[uint64]bool{}
	spReg, bpReg, pcReg := 7, 6, 16
	if arm64Arch() {
		spReg, bpReg, pcReg = 31, 29, 32
	}
	for idx := 0; idx < 64; idx++ {
		if pc == 0 || seen[pc] {
			break
		}
		seen[pc] = true
		if !e.inMainModule(pc) {
			break
		}
		rva := pc - e.runtimeBase
		unwindRVA := rva
		lookupRVA := rva
		if idx > 0 || (topReturn && idx == 0) {
			if unwindRVA > 0 {
				unwindRVA--
			}
			if lookupRVA > 0 && idx > 0 {
				lookupRVA--
			}
			if topReturn && idx == 0 && rva > 0 {
				lookupRVA = rva - 1
			}
		}
		rf, rfOK := e.sym.ResolveImageOffset(lookupRVA)
		funcName, file, line := rf.Func, rf.File, rf.Line
		if !rfOK {
			if idx == 0 {
				break
			}
			funcName = fmt.Sprintf("%s+0x%x", filepath.Base(e.exePath), lookupRVA)
		}
		e.stop.nextFrameID++
		linkPC := e.preferredBase + rva
		f := &goFrame{
			id: e.stop.nextFrameID, pc: pc, linkPC: linkPC,
			rsp: rsp, rbp: rbp, regs: regs, threadID: uint32(threadID),
			funcName: funcName, file: file, line: line,
			mainSym: true, sym: e.sym,
		}
		cfa := uint64(0)
		nextPC, nextRSP, nextRBP := uint64(0), uint64(0), uint64(0)
		haveNext := false
		nextRegs := map[int]uint64{}
		if e.sym.HasUnwindInfo() {
			if callerRegs, ret, uCFA, ok := e.sym.UnwindFrame(unwindRVA, regs, e.readMem); ok && ret != 0 && e.knownPC(ret) {
				cfa = uCFA
				nextPC = ret
				if v, ok := callerRegs[spReg]; ok {
					nextRSP = v
				}
				if v, ok := callerRegs[bpReg]; ok {
					nextRBP = v
				}
				if v, ok := callerRegs[pcReg]; ok && v != 0 {
					_ = v
				}
				nextRegs = callerRegs
				haveNext = true
			}
		}
		if !haveNext && rbp != 0 {
			if saved, ok1 := e.readU64(rbp); ok1 {
				if ret, ok2 := e.readU64(rbp + 8); ok2 && ret != 0 && e.knownPC(ret) {
					cfa = rbp + 16
					nextPC, nextRSP, nextRBP = ret, rbp+16, saved
					haveNext = true
				}
			}
		}
		if !haveNext && (rbp == 0 || !e.sym.HasUnwindInfo()) && !arm64Arch() {
			if ret, ok := e.readU64(rsp); ok && ret != 0 && e.knownPC(ret) {
				cfa = rsp + 8
				nextPC, nextRSP, nextRBP = ret, rsp+8, rbp
				haveNext = true
			}
		}
		if cfa == 0 {
			if rbp != 0 {
				cfa = rbp + 16
			} else {
				cfa = rsp
			}
		}
		f.cfa = cfa
		e.stop.frameByID[f.id] = f
		frames = append(frames, f)
		if !haveNext {
			break
		}
		pc, rsp, rbp = nextPC, nextRSP, nextRBP
		if len(nextRegs) > 0 {
			regs = nextRegs
			regs[pcReg] = pc
			regs[spReg] = rsp
			regs[bpReg] = rbp
		} else {
			regs = map[int]uint64{spReg: rsp, bpReg: rbp, pcReg: pc}
		}
	}
	return frames
}

// --- backend method implementations ---

func (e *linuxEngine) setBreakpoints(ctx context.Context, file string, specs []goBPSpec) ([]BreakpointResult, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.exited {
			return nil, errors.New("the program has exited")
		}
		key := strings.ToLower(filepath.Clean(file))
		for _, old := range e.fileBPs[key] {
			if old == nil {
				continue
			}
			if e.pendingBP == old {
				e.pendingBP = nil
			}
			if e.bpToReinsert == old {
				e.bpToReinsert = nil
			}
			if e.bpByAddr[old.runtimeAddr] == old {
				delete(e.bpByAddr, old.runtimeAddr)
			}
			e.restoreBP(old)
		}
		delete(e.fileBPs, key)
		results := make([]BreakpointResult, 0, len(specs))
		var created []*engineBP
		for _, spec := range specs {
			addr, actualLine, ok := e.resolveBreakpoint(file, spec.Line)
			if !ok {
				results = append(results, BreakpointResult{
					Verified: false, Line: spec.Line,
					Message: fmt.Sprintf("no executable code at %s:%d", filepath.Base(file), spec.Line),
				})
				continue
			}
			if existing := e.bpByAddr[addr]; existing != nil {
				if existing.internalEntry || existing.temp {
					results = append(results, BreakpointResult{Verified: true, Line: actualLine})
					continue
				}
				existing.line = spec.Line
				existing.actualLine = actualLine
				existing.condition = spec.Condition
				existing.hitCondition = spec.HitCondition
				existing.logMessage = spec.LogMessage
				existing.hits = 0
				created = append(created, existing)
				results = append(results, BreakpointResult{Verified: true, Line: actualLine})
				continue
			}
			bp, berr := e.createBP(addr, file, spec.Line)
			if berr != nil {
				results = append(results, BreakpointResult{Verified: false, Line: spec.Line, Message: berr.Error()})
				continue
			}
			bp.actualLine = actualLine
			bp.condition = spec.Condition
			bp.hitCondition = spec.HitCondition
			bp.logMessage = spec.LogMessage
			created = append(created, bp)
			results = append(results, BreakpointResult{Verified: true, Line: actualLine})
		}
		e.fileBPs[key] = created
		return results, nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]BreakpointResult), nil
}

func (e *linuxEngine) resolveBreakpoint(file string, line int) (runtimeAddr uint64, actualLine int, ok bool) {
	if line <= 0 {
		return 0, 0, false
	}
	linkPC, actualLine, ok := e.sym.ChooseBreakpointPC(file, line)
	if !ok {
		return 0, 0, false
	}
	if linkPC >= e.preferredBase {
		runtimeAddr = e.runtimeBase + (linkPC - e.preferredBase)
	} else {
		runtimeAddr = e.runtimeBase + linkPC
	}
	return runtimeAddr, actualLine, true
}

func (e *linuxEngine) configurationDone(ctx context.Context) error {
	_, err := e.do(ctx, func() (any, error) {
		e.configured = true
		return nil, nil
	})
	return err
}

func (e *linuxEngine) resume(ctx context.Context, mode goResumeMode, threadID int) error {
	_, err := e.do(ctx, func() (any, error) {
		return nil, e.resumeLocked(mode, threadID)
	})
	return err
}

func (e *linuxEngine) pause(ctx context.Context) error {
	_, err := e.do(ctx, func() (any, error) {
		if e.exited {
			return nil, errors.New("the program has exited")
		}
		if e.stoppedTID > 0 {
			return nil, nil
		}
		e.pauseRequested = true
		if err := syscall.Kill(e.pid, syscall.SIGTRAP); err != nil {
			e.pauseRequested = false
			return nil, err
		}
		return nil, nil
	})
	return err
}

func (e *linuxEngine) goroutineLabel(g binsym.GoGoroutine) string {
	if e.sym == nil || g.PC < e.runtimeBase {
		return "goroutine"
	}
	rva := g.PC - e.runtimeBase
	if rva > 0 {
		rva--
	}
	if rf, ok := e.sym.ResolveImageOffset(rva); ok && rf.Func != "" {
		return rf.Func
	}
	return "goroutine"
}

func (e *linuxEngine) threads(ctx context.Context) ([]ThreadInfo, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.stop != nil && (len(e.goroutines) > 0 || len(e.stop.threads) > 0) {
			out := make([]ThreadInfo, 0, len(e.goroutines)+len(e.stop.threads))
			for _, g := range e.goroutines {
				out = append(out, ThreadInfo{
					ID:   -int(g.ID),
					Name: fmt.Sprintf("[Go %d] %s", g.ID, e.goroutineLabel(g)),
				})
			}
			for i, id := range e.stop.threads {
				name := fmt.Sprintf("Thread %d", id)
				if i == 0 {
					name += " (stopped)"
				}
				out = append(out, ThreadInfo{ID: int(id), Name: name})
			}
			return out, nil
		}
		ids := make([]int, 0, len(e.tmap))
		for id := range e.tmap {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		out := make([]ThreadInfo, 0, len(ids))
		for _, id := range ids {
			out = append(out, ThreadInfo{ID: id, Name: fmt.Sprintf("Thread %d", id)})
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]ThreadInfo), nil
}

func (e *linuxEngine) stackTrace(ctx context.Context, threadID, start, levels int) ([]FrameInfo, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.stop == nil {
			return nil, errors.New("the program is not stopped")
		}
		var frames []*goFrame
		if threadID < 0 {
			frames = e.framesForGoroutine(int64(-threadID))
		} else {
			tid := threadID
			if tid == 0 {
				tid = e.stoppedTID
			}
			frames = e.framesForThread(tid)
		}
		if start < 0 {
			start = 0
		}
		if start > len(frames) {
			return []FrameInfo{}, nil
		}
		end := len(frames)
		if levels > 0 && start+levels < end {
			end = start + levels
		}
		out := make([]FrameInfo, 0, end-start)
		for _, f := range frames[start:end] {
			name := f.funcName
			if name == "" {
				name = fmt.Sprintf("0x%x", f.pc)
			}
			out = append(out, FrameInfo{
				ID: f.id, Name: name, File: f.file, Line: f.line,
				Address: fmt.Sprintf("0x%x", f.pc),
			})
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]FrameInfo), nil
}

func (e *linuxEngine) scopes(ctx context.Context, frameID int) ([]ScopeInfo, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.stop == nil {
			return nil, errors.New("the program is not stopped")
		}
		f := e.stop.frameByID[frameID]
		if f == nil {
			return nil, fmt.Errorf("unknown frame id %d", frameID)
		}
		fv := e.frameVars(f)
		var vars []VariableInfo
		if fv != nil {
			for _, nv := range fv.Locals() {
				if len(vars) >= 64 {
					break
				}
				vars = append(vars, VariableInfo{Name: nv.Name, Value: nv.Value.Display, Type: nv.Value.Type})
			}
		}
		ref := e.stop.nextRef
		e.stop.nextRef++
		e.stop.scopeVars[ref] = vars
		return []ScopeInfo{{Name: "Locals", VariablesReference: ref}}, nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]ScopeInfo), nil
}

func (e *linuxEngine) variables(ctx context.Context, ref, start, count int) ([]VariableInfo, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.stop == nil {
			return []VariableInfo{}, nil
		}
		vars := e.stop.scopeVars[ref]
		if start < 0 {
			start = 0
		}
		if start >= len(vars) {
			return []VariableInfo{}, nil
		}
		end := len(vars)
		if count > 0 && start+count < end {
			end = start + count
		}
		return append([]VariableInfo(nil), vars[start:end]...), nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]VariableInfo), nil
}

func (e *linuxEngine) evaluate(ctx context.Context, expr string, frameID int) (EvalInfo, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.stop == nil {
			return nil, errors.New("the program is not stopped")
		}
		var f *goFrame
		if frameID != 0 {
			f = e.stop.frameByID[frameID]
			if f == nil {
				frames := e.framesForThread(e.stoppedTID)
				if len(frames) > 0 {
					f = frames[0]
				}
			}
		} else {
			frames := e.framesForThread(e.stoppedTID)
			if len(frames) > 0 {
				f = frames[0]
			}
		}
		if f == nil {
			return nil, errors.New("no frame available")
		}
		fv := e.frameVars(f)
		if fv == nil {
			return nil, errors.New("no variable information for this frame")
		}
		v, verr := fv.Eval(expr)
		if verr != nil {
			return nil, verr
		}
		return EvalInfo{Result: v.Display, Type: v.Type}, nil
	})
	if err != nil {
		return EvalInfo{}, err
	}
	return val.(EvalInfo), nil
}

func (e *linuxEngine) setExceptionBreakpoints(ctx context.Context, filters []string) error {
	_, err := e.do(ctx, func() (any, error) {
		e.exceptionFilters = append([]string(nil), filters...)
		return nil, nil
	})
	return err
}

func (e *linuxEngine) disconnect(terminate bool) error {
	if !e.loopStarted {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = e.do(ctx, func() (any, error) {
		if e.attach {
			for tid := range e.tmap {
				_ = unix.PtraceDetach(tid)
			}
			if terminate {
				_ = syscall.Kill(e.pid, syscall.SIGKILL)
			}
		} else if terminate && e.pid > 0 {
			_ = syscall.Kill(e.pid, syscall.SIGKILL)
		}
		e.exitLoop = true
		return nil, nil
	})
	select {
	case <-e.loopDone:
	case <-time.After(2 * time.Second):
	}
	for _, p := range e.outPipes {
		_ = p.Close()
	}
	e.outPipes = nil
	for path, sym := range e.moduleSyms {
		if sym != nil && sym != e.sym {
			sym.Close()
		}
		delete(e.moduleSyms, path)
	}
	return nil
}
