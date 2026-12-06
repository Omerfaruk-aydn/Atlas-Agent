package debugger

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeProject writes a Go-looking project and returns its root and the
// absolute path of main.go.
func fakeProject(t *testing.T) (root, mainGo string) {
	t.Helper()
	root = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.21\n"), 0o644))
	mainGo = filepath.Join(root, "main.go")
	require.NoError(t, os.WriteFile(mainGo, []byte("package main\n\nfunc main() {}\n"), 0o644))
	return root, mainGo
}

// fakeLauncher returns a Launcher that starts sessions against a fakeDAP.
func fakeLauncher(t *testing.T, configure func(f *fakeDAP)) Launcher {
	t.Helper()
	return func(ctx context.Context, opts Options, spec LaunchSpec) (*Session, error) {
		clientConn, serverConn := net.Pipe()
		f := newFakeDAP(serverConn)
		f.curFile, f.curLine = spec.Dir+string(filepath.Separator)+"main.go", 1
		if configure != nil {
			configure(f)
		}
		go f.serve()
		s := newSession(clientConn, Options{ActionTimeout: 5 * time.Second, LaunchTimeout: 10 * time.Second}, spec)
		t.Cleanup(func() {
			s.Close()
			serverConn.Close()
		})
		if err := s.launch(ctx); err != nil {
			s.Close()
			return nil, err
		}
		return s, nil
	}
}

func newTestRunner(t *testing.T, root string, configure func(f *fakeDAP)) *Runner {
	t.Helper()
	return NewRunner(RunnerConfig{Root: root, SessionID: "sess-" + t.Name(), Launcher: fakeLauncher(t, configure)})
}

func startReq(root string, limits Limits) StartRequest {
	return StartRequest{
		Title:      "nil config",
		Goal:       "Find why cfg is nil",
		Target:     "go run .",
		Hypotheses: []string{"x is nil because config load fails"},
		Limits:     limits,
	}
}

func TestRunnerRequiresHypothesis(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, nil)
	_, err := r.Start(t.Context(), StartRequest{Target: "go run ."})
	require.ErrorContains(t, err, "hypothesis")
}

func TestRunnerHypothesisProbeObservationVerdictReport(t *testing.T) {
	t.Parallel()
	root, mainGo := fakeProject(t)
	r := newTestRunner(t, root, nil)
	ctx := t.Context()

	res, err := r.Start(ctx, startReq(root, Limits{}))
	require.NoError(t, err)
	inv := res.Investigation
	require.Equal(t, StatusActive, inv.Status)
	require.Equal(t, KindGo, inv.Language)
	require.Len(t, inv.Hypotheses, 1)
	require.True(t, ValidID(inv.ID))

	// Probe: breakpoint with expressions to evaluate on every hit.
	p, err := r.AddProbe(ctx, ProbeSpec{
		HypothesisID: "h1", File: "main.go", Line: 3,
		Expressions: []string{"x", "count", "password", "cfg", "missing"},
	})
	require.NoError(t, err)
	require.Equal(t, "p1", p.ID)
	require.True(t, p.Verified)
	require.Equal(t, ProbeBreakpoint, p.Kind)

	// A verdict without evidence is refused.
	_, err = r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisConfirmed, Summary: "x is nil"})
	require.ErrorContains(t, err, "no recorded evidence")

	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, StateStopped, stop.State)
	require.NotNil(t, stop.Observation)
	obs := stop.Observation
	require.Equal(t, ObsHit, obs.Kind)
	require.Equal(t, "p1", obs.ProbeID)
	require.Equal(t, []string{"h1"}, obs.HypothesisIDs)
	require.Equal(t, 3, obs.Line)
	require.Equal(t, "main.process", obs.Func)
	require.NotEmpty(t, obs.Frames)

	// Locals and expressions were captured, with secrets redacted.
	locals := map[string]string{}
	for _, v := range obs.Locals {
		locals[v.Name] = v.Value
	}
	require.Equal(t, "nil", locals["x"])
	require.Equal(t, Redacted, locals["password"])
	require.NotContains(t, locals, "global1", "globals must be skipped")

	vals := map[string]ExprRecord{}
	for _, v := range obs.Values {
		vals[v.Expression] = v
	}
	require.Equal(t, "nil", vals["x"].Value)
	require.Equal(t, "3", vals["count"].Value)
	require.Equal(t, Redacted, vals["password"].Value)
	require.NotEmpty(t, vals["missing"].Error)
	require.NotContains(t, vals["cfg"].Value, "tok-1234567890abcdef")
	var sawHost, sawToken bool
	for _, c := range vals["cfg"].Children {
		if c.Name == "Host" {
			sawHost = c.Value == `"localhost"`
		}
		if c.Name == "APIToken" {
			sawToken = c.Value == Redacted
		}
	}
	require.True(t, sawHost && sawToken, "children: %+v", vals["cfg"].Children)

	// Manual inspection while stopped, tied to the hypothesis.
	insp, err := r.Inspect(ctx, InspectRequest{HypothesisID: "h1", Expressions: []string{"count"}, Note: "checking count"})
	require.NoError(t, err)
	require.Equal(t, ObsInspect, insp.Observation.Kind)
	require.Equal(t, "3", insp.Observation.Values[0].Value)

	// Expanding a structured value.
	exp, err := r.Inspect(ctx, InspectRequest{VariablesReference: 101})
	require.NoError(t, err)
	require.Len(t, exp.Children, 2)

	msg, err := r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisConfirmed, Summary: "x is nil at main.go:3 in main.process"})
	require.NoError(t, err)
	require.Contains(t, msg, "confirmed")

	_, err = r.Verdict(VerdictRequest{Outcome: OutcomeRootCause, Conclusion: "config load returned nil"})
	require.NoError(t, err)

	path, md, err := r.Report()
	require.NoError(t, err)
	require.FileExists(t, path)
	require.Contains(t, md, "x is nil because config load fails")
	require.Contains(t, md, "confirmed")
	require.Contains(t, md, "main.go:3")
	require.NotContains(t, md, "hunter2")
	require.NotContains(t, md, "tok-1234567890abcdef")

	// The investigation was persisted and round-trips.
	loaded, err := r.Store().Load(inv.ID)
	require.NoError(t, err)
	require.Equal(t, StatusFinished, loaded.Status)
	require.Equal(t, OutcomeRootCause, loaded.Verdict.Outcome)
	require.Equal(t, mainGo, loaded.Probes[0].File)
	require.Len(t, loaded.Observations, 2)
	raw, err := os.ReadFile(filepath.Join(r.Store().Dir(inv.ID), InvestigationFile))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "hunter2")
	require.FileExists(t, filepath.Join(r.Store().Dir(inv.ID), ReportFile))

	// The session is gone after the verdict.
	_, err = r.Resume(ctx, ResumeContinue)
	require.Error(t, err)
}

