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

func TestNativeNodeSession(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	src := `let sum = 0;
for (let i = 0; i < 3; i++) {
  sum += i;
  console.log(sum);
}
console.log("done");
`
	mainJS := filepath.Join(dir, "main.js")
	require.NoError(t, os.WriteFile(mainJS, []byte(src), 0o644))
	spec, err := ResolveLaunch(dir, "node main.js", KindNode, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := StartSpec(ctx, Options{ActionTimeout: 15 * time.Second, JSDebugPath: filepath.Join(dir, "missing-js-debug.js")}, spec)
	require.NoError(t, err)
	t.Cleanup(s.Close)
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	t.Logf("entry stop: %+v", stop)
	require.Equal(t, "entry", stop.Reason)
	bps, err := s.SetBreakpoints(ctx, mainJS, []int{3})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.True(t, bps[0].Verified, bps[0].Message)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	t.Logf("bp stop: %+v", stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.Equal(t, 3, stop.Line)
	threads, terr := s.Threads(ctx)
	t.Logf("threads err=%v %+v", terr, threads)
	frames, err := s.StackTrace(ctx, 0, 5)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	t.Logf("frames: %+v", frames)
	scopes, err := s.Scopes(ctx, frames[0].Id)
	require.NoError(t, err)
	t.Logf("scopes: %+v", scopes)
	var vars []string
	for _, sc := range scopes {
		vs, verr := s.Variables(ctx, sc.VariablesReference)
		require.NoError(t, verr)
		t.Logf("scope %s vars: %+v", sc.Name, vs)
		for _, v := range vs {
			vars = append(vars, v.Name+"="+v.Value)
		}
	}
	require.Contains(t, vars, "sum=0")
	res, err := s.Evaluate(ctx, "sum", frames[0].Id)
	require.NoError(t, err)
	t.Logf("eval: %+v", res)
	require.Equal(t, "0", res.Result)
	eval2, err := s.Evaluate(ctx, "i + sum", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "0", eval2.Result)
	require.NoError(t, s.Next(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	t.Logf("step stop: %+v", stop)
	require.Equal(t, "step", stop.Reason)
	_, err = s.SetBreakpoints(ctx, mainJS, nil)
	require.NoError(t, err)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
}
