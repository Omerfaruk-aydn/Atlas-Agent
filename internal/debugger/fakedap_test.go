package debugger

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-dap"
	"github.com/stretchr/testify/require"
)

// fakeDAP is a scripted debug adapter speaking real DAP over an in-memory
// connection. It models a tiny program: executing "continue" walks the
// breakpoints the client set, in file/line order, printing logpoint
// messages and stopping at ordinary breakpoints, then exits.
type fakeDAP struct {
	conn net.Conn
	br   *bufio.Reader

	// Behavior knobs, set before serve starts.
	caps                  dap.Capabilities
	launchAfterConfigDone bool
	hang                  bool // continue never stops until paused
	loops                 int  // extra passes over the breakpoint list
	startDebuggingConfig  map[string]any
	failLaunch            string
	frameName             string
	vars                  map[string]string

	mu        sync.Mutex
	log       []string
	bps       map[string][]dap.SourceBreakpoint
	pending   *dap.LaunchRequest
	launchSeq int

	pos      int
	curFile  string
	curLine  int
	loopsRun int
	eventSeq int
}

type fakeLocal struct{ name, value, typ string }

func newFakeDAP(conn net.Conn) *fakeDAP {
	return &fakeDAP{
		conn: conn,
		br:   bufio.NewReader(conn),
		caps: dap.Capabilities{
			SupportsConfigurationDoneRequest:  true,
			SupportsConditionalBreakpoints:    true,
			SupportsHitConditionalBreakpoints: true,
			SupportsLogPoints:                 true,
			ExceptionBreakpointFilters: []dap.ExceptionBreakpointsFilter{
				{Filter: "uncaught", Label: "Uncaught exceptions", Default: true},
				{Filter: "raised", Label: "Raised exceptions"},
			},
		},
		frameName: "main.process",
		bps:       map[string][]dap.SourceBreakpoint{},
		vars: map[string]string{
			"x": "nil", "count": "3", "password": "hunter2-super-secret",
		},
	}
}

func (f *fakeDAP) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func (f *fakeDAP) record(cmd string) {
	f.mu.Lock()
	f.log = append(f.log, cmd)
	f.mu.Unlock()
}

func (f *fakeDAP) write(msg dap.Message) { _ = dap.WriteProtocolMessage(f.conn, msg) }

func (f *fakeDAP) respond(req dap.RequestMessage, body any) {
	base := req.GetRequest()
	f.write(&rawResponse{
		ProtocolMessage: dap.ProtocolMessage{Type: "response"},
		RequestSeq:      base.Seq, Success: true, Command: base.Command, Body: body,
	})
}

func (f *fakeDAP) fail(req dap.RequestMessage, msg string) {
	base := req.GetRequest()
	f.write(&rawResponse{
		ProtocolMessage: dap.ProtocolMessage{Type: "response"},
		RequestSeq:      base.Seq, Success: false, Command: base.Command, Message: msg,
	})
}

func (f *fakeDAP) event(e dap.Message) { f.write(e) }

func (f *fakeDAP) stopped(reason string) {
	f.event(&dap.StoppedEvent{Event: newDAPEvent("stopped"), Body: dap.StoppedEventBody{Reason: reason, ThreadId: 1, AllThreadsStopped: true}})
}

func (f *fakeDAP) output(text string, file string, line int) {
	body := dap.OutputEventBody{Category: "stdout", Output: text, Line: line}
	if file != "" {
		body.Source = &dap.Source{Path: file}
	}
	f.event(&dap.OutputEvent{Event: newDAPEvent("output"), Body: body})
}

func (f *fakeDAP) exit(code int) {
	f.event(&dap.ExitedEvent{Event: newDAPEvent("exited"), Body: dap.ExitedEventBody{ExitCode: code}})
	f.event(&dap.TerminatedEvent{Event: newDAPEvent("terminated")})
}

