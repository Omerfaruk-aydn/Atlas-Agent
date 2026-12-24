// Package nativedbg implements built-in debug backends that speak DAP
// in-process, so Atlas can debug programs without external adapter binaries:
// a native ptrace/Win32 debugger for compiled Go binaries on Windows x64 and
// Linux amd64/arm64, a stdlib Python tracer with thread, subprocess and
// Windows PID-attach support, and a Node.js inspector (CDP) driver that also
// drives package managers and test runners.
package nativedbg

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrUnsupported reports that the built-in backends cannot serve a launch
// configuration; callers may then fall back to external adapter guidance.
var ErrUnsupported = errors.New("native backend does not support this target")

// Options carries interpreter overrides shared with the debugger package.
type Options struct {
	PythonPath string
	NodePath   string
}

// LaunchConfig is a protocol-independent launch or attach description.
type LaunchConfig struct {
	Kind      string
	Request   string
	Dir       string
	Arguments map[string]any
	PID       int
}

// Sink receives asynchronous debug events from a backend.
type Sink interface {
	Output(text, category string)
	Stopped(reason string, threadID int, description, text string)
	Exited(code int)
	Terminated()
}

// Capabilities mirrors the subset of DAP initialize capabilities the built-in
// backends implement.
type Capabilities struct {
	ConfigurationDone bool
	Conditional       bool
	HitConditional    bool
	LogPoints         bool
	ExceptionFilters  []ExceptionFilter
}

// ExceptionFilter describes one exception breakpoint filter.
type ExceptionFilter struct {
	Filter      string
	Label       string
	Default     bool
	Description string
}

// SourceBreakpoint is a breakpoint request for one source line.
type SourceBreakpoint struct {
	Line         int
	Column       int
	Condition    string
	HitCondition string
	LogMessage   string
}

// BreakpointResult is the adapter's verdict for a source breakpoint.
type BreakpointResult struct {
	Verified bool
	Line     int
	Message  string
}

// ThreadInfo is one debuggee thread/goroutine.
type ThreadInfo struct {
	ID   int
	Name string
}

// FrameInfo is one stack frame.
type FrameInfo struct {
	ID      int
	Name    string
	File    string
	Line    int
	Column  int
	Address string
	Module  string
}

// ScopeInfo is one variable scope of a frame.
type ScopeInfo struct {
	Name               string
	VariablesReference int
	Expensive          bool
}

// VariableInfo is one variable in a scope or object.
type VariableInfo struct {
	Name               string
	Value              string
	Type               string
	VariablesReference int
}

// EvalInfo is the result of evaluating an expression.
type EvalInfo struct {
	Result             string
	Type               string
	VariablesReference int
}

// Backend is the language-specific debugging engine behind the DAP server.
type Backend interface {
	Launch(ctx context.Context, cfg LaunchConfig, sink Sink) error
	Capabilities() Capabilities

	SetBreakpoints(ctx context.Context, file string, bps []SourceBreakpoint) ([]BreakpointResult, error)
	SetExceptionBreakpoints(ctx context.Context, filters []string) error
	ConfigurationDone(ctx context.Context) error

	Continue(ctx context.Context, threadID int) error
	Next(ctx context.Context, threadID int) error
	StepIn(ctx context.Context, threadID int) error
	StepOut(ctx context.Context, threadID int) error
	Pause(ctx context.Context, threadID int) error

	Threads(ctx context.Context) ([]ThreadInfo, error)
	StackTrace(ctx context.Context, threadID, start, levels int) ([]FrameInfo, error)
	Scopes(ctx context.Context, frameID int) ([]ScopeInfo, error)
	Variables(ctx context.Context, ref, start, count int) ([]VariableInfo, error)
	Evaluate(ctx context.Context, expr string, frameID int) (EvalInfo, error)

	Disconnect(ctx context.Context, terminate bool) error
}

// argString reads a string field from a launch argument map.
func argString(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// argBool reads a bool launch argument.
func argBool(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true")
	}
	return false
}

// argStrings reads a string list launch argument (JSON arrays decode to []any).
func argStrings(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			} else if item != nil {
				out = append(out, fmt.Sprint(item))
			}
		}
		return out
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	}
	return nil
}
