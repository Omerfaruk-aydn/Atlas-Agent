package agent

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugger"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/voice"
)

//go:embed templates/live_debugger_tool.md
var liveDebuggerToolDescription string

// LiveDebuggerToolName is the name of the hypothesis-driven debugger tool.
const LiveDebuggerToolName = "debug_investigate"

// LiveDebuggerAskToolName is the name of the voice-friendly query tool.
const LiveDebuggerAskToolName = "debug_ask"

const liveDebuggerAskDescription = "Answer a question about the live debug session (the one started with debug_investigate) in a few plain sentences, " +
	"for example 'why is x nil here?', 'where are we stopped?' or 'who called this?'. It reads the stopped program's stack and variables and never resumes " +
	"or changes it. Use it for voice calls and quick questions; use debug_investigate to drive the investigation."

var liveDebuggerActions = []string{"start", "probe", "continue", "inspect", "verdict", "report", "stop"}

// maxReportChars bounds how much of a report is returned inline.
const maxReportChars = 24000

// DebugProbeParam describes one probe.
type DebugProbeParam struct {
	HypothesisID string   `json:"hypothesis_id,omitempty" description:"Hypothesis this probe tests (h1, h2...)."`
	Kind         string   `json:"kind,omitempty" enum:"breakpoint,logpoint" description:"breakpoint stops the program; logpoint prints log_message and keeps running. Defaults to logpoint when log_message is set, otherwise breakpoint."`
	File         string   `json:"file" description:"Source file, relative to the project or absolute."`
	Line         int      `json:"line" description:"1-based line number."`
	Condition    string   `json:"condition,omitempty" description:"Only stop when this expression is true, in the target language (for example i == 3)."`
	HitCondition string   `json:"hit_condition,omitempty" description:"Only stop on matching hits, for example '> 2' or '% 10'."`
	LogMessage   string   `json:"log_message,omitempty" description:"Message to print for a logpoint; {expr} interpolates an expression, for example 'id={id} total={total}'."`
	Expressions  []string `json:"expressions,omitempty" description:"Expressions to evaluate and record every time the probe is reached."`
	MaxHits      int      `json:"max_hits,omitempty" description:"Remove the probe after this many hits (0 means unlimited)."`
}

// DebugInvestigateParams is the input schema for debug_investigate.
type DebugInvestigateParams struct {
	Action string `json:"action" enum:"start,probe,continue,inspect,verdict,report,stop" description:"One of: start, probe, continue, inspect, verdict, report, stop."`

	// start
	Target            string            `json:"target,omitempty" description:"start: the command to debug, as typed, for example 'go test ./pkg -run TestX', 'pytest tests/test_a.py::test_b', 'npm run build', 'node app.js', or a bare Go test name."`
	Hypotheses        []string          `json:"hypotheses,omitempty" description:"start: one or more falsifiable statements about what is wrong. Required."`
	Goal              string            `json:"goal,omitempty" description:"start: what you are trying to find out."`
	Title             string            `json:"title,omitempty" description:"start: short title for the report."`
	Language          string            `json:"language,omitempty" enum:"go,python,node" description:"start: force the language when it cannot be inferred from target."`
	Args              []string          `json:"args,omitempty" description:"start: extra arguments for the program."`
	AttachPID         int               `json:"attach_pid,omitempty" description:"start: attach to this running process instead of launching one (Go and Python; disabled unless allowed in settings; always asks the user)."`
	BreakOnExceptions bool              `json:"break_on_exceptions,omitempty" description:"start: also stop on uncaught exceptions or panics."`
	ErrorOutput       string            `json:"error_output,omitempty" description:"start: the failing output being investigated, to look up fixes seen before."`
	MaxSeconds        int               `json:"max_seconds,omitempty" description:"start: lower the time budget of this investigation (seconds)."`
	MaxSteps          int               `json:"max_steps,omitempty" description:"start: lower the step budget (continues and steps)."`
	StepWaitSeconds   int               `json:"step_wait_seconds,omitempty" description:"start: lower how long one continue waits for a stop before pausing the program (seconds)."`
	Probes            []DebugProbeParam `json:"probes,omitempty" description:"start and probe: probes to place."`

	// probe
	RemoveProbes []string `json:"remove_probes,omitempty" description:"probe: ids of probes to remove (p1, p2...)."`

	// continue
	Mode string `json:"mode,omitempty" enum:"continue,next,step_in,step_out" description:"continue: how to advance. Defaults to continue (run to the next probe)."`

	// inspect
	Expressions        []string `json:"expressions,omitempty" description:"inspect: expressions to evaluate in the stopped program."`
	FrameIndex         *int     `json:"frame_index,omitempty" description:"inspect: stack frame to use (0 is innermost). Defaults to the innermost frame in the project's own code."`
	VariablesReference int      `json:"variables_reference,omitempty" description:"inspect: expand the children of a structured value, using the ref number shown in an earlier result."`
	Note               string   `json:"note,omitempty" description:"inspect: what you are checking, recorded with the observation."`

	// verdict
	HypothesisID string   `json:"hypothesis_id,omitempty" description:"verdict: the hypothesis to decide. Omit to record the overall outcome. inspect: file the observation as evidence for this hypothesis."`
	Status       string   `json:"status,omitempty" enum:"confirmed,refuted,inconclusive" description:"verdict: status of the hypothesis."`
	Summary      string   `json:"summary,omitempty" description:"verdict: what the evidence shows."`
	Evidence     []string `json:"evidence,omitempty" description:"verdict: observation ids the verdict rests on. Defaults to every observation linked to the hypothesis."`
	Outcome      string   `json:"outcome,omitempty" enum:"root_cause_found,not_reproduced,inconclusive" description:"verdict without hypothesis_id: overall outcome of the investigation."`
	Conclusion   string   `json:"conclusion,omitempty" description:"verdict without hypothesis_id: the conclusion, including the root cause and where to fix it."`

	// report
	InvestigationID string `json:"investigation_id,omitempty" description:"report: id of an earlier investigation to read. Defaults to the current one."`
}

