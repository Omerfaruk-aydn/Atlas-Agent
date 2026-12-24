package debugger

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-dap"
	"github.com/stretchr/testify/require"
)

func TestNativePythonSessionThreads(t *testing.T) {
	py := locateTestPython(t)
	dir := t.TempDir()
	src := `import threading

result = []

def worker():
    total = 0
    for i in range(3):
        total += i
    result.append(total)

def main():
    th = threading.Thread(target=worker, name="worker")
    th.start()
    th.join()
    print("done", result)

main()
`
	script := filepath.Join(dir, "main.py")
	require.NoError(t, os.WriteFile(script, []byte(src), 0o644))
	spec, err := ResolveLaunch(dir, "python main.py", KindPython, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := StartSpec(ctx, Options{ActionTimeout: 15 * time.Second, PythonPath: py}, spec)
	require.NoError(t, err)
	t.Cleanup(s.Close)
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.Equal(t, "entry", stop.Reason)

	threads, err := s.Threads(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, threads)

	// Conditional breakpoint inside the worker thread at iteration i == 2.
	bps, err := s.SetSourceBreakpoints(ctx, script, []dap.SourceBreakpoint{{Line: 8, Condition: "i == 2"}})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.NotZero(t, stop.ThreadID)
	require.NotEqual(t, 1, stop.ThreadID, "breakpoint should hit the worker thread")

	threads, err = s.Threads(ctx)
	require.NoError(t, err)
	foundWorker := false
	for _, th := range threads {
		if strings.Contains(th.Name, "worker") {
			foundWorker = true
		}
	}
	require.True(t, foundWorker, "threads list should include the worker thread: %+v", threads)

	frames, err := s.StackTrace(ctx, stop.ThreadID, 5)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	require.Equal(t, "worker", frames[0].Name)
	require.Equal(t, 8, frames[0].Line)

	scopes, err := s.Scopes(ctx, frames[0].Id)
	require.NoError(t, err)
	locals := map[string]string{}
	for _, sc := range scopes {
		if sc.Name != "Locals" {
			continue
		}
		vs, verr := s.Variables(ctx, sc.VariablesReference)
		require.NoError(t, verr)
		for _, v := range vs {
			locals[v.Name] = v.Value
		}
	}
	require.Equal(t, "2", locals["i"])
	require.Equal(t, "1", locals["total"])
	res, err := s.Evaluate(ctx, "i * 10", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "20", res.Result)

	_, _ = s.SetBreakpoints(ctx, script, nil)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
	require.Equal(t, 0, *exit)
}

func TestNativePythonSessionSubprocess(t *testing.T) {
	py := locateTestPython(t)
	dir := t.TempDir()
	childSrc := `def compute(n):
    total = 0
    for i in range(n):
        total += i
    print("child", total)
    return total

compute(4)
`
	parentSrc := `import subprocess
import sys

print("parent start")
subprocess.run([sys.executable, "child.py"], check=True)
print("parent done")
`
	parent := filepath.Join(dir, "main.py")
	child := filepath.Join(dir, "child.py")
	require.NoError(t, os.WriteFile(parent, []byte(parentSrc), 0o644))
	require.NoError(t, os.WriteFile(child, []byte(childSrc), 0o644))
	spec, err := ResolveLaunch(dir, "python main.py", KindPython, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := StartSpec(ctx, Options{ActionTimeout: 15 * time.Second, PythonPath: py}, spec)
	require.NoError(t, err)
	t.Cleanup(s.Close)
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.Equal(t, "entry", stop.Reason)

	bps, err := s.SetBreakpoints(ctx, child, []int{4})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.True(t, bps[0].Verified, bps[0].Message)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.NotEqual(t, 1, stop.ThreadID, "child process threads use namespaced ids")

	require.Equal(t, "compute", stop.FuncName)
	require.Equal(t, 4, stop.Line)
	require.Equal(t, filepath.Base(child), filepath.Base(stop.File))
	frames, err := s.StackTrace(ctx, stop.ThreadID, 5)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	require.Equal(t, "compute", frames[0].Name)
	require.Equal(t, 4, frames[0].Line)

	scopes, err := s.Scopes(ctx, frames[0].Id)
	require.NoError(t, err)
	locals := map[string]string{}
	for _, sc := range scopes {
		if sc.Name != "Locals" {
			continue
		}
		vs, verr := s.Variables(ctx, sc.VariablesReference)
		require.NoError(t, verr)
		for _, v := range vs {
			locals[v.Name] = v.Value
		}
	}
	require.Equal(t, "4", locals["n"])
	res, err := s.Evaluate(ctx, "n + 1", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "5", res.Result)

	threads, err := s.Threads(ctx)
	require.NoError(t, err)
	foundChild := false
	for _, th := range threads {
		if strings.Contains(th.Name, "(pid ") {
			foundChild = true
		}
	}
	require.True(t, foundChild, "threads list should include the child process: %+v", threads)

	_, _ = s.SetBreakpoints(ctx, child, nil)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
	require.Equal(t, 0, *exit)
}
