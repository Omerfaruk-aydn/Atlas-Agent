package securityaudit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const maxCommandOutput = 256 << 10

// CommandSpec is one external test invocation for a non-Go proof or suite.
type CommandSpec struct {
	// Dir is the working directory of the command.
	Dir string
	// Path is the executable name or path, never a shell string.
	Path string
	// Args are passed as separate arguments; no shell interprets them.
	Args []string
	// Env holds extra KEY=VALUE entries appended to the process environment.
	Env []string
	// Timeout bounds the command. Zero means one minute.
	Timeout time.Duration
	// Pre lists commands that must succeed before the main command runs,
	// such as a build step before a compiled-language test run.
	Pre []CommandSpec
}

// CommandResult is the captured outcome of a command. A non-zero exit status
// is a normal test result, not an error.
type CommandResult struct {
	Output   string
	ExitCode int
	TimedOut bool
}

// CommandRunner executes one command. Tests inject a fake; nil uses
// execCommand. An error means the command could not be started at all.
type CommandRunner func(ctx context.Context, spec CommandSpec) (CommandResult, error)

func (v Verifier) commandRunner() CommandRunner {
	if v.Commands != nil {
		return v.Commands
	}
	return execCommand
}

func (o Options) commandRunner() CommandRunner {
	if o.Commands != nil {
		return o.Commands
	}
	return execCommand
}

// execCommand runs spec without a shell, combines stdout and stderr, and
// caps the captured output so a noisy print cannot dominate a report.
func execCommand(ctx context.Context, spec CommandSpec) (CommandResult, error) {
	if strings.TrimSpace(spec.Path) == "" {
		return CommandResult{}, errors.New("empty proof command")
	}
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = time.Minute
	}
	// Give the process a small grace period beyond its own budget so a
	// self-reported timeout is preferred, matching the Go runner.
	runCtx, cancel := context.WithTimeout(ctx, timeout+15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, spec.Path, spec.Args...)
	cmd.Dir = spec.Dir
	if len(spec.Env) > 0 {
		cmd.Env = append(os.Environ(), spec.Env...)
	}
	buf := &limitedBuffer{limit: maxCommandOutput}
	cmd.Stdout = buf
	cmd.Stderr = buf

	err := cmd.Run()
	res := CommandResult{Output: buf.String()}
	if runCtx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return res, nil
	case errors.As(err, &exitErr):
		if res.TimedOut {
			return res, nil
		}
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	case res.TimedOut:
		return res, nil
	default:
		return res, fmt.Errorf("could not start %s: %w", spec.Path, err)
	}
}

// limitedBuffer keeps at most limit bytes and silently discards the rest, so
// the child never blocks on a full pipe.
type limitedBuffer struct {
	buf   []byte
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	room := b.limit - len(b.buf)
	if room > 0 {
		if len(p) > room {
			b.buf = append(b.buf, p[:room]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return string(b.buf) }
