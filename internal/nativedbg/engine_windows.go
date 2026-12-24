//go:build windows && amd64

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
)

type engineCmd struct {
	fn   func() (any, error)
	resp chan cmdResult
}

type cmdResult struct {
	val any
	err error
}

type winThread struct {
	id     uint32
	handle uintptr
	name   string
}

type winEngine struct {
	opts          goEngineStart
	sink          Sink
	sym           *binsym.BinarySymbolizer
	preferredBase uint64
	runtimeBase   uint64
	exePath       string
	attach        bool
	attachPID     int
	processHandle uintptr
	processPID    uint32
	entryRVA      uint64

	cmd      *exec.Cmd
	outPipes []*os.File

	cmds      chan engineCmd
	loopDone  chan struct{}
	ready     chan struct{}
	readyOnce sync.Once
	readyErr  error

	loopStarted bool
	// State owned by the debug loop goroutine.
	tmap             map[uint32]*winThread
	mainThreadID     uint32
	bpByAddr         map[uint64]*engineBP
	fileBPs          map[string][]*engineBP
	modules          []nativeModule
	moduleSyms       map[string]*binsym.BinarySymbolizer
	moduleTried      map[string]bool
	goroutines       []binsym.GoGoroutine
	nextBPID         int
	entryBP          *engineBP
	pendingEvent     *debugEvent
	pendingStatus    uint32
	pendingBP        *engineBP
	bpToReinsert     *engineBP
	step             *stepState
	stop             *stopSnap
	exited           bool
	exitCode         int
	exitLoop         bool
	shuttingDown     bool
	pauseRequested   bool
	attachStartup    bool
	stopped          bool
	started          bool
	configured       bool
	exceptionFilters []string
}

func newGoEngine() (goEngine, error) {
	return &winEngine{
		cmds:        make(chan engineCmd, 32),
		loopDone:    make(chan struct{}),
		ready:       make(chan struct{}),
		tmap:        map[uint32]*winThread{},
		bpByAddr:    map[uint64]*engineBP{},
		fileBPs:     map[string][]*engineBP{},
		moduleSyms:  map[string]*binsym.BinarySymbolizer{},
		moduleTried: map[string]bool{},
	}, nil
}

func (e *winEngine) start(ctx context.Context, opts goEngineStart) error {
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
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: debugOnlyThisProcess | createNewProcessGroup,
		HideWindow:    true,
	}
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

// threadMain runs process creation/attach and the full debug event loop on one
// OS thread. Windows only allows the thread that created the debuggee (or
// attached to it) to call WaitForDebugEvent and ContinueDebugEvent, so this
// goroutine is locked to its OS thread for the lifetime of the session.
func (e *winEngine) threadMain(opts goEngineStart, outW, errW *os.File) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(e.loopDone)
	if opts.attachPID > 0 {
		if err := e.attachInThread(opts); err != nil {
			if outW != nil {
				_ = outW.Close()
			}
			if errW != nil {
				_ = errW.Close()
			}
			e.signalReady(err)
			return
		}
		e.loop()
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
	if debugLog {
		fmt.Fprintf(os.Stderr, "[dbg] started pid=%d flags=0x%x\n", e.cmd.Process.Pid, e.cmd.SysProcAttr.CreationFlags)
	}
	if len(e.outPipes) >= 2 {
		go e.pumpPipe(e.outPipes[0], "stdout")
		go e.pumpPipe(e.outPipes[1], "stderr")
	}
	go func() {
		werr := e.cmd.Wait()
		if debugLog {
			fmt.Fprintf(os.Stderr, "[dbg] cmd.Wait returned: %v\n", werr)
		}
	}()
	e.loop()
}

func (e *winEngine) attachInThread(opts goEngineStart) error {
	e.attach = true
	e.attachPID = opts.attachPID
	e.exePath = opts.attachExe
	e.attachStartup = true
	h, err := openProcess(uint32(opts.attachPID), processAllAccess)
	if err != nil {
		return fmt.Errorf("opening process %d: %w", opts.attachPID, err)
	}
	e.processHandle = h
	e.processPID = uint32(opts.attachPID)
	debugSetKillOnExit(false)
	if err := debugActiveProcess(uint32(opts.attachPID)); err != nil {
		closeHandle(h)
		e.processHandle = 0
		return fmt.Errorf("attaching to process %d: %w", opts.attachPID, err)
	}
	return nil
}

