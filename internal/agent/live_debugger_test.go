package agent

import (
	"context"
	"encoding/json"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugger"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

// recordingPerms answers permission requests from a script and records them.
type recordingPerms struct {
	permission.Service
	mu       sync.Mutex
	requests []permission.CreatePermissionRequest
	allow    bool
}

func (p *recordingPerms) Request(_ context.Context, req permission.CreatePermissionRequest) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, req)
	return p.allow, nil
}

func (p *recordingPerms) Mode() permission.PermissionMode { return permission.ModeManual }

func (p *recordingPerms) last() permission.CreatePermissionRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests[len(p.requests)-1]
}

func (p *recordingPerms) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func debugCtx(session string) context.Context {
	return context.WithValue(context.Background(), tools.SessionIDContextKey, session)
}

func runDebugTool(t *testing.T, tool fantasy.AgentTool, ctx context.Context, input any) fantasy.ToolResponse {
	t.Helper()
	raw, err := json.Marshal(input)
	require.NoError(t, err)
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "call-1", Name: tool.Info().Name, Input: string(raw)})
	require.NoError(t, err)
	return resp
}

func debugWorkDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module dbgtool\n\ngo 1.21\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644))
	return root
}

func TestLiveDebuggerToolDescriptionAndRegistration(t *testing.T) {
	t.Parallel()
	require.Contains(t, liveDebuggerToolDescription, "hypothesis")
	require.Contains(t, liveDebuggerToolDescription, "Delve")
	require.Contains(t, liveDebuggerToolDescription, "attach_pid")
	for _, a := range liveDebuggerActions {
		require.Contains(t, liveDebuggerToolDescription, "`"+a+"`", "description must document %s", a)
	}

	off := false
	got := NewLiveDebuggerTools(&recordingPerms{}, t.TempDir(), config.ToolLiveDebugger{Voice: &off}, config.ToolDebugger{})
	require.Len(t, got, 1)
	require.Equal(t, LiveDebuggerToolName, got[0].Info().Name)
	got = NewLiveDebuggerTools(&recordingPerms{}, t.TempDir(), config.ToolLiveDebugger{}, config.ToolDebugger{})
	require.Len(t, got, 2)
	require.Equal(t, LiveDebuggerAskToolName, got[1].Info().Name)

	// The schema must expose every action as an enum.
	info := got[0].Info()
	b, err := json.Marshal(info.Parameters)
	require.NoError(t, err)
	for _, a := range liveDebuggerActions {
		require.Contains(t, string(b), a)
	}
}

func TestLiveDebuggerRejectsBadInput(t *testing.T) {
	t.Parallel()
	perms := &recordingPerms{allow: true}
	deps := liveDebuggerDeps{workDir: debugWorkDir(t), permissions: perms}
	tool := newLiveDebuggerTool(deps)
	ctx := debugCtx("s-bad")

	resp := runDebugTool(t, tool, ctx, map[string]any{"action": "explode"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "Unknown action")

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "start"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "needs a target")
	require.Contains(t, resp.Content, "go run .", "lists what the repository offers")

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "start", "target": "go run ."})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "hypothesis")
	require.Zero(t, perms.count(), "validation happens before asking the user")

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "start", "target": "go run .", "hypotheses": []string{"h"}, "language": "cobol"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "language")

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "continue", "mode": "sideways"})
	require.True(t, resp.IsError)

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "probe"})
	require.True(t, resp.IsError)

	// No session in the context is an error.
	raw := `{"action":"stop"}`
	_, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "x", Name: LiveDebuggerToolName, Input: raw})
	require.Error(t, err)
}

func TestLiveDebuggerActionsWithoutAnInvestigation(t *testing.T) {
	t.Parallel()
	perms := &recordingPerms{allow: true}
	tool := newLiveDebuggerTool(liveDebuggerDeps{workDir: debugWorkDir(t), permissions: perms})
	ctx := debugCtx("s-none")
	for _, in := range []map[string]any{
		{"action": "continue"},
		{"action": "inspect"},
		{"action": "probe", "probes": []map[string]any{{"file": "main.go", "line": 3}}},
		{"action": "verdict", "hypothesis_id": "h1", "status": "refuted", "summary": "x"},
		{"action": "report"},
	} {
		resp := runDebugTool(t, tool, ctx, in)
		require.True(t, resp.IsError, "%v: %s", in["action"], resp.Content)
		require.NotContains(t, resp.Content, "panic")
	}
	resp := runDebugTool(t, tool, ctx, map[string]any{"action": "stop"})
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "No investigation")
}

