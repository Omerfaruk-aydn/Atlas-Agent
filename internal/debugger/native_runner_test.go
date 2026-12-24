package debugger

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func nativeRunner(t *testing.T, root string) *Runner {
	t.Helper()
	return NewRunner(RunnerConfig{
		Root: root, SessionID: "native-" + t.Name(),
		Options: Options{DlvPath: filepath.Join(root, ".missing-dlv"), ActionTimeout: 20 * time.Second},
	})
}

func writeNativeGoModule(t *testing.T) string {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":       "module nativeprog\n\ngo 1.21\n",
		"main.go":      delveProgram,
		"calc.go":      "package main\n\nfunc add(a, b int) int {\n\tsum := a + b\n\treturn sum\n}\n",
		"calc_test.go": "package main\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif add(2, 3) != 5 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
	})
	return root
}

func TestNativeGoRunnerLogpoints(t *testing.T) {
	root := writeNativeGoModule(t)
	r := nativeRunner(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	res, err := r.Start(ctx, StartRequest{
		Goal: "watch total grow", Target: "go run .",
		Hypotheses: []string{"total accumulates 0+1+2+3"},
	})
	require.NoError(t, err)
	t.Cleanup(r.Close)
	require.Equal(t, StatusActive, res.Investigation.Status)

	lp, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", Kind: ProbeLogpoint, File: "main.go", Line: 8, LogMessage: "i={i} total={total}"})
	require.NoError(t, err)
	require.True(t, lp.Verified, lp.Message)
	p, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", File: "main.go", Line: 10, Expressions: []string{"total"}})
	require.NoError(t, err)
	require.True(t, p.Verified, p.Message)

	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, StateStopped, stop.State, stop.Message)
	require.Equal(t, ObsHit, stop.Observation.Kind, stop.Message)
	vals := map[string]string{}
	for _, v := range stop.Observation.Values {
		vals[v.Expression] = v.Value
	}
	require.Equal(t, "6", vals["total"])
	var logged []string
	for _, o := range r.Investigation().Observations {
		if o.Kind == ObsLog {
			logged = append(logged, o.Output)
		}
	}
	require.Equal(t, []string{"i=0 total=0", "i=1 total=0", "i=2 total=1", "i=3 total=3"}, logged)

	_, err = r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisConfirmed, Summary: "total grows"})
	require.NoError(t, err)
	_, err = r.Verdict(VerdictRequest{Outcome: OutcomeRootCause, Conclusion: "expected behavior"})
	require.NoError(t, err)
}

func TestNativeGoRunnerConditionalProbe(t *testing.T) {
	root := writeNativeGoModule(t)
	r := nativeRunner(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := r.Start(ctx, StartRequest{Goal: "conditional", Target: "go run .", Hypotheses: []string{"i reaches 2"}})
	require.NoError(t, err)
	t.Cleanup(r.Close)
	cond, err := r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 7, Condition: "i == 2"})
	require.NoError(t, err)
	require.True(t, cond.Verified, cond.Message)
	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, stop.Observation.Kind, stop.Message)
	locals := map[string]string{}
	for _, v := range stop.Observation.Locals {
		locals[v.Name] = v.Value
	}
	require.Equal(t, "2", locals["i"], "locals: %+v", stop.Observation.Locals)
}

func TestNativeGoRunnerGoTest(t *testing.T) {
	root := writeNativeGoModule(t)
	r := nativeRunner(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := r.Start(ctx, StartRequest{Target: "TestAdd", Hypotheses: []string{"add returns the right sum"}})
	require.NoError(t, err)
	t.Cleanup(r.Close)
	require.Contains(t, res.Investigation.Target, "go test")
	_, err = r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", File: "calc.go", Line: 5, Expressions: []string{"sum", "a", "b"}})
	require.NoError(t, err)
	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, stop.Observation.Kind, stop.Message)
	vals := map[string]string{}
	for _, v := range stop.Observation.Values {
		vals[v.Expression] = v.Value
	}
	require.Equal(t, "5", vals["sum"])
	require.Equal(t, "2", vals["a"])
	require.Equal(t, "3", vals["b"])
}

func TestNativeGoRunnerPauseInfiniteLoop(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":  "module spin\n\ngo 1.21\n",
		"main.go": "package main\n\nimport \"time\"\n\nfunc main() {\n\tcounter := 0\n\tfor counter >= 0 {\n\t\tcounter++\n\t\ttime.Sleep(time.Millisecond)\n\t}\n}\n",
	})
	r := nativeRunner(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, err := r.Start(ctx, StartRequest{Target: "go run .", Hypotheses: []string{"the loop never ends"}, Limits: Limits{StepWaitSeconds: 2}})
	require.NoError(t, err)
	t.Cleanup(r.Close)
	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.True(t, stop.TimedOut, stop.Message)
	require.Equal(t, StateStopped, stop.State)
	require.Equal(t, "main.main", stop.Observation.Func)
	insp, err := r.Inspect(ctx, InspectRequest{HypothesisID: "h1", Expressions: []string{"counter"}})
	require.NoError(t, err)
	require.NotEmpty(t, insp.Observation.Values[0].Value, "%+v", insp.Observation.Values[0])
	require.Empty(t, insp.Observation.Values[0].Error, "locals: %+v", insp.Observation.Locals)
	require.NotEqual(t, "0", insp.Observation.Values[0].Value, "the loop had time to count")
}