// DebugInvestigateMetadata is attached to responses for the UI.
type DebugInvestigateMetadata struct {
	Action          string `json:"action"`
	InvestigationID string `json:"investigation_id,omitempty"`
}

// liveDebuggerDeps are the collaborators of the tools, injectable for tests.
type liveDebuggerDeps struct {
	workDir     string
	cfg         config.ToolLiveDebugger
	dbg         config.ToolDebugger
	permissions permission.Service
	// runnerFor returns the runner of a chat session.
	runnerFor func(sessionID string) *debugger.Runner
	// activeRunners lists chat sessions with a live investigation.
	activeRunner func(sessionID string) (*debugger.Runner, bool)
	activeIDs    func() []string
	// pidAllowed validates an attach target.
	pidAllowed func(pid int) error
}

// NewLiveDebuggerTools builds debug_investigate and, when voice is enabled
// in the config, debug_ask.
func NewLiveDebuggerTools(permissions permission.Service, workDir string, cfg config.ToolLiveDebugger, dbg config.ToolDebugger) []fantasy.AgentTool {
	deps := liveDebuggerDeps{workDir: workDir, cfg: cfg, dbg: dbg, permissions: permissions}
	deps.fill()
	out := []fantasy.AgentTool{newLiveDebuggerTool(deps)}
	if cfg.VoiceEnabled() {
		out = append(out, newLiveDebuggerAskTool(deps))
	}
	return out
}

func (d *liveDebuggerDeps) fill() {
	if d.runnerFor == nil {
		d.runnerFor = func(sessionID string) *debugger.Runner {
			return debugger.RunnerFor(debugger.RunnerConfig{
				Root:      d.workDir,
				SessionID: sessionID,
				Options: debugger.Options{
					DlvPath:       d.dbg.DlvPath,
					ActionTimeout: d.dbg.GetActionTimeout(),
					PythonPath:    d.cfg.PythonPath,
					NodePath:      d.cfg.NodePath,
					JSDebugPath:   d.cfg.JSDebugPath,
				},
			})
		}
	}
	if d.activeRunner == nil {
		d.activeRunner = debugger.ActiveRunner
	}
	if d.activeIDs == nil {
		d.activeIDs = debugger.ActiveRunners
	}
	if d.pidAllowed == nil {
		d.pidAllowed = defaultAttachPIDCheck
	}
}

// defaultAttachPIDCheck refuses PIDs that can never be a sensible debug
// target: this process, its parent and the system pseudo-processes.
func defaultAttachPIDCheck(pid int) error {
	switch {
	case pid <= 4:
		return fmt.Errorf("process %d is a system process", pid)
	case pid == os.Getpid():
		return errors.New("refusing to attach the debugger to the agent's own process")
	case pid == os.Getppid():
		return errors.New("refusing to attach the debugger to the agent's parent process")
	}
	return nil
}

