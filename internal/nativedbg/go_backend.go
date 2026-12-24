package nativedbg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/binsym"
)

// goResumeMode selects how the engine resumes after a stop.
type goResumeMode int

const (
	goResumeContinue goResumeMode = iota
	goResumeNext
	goResumeStepIn
	goResumeStepOut
)

// goBPSpec is a source breakpoint handed to the Go engine.
type goBPSpec struct {
	File         string
	Line         int
	Condition    string
	HitCondition string
	LogMessage   string
}

// goEngineStart describes one process to debug.
type goEngineStart struct {
	exePath       string
	args          []string
	dir           string
	env           []string
	sym           *binsym.BinarySymbolizer
	preferredBase uint64
	entryRVA      uint64
	sink          Sink
	stopOnEntry   bool
	attachPID     int
	attachExe     string
}

type goEngine interface {
	start(ctx context.Context, opts goEngineStart) error
	setBreakpoints(ctx context.Context, file string, specs []goBPSpec) ([]BreakpointResult, error)
	configurationDone(ctx context.Context) error
	resume(ctx context.Context, mode goResumeMode, threadID int) error
	pause(ctx context.Context) error
	threads(ctx context.Context) ([]ThreadInfo, error)
	stackTrace(ctx context.Context, threadID, start, levels int) ([]FrameInfo, error)
	scopes(ctx context.Context, frameID int) ([]ScopeInfo, error)
	variables(ctx context.Context, ref, start, count int) ([]VariableInfo, error)
	evaluate(ctx context.Context, expr string, frameID int) (EvalInfo, error)
	setExceptionBreakpoints(ctx context.Context, filters []string) error
	disconnect(terminate bool) error
}

type goBackend struct {
	cfg     LaunchConfig
	opts    Options
	sink    Sink
	engine  goEngine
	sym     *binsym.BinarySymbolizer
	tempDir string
	closed  bool
}

func newGoBackend(cfg LaunchConfig, opts Options) (Backend, error) {
	engine, err := newGoEngine()
	if err != nil {
		return nil, err
	}
	return &goBackend{cfg: cfg, opts: opts, engine: engine}, nil
}

func (b *goBackend) Capabilities() Capabilities {
	return Capabilities{
		ConfigurationDone: true,
		Conditional:       true,
		HitConditional:    true,
		LogPoints:         true,
		// Exception stops are handled at second chance; no filters offered.
	}
}

func (b *goBackend) Launch(ctx context.Context, cfg LaunchConfig, sink Sink) error {
	b.cfg = cfg
	b.sink = sink
	if cfg.Request == "attach" {
		if cfg.PID <= 0 {
			return errors.New("attach requires a process id")
		}
		img, err := nativeProcessImage(cfg.PID)
		if err != nil {
			return fmt.Errorf("resolving image for pid %d: %w", cfg.PID, err)
		}
		sym, err := binsym.OpenBinarySymbolizer(img)
		if err != nil {
			return fmt.Errorf("opening debuggee image %s: %w", img, err)
		}
		sym.EnsureIndex()
		b.sym = sym
		start := goEngineStart{
			attachPID: cfg.PID, attachExe: img,
			sym: sym, preferredBase: sym.ImageBase,
			sink: sink, stopOnEntry: false,
		}
		if err := b.engine.start(ctx, start); err != nil {
			sym.Close()
			return err
		}
		return nil
	}
	exePath, err := b.buildTarget(ctx, sink)
	if err != nil {
		return err
	}
	sym, err := binsym.OpenBinarySymbolizer(exePath)
	if err != nil {
		_ = os.RemoveAll(b.tempDir)
		return fmt.Errorf("opening built binary: %w", err)
	}
	sym.EnsureIndex()
	b.sym = sym
	entryRVA := uint64(0)
	if sym.Entry >= sym.ImageBase {
		entryRVA = sym.Entry - sym.ImageBase
	} else {
		entryRVA = sym.Entry
	}
	start := goEngineStart{
		exePath: exePath,
		args:    argStrings(cfg.Arguments, "args"),
		dir:     cfg.Dir,
		env:     os.Environ(),
		sym:     sym, preferredBase: sym.ImageBase, entryRVA: entryRVA,
		sink: sink, stopOnEntry: true,
	}
	if err := b.engine.start(ctx, start); err != nil {
		sym.Close()
		_ = os.RemoveAll(b.tempDir)
		return err
	}
	return nil
}