func TestLiveDebuggerPermissionDenied(t *testing.T) {
	t.Parallel()
	perms := &recordingPerms{allow: false}
	started := false
	runner := debugger.NewRunner(debugger.RunnerConfig{
		Root: debugWorkDir(t), SessionID: "s-deny",
		Launcher: func(context.Context, debugger.Options, debugger.LaunchSpec) (*debugger.Session, error) {
			started = true
			return nil, os.ErrInvalid
		},
	})
	tool := newLiveDebuggerTool(liveDebuggerDeps{
		workDir: runner.Store().Root, permissions: perms,
		runnerFor: func(string) *debugger.Runner { return runner },
	})
	resp := runDebugTool(t, tool, debugCtx("s-deny"), map[string]any{"action": "start", "target": "go run .", "hypotheses": []string{"x"}})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "denied")
	require.False(t, started, "a denied start must not launch anything")
	require.Equal(t, "start", perms.last().Action)
	require.False(t, perms.last().Safe)
	require.Contains(t, perms.last().Description, "go run .")
}

func TestLiveDebuggerPermissionSafetyClasses(t *testing.T) {
	t.Parallel()
	perms := &recordingPerms{allow: true}
	tool := newLiveDebuggerTool(liveDebuggerDeps{workDir: debugWorkDir(t), permissions: perms})
	ctx := debugCtx("s-safe")

	for _, tc := range []struct {
		input map[string]any
		safe  bool
	}{
		{map[string]any{"action": "verdict", "outcome": "inconclusive", "conclusion": "c"}, true},
		{map[string]any{"action": "report"}, true},
		{map[string]any{"action": "stop"}, true},
		{map[string]any{"action": "inspect"}, true},
		{map[string]any{"action": "inspect", "expressions": []string{"os.Getenv(\"X\")"}}, false},
		{map[string]any{"action": "continue"}, false},
		{map[string]any{"action": "probe", "probes": []map[string]any{{"file": "main.go", "line": 3, "expressions": []string{"x"}}}}, false},
	} {
		runDebugTool(t, tool, ctx, tc.input)
		got := perms.last()
		require.Equal(t, tc.safe, got.Safe, "%v", tc.input["action"])
	}
	// Evaluating expressions shows the user exactly what will run.
	runDebugTool(t, tool, ctx, map[string]any{"action": "inspect", "expressions": []string{"danger()"}})
	require.Contains(t, perms.last().Description, "danger()")
}

