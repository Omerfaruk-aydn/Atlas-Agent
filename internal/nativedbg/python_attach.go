package nativedbg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

func newPythonAttachBackend(cfg LaunchConfig, opts Options) (Backend, error) {
	if !pythonAttachSupported() {
		return nil, fmt.Errorf("%w: attaching to a Python process by pid uses the built-in Windows injector; other platforms need debugpy", ErrUnsupported)
	}
	return &pythonBackend{
		cfg: cfg, opts: opts, exited: make(chan struct{}),
		procs: map[int]*pyProc{}, breakpoints: map[string]pyBreakpointFile{},
		activeStopSlot: -1, firstStopCh: make(chan struct{}),
		attach: true,
	}, nil
}

// launchAttach injects the stdlib tracer bootstrap into a running Python
// process and waits for its first stop event. No debugpy install is needed.
func (b *pythonBackend) launchAttach(ctx context.Context, cfg LaunchConfig, sink Sink) error {
	if cfg.PID <= 0 {
		return errors.New("attach requires a process id")
	}
	tempDir, err := os.MkdirTemp("", "atlas-pyattach-*")
	if err != nil {
		return err
	}
	b.tempDir = tempDir
	if err := os.WriteFile(filepath.Join(tempDir, "atlas_pyagent.py"), []byte(pythonAgentScript), 0o700); err != nil {
		_ = os.RemoveAll(tempDir)
		return err
	}
	if err := os.WriteFile(filepath.Join(tempDir, "sitecustomize.py"), []byte(pythonSiteCustomizeScript), 0o700); err != nil {
		_ = os.RemoveAll(tempDir)
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return err
	}
	b.listener = ln
	port := ln.Addr().(*net.TCPAddr).Port
	if err := injectPythonAttach(cfg.PID, tempDir, "127.0.0.1", port); err != nil {
		_ = ln.Close()
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("injecting Python attach bootstrap into pid %d: %w", cfg.PID, err)
	}
	if tcpLn, ok := ln.(*net.TCPListener); ok {
		_ = tcpLn.SetDeadline(time.Now().Add(15 * time.Second))
	}
	conn, err := ln.Accept()
	if err != nil {
		_ = ln.Close()
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("Python debug agent did not connect after attach: %w", err)
	}
	if tcpLn, ok := ln.(*net.TCPListener); ok {
		_ = tcpLn.SetDeadline(time.Time{})
	}
	mainProc := b.addProc(0, newAgentConn(conn))
	b.agent = mainProc.conn
	go b.watchProc(mainProc, sink)
	go b.acceptLoop(ln, sink)

	select {
	case <-b.firstStopCh:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("timed out waiting for attached Python process to stop: %w", ctx.Err())
	case <-time.After(20 * time.Second):
		return errors.New("timed out waiting for attached Python process to stop")
	}
}

// pyStringLiteral returns a Python string literal for s.
func pyStringLiteral(s string) string {
	// JSON strings are valid Python string literals except for the suffixes
	// JSON permits that Python does not, which json.Marshal never emits.
	q, _ := json.Marshal(s)
	return string(q)
}
