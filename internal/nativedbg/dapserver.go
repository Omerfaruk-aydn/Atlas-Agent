package nativedbg

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

type dapRequest struct {
	Seq       int             `json:"seq"`
	Type      string          `json:"type"`
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments"`
}

type dapResponseMessage struct {
	Seq        int    `json:"seq"`
	Type       string `json:"type"`
	RequestSeq int    `json:"request_seq"`
	Success    bool   `json:"success"`
	Command    string `json:"command"`
	Message    string `json:"message,omitempty"`
	Body       any    `json:"body,omitempty"`
}

type dapEventMessage struct {
	Seq   int    `json:"seq"`
	Type  string `json:"type"`
	Event string `json:"event"`
	Body  any    `json:"body,omitempty"`
}

type dapServer struct {
	conn    io.ReadWriteCloser
	br      *bufio.Reader
	wmu     sync.Mutex
	seq     atomic.Int64
	backend Backend
	cfg     LaunchConfig
	ctx     context.Context
}

// Serve runs the DAP protocol loop on conn for backend until disconnect or
// connection close.
func Serve(ctx context.Context, conn io.ReadWriteCloser, backend Backend, cfg LaunchConfig) error {
	s := &dapServer{
		conn: conn, br: bufio.NewReader(conn),
		backend: backend, cfg: cfg, ctx: ctx,
	}
	return s.serve()
}

func (s *dapServer) serve() error {
	defer s.conn.Close()
	for {
		raw, err := readDAPMessage(s.br)
		if err != nil {
			return err
		}
		var req dapRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			continue
		}
		if req.Type != "request" {
			continue
		}
		body, err := s.handle(req)
		if err != nil {
			_ = s.respond(req, false, nil, err.Error())
		} else {
			if err := s.respond(req, true, body, ""); err != nil {
				return err
			}
		}
		if req.Command == "disconnect" || req.Command == "terminate" {
			return nil
		}
	}
}