func TestLiveDebuggerAttachIsGuarded(t *testing.T) {
	t.Parallel()
	root := debugWorkDir(t)
	perms := &recordingPerms{allow: true}
	input := map[string]any{"action": "start", "attach_pid": 4242, "language": "go", "hypotheses": []string{"stuck"}}

	// Disabled by default: refused without even asking.
	tool := newLiveDebuggerTool(liveDebuggerDeps{workDir: root, permissions: perms})
	resp := runDebugTool(t, tool, debugCtx("s-att"), input)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "allow_attach")
	require.Zero(t, perms.count())

	// Enabled: our own and system PIDs are still refused.
	on := true
	cfg := config.ToolLiveDebugger{AllowAttach: &on}
	tool = newLiveDebuggerTool(liveDebuggerDeps{workDir: root, permissions: perms, cfg: cfg})
	for _, pid := range []int{os.Getpid(), os.Getppid(), 4, 0} {
		in := map[string]any{"action": "start", "attach_pid": pid, "language": "go", "hypotheses": []string{"x"}}
		resp = runDebugTool(t, tool, debugCtx("s-att"), in)
		if pid <= 0 {
			// attach_pid 0 means "no attach": falls through to the target check.
			require.True(t, resp.IsError)
			continue
		}
		require.True(t, resp.IsError, "pid %d", pid)
		require.Contains(t, resp.Content, "Cannot attach", "pid %d", pid)
	}
	require.Zero(t, perms.count())

	// A legitimate PID asks the user with the PID spelled out, and a
	// denial attaches nothing.
	denied := &recordingPerms{allow: false}
	attached := false
	runner := debugger.NewRunner(debugger.RunnerConfig{
		Root: root, SessionID: "s-att-2",
		Launcher: func(context.Context, debugger.Options, debugger.LaunchSpec) (*debugger.Session, error) {
			attached = true
			return nil, os.ErrInvalid
		},
	})
	tool = newLiveDebuggerTool(liveDebuggerDeps{
		workDir: root, permissions: denied, cfg: cfg,
		runnerFor:  func(string) *debugger.Runner { return runner },
		pidAllowed: func(int) error { return nil },
	})
	resp = runDebugTool(t, tool, debugCtx("s-att-2"), input)
	require.True(t, resp.IsError)
	require.False(t, attached)
	require.Contains(t, denied.last().Description, "4242")
	require.Contains(t, denied.last().Description, "Attach a debugger")
	require.False(t, denied.last().Safe)
}

func TestLiveDebuggerMissingAdapterGivesInstallGuidance(t *testing.T) {
	t.Parallel()
	root := debugWorkDir(t)
	runner := debugger.NewRunner(debugger.RunnerConfig{
		Root: root, SessionID: "s-missing",
		Launcher: func(context.Context, debugger.Options, debugger.LaunchSpec) (*debugger.Session, error) {
			return nil, &debugger.AdapterMissingError{
				Kind: debugger.KindPython, Adapter: "debugpy", Reason: "No module named debugpy",
				Guidance: "Install it with `python -m pip install debugpy`.",
			}
		},
	})
	tool := newLiveDebuggerTool(liveDebuggerDeps{
		workDir: root, permissions: &recordingPerms{allow: true},
		runnerFor: func(string) *debugger.Runner { return runner },
	})
	resp := runDebugTool(t, tool, debugCtx("s-missing"), map[string]any{"action": "start", "target": "go run .", "hypotheses": []string{"x"}})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "pip install debugpy")
	require.Contains(t, resp.Content, "Tell the user")
	require.Contains(t, resp.Content, "was recorded as dbg-")
}

func TestLiveDebuggerReportOfEarlierInvestigation(t *testing.T) {
	t.Parallel()
	root := debugWorkDir(t)
	store := debugger.Store{Root: root}
	inv := &debugger.Investigation{
		ID: "dbg-20260101-000000-abcdef", Title: "old one", Status: debugger.StatusFinished, Language: debugger.KindGo, Target: "go run .", Dir: root,
		Limits: debugger.Limits{}.WithDefaults(),
	}
	require.NoError(t, store.Save(inv))
	runner := debugger.NewRunner(debugger.RunnerConfig{Root: root, SessionID: "s-rep"})
	tool := newLiveDebuggerTool(liveDebuggerDeps{
		workDir: root, permissions: &recordingPerms{allow: true},
		runnerFor: func(string) *debugger.Runner { return runner },
	})
	resp := runDebugTool(t, tool, debugCtx("s-rep"), map[string]any{"action": "report", "investigation_id": inv.ID})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "old one")
	require.Contains(t, resp.Content, "report.md")

	resp = runDebugTool(t, tool, debugCtx("s-rep"), map[string]any{"action": "report", "investigation_id": "../../etc"})
	require.True(t, resp.IsError)
}

func TestLiveDebuggerAskWithoutInvestigation(t *testing.T) {
	t.Parallel()
	deps := liveDebuggerDeps{
		workDir:      t.TempDir(),
		activeRunner: func(string) (*debugger.Runner, bool) { return nil, false },
		activeIDs:    func() []string { return nil },
	}
	tool := newLiveDebuggerAskTool(deps)
	resp := runDebugTool(t, tool, debugCtx("s-ask"), map[string]any{"question": "why is x nil?"})
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "no live debug session")
	resp = runDebugTool(t, tool, debugCtx("s-ask"), map[string]any{"question": " "})
	require.True(t, resp.IsError)
}