func (f *fakeDAP) serve() {
	for {
		raw, err := dap.ReadBaseMessage(f.br)
		if err != nil {
			return
		}
		msg, err := dap.DecodeProtocolMessage(raw)
		if err != nil {
			continue // a response to one of our reverse requests
		}
		if req, ok := msg.(dap.RequestMessage); ok {
			f.handle(req)
		}
	}
}

func (f *fakeDAP) sortedBreakpoints() []struct {
	file string
	bp   dap.SourceBreakpoint
} {
	f.mu.Lock()
	defer f.mu.Unlock()
	var all []struct {
		file string
		bp   dap.SourceBreakpoint
	}
	for file, bps := range f.bps {
		for _, bp := range bps {
			all = append(all, struct {
				file string
				bp   dap.SourceBreakpoint
			}{file, bp})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].file != all[j].file {
			return all[i].file < all[j].file
		}
		return all[i].bp.Line < all[j].bp.Line
	})
	return all
}

// run models resuming the program.
func (f *fakeDAP) run() {
	if f.hang {
		return
	}
	for {
		all := f.sortedBreakpoints()
		for f.pos < len(all) {
			item := all[f.pos]
			f.pos++
			if item.bp.LogMessage != "" {
				msg := item.bp.LogMessage
				for k, v := range f.vars {
					msg = strings.ReplaceAll(msg, "{"+k+"}", v)
				}
				f.output(msg+"\n", item.file, item.bp.Line)
				continue
			}
			f.curFile, f.curLine = item.file, item.bp.Line
			f.stopped("breakpoint")
			return
		}
		if f.loopsRun < f.loops {
			f.loopsRun++
			f.pos = 0
			continue
		}
		f.output("program finished\n", "", 0)
		f.exit(0)
		return
	}
}

