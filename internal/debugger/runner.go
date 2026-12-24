package debugger

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/go-dap"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/errmemory"
)

// Launcher starts a debug session for spec. The default is StartSpec;
// tests inject one that talks to a fake adapter.
type Launcher func(ctx context.Context, opts Options, spec LaunchSpec) (*Session, error)

// RunnerConfig configures a Runner.
type RunnerConfig struct {
	// Root is the workspace root; investigations are stored under it.
	Root string
	// SessionID is the chat session the runner belongs to. It selects the
	// vault secrets used for redaction.
	SessionID string
	Options   Options
	Launcher  Launcher
	Now       func() time.Time
}

// Runner drives one hypothesis-driven investigation at a time for a chat
// session: it launches the debuggee, places probes, runs to them, records
// observations and enforces the safety limits. All methods are safe for
// concurrent use; actions are serialized because a debugger has a single
// line of control.
type Runner struct {
	cfg   RunnerConfig
	store Store
	red   Redactor

	mu     sync.Mutex
	inv    *Investigation
	sess   *Session
	state  string // "", "stopped", "running", "exited"
	last   *StoppedInfo
	locals []VarRecord
	focus  int
	outSeq int

	sessPtr  atomic.Pointer[Session]
	timer    *time.Timer
	timedOut atomic.Bool
}

// Debuggee states reported to callers.
const (
	StateStopped = "stopped"
	StateRunning = "running"
	StateExited  = "exited"
)

// NewRunner creates a Runner.
func NewRunner(cfg RunnerConfig) *Runner {
	if cfg.Launcher == nil {
		cfg.Launcher = StartSpec
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Runner{
		cfg:   cfg,
		store: Store{Root: cfg.Root},
		red:   Redactor{SessionID: cfg.SessionID},
	}
}

// Store returns the runner's investigation store.
func (r *Runner) Store() Store { return r.store }

// ProbeSpec describes a probe to place.
type ProbeSpec struct {
	HypothesisID string    `json:"hypothesis_id,omitempty"`
	Kind         ProbeKind `json:"kind,omitempty"`
	File         string    `json:"file"`
	Line         int       `json:"line"`
	Condition    string    `json:"condition,omitempty"`
	HitCondition string    `json:"hit_condition,omitempty"`
	LogMessage   string    `json:"log_message,omitempty"`
	Expressions  []string  `json:"expressions,omitempty"`
	MaxHits      int       `json:"max_hits,omitempty"`
}

// StartRequest describes a new investigation.
type StartRequest struct {
	Title      string
	Goal       string
	Target     string
	Language   Kind
	Args       []string
	AttachPID  int
	Hypotheses []string
	Probes     []ProbeSpec
	// BreakOnExceptions stops on uncaught exceptions or panics.
	BreakOnExceptions bool
	// ErrorOutput is the failing output being investigated; its signature is
	// looked up in the error memory for fixes that worked before.
	ErrorOutput string
	Limits      Limits
}

// StartResult is what Start returns.
type StartResult struct {
	Investigation *Investigation
	// State is where the debuggee is after starting: stopped, running or exited.
	State    string
	Warnings []string
	// Adapter is the human name of the backend serving the session.
	Adapter string
}

// StopResult describes what happened after a resume.
type StopResult struct {
	State           string
	Stop            *StoppedInfo
	Observation     *Observation
	LogObservations []*Observation
	ExitCode        *int
	TimedOut        bool
	Message         string
}

// InspectRequest asks for the live state of the stopped program.
type InspectRequest struct {
	// FrameIndex selects a stack frame (0 is the innermost). Nil means the
	// innermost frame in the project's own code.
	FrameIndex         *int
	Expressions        []string
	VariablesReference int
	HypothesisID       string
	Note               string
}

// InspectResult is the outcome of an inspection. Children is set when a
// variables reference was expanded; otherwise Observation holds the
// recorded state.
type InspectResult struct {
	Observation *Observation
	Children    []VarRecord
}

// VerdictRequest records a verdict on one hypothesis, or, with an empty
// HypothesisID, the overall outcome.
type VerdictRequest struct {
	HypothesisID string
	Status       HypothesisStatus
	Summary      string
	Evidence     []string
	Outcome      string
	Conclusion   string
}

func (r *Runner) now() string { return r.cfg.Now().UTC().Format(time.RFC3339) }

// Investigation returns a deep-enough copy of the current investigation for
// reading, or nil when none has been started.
func (r *Runner) Investigation() *Investigation {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inv == nil {
		return nil
	}
	cp := *r.inv
	return &cp
}

// State reports the debuggee state: stopped, running or exited (empty before
// any investigation). It never blocks: while an action is in flight the
// program is running.
func (r *Runner) State() string {
	if !r.mu.TryLock() {
		return StateRunning
	}
	defer r.mu.Unlock()
	return r.state
}

// Active reports whether an investigation with a live debuggee exists.
func (r *Runner) Active() bool {
	if !r.mu.TryLock() {
		return true // an action is in flight, so there is a live session
	}
	defer r.mu.Unlock()
	return r.inv != nil && r.inv.Active() && r.sess != nil
}

// Start launches the target under its debug adapter and opens a new
// investigation.
func (r *Runner) Start(ctx context.Context, req StartRequest) (*StartResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.inv != nil && r.inv.Active() && r.sess != nil {
		return nil, fmt.Errorf("investigation %s is still active; finish it with a verdict or stop it before starting another", r.inv.ID)
	}
	var hyps []string
	for _, h := range req.Hypotheses {
		if h = strings.TrimSpace(h); h != "" {
			hyps = append(hyps, h)
		}
	}
	if len(hyps) == 0 {
		return nil, errors.New("state at least one hypothesis to test (what you believe is wrong, as a falsifiable statement) before starting a debug investigation")
	}

	var spec LaunchSpec
	var err error
	if req.AttachPID > 0 {
		if req.Language == "" {
			return nil, errors.New("language is required to attach to a process (go or python)")
		}
		spec, err = ResolveAttach(r.cfg.Root, req.Language, req.AttachPID)
	} else {
		spec, err = ResolveLaunch(r.cfg.Root, req.Target, req.Language, req.Args)
	}
	if err != nil {
		return nil, err
	}

	now := r.cfg.Now()
	inv := &Investigation{
		ID:          newInvestigationID(now),
		Title:       strings.TrimSpace(req.Title),
		Goal:        r.red.Text(strings.TrimSpace(req.Goal)),
		Language:    spec.Kind,
		Target:      spec.Display,
		Dir:         firstNonEmpty(spec.Dir, r.cfg.Root),
		AttachedPID: spec.PID,
		Status:      StatusPending,
		CreatedAt:   now.UTC().Format(time.RFC3339),
		Limits:      req.Limits.WithDefaults(),
	}
	if inv.Title == "" {
		inv.Title = firstNonEmpty(inv.Goal, spec.Display)
	}
	for _, h := range hyps {
		inv.addHypothesis(r.red.Text(h), now)
	}
	res := &StartResult{Investigation: inv}

	if req.ErrorOutput != "" {
		if sig, line, ok := errmemory.Signature(req.ErrorOutput); ok {
			if entry, found := errmemory.Lookup(r.cfg.Root, sig); found {
				inv.PriorFixes = append(inv.PriorFixes, entry.Fixes...)
				inv.Notes = append(inv.Notes, "This error was fixed before: "+r.red.Text(line))
				res.Warnings = append(res.Warnings, errmemory.Note(entry))
			}
		}
	}

	// Persist before launching so even a failed launch leaves a record.
	if err := r.store.Save(inv); err != nil {
		return nil, fmt.Errorf("could not create the investigation record: %w", err)
	}
	r.inv, r.sess, r.state, r.last, r.locals, r.focus, r.outSeq = inv, nil, "", nil, nil, 0, 0
	r.timedOut.Store(false)

	sess, err := r.cfg.Launcher(ctx, r.cfg.Options, spec)
	if err != nil {
		inv.Status = StatusFailed
		inv.EndedAt = r.now()
		inv.Notes = append(inv.Notes, "Launch failed: "+r.red.Text(err.Error()))
		_ = r.store.Save(inv)
		return res, err
	}
	r.sess = sess
	r.sessPtr.Store(sess)
	res.Adapter = sess.AdapterLabel()
	inv.Status = StatusActive
	r.armTimer(time.Duration(inv.Limits.MaxDurationSeconds) * time.Second)

	r.awaitInitialStop(ctx, sess, spec, res)

	if req.BreakOnExceptions {
		filters := pickExceptionFilters(sess.ExceptionFilters())
		if len(filters) == 0 {
			res.Warnings = append(res.Warnings, "The adapter offers no exception breakpoints; exception stops are not enabled.")
		} else if err := sess.SetExceptionBreakpoints(ctx, filters); err != nil {
			res.Warnings = append(res.Warnings, "Could not enable exception breakpoints: "+err.Error())
		}
	}
	for _, ps := range req.Probes {
		if _, err := r.addProbeLocked(ctx, ps); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("Probe %s:%d not placed: %v", ps.File, ps.Line, err))
		}
	}
	res.State = r.state
	r.saveLocked()
	return res, nil
}