func (s *dapServer) handle(req dapRequest) (any, error) {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	switch req.Command {
	case "initialize":
		caps := s.backend.Capabilities()
		filters := make([]map[string]any, 0, len(caps.ExceptionFilters))
		for _, f := range caps.ExceptionFilters {
			filters = append(filters, map[string]any{
				"filter": f.Filter, "label": f.Label,
				"default": f.Default, "description": f.Description,
			})
		}
		return map[string]any{
			"supportsConfigurationDoneRequest":  caps.ConfigurationDone,
			"supportsConditionalBreakpoints":    caps.Conditional,
			"supportsHitConditionalBreakpoints": caps.HitConditional,
			"supportsLogPoints":                 caps.LogPoints,
			"supportsEvaluateForHovers":         true,
			"supportsTerminateRequest":          true,
			"exceptionBreakpointFilters":        filters,
		}, nil
	case "launch", "attach":
		if err := s.backend.Launch(ctx, s.cfg, &dapSink{s: s}); err != nil {
			return nil, err
		}
		s.event("initialized", map[string]any{})
		return map[string]any{}, nil
	case "configurationDone":
		return map[string]any{}, s.backend.ConfigurationDone(ctx)
	case "setBreakpoints":
		var a struct {
			Source struct {
				Path string `json:"path"`
				Name string `json:"name"`
			} `json:"source"`
			Breakpoints []struct {
				Line         int    `json:"line"`
				Column       int    `json:"column"`
				Condition    string `json:"condition"`
				HitCondition string `json:"hitCondition"`
				LogMessage   string `json:"logMessage"`
			} `json:"breakpoints"`
		}
		if len(req.Arguments) > 0 {
			if err := json.Unmarshal(req.Arguments, &a); err != nil {
				return nil, fmt.Errorf("invalid setBreakpoints arguments: %w", err)
			}
		}
		file := a.Source.Path
		if file == "" {
			return nil, errors.New("setBreakpoints requires a source path")
		}
		specs := make([]SourceBreakpoint, 0, len(a.Breakpoints))
		for _, bp := range a.Breakpoints {
			specs = append(specs, SourceBreakpoint{
				Line: bp.Line, Column: bp.Column,
				Condition: bp.Condition, HitCondition: bp.HitCondition, LogMessage: bp.LogMessage,
			})
		}
		res, err := s.backend.SetBreakpoints(ctx, file, specs)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(res))
		for _, bp := range res {
			item := map[string]any{"verified": bp.Verified}
			if bp.Line > 0 {
				item["line"] = bp.Line
			}
			if bp.Message != "" {
				item["message"] = bp.Message
			}
			out = append(out, item)
		}
		return map[string]any{"breakpoints": out}, nil
	case "setExceptionBreakpoints":
		var a struct {
			Filters []string `json:"filters"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		return map[string]any{}, s.backend.SetExceptionBreakpoints(ctx, a.Filters)
	case "threads":
		ts, err := s.backend.Threads(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(ts))
		for _, t := range ts {
			out = append(out, map[string]any{"id": t.ID, "name": t.Name})
		}
		return map[string]any{"threads": out}, nil
	case "stackTrace":
		var a struct {
			ThreadID   int `json:"threadId"`
			StartFrame int `json:"startFrame"`
			Levels     int `json:"levels"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		frames, err := s.backend.StackTrace(ctx, a.ThreadID, a.StartFrame, a.Levels)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(frames))
		for _, f := range frames {
			item := map[string]any{
				"id": f.ID, "name": f.Name, "line": f.Line, "column": f.Column,
			}
			if f.File != "" {
				item["source"] = map[string]any{"path": f.File, "name": filepath.Base(f.File)}
			}
			if f.Address != "" {
				item["instructionPointerReference"] = f.Address
			}
			out = append(out, item)
		}
		return map[string]any{"stackFrames": out, "totalFrames": len(out)}, nil
	case "scopes":
		var a struct {
			FrameID int `json:"frameId"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		scopes, err := s.backend.Scopes(ctx, a.FrameID)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(scopes))
		for _, sc := range scopes {
			out = append(out, map[string]any{
				"name": sc.Name, "variablesReference": sc.VariablesReference, "expensive": sc.Expensive,
			})
		}
		return map[string]any{"scopes": out}, nil
	case "variables":
		var a struct {
			Reference int `json:"variablesReference"`
			Start     int `json:"start"`
			Count     int `json:"count"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		vars, err := s.backend.Variables(ctx, a.Reference, a.Start, a.Count)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(vars))
		for _, v := range vars {
			item := map[string]any{
				"name": v.Name, "value": v.Value, "variablesReference": v.VariablesReference,
			}
			if v.Type != "" {
				item["type"] = v.Type
			}
			out = append(out, item)
		}
		return map[string]any{"variables": out}, nil
	case "evaluate":
		var a struct {
			Expression string `json:"expression"`
			FrameID    int    `json:"frameId"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		res, err := s.backend.Evaluate(ctx, a.Expression, a.FrameID)
		if err != nil {
			return nil, err
		}
		body := map[string]any{"result": res.Result, "variablesReference": res.VariablesReference}
		if res.Type != "" {
			body["type"] = res.Type
		}
		return body, nil
	case "continue":
		var a struct {
			ThreadID int `json:"threadId"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		return map[string]any{"allThreadsContinued": true}, s.backend.Continue(ctx, a.ThreadID)
	case "next":
		var a struct {
			ThreadID int `json:"threadId"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		return map[string]any{}, s.backend.Next(ctx, a.ThreadID)
	case "stepIn":
		var a struct {
			ThreadID int `json:"threadId"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		return map[string]any{}, s.backend.StepIn(ctx, a.ThreadID)
	case "stepOut":
		var a struct {
			ThreadID int `json:"threadId"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		return map[string]any{}, s.backend.StepOut(ctx, a.ThreadID)
	case "pause":
		var a struct {
			ThreadID int `json:"threadId"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		return map[string]any{}, s.backend.Pause(ctx, a.ThreadID)
	case "disconnect":
		var a struct {
			TerminateDebuggee *bool `json:"terminateDebuggee"`
		}
		_ = json.Unmarshal(req.Arguments, &a)
		terminate := s.cfg.Request != "attach"
		if a.TerminateDebuggee != nil {
			terminate = *a.TerminateDebuggee
		}
		return map[string]any{}, s.backend.Disconnect(ctx, terminate)
	case "terminate":
		return map[string]any{}, s.backend.Disconnect(ctx, true)
	default:
		return nil, fmt.Errorf("unsupported request %q", req.Command)
	}
}

func (s *dapServer) nextSeq() int {
	return int(s.seq.Add(1))
}

func (s *dapServer) writeMessage(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	if _, err := io.WriteString(s.conn, header); err != nil {
		return err
	}
	_, err = s.conn.Write(data)
	return err
}

func (s *dapServer) respond(req dapRequest, success bool, body any, message string) error {
	return s.writeMessage(dapResponseMessage{
		Seq: s.nextSeq(), Type: "response", RequestSeq: req.Seq,
		Success: success, Command: req.Command, Message: message, Body: body,
	})
}

func (s *dapServer) event(name string, body any) {
	_ = s.writeMessage(dapEventMessage{Seq: s.nextSeq(), Type: "event", Event: name, Body: body})
}

type dapSink struct{ s *dapServer }

func (d *dapSink) Output(text, category string) {
	if category == "" {
		category = "stdout"
	}
	d.s.event("output", map[string]any{"category": category, "output": text})
}

func (d *dapSink) Stopped(reason string, threadID int, description, text string) {
	body := map[string]any{
		"reason": reason, "threadId": threadID,
		"description": description, "text": text, "allThreadsStopped": true,
	}
	d.s.event("stopped", body)
}

func (d *dapSink) Exited(code int) {
	d.s.event("exited", map[string]any{"exitCode": code})
}

func (d *dapSink) Terminated() {
	d.s.event("terminated", map[string]any{})
}

func readDAPMessage(br *bufio.Reader) ([]byte, error) {
	length := -1
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 || n > 64<<20 {
				return nil, fmt.Errorf("invalid Content-Length %q", v)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, errors.New("missing Content-Length header")
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(br, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