func (f *fakeDAP) handle(req dap.RequestMessage) {
	base := req.GetRequest()
	f.record(base.Command)
	switch r := req.(type) {
	case *dap.InitializeRequest:
		f.respond(req, f.caps)
	case *dap.LaunchRequest, *dap.AttachRequest:
		if f.failLaunch != "" {
			f.fail(req, f.failLaunch)
			return
		}
		if lr, ok := r.(*dap.LaunchRequest); ok {
			f.mu.Lock()
			f.pending = lr
			f.mu.Unlock()
		}
		f.mu.Lock()
		f.launchSeq = base.Seq
		f.mu.Unlock()
		if f.launchAfterConfigDone {
			f.event(&dap.InitializedEvent{Event: newDAPEvent("initialized")})
		} else {
			f.respond(req, nil)
			f.event(&dap.InitializedEvent{Event: newDAPEvent("initialized")})
		}
		if f.startDebuggingConfig != nil {
			payload, _ := json.Marshal(map[string]any{
				"seq": 900, "type": "request", "command": "startDebugging",
				"arguments": map[string]any{"request": "launch", "configuration": f.startDebuggingConfig},
			})
			_ = dap.WriteBaseMessage(f.conn, payload)
		}
	case *dap.SetBreakpointsRequest:
		f.mu.Lock()
		f.bps[r.Arguments.Source.Path] = append([]dap.SourceBreakpoint(nil), r.Arguments.Breakpoints...)
		f.mu.Unlock()
		out := make([]dap.Breakpoint, len(r.Arguments.Breakpoints))
		for i, b := range r.Arguments.Breakpoints {
			out[i] = dap.Breakpoint{Verified: true, Line: b.Line}
		}
		f.respond(req, dap.SetBreakpointsResponseBody{Breakpoints: out})
	case *dap.SetExceptionBreakpointsRequest:
		f.respond(req, nil)
	case *dap.ConfigurationDoneRequest:
		f.respond(req, nil)
		if f.launchAfterConfigDone {
			f.mu.Lock()
			seq := f.launchSeq
			f.mu.Unlock()
			f.write(&rawResponse{ProtocolMessage: dap.ProtocolMessage{Type: "response"}, RequestSeq: seq, Success: true, Command: "launch"})
		}
		f.stopped("entry")
	case *dap.ContinueRequest:
		f.respond(req, dap.ContinueResponseBody{AllThreadsContinued: true})
		f.run()
	case *dap.NextRequest:
		f.respond(req, nil)
		f.curLine++
		f.stopped("step")
	case *dap.StepInRequest, *dap.StepOutRequest:
		f.respond(req, nil)
		f.stopped("step")
	case *dap.PauseRequest:
		f.respond(req, nil)
		f.stopped("pause")
	case *dap.ThreadsRequest:
		f.respond(req, dap.ThreadsResponseBody{Threads: []dap.Thread{{Id: 1, Name: "main"}}})
	case *dap.StackTraceRequest:
		frames := []dap.StackFrame{
			{Id: 1000, Name: f.frameName, Line: f.curLine, Source: &dap.Source{Path: f.curFile}},
			{Id: 1001, Name: "main.main", Line: 10, Source: &dap.Source{Path: f.curFile}},
			{Id: 1002, Name: "runtime.main", Line: 250, Source: &dap.Source{Path: "/go/src/runtime/proc.go"}},
		}
		if lv := r.Arguments.Levels; lv > 0 && lv < len(frames) {
			frames = frames[:lv]
		}
		f.respond(req, dap.StackTraceResponseBody{StackFrames: frames, TotalFrames: len(frames)})
	case *dap.ScopesRequest:
		f.respond(req, dap.ScopesResponseBody{Scopes: []dap.Scope{
			{Name: "Locals", VariablesReference: 100},
			{Name: "Globals", VariablesReference: 200},
		}})
	case *dap.VariablesRequest:
		switch r.Arguments.VariablesReference {
		case 100:
			f.respond(req, dap.VariablesResponseBody{Variables: []dap.Variable{
				{Name: "x", Value: f.vars["x"], Type: "*main.Config"},
				{Name: "count", Value: f.vars["count"], Type: "int"},
				{Name: "password", Value: f.vars["password"], Type: "string"},
				{Name: "cfg", Value: "main.Config {...}", Type: "main.Config", VariablesReference: 101},
			}})
		case 101:
			f.respond(req, dap.VariablesResponseBody{Variables: []dap.Variable{
				{Name: "Host", Value: `"localhost"`, Type: "string"},
				{Name: "APIToken", Value: `"tok-1234567890abcdef"`, Type: "string"},
			}})
		default:
			f.respond(req, dap.VariablesResponseBody{Variables: []dap.Variable{{Name: "global1", Value: "1"}}})
		}
	case *dap.EvaluateRequest:
		expr := r.Arguments.Expression
		if expr == "cfg" {
			f.respond(req, dap.EvaluateResponseBody{Result: "main.Config {Host: \"localhost\", APIToken: \"tok-1234567890abcdef\"}", Type: "main.Config", VariablesReference: 101})
			return
		}
		if v, ok := f.vars[expr]; ok {
			typ := "int"
			if expr == "x" {
				typ = "*main.Config"
			}
			f.respond(req, dap.EvaluateResponseBody{Result: v, Type: typ})
			return
		}
		f.fail(req, "could not find symbol value for "+expr)
	case *dap.DisconnectRequest:
		f.respond(req, nil)
	default:
		f.respond(req, nil)
	}
}

// startFake builds a Session against a fakeDAP.
func startFake(t *testing.T, configure func(f *fakeDAP), spec LaunchSpec) (*Session, *fakeDAP) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	f := newFakeDAP(serverConn)
	f.curFile, f.curLine = "/work/main.go", 1
	if configure != nil {
		configure(f)
	}
	go f.serve()
	if spec.Kind == "" {
		spec.Kind = KindGo
	}
	if spec.Request == "" {
		spec.Request = "launch"
	}
	if spec.Arguments == nil {
		spec.Arguments = map[string]any{"mode": "debug", "program": "/work"}
	}
	s := newSession(clientConn, Options{ActionTimeout: 5 * time.Second, LaunchTimeout: 10 * time.Second}, spec)
	t.Cleanup(func() {
		s.Close()
		serverConn.Close()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	require.NoError(t, s.launch(ctx))
	return s, f
}
