package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
	"github.com/stretchr/testify/require"
)

func reviewJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return string(data)
}

func TestDecodeReviewRequirementContract(t *testing.T) {
	t.Parallel()
	validPass := reviewJSON(t, map[string]any{
		"verdict": "pass",
		"requirements": []map[string]string{
			{"requirement_id": "R1", "status": "met"},
		},
		"findings": []any{},
	})
	parsed, err := decodeReview(validPass)
	require.NoError(t, err)
	require.NoError(t, checkRequirementCoverage(parsed, []string{"R1"}))

	passWithMissing := reviewJSON(t, map[string]any{
		"verdict": "pass",
		"requirements": []map[string]string{
			{"requirement_id": "R1", "status": "missing", "note": "handler absent"},
		},
		"findings": []any{},
	})
	_, err = decodeReview(passWithMissing)
	require.ErrorContains(t, err, "inconsistent with requirement R1 marked missing")

	missingCoverage := reviewJSON(t, map[string]any{
		"verdict": "fail",
		"requirements": []map[string]string{
			{"requirement_id": "R1", "status": "met"},
		},
		"findings": []map[string]any{{
			"severity": "high", "file": "internal/app.go", "line": 4, "summary": "missing handler", "evidence": "grep found none",
		}},
	})
	parsed, err = decodeReview(missingCoverage)
	require.NoError(t, err)
	require.ErrorContains(t, checkRequirementCoverage(parsed, []string{"R1", "R2"}), "omitted requirement verdicts for: R2")

	extra := reviewJSON(t, map[string]any{
		"verdict": "fail",
		"requirements": []map[string]string{
			{"requirement_id": "R9", "status": "missing"},
		},
		"findings": []map[string]any{{
			"severity": "high", "file": "internal/app.go", "line": 4, "summary": "missing handler", "evidence": "grep found none",
		}},
	})
	parsed, err = decodeReview(extra)
	require.NoError(t, err)
	require.ErrorContains(t, checkRequirementCoverage(parsed, []string{"R1"}), "not in the checklist")

	legacy := `{"verdict":"pass","findings":[]}`
	parsed, err = decodeReview(legacy)
	require.NoError(t, err)
	require.NoError(t, checkRequirementCoverage(parsed, nil))
}

func TestDecideCompletionBlocksRequirementVerdictAndDriftGaps(t *testing.T) {
	t.Parallel()
	degraded := decideCompletion(unifiedInput{
		Requirements: nil,
		Spine: []engineering.RequirementTrace{{
			RequirementID: "R1", Status: "in_progress", Verdict: "partial",
			Gaps: []string{"handler incomplete"},
		}},
	})
	require.Equal(t, incompleteVerdict, degraded.Verdict)
	require.Empty(t, degraded.Open, "spine-only requirements are reported through Spine and Reasons")
	require.NotEmpty(t, degraded.Missing)
	missing := ""
	for _, gap := range degraded.Missing {
		missing += gap + "\n"
	}
	require.Contains(t, missing, "requirement R1: handler incomplete")
	require.Contains(t, missing, "requirement R1 is partial")
	require.Len(t, degraded.Spine, 1)

	drifted := decideCompletion(unifiedInput{
		SpineGaps: []string{"specification status-endpoint drifted at requirement R1: internal/app.go changed"},
	})
	require.Equal(t, incompleteVerdict, drifted.Verdict)
	require.NotEmpty(t, drifted.Missing)
}

