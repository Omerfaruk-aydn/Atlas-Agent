package config

import (
	"fmt"
	"time"
)

// Bounds for the live debugger's safety limits. A configured value is
// clamped into these ranges.
const (
	liveDebuggerDefaultRuntime  = 10 * time.Minute
	liveDebuggerMaxRuntime      = time.Hour
	liveDebuggerDefaultStepWait = 60 * time.Second
	liveDebuggerMaxStepWait     = 10 * time.Minute
	liveDebuggerDefaultSteps    = 200
	liveDebuggerMaxSteps        = 1000
)

// ToolLiveDebugger configures the debug_investigate tool: hypothesis-driven
// debugging of Go, Python and Node programs through the Debug Adapter
// Protocol, with an optional voice query path (debug_ask). It builds on the
// debugger tool's Delve settings (tools.debugger.dlv_path and
// action_timeout) and is off by default because it runs the project's own
// code under a debugger.
type ToolLiveDebugger struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn on the debug_investigate tool so the agent can run a program under a real debugger (Delve for Go\\, debugpy for Python\\, js-debug for Node)\\, place breakpoints and logpoints at hypothesis locations\\, and record evidence before editing code.,default=false"`

	PythonPath  string `json:"python_path,omitempty" jsonschema:"description=Python interpreter used to run debugpy. Empty auto-detects the project's virtual environment then PATH."`
	NodePath    string `json:"node_path,omitempty" jsonschema:"description=Node.js binary used to run js-debug. Empty uses node on PATH."`
	JSDebugPath string `json:"js_debug_path,omitempty" jsonschema:"description=Path to js-debug's dapDebugServer.js (or an executable that takes 'port host'). Empty auto-detects a VS Code installation or ~/.atlas/js-debug."`

	MaxRuntime *time.Duration `json:"max_runtime,omitempty" jsonschema:"description=Wall-clock budget of one investigation. The debuggee is killed when it runs out.,default=10m,example=30m"`
	StepWait   *time.Duration `json:"step_wait,omitempty" jsonschema:"description=How long one continue or step waits for the next stop before the program is paused for inspection.,default=1m,example=2m"`
	MaxSteps   *int           `json:"max_steps,omitempty" jsonschema:"description=Maximum continue and step operations in one investigation.,default=200,example=500"`

	AllowAttach *bool `json:"allow_attach,omitempty" jsonschema:"description=Allow attaching the debugger to an already running process by PID (Go and Python). Every attach still asks for permission.,default=false"`
	Voice       *bool `json:"voice,omitempty" jsonschema:"description=Register the debug_ask tool so a voice call can ask about the live debug session and get a short spoken answer.,default=true"`
}

// IsEnabled reports whether the debug_investigate tool should be registered.
func (t ToolLiveDebugger) IsEnabled() bool {
	return ptrValOr(t.Enabled, false)
}

// GetMaxRuntime returns the investigation time budget.
func (t ToolLiveDebugger) GetMaxRuntime() time.Duration {
	return clampDuration(ptrValOr(t.MaxRuntime, liveDebuggerDefaultRuntime), time.Second, liveDebuggerMaxRuntime, liveDebuggerDefaultRuntime)
}

// GetStepWait returns how long a continue or step waits for a stop.
func (t ToolLiveDebugger) GetStepWait() time.Duration {
	return clampDuration(ptrValOr(t.StepWait, liveDebuggerDefaultStepWait), time.Second, liveDebuggerMaxStepWait, liveDebuggerDefaultStepWait)
}

// GetMaxSteps returns the step budget.
func (t ToolLiveDebugger) GetMaxSteps() int {
	n := ptrValOr(t.MaxSteps, liveDebuggerDefaultSteps)
	if n <= 0 {
		return liveDebuggerDefaultSteps
	}
	return min(n, liveDebuggerMaxSteps)
}

// AttachAllowed reports whether attaching to a running process may be
// requested at all.
func (t ToolLiveDebugger) AttachAllowed() bool {
	return ptrValOr(t.AllowAttach, false)
}

// VoiceEnabled reports whether the voice query tool is registered.
func (t ToolLiveDebugger) VoiceEnabled() bool {
	return ptrValOr(t.Voice, true)
}

// Validate rejects settings that cannot work.
func (t ToolLiveDebugger) Validate() error {
	if t.MaxRuntime != nil && *t.MaxRuntime < time.Second {
		return fmt.Errorf("live_debugger.max_runtime must be at least 1s, got %s", *t.MaxRuntime)
	}
	if t.StepWait != nil && *t.StepWait < time.Second {
		return fmt.Errorf("live_debugger.step_wait must be at least 1s, got %s", *t.StepWait)
	}
	if t.MaxSteps != nil && *t.MaxSteps < 1 {
		return fmt.Errorf("live_debugger.max_steps must be at least 1, got %d", *t.MaxSteps)
	}
	if t.MaxRuntime != nil && t.StepWait != nil && *t.StepWait > *t.MaxRuntime {
		return fmt.Errorf("live_debugger.step_wait (%s) cannot exceed max_runtime (%s)", *t.StepWait, *t.MaxRuntime)
	}
	return nil
}

func clampDuration(d, lo, hi, fallback time.Duration) time.Duration {
	if d < lo {
		return fallback
	}
	return min(d, hi)
}
