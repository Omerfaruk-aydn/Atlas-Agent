package debugger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const delveProgram = `package main

import "fmt"

func compute(n int) int {
	total := 0
	for i := 0; i < n; i++ {
		total += i
	}
	return total
}

func main() {
	fmt.Println(compute(4))
}
`

func contextWithTimeout(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(t.Context(), d)
}

func delveRunner(t *testing.T, root string) *Runner {
	t.Helper()
	dlv := locateDlv(t)
	return NewRunner(RunnerConfig{
		Root: root, SessionID: "delve-" + t.Name(),
		Options: Options{DlvPath: dlv, ActionTimeout: 20 * time.Second},
	})
}

func writeDelveModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":       "module delveprog\n\ngo 1.21\n",
		"main.go":      delveProgram,
		"calc.go":      "package main\n\nfunc add(a, b int) int {\n\tsum := a + b\n\treturn sum\n}\n",
		"calc_test.go": "package main\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif add(2, 3) != 5 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
	})
	return root
}

// TestRunnerAgainstDelveCapturesLocals debugs a real Go program under dlv,
// hits a probe three times and records the loop variables each time.
func TestRunnerAgainstDelveCapturesLocals(t *testing.T) {
	root := writeDelveModule(t)
	r := delveRunner(t, root)
	ctx, cancel := contextWithTimeout(t, 90*time.Second)
	defer cancel()

	res, err := r.Start(ctx, StartRequest{
		Goal: "watch total grow", Target: "go run .",
		Hypotheses: []string{"total accumulates 0+1+2+3"},
	})
	require.NoError(t, err)
	t.Cleanup(r.Close)
	require.Equal(t, StatusActive, res.Investigation.Status)

	p, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", File: "main.go", Line: 8, Expressions: []string{"total", "i"}})
	require.NoError(t, err)
	require.True(t, p.Verified, p.Message)

	want := []struct{ i, total string }{{"0", "0"}, {"1", "0"}, {"2", "1"}}
	for n, w := range want {
		stop, err := r.Resume(ctx, ResumeContinue)
		require.NoError(t, err)
		require.Equal(t, StateStopped, stop.State, "hit %d: %s", n+1, stop.Message)
		require.Equal(t, ObsHit, stop.Observation.Kind, "hit %d: %s", n+1, stop.Message)
		vals := map[string]string{}
		for _, v := range stop.Observation.Values {
			vals[v.Expression] = v.Value
		}
		require.Equal(t, w.i, vals["i"], "hit %d", n+1)
		require.Equal(t, w.total, vals["total"], "hit %d", n+1)
		locals := map[string]string{}
		for _, v := range stop.Observation.Locals {
			locals[v.Name] = v.Value
		}
		require.Equal(t, w.total, locals["total"])
		require.Equal(t, "main.compute", stop.Observation.Func)
	}

	_, err = r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisConfirmed, Summary: "total was 0, 0, 1 at i=0,1,2"})
	require.NoError(t, err)
	_, err = r.Verdict(VerdictRequest{Outcome: OutcomeRootCause, Conclusion: "no bug; total accumulates as expected"})
	require.NoError(t, err)
	path, md, err := r.Report()
	require.NoError(t, err)
	require.FileExists(t, path)
	require.Contains(t, md, "total")
}

// TestRunnerAgainstDelveLogpoints records logpoint output without stopping.
func TestRunnerAgainstDelveLogpoints(t *testing.T) {
	root := writeDelveModule(t)
	r := delveRunner(t, root)
	ctx, cancel := contextWithTimeout(t, 90*time.Second)
	defer cancel()

	_, err := r.Start(ctx, StartRequest{Target: "go run .", Hypotheses: []string{"total grows"}})
	require.NoError(t, err)
	t.Cleanup(r.Close)

	lp, err := r.AddProbe(ctx, ProbeSpec{HypothesisID: "h1", Kind: ProbeLogpoint, File: "main.go", Line: 8, LogMessage: "i={i} total={total}"})
	require.NoError(t, err)
	require.True(t, lp.Verified, lp.Message)
	_, err = r.AddProbe(ctx, ProbeSpec{File: "main.go", Line: 10})
	require.NoError(t, err)

	stop, err := r.Resume(ctx, ResumeContinue)
	require.NoError(t, err)
	require.Equal(t, ObsHit, stop.Observation.Kind, stop.Message)
	require.Equal(t, 10, stop.Observation.Line)

	require.Eventually(t, func() bool {
		_, _ = r.Resume(ctx, ResumeContinue) // drains the remaining output via the exit
		return true
	}, 30*time.Second, time.Second)
	var logs []string
	for _, o := range r.Investigation().Observations {
		if o.Kind == ObsLog {
			logs = append(logs, o.Output)
		}
	}
	require.Equal(t, []string{"i=0 total=0", "i=1 total=0", "i=2 total=1", "i=3 total=3"}, logs)
}

// TestRunnerAgainstDelveGoTest debugs a single Go test by name.
func TestRunnerAgainstDelveGoTest(t *testing.T) {
	root := writeDelveModule(t)
	r := delveRunner(t, root)
	ctx, cancel := contextWithTimeout(t, 120*time.Second)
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

	_, err = r.Verdict(VerdictRequest{HypothesisID: "h1", Status: HypothesisConfirmed, Summary: "add(2, 3) computed sum=5"})
	require.NoError(t, err)
}

// TestRunnerAgainstDelvePausesInfiniteLoop proves a hung program is paused
// and inspected rather than waited on forever.
func TestRunnerAgainstDelvePausesInfiniteLoop(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":  "module spin\n\ngo 1.21\n",
		"main.go": "package main\n\nimport \"time\"\n\nfunc main() {\n\tcounter := 0\n\tfor counter >= 0 {\n\t\tcounter++\n\t\ttime.Sleep(time.Millisecond)\n\t}\n}\n",
	})
	r := delveRunner(t, root)
	ctx, cancel := contextWithTimeout(t, 90*time.Second)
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

	_, err = os.Stat(filepath.Join(r.Store().Dir(r.Investigation().ID), InvestigationFile))
	require.NoError(t, err)
}
