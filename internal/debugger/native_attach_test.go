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

func TestNativeGoAttach(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not found")
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod":  "module attachprog\n\ngo 1.21\n",
		"main.go": "package main\n\nimport \"time\"\n\nfunc main() {\n\tfor {\n\t\ttime.Sleep(50 * time.Millisecond)\n\t}\n}\n",
	})
	out := filepath.Join(dir, "attach.exe")
	cmd := exec.Command(goBin, "build", "-gcflags=all=-N -l", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	if b, berr := cmd.CombinedOutput(); berr != nil {
		t.Fatalf("build: %v %s", berr, b)
	}
	target := exec.Command(out)
	require.NoError(t, target.Start())
	t.Cleanup(func() {
		if target.Process != nil {
			_ = target.Process.Kill()
			_, _ = target.Process.Wait()
		}
	})
	time.Sleep(300 * time.Millisecond)
	spec, err := ResolveAttach(dir, KindGo, target.Process.Pid)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := StartSpec(ctx, Options{DlvPath: filepath.Join(dir, "missing-dlv"), ActionTimeout: 10 * time.Second}, spec)
	if err != nil {
		t.Fatalf("attach start: %v", err)
	}
	t.Cleanup(s.Close)
	stop, exit, err := s.WaitStopped(ctx)
	require.NoError(t, err)
	require.Nil(t, exit)
	t.Logf("attach stop: %+v", stop)
	threads, err := s.Threads(ctx)
	require.NoError(t, err)
	t.Logf("threads: %+v", threads)
	require.NotEmpty(t, threads)
}
