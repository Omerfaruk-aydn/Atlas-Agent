package autopsy

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/errmemory"
	"github.com/stretchr/testify/require"
)

func TestSaveLoadRenderReportAndStoreLessons(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	now := time.Date(2026, 4, 5, 12, 0, 0, 0, time.UTC)
	rep := &Report{
		ID:          "autopsy-20260405-120000-a1b2c3",
		SessionID:   "sess-1",
		RepoRoot:    root,
		Status:      StatusCompleted,
		CreatedAt:   now,
		UpdatedAt:   now,
		CompletedAt: &now,
		Incident: Incident{
			Format:    FormatGoStack,
			ErrorType: "runtime error: nil pointer dereference",
			Message:   "invalid memory address or nil pointer dereference",
			Signature: ErrorSignature{
				ErrorType:   "runtime error: nil pointer dereference",
				TopRepoFile: "internal/billing/invoice.go",
				TopFunction: "Total",
				Canonical:   "runtime error: nil pointer dereference|internal/billing/invoice.go|Total",
			},
		},
		Timeline: []TimelineEvent{
			{Timestamp: now, Phase: "start", Summary: "Autopsy started"},
			{Timestamp: now, Phase: "reproduce", Summary: "Reproduction VERIFIED on attempt 1"},
		},
		Reproduction: ReproductionSummary{
			Verified:        true,
			MaxAttempts:     3,
			VerifiedAttempt: 1,
			ReproFilePath:   "internal/billing/repro_test.go",
			Command:         "go test ./internal/billing -run TestRepro",
			Attempts: []ReproAttempt{
				{Attempt: 1, ExitCode: 2, Verified: true, SignatureMatch: SignatureMatchResult{Matched: true, Reason: "matched"}},
			},
		},
		Hypotheses: []Hypothesis{
			{ID: "H1", Statement: "Nil Invoice receiver", Owner: "hyp-1", Evidence: []string{"invoice.go:88"}, Verdict: VerdictConfirmed},
		},
		RootCause: RootCause{
			Summary: "Invoice.Total dereferenced nil receiver",
			File:    "internal/billing/invoice.go",
			Line:    88,
			Symbol:  "(*Invoice).Total",
		},
		FixDiff:      "--- a/internal/billing/invoice.go\n+++ b/internal/billing/invoice.go\n@@ -1 +1,4 @@\n+if inv == nil { return 0 }\n",
		ChangedFiles: []string{"internal/billing/invoice.go", "internal/billing/repro_test.go"},
		RegressionTest: RegressionTest{
			Path:    "internal/billing/repro_test.go",
			Command: "go test ./internal/billing -run TestRepro",
			Passed:  true,
		},
		Gate: GateResult{
			Passed:              true,
			ReproPassed:         true,
			ExistingTestsPassed: true,
			NoUnrelatedChanges:  true,
			VerifierPassed:      true,
		},
		ResidualRisk: []string{"Nil invoices return 0 instead of returning an explicit error."},
	}

	require.NoError(t, StoreLessons(root, rep))
	require.True(t, rep.LessonsStored)

	entry, ok := errmemory.Lookup(root, rep.Incident.Signature.Canonical)
	require.True(t, ok)
	require.NotEmpty(t, entry.Fixes)
	require.Contains(t, entry.Fixes[0], "Invoice.Total")

	require.NoError(t, SaveReport(root, rep))
	require.FileExists(t, filepath.Join(root, ".atlas", "autopsy", rep.ID, "report.json"))
	require.FileExists(t, filepath.Join(root, ".atlas", "autopsy", rep.ID, "report.md"))

	mdBytes, err := os.ReadFile(rep.ReportMDPath)
	require.NoError(t, err)
	md := string(mdBytes)
	require.Contains(t, md, "## Timeline")
	require.Contains(t, md, "## Reproduction")
	require.Contains(t, md, "## Hypotheses")
	require.Contains(t, md, "## Root Cause")
	require.Contains(t, md, "## Fix Diff")
	require.Contains(t, md, "## Regression Test & Completion Gate")
	require.Contains(t, md, "## Residual Risk")

	loaded, err := LoadReport(root, rep.ID)
	require.NoError(t, err)
	require.Equal(t, rep.ID, loaded.ID)
	require.Equal(t, StatusCompleted, loaded.Status)
	require.True(t, loaded.LessonsStored)
}