func TestRunnerRootCauseNeedsConfirmedHypothesis(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, nil)
	_, err := r.Start(t.Context(), startReq(root, Limits{}))
	require.NoError(t, err)
	_, err = r.Verdict(VerdictRequest{Outcome: OutcomeRootCause, Conclusion: "guess"})
	require.ErrorContains(t, err, "confirmed hypothesis")
	_, err = r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisRefuted})
	require.ErrorContains(t, err, "summary")
	_, err = r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisInconclusive})
	require.NoError(t, err)
}

func TestRunnerLogpointsRecordedWithoutStopping(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, func(f *fakeDAP) { f.loops = 0 })
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{}))
	require.NoError(t, err)

	lp, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", Kind: ProbeLogpoint, File: "main.go", Line: 2, Expressions: []string{"count"}})
	require.NoError(t, err)
	require.Equal(t, "count={count}", lp.LogMessage)
	_, err = r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", File: "main.go", Line: 5})
	require.NoError(t, err)

	res, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, res.Observation.Kind, "the logpoint must not stop the program")
	require.Len(t, res.LogObservations, 1)
	log := res.LogObservations[0]
	require.Equal(t, ObsLog, log.Kind)
	require.Equal(t, "p1", log.ProbeID)
	require.Equal(t, "count=3", log.Output)
	require.Equal(t, []string{"h1"}, log.HypothesisIDs)

	// Log evidence supports a verdict.
	_, err = r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisRefuted, Summary: "count was 3, not 0"})
	require.NoError(t, err)

	// Running on finishes the program and records the exit.
	res, err = r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, StateExited, res.State)
	require.NotNil(t, res.ExitCode)
	require.Equal(t, 0, *res.ExitCode)
	require.Contains(t, r.Investigation().ProgramOutput, "program finished")
}

func TestRunnerProbeMaxHitsRemovesProbe(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, func(f *fakeDAP) { f.loops = 3 })
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{}))
	require.NoError(t, err)
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3, MaxHits: 2})
	require.NoError(t, err)

	first, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, first.Observation.Kind)
	second, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, second.Observation.Kind)
	require.Contains(t, second.Observation.Note, "hit limit")

	third, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, StateExited, third.State, "the removed probe must no longer stop the program")
	require.True(t, r.Investigation().Probes[0].Removed)
}