func newLiveDebuggerTool(deps liveDebuggerDeps) fantasy.AgentTool {
	deps.fill()
	return fantasy.NewAgentTool(
		LiveDebuggerToolName,
		liveDebuggerToolDescription,
		func(ctx context.Context, p DebugInvestigateParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			action := strings.ToLower(strings.TrimSpace(p.Action))
			if !slices.Contains(liveDebuggerActions, action) {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Unknown action %q; use one of: %s.", p.Action, strings.Join(liveDebuggerActions, ", "))), nil
			}
			sessionID := tools.GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, errors.New("session ID is required for debug_investigate")
			}
			resp, err := deps.run(ctx, call, sessionID, action, p)
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			return fantasy.WithResponseMetadata(resp, DebugInvestigateMetadata{Action: action}), nil
		},
	)
}

// permit asks the user for permission and reports whether to proceed. A
// denial is turned into the standard denied response.
func (d *liveDebuggerDeps) permit(ctx context.Context, call fantasy.ToolCall, sessionID, action, description string, params DebugInvestigateParams, safe bool) (bool, fantasy.ToolResponse, error) {
	if d.permissions == nil {
		return false, fantasy.NewTextErrorResponse("Permission service is unavailable, so the debugger was not started."), nil
	}
	ok, err := d.permissions.Request(ctx, permission.CreatePermissionRequest{
		SessionID:   sessionID,
		ToolCallID:  call.ID,
		ToolName:    LiveDebuggerToolName,
		Action:      action,
		Description: description,
		Path:        d.workDir,
		Params:      params,
		Safe:        safe,
	})
	if err != nil {
		return false, fantasy.ToolResponse{}, err
	}
	if !ok {
		return false, tools.NewPermissionDeniedResponse(d.permissions), nil
	}
	return true, fantasy.ToolResponse{}, nil
}

func (d *liveDebuggerDeps) run(ctx context.Context, call fantasy.ToolCall, sessionID, action string, p DebugInvestigateParams) (fantasy.ToolResponse, error) {
	runner := d.runnerFor(sessionID)

	switch action {
	case "start":
		return d.start(ctx, call, sessionID, runner, p)

	case "probe":
		if len(p.Probes) == 0 && len(p.RemoveProbes) == 0 {
			return fantasy.NewTextErrorResponse("probe needs probes to place or remove_probes."), nil
		}
		if ok, resp, err := d.permit(ctx, call, sessionID, action, describeProbes(p), p, false); !ok || err != nil {
			return resp, err
		}
		return d.probe(ctx, runner, p), nil

	case "continue":
		mode, ok := debugger.ParseResumeMode(p.Mode)
		if !ok {
			return fantasy.NewTextErrorResponse("mode must be continue, next, step_in or step_out."), nil
		}
		if ok, resp, err := d.permit(ctx, call, sessionID, action, "Resume the debugged program ("+string(mode)+")", p, false); !ok || err != nil {
			return resp, err
		}
		res, err := runner.Resume(ctx, mode)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return fantasy.NewTextResponse(d.formatStop(runner, res)), nil

	case "inspect":
		exprs := nonEmptyStrings(p.Expressions)
		safe := len(exprs) == 0
		desc := "Inspect the stopped program"
		if !safe {
			desc = "Evaluate in the debugged program: " + strings.Join(exprs, "; ")
		}
		if ok, resp, err := d.permit(ctx, call, sessionID, action, desc, p, safe); !ok || err != nil {
			return resp, err
		}
		res, err := runner.Inspect(ctx, debugger.InspectRequest{
			FrameIndex: p.FrameIndex, Expressions: exprs, VariablesReference: p.VariablesReference,
			HypothesisID: p.HypothesisID, Note: p.Note,
		})
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		if res.Observation == nil {
			return fantasy.NewTextResponse(formatChildren(res.Children)), nil
		}
		return fantasy.NewTextResponse(d.formatObservation(runner, res.Observation) + "\nRecorded as " + res.Observation.ID + "."), nil

	case "verdict":
		if ok, resp, err := d.permit(ctx, call, sessionID, action, "Record a debugging verdict", p, true); !ok || err != nil {
			return resp, err
		}
		msg, err := runner.Verdict(debugger.VerdictRequest{
			HypothesisID: p.HypothesisID, Status: debugger.HypothesisStatus(strings.ToLower(p.Status)), Summary: p.Summary,
			Evidence: p.Evidence, Outcome: p.Outcome, Conclusion: p.Conclusion,
		})
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		if p.HypothesisID == "" {
			path, _, rerr := runner.Report()
			if rerr == nil {
				msg += "\nReport: " + path
			}
		}
		return fantasy.NewTextResponse(msg), nil

	case "report":
		if ok, resp, err := d.permit(ctx, call, sessionID, action, "Read the debugging report", p, true); !ok || err != nil {
			return resp, err
		}
		return d.report(runner, p), nil

	case "stop":
		if ok, resp, err := d.permit(ctx, call, sessionID, action, "Stop the debug session", p, true); !ok || err != nil {
			return resp, err
		}
		msg, err := runner.Stop()
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return fantasy.NewTextResponse(msg), nil
	}
	return fantasy.NewTextErrorResponse("Unsupported action."), nil
}