func (e *winEngine) startAttach(ctx context.Context, opts goEngineStart) error {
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

func (e *winEngine) pumpPipe(f *os.File, category string) {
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

func (e *winEngine) signalReady(err error) {
	e.readyOnce.Do(func() {
		e.readyErr = err
		close(e.ready)
	})
}

func (e *winEngine) do(ctx context.Context, fn func() (any, error)) (any, error) {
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

func (e *winEngine) loop() {
	for {
		if e.exitLoop {
			return
		}
		if e.exited {
			cmd := <-e.cmds
			e.execCmd(cmd)
			continue
		}
		if e.stopped {
			cmd := <-e.cmds
			e.execCmd(cmd)
			continue
		}
		// Drain commands queued while running before waiting for events.
		select {
		case cmd := <-e.cmds:
			e.execCmd(cmd)
			continue
		default:
		}
		var ev debugEvent
		ok, err := waitForDebugEvent(&ev, 100)
		if err != nil {
			if debugLog {
				fmt.Fprintf(os.Stderr, "[dbg] waitForDebugEvent err: %v\n", err)
			}
			if e.shuttingDown {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if !ok {
			continue
		}
		e.handleEvent(&ev)
	}
}

func (e *winEngine) execCmd(cmd engineCmd) {
	val, err := cmd.fn()
	select {
	case cmd.resp <- cmdResult{val: val, err: err}:
	default:
	}
}

func (e *winEngine) continueEvent(ev *debugEvent, status uint32) {
	if debugLog {
		fmt.Fprintf(os.Stderr, "[dbg] continueEvent code=%d pid=%d tid=%d status=0x%x\n", ev.Code, ev.Pid, ev.Tid, status)
	}
	if err := continueDebugEvent(ev.Pid, ev.Tid, status); err != nil && debugLog {
		fmt.Fprintf(os.Stderr, "[dbg] continueEvent err: %v\n", err)
	}
}

func (e *winEngine) handleEvent(ev *debugEvent) {
	switch ev.Code {
	case 3: // CREATE_PROCESS_DEBUG_EVENT
		hFile, hProc, hThread, base := ev.createProcess()
		if hFile != 0 {
			closeHandle(uintptr(hFile))
		}
		if e.processHandle == 0 {
			e.processHandle = uintptr(hProc)
		} else if hProc != 0 {
			closeHandle(uintptr(hProc))
		}
		if e.processHandle == 0 {
			if h, err := openProcess(ev.Pid, processAllAccess); err == nil {
				e.processHandle = h
			}
		}
		e.processPID = ev.Pid
		e.runtimeBase = base
		e.mainThreadID = ev.Tid
		th := e.tmap[ev.Tid]
		if th == nil {
			th = &winThread{id: ev.Tid}
			e.tmap[ev.Tid] = th
		}
		if hThread != 0 {
			th.handle = uintptr(hThread)
		} else if th.handle == 0 {
			if h, err := openThread(ev.Tid, threadAllAccess); err == nil {
				th.handle = h
			}
		}
		e.continueEvent(ev, dbgContinue)
	case 6: // LOAD_DLL_DEBUG_EVENT
		hFile, _ := ev.loadDLL()
		if hFile != 0 {
			closeHandle(uintptr(hFile))
		}
		e.continueEvent(ev, dbgContinue)
	case 2: // CREATE_THREAD_DEBUG_EVENT
		h := ev.createThread()
		th := e.tmap[ev.Tid]
		if th == nil {
			th = &winThread{id: ev.Tid}
			e.tmap[ev.Tid] = th
		}
		if h != 0 {
			th.handle = uintptr(h)
		} else if th.handle == 0 {
			if oh, err := openThread(ev.Tid, threadAllAccess); err == nil {
				th.handle = oh
			}
		}
		e.continueEvent(ev, dbgContinue)
	case 4: // EXIT_THREAD_DEBUG_EVENT
		if th := e.tmap[ev.Tid]; th != nil {
			if th.handle != 0 {
				closeHandle(th.handle)
				th.handle = 0
			}
			delete(e.tmap, ev.Tid)
		}
		e.continueEvent(ev, dbgContinue)
	case 8: // OUTPUT_DEBUG_STRING_EVENT
		addr, unicode, length := ev.outputDebugString()
		if length > 0 && length <= 1<<20 {
			if b, err := readProcessMemory(e.processHandle, addr, length); err == nil {
				text := string(b)
				if unicode {
					text = decodeUTF16(b)
				}
				if e.sink != nil {
					e.sink.Output(text, "stdout")
				}
			}
		}
		e.continueEvent(ev, dbgContinue)
	case 5: // EXIT_PROCESS_DEBUG_EVENT
		code := int(ev.exitProcessCode())
		e.continueEvent(ev, dbgContinue)
		e.onExit(code)
	case 1: // EXCEPTION_DEBUG_EVENT
		e.handleException(ev)
	default:
		e.continueEvent(ev, dbgContinue)
	}
}

func (e *winEngine) threadHandle(tid uint32) (uintptr, error) {
	if th := e.tmap[tid]; th != nil {
		if th.handle != 0 {
			return th.handle, nil
		}
		if h, err := openThread(tid, threadAllAccess); err == nil {
			th.handle = h
			return h, nil
		} else {
			return 0, err
		}
	}
	h, err := openThread(tid, threadAllAccess)
	if err != nil {
		return 0, err
	}
	e.tmap[tid] = &winThread{id: tid, handle: h}
	return h, nil
}

func (e *winEngine) getContext(tid uint32) (*winContext, error) {
	th, err := e.threadHandle(tid)
	if err != nil {
		return nil, err
	}
	ctx := newWinContext()
	if err := ctx.getThreadContext(th); err != nil {
		return nil, err
	}
	return ctx, nil
}

func (e *winEngine) setContext(tid uint32, ctx *winContext) error {
	th, err := e.threadHandle(tid)
	if err != nil {
		return err
	}
	return ctx.setThreadContext(th)
}

func (e *winEngine) readMem(addr uint64, n int) ([]byte, bool) {
	if e.processHandle == 0 || n <= 0 {
		return nil, false
	}
	b, err := readProcessMemory(e.processHandle, addr, n)
	if err != nil || len(b) != n {
		return nil, false
	}
	return b, true
}

func (e *winEngine) readU64(addr uint64) (uint64, bool) {
	b, ok := e.readMem(addr, 8)
	if !ok {
		return 0, false
	}
	return binary.LittleEndian.Uint64(b), true
}

func (e *winEngine) inMainModule(pc uint64) bool {
	if e.runtimeBase == 0 || pc < e.runtimeBase {
		return false
	}
	return e.sym.IsCodeRVA(pc - e.runtimeBase)
}

func (e *winEngine) handleException(ev *debugEvent) {
	code := ev.exceptionCode()
	if code == exceptionBreakpoint {
		ctx, err := e.getContext(ev.Tid)
		if err != nil {
			e.continueEvent(ev, dbgContinue)
			return
		}
		rip := ctx.u64(ctxRip)
		bp := e.findBPAtOrBefore(ev.exceptionAddr(), rip)
		if bp != nil {
			if debugLog {
				fmt.Fprintf(os.Stderr, "[dbg] bp hit code=%d pid=%d tid=%d exc=0x%x rip=0x%x internal=%v\n", ev.Code, ev.Pid, ev.Tid, ev.exceptionAddr(), rip, bp.internalEntry)
			}
			e.handleBreakpointHit(ev, ctx, bp)
			return
		}
		if e.attach && e.attachStartup {
			e.attachStartup = false
			e.enterStop(ev, dbgContinue, ev.Tid, "pause", "Paused", "Attached to process")
			return
		}
		if !e.attach && !e.started {
			if e.entryBP == nil {
				if err := e.installEntryBP(); err != nil {
					e.signalReady(fmt.Errorf("setting entry breakpoint: %w", err))
				}
			}
			e.continueEvent(ev, dbgContinue)
			return
		}
		if e.pauseRequested {
			e.pauseRequested = false
			e.enterStop(ev, dbgContinue, ev.Tid, "pause", "Paused", "Paused by request")
			return
		}
		// A breakpoint instruction not installed by us (for example
		// runtime.Breakpoint or DebugBreakProcess racing a timeout).
		e.pauseRequested = false
		e.enterStop(ev, dbgContinue, ev.Tid, "pause", "Paused", "Breakpoint instruction")
		return
	}
	if code == exceptionSingleStep {
		e.handleSingleStep(ev)
		return
	}
	if ev.firstChance() {
		// Let the process's own handlers (including Go's runtime) run.
		e.continueEvent(ev, dbgExceptionNotHandled)
		return
	}
	desc := describeExceptionCode(code, ev.exceptionAddr(), ev.exceptionParams())
	e.enterStop(ev, dbgExceptionNotHandled, ev.Tid, "exception", desc, desc)
}

func (e *winEngine) findBPAtOrBefore(exceptionAddr, rip uint64) *engineBP {
	if bp := e.bpByAddr[exceptionAddr]; bp != nil {
		return bp
	}
	if rip > 0 {
		if bp := e.bpByAddr[rip-1]; bp != nil {
			return bp
		}
	}
	if bp := e.bpByAddr[rip]; bp != nil {
		return bp
	}
	return nil
}

func (e *winEngine) installEntryBP() error {
	addr := e.runtimeBase + e.entryRVA
	if e.entryRVA == 0 {
		return errors.New("binary has no entry point")
	}
	bp, err := e.createBP(addr, "entry", 0)
	if err != nil {
		return err
	}
	bp.internalEntry = true
	e.entryBP = bp
	return nil
}

func (e *winEngine) createBP(addr uint64, file string, line int) (*engineBP, error) {
	if existing := e.bpByAddr[addr]; existing != nil {
		return existing, nil
	}
	orig, err := readProcessMemory(e.processHandle, addr, 1)
	if err != nil || len(orig) != 1 {
		return nil, fmt.Errorf("reading code at 0x%x: %w", addr, err)
	}
	if err := writeProcessMemory(e.processHandle, addr, []byte{0xCC}); err != nil {
		return nil, fmt.Errorf("writing breakpoint at 0x%x: %w", addr, err)
	}
	flushInstructionCache(e.processHandle, addr, 1)
	e.nextBPID++
	bp := &engineBP{
		id: e.nextBPID, file: file, line: line, runtimeAddr: addr,
		origByte: orig[0], written: true,
	}
	e.bpByAddr[addr] = bp
	return bp, nil
}

func (e *winEngine) addTempBP(addr uint64) (*engineBP, error) {
	if existing := e.bpByAddr[addr]; existing != nil {
		return existing, nil
	}
	orig, err := readProcessMemory(e.processHandle, addr, 1)
	if err != nil || len(orig) != 1 {
		return nil, fmt.Errorf("reading code at 0x%x: %w", addr, err)
	}
	if orig[0] == 0xCC {
		return nil, errors.New("address already holds an int3 instruction")
	}
	if err := writeProcessMemory(e.processHandle, addr, []byte{0xCC}); err != nil {
		return nil, err
	}
	flushInstructionCache(e.processHandle, addr, 1)
	e.nextBPID++
	bp := &engineBP{
		id: e.nextBPID, runtimeAddr: addr, origByte: orig[0],
		written: true, temp: true, removeAfterStep: true,
	}
	e.bpByAddr[addr] = bp
	return bp, nil
}

func (e *winEngine) handleBreakpointHit(ev *debugEvent, ctx *winContext, bp *engineBP) {
	e.pauseRequested = false
	// Rewind RIP to the breakpoint instruction and restore the original byte
	// so the instruction can execute on resume.
	ctx.setU64(ctxRip, bp.runtimeAddr)
	ctx.setEflags(ctx.eflags() &^ (singleStepFlag | resumeFlag))
	th, _ := e.threadHandle(ev.Tid)
	if serr := ctx.setThreadContext(th); serr != nil && debugLog {
		fmt.Fprintf(os.Stderr, "[dbg] setThreadContext at bp failed: %v\n", serr)
	}
	if bp.written {
		if werr := writeProcessMemory(e.processHandle, bp.runtimeAddr, []byte{bp.origByte}); werr != nil && debugLog {
			fmt.Fprintf(os.Stderr, "[dbg] restore byte failed: %v\n", werr)
		}
		flushInstructionCache(e.processHandle, bp.runtimeAddr, 1)
		bp.written = false
	}
	e.pendingBP = bp

	if bp.internalEntry {
		e.pendingEvent = cloneEvent(ev)
		e.pendingStatus = dbgContinue
		e.enterStop(ev, dbgContinue, ev.Tid, "entry", "Paused on entry", "The program stopped at its entry point.")
		e.pendingBP = bp
		return
	}
	if bp.temp {
		delete(e.bpByAddr, bp.runtimeAddr)
		bp.removeAfterStep = true
		e.step = nil
		e.pendingEvent = cloneEvent(ev)
		e.pendingStatus = dbgContinue
		e.enterStop(ev, dbgContinue, ev.Tid, "step", "Paused", "Step completed.")
		e.pendingBP = bp
		return
	}
	// User breakpoint.
	bp.hits++
	if !matchHitCondition(bp.hitCondition, bp.hits) {
		e.autoContinueFromBP(ev, ctx, bp)
		return
	}
	frame := e.frameAtContext(ev.Tid, ctx, bp.runtimeAddr)
	if strings.TrimSpace(bp.condition) != "" {
		fv := e.frameVars(frame)
		if fv == nil {
			e.autoContinueFromBP(ev, ctx, bp)
			return
		}
		val, err := fv.Eval(bp.condition)
		if debugLog {
			fmt.Fprintf(os.Stderr, "[dbg] condition %q at %s:%d -> %+v err=%v\n", bp.condition, filepath.Base(bp.file), bp.actualLine, val, err)
		}
		if err != nil {
			e.pendingEvent = cloneEvent(ev)
			e.pendingStatus = dbgContinue
			e.enterStop(ev, dbgContinue, ev.Tid, "breakpoint", "Paused on breakpoint", "Breakpoint condition error: "+err.Error())
			e.pendingBP = bp
			return
		}
		if !val.Truthy() {
			e.autoContinueFromBP(ev, ctx, bp)
			return
		}
	}
	if strings.TrimSpace(bp.logMessage) != "" {
		msg := renderLogMessage(bp.logMessage, func(expr string) (string, error) {
			fr := e.frameAtContext(ev.Tid, ctx, bp.runtimeAddr)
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
		e.autoContinueFromBP(ev, ctx, bp)
		return
	}
	e.pendingEvent = cloneEvent(ev)
	e.pendingStatus = dbgContinue
	desc := fmt.Sprintf("Breakpoint hit at %s:%d", filepath.Base(bp.file), bp.line)
	if bp.actualLine > 0 && bp.actualLine != bp.line {
		desc = fmt.Sprintf("Breakpoint hit at %s:%d", filepath.Base(bp.file), bp.actualLine)
	}
	e.enterStop(ev, dbgContinue, ev.Tid, "breakpoint", desc, "")
	e.pendingBP = bp
}

// autoContinueFromBP executes the instruction under a breakpoint with the
// trap flag and then resumes without stopping (used for logpoints and false
// conditions).
func (e *winEngine) autoContinueFromBP(ev *debugEvent, ctx *winContext, bp *engineBP) {
	e.step = &stepState{mode: goResumeContinue, autoContinue: true}
	if bp.removeAfterStep {
		e.bpToReinsert = nil
	} else {
		e.bpToReinsert = bp
	}
	e.pendingBP = nil
	ctx.setEflags(ctx.eflags() | singleStepFlag)
	if th, err := e.threadHandle(ev.Tid); err == nil {
		_ = ctx.setThreadContext(th)
	}
	e.continueEvent(ev, dbgContinue)
}

func (e *winEngine) handleSingleStep(ev *debugEvent) {
	ctx, err := e.getContext(ev.Tid)
	if err != nil {
		e.continueEvent(ev, dbgContinue)
		return
	}
	ctx.setEflags(ctx.eflags() &^ (singleStepFlag | resumeFlag))
	if bp := e.bpToReinsert; bp != nil {
		e.bpToReinsert = nil
		if bp.removeAfterStep {
			delete(e.bpByAddr, bp.runtimeAddr)
		} else if e.bpByAddr[bp.runtimeAddr] == bp && !bp.written {
			if err := writeProcessMemory(e.processHandle, bp.runtimeAddr, []byte{0xCC}); err == nil {
				flushInstructionCache(e.processHandle, bp.runtimeAddr, 1)
				bp.written = true
			}
		}
	}
	if th, terr := e.threadHandle(ev.Tid); terr == nil {
		_ = ctx.setThreadContext(th)
	}
	st := e.step
	if st == nil {
		e.continueEvent(ev, dbgContinue)
		return
	}
	if st.autoContinue {
		e.step = nil
		e.continueEvent(ev, dbgContinue)
		return
	}
	info := e.locationAt(ctx.u64(ctxRip))
	rsp := ctx.u64(ctxRsp)
	switch st.mode {
	case goResumeContinue:
		e.step = nil
		e.continueEvent(ev, dbgContinue)
	case goResumeStepIn:
		if info.line > 0 && (info.line != st.line || !samePathText(info.file, st.file)) {
			e.finishStepStop(ev, ctx, ev.Tid)
			return
		}
		if info.line == 0 && info.funcName != st.funcName && info.funcName != "" {
			e.finishStepStop(ev, ctx, ev.Tid)
			return
		}
		e.singleStepAgain(ev, ctx, st)
	case goResumeNext:
		if st.returnBP != nil {
			// Step was armed to run to a return-address breakpoint after
			// stepping off a breakpoint or call.
			e.continueEvent(ev, dbgContinue)
			return
		}
		if info.funcName != "" && info.funcName != st.funcName && rsp < st.startRSP {
			// We entered a callee: skip it via a temporary breakpoint at
			// the return address at [RSP].
			if ret, ok := e.readU64(rsp); ok && ret != 0 && e.inMainModule(ret) {
				if retBP, berr := e.addTempBP(ret); berr == nil {
					st.returnAddr = ret
					st.returnBP = retBP
					e.step = st
					e.continueEvent(ev, dbgContinue)
					return
				}
			}
		}
		if info.line > 0 && (info.line != st.line || !samePathText(info.file, st.file)) && (info.funcName == st.funcName || rsp >= st.startRSP) {
			e.finishStepStop(ev, ctx, ev.Tid)
			return
		}
		e.singleStepAgain(ev, ctx, st)
	case goResumeStepOut:
		if st.returnBP != nil {
			e.continueEvent(ev, dbgContinue)
			return
		}
		if info.line > 0 && rsp > st.startRSP && info.funcName != st.funcName {
			e.finishStepStop(ev, ctx, ev.Tid)
			return
		}
		e.singleStepAgain(ev, ctx, st)
	}
}

func (e *winEngine) singleStepAgain(ev *debugEvent, ctx *winContext, st *stepState) {
	ctx.setEflags(ctx.eflags() | singleStepFlag)
	if th, err := e.threadHandle(ev.Tid); err == nil {
		_ = ctx.setThreadContext(th)
	}
	e.step = st
	e.continueEvent(ev, dbgContinue)
}

func (e *winEngine) finishStepStop(ev *debugEvent, ctx *winContext, tid uint32) {
	e.step = nil
	e.pendingEvent = cloneEvent(ev)
	e.pendingStatus = dbgContinue
	e.pendingBP = nil
	e.enterStop(ev, dbgContinue, tid, "step", "Paused", "Step completed.")
}

func (e *winEngine) locationAt(pc uint64) locInfo {
	if pc < e.runtimeBase {
		return locInfo{}
	}
	rf, ok := e.sym.ResolveImageOffset(pc - e.runtimeBase)
	if !ok {
		return locInfo{}
	}
	return locInfo{funcName: rf.Func, file: rf.File, line: rf.Line}
}

func (e *winEngine) refreshGoroutines() {
	if e.sym == nil || e.runtimeBase == 0 {
		e.goroutines = nil
		return
	}
	e.goroutines = e.sym.GoGoroutines(e.runtimeBase, e.preferredBase, e.readMem)
}

func (e *winEngine) refreshModules() {
	mods, err := listProcessModules(e.processPID)
	if err != nil || len(mods) == 0 {
		return
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].base < mods[j].base })
	e.modules = mods
}

func (e *winEngine) moduleForPC(pc uint64) (nativeModule, *binsym.BinarySymbolizer, uint64, bool) {
	for _, m := range e.modules {
		if m.size > 0 && pc >= m.base && pc < m.base+m.size {
			if m.base == e.runtimeBase {
				return m, e.sym, pc - m.base, true
			}
			if !e.moduleTried[m.path] {
				e.moduleTried[m.path] = true
				if sym, err := binsym.OpenBinarySymbolizer(m.path); err == nil {
					e.moduleSyms[m.path] = sym
				}
			}
			return m, e.moduleSyms[m.path], pc - m.base, true
		}
	}
	if e.sym != nil && e.runtimeBase != 0 && pc >= e.runtimeBase && e.sym.IsCodeRVA(pc-e.runtimeBase) {
		return nativeModule{base: e.runtimeBase, path: e.exePath}, e.sym, pc - e.runtimeBase, true
	}
	return nativeModule{}, nil, 0, false
}

func (e *winEngine) knownPC(pc uint64) bool {
	if pc == 0 {
		return false
	}
	for _, m := range e.modules {
		if m.size > 0 && pc >= m.base && pc < m.base+m.size {
			return true
		}
	}
	if len(e.modules) == 0 {
		return e.inMainModule(pc)
	}
	return false
}

func (e *winEngine) enterStop(ev *debugEvent, status uint32, tid uint32, reason, desc, text string) {
	e.refreshModules()
	e.refreshGoroutines()
	if e.pendingEvent == nil {
		e.pendingEvent = cloneEvent(ev)
	}
	e.pendingStatus = status
	e.stopped = true
	e.step = nil
	e.stop = &stopSnap{
		threadID: tid, reason: reason, description: desc, text: text,
		frames:    map[uint32][]*goFrame{},
		goFrames:  map[int64][]*goFrame{},
		frameByID: map[int]*goFrame{},
		scopeVars: map[int][]VariableInfo{},
		nextRef:   1,
	}
	ids := make([]uint32, 0, len(e.tmap))
	for id := range e.tmap {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	ordered := make([]uint32, 0, len(ids))
	ordered = append(ordered, tid)
	for _, id := range ids {
		if id != tid {
			ordered = append(ordered, id)
		}
	}
	e.stop.threads = ordered
	if e.sink != nil {
		e.sink.Stopped(reason, int(tid), desc, text)
	}
	if !e.started {
		e.started = true
		e.signalReady(nil)
	}
}

func cloneEvent(ev *debugEvent) *debugEvent {
	c := *ev
	return &c
}

func (e *winEngine) onExit(code int) {
	e.exited = true
	e.exitCode = code
	e.stopped = false
	e.pendingEvent = nil
	e.pendingBP = nil
	e.bpToReinsert = nil
	e.step = nil
	for _, th := range e.tmap {
		if th.handle != 0 {
			closeHandle(th.handle)
			th.handle = 0
		}
	}
	e.tmap = map[uint32]*winThread{}
	if e.sink != nil {
		e.sink.Exited(code)
		e.sink.Terminated()
	}
	if !e.started {
		e.started = true
		e.signalReady(fmt.Errorf("debuggee exited before reaching its entry point (exit code %d)", code))
	}
}

func (e *winEngine) resumeLocked(mode goResumeMode, threadID int) error {
	if e.exited {
		return errors.New("the program has exited")
	}
	if !e.stopped {
		return errors.New("the program is already running")
	}
	tid := uint32(threadID)
	if tid == 0 || e.tmap[tid] == nil {
		if e.pendingEvent != nil && e.pendingEvent.Tid != 0 {
			tid = e.pendingEvent.Tid
		}
	}
	ctx, err := e.getContext(tid)
	if err != nil {
		return fmt.Errorf("reading thread context for %d: %w", tid, err)
	}
	st := &stepState{mode: mode, file: "", line: 0}
	info := e.locationAt(ctx.u64(ctxRip))
	st.funcName = info.funcName
	st.file = info.file
	st.line = info.line
	st.startRSP = ctx.u64(ctxRsp)

	if e.pendingBP != nil {
		bp := e.pendingBP
		e.pendingBP = nil
		if bp.removeAfterStep {
			e.bpToReinsert = nil
		} else {
			e.bpToReinsert = bp
		}
		if mode == goResumeStepOut {
			if ret, ok := e.returnAddressFromContext(ctx); ok {
				if rbp, berr := e.addTempBP(ret); berr == nil {
					st.returnAddr = ret
					st.returnBP = rbp
				}
			}
		}
		e.step = st
		ctx.setEflags(ctx.eflags() | singleStepFlag)
		if err := e.setContext(tid, ctx); err != nil {
			return err
		}
		ev := e.pendingEvent
		e.pendingEvent = nil
		e.stopped = false
		e.stop = nil
		status := e.pendingStatus
		if status == 0 {
			status = dbgContinue
		}
		if debugLog {
			fmt.Fprintf(os.Stderr, "[dbg] resumeLocked pendingBP pid=%d tid=%d status=0x%x\n", ev.Pid, ev.Tid, status)
		}
		if cerr := continueDebugEvent(ev.Pid, ev.Tid, status); cerr != nil {
			return fmt.Errorf("continuing debug event pid=%d tid=%d status=0x%x: %w", ev.Pid, ev.Tid, status, cerr)
		}
		return nil
	}

	ev := e.pendingEvent
	status := e.pendingStatus
	if status == 0 {
		status = dbgContinue
	}
	if mode == goResumeContinue {
		e.step = nil
		e.pendingEvent = nil
		e.stopped = false
		e.stop = nil
		if cerr := continueDebugEvent(ev.Pid, ev.Tid, status); cerr != nil {
			return fmt.Errorf("continuing debug event pid=%d tid=%d status=0x%x: %w", ev.Pid, ev.Tid, status, cerr)
		}
		return nil
	}
	if mode == goResumeStepOut {
		if ret, ok := e.returnAddressFromContext(ctx); ok {
			if bp, berr := e.addTempBP(ret); berr == nil {
				st.returnAddr = ret
				st.returnBP = bp
				e.step = st
				e.pendingEvent = nil
				e.stopped = false
				e.stop = nil
				if cerr := continueDebugEvent(ev.Pid, ev.Tid, dbgContinue); cerr != nil {
					return fmt.Errorf("continuing debug event pid=%d tid=%d: %w", ev.Pid, ev.Tid, cerr)
				}
				return nil
			}
		}
	}
	st.single = true
	e.step = st
	ctx.setEflags(ctx.eflags() | singleStepFlag)
	if err := e.setContext(tid, ctx); err != nil {
		return err
	}
	e.pendingEvent = nil
	e.stopped = false
	e.stop = nil
	if cerr := continueDebugEvent(ev.Pid, ev.Tid, dbgContinue); cerr != nil {
		return fmt.Errorf("continuing debug event pid=%d tid=%d: %w", ev.Pid, ev.Tid, cerr)
	}
	return nil
}

func (e *winEngine) returnAddressFromContext(ctx *winContext) (uint64, bool) {
	rip := ctx.u64(ctxRip)
	rsp := ctx.u64(ctxRsp)
	rbp := ctx.u64(ctxRbp)
	if rip >= e.runtimeBase {
		if ret, callerRSP, _, _, ok := e.sym.UnwindX64RVA(rip-e.runtimeBase, rsp, rbp, e.readMem); ok && ret != 0 && e.inMainModule(ret) && callerRSP != 0 {
			return ret, true
		}
	}
	if rbp != 0 {
		if ret, ok := e.readU64(rbp + 8); ok && ret != 0 && e.inMainModule(ret) {
			return ret, true
		}
	}
	if ret, ok := e.readU64(rsp); ok && ret != 0 && e.inMainModule(ret) {
		return ret, true
	}
	return 0, false
}

// --- frame construction and variables ---

func (e *winEngine) frameAtContext(tid uint32, ctx *winContext, pc uint64) *goFrame {
	lookupPC := pc
	rf, _ := e.sym.ResolveImageOffset(pc - e.runtimeBase)
	regs := ctxRegs(ctx)
	rsp := ctx.u64(ctxRsp)
	rbp := ctx.u64(ctxRbp)
	cfa := rbp + 16
	if rbp == 0 {
		cfa = rsp
	}
	if _, _, _, uCFA, ok := e.sym.UnwindX64RVA(pc-e.runtimeBase, rsp, rbp, e.readMem); ok {
		cfa = uCFA
	}
	f := &goFrame{
		pc: pc, linkPC: e.preferredBase + (pc - e.runtimeBase),
		rsp: rsp, rbp: rbp, cfa: cfa, regs: regs,
		funcName: rf.Func, file: rf.File, line: rf.Line,
		threadID: tid, mainSym: true, sym: e.sym,
	}
	if lookupPC != pc && lookupPC >= e.runtimeBase {
		if r2, ok := e.sym.ResolveImageOffset(lookupPC - e.runtimeBase); ok {
			f.funcName, f.file, f.line = r2.Func, r2.File, r2.Line
		}
	}
	return f
}

func ctxRegs(ctx *winContext) map[int]uint64 {
	return map[int]uint64{
		0:  ctx.u64(ctxRax),
		1:  ctx.u64(ctxRdx),
		2:  ctx.u64(ctxRcx),
		3:  ctx.u64(ctxRbx),
		4:  ctx.u64(ctxRsi),
		5:  ctx.u64(ctxRdi),
		6:  ctx.u64(ctxRbp),
		7:  ctx.u64(ctxRsp),
		8:  ctx.u64(ctxR8),
		9:  ctx.u64(ctxR9),
		10: ctx.u64(ctxR10),
		11: ctx.u64(ctxR11),
		12: ctx.u64(ctxR12),
		13: ctx.u64(ctxR13),
		14: ctx.u64(ctxR14),
		15: ctx.u64(ctxR15),
		16: ctx.u64(ctxRip),
	}
}

func (e *winEngine) frameVars(f *goFrame) *binsym.FrameVars {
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

func (e *winEngine) framesForThread(tid uint32) []*goFrame {
	if e.stop == nil || e.exited {
		return nil
	}
	if cached, ok := e.stop.frames[tid]; ok {
		return cached
	}
	ctx, err := e.getContext(tid)
	if err != nil {
		if debugLog {
			fmt.Fprintf(os.Stderr, "[dbg] framesForThread getContext(%d) failed: %v\n", tid, err)
		}
		e.stop.frames[tid] = nil
		return nil
	}
	pc := ctx.u64(ctxRip)
	rsp := ctx.u64(ctxRsp)
	rbp := ctx.u64(ctxRbp)
	frames := e.walkFrames(pc, rsp, rbp, ctxRegs(ctx), false, int(tid))
	e.stop.frames[tid] = frames
	return frames
}

func (e *winEngine) framesForGoroutine(goid int64) []*goFrame {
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
	regs := map[int]uint64{6: g.BP, 7: g.SP}
	frames := e.walkFrames(g.PC, g.SP, g.BP, regs, true, 0)
	e.stop.goFrames[goid] = frames
	return frames
}

func (e *winEngine) walkFrames(pc, rsp, rbp uint64, regs map[int]uint64, topReturn bool, threadID int) []*goFrame {
	var frames []*goFrame
	seen := map[uint64]bool{}
	for idx := 0; idx < 64; idx++ {
		if pc == 0 || seen[pc] {
			break
		}
		seen[pc] = true
		mod, sym, rva, modOK := e.moduleForPC(pc)
		if !modOK || sym == nil {
			if idx == 0 {
				e.stop.nextFrameID++
				name := fmt.Sprintf("0x%x", pc)
				if modOK && mod.size > 0 {
					name = fmt.Sprintf("%s+0x%x", filepath.Base(mod.path), rva)
				}
				f := &goFrame{
					id: e.stop.nextFrameID, pc: pc, rsp: rsp, rbp: rbp,
					cfa: rbp + 16, regs: regs, threadID: uint32(threadID),
					funcName: name,
				}
				if f.cfa == 16 {
					f.cfa = rsp
				}
				e.stop.frameByID[f.id] = f
				frames = append(frames, f)
			}
			break
		}
		isMain := sym == e.sym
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
		rf, rfOK := sym.ResolveImageOffset(lookupRVA)
		funcName, file, line := rf.Func, rf.File, rf.Line
		if !rfOK {
			if idx == 0 && isMain {
				break
			}
			funcName = fmt.Sprintf("%s+0x%x", filepath.Base(mod.path), lookupRVA)
		} else if !isMain && funcName != "" && !strings.Contains(funcName, "!") {
			funcName = filepath.Base(mod.path) + "!" + funcName
		}
		e.stop.nextFrameID++
		linkPC := sym.ImageBase + rva
		f := &goFrame{
			id: e.stop.nextFrameID, pc: pc, linkPC: linkPC,
			rsp: rsp, rbp: rbp, regs: regs, threadID: uint32(threadID),
			funcName: funcName, file: file, line: line,
			mainSym: isMain, sym: sym,
		}
		cfa := uint64(0)
		nextPC, nextRSP, nextRBP := uint64(0), uint64(0), uint64(0)
		haveNext := false
		if ret, callerRSP, callerRBP, uCFA, ok := sym.UnwindX64RVA(unwindRVA, rsp, rbp, e.readMem); ok && ret != 0 && e.knownPC(ret) {
			cfa = uCFA
			nextPC, nextRSP, nextRBP = ret, callerRSP, callerRBP
			haveNext = true
		} else if rbp != 0 {
			if saved, ok1 := e.readU64(rbp); ok1 {
				if ret, ok2 := e.readU64(rbp + 8); ok2 && ret != 0 && e.knownPC(ret) && saved > rbp {
					cfa = rbp + 16
					nextPC, nextRSP, nextRBP = ret, rbp+16, saved
					haveNext = true
				}
			}
		}
		if !haveNext && (rbp == 0 || !sym.HasUnwindInfo()) {
			// Leaf function or system syscall stub without .pdata: the
			// return address is at the top of the stack.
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
		if debugLog {
			fmt.Fprintf(os.Stderr, "[dbg] frame tid=%d idx=%d pc=%x fn=%s file=%s line=%d\n", threadID, idx, pc, funcName, file, line)
		}
		e.stop.frameByID[f.id] = f
		frames = append(frames, f)
		if !haveNext {
			break
		}
		pc, rsp, rbp = nextPC, nextRSP, nextRBP
		regs = map[int]uint64{6: rbp, 7: rsp}
	}
	return frames
}

// --- backend method implementations ---

func (e *winEngine) setBreakpoints(ctx context.Context, file string, specs []goBPSpec) ([]BreakpointResult, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.exited {
			return nil, errors.New("the program has exited")
		}
		key := strings.ToLower(filepath.Clean(file))
		// Remove previous breakpoints in this file.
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
			if old.written {
				_ = writeProcessMemory(e.processHandle, old.runtimeAddr, []byte{old.origByte})
				flushInstructionCache(e.processHandle, old.runtimeAddr, 1)
				old.written = false
			}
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
			if bp.internalEntry || bp.temp {
				// Address collided with an internal breakpoint; avoid
				// corrupting it.
				results = append(results, BreakpointResult{Verified: true, Line: actualLine})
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

func (e *winEngine) resolveBreakpoint(file string, line int) (runtimeAddr uint64, actualLine int, ok bool) {
	if line <= 0 {
		return 0, 0, false
	}
	linkPC, actualLine, ok := e.sym.ChooseBreakpointPC(file, line)
	if debugLog {
		fmt.Fprintf(os.Stderr, "[dbg] resolve %s:%d -> line=%d link=0x%x ok=%v\n", filepath.Base(file), line, actualLine, linkPC, ok)
	}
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

func (e *winEngine) configurationDone(ctx context.Context) error {
	_, err := e.do(ctx, func() (any, error) {
		e.configured = true
		return nil, nil
	})
	return err
}

func (e *winEngine) resume(ctx context.Context, mode goResumeMode, threadID int) error {
	_, err := e.do(ctx, func() (any, error) {
		return nil, e.resumeLocked(mode, threadID)
	})
	return err
}

func (e *winEngine) pause(ctx context.Context) error {
	_, err := e.do(ctx, func() (any, error) {
		if e.exited {
			return nil, errors.New("the program has exited")
		}
		if e.stopped {
			return nil, nil
		}
		e.pauseRequested = true
		if e.processHandle == 0 {
			return nil, errors.New("debuggee handle is not available")
		}
		if err := debugBreakProcess(e.processHandle); err != nil {
			e.pauseRequested = false
			return nil, err
		}
		return nil, nil
	})
	return err
}

func (e *winEngine) goroutineLabel(g binsym.GoGoroutine) string {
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

func (e *winEngine) threads(ctx context.Context) ([]ThreadInfo, error) {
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
		ids := make([]uint32, 0, len(e.tmap))
		for id := range e.tmap {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		out := make([]ThreadInfo, 0, len(ids))
		for _, id := range ids {
			out = append(out, ThreadInfo{ID: int(id), Name: fmt.Sprintf("Thread %d", id)})
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]ThreadInfo), nil
}

func (e *winEngine) stackTrace(ctx context.Context, threadID, start, levels int) ([]FrameInfo, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.stop == nil {
			return nil, errors.New("the program is not stopped")
		}
		var frames []*goFrame
		tid := uint32(threadID)
		if threadID < 0 {
			frames = e.framesForGoroutine(int64(-threadID))
		} else {
			if tid == 0 {
				tid = e.stop.threadID
			}
			frames = e.framesForThread(tid)
		}
		if debugLog {
			top := ""
			if len(frames) > 0 {
				top = fmt.Sprintf("%s@%s:%d", frames[0].funcName, frames[0].file, frames[0].line)
			}
			fmt.Fprintf(os.Stderr, "[dbg] stackTrace tid=%d frames=%d top=%s\n", tid, len(frames), top)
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

func (e *winEngine) scopes(ctx context.Context, frameID int) ([]ScopeInfo, error) {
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
		if debugLog {
			fmt.Fprintf(os.Stderr, "[dbg] scopes frame=%d link=%x cfa=%x regs=%v\n", f.id, f.linkPC, f.cfa, f.regs)
		}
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

func (e *winEngine) variables(ctx context.Context, ref, start, count int) ([]VariableInfo, error) {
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

func (e *winEngine) evaluate(ctx context.Context, expr string, frameID int) (EvalInfo, error) {
	val, err := e.do(ctx, func() (any, error) {
		if e.stop == nil {
			return nil, errors.New("the program is not stopped")
		}
		var f *goFrame
		if frameID != 0 {
			f = e.stop.frameByID[frameID]
			if f == nil {
				// Some clients reuse frame ids from a previous stop; fall
				// back to the top frame instead of failing hard.
				frames := e.framesForThread(e.stop.threadID)
				if len(frames) > 0 {
					f = frames[0]
				}
			}
		} else {
			frames := e.framesForThread(e.stop.threadID)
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
		v, err := fv.Eval(expr)
		if err != nil {
			return nil, err
		}
		return EvalInfo{Result: v.Display, Type: v.Type}, nil
	})
	if err != nil {
		return EvalInfo{}, err
	}
	return val.(EvalInfo), nil
}

func (e *winEngine) setExceptionBreakpoints(ctx context.Context, filters []string) error {
	_, err := e.do(ctx, func() (any, error) {
		e.exceptionFilters = append([]string(nil), filters...)
		return nil, nil
	})
	return err
}

func (e *winEngine) disconnect(terminate bool) error {
	if !e.loopStarted {
		if e.processHandle != 0 {
			if terminate && !e.attach {
				_ = terminateProcess(e.processHandle, 1)
			}
			closeHandle(e.processHandle)
			e.processHandle = 0
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = e.do(ctx, func() (any, error) {
		if !e.exited {
			if e.pendingEvent != nil {
				_ = continueDebugEvent(e.pendingEvent.Pid, e.pendingEvent.Tid, e.pendingStatus)
				e.pendingEvent = nil
			}
			if e.attach {
				_ = debugActiveProcessStop(e.processPID)
			} else if terminate {
				if e.processHandle != 0 {
					_ = terminateProcess(e.processHandle, 1)
				}
				deadline := time.Now().Add(3 * time.Second)
				for !e.exited && time.Now().Before(deadline) {
					var ev debugEvent
					ok, err := waitForDebugEvent(&ev, 100)
					if err != nil {
						break
					}
					if !ok {
						continue
					}
					if ev.Code == 5 {
						e.continueEvent(&ev, dbgContinue)
						e.exited = true
						break
					}
					status := uint32(dbgContinue)
					if ev.Code == 1 {
						c := ev.exceptionCode()
						if c != exceptionBreakpoint && c != exceptionSingleStep && ev.firstChance() {
							status = dbgExceptionNotHandled
						}
					}
					e.continueEvent(&ev, status)
				}
			}
		}
		e.exitLoop = true
		return nil, nil
	})
	select {
	case <-e.loopDone:
	case <-time.After(2 * time.Second):
	}
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
	}
	for _, th := range e.tmap {
		if th.handle != 0 {
			closeHandle(th.handle)
			th.handle = 0
		}
	}
	e.tmap = map[uint32]*winThread{}
	if e.processHandle != 0 {
		closeHandle(e.processHandle)
		e.processHandle = 0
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

func describeExceptionCode(code uint32, addr uint64, params []uint64) string {
	switch code {
	case 0xC0000005:
		access := "read"
		fault := uint64(0)
		if len(params) >= 1 {
			switch params[0] {
			case 1:
				access = "write"
			case 8:
				access = "execute"
			}
		}
		if len(params) >= 2 {
			fault = params[1]
		}
		return fmt.Sprintf("ACCESS_VIOLATION: access violation (%s) at 0x%x", access, fault)
	case 0xC00000FD:
		return "STACK_OVERFLOW: stack overflow"
	case 0xC0000094:
		return "INTEGER_DIVIDE_BY_ZERO: integer divide by zero"
	case 0xC0000409:
		return "STACK_BUFFER_OVERRUN: stack buffer overrun"
	case 0xE06D7363:
		return "CPP_EXCEPTION: unhandled C++ exception"
	default:
		return fmt.Sprintf("EXCEPTION 0x%08x at 0x%x", code, addr)
	}
}