// awaitInitialStop consumes the entry stop of a launched program, or the
// attach stop, so later resumes start from a known state.
func (r *Runner) awaitInitialStop(ctx context.Context, sess *Session, spec LaunchSpec, res *StartResult) {
	wait := 30 * time.Second
	if spec.Request == "attach" {
		wait = 3 * time.Second
	}
	wctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	stop, exit, err := sess.WaitStopped(wctx)
	switch {
	case err != nil:
		r.state = StateRunning
		if spec.Request != "attach" {
			res.Warnings = append(res.Warnings, "The program did not stop at its entry point; it is running. Use continue to wait for a probe, or stop.")
		}
	case exit != nil:
		r.state = StateExited
		r.inv.ExitCode = exit
	case stop == nil:
		r.state = StateExited
	default:
		r.state = StateStopped
		r.last = stop
	}
}

func pickExceptionFilters(offered []dap.ExceptionBreakpointsFilter) []string {
	var out []string
	for _, f := range offered {
		id := strings.ToLower(f.Filter)
		if strings.Contains(id, "uncaught") || strings.Contains(id, "unhandled") || strings.Contains(id, "panic") || strings.Contains(id, "fatal") {
			out = append(out, f.Filter)
		}
	}
	if len(out) == 0 {
		for _, f := range offered {
			if f.Default {
				out = append(out, f.Filter)
			}
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---- safety: deadline ----

func (r *Runner) armTimer(d time.Duration) {
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(d, r.onDeadline)
}

// onDeadline kills the debuggee when the time budget runs out. It does not
// take r.mu first: an action blocked waiting for a stop holds it, and
// closing the session is what unblocks that action.
func (r *Runner) onDeadline() {
	r.timedOut.Store(true)
	if s := r.sessPtr.Swap(nil); s != nil {
		s.Close()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finalizeTimeoutLocked()
}

func (r *Runner) finalizeTimeoutLocked() {
	if r.inv == nil || !r.inv.Active() {
		return
	}
	r.inv.Status = StatusTimedOut
	r.inv.EndedAt = r.now()
	r.inv.Notes = append(r.inv.Notes, fmt.Sprintf("The time budget of %d seconds ran out; the debuggee was killed.", r.inv.Limits.MaxDurationSeconds))
	r.state = StateExited
	r.sess = nil
	r.saveLocked()
}

// ---- probes ----

// AddProbe places a breakpoint or logpoint.
func (r *Runner) AddProbe(ctx context.Context, ps ProbeSpec) (*Probe, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.requireSessionLocked(); err != nil {
		return nil, err
	}
	p, err := r.addProbeLocked(ctx, ps)
	if err != nil {
		return nil, err
	}
	r.saveLocked()
	return p, nil
}

func (r *Runner) addProbeLocked(ctx context.Context, ps ProbeSpec) (*Probe, error) {
	if r.sess == nil {
		return nil, errors.New("no debuggee session is running")
	}
	if ps.Line <= 0 {
		return nil, errors.New("line must be a positive line number")
	}
	file, err := r.resolveFile(ps.File)
	if err != nil {
		return nil, err
	}
	kind := ps.Kind
	if kind == "" {
		if ps.LogMessage != "" {
			kind = ProbeLogpoint
		} else {
			kind = ProbeBreakpoint
		}
	}
	if kind != ProbeBreakpoint && kind != ProbeLogpoint {
		return nil, fmt.Errorf("probe kind must be %q or %q", ProbeBreakpoint, ProbeLogpoint)
	}
	if ps.HypothesisID != "" && r.inv.hypothesis(ps.HypothesisID) == nil {
		return nil, fmt.Errorf("unknown hypothesis %q", ps.HypothesisID)
	}
	caps := r.sess.Capabilities()
	if kind == ProbeLogpoint && !caps.SupportsLogPoints {
		return nil, fmt.Errorf("the %s adapter does not support logpoints; use a breakpoint probe with expressions instead", r.inv.Language.AdapterName())
	}
	if ps.Condition != "" && !caps.SupportsConditionalBreakpoints {
		return nil, fmt.Errorf("the %s adapter does not support conditional breakpoints", r.inv.Language.AdapterName())
	}
	if ps.HitCondition != "" && !caps.SupportsHitConditionalBreakpoints {
		return nil, fmt.Errorf("the %s adapter does not support hit conditions", r.inv.Language.AdapterName())
	}
	exprs := cleanList(ps.Expressions)
	if kind == ProbeLogpoint && strings.TrimSpace(ps.LogMessage) == "" {
		if len(exprs) == 0 {
			return nil, errors.New("a logpoint needs a log_message or expressions to print")
		}
		parts := make([]string, len(exprs))
		for i, e := range exprs {
			parts[i] = e + "={" + e + "}"
		}
		ps.LogMessage = strings.Join(parts, ", ")
	}
	for _, other := range r.inv.ActiveProbes() {
		if other.File == file && other.Line == ps.Line {
			return nil, fmt.Errorf("probe %s already sits at %s:%d; remove it first", other.ID, filepath.Base(file), ps.Line)
		}
	}

	p := &Probe{
		ID:           fmt.Sprintf("p%d", len(r.inv.Probes)+1),
		HypothesisID: ps.HypothesisID,
		Kind:         kind,
		File:         file,
		Line:         ps.Line,
		Condition:    strings.TrimSpace(ps.Condition),
		HitCondition: strings.TrimSpace(ps.HitCondition),
		LogMessage:   strings.TrimSpace(ps.LogMessage),
		Expressions:  exprs,
		MaxHits:      max(ps.MaxHits, 0),
	}
	r.inv.Probes = append(r.inv.Probes, p)
	if err := r.syncFileLocked(ctx, file); err != nil {
		r.inv.Probes = r.inv.Probes[:len(r.inv.Probes)-1]
		_ = r.syncFileLocked(ctx, file)
		return nil, err
	}
	return p, nil
}

// RemoveProbe takes a probe out of the program. The probe stays in the
// record, marked removed, so past observations keep their context.
func (r *Runner) RemoveProbe(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.requireSessionLocked(); err != nil {
		return err
	}
	p := r.inv.probe(id)
	if p == nil || p.Removed {
		return fmt.Errorf("no active probe %q", id)
	}
	p.Removed = true
	if err := r.syncFileLocked(ctx, p.File); err != nil {
		p.Removed = false
		return err
	}
	r.saveLocked()
	return nil
}

// probeTag marks logpoint output so it can be matched back to its probe.
func probeTag(id string) string { return "[atlas:" + id + "] " }

// probeTagRe finds the tag anywhere in the line: Delve prefixes logpoint
// output with "> [Go 1]: ".
var probeTagRe = regexp.MustCompile(`\[atlas:(p\d+)\] ?`)

// syncFileLocked sends the complete set of active probes in file to the
// adapter (DAP replaces breakpoints per file) and records the adapter's
// verdict on each.
func (r *Runner) syncFileLocked(ctx context.Context, file string) error {
	var probes []*Probe
	var bps []dap.SourceBreakpoint
	for _, p := range r.inv.ActiveProbes() {
		if p.File != file {
			continue
		}
		bp := dap.SourceBreakpoint{Line: p.Line, Condition: p.Condition, HitCondition: p.HitCondition}
		if p.Kind == ProbeLogpoint {
			bp.LogMessage = probeTag(p.ID) + p.LogMessage
		}
		probes = append(probes, p)
		bps = append(bps, bp)
	}
	res, err := r.sess.SetSourceBreakpoints(ctx, file, bps)
	if err != nil {
		return fmt.Errorf("setting probes in %s failed: %w", filepath.Base(file), err)
	}
	for i, p := range probes {
		if i >= len(res) {
			p.Verified, p.Message = false, "the adapter returned no status for this probe"
			continue
		}
		p.Verified = res[i].Verified
		p.Message = res[i].Message
		if res[i].Line > 0 && res[i].Line != p.Line {
			p.ActualLine = res[i].Line
		}
	}
	return nil
}

func (r *Runner) resolveFile(file string) (string, error) {
	file = strings.TrimSpace(file)
	if file == "" {
		return "", errors.New("file is required")
	}
	var candidates []string
	if filepath.IsAbs(file) {
		candidates = []string{filepath.Clean(file)}
	} else {
		candidates = []string{filepath.Join(r.inv.Dir, file), filepath.Join(r.cfg.Root, file)}
	}
	for _, c := range candidates {
		if isFile(c) {
			return c, nil
		}
	}
	return "", fmt.Errorf("source file %s does not exist (looked in %s)", file, strings.Join(candidates, ", "))
}

func cleanList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---- running ----

// ResumeMode is a way to advance the debuggee.
type ResumeMode string

// Resume modes.
const (
	ResumeContinue ResumeMode = "continue"
	ResumeNext     ResumeMode = "next"
	ResumeStepIn   ResumeMode = "step_in"
	ResumeStepOut  ResumeMode = "step_out"
)

// ParseResumeMode normalizes a mode name.
func ParseResumeMode(s string) (ResumeMode, bool) {
	switch strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "-", "_"))) {
	case "", "continue", "run", "resume":
		return ResumeContinue, true
	case "next", "step_over", "over":
		return ResumeNext, true
	case "step_in", "in", "into":
		return ResumeStepIn, true
	case "step_out", "out":
		return ResumeStepOut, true
	}
	return "", false
}

// Resume advances the debuggee and waits for the next stop. A stop at a
// probe, a step, an exception or a pause is recorded as an observation. If
// nothing happens within the step wait limit the program is paused so its
// state can be inspected (a hang or infinite loop is itself a finding).
func (r *Runner) Resume(ctx context.Context, mode ResumeMode) (*StopResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.requireSessionLocked(); err != nil {
		return nil, err
	}
	if r.state == StateExited {
		return nil, errors.New("the program has already exited; read the observations, then give a verdict or stop")
	}
	if r.inv.Steps >= r.inv.Limits.MaxSteps {
		return nil, fmt.Errorf("step limit of %d reached; draw a conclusion from the evidence so far (verdict) or stop", r.inv.Limits.MaxSteps)
	}

	if r.state == StateRunning {
		if mode != ResumeContinue {
			return nil, errors.New("the program is running; use continue to wait for the next probe hit")
		}
	} else {
		var err error
		switch mode {
		case ResumeNext:
			err = r.sess.Next(ctx)
		case ResumeStepIn:
			err = r.sess.StepIn(ctx)
		case ResumeStepOut:
			err = r.sess.StepOut(ctx)
		default:
			err = r.sess.Continue(ctx)
		}
		if err != nil {
			return nil, fmt.Errorf("%s failed: %w", mode, err)
		}
	}
	r.inv.Steps++
	r.state = StateRunning

	res, err := r.waitLocked(ctx)
	r.saveLocked()
	return res, err
}

func (r *Runner) waitLocked(ctx context.Context) (*StopResult, error) {
	wait := time.Duration(r.inv.Limits.StepWaitSeconds) * time.Second
	wctx, cancel := context.WithTimeout(ctx, wait)
	stop, exit, err := r.sess.WaitStopped(wctx)
	cancel()

	switch {
	case err != nil && r.timedOut.Load():
		return &StopResult{State: StateExited, TimedOut: true, Message: "The investigation time budget ran out and the debuggee was killed."}, nil
	case err != nil && ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil && errors.Is(err, context.DeadlineExceeded):
		return r.pauseAfterTimeoutLocked(ctx, wait)
	case err != nil:
		r.state = StateExited
		r.inv.Notes = append(r.inv.Notes, "Lost the debugger connection: "+r.red.Text(err.Error()))
		return &StopResult{State: StateExited, Message: "The debugger connection closed unexpectedly: " + r.red.Text(err.Error())}, nil
	case exit != nil:
		return r.finishExitLocked(ctx, exit), nil
	case stop == nil:
		return r.finishExitLocked(ctx, nil), nil
	}
	return r.recordStopLocked(ctx, stop, false), nil
}

func (r *Runner) finishExitLocked(ctx context.Context, code *int) *StopResult {
	r.state = StateExited
	r.inv.ExitCode = code
	// Output events can trail the exit event slightly.
	time.Sleep(50 * time.Millisecond)
	logs := r.collectLogsLocked()
	obs := &Observation{Kind: ObsExit, ExitCode: code, Reason: "exited", Output: truncate(r.red.Text(tailText(r.inv.ProgramOutput, 2000)), 2000)}
	if code != nil {
		obs.Note = fmt.Sprintf("The program exited with code %d.", *code)
	} else {
		obs.Note = "The debug session ended."
	}
	r.addObservationLocked(obs, true)
	msg := obs.Note
	if len(logs) > 0 {
		msg += fmt.Sprintf(" %d logpoint hit(s) were recorded.", len(logs))
	}
	return &StopResult{State: StateExited, Observation: obs, LogObservations: logs, ExitCode: code, Message: msg}
}

func (r *Runner) pauseAfterTimeoutLocked(ctx context.Context, wait time.Duration) (*StopResult, error) {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := r.sess.Pause(pctx); err != nil {
		r.killLocked("The program did not stop within the wait limit and could not be paused: " + err.Error())
		return &StopResult{State: StateExited, TimedOut: true, Message: fmt.Sprintf("No stop within %s and the program could not be paused; the debuggee was killed.", wait)}, nil
	}
	stop, exit, err := r.sess.WaitStopped(pctx)
	if err != nil || exit != nil || stop == nil {
		r.killLocked("The program did not report a stop after a pause request.")
		return &StopResult{State: StateExited, TimedOut: true, Message: fmt.Sprintf("No stop within %s and the pause was not acknowledged; the debuggee was killed.", wait)}, nil
	}
	res := r.recordStopLocked(ctx, stop, true)
	res.TimedOut = true
	res.Message = fmt.Sprintf("No probe was hit within %s, so the program was paused to look at where it is. %s", wait, res.Message)
	return res, nil
}

// killLocked tears the session down after an unrecoverable problem.
func (r *Runner) killLocked(note string) {
	if s := r.sessPtr.Swap(nil); s != nil {
		s.Close()
	}
	r.sess = nil
	r.state = StateExited
	r.inv.Notes = append(r.inv.Notes, note)
	r.inv.Status = StatusFailed
	r.inv.EndedAt = r.now()
}

// recordStopLocked captures the stack and variables at a stop and stores it
// as an observation, matching it to a probe when it is one.
func (r *Runner) recordStopLocked(ctx context.Context, stop *StoppedInfo, paused bool) *StopResult {
	r.state = StateStopped
	r.last = stop
	logs := r.collectLogsLocked()

	var hit *Probe
	if strings.Contains(strings.ToLower(stop.Reason), "breakpoint") {
		hit = r.matchProbeLocked(stop)
	}

	frames, ids, focus := r.stackFocus(ctx, stop.ThreadID, 12)
	switched := false
	if focus < 0 && paused {
		// A paused program may report a runtime goroutine; look for the
		// one that is running project code.
		if tid, f2, ids2, focus2 := r.findUserThread(ctx); focus2 >= 0 {
			stop.ThreadID = tid
			r.sess.SelectThread(tid)
			frames, ids, focus = f2, ids2, focus2
			switched = true
		}
	}
	if focus < 0 {
		focus = 0
	}
	r.focus = focus
	frameID := 0
	if focus < len(ids) {
		frameID = ids[focus]
	}
	if (focus > 0 || switched) && focus < len(frames) {
		// The innermost frames are runtime code (a panic, a pause inside a
		// library); report the project frame that matters.
		stop.File, stop.Line, stop.FuncName = frames[focus].File, frames[focus].Line, frames[focus].Name
	}
	locals := r.captureLocals(ctx, frameID)
	r.locals = locals

	obs := &Observation{
		Reason: stop.Reason, File: stop.File, Line: stop.Line, Func: stop.FuncName,
		Frames: frames, Locals: locals,
	}
	if stop.Description != "" || stop.Text != "" {
		obs.Note = r.red.Text(strings.TrimSpace(stop.Description + " " + stop.Text))
	}
	switch {
	case hit != nil:
		obs.Kind = ObsHit
		obs.ProbeID = hit.ID
		if hit.HypothesisID != "" {
			obs.HypothesisIDs = []string{hit.HypothesisID}
		}
		obs.Values = r.evalAll(ctx, hit.Expressions, frameID)
		hit.Hits++
		if hit.MaxHits > 0 && hit.Hits >= hit.MaxHits {
			hit.Removed = true
			_ = r.syncFileLocked(ctx, hit.File)
			obs.Note = strings.TrimSpace(obs.Note + fmt.Sprintf(" Probe %s reached its hit limit and was removed.", hit.ID))
		}
	case paused:
		obs.Kind = ObsTimeout
	case strings.Contains(stop.Reason, "step"):
		obs.Kind = ObsStep
	default:
		obs.Kind = ObsStop
	}
	r.addObservationLocked(obs, true)

	res := &StopResult{State: StateStopped, Stop: stop, Observation: obs, LogObservations: logs}
	res.Message = describeStopText(stop, hit, len(logs))
	return res
}

func describeStopText(stop *StoppedInfo, hit *Probe, logs int) string {
	var b strings.Builder
	loc := ""
	if stop.File != "" {
		loc = fmt.Sprintf(" at %s:%d", filepath.Base(stop.File), stop.Line)
		if stop.FuncName != "" {
			loc += " in " + stop.FuncName
		}
	}
	switch {
	case hit != nil:
		fmt.Fprintf(&b, "Probe %s hit%s (hit %d).", hit.ID, loc, hit.Hits)
	default:
		fmt.Fprintf(&b, "Stopped (%s)%s.", stop.Reason, loc)
	}
	if logs > 0 {
		fmt.Fprintf(&b, " %d logpoint hit(s) recorded since the last stop.", logs)
	}
	return b.String()
}

func (r *Runner) matchProbeLocked(stop *StoppedInfo) *Probe {
	atLine := func(p *Probe) bool {
		return p.Line == stop.Line || (p.ActualLine != 0 && p.ActualLine == stop.Line)
	}
	var byName []*Probe
	for _, p := range r.inv.ActiveProbes() {
		if p.Kind != ProbeBreakpoint || !atLine(p) {
			continue
		}
		if samePath(p.File, stop.File) {
			return p
		}
		if strings.EqualFold(filepath.Base(p.File), filepath.Base(stop.File)) {
			byName = append(byName, p)
		}
	}
	// Adapters may report the path differently from the one the probe was
	// set with (short Windows names, symlinks); a single probe on that line
	// in a same-named file is still the one that was hit.
	if len(byName) == 1 {
		return byName[0]
	}
	return nil
}

func samePath(a, b string) bool {
	a, b = filepath.ToSlash(filepath.Clean(a)), filepath.ToSlash(filepath.Clean(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// collectLogsLocked turns new logpoint output into observations and folds
// everything else into the program output tail.
func (r *Runner) collectLogsLocked() []*Observation {
	if r.sess == nil {
		return nil
	}
	entries, last := r.sess.OutputSince(r.outSeq)
	r.outSeq = last
	var logs []*Observation
	var rest strings.Builder
	for _, e := range entries {
		text := e.Text
		if loc := probeTagRe.FindStringSubmatchIndex(text); loc != nil {
			p := r.inv.probe(text[loc[2]:loc[3]])
			if p == nil {
				continue
			}
			p.Hits++
			o := &Observation{
				Kind: ObsLog, ProbeID: p.ID, File: p.File, Line: p.Line,
				Output: truncate(r.red.Text(strings.TrimRight(text[loc[1]:], "\r\n")), 600),
			}
			if p.HypothesisID != "" {
				o.HypothesisIDs = []string{p.HypothesisID}
			}
			if r.addObservationLocked(o, false) {
				logs = append(logs, o)
			}
			continue
		}
		if e.Category == "telemetry" {
			continue
		}
		rest.WriteString(text)
	}
	if rest.Len() > 0 {
		r.inv.ProgramOutput = tailText(r.inv.ProgramOutput+r.red.Text(rest.String()), 16<<10)
	}
	return logs
}

// addObservationLocked stores obs and assigns its ID. Non-essential
// observations (logpoint hits) are dropped past the cap; essential ones
// (stops, inspections) are kept up to twice the cap. It reports whether obs
// was stored.
func (r *Runner) addObservationLocked(obs *Observation, essential bool) bool {
	limit := r.inv.Limits.MaxObservations
	if essential {
		limit *= 2
	}
	if len(r.inv.Observations) >= limit {
		r.inv.DroppedObservations++
		obs.ID = ""
		return false
	}
	obs.Seq = len(r.inv.Observations) + 1
	obs.ID = fmt.Sprintf("o%d", obs.Seq)
	obs.Time = r.now()
	r.inv.Observations = append(r.inv.Observations, obs)
	return true
}

// ---- capture ----

const (
	maxValueRunes   = 600
	maxLocalsPerSet = 40
	maxChildren     = 12
)

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n]) + "...(truncated)"
}

func tailText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// captureFrames returns the stack of threadID (0 for the current thread)
// and the adapter's frame ids, innermost first.
func (r *Runner) captureFrames(ctx context.Context, threadID, levels int) ([]FrameRecord, []int) {
	frames, err := r.sess.StackTrace(ctx, threadID, levels)
	if err != nil || len(frames) == 0 {
		return nil, nil
	}
	out := make([]FrameRecord, len(frames))
	ids := make([]int, len(frames))
	for i, f := range frames {
		out[i] = FrameRecord{Index: i, Name: f.Name, Line: f.Line, Address: f.InstructionPointerReference}
		ids[i] = f.Id
		if f.Source != nil {
			out[i].File = f.Source.Path
		}
	}
	return out, ids
}

// externalPathParts mark code that is not the project's own.
var externalPathParts = []string{"/node_modules/", "/site-packages/", "/.venv/", "/venv/", "/vendor/", "/pkg/mod/", "<node_internals>", "/go/src/", "/lib/python"}

// userFrameIndex returns the index of the innermost frame in the project's
// own code, or -1.
func (r *Runner) userFrameIndex(frames []FrameRecord) int {
	dir := filepath.ToSlash(r.inv.Dir)
	for i, f := range frames {
		if f.File == "" {
			continue
		}
		p := filepath.ToSlash(f.File)
		if runtime.GOOS == "windows" {
			p, dir = strings.ToLower(p), strings.ToLower(dir)
		}
		if !strings.HasPrefix(p, dir) {
			continue
		}
		external := false
		for _, part := range externalPathParts {
			if strings.Contains(p, part) {
				external = true
				break
			}
		}
		if !external {
			return i
		}
	}
	return -1
}

// stackFocus captures the stack and picks the frame the investigation
// should look at: the innermost project frame, or -1 if there is none.
func (r *Runner) stackFocus(ctx context.Context, threadID, levels int) ([]FrameRecord, []int, int) {
	frames, ids := r.captureFrames(ctx, threadID, levels)
	return frames, ids, r.userFrameIndex(frames)
}

// findUserThread looks through the debuggee's threads for one that is
// executing project code.
func (r *Runner) findUserThread(ctx context.Context) (int, []FrameRecord, []int, int) {
	threads, err := r.sess.Threads(ctx)
	if err != nil {
		return 0, nil, nil, -1
	}
	for i, t := range threads {
		if i >= 64 {
			break
		}
		frames, ids, focus := r.stackFocus(ctx, t.Id, 12)
		if focus >= 0 {
			return t.Id, frames, ids, focus
		}
	}
	return 0, nil, nil, -1
}

var skipScope = regexp.MustCompile(`(?i)global|register|builtin`)

func (r *Runner) captureLocals(ctx context.Context, frameID int) []VarRecord {
	scopes, err := r.sess.Scopes(ctx, frameID)
	if err != nil {
		return nil
	}
	var out []VarRecord
	for _, sc := range scopes {
		if skipScope.MatchString(sc.Name) || sc.VariablesReference == 0 {
			continue
		}
		vars, err := r.sess.VariablesPage(ctx, sc.VariablesReference, 0, maxLocalsPerSet)
		if err != nil {
			continue
		}
		for _, v := range vars {
			out = append(out, r.varRecord(sc.Name, v))
		}
	}
	return out
}

func (r *Runner) varRecord(scope string, v dap.Variable) VarRecord {
	return VarRecord{
		Scope: scope, Name: v.Name, Type: v.Type,
		Value: truncate(r.red.Variable(v.Name, v.Value), maxValueRunes),
	}
}

func (r *Runner) evalAll(ctx context.Context, exprs []string, frameID int) []ExprRecord {
	var out []ExprRecord
	for _, e := range exprs {
		out = append(out, r.evalOne(ctx, e, frameID))
	}
	return out
}

func (r *Runner) evalOne(ctx context.Context, expr string, frameID int) ExprRecord {
	rec := ExprRecord{Expression: expr}
	res, err := r.sess.Evaluate(ctx, expr, frameID)
	if err != nil {
		rec.Error = r.red.Text(err.Error())
		return rec
	}
	rec.Type = res.Type
	if sensitiveExpression(expr) {
		rec.Value = truncate(r.red.Variable(expr, res.Result), maxValueRunes)
	} else {
		rec.Value = truncate(r.red.Text(res.Result), maxValueRunes)
	}
	if res.VariablesReference > 0 && (!sensitiveExpression(expr) || rec.Value != Redacted) {
		if kids, err := r.sess.VariablesPage(ctx, res.VariablesReference, 0, maxChildren); err == nil {
			for _, k := range kids {
				rec.Children = append(rec.Children, r.varRecord("", k))
			}
		}
	}
	return rec
}

// Inspect reads the live state of the stopped program and records it as
// evidence. With a variables reference it expands that variable instead.
func (r *Runner) Inspect(ctx context.Context, req InspectRequest) (*InspectResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.requireSessionLocked(); err != nil {
		return nil, err
	}
	if r.state != StateStopped {
		return nil, fmt.Errorf("the program is %s; inspect works only while it is stopped at a probe or step", firstNonEmpty(r.state, "not started"))
	}
	if req.HypothesisID != "" && r.inv.hypothesis(req.HypothesisID) == nil {
		return nil, fmt.Errorf("unknown hypothesis %q", req.HypothesisID)
	}

	if req.VariablesReference != 0 {
		vars, err := r.sess.VariablesPage(ctx, req.VariablesReference, 0, 100)
		if err != nil {
			return nil, err
		}
		res := &InspectResult{}
		for _, v := range vars {
			res.Children = append(res.Children, r.varRecord("", v))
		}
		return res, nil
	}

	index := r.focus
	if req.FrameIndex != nil {
		index = *req.FrameIndex
	}
	// Frame ids are only valid until the next stack request on some
	// adapters, so take them from the same trace that is recorded.
	frames, ids := r.captureFrames(ctx, 0, 20)
	if index < 0 || index >= len(ids) {
		return nil, fmt.Errorf("frame_index %d is out of range (%d frame(s) available)", index, len(ids))
	}
	frameID := ids[index]
	obs := &Observation{
		Kind: ObsInspect, Frames: frames, Locals: r.captureLocals(ctx, frameID),
		Values: r.evalAll(ctx, cleanList(req.Expressions), frameID),
		Note:   r.red.Text(strings.TrimSpace(req.Note)),
	}
	if r.last != nil {
		obs.File, obs.Line, obs.Func, obs.Reason = r.last.File, r.last.Line, r.last.FuncName, r.last.Reason
	}
	if index > 0 && index < len(frames) {
		f := frames[index]
		obs.File, obs.Line, obs.Func = f.File, f.Line, f.Name
	}
	if req.HypothesisID != "" {
		obs.HypothesisIDs = []string{req.HypothesisID}
	}
	r.addObservationLocked(obs, true)
	r.locals = obs.Locals
	r.saveLocked()
	return &InspectResult{Observation: obs}, nil
}

// ---- verdict, report, stop ----

// Verdict records the outcome for one hypothesis, or for the investigation
// as a whole. A hypothesis can be confirmed or refuted only with recorded
// evidence.
func (r *Runner) Verdict(req VerdictRequest) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inv == nil {
		return "", errors.New("no investigation has been started")
	}
	if req.HypothesisID != "" {
		return r.hypothesisVerdictLocked(req)
	}
	return r.overallVerdictLocked(req)
}

