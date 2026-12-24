package debugger

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNativePythonAttach(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns and injects a Python process")
	}
	py := locateTestPython(t)
	dir := t.TempDir()
	src := `import time

def work():
    total = 0
    for i in range(300):
        total += i
        time.sleep(0.01)
    return total

work()
open("done.txt", "w").write("ok")
`
	script := filepath.Join(dir, "main.py")
	require.NoError(t, os.WriteFile(script, []byte(src), 0o644))
	target := exec.Command(py, script)
	target.Dir = dir
	require.NoError(t, target.Start())
	t.Cleanup(func() {
		if target.Process != nil {
			_ = target.Process.Kill()
			_, _ = target.Process.Wait()
		}
	})
	time.Sleep(500 * time.Millisecond)

	spec, err := ResolveAttach(dir, KindPython, target.Process.Pid)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	s, err := StartSpec(ctx, Options{
		PythonPath: py, ActionTimeout: 10 * time.Second,
	}, spec)
	require.NoError(t, err)

	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	require.Equal(t, "pause", stop.Reason)
	t.Logf("attach stop: %+v", stop)

	bps, err := s.SetBreakpoints(ctx, script, []int{5})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.True(t, bps[0].Verified, bps[0].Message)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.Equal(t, 5, stop.Line)
	require.Equal(t, "work", stop.FuncName)

	frames, err := s.StackTrace(ctx, stop.ThreadID, 5)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	require.Equal(t, "work", frames[0].Name)
	res, err := s.Evaluate(ctx, "total", frames[0].Id)
	require.NoError(t, err)
	require.NotEmpty(t, res.Result)

	_, _ = s.SetBreakpoints(ctx, script, nil)
	s.Close()

	// Detaching must leave the target process running to completion.
	deadline := time.Now().Add(8 * time.Second)
	marker := filepath.Join(dir, "done.txt")
	for time.Now().Before(deadline) {
		if _, serr := os.Stat(marker); serr == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	b, rerr := os.ReadFile(marker)
	require.NoError(t, rerr, "detached target should finish normally")
	require.Equal(t, "ok", string(b))
}