func (d *liveDebuggerDeps) start(ctx context.Context, call fantasy.ToolCall, sessionID string, runner *debugger.Runner, p DebugInvestigateParams) (fantasy.ToolResponse, error) {
	var kind debugger.Kind
	if p.Language != "" {
		k, ok := debugger.ParseKind(p.Language)
		if !ok {
			return fantasy.NewTextErrorResponse("language must be go, python or node."), nil
		}
		kind = k
	}

	var desc string
	if p.AttachPID > 0 {
		if !d.cfg.AttachAllowed() {
			return fantasy.NewTextErrorResponse("Attaching the debugger to a running process is disabled. The user can enable it with the tools.live_debugger.allow_attach setting; otherwise start the program under the debugger with a target."), nil
		}
		if err := d.pidAllowed(p.AttachPID); err != nil {
			return fantasy.NewTextErrorResponse("Cannot attach: " + err.Error()), nil
		}
		desc = fmt.Sprintf("Attach a debugger to running process %d. The process will be paused while it is inspected and keeps running afterwards. Only approve if you recognise this process.", p.AttachPID)
	} else {
		if strings.TrimSpace(p.Target) == "" {
			// Help the model by listing what this repository offers.
			var b strings.Builder
			b.WriteString("start needs a target, the command to debug.")
			for _, s := range debugger.SuggestLaunches(d.workDir) {
				fmt.Fprintf(&b, "\n- %s", s.Command)
			}
			return fantasy.NewTextErrorResponse(b.String()), nil
		}
		desc = "Run under the debugger: " + strings.TrimSpace(p.Target+" "+strings.Join(p.Args, " "))
	}
	if len(nonEmptyStrings(p.Hypotheses)) == 0 {
		return fantasy.NewTextErrorResponse("start needs at least one hypothesis: a falsifiable statement of what you think is wrong."), nil
	}

	if ok, resp, err := d.permit(ctx, call, sessionID, "start", desc, p, false); !ok || err != nil {
		return resp, err
	}

	probes := make([]debugger.ProbeSpec, len(p.Probes))
	for i, pp := range p.Probes {
		probes[i] = toProbeSpec(pp)
	}
	res, err := runner.Start(ctx, debugger.StartRequest{
		Title: p.Title, Goal: p.Goal, Target: p.Target, Language: kind, Args: p.Args, AttachPID: p.AttachPID,
		Hypotheses: p.Hypotheses, Probes: probes, BreakOnExceptions: p.BreakOnExceptions, ErrorOutput: p.ErrorOutput,
		Limits: debugger.Limits{
			MaxDurationSeconds: lowerLimit(p.MaxSeconds, int(d.cfg.GetMaxRuntime().Seconds())),
			MaxSteps:           lowerLimit(p.MaxSteps, d.cfg.GetMaxSteps()),
			StepWaitSeconds:    lowerLimit(p.StepWaitSeconds, int(d.cfg.GetStepWait().Seconds())),
		},
	})
	if err != nil {
		var missing *debugger.AdapterMissingError
		msg := err.Error()
		if errors.As(err, &missing) {
			msg = "Cannot start debugging: " + missing.Error() + "\nTell the user what to install; the investigation was not started."
		} else {
			msg = "Failed to start debugging: " + msg
		}
		if res != nil && res.Investigation != nil {
			msg += "\nThe failed attempt was recorded as " + res.Investigation.ID + "."
		}
		return fantasy.NewTextErrorResponse(msg), nil
	}
	return fantasy.NewTextResponse(d.formatStart(res)), nil
}

