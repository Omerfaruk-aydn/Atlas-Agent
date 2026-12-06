// Package debugger drives a debug adapter over the Debug Adapter Protocol
// (Delve for Go, debugpy for Python, js-debug for Node), so the agent can
// run a program under a real debugger, set breakpoints and logpoints, step
// through execution, and inspect variables -- the kind of interactive
// debugging a test suite or a log statement can't replace.
//
// The package has three layers. protocol.go is the transport-level DAP
// client. session.go owns one adapter process and one debuggee. The
// investigation files (investigation.go, runner.go, store.go, report.go)
// build the hypothesis-driven workflow on top of a Session.
package debugger

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/google/go-dap"
)

// Event is a debug-adapter-initiated notification the caller did not ask
// for directly: the program stopped (breakpoint, step, entry...), it
// exited, the session terminated, or it printed something.
type Event struct {
	Kind string // "stopped", "terminated", "exited", "output"

	// Populated when Kind == "stopped".
	Reason      string
	ThreadID    int
	Description string
	Text        string

	// Populated when Kind == "exited".
	ExitCode int

	// Populated when Kind == "output".
	Output   string
	Category string
	// Source and Line locate the statement that produced the output when
	// the adapter says so; logpoints report their own position here.
	Source string
	Line   int
}

// reverseHandler answers a request the adapter sent to the client (for
// example startDebugging). It returns the response body or an error that
// is relayed as a failed response.
type reverseHandler func(command string, arguments json.RawMessage) (any, error)

// client is the low-level DAP RPC layer: request/response correlation by
// sequence number, plus an event stream for adapter-initiated messages.
// It knows nothing about any particular adapter or process management --
// see session.go -- so it can be tested against an in-memory fake adapter
// instead of a real debug adapter process.
type client struct {
	rw io.ReadWriteCloser
	br *bufio.Reader

	// wmu serializes writes: requests and reverse-request responses are
	// produced by different goroutines.
	wmu sync.Mutex

	mu      sync.Mutex
	seq     int
	pending map[int]chan dap.Message
	closed  bool
	reverse reverseHandler

	events chan Event
	done   chan struct{}

	closing   chan struct{}
	closeOnce sync.Once

	initOnce sync.Once
	initCh   chan struct{}
}

