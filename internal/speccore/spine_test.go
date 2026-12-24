package speccore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/stretchr/testify/require"
)

func testSpec(linkPath string) Spec {
	return Spec{
		Title: "Status endpoint",
		Goal:  "GET /status returns 200 and a JSON body",
		Tags:  []string{"test"},
		Requirements: []Requirement{{
			ID:         "R1",
			Title:      "Status handler",
			Text:       "GET /status answers 200 with a JSON body",
			Priority:   PriorityMust,
			Acceptance: []string{"GET /status returns 200 with a JSON body"},
			Verify:     []string{"go test ./..."},
			Inspect:    []string{"handler returns 200"},
			Paths:      []string{linkPath},
		}},
		Verify: []string{"go test ./..."},
	}
}

func verifiedSpecFixture(t *testing.T, root, linkPath string) *Spec {
	t.Helper()
	spec, err := Create(root, testSpec(linkPath), false)
	require.NoError(t, err)
	errs, _ := SplitProblems(Lint(spec))
	require.Empty(t, errs)
	spec, err = Approve(root, spec.ID, "", "auto", ApprovalTurbo, "")
	require.NoError(t, err)
	spec, err = Implement(root, spec.ID)
	require.NoError(t, err)
	spec, err = Verify(root, spec.ID, []Evidence{
		{Kind: EvidenceCommand, Check: "go test", Command: "go test ./...", Result: ResultPass, Detail: "ok"},
		{Kind: EvidenceInspection, Check: "handler returns 200", Result: ResultPass, Detail: "observed 200 OK"},
	}, "all checks pass", "agent")
	require.NoError(t, err)
	return spec
}

func planFixture(t *testing.T, root string, spec *Spec, linkPath string) *plancore.Plan {
	t.Helper()
	seed := SeedPlan(spec)
	plan, err := plancore.Create(root, seed, false)
	require.NoError(t, err)
	errs, _ := plancore.SplitProblems(plancore.Lint(plan))
	require.Empty(t, errs)
	plan, err = plancore.Approve(root, plan.Digest, "auto", plancore.ApprovalTurbo, "")
	require.NoError(t, err)
	plan, err = plancore.StartItem(root, "I-R1")
	require.NoError(t, err)
	plan, err = plancore.CompleteItem(root, "I-R1", []plancore.Evidence{
		{Kind: plancore.EvidenceTest, Check: "go test", Command: "go test ./...", Result: plancore.ResultPass, Detail: "ok"},
		{Kind: plancore.EvidenceInspection, Check: "handler returns 200", Result: plancore.ResultPass, Detail: "observed 200"},
	}, "implemented")
	require.NoError(t, err)
	plan, err = plancore.Finish(root, []plancore.Evidence{
		{Kind: plancore.EvidenceTest, Check: "contract", Command: "go test ./...", Result: plancore.ResultPass, Detail: "ok"},
	}, "done")
	require.NoError(t, err)
	_ = plan
	loaded, err := plancore.Load(root)
	require.NoError(t, err)
	return loaded
}

func TestSpineLinksRequirementPlanEvidenceTestsAndVerdict(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "app.go"), []byte("package app\n"), 0o644))
	spec := verifiedSpecFixture(t, root, "internal/app.go")
	plan := planFixture(t, root, spec, "internal/app.go")

	report, err := Spine(root, spec, plan, []string{"internal/app.go"})
	require.NoError(t, err)
	require.True(t, report.Verified)
	require.Len(t, report.Rows, 1)
	row := report.Rows[0]
	require.Equal(t, "R1", row.RequirementID)
	require.True(t, row.Covered)
	require.True(t, row.Satisfied)
	require.Equal(t, "pass", row.Verdict)
	require.Equal(t, "verified", row.Status)
	require.Equal(t, []string{"I-R1"}, row.Items)
	require.NotEmpty(t, row.Evidence)
	var sources []string
	for _, ev := range row.Evidence {
		require.NotEmpty(t, ev.Source)
		require.Equal(t, ResultPass, ev.Result)
		sources = append(sources, ev.Source)
	}
	require.Contains(t, sources, "spec_verification")
	require.Contains(t, row.Tests, "go test ./...")
	require.Equal(t, []string{"internal/app.go"}, row.ChangedFiles)
	require.Empty(t, report.Gaps, "a verified spec with passing evidence has no spine gaps")
	require.Empty(t, DriftGapLines(root, []string{"internal/other.go"}))

	// Changing a linked file after verification drifts the spec and blocks
	// completion automatically with the owning requirement.
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "app.go"), []byte("package app\n// changed\n"), 0o644))
	gaps := DriftGapLines(root, nil)
	require.NotEmpty(t, gaps)
	joined := ""
	for _, gap := range gaps {
		joined += gap + "\n"
	}
	require.Contains(t, joined, "R1")
	require.Contains(t, joined, "drifted")
	report, err = Spine(root, spec, plan, nil)
	require.NoError(t, err)
	require.Equal(t, "drifted", report.Rows[0].Status)
	require.False(t, report.Rows[0].Verdict == "pass" && len(report.Rows[0].Gaps) == 0)
}

