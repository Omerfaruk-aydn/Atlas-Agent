package debugger

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func lookTestNpm() (string, error) {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("npm.cmd"); err == nil {
			return p, nil
		}
	}
	return exec.LookPath("npm")
}

func TestNativeNodeNpmRunScript(t *testing.T) {
	if _, lerr := lookTestNpm(); lerr != nil {
		t.Skip("npm not available")
	}
	dir := t.TempDir()
	pkg := `{
  "name": "native-npm-fixture",
  "version": "1.0.0",
  "scripts": {
    "start": "node main.js"
  }
}
`
	mainJS := `let sum = 0;
for (let i = 0; i < 4; i++) {
  sum += i;
}
console.log("done", sum);
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0o644))
	script := filepath.Join(dir, "main.js")
	require.NoError(t, os.WriteFile(script, []byte(mainJS), 0o644))
	spec, err := ResolveLaunch(dir, "npm run start", KindNode, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := StartSpec(ctx, Options{
		ActionTimeout: 15 * time.Second,
		JSDebugPath:   filepath.Join(dir, "missing-js-debug.js"),
	}, spec)
	require.NoError(t, err)
	t.Cleanup(s.Close)
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	t.Logf("npm entry stop: %+v", stop)
	require.Equal(t, "entry", stop.Reason)

	bps, err := s.SetBreakpoints(ctx, script, []int{3})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.True(t, bps[0].Verified, bps[0].Message)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.Equal(t, 3, stop.Line)
	frames, err := s.StackTrace(ctx, stop.ThreadID, 5)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	res, err := s.Evaluate(ctx, "i", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "0", res.Result)

	_, _ = s.SetBreakpoints(ctx, script, nil)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
	require.Equal(t, 0, *exit)
}

func TestNativeNodeNpmShellScript(t *testing.T) {
	if _, lerr := lookTestNpm(); lerr != nil {
		t.Skip("npm not available")
	}
	dir := t.TempDir()
	pkg := `{
  "name": "native-npm-shell-fixture",
  "version": "1.0.0",
  "scripts": {
    "start": "node -e \"require('./main.js')\""
  }
}
`
	mainJS := `function work(n) {
  const total = n * 2;
  return total;
}
console.log("result", work(5));
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0o644))
	script := filepath.Join(dir, "main.js")
	require.NoError(t, os.WriteFile(script, []byte(mainJS), 0o644))
	spec, err := ResolveLaunch(dir, "npm run start", KindNode, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := StartSpec(ctx, Options{
		ActionTimeout: 15 * time.Second,
		JSDebugPath:   filepath.Join(dir, "missing-js-debug.js"),
	}, spec)
	require.NoError(t, err)
	t.Cleanup(s.Close)
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)

	bps, err := s.SetBreakpoints(ctx, script, []int{2})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.Equal(t, "work", stop.FuncName)
	require.Equal(t, 2, stop.Line)
	frames, err := s.StackTrace(ctx, stop.ThreadID, 5)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	res, err := s.Evaluate(ctx, "n", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "5", res.Result)

	_, _ = s.SetBreakpoints(ctx, script, nil)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
}
