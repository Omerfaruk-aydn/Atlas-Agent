package proof

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secrets"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/shell"
)

// Runner executes a shell command in dir and returns its exit code and
// combined output. err is reserved for a command that could not be run or
// observed (cancellation, timeout, a parse error); a command that ran and
// failed returns a non-zero exit code and a nil error. The signature matches
// verification.Runner, so one runner serves tests and mutation runs.
type Runner func(ctx context.Context, dir, command string) (int, string, error)

// ShellRunner runs commands with Atlas's portable shell interpreter (the
// same one the bash tool uses), inheriting the process environment.
func ShellRunner(ctx context.Context, dir, command string) (int, string, error) {
	var out lockedBuffer
	err := shell.Run(ctx, shell.RunOptions{Command: command, Cwd: dir, Env: os.Environ(), Stdout: &out, Stderr: &out})
	if err != nil && !shell.ObservedExit(err) {
		if ctx.Err() != nil {
			return -1, out.String(), fmt.Errorf("command did not finish: %w", ctx.Err())
		}
		return -1, out.String(), err
	}
	return shell.ExitCode(err), out.String(), nil
}

// lockedBuffer interleaves stdout and stderr in arrival order.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// maxOutputTail bounds the output kept in a certificate.
const maxOutputTail = 1500

// runCommand executes one command and returns command evidence.
func runCommand(ctx context.Context, run Runner, root, dir, command string, timeout time.Duration) (Evidence, error) {
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	exit, output, err := run(runCtx, joinRoot(root, dir), command)
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return Evidence{}, fmt.Errorf("command %q did not finish within %s", command, timeout)
		}
		return Evidence{}, fmt.Errorf("command %q could not run: %w", command, err)
	}
	code := exit
	return Evidence{
		Type:         EvidenceCommand,
		Command:      command,
		Dir:          dir,
		ExitCode:     &code,
		DurationMS:   time.Since(start).Milliseconds(),
		OutputDigest: DigestBytes([]byte(output)),
		OutputTail:   redactedTail(output, maxOutputTail),
	}, nil
}

// redactedTail returns the last part of output, cut at a line boundary,
// with any line the credential scanner flags replaced by a marker, so a
// certificate that is committed or attached to a pull request cannot carry
// a secret printed by a test.
func redactedTail(output string, limit int) string {
	output = strings.ReplaceAll(output, "\r\n", "\n")
	output = strings.TrimRight(output, "\n")
	if len(output) > limit {
		output = output[len(output)-limit:]
		if i := strings.IndexByte(output, '\n'); i >= 0 {
			output = output[i+1:]
		}
	}
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if len(secrets.ScanText("output", line, secrets.Options{})) > 0 {
			lines[i] = "[line removed: possible credential]"
		}
	}
	return strings.Join(lines, "\n")
}