func lowerLimit(requested, configured int) int {
	if requested <= 0 {
		return configured
	}
	return min(requested, configured)
}

func toProbeSpec(p DebugProbeParam) debugger.ProbeSpec {
	return debugger.ProbeSpec{
		HypothesisID: strings.TrimSpace(p.HypothesisID), Kind: debugger.ProbeKind(strings.ToLower(p.Kind)),
		File: p.File, Line: p.Line, Condition: p.Condition, HitCondition: p.HitCondition,
		LogMessage: p.LogMessage, Expressions: p.Expressions, MaxHits: p.MaxHits,
	}
}

func describeProbes(p DebugInvestigateParams) string {
	var parts []string
	for _, pp := range p.Probes {
		s := fmt.Sprintf("%s:%d", pp.File, pp.Line)
		if pp.Condition != "" {
			s += " if " + pp.Condition
		}
		if pp.LogMessage != "" {
			s += " log " + pp.LogMessage
		}
		if len(pp.Expressions) > 0 {
			s += " eval " + strings.Join(pp.Expressions, "; ")
		}
		parts = append(parts, s)
	}
	desc := "Place debugger probes: " + strings.Join(parts, " | ")
	if len(p.RemoveProbes) > 0 {
		desc += " (remove " + strings.Join(p.RemoveProbes, ", ") + ")"
	}
	return desc
}

func nonEmptyStrings(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (d *liveDebuggerDeps) probe(ctx context.Context, runner *debugger.Runner, p DebugInvestigateParams) fantasy.ToolResponse {
	var b strings.Builder
	var failed bool
	for _, id := range p.RemoveProbes {
		if err := runner.RemoveProbe(ctx, strings.TrimSpace(id)); err != nil {
			failed = true
			fmt.Fprintf(&b, "Could not remove %s: %v\n", id, err)
			continue
		}
		fmt.Fprintf(&b, "Removed probe %s.\n", id)
	}
	for _, pp := range p.Probes {
		probe, err := runner.AddProbe(ctx, toProbeSpec(pp))
		if err != nil {
			failed = true
			fmt.Fprintf(&b, "Could not place a probe at %s:%d: %v\n", pp.File, pp.Line, err)
			continue
		}
		b.WriteString("Placed " + d.describeProbe(runner.Investigation(), probe) + "\n")
	}
	if inv := runner.Investigation(); inv != nil {
		b.WriteString("Active probes:\n")
		for _, pr := range inv.ActiveProbes() {
			fmt.Fprintf(&b, "- %s\n", d.describeProbe(inv, pr))
		}
	}
	text := strings.TrimRight(b.String(), "\n")
	if failed && len(p.Probes)+len(p.RemoveProbes) == 1 {
		return fantasy.NewTextErrorResponse(text)
	}
	return fantasy.NewTextResponse(text)
}

func (d *liveDebuggerDeps) describeProbe(inv *debugger.Investigation, p *debugger.Probe) string {
	dir := d.workDir
	if inv != nil && inv.Dir != "" {
		dir = inv.Dir
	}
	loc := fmt.Sprintf("%s:%d", relPath(dir, p.File), p.Line)
	if p.ActualLine != 0 && p.ActualLine != p.Line {
		loc += fmt.Sprintf(" (moved to line %d)", p.ActualLine)
	}
	s := fmt.Sprintf("%s %s at %s", p.ID, p.Kind, loc)
	if p.HypothesisID != "" {
		s += " for " + p.HypothesisID
	}
	if p.Condition != "" {
		s += " if " + p.Condition
	}
	if p.HitCondition != "" {
		s += " hit " + p.HitCondition
	}
	if p.LogMessage != "" {
		s += " log " + strings.TrimSpace(p.LogMessage)
	}
	if len(p.Expressions) > 0 {
		s += " eval " + strings.Join(p.Expressions, "; ")
	}
	if p.Verified {
		s += " [verified]"
	} else {
		s += " [not verified"
		if p.Message != "" {
			s += ": " + p.Message
		}
		s += "]"
	}
	return s
}

func (d *liveDebuggerDeps) report(runner *debugger.Runner, p DebugInvestigateParams) fantasy.ToolResponse {
	var path, md string
	if id := strings.TrimSpace(p.InvestigationID); id != "" {
		inv, err := runner.Store().Load(id)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error())
		}
		path = filepath.Join(runner.Store().Dir(id), debugger.ReportFile)
		md = debugger.RenderReport(inv)
	} else {
		var err error
		path, md, err = runner.Report()
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error())
		}
	}
	if len(md) > maxReportChars {
		md = md[:maxReportChars] + "\n...(report truncated; the full text is in the file)"
	}
	return fantasy.NewTextResponse("Report saved to " + path + "\n\n" + md)
}

