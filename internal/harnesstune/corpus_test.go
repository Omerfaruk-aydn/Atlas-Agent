package harnesstune

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/stretchr/testify/require"
)

func TestBuildCorpusReplaysCasesIntoTheSandbox(t *testing.T) {
	t.Parallel()
	work, cases := gitFixture(t, 3)
	other := cases[0]
	other.ID, other.WorkingDir = "20261201-100000-otherrepo", t.TempDir()
	noCommit := cases[0]
	noCommit.ID, noCommit.Commit = "20261201-100000-nocommit", ""
	noChecks := cases[0]
	noChecks.ID, noChecks.Checks = "20261201-100000-nochecks", nil
	all := append(append([]harnessmetrics.Case{}, cases...), other, noCommit, noChecks)

	data := t.TempDir()
	suite := filepath.Join(data, "harness", "tune", "suite")
	c, err := BuildCorpus(t.Context(), CorpusOptions{
		WorkDir: work, DataDir: data, SuiteDir: suite, MaxTasks: 10, Runner: redRunner,
		Source: func(context.Context) ([]harnessmetrics.Case, error) { return all, nil },
	})
	require.NoError(t, err)
	require.Len(t, c.Tasks, 3)
	require.Equal(t, 1, c.OtherRepository)
	require.Equal(t, 2, c.Unreplayable)
	for _, id := range c.Tasks {
		// The replay is a copy under the suite holding the pre-request state.
		data, err := os.ReadFile(filepath.Join(suite, id, "repo", "a.txt"))
		require.NoError(t, err)
		require.Equal(t, "start state", string(data))
	}
	live, err := os.ReadFile(filepath.Join(work, "a.txt"))
	require.NoError(t, err)
	require.Equal(t, "end state", string(live), "the live working tree is never touched")
	entries, err := os.ReadDir(work)
	require.NoError(t, err)
	for _, e := range entries {
		require.Contains(t, []string{".git", "a.txt"}, e.Name(), "nothing was written into the working tree")
	}
}

func TestBuildCorpusDropsTasksWhoseCheckAlreadyPasses(t *testing.T) {
	t.Parallel()
	work, cases := gitFixture(t, 2)
	green := func(context.Context, string, string, []string) ([]byte, error) { return []byte("ok"), nil }
	data := t.TempDir()
	c, err := BuildCorpus(t.Context(), CorpusOptions{
		WorkDir: work, DataDir: data, SuiteDir: filepath.Join(data, "suite"), Runner: green,
		Source: func(context.Context) ([]harnessmetrics.Case, error) { return cases, nil },
	})
	require.NoError(t, err)
	require.Empty(t, c.Tasks)
	require.Len(t, c.Rejected, 2)
	require.Contains(t, c.Rejected[0], "already passes")
	_, statErr := os.Stat(filepath.Join(data, "suite", cases[0].ID))
	require.ErrorIs(t, statErr, os.ErrNotExist, "a rejected task is removed from the suite")
}

func TestBuildCorpusReadsTheFailureCorpusByDefault(t *testing.T) {
	t.Parallel()
	work, cases := gitFixture(t, 2)
	data := t.TempDir()
	for _, cs := range cases {
		require.NoError(t, harnessmetrics.SaveCase(data, cs))
	}
	c, err := BuildCorpus(t.Context(), CorpusOptions{WorkDir: work, DataDir: data, SuiteDir: filepath.Join(data, "suite"), Runner: redRunner})
	require.NoError(t, err)
	require.Len(t, c.Tasks, 2)
}

func TestBuildCorpusIsStableAcrossRuns(t *testing.T) {
	t.Parallel()
	work, cases := gitFixture(t, 3)
	data := t.TempDir()
	opts := CorpusOptions{
		WorkDir: work, DataDir: data, SuiteDir: filepath.Join(data, "suite"), Runner: redRunner,
		Source: func(context.Context) ([]harnessmetrics.Case, error) { return cases, nil },
	}
	first, err := BuildCorpus(t.Context(), opts)
	require.NoError(t, err)
	second, err := BuildCorpus(t.Context(), opts)
	require.NoError(t, err)
	require.Equal(t, first.Tasks, second.Tasks)
	require.Len(t, second.Tasks, 3, "tasks already in the suite are revalidated, not duplicated")
}

func TestEnsureSandboxRefusesTheWorkingTreeAndItsParents(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	require.ErrorIs(t, EnsureSandbox(work, work), ErrUnsafeSandbox)
	require.ErrorIs(t, EnsureSandbox(work, filepath.Dir(work)), ErrUnsafeSandbox)
	require.NoError(t, EnsureSandbox(work, filepath.Join(work, ".atlas", "harness", "tune")))
	require.NoError(t, EnsureSandbox(work, t.TempDir()))
	_, err := BuildCorpus(t.Context(), CorpusOptions{WorkDir: work, SuiteDir: work})
	require.ErrorIs(t, err, ErrUnsafeSandbox)
}

func TestBuildCorpusWithoutCasesIsEmptyNotAnError(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	data := t.TempDir()
	c, err := BuildCorpus(t.Context(), CorpusOptions{WorkDir: work, DataDir: data, SuiteDir: filepath.Join(data, "suite")})
	require.NoError(t, err)
	require.Empty(t, c.Tasks)
}
