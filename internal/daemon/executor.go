package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/procown"
)

// Executor runs one job to completion. It must stop when ctx ends, report
// live progress when it learns usage, and return Result even for nonzero exits.
type Executor interface {
	Run(ctx context.Context, job Job, progress func(ProgressUpdate)) (Result, error)
}

// ExecutorFunc adapts a function to an Executor.
type ExecutorFunc func(ctx context.Context, job Job, progress func(ProgressUpdate)) (Result, error)

// Run calls f.
func (f ExecutorFunc) Run(ctx context.Context, job Job, progress func(ProgressUpdate)) (Result, error) {
	return f(ctx, job, progress)
}

// CommandExecutor runs each job as an owned headless `atlas run` subprocess
// with --output-format stream-json, captures its JSONL log under the daemon
// state directory, and stops the whole process tree on cancellation.
type CommandExecutor struct {
	// Binary is the Atlas executable; empty uses the current executable.
	Binary string
	// Env is the process environment; nil uses os.Environ().
	Env []string
	// LogDir is where JSONL logs are written; empty requires job.OutputPath to
	// be absolute or skips log persistence.
	LogDir string
	// BuildArgv overrides argv construction (tests and embedders). It receives
	// the resolved binary and the job.
	BuildArgv func(binary string, job Job) []string
}

// Run executes one job.
func (e *CommandExecutor) Run(ctx context.Context, job Job, progress func(ProgressUpdate)) (Result, error) {
	binary := e.Binary
	if binary == "" {
		exe, err := os.Executable()
		if err != nil {
			return Result{ExitCode: -1}, fmt.Errorf("resolve atlas executable: %w", err)
		}
		binary = exe
	}
	var args []string
	if e.BuildArgv != nil {
		args = e.BuildArgv(binary, job)
	} else {
		args = buildRunArgv(binary, job)
	}

	env := e.Env
	if env == nil {
		env = os.Environ()
	}
	env = append(append([]string(nil), env...), "ATLAS_AGENT_DAEMON_JOB="+job.ID)

	parser := newStreamParser()
	var logFile *os.File
	stdout := io.Writer(parser)
	if path := e.logPath(job); path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return Result{ExitCode: -1}, fmt.Errorf("create job log directory: %w", err)
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return Result{ExitCode: -1}, fmt.Errorf("open job log: %w", err)
		}
		logFile = file
		defer logFile.Close()
		stdout = io.MultiWriter(&lockedWriter{w: file}, parser)
	}
	stderr := &cappedBuffer{limit: 16 << 10}

	proc, err := procown.Start(procown.Spec{
		Argv:   args,
		Dir:    job.Workspace,
		Env:    env,
		Stdout: stdout,
		Stderr: stderr,
	})
	if err != nil {
		return Result{ExitCode: -1}, fmt.Errorf("start atlas run: %w", err)
	}
	if progress != nil {
		progress(ProgressUpdate{PID: proc.Identity.PID})
	}
	exitCode, waitErr := proc.Wait(ctx)
	parsed := parser.Result()
	result := Result{
		ExitCode:  exitCode,
		Response:  parsed.Response,
		SessionID: parsed.SessionID,
		Tokens:    parsed.Tokens,
		CostUSD:   parsed.CostUSD,
	}
	if progress != nil {
		progress(ProgressUpdate{
			Tokens: result.Tokens, CostUSD: result.CostUSD, SessionID: result.SessionID,
			Result: result.Response, PID: proc.Identity.PID,
		})
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if waitErr != nil && !errors.Is(waitErr, context.Canceled) && exitCode < 0 {
		return result, fmt.Errorf("wait for atlas run: %w", waitErr)
	}
	if exitCode != 0 {
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			detail = ": " + clipDetail(detail, 800)
		}
		if parsed.FinishError != "" {
			detail = ": " + clipDetail(parsed.FinishError, 800)
		}
		return result, fmt.Errorf("atlas run exited with code %d%s", exitCode, detail)
	}
	return result, nil
}