// ---- formatting ----

func relPath(dir, path string) string {
	if path == "" {
		return ""
	}
	if dir != "" {
		if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(path)
}

func (d *liveDebuggerDeps) formatStart(res *debugger.StartResult) string {
	inv := res.Investigation
	var b strings.Builder
	adapter := res.Adapter
	if adapter == "" {
		adapter = inv.Language.AdapterName()
	}
	fmt.Fprintf(&b, "Investigation %s started: %s (%s).\n", inv.ID, inv.Target, adapter)
	switch res.State {
	case debugger.StateStopped:
		b.WriteString("The program is paused at its entry point. Place probes, then continue.\n")
	case debugger.StateRunning:
		b.WriteString("The program is running. Place probes, then continue to wait for the next stop.\n")
	case debugger.StateExited:
		b.WriteString("The program already exited. Its output is in the report.\n")
	}
	b.WriteString("Hypotheses:\n")
	for _, h := range inv.Hypotheses {
		fmt.Fprintf(&b, "- %s: %s\n", h.ID, h.Statement)
	}
	if active := inv.ActiveProbes(); len(active) > 0 {
		b.WriteString("Probes:\n")
		for _, p := range active {
			fmt.Fprintf(&b, "- %s\n", d.describeProbe(inv, p))
		}
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(&b, "Note: %s\n", w)
	}
	fmt.Fprintf(&b, "Limits: %ds total, %d steps, %ds per wait. Record: %s",
		inv.Limits.MaxDurationSeconds, inv.Limits.MaxSteps, inv.Limits.StepWaitSeconds,
		filepath.ToSlash(filepath.Join(debugger.StoreDir, inv.ID, debugger.InvestigationFile)))
	return b.String()
}

func (d *liveDebuggerDeps) formatStop(runner *debugger.Runner, res *debugger.StopResult) string {
	var b strings.Builder
	b.WriteString(res.Message)
	b.WriteString("\n")
	for _, l := range res.LogObservations[:min(len(res.LogObservations), 20)] {
		fmt.Fprintf(&b, "log %s (%s): %s\n", l.ID, l.ProbeID, l.Output)
	}
	if extra := len(res.LogObservations) - 20; extra > 0 {
		fmt.Fprintf(&b, "...and %d more log observations (see the report).\n", extra)
	}
	if res.Observation != nil && res.Observation.Kind != debugger.ObsExit {
		b.WriteString(d.formatObservation(runner, res.Observation))
		fmt.Fprintf(&b, "\nRecorded as %s.", res.Observation.ID)
	} else if res.Observation != nil && res.Observation.Output != "" {
		fmt.Fprintf(&b, "Program output (tail):\n%s\n", res.Observation.Output)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (d *liveDebuggerDeps) formatObservation(runner *debugger.Runner, o *debugger.Observation) string {
	dir := d.workDir
	if inv := runner.Investigation(); inv != nil && inv.Dir != "" {
		dir = inv.Dir
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Observation %s (%s)", o.ID, o.Kind)
	if o.File != "" {
		fmt.Fprintf(&b, " at %s:%d", relPath(dir, o.File), o.Line)
		if o.Func != "" {
			fmt.Fprintf(&b, " in %s", o.Func)
		}
	}
	if o.ProbeID != "" {
		fmt.Fprintf(&b, ", probe %s", o.ProbeID)
	}
	if len(o.HypothesisIDs) > 0 {
		fmt.Fprintf(&b, ", tests %s", strings.Join(o.HypothesisIDs, "/"))
	}
	b.WriteString("\n")
	if o.Note != "" {
		fmt.Fprintf(&b, "%s\n", o.Note)
	}
	if len(o.Values) > 0 {
		b.WriteString("Expressions:\n")
		for _, v := range o.Values {
			if v.Error != "" {
				fmt.Fprintf(&b, "  %s -> error: %s\n", v.Expression, oneLineTool(v.Error))
				continue
			}
			fmt.Fprintf(&b, "  %s = %s%s\n", v.Expression, oneLineTool(v.Value), typeNote(v.Type))
			for _, c := range v.Children {
				fmt.Fprintf(&b, "    %s = %s%s\n", c.Name, oneLineTool(c.Value), typeNote(c.Type))
			}
		}
	}
	if len(o.Locals) > 0 {
		b.WriteString("Locals:\n")
		for i, v := range o.Locals {
			if i >= 16 {
				fmt.Fprintf(&b, "  ...and %d more (see the report)\n", len(o.Locals)-i)
				break
			}
			fmt.Fprintf(&b, "  %s = %s%s\n", v.Name, oneLineTool(v.Value), typeNote(v.Type))
		}
	}
	if len(o.Frames) > 0 {
		b.WriteString("Stack:\n")
		for i, f := range o.Frames {
			if i >= 8 {
				break
			}
			if f.File != "" {
				fmt.Fprintf(&b, "  %d %s %s:%d\n", f.Index, f.Name, relPath(dir, f.File), f.Line)
			} else {
				fmt.Fprintf(&b, "  %d %s\n", f.Index, f.Name)
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatChildren(children []debugger.VarRecord) string {
	if len(children) == 0 {
		return "(no children)"
	}
	var b strings.Builder
	for _, c := range children {
		fmt.Fprintf(&b, "%s = %s%s\n", c.Name, oneLineTool(c.Value), typeNote(c.Type))
	}
	return strings.TrimRight(b.String(), "\n")
}

func typeNote(t string) string {
	if t == "" {
		return ""
	}
	return " (" + t + ")"
}

func oneLineTool(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ---- voice ----

// DebugAskParams is the input schema for debug_ask.
type DebugAskParams struct {
	Question string `json:"question" description:"The question about the live debug session, as the user asked it."`
}

func newLiveDebuggerAskTool(deps liveDebuggerDeps) fantasy.AgentTool {
	deps.fill()
	return fantasy.NewAgentTool(
		LiveDebuggerAskToolName,
		liveDebuggerAskDescription,
		func(ctx context.Context, p DebugAskParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if strings.TrimSpace(p.Question) == "" {
				return fantasy.NewTextErrorResponse("A question is required."), nil
			}
			text, ok := deps.ask(ctx, tools.GetSessionFromContext(ctx), p.Question)
			if !ok {
				return fantasy.NewTextResponse("There is no live debug session right now."), nil
			}
			return fantasy.NewTextResponse(text), nil
		},
	)
}

// ask finds the investigation to query: the one of the calling session, or
// the only live one when the question comes from another session such as a
// voice call.
func (d *liveDebuggerDeps) ask(ctx context.Context, sessionID, question string) (string, bool) {
	var runner *debugger.Runner
	if r, ok := d.activeRunner(sessionID); ok {
		runner = r
	} else if ids := d.activeIDs(); len(ids) == 1 {
		if r, ok := d.activeRunner(ids[0]); ok {
			runner = r
		}
	}
	if runner == nil {
		return "", false
	}
	brief := runner.Answer(ctx, question)
	if !brief.Active {
		return "", false
	}
	return voice.ToSpoken(brief.Text, voice.PhrasesFor("en"), 500), true
}

// AskLiveDebugger answers a spoken question about the live debug session
// of sessionID (or the only live one), returning a short speakable answer.
// It is the entry point for the voice assistant: ok is false when no
// investigation is active, in which case the caller should answer normally.
func AskLiveDebugger(ctx context.Context, sessionID, question string) (string, bool) {
	deps := liveDebuggerDeps{}
	deps.fill()
	return deps.ask(ctx, sessionID, question)
}

// LiveDebuggerActive reports whether sessionID (or, when it is empty, any
// session) has a live debug investigation. The voice gateway uses it to
// decide whether to mention debug_ask in its prompt.
func LiveDebuggerActive(sessionID string) bool {
	if sessionID != "" {
		if _, ok := debugger.ActiveRunner(sessionID); ok {
			return true
		}
	}
	return len(debugger.ActiveRunners()) > 0
}
