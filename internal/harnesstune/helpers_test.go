package harnesstune

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/evaluation"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/stretchr/testify/require"
)

// evidenceFor builds the evidence of one A/B run over n tasks with the given
// repeats, using the real evaluation statistics.
func evidenceFor(n, repeats int, basePass, candPass func(task, attempt int) bool, baseCost, candCost float64) Evidence {
	var records []evaluation.BenchRecord
	for task := range n {
		for attempt := range repeats {
			for _, v := range []struct {
				name string
				pass bool
				cost float64
			}{
				{evaluation.ImproveBaseline, basePass(task, attempt), baseCost},
				{evaluation.ImproveCandidate, candPass(task, attempt), candCost},
			} {
				score := 0.0
				if v.pass {
					score = 100
				}
				records = append(records, evaluation.BenchRecord{
					Task: fmt.Sprintf("task-%02d", task), Variant: v.name, Attempt: attempt,
					Passed: v.pass, Score: score, Cost: v.cost, Tokens: int64(v.cost * 1000), DurationMS: 1000,
				})
			}
		}
	}
	return Evidence{
		Comparison:         evaluation.CompareVariants(records, evaluation.ImproveBaseline, evaluation.ImproveCandidate),
		BaselineLatencyMS:  1000,
		CandidateLatencyMS: 1000,
	}
}

func yes(int, int) bool { return true }
func no(int, int) bool  { return false }

// gitFixture creates a repository with n recorded failure cases, all replayed
// from the same commit, and returns the working directory and the cases.
func gitFixture(t *testing.T, n int) (string, []harnessmetrics.Case) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	project := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = project
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(project, "a.txt"), []byte("end state"), 0o644))
	git("add", "-A")
	git("commit", "-q", "-m", "end")
	commit := git("rev-parse", "HEAD")
	var cases []harnessmetrics.Case
	for i := range n {
		cases = append(cases, harnessmetrics.Case{
			ID: fmt.Sprintf("20261201-10000%d-case%04d", i%10, i), Request: fmt.Sprintf("fix behaviour %d in a.txt", i),
			Reason: "checks unmet", WorkingDir: project, Commit: commit, Checks: []string{"make test"},
			Files: []harnessmetrics.CaseFile{{Path: "a.txt", Before: "start state", Existed: true}},
		})
	}
	return project, cases
}

// redRunner makes every check fail, as a red-at-start check does.
func redRunner(_ context.Context, _, _ string, _ []string) ([]byte, error) {
	return []byte("FAIL: work is missing"), errors.New("exit status 1")
}