func (r *Runner) hypothesisVerdictLocked(req VerdictRequest) (string, error) {
	h := r.inv.hypothesis(req.HypothesisID)
	if h == nil {
		return "", fmt.Errorf("unknown hypothesis %q", req.HypothesisID)
	}
	switch req.Status {
	case HypothesisConfirmed, HypothesisRefuted, HypothesisInconclusive:
	default:
		return "", errors.New("status must be confirmed, refuted or inconclusive")
	}
	summary := strings.TrimSpace(req.Summary)
	evidence := cleanList(req.Evidence)
	if req.Status != HypothesisInconclusive {
		if summary == "" {
			return "", errors.New("summary is required: state what the evidence shows")
		}
		if len(evidence) == 0 {
			evidence = r.inv.evidenceFor(h.ID)
		}
		if len(evidence) == 0 {
			return "", fmt.Errorf("no recorded evidence supports a %s verdict for %s; place a probe, run to it, or inspect with hypothesis_id=%s first (or mark it inconclusive)", req.Status, h.ID, h.ID)
		}
	}
	for _, id := range evidence {
		o := r.inv.observation(id)
		if o == nil {
			return "", fmt.Errorf("unknown observation %q", id)
		}
		if !containsString(o.HypothesisIDs, h.ID) {
			o.HypothesisIDs = append(o.HypothesisIDs, h.ID)
		}
	}
	h.Status = req.Status
	h.Summary = r.red.Text(summary)
	h.Evidence = evidence
	h.DecidedAt = r.now()
	r.saveLocked()
	return fmt.Sprintf("Hypothesis %s marked %s with %d piece(s) of evidence.", h.ID, h.Status, len(evidence)), nil
}