func TestDriftGapLinesBlocksApprovedSpecOnTouchedLinkedPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec := testSpec("internal/approved.go")
	created, err := Create(root, spec, false)
	require.NoError(t, err)
	_, err = Approve(root, created.ID, "", "auto", ApprovalTurbo, "")
	require.NoError(t, err)
	require.Empty(t, DriftGapLines(root, nil), "an untouched approved draft-like spec does not block unrelated work")
	gaps := DriftGapLines(root, []string{"internal/approved.go"})
	require.Len(t, gaps, 1)
	require.Contains(t, gaps[0], "approved specification")
	require.Contains(t, gaps[0], "R1")
}

func TestDriftGapLinesRequiresImplementingSpecToBePlannedAndVerified(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	created, err := Create(root, testSpec("internal/impl.go"), false)
	require.NoError(t, err)
	_, err = Approve(root, created.ID, "", "auto", ApprovalTurbo, "")
	require.NoError(t, err)
	_, err = Implement(root, created.ID)
	require.NoError(t, err)
	gaps := DriftGapLines(root, nil)
	joined := ""
	for _, gap := range gaps {
		joined += gap + "\n"
	}
	require.Contains(t, joined, "is implementing")
	require.Contains(t, joined, "R1")
	require.Contains(t, joined, "no verification")
}

func TestDriftGapLinesIgnoresDraftSpecs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_, err := Create(root, testSpec("internal/draft.go"), false)
	require.NoError(t, err)
	require.Empty(t, DriftGapLines(root, []string{"internal/draft.go"}))
	refs, err := RequirementRefs(root, []string{"internal/draft.go"})
	require.NoError(t, err)
	require.Empty(t, refs)
}

func TestVerifyRejectsEvidenceTaggedForUnprovenRequirement(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec, err := Create(root, testSpec("internal/app.go"), false)
	require.NoError(t, err)
	_, err = Approve(root, spec.ID, "", "auto", ApprovalTurbo, "")
	require.NoError(t, err)
	_, err = Verify(root, spec.ID, []Evidence{
		{Kind: EvidenceCommand, Command: "go test ./...", Result: ResultPass, RequirementIDs: []string{"R9"}},
	}, "", "agent")
	require.ErrorContains(t, err, "unknown requirement")
	_, err = Verify(root, spec.ID, []Evidence{
		{Kind: EvidenceCommand, Command: "go test ./...", Result: ResultPass, RequirementIDs: []string{}},
		{Kind: EvidenceInspection, Check: "handler returns 200", Result: ResultPass, Detail: "ok"},
	}, "", "agent")
	require.NoError(t, err)
	loaded, err := Load(root, spec.ID)
	require.NoError(t, err)
	verification, ok := loaded.LatestVerification(loaded.Digest)
	require.True(t, ok)
	require.Contains(t, verification.Evidence[0].RequirementIDs, "R1")
	require.NotEmpty(t, verification.Evidence[0].ID)
}

func TestRequirementRefsMergesSpecAndPlanRequirements(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "app.go"), []byte("package app\n"), 0o644))
	spec := verifiedSpecFixture(t, root, "internal/app.go")
	planFixture(t, root, spec, "internal/app.go") // finished plan is not active, so no plan refs remain

	refs, err := RequirementRefs(root, nil)
	require.NoError(t, err)
	require.Len(t, refs, 1)
	require.Equal(t, "R1", refs[0].ID)
	require.Equal(t, "spec", refs[0].Source)
	require.Equal(t, spec.ID, refs[0].SpecID)
	require.NotEmpty(t, refs[0].Acceptance)
	require.Equal(t, []string{"internal/app.go"}, refs[0].Paths)

	// An active plan contributes requirement refs even without a spec.
	root2 := t.TempDir()
	seed := plancore.Plan{
		Goal:         "Ship the feature",
		Success:      []string{"feature works end to end"},
		Milestones:   []plancore.Milestone{{ID: "M1", Title: "Core", ExitCriteria: []string{"tests pass"}}},
		Requirements: []plancore.Requirement{{ID: "P1", Text: "Provide the feature", ItemIDs: []string{"I1"}}},
		Items: []plancore.Item{{
			ID: "I1", Title: "Implement feature", Milestone: "M1", RequirementIDs: []string{"P1"},
			Acceptance: []string{"feature endpoint returns 200"}, Verify: []string{"go test ./..."},
			OwnedPaths: []string{"internal/feature.go"},
		}},
	}
	_, err = plancore.Create(root2, seed, false)
	require.NoError(t, err)
	refs, err = RequirementRefs(root2, nil)
	require.NoError(t, err)
	require.Len(t, refs, 1)
	require.Equal(t, "P1", refs[0].ID)
	require.Equal(t, "plan", refs[0].Source)
	require.Equal(t, []string{"I1"}, refs[0].Items)
}