func TestRunnerStepRecordsObservation(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, nil)
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{}))
	require.NoError(t, err)
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3})
	require.NoError(t, err)
	_, err = r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	res, err := r.Resume(ctx, ResumeNext)
	require.NoError(t, err)
	require.Equal(t, ObsStep, res.Observation.Kind)
	require.Equal(t, 4, res.Observation.Line)
}

func TestRunnerStepLimit(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, func(f *fakeDAP) { f.loops = 5 })
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{MaxSteps: 2}))
	require.NoError(t, err)
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3})
	require.NoError(t, err)
	_, err = r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	_, err = r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	_, err = r.Resume(ctx, ResumeContinue)
	require.ErrorContains(t, err, "step limit")
}

func TestRunnerPausesAHungProgramAfterStepWait(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, func(f *fakeDAP) { f.hang = true })
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{StepWaitSeconds: 1}))
	require.NoError(t, err)

	start := time.Now()
	res, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.True(t, res.TimedOut)
	require.Equal(t, StateStopped, res.State)
	require.Equal(t, ObsTimeout, res.Observation.Kind)
	require.Equal(t, "pause", res.Observation.Reason)
	require.Contains(t, res.Message, "paused")
	require.GreaterOrEqual(t, time.Since(start), time.Second)

	// The paused program can be inspected.
	insp, err := r.Inspect(ctx, InspectRequest{Expressions: []string{"count"}})
	require.NoError(t, err)
	require.Equal(t, "3", insp.Observation.Values[0].Value)
}

func TestRunnerKillsDebuggeeWhenTimeBudgetRunsOut(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, func(f *fakeDAP) { f.hang = true })
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{MaxDurationSeconds: 1, StepWaitSeconds: 30}))
	require.NoError(t, err)

	res, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.True(t, res.TimedOut)
	require.Equal(t, StateExited, res.State)

	require.Eventually(t, func() bool {
		return r.Investigation().Status == StatusTimedOut
	}, 3*time.Second, 20*time.Millisecond)
	_, err = r.Resume(ctx, ResumeContinue)
	require.Error(t, err)
	loaded, err := r.Store().Load(r.Investigation().ID)
	require.NoError(t, err)
	require.Equal(t, StatusTimedOut, loaded.Status)
}

func TestLimitsAreClamped(t *testing.T) {
	t.Parallel()
	l := Limits{MaxDurationSeconds: 999999, MaxSteps: 999999, StepWaitSeconds: 999999}.WithDefaults()
	require.Equal(t, CeilingMaxDurationSeconds, l.MaxDurationSeconds)
	require.Equal(t, CeilingMaxSteps, l.MaxSteps)
	require.Equal(t, CeilingStepWaitSeconds, l.StepWaitSeconds)
	d := Limits{}.WithDefaults()
	require.Equal(t, DefaultMaxDurationSeconds, d.MaxDurationSeconds)
}

func TestRunnerMissingAdapterIsAGuidedError(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := NewRunner(RunnerConfig{
		Root: root, SessionID: "missing",
		Launcher: func(context.Context, Options, LaunchSpec) (*Session, error) {
			return nil, &AdapterMissingError{Kind: KindGo, Adapter: "Delve", Reason: "dlv not found", Guidance: "Install it with go install."}
		},
	})
	res, err := r.Start(t.Context(), startReq(root, Limits{}))
	require.Error(t, err)
	var missing *AdapterMissingError
	require.ErrorAs(t, err, &missing)
	require.Contains(t, err.Error(), "go install")
	require.NotNil(t, res)

	loaded, lerr := r.Store().Load(res.Investigation.ID)
	require.NoError(t, lerr)
	require.Equal(t, StatusFailed, loaded.Status)
	require.Contains(t, strings.Join(loaded.Notes, " "), "Launch failed")
	require.False(t, r.Active())
}

func TestRunnerRejectsDuplicateProbeAndUnknownFile(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, nil)
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{}))
	require.NoError(t, err)
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3})
	require.NoError(t, err)
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3})
	require.ErrorContains(t, err, "already sits")
	_, err = r.AddProbe(ctx, ProbeSpec{File: "nope.go", Line: 3})
	require.ErrorContains(t, err, "does not exist")
	_, err = r.AddProbe(ctx, ProbeSpec{Kind: ProbeLogpoint, File: "main.go", Line: 4})
	require.ErrorContains(t, err, "log_message or expressions")
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 0})
	require.ErrorContains(t, err, "line")
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 9, HypothesisID: "h9"})
	require.ErrorContains(t, err, "unknown hypothesis")

	require.NoError(t, r.RemoveProbe(ctx, "p1"))
	require.ErrorContains(t, r.RemoveProbe(ctx, "p1"), "no active probe")
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3})
	require.NoError(t, err, "a removed probe frees its line")
}

