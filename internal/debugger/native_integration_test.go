package debugger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNativeGoSessionBasics(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module nativeprog\n\ngo 1.21\n"), 0o644))
	src := `package main

import "fmt"

func main() {
	sum := 0
	for i := 0; i < 3; i++ {
		sum += i
		fmt.Println(sum)
	}
	fmt.Println("done")
}
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := Start(ctx, Options{DlvPath: filepath.Join(dir, "missing-dlv"), ActionTimeout: 15 * time.Second}, dir, nil)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(s.Close)
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	require.NotNil(t, stop)
	t.Logf("entry stop: %+v", stop)
	require.Equal(t, "entry", stop.Reason)
	mainGo := filepath.Join(dir, "main.go")
	bps, err := s.SetBreakpoints(ctx, mainGo, []int{8})
	require.NoError(t, err)
	require.Len(t, bps, 1)
	require.True(t, bps[0].Verified, bps[0].Message)
	require.NoError(t, s.Continue(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	t.Logf("bp stop: %+v", stop)
	require.Equal(t, "breakpoint", stop.Reason)
	require.Equal(t, 8, stop.Line)
	threads, terr := s.Threads(ctx)
	t.Logf("threads err=%v %+v", terr, threads)
	frames, err := s.StackTrace(ctx, 0, 1)
	require.NoError(t, err)
	require.NotEmpty(t, frames)
	t.Logf("frames: %+v", frames)
	scopes, err := s.Scopes(ctx, frames[0].Id)
	require.NoError(t, err)
	require.NotEmpty(t, scopes)
	found := false
	for _, sc := range scopes {
		vars, err := s.Variables(ctx, sc.VariablesReference)
		require.NoError(t, err)
		t.Logf("scope %s vars: %+v", sc.Name, vars)
		for _, v := range vars {
			t.Logf("var %s=%s (%s)", v.Name, v.Value, v.Type)
			if v.Name == "sum" {
				found = true
				require.Equal(t, "0", v.Value)
			}
		}
	}
	evres, everr := s.Evaluate(ctx, "sum", frames[0].Id)
	t.Logf("eval sum: %+v err=%v", evres, everr)
	require.True(t, found)
	res, err := s.Evaluate(ctx, "sum", frames[0].Id)
	require.NoError(t, err)
	require.Equal(t, "0", res.Result)
	require.NoError(t, s.Next(ctx))
	stop, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	t.Logf("step stop: %+v", stop)
	require.Equal(t, "step", stop.Reason)
	_, err = s.SetBreakpoints(ctx, mainGo, nil)
	require.NoError(t, err)
	require.NoError(t, s.Continue(ctx))
	_, exit, err = s.WaitStopped(ctx)
	require.NoError(t, err)
	require.NotNil(t, exit)
	require.Equal(t, 0, *exit)
}
