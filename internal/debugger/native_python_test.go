package debugger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func locateTestPython(t *testing.T) string {
	t.Helper()
	candidates := []string{
		`C:\Users\Ömer&Ceylin\AppData\Local\Programs\Python\Python311\python.exe`,
		`C:\Users\Ömer&Ceylin\AppData\Local\Programs\Python\Python312\python.exe`,
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	t.Skip("no test Python interpreter found")
	return ""
}

func TestNativePythonSession(t *testing.T) {
	py := locateTestPython(t)
	dir := t.TempDir()
	src := `def add(a, b):
    total = a + b
    return total

def main():
    x = 0
    for i in range(3):
        x = add(x, i)
    print("done", x)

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
	require.NotNil(t, stop)
	t.Logf("entry stop: %+v", stop)
	require.Equal(t, "entry", stop.Reason)
	bps, err := s.SetBreakpoints(ctx, script, []int{2})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.True(t, bps[0].Verified, bps[0].Message)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	t.Logf("bp stop: %+v", stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.Equal(t, 2, stop.Line)
	frames, err := s.StackTrace(ctx, 0, 5)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	t.Logf("frames: %+v", frames)
	scopes, err := s.Scopes(ctx, frames[0].Id)
	require.NoError(t, err)
	var vars []string
	for _, sc := range scopes {
		vs, verr := s.Variables(ctx, sc.VariablesReference)
		require.NoError(t, verr)
		t.Logf("scope %s vars: %+v", sc.Name, vs)
		for _, v := range vs {
			vars = append(vars, v.Name+"="+v.Value)
		}
	}
	require.Contains(t, vars, "a=0")
	require.Contains(t, vars, "b=0")
	res, err := s.Evaluate(ctx, "a + b", frames[0].Id)
	require.NoError(t, err)
	t.Logf("eval: %+v", res)
	require.Equal(t, "0", res.Result)
	require.NoError(t, s.Next(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.Equal(t, "step", stop.Reason)
	require.Equal(t, 3, stop.Line)
	res, err = s.Evaluate(ctx, "total", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "0", res.Result)
	_, err = s.SetBreakpoints(ctx, script, nil)
	require.NoError(t, err)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
	require.Equal(t, 0, *exit)
}