func TestRunnerCapabilityChecks(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, func(f *fakeDAP) {
		f.caps.SupportsLogPoints = false
		f.caps.SupportsConditionalBreakpoints = false
	})
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{}))
	require.NoError(t, err)
	_, err = r.AddProbe(ctx, ProbeSpec{Kind: ProbeLogpoint, File: "main.go", Line: 3, LogMessage: "hi"})
	require.ErrorContains(t, err, "logpoints")
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3, Condition: "x == nil"})
	require.ErrorContains(t, err, "conditional")
}

func TestRunnerSecondStartWhileActiveIsRefused(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, nil)
	_, err := r.Start(t.Context(), startReq(root, Limits{}))
	require.NoError(t, err)
	_, err = r.Start(t.Context(), startReq(root, Limits{}))
	require.ErrorContains(t, err, "still active")
	msg, err := r.Stop()
	require.NoError(t, err)
	require.Contains(t, msg, "stopped")
	_, err = r.Start(t.Context(), startReq(root, Limits{}))
	require.NoError(t, err)
}

func TestRunnerStartBreakOnExceptions(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	var cmds func() []string
	r := newTestRunner(t, root, func(f *fakeDAP) { cmds = f.commands })
	req := startReq(root, Limits{})
	req.BreakOnExceptions = true
	_, err := r.Start(t.Context(), req)
	require.NoError(t, err)
	require.Contains(t, cmds(), "setExceptionBreakpoints")
}

func TestRunnerAnswerVoiceQuestions(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, nil)
	ctx := t.Context()

	require.False(t, r.Answer(ctx, "why is x nil?").Active, "no investigation yet")

	_, err := r.Start(ctx, startReq(root, Limits{}))
	require.NoError(t, err)
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 3})
	require.NoError(t, err)

	// Stopped at entry: answers from live state.
	b := r.Answer(ctx, "Why is x nil here?")
	require.True(t, b.Active)
	require.Contains(t, b.Text, "x is nil")
	require.Contains(t, b.Text, "of type *main.Config")
	require.Contains(t, b.Text, "Variables that are nil or empty here: x")
	require.NotContains(t, b.Text, "hunter2")

	b = r.Answer(ctx, "what is the password?")
	require.Contains(t, b.Text, Redacted)
	require.NotContains(t, b.Text, "hunter2")

	b = r.Answer(ctx, "who called this?")
	require.Contains(t, b.Text, "called from main.main")

	_, err = r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	b = r.Answer(ctx, "where are we?")
	require.Contains(t, b.Text, "line 3 of main.go")

	_, err = r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	b = r.Answer(ctx, "what happened?")
	require.Contains(t, b.Text, "exited with code 0")
}

func TestRunnerAnswerWhileRunning(t *testing.T) {
	t.Parallel()
	root, _ := fakeProject(t)
	r := newTestRunner(t, root, func(f *fakeDAP) { f.hang = true })
	ctx := t.Context()
	_, err := r.Start(ctx, startReq(root, Limits{StepWaitSeconds: 2}))
	require.NoError(t, err)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r.Resume(ctx, ResumeContinue)
	}()
	require.Eventually(t, func() bool { return r.Answer(ctx, "status?").Busy }, 2*time.Second, 20*time.Millisecond)
	<-done
}

func TestRegistryTracksActiveRunners(t *testing.T) {
	root, _ := fakeProject(t)
	id := "registry-" + t.Name()
	r := RunnerFor(RunnerConfig{Root: root, SessionID: id, Launcher: fakeLauncher(t, nil)})
	require.Same(t, r, RunnerFor(RunnerConfig{Root: root, SessionID: id}))
	_, ok := ActiveRunner(id)
	require.False(t, ok)
	_, err := r.Start(t.Context(), startReq(root, Limits{}))
	require.NoError(t, err)
	got, ok := ActiveRunner(id)
	require.True(t, ok)
	require.Same(t, r, got)
	require.Contains(t, ActiveRunners(), id)

	CloseAllRunners()
	_, ok = ActiveRunner(id)
	require.False(t, ok)
	require.Equal(t, StatusStopped, r.Investigation().Status)
}

func TestPickExceptionFilters(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"uncaught"}, pickExceptionFilters(newFakeDAP(nil).caps.ExceptionBreakpointFilters))
}
