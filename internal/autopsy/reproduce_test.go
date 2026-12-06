package autopsy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/rehearsal"
	"github.com/stretchr/testify/require"
)

type fakeReproGenerator struct {
	candidates []ReproCandidate
	calls      int
}

func (f *fakeReproGenerator) Generate(_ context.Context, _ Incident, _ []ReproAttempt) (ReproCandidate, error) {
	idx := f.calls
	if idx >= len(f.candidates) {
		idx = len(f.candidates) - 1
	}
	f.calls++
	return f.candidates[idx], nil
}

type fakeReproRunner struct {
	results []ReproRunResult
	calls   int
}

func (f *fakeReproRunner) Run(_ context.Context, _ string, _ ReproCandidate) (ReproRunResult, error) {
	idx := f.calls
	if idx >= len(f.results) {
		idx = len(f.results) - 1
	}
	f.calls++
	return f.results[idx], nil
}

func TestReproduceVerifiesOnlyMatchingSignatureAndRecordsAttempts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "billing"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "billing", "charge.py"), []byte("def charge_card():\n    pass\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "billing", "other.py"), []byte("def other_fn():\n    pass\n"), 0o644))

	incidentRaw := `Traceback (most recent call last):
  File "/srv/app/billing/charge.py", line 52, in charge_card
    return amount / count
ZeroDivisionError: division by zero`

	inc := ParseIncident(incidentRaw)
	require.NoError(t, MapFrames(context.Background(), root, nil, &inc))
	require.Equal(t, "billing/charge.py", inc.Signature.TopRepoFile)

	gen := &fakeReproGenerator{
		candidates: []ReproCandidate{
			{File: rehearsal.File{Path: "tests/repro_1.py", Content: "assert True"}, Command: "pytest tests/repro_1.py"},
			{File: rehearsal.File{Path: "tests/repro_2.py", Content: "raise ValueError()"}, Command: "pytest tests/repro_2.py"},
			{File: rehearsal.File{Path: "tests/repro_3.py", Content: "charge_card(10, 0)"}, Command: "pytest tests/repro_3.py"},
		},
	}
	runner := &fakeReproRunner{
		results: []ReproRunResult{
			// Attempt 1: exits 0 -> not reproduced.
			{ExitCode: 0, Output: "1 passed"},
			// Attempt 2: fails with a DIFFERENT error/frame -> NOT verified.
			{ExitCode: 1, Output: "Traceback (most recent call last):\n  File \"/tmp/billing/other.py\", line 2, in other_fn\nValueError: wrong error"},
			// Attempt 3: fails with matching error type + top in-repo frame -> VERIFIED.
			{ExitCode: 1, Output: "Traceback (most recent call last):\n  File \"/tmp/work/billing/charge.py\", line 52, in charge_card\nZeroDivisionError: division by zero"},
		},
	}

	summary, err := Reproduce(context.Background(), inc, ReproduceOptions{
		RepoRoot:    root,
		MaxAttempts: 5,
		Generator:   gen,
		Runner:      runner,
	})
	require.NoError(t, err)
	require.True(t, summary.Verified)
	require.Equal(t, 3, summary.VerifiedAttempt)
	require.Equal(t, "tests/repro_3.py", summary.ReproFilePath)
	require.Len(t, summary.Attempts, 3)
	require.False(t, summary.Attempts[0].Verified)
	require.False(t, summary.Attempts[1].Verified)
	require.True(t, summary.Attempts[2].Verified)
}

func TestReproduceExhaustsBoundedAttemptsWithoutFalsePositive(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "billing"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "billing", "charge.py"), []byte("def charge_card():\n    pass\n"), 0o644))

	inc := ParseIncident("Traceback (most recent call last):\n  File \"/srv/billing/charge.py\", line 5, in charge_card\nZeroDivisionError: division by zero")
	require.NoError(t, MapFrames(context.Background(), root, nil, &inc))

	gen := &fakeReproGenerator{
		candidates: []ReproCandidate{{Command: "pytest tests/repro.py"}},
	}
	runner := &fakeReproRunner{
		results: []ReproRunResult{
			{ExitCode: 2, Output: "SyntaxError: invalid syntax"},
		},
	}

	summary, err := Reproduce(context.Background(), inc, ReproduceOptions{
		RepoRoot:    root,
		MaxAttempts: 2,
		Generator:   gen,
		Runner:      runner,
	})
	require.NoError(t, err)
	require.False(t, summary.Verified)
	require.Len(t, summary.Attempts, 2)
}

func TestRehearsalReproRunnerDoesNotTouchRealRepo(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "app.go"), []byte("package main\n"), 0o644))

	runner := &RehearsalReproRunner{
		DataDir: filepath.Join(t.TempDir(), "data"),
		CommandRunner: func(_ context.Context, dir, _ string, _ []string) (string, int, error) {
			// Verify the repro file was written inside the isolated rehearsal copy.
			_, err := os.Stat(filepath.Join(dir, "repro_test.go"))
			require.NoError(t, err)
			return "panic: runtime error: nil pointer dereference", 2, nil
		},
	}

	res, err := runner.Run(context.Background(), root, ReproCandidate{
		File:    rehearsal.File{Path: "repro_test.go", Content: "package main\n"},
		Command: "go test ./...",
	})
	require.NoError(t, err)
	require.Equal(t, 2, res.ExitCode)
	// The real repository must remain untouched.
	_, err = os.Stat(filepath.Join(root, "repro_test.go"))
	require.True(t, os.IsNotExist(err))
}