func buildRunArgv(binary string, job Job) []string {
	args := []string{
		binary, "run",
		"--cwd", job.Workspace,
		"--output-format", "stream-json",
		"--permissions", job.Permissions,
		"--quiet",
	}
	if job.Model != "" {
		args = append(args, "--model", job.Model)
	}
	if job.Agent != "" {
		args = append(args, "--agent", job.Agent)
	}
	return append(args, "--", job.Prompt)
}

func (e *CommandExecutor) logPath(job Job) string {
	if e.LogDir == "" {
		return ""
	}
	name := job.ID + ".jsonl"
	if id := strings.TrimSpace(job.ID); id == "" || strings.ContainsAny(id, `/\:`) || id == "." || id == ".." {
		return ""
	}
	return filepath.Join(e.LogDir, name)
}

func clipDetail(s string, max int) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "\r", " ")), " ")
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}

type cappedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			b.buf.Write(p[:remaining])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type nonInteractiveResult struct {
	SessionID        string  `json:"session_id"`
	Response         string  `json:"response"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
	FinishReason     string  `json:"finish_reason"`
	FinishError      string  `json:"finish_error"`
}

// streamParser turns the JSONL stream-json output into the final result.
type streamParser struct {
	mu      sync.Mutex
	buf     []byte
	deltas  strings.Builder
	final   *nonInteractiveResult
	scanned int
}

func newStreamParser() *streamParser { return &streamParser{} }

func (p *streamParser) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.scanned >= 64<<20 {
		return len(data), nil
	}
	p.scanned += len(data)
	p.buf = append(p.buf, data...)
	for {
		idx := bytes.IndexByte(p.buf, '\n')
		if idx < 0 {
			if len(p.buf) > 1<<20 {
				p.buf = p.buf[:0]
			}
			break
		}
		line := p.buf[:idx]
		p.parseLine(line)
		p.buf = p.buf[idx+1:]
	}
	return len(data), nil
}

func (p *streamParser) parseLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(line, &envelope); err != nil {
		return
	}
	if rawType, ok := envelope["type"]; ok {
		var kind string
		if json.Unmarshal(rawType, &kind) == nil && kind == "message_delta" {
			var delta struct {
				Delta string `json:"delta"`
			}
			if json.Unmarshal(line, &delta) == nil && delta.Delta != "" && p.deltas.Len() < 256<<10 {
				p.deltas.WriteString(delta.Delta)
			}
		}
		return
	}
	if _, ok := envelope["session_id"]; !ok {
		return
	}
	var res nonInteractiveResult
	if json.Unmarshal(line, &res) == nil {
		p.final = &res
	}
}

type parsedResult struct {
	Response    string
	SessionID   string
	Tokens      int64
	CostUSD     float64
	FinishError string
}

func (p *streamParser) Result() parsedResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	// A trailing line without a newline is still a valid result.
	if len(bytes.TrimSpace(p.buf)) > 0 && p.buf[0] == '{' {
		p.parseLine(p.buf)
		p.buf = p.buf[:0]
	}
	if p.final != nil {
		response := strings.TrimSpace(p.final.Response)
		if response == "" {
			response = strings.TrimSpace(p.deltas.String())
		}
		return parsedResult{
			Response: response, SessionID: p.final.SessionID,
			Tokens:  p.final.PromptTokens + p.final.CompletionTokens,
			CostUSD: p.final.Cost, FinishError: p.final.FinishError,
		}
	}
	return parsedResult{Response: strings.TrimSpace(p.deltas.String())}
}

// DrainWait is a small helper used by tests to wait for a job to reach a
// terminal state by polling the store.
func DrainWait(ctx context.Context, store *Store, id string, timeout time.Duration) (*Job, error) {
	deadline := time.Now().Add(timeout)
	for {
		job, err := store.GetJob(id)
		if err != nil {
			return nil, err
		}
		if job.Status.Terminal() {
			return job, nil
		}
		if time.Now().After(deadline) {
			return job, fmt.Errorf("timed out waiting for job %s (status %s)", id, job.Status)
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