func TestSpineRequirementDataBindsSpecPlanEvidenceChangedFilesAndVerdict(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "app.go"), []byte("package app\n"), 0o644))
	spec, err := speccore.Create(root, speccore.Spec{
		Title: "Status endpoint",
		Goal:  "GET /status returns 200",
		Requirements: []speccore.Requirement{{
			ID: "R1", Title: "Status handler", Text: "GET /status returns 200",
			Priority: speccore.PriorityMust, Acceptance: []string{"GET /status returns 200"},
			Verify: []string{"go test ./..."}, Inspect: []string{"handler returns 200"}, Paths: []string{"internal/app.go"},
		}},
		Verify: []string{"go test ./..."},
	}, false)
	require.NoError(t, err)
	spec, err = speccore.Approve(root, spec.ID, "", "auto", speccore.ApprovalTurbo, "")
	require.NoError(t, err)
	spec, err = speccore.Implement(root, spec.ID)
	require.NoError(t, err)

	seed := speccore.SeedPlan(spec)
	plan, err := plancore.Create(root, seed, false)
	require.NoError(t, err)
	plan, err = plancore.Approve(root, plan.Digest, "auto", plancore.ApprovalTurbo, "")
	require.NoError(t, err)
	plan, err = plancore.StartItem(root, "I-R1")
	require.NoError(t, err)
	plan, err = plancore.CompleteItem(root, "I-R1", []plancore.Evidence{
		{Kind: plancore.EvidenceTest, Command: "go test ./...", Result: plancore.ResultPass, Detail: "ok"},
		{Kind: plancore.EvidenceInspection, Check: "handler returns 200", Result: plancore.ResultPass, Detail: "200"},
	}, "done")
	require.NoError(t, err)
	plan, err = plancore.Finish(root, []plancore.Evidence{
		{Kind: plancore.EvidenceTest, Command: "go test ./...", Result: plancore.ResultPass, Detail: "ok"},
	}, "done")
	require.NoError(t, err)
	_, err = speccore.Verify(root, spec.ID, []speccore.Evidence{
		{Kind: speccore.EvidenceCommand, Command: "go test ./...", Result: speccore.ResultPass, Detail: "ok"},
		{Kind: speccore.EvidenceInspection, Check: "handler returns 200", Result: speccore.ResultPass, Detail: "200"},
	}, "verified", "agent")
	require.NoError(t, err)

	a := &sessionAgent{
		workingDir:       root,
		evaluatorLedgers: csync.NewMap[string, *evaluatorLedger](),
	}
	ledger := &evaluatorLedger{root: root, files: []string{"internal/app.go"}}
	a.evaluatorLedgers.Set("s", ledger)
	evaluation := evaluatorDecision{
		Review: reviewPassed,
		Requirements: []requirementVerdict{
			{RequirementID: "R1", Status: "met"},
		},
	}
	rows, gaps := a.spineRequirementData(root, []string{"internal/app.go"}, evaluation)
	require.Empty(t, gaps)
	require.Len(t, rows, 1)
	row := rows[0]
	require.Equal(t, "R1", row.RequirementID)
	require.Equal(t, "spec+plan", row.Source)
	require.Equal(t, "met", row.Verdict)
	require.Contains(t, row.Tests, "go test ./...")
	require.Contains(t, row.FilesChanged, "internal/app.go")
	require.NotEmpty(t, row.Evidence)
	require.Equal(t, []string{"internal/app.go"}, a.changedFilesFor("s", root))

	// A reviewer verdict of missing blocks completion with the requirement ID.
	blockedRows, blockedGaps := a.spineRequirementData(root, []string{"internal/app.go"}, evaluatorDecision{
		Review: reviewFailed,
		Requirements: []requirementVerdict{
			{RequirementID: "R1", Status: "missing", Note: "handler absent"},
		},
	})
	require.Equal(t, "missing", blockedRows[0].Verdict)
	joined := ""
	for _, gap := range blockedGaps {
		joined += gap + "\n"
	}
	require.Contains(t, joined, "R1")
	require.Contains(t, joined, "missing")

	// Drift after verification blocks automatically too.
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "app.go"), []byte("package app\n// drift\n"), 0o644))
	_, driftGaps := a.spineRequirementData(root, []string{"internal/app.go"}, evaluatorDecision{
		Requirements: []requirementVerdict{{RequirementID: "R1", Status: "met"}},
	})
	joined = ""
	for _, gap := range driftGaps {
		joined += gap + "\n"
	}
	require.Contains(t, joined, "drifted")
}