func (b *goBackend) buildTarget(ctx context.Context, sink Sink) (string, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", errors.New("the Go toolchain is required to build a Go debug target: go was not found on PATH")
	}
	mode := argString(b.cfg.Arguments, "mode")
	if mode == "" {
		mode = "debug"
	}
	program := argString(b.cfg.Arguments, "program")
	buildFlags := argString(b.cfg.Arguments, "buildFlags")
	var flags []string
	if strings.TrimSpace(buildFlags) != "" {
		flags = splitFlags(buildFlags)
	}
	hasGC := false
	for _, f := range flags {
		if strings.HasPrefix(f, "-gcflags") || strings.HasPrefix(f, "--gcflags") {
			hasGC = true
			break
		}
	}
	if !hasGC {
		flags = append(flags, "-gcflags=all=-N -l")
	}
	tempDir, err := os.MkdirTemp("", "atlas-debug-*")
	if err != nil {
		return "", fmt.Errorf("creating debug build directory: %w", err)
	}
	b.tempDir = tempDir
	outName := "target"
	if runtime.GOOS == "windows" {
		outName = "target.exe"
	}
	exePath := filepath.Join(tempDir, outName)
	var args []string
	var workDir string
	switch mode {
	case "test":
		if program == "" {
			program = b.cfg.Dir
		}
		workDir = program
		args = append([]string{"test", "-c", "-o", exePath}, flags...)
		args = append(args, ".")
	case "debug":
		if program == "" {
			program = b.cfg.Dir
		}
		if strings.HasSuffix(strings.ToLower(program), ".go") {
			workDir = b.cfg.Dir
			if workDir == "" {
				workDir = filepath.Dir(program)
			}
			args = append([]string{"build", "-o", exePath}, flags...)
			args = append(args, program)
		} else {
			workDir = program
			args = append([]string{"build", "-o", exePath}, flags...)
			args = append(args, ".")
		}
	default:
		return "", fmt.Errorf("unsupported Go launch mode %q", mode)
	}
	if workDir == "" {
		workDir = "."
	}
	buildCtx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	if ctx != nil {
		if _, hasDeadline := ctx.Deadline(); hasDeadline {
			buildCtx, cancel = context.WithTimeout(ctx, 4*time.Minute)
		}
	}
	defer cancel()
	cmd := exec.CommandContext(buildCtx, goBin, args...)
	cmd.Dir = workDir
	cmd.Env = os.Environ()
	out, runErr := cmd.CombinedOutput()
	if len(out) > 0 {
		sink.Output(string(out), "stderr")
	}
	if runErr != nil {
		_ = os.RemoveAll(tempDir)
		detail := strings.TrimSpace(string(out))
		if detail != "" {
			lines := strings.Split(detail, "\n")
			if len(lines) > 6 {
				detail = strings.Join(lines[len(lines)-6:], "\n")
			}
			return "", fmt.Errorf("building debug target failed (%s): %w\n%s", strings.Join(args, " "), runErr, detail)
		}
		return "", fmt.Errorf("building debug target failed (%s): %w", strings.Join(args, " "), runErr)
	}
	return exePath, nil
}