func (r *Runner) overallVerdictLocked(req VerdictRequest) (string, error) {
	switch req.Outcome {
	case OutcomeRootCause, OutcomeNotReproduce, OutcomeInconclusive:
	default:
		return "", fmt.Errorf("outcome must be %s, %s or %s", OutcomeRootCause, OutcomeNotReproduce, OutcomeInconclusive)
	}
	conclusion := strings.TrimSpace(req.Conclusion)
	if conclusion == "" {
		return "", errors.New("conclusion is required")
	}
	var evidence []string
	confirmed := 0
	for _, h := range r.inv.Hypotheses {
		if h.Status == HypothesisConfirmed {
			confirmed++
			evidence = append(evidence, h.Evidence...)
		}
	}
	if req.Outcome == OutcomeRootCause && confirmed == 0 {
		return "", errors.New("a root cause needs at least one confirmed hypothesis backed by evidence; record the hypothesis verdict first")
	}
	r.inv.Verdict = &Verdict{Outcome: req.Outcome, Conclusion: r.red.Text(conclusion), Evidence: dedupe(evidence), Time: r.now()}
	r.endLocked(StatusFinished)
	r.saveLocked()
	return "Verdict recorded: " + strings.ReplaceAll(req.Outcome, "_", " ") + ". The debug session was closed.", nil
}

