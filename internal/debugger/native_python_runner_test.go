package debugger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNativePythonRunnerLogpointsAndCondition(t *testing.T) {
	py := locateTestPython(t)
	dir := t.TempDir()
	src := `def main():
    x = 0
    for i in range(3):
        x += i
    print("done", x)

main()
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.py"), []byte(src), 0o644))
	r := NewRunner(RunnerConfig{
		Root: dir, SessionID: "native-py-" + t.Name(),
		Options: Options{PythonPath: py, ActionTimeout: 15 * time.Second},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := r.Start(ctx, StartRequest{Goal: "python loop", Target: "python main.py", Hypotheses: []string{"x grows"}})
	require.NoError(t, err)
	t.Cleanup(r.Close)

	lp, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", Kind: ProbeLogpoint, File: "main.py", Line: 4, LogMessage: "i={i} x={x}"})
	require.NoError(t, err)
	require.True(t, lp.Verified, lp.Message)
	bp, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", File: "main.py", Line: 5, Condition: "x == 3"})
	require.NoError(t, err)
	require.True(t, bp.Verified, bp.Message)

	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, stop.Observation.Kind, stop.Message)
	require.Equal(t, 5, stop.Observation.Line)
	var logged []string
	for _, o := range r.Investigation().Observations {
		if o.Kind == ObsLog {
			logged = append(logged, o.Output)
		}
	}
	require.Equal(t, []string{"i=0 x=0", "i=1 x=0", "i=2 x=1"}, logged)
	locals := map[string]string{}
	for _, v := range stop.Observation.Locals {
		locals[v.Name] = v.Value
	}
	require.Equal(t, "3", locals["x"])
}