// splitFlags splits a buildFlags string, honouring simple quotes.
func splitFlags(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// --- Engine delegates ---

func (b *goBackend) SetBreakpoints(ctx context.Context, file string, bps []SourceBreakpoint) ([]BreakpointResult, error) {
	specs := make([]goBPSpec, 0, len(bps))
	for _, bp := range bps {
		specs = append(specs, goBPSpec{
			File: file, Line: bp.Line, Condition: bp.Condition,
			HitCondition: bp.HitCondition, LogMessage: bp.LogMessage,
		})
	}
	return b.engine.setBreakpoints(ctx, file, specs)
}

func (b *goBackend) SetExceptionBreakpoints(ctx context.Context, filters []string) error {
	return b.engine.setExceptionBreakpoints(ctx, filters)
}

func (b *goBackend) ConfigurationDone(ctx context.Context) error {
	return b.engine.configurationDone(ctx)
}

func (b *goBackend) Continue(ctx context.Context, threadID int) error {
	return b.engine.resume(ctx, goResumeContinue, threadID)
}

func (b *goBackend) Next(ctx context.Context, threadID int) error {
	return b.engine.resume(ctx, goResumeNext, threadID)
}

func (b *goBackend) StepIn(ctx context.Context, threadID int) error {
	return b.engine.resume(ctx, goResumeStepIn, threadID)
}

func (b *goBackend) StepOut(ctx context.Context, threadID int) error {
	return b.engine.resume(ctx, goResumeStepOut, threadID)
}

func (b *goBackend) Pause(ctx context.Context, threadID int) error {
	return b.engine.pause(ctx)
}

func (b *goBackend) Threads(ctx context.Context) ([]ThreadInfo, error) {
	return b.engine.threads(ctx)
}

func (b *goBackend) StackTrace(ctx context.Context, threadID, start, levels int) ([]FrameInfo, error) {
	return b.engine.stackTrace(ctx, threadID, start, levels)
}

func (b *goBackend) Scopes(ctx context.Context, frameID int) ([]ScopeInfo, error) {
	return b.engine.scopes(ctx, frameID)
}

func (b *goBackend) Variables(ctx context.Context, ref, start, count int) ([]VariableInfo, error) {
	return b.engine.variables(ctx, ref, start, count)
}

func (b *goBackend) Evaluate(ctx context.Context, expr string, frameID int) (EvalInfo, error) {
	return b.engine.evaluate(ctx, expr, frameID)
}

func (b *goBackend) Disconnect(ctx context.Context, terminate bool) error {
	if b.closed {
		return nil
	}
	b.closed = true
	err := b.engine.disconnect(terminate)
	if b.sym != nil {
		b.sym.Close()
	}
	if b.tempDir != "" {
		_ = os.RemoveAll(b.tempDir)
	}
	return err
}

// matchHitCondition supports "", an exact count, and comparison expressions
// such as ">= 3".
func matchHitCondition(cond string, count int) bool {
	cond = strings.TrimSpace(cond)
	if cond == "" {
		return true
	}
	if n, err := strconv.Atoi(cond); err == nil {
		return count == n
	}
	for _, op := range []string{"==", "!=", ">=", "<=", ">", "<", "%"} {
		if strings.HasPrefix(cond, op) {
			rest := strings.TrimSpace(strings.TrimPrefix(cond, op))
			n, err := strconv.Atoi(rest)
			if err != nil {
				return true
			}
			switch op {
			case "==":
				return count == n
			case "!=":
				return count != n
			case ">=":
				return count >= n
			case "<=":
				return count <= n
			case ">":
				return count > n
			case "<":
				return count < n
			case "%":
				return n != 0 && count%n == 0
			}
		}
	}
	return true
}

// renderLogMessage substitutes {expr} placeholders using evaluate.
func renderLogMessage(msg string, evaluate func(string) (string, error)) string {
	var out strings.Builder
	for i := 0; i < len(msg); {
		if msg[i] == '{' {
			depth := 0
			end := -1
			for j := i; j < len(msg); j++ {
				switch msg[j] {
				case '{':
					depth++
				case '}':
					depth--
					if depth == 0 {
						end = j
					}
				}
				if end >= 0 {
					break
				}
			}
			if end > i {
				expr := strings.TrimSpace(msg[i+1 : end])
				if expr != "" {
					if val, err := evaluate(expr); err == nil {
						out.WriteString(val)
						i = end + 1
						continue
					} else {
						out.WriteString("<error: " + err.Error() + ">")
						i = end + 1
						continue
					}
				}
			}
		}
		out.WriteByte(msg[i])
		i++
	}
	return out.String()
}
