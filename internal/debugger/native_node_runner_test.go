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

func TestNativeNodeRunnerLogpointsAndCondition(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	src := `let sum = 0;
for (let i = 0; i < 3; i++) {
  sum += i;
  console.log(sum);
}
console.log("done", sum);
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.js"), []byte(src), 0o644))
	r := NewRunner(RunnerConfig{
		Root: dir, SessionID: "native-node-" + t.Name(),
		Options: Options{JSDebugPath: filepath.Join(dir, "missing-js-debug.js"), ActionTimeout: 15 * time.Second},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := r.Start(ctx, StartRequest{Goal: "node loop", Target: "node main.js", Hypotheses: []string{"sum grows"}})
	require.NoError(t, err)
	t.Cleanup(r.Close)

	lp, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", Kind: ProbeLogpoint, File: "main.js", Line: 4, LogMessage: "i={i} sum={sum}"})
	require.NoError(t, err)
	require.True(t, lp.Verified, lp.Message)
	bp, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", File: "main.js", Line: 3, Condition: "i == 2"})
	require.NoError(t, err)
	require.True(t, bp.Verified, bp.Message)

	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, stop.Observation.Kind, stop.Message)
	require.Equal(t, 3, stop.Observation.Line)
	var logged []string
	for _, o := range r.Investigation().Observations {
		if o.Kind == ObsLog {
			logged = append(logged, o.Output)
		}
	}
	require.Equal(t, []string{"i=0 sum=0", "i=1 sum=1"}, logged)
	locals := map[string]string{}
	for _, v := range stop.Observation.Locals {
		locals[v.Name] = v.Value
	}
	require.Equal(t, "2", locals["i"])
	require.Equal(t, "1", locals["sum"])
}