// endLocked closes the session and finalizes the investigation status.
func (r *Runner) endLocked(status string) {
	if r.timer != nil {
		r.timer.Stop()
	}
	if s := r.sessPtr.Swap(nil); s != nil {
		// Collect the final output before the session goes away.
		r.sess = s
		r.collectLogsLocked()
		s.Close()
	}
	r.sess = nil
	if r.inv != nil && r.inv.Active() {
		r.inv.Status = status
		r.inv.EndedAt = r.now()
	}
	r.state = StateExited
}

// Report writes the markdown report and JSON record and returns the report
// path and its text.
func (r *Runner) Report() (string, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inv == nil {
		return "", "", errors.New("no investigation has been started")
	}
	if r.sess != nil {
		r.collectLogsLocked()
	}
	if err := r.store.Save(r.inv); err != nil {
		return "", "", err
	}
	return filepath.Join(r.store.Dir(r.inv.ID), ReportFile), RenderReport(r.inv), nil
}

// Stop ends the debug session without a verdict. The record is kept.
func (r *Runner) Stop() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inv == nil {
		return "No investigation is open.", nil
	}
	wasActive := r.inv.Active()
	r.endLocked(StatusStopped)
	r.saveLocked()
	if !wasActive {
		return fmt.Sprintf("Investigation %s was already %s.", r.inv.ID, r.inv.Status), nil
	}
	return fmt.Sprintf("Investigation %s stopped; the debuggee was terminated. Report: %s", r.inv.ID, filepath.Join(r.store.Dir(r.inv.ID), ReportFile)), nil
}

