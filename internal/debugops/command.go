package debugops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// commandResult is the bounded raw output of one command execution.
type commandResult struct {
	ExitCode   int
	Output     string
	Truncated  bool
	TimedOut   bool
	DurationMS int64
	Command    string
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	original := len(p)
	if b.buf.Len() < b.limit {
		remaining := b.limit - b.buf.Len()
		if len(p) > remaining {
			b.buf.Write(p[:remaining])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else if original > 0 {
		b.truncated = true
	}
	return original, nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runCommand executes argv (preferred) or a shell command in root with a
// bounded timeout and combined output capture.
func runCommand(ctx context.Context, root string, argv []string, shell, stdin string, env map[string]string, timeoutSeconds int) (commandResult, error) {
	var cmd *exec.Cmd
	display := ""
	if len(argv) > 0 {
		if len(argv) > 64 {
			return commandResult{}, fmt.Errorf("command accepts at most 64 argv entries")
		}
		for _, arg := range argv {
			if len(arg) > 32<<10 || strings.ContainsRune(arg, 0) {
				return commandResult{}, fmt.Errorf("invalid or oversized command argument")
			}
		}
		if strings.TrimSpace(argv[0]) == "" {
			return commandResult{}, fmt.Errorf("command executable is required")
		}
		display = formatCommand(argv)
		cmd = exec.CommandContext(ctx, argv[0], argv[1:]...)
	} else {
		shell = strings.TrimSpace(shell)
		if shell == "" {
			return commandResult{}, fmt.Errorf("provide argv or a shell command")
		}
		if len(shell) > 16<<10 || strings.ContainsRune(shell, 0) {
			return commandResult{}, fmt.Errorf("shell command is too long")
		}
		display = shell
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "cmd.exe", "/C", shell)
		} else {
			cmd = exec.CommandContext(ctx, "/bin/sh", "-c", shell)
		}
	}
	if len(stdin) > 64<<10 {
		return commandResult{}, fmt.Errorf("stdin exceeds 64 KiB")
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = DefaultCommandTimeout
	}
	if timeoutSeconds > MaxCommandTimeout {
		timeoutSeconds = MaxCommandTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = mergeCommandEnv(os.Environ(), env)
	buf := &limitedBuffer{limit: MaxCommandOutput}
	cmd.Stdout = buf
	cmd.Stderr = buf
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start).Milliseconds()
	result := commandResult{
		Output:     buf.String(),
		Truncated:  buf.truncated,
		DurationMS: elapsed,
		Command:    display,
		TimedOut:   errors.Is(runCtx.Err(), context.DeadlineExceeded),
	}
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	} else {
		result.ExitCode = -1
	}
	if result.TimedOut {
		result.ExitCode = 124
		return result, nil
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			result.ExitCode = exitErr.ExitCode()
			return result, nil
		}
		if ctxErr := runCtx.Err(); ctxErr != nil {
			return result, ctxErr
		}
		return result, fmt.Errorf("running command: %w", err)
	}
	return result, nil
}

func mergeCommandEnv(base []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		return base
	}
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	// Replace existing keys case-insensitively on Windows, exactly on Unix.
	caseInsensitive := runtime.GOOS == "windows"
	merged := make([]string, 0, len(base)+len(keys))
	replaced := map[string]bool{}
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			merged = append(merged, entry)
			continue
		}
		match := key
		if caseInsensitive {
			match = strings.ToUpper(key)
		}
		if value, exists := lookupEnvOverride(overrides, key, caseInsensitive); exists {
			if !replaced[match] {
				merged = append(merged, key+"="+value)
				replaced[match] = true
			}
			continue
		}
		merged = append(merged, entry)
	}
	for _, key := range keys {
		match := key
		if caseInsensitive {
			match = strings.ToUpper(key)
		}
		if !replaced[match] {
			merged = append(merged, key+"="+overrides[key])
		}
	}
	return merged
}

func lookupEnvOverride(overrides map[string]string, key string, caseInsensitive bool) (string, bool) {
	if value, ok := overrides[key]; ok {
		return value, true
	}
	if !caseInsensitive {
		return "", false
	}
	upper := strings.ToUpper(key)
	for k, v := range overrides {
		if strings.ToUpper(k) == upper {
			return v, true
		}
	}
	return "", false
}

func formatCommand(argv []string) string {
	parts := make([]string, len(argv))
	for i, arg := range argv {
		if arg == "" || strings.ContainsAny(arg, " \t\"'&|<>^()%!") {
			parts[i] = `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
		} else {
			parts[i] = arg
		}
	}
	return strings.Join(parts, " ")
}