func newClient(rw io.ReadWriteCloser) *client {
	c := &client{
		rw:      rw,
		br:      bufio.NewReader(rw),
		pending: map[int]chan dap.Message{},
		events:  make(chan Event, 256),
		done:    make(chan struct{}),
		closing: make(chan struct{}),
		initCh:  make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Events streams adapter-initiated notifications. It closes when the
// underlying connection does.
func (c *client) Events() <-chan Event {
	return c.events
}

// Initialized is closed once the adapter has sent its "initialized" event,
// meaning it is ready to accept breakpoint configuration.
func (c *client) Initialized() <-chan struct{} {
	return c.initCh
}

// setReverseHandler installs the handler for adapter-to-client requests.
// Without one every such request is answered with a failure.
func (c *client) setReverseHandler(h reverseHandler) {
	c.mu.Lock()
	c.reverse = h
	c.mu.Unlock()
}

// frameHead is the part of any DAP message needed to route it.
type frameHead struct {
	Seq       int             `json:"seq"`
	Type      string          `json:"type"`
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments"`
}

func (c *client) readLoop() {
	defer close(c.done)
	defer close(c.events)
	for {
		raw, err := dap.ReadBaseMessage(c.br)
		if err != nil {
			c.failPending()
			return
		}

		var head frameHead
		if json.Unmarshal(raw, &head) == nil && head.Type == "request" {
			go c.answerReverse(head)
			continue
		}

		msg, err := dap.DecodeProtocolMessage(raw)
		if err != nil {
			// An event or response this client does not know about (an
			// adapter-specific extension) is skipped, not fatal.
			var fieldErr *dap.DecodeProtocolMessageFieldError
			if errors.As(err, &fieldErr) {
				continue
			}
			c.failPending()
			return
		}

		switch m := msg.(type) {
		case dap.ResponseMessage:
			resp := m.GetResponse()
			c.mu.Lock()
			ch, ok := c.pending[resp.RequestSeq]
			if ok {
				delete(c.pending, resp.RequestSeq)
			}
			c.mu.Unlock()
			if ok {
				ch <- msg
				close(ch)
			}
		case dap.EventMessage:
			c.dispatchEvent(m)
		}
	}
}

// reverseResponse is the wire form of a response to an adapter request.
type reverseResponse struct {
	dap.ProtocolMessage
	RequestSeq int    `json:"request_seq"`
	Success    bool   `json:"success"`
	Command    string `json:"command"`
	Message    string `json:"message,omitempty"`
	Body       any    `json:"body,omitempty"`
}

func (r *reverseResponse) GetResponse() *dap.Response {
	return &dap.Response{
		ProtocolMessage: r.ProtocolMessage,
		RequestSeq:      r.RequestSeq,
		Success:         r.Success,
		Command:         r.Command,
		Message:         r.Message,
	}
}

func (c *client) answerReverse(head frameHead) {
	c.mu.Lock()
	h := c.reverse
	c.seq++
	seq := c.seq
	c.mu.Unlock()

	resp := &reverseResponse{
		ProtocolMessage: dap.ProtocolMessage{Seq: seq, Type: "response"},
		RequestSeq:      head.Seq,
		Command:         head.Command,
	}
	if h == nil {
		resp.Message = "client does not support the " + head.Command + " request"
	} else if body, err := h(head.Command, head.Arguments); err != nil {
		resp.Message = err.Error()
	} else {
		resp.Success = true
		resp.Body = body
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = dap.WriteProtocolMessage(c.rw, resp)
}

// failPending unblocks every in-flight request when the connection dies,
// so a caller waiting on a response gets "connection closed" instead of
// hanging forever.
func (c *client) failPending() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for seq, ch := range c.pending {
		close(ch)
		delete(c.pending, seq)
	}
}

func (c *client) dispatchEvent(m dap.EventMessage) {
	var ev Event
	switch e := m.(type) {
	case *dap.InitializedEvent:
		c.initOnce.Do(func() { close(c.initCh) })
		return
	case *dap.StoppedEvent:
		ev = Event{Kind: "stopped", Reason: e.Body.Reason, ThreadID: e.Body.ThreadId, Description: e.Body.Description, Text: e.Body.Text}
	case *dap.TerminatedEvent:
		ev = Event{Kind: "terminated"}
	case *dap.ExitedEvent:
		ev = Event{Kind: "exited", ExitCode: e.Body.ExitCode}
	case *dap.OutputEvent:
		ev = Event{Kind: "output", Output: e.Body.Output, Category: e.Body.Category, Line: e.Body.Line}
		if e.Body.Source != nil {
			ev.Source = e.Body.Source.Path
		}
	default:
		return
	}

	if ev.Kind == "output" {
		select {
		case c.events <- ev:
		default:
			// A slow consumer must not block the read loop -- output can
			// be lost under flooding without harm.
		}
		return
	}
	// Lifecycle events are never dropped: losing a stop would hang the
	// caller waiting for it. The consumer only does cheap in-memory work,
	// so blocking here is brief.
	select {
	case c.events <- ev:
	case <-c.closeSignal():
	}
}

// closeSignal returns a channel that is closed when Close was called, so a
// blocked event send cannot outlive the client.
func (c *client) closeSignal() <-chan struct{} {
	return c.closing
}

// pendingCall is an in-flight request whose response has not been awaited.
type pendingCall struct {
	c       *client
	seq     int
	command string
	ch      chan dap.Message
}

// call writes req and returns without waiting for the response, so a
// caller can do other protocol work (waiting for "initialized", sending
// breakpoints) before the adapter answers. req must be a pointer to a
// concrete go-dap request type so its embedded Seq field can be set.
func (c *client) call(req dap.RequestMessage) (*pendingCall, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, fmt.Errorf("debugger connection is closed")
	}
	c.seq++
	seq := c.seq
	base := req.GetRequest()
	base.Seq = seq
	base.Type = "request"
	ch := make(chan dap.Message, 1)
	c.pending[seq] = ch
	c.mu.Unlock()

	c.wmu.Lock()
	err := dap.WriteProtocolMessage(c.rw, req)
	c.wmu.Unlock()
	if err != nil {
		c.mu.Lock()
		delete(c.pending, seq)
		c.mu.Unlock()
		return nil, fmt.Errorf("failed to send %s request: %w", base.Command, err)
	}
	return &pendingCall{c: c, seq: seq, command: base.Command, ch: ch}, nil
}

// Response returns the channel that carries the raw response; it is closed
// without a value if the connection dies first.
func (p *pendingCall) Response() <-chan dap.Message { return p.ch }

// wait blocks for the response and JSON-decodes its body into out (nil to
// discard it).
func (p *pendingCall) wait(ctx context.Context, out any) error {
	select {
	case msg, ok := <-p.ch:
		return p.finish(msg, ok, out)
	case <-ctx.Done():
		p.c.mu.Lock()
		delete(p.c.pending, p.seq)
		p.c.mu.Unlock()
		return ctx.Err()
	}
}

func (p *pendingCall) finish(msg dap.Message, ok bool, out any) error {
	if !ok {
		return fmt.Errorf("debugger connection closed while waiting for %s response", p.command)
	}
	resp := msg.(dap.ResponseMessage).GetResponse()
	if !resp.Success {
		return fmt.Errorf("%s failed: %s", resp.Command, errorDetail(msg, resp.Message))
	}
	if out == nil {
		return nil
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// send issues req, waits for its matching response, and JSON-decodes the
// response body into out (nil to discard it).
func (c *client) send(ctx context.Context, req dap.RequestMessage, out any) error {
	p, err := c.call(req)
	if err != nil {
		return err
	}
	return p.wait(ctx, out)
}

// errorDetail prefers the adapter's structured error (body.error.format),
// which carries the actual reason (e.g. why a launch failed), over the
// generic top-level response message ("Failed to launch") every adapter
// sends alongside it.
func errorDetail(msg dap.Message, fallback string) string {
	er, ok := msg.(*dap.ErrorResponse)
	if !ok || er.Body.Error == nil || er.Body.Error.Format == "" {
		return fallback
	}
	return er.Body.Error.Format
}

func (c *client) Close() error {
	c.closeOnce.Do(func() { close(c.closing) })
	return c.rw.Close()
}