// Close ends any open session (used at shutdown).
func (r *Runner) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inv != nil && r.inv.Active() {
		r.endLocked(StatusStopped)
		r.saveLocked()
		return
	}
	if s := r.sessPtr.Swap(nil); s != nil {
		s.Close()
	}
}

func (r *Runner) saveLocked() {
	if r.inv != nil {
		_ = r.store.Save(r.inv)
	}
}

func (r *Runner) requireSessionLocked() error {
	if r.inv == nil {
		return errors.New("no investigation is open; use start first")
	}
	if r.sess == nil {
		return fmt.Errorf("investigation %s has no live debug session (status %s); start a new one", r.inv.ID, r.inv.Status)
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---- registry ----

var registry = struct {
	mu      sync.Mutex
	runners map[string]*Runner
}{runners: map[string]*Runner{}}

// RunnerFor returns the runner of a chat session, creating it from cfg on
// first use. Later calls refresh the workspace root and options so a config
// change takes effect for the next investigation.
func RunnerFor(cfg RunnerConfig) *Runner {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if r, ok := registry.runners[cfg.SessionID]; ok {
		if r.mu.TryLock() {
			if r.inv == nil || !r.inv.Active() {
				r.cfg.Root, r.cfg.Options = cfg.Root, cfg.Options
				r.store = Store{Root: cfg.Root}
			}
			r.mu.Unlock()
		}
		return r
	}
	r := NewRunner(cfg)
	registry.runners[cfg.SessionID] = r
	return r
}

// ActiveRunner returns the runner of a chat session when it has a live
// investigation.
func ActiveRunner(sessionID string) (*Runner, bool) {
	registry.mu.Lock()
	r, ok := registry.runners[sessionID]
	registry.mu.Unlock()
	if !ok || !r.Active() {
		return nil, false
	}
	return r, true
}

// ActiveRunners lists the session IDs that currently have a live
// investigation.
func ActiveRunners() []string {
	registry.mu.Lock()
	ids := make([]string, 0, len(registry.runners))
	runners := make([]*Runner, 0, len(registry.runners))
	for id, r := range registry.runners {
		ids = append(ids, id)
		runners = append(runners, r)
	}
	registry.mu.Unlock()
	var out []string
	for i, r := range runners {
		if r.Active() {
			out = append(out, ids[i])
		}
	}
	return out
}

// CloseAllRunners ends every open investigation. Called on shutdown so no
// adapter or debuggee outlives the agent.
func CloseAllRunners() {
	registry.mu.Lock()
	runners := make([]*Runner, 0, len(registry.runners))
	for _, r := range registry.runners {
		runners = append(runners, r)
	}
	registry.runners = map[string]*Runner{}
	registry.mu.Unlock()
	for _, r := range runners {
		r.Close()
	}
}