// ---- end to end against a real Delve ----

func locateDelve(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("dlv"); err == nil {
		return p
	}
	candidate := filepath.Join(build.Default.GOPATH, "bin", "dlv"+debugger.ExeSuffix())
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	t.Skip("dlv not found; skipping the Delve end-to-end test")
	return ""
}

// TestLiveDebuggerEndToEndAgainstDelve drives the whole tool surface the
// way the model would: start, probe, continue, inspect, verdict, report,
// plus the voice question on the live session.
func TestLiveDebuggerEndToEndAgainstDelve(t *testing.T) {
	dlv := locateDelve(t)
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module e2e\n\ngo 1.21\n"), 0o644))
	src := `package main

import "fmt"

type config struct {
	Host     string
	Password string
}

func load(name string) *config {
	if name == "" {
		return nil
	}
	return &config{Host: name, Password: "hunter2-hunter2"}
}

func main() {
	var cfg *config = load("")
	password := "hunter2-hunter2"
	fmt.Println(cfg == nil, len(password))
}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o644))

	perms := &recordingPerms{allow: true}
	session := "s-e2e-" + t.Name()
	deps := liveDebuggerDeps{
		workDir: root, permissions: perms,
		dbg: config.ToolDebugger{DlvPath: dlv},
	}
	tool := newLiveDebuggerTool(deps)
	ask := newLiveDebuggerAskTool(deps)
	ctx, cancel := context.WithTimeout(debugCtx(session), 3*time.Minute)
	defer cancel()
	t.Cleanup(debugger.CloseAllRunners)

	resp := runDebugTool(t, tool, ctx, map[string]any{
		"action": "start", "target": "go run .", "title": "nil config",
		"hypotheses": []string{"cfg is nil because load returns nil for an empty name"},
		"probes":     []map[string]any{{"hypothesis_id": "h1", "file": "main.go", "line": 20, "expressions": []string{"cfg", "password"}}},
	})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "started")
	require.Contains(t, resp.Content, "paused at its entry point")
	require.Contains(t, resp.Content, "p1 breakpoint at main.go:20")

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "continue"})
	require.False(t, resp.IsError, resp.Content)
	t.Log(resp.Content)
	require.Contains(t, resp.Content, "Probe p1 hit")
	require.Contains(t, resp.Content, "cfg = ")
	require.Contains(t, resp.Content, "password = [REDACTED]")
	require.NotContains(t, resp.Content, "hunter2")
	require.Contains(t, resp.Content, "main.main")

	// The voice path answers from the same live state.
	resp = runDebugTool(t, ask, ctx, map[string]any{"question": "Why is cfg nil here?"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "cfg is")
	require.NotContains(t, resp.Content, "hunter2")
	spoken, ok := AskLiveDebugger(ctx, session, "where are we stopped?")
	require.True(t, ok)
	require.Contains(t, spoken, "line 20")

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "inspect", "hypothesis_id": "h1", "expressions": []string{"cfg == nil"}, "note": "is cfg nil?"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "cfg == nil = true")

	// Evidence exists now, so the verdict is accepted.
	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "verdict", "hypothesis_id": "h1", "status": "confirmed", "summary": "cfg is nil at main.go:20"})
	require.False(t, resp.IsError, resp.Content)
	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "verdict", "outcome": "root_cause_found", "conclusion": "load(\"\") returns nil and main never checks it"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Report:")

	resp = runDebugTool(t, tool, ctx, map[string]any{"action": "report"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "root cause found")
	require.NotContains(t, resp.Content, "hunter2")

	entries, err := os.ReadDir(filepath.Join(root, debugger.StoreDir))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	raw, err := os.ReadFile(filepath.Join(root, debugger.StoreDir, entries[0].Name(), debugger.InvestigationFile))
	require.NoError(t, err)
	require.False(t, strings.Contains(string(raw), "hunter2"))

	_, ok = AskLiveDebugger(ctx, session, "anything?")
	require.False(t, ok, "the investigation ended with the verdict")
}
