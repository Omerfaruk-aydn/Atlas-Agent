package debugger

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSessionHandshakeReplaysBreakpointsBeforeConfigurationDone(t *testing.T) {
	t.Parallel()
	// A debugpy-style adapter: launch is answered only after
	// configurationDone, and "initialized" arrives before that answer.
	clientConn, serverConn := net.Pipe()
	f := newFakeDAP(serverConn)
	f.launchAfterConfigDone = true
	go f.serve()

	s := newSession(clientConn, Options{ActionTimeout: 5 * time.Second}, LaunchSpec{
		Kind: KindPython, Request: "launch", Arguments: map[string]any{"program": "app.py"},
	})
	t.Cleanup(func() { s.Close(); serverConn.Close() })
	s.mu.Lock()
	s.exceptionSet = []string{"uncaught"}
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	require.NoError(t, s.launch(ctx))

	cmds := f.commands()
	require.Equal(t, "initialize", cmds[0])
	require.Equal(t, "launch", cmds[1])
	idx := func(name string) int {
		for i, c := range cmds {
			if c == name {
				return i
			}
		}
		return -1
	}
	require.Greater(t, idx("setExceptionBreakpoints"), idx("launch"))
	require.Greater(t, idx("configurationDone"), idx("setExceptionBreakpoints"), "configuration must be sent after the initial breakpoints: %v", cmds)

	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.Equal(t, "entry", stop.Reason)
}

func TestSessionBreakpointHitVariablesEvaluate(t *testing.T) {
	t.Parallel()
	s, _ := startFake(t, nil, LaunchSpec{})
	ctx := t.Context()

	stop, _, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Equal(t, "entry", stop.Reason)

	bps, err := s.SetBreakpoints(ctx, "/work/main.go", []int{42})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.True(t, bps[0].Verified)

	require.NoError(t, s.Continue(ctx))
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.Equal(t, "breakpoint", stop.Reason)
	require.Equal(t, 42, stop.Line)
	require.Equal(t, "main.process", stop.FuncName)

	frames, err := s.StackTrace(ctx, 0, 0)
	require.NoError(t, err)
	require.Len(t, frames, 3)

	scopes, err := s.Scopes(ctx, frames[0].Id)
	require.NoError(t, err)
	vars, err := s.Variables(ctx, scopes[0].VariablesReference)
	require.NoError(t, err)
	names := map[string]string{}
	for _, v := range vars {
		names[v.Name] = v.Value
	}
	require.Equal(t, "nil", names["x"])
	require.Equal(t, "3", names["count"])

	res, err := s.Evaluate(ctx, "count", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "3", res.Result)

	_, err = s.Evaluate(ctx, "nosuch", frames[0].Id)
	require.ErrorContains(t, err, "could not find symbol")

	// Clearing the breakpoint lets the program finish.
	_, err = s.SetBreakpoints(ctx, "/work/main.go", nil)
	require.NoError(t, err)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
	require.Equal(t, 0, *exit)
}

func TestSessionWaitStoppedHonoursContextTimeout(t *testing.T) {
	t.Parallel()
	s, _ := startFake(t, func(f *fakeDAP) { f.hang = true }, LaunchSpec{})
	ctx := t.Context()
	_, _, err := s.WaitStopped(ctx) // entry
	require.NoError(t, err)

	require.NoError(t, s.Continue(ctx))
	wctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	_, _, err = s.WaitStopped(wctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// The hung program can still be paused and inspected.
	require.NoError(t, s.Pause(ctx))
	stop, _, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Equal(t, "pause", stop.Reason)
}

func TestSessionOutputSinceDoesNotConsume(t *testing.T) {
	t.Parallel()
	s, _ := startFake(t, nil, LaunchSpec{})
	ctx := t.Context()
	_, _, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	_, err = s.SetBreakpoints(ctx, "/work/main.go", nil)
	require.NoError(t, err)
	require.NoError(t, s.Continue(ctx))
	_, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)

	require.Eventually(t, func() bool {
		entries, _ := s.OutputSince(0)
		return len(entries) == 1 && entries[0].Text == "program finished\n"
	}, 2*time.Second, 10*time.Millisecond)
	_, last := s.OutputSince(0)
	more, _ := s.OutputSince(last)
	require.Empty(t, more)
	require.Contains(t, s.DrainOutput(), "program finished")
}

func TestSessionAdoptsChildSessionFromStartDebugging(t *testing.T) {
	t.Parallel()
	// The parent adapter (js-debug style) asks the client to open a child
	// session; the child is where the debuggee actually runs.
	parentClient, parentServer := net.Pipe()
	parent := newFakeDAP(parentServer)
	parent.curFile, parent.curLine = "/work/app.js", 1
	parent.startDebuggingConfig = map[string]any{"type": "pwa-node", "__pendingTargetId": "abc"}

	childClient, childServer := net.Pipe()
	child := newFakeDAP(childServer)
	child.curFile, child.curLine = "/work/app.js", 7
	child.frameName = "childFrame"

	go parent.serve()
	go child.serve()

	s := newSession(parentClient, Options{ActionTimeout: 5 * time.Second, LaunchTimeout: 10 * time.Second}, LaunchSpec{
		Kind: KindNode, Request: "launch", Arguments: map[string]any{"program": "app.js"}, ExpectChild: true,
	})
	s.dial = func() (net.Conn, error) { return childClient, nil }
	t.Cleanup(func() { s.Close(); parentServer.Close(); childServer.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	require.NoError(t, s.launch(ctx))

	stop, _, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Equal(t, "entry", stop.Reason)

	// Requests now go to the child session.
	frames, err := s.StackTrace(ctx, 0, 1)
	require.NoError(t, err)
	require.Equal(t, "childFrame", frames[0].Name)
	require.Contains(t, child.commands(), "launch")
}

func TestSessionLaunchFailureReportsAdapterMessage(t *testing.T) {
	t.Parallel()
	clientConn, serverConn := net.Pipe()
	f := newFakeDAP(serverConn)
	f.failLaunch = "Build error: undefined: nosuch"
	go f.serve()
	s := newSession(clientConn, Options{ActionTimeout: 5 * time.Second}, LaunchSpec{
		Kind: KindGo, Request: "launch", Arguments: map[string]any{"mode": "debug", "program": "/work"},
	})
	t.Cleanup(func() { s.Close(); serverConn.Close() })
	err := s.launch(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "Build error")
}
