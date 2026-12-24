package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
	"github.com/stretchr/testify/require"
)

func runPlanCommand(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	command := newPlanCommand()
	command.PersistentFlags().String("cwd", "", "")
	command.PersistentFlags().String("data-dir", "", "")
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&bytes.Buffer{})
	command.SetArgs(append([]string{"--cwd", root}, args...))
	err := command.ExecuteContext(t.Context())
	return out.String(), err
}

func cliTestPlan() plancore.Plan {
	return plancore.Plan{
		ID:       "plan-cli-test",
		Goal:     "Add a health endpoint",
		Success:  []string{"GET /healthz returns 200 with status ok"},
		NonGoals: []string{"No metrics endpoint"},
		Constraints: []string{
			"Keep the existing route registration style",
		},
		Assumptions: []plancore.Assumption{{ID: "A1", Text: "The router supports HEAD requests", ValidateBy: "Inspect internal/server routes"}},
		Risks:       []plancore.Risk{{ID: "K1", Text: "Route conflicts with the catch-all handler", Mitigation: "Register before the catch-all", Trigger: "Existing route tests fail"}},
		Decisions:   []plancore.Decision{{ID: "D1", Title: "Handler location", Choice: "New file in internal/server", Rationale: "Matches existing handlers"}},
		Milestones:  []plancore.Milestone{{ID: "M1", Title: "Health endpoint works", ExitCriteria: []string{"Handler and route tests pass"}}},
		Requirements: []plancore.Requirement{
			{ID: "R1", Text: "Health endpoint responds", ItemIDs: []string{"I1", "I2"}},
		},
		Items: []plancore.Item{
			{
				ID: "I1", Title: "Implement health handler", Milestone: "M1", OwnerRole: "backend",
				OwnedPaths: []string{"internal/server/health.go"},
				Acceptance: []string{"Handler writes status ok with HTTP 200"},
				Verify:     []string{"go test ./internal/server/..."}, Estimate: "S", Risk: "low",
			},
			{
				ID: "I2", Title: "Register health route", Milestone: "M1", OwnerRole: "backend",
				DependsOn: []string{"I1"}, OwnedPaths: []string{"internal/server/routes.go"},
				Acceptance: []string{"GET /healthz returns 200"},
				Verify:     []string{"go test ./internal/server/..."},
				Inspect:    []string{"HEAD /healthz returns headers without a body"},
				Estimate:   "S", Risk: "low",
			},
		},
		Triggers: []plancore.Trigger{{ID: "T1", Kind: plancore.TriggerBlocked, Condition: "Any item is blocked", Action: "Replan the route"}},
		Verify:   []string{"go test ./..."},
		Budget:   plancore.Budget{MaxItems: 8},
	}
}

func TestPlanCLIWorkflow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	planFile := filepath.Join(root, "plan.json")
	data, err := json.Marshal(cliTestPlan())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(planFile, data, 0o644))

	out, err := runPlanCommand(t, root, "create", "--file", planFile)
	require.NoError(t, err, out)
	require.Contains(t, out, "Plan created as a draft")
	require.Contains(t, out, "plan plan-cli-test v1 [draft]")

	out, err = runPlanCommand(t, root, "lint")
	require.NoError(t, err, out)
	require.Contains(t, out, "Plan lint clean.")

	out, err = runPlanCommand(t, root, "status", "--json")
	require.NoError(t, err, out)
	var summary plancore.StatusSummary
	require.NoError(t, json.Unmarshal([]byte(out), &summary))
	require.Equal(t, plancore.StatusDraft, summary.Status)
	require.Equal(t, 2, summary.Progress.Total)

	// Review is performed by the agent tool; record the verdict directly here.
	plan, err := plancore.Load(root)
	require.NoError(t, err)
	_, err = plancore.RecordReview(root, plan.Digest, plancore.VerdictPass, nil, "review")
	require.NoError(t, err)

	out, err = runPlanCommand(t, root, "approve", "--digest", plan.Digest, "--note", "approved in CLI test")
	require.NoError(t, err, out)
	require.Contains(t, out, "[approved]")

	out, err = runPlanCommand(t, root, "next")
	require.NoError(t, err, out)
	require.Contains(t, out, "I1 — Implement health handler")

	out, err = runPlanCommand(t, root, "start", "I1")
	require.NoError(t, err, out)
	require.Contains(t, out, "[active]")

	out, err = runPlanCommand(t, root, "complete", "I1", "--evidence", `{"kind":"command","command":"go test ./internal/server/...","result":"pass","detail":"ok internal/server 0.02s"}`)
	require.NoError(t, err, out)
	require.Contains(t, out, "1/2 done")

	out, err = runPlanCommand(t, root, "assumption", "A1", "--status", "confirmed", "--evidence", "Routes are registered through the shared mux")
	require.NoError(t, err, out)

	out, err = runPlanCommand(t, root, "start", "I2")
	require.NoError(t, err, out)
	out, err = runPlanCommand(t, root, "block", "I2", "--reason", "mux constructor signature unknown")
	require.NoError(t, err, out)
	require.Contains(t, out, "FIRING TRIGGER T1")

	out, err = runPlanCommand(t, root, "dismiss-trigger", "T1", "--reason", "resolved locally without scope change")
	require.NoError(t, err, out)
	require.NotContains(t, out, "FIRING TRIGGER")

	out, err = runPlanCommand(t, root, "skip", "I2", "--reason", "route already registered generically")
	require.NoError(t, err, out)

	out, err = runPlanCommand(t, root, "apply")
	require.NoError(t, err, out)
	contract, _, err := workplan.Load(root)
	require.NoError(t, err)
	require.NotNil(t, contract)
	require.Len(t, contract.Features, 1, "skipped items are omitted from the work contract")
	require.True(t, contract.Features[0].Done)

	out, err = runPlanCommand(t, root, "finish", "--note", "Verified in CLI test", "--evidence", `{"kind":"command","command":"go test ./...","result":"pass","detail":"ok all packages"}`)
	require.NoError(t, err, out)
	require.Contains(t, out, "Plan finished.")
	require.Contains(t, out, "[done]")

	out, err = runPlanCommand(t, root, "show")
	require.NoError(t, err, out)
	require.Contains(t, out, "Verified in CLI test")
	require.Contains(t, out, "## Outcome")

	out, err = runPlanCommand(t, root, "history")
	require.NoError(t, err, out)
	require.Contains(t, out, "current version: 1")
}

func TestPlanCLILintFailureAndNoPlan(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	out, err := runPlanCommand(t, root, "show")
	require.NoError(t, err, out)
	require.Contains(t, out, "No plan exists")

	weak := cliTestPlan()
	weak.Items[0].Acceptance = []string{"works"}
	planFile := filepath.Join(root, "bad.json")
	data, err := json.Marshal(weak)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(planFile, data, 0o644))
	out, err = runPlanCommand(t, root, "create", "--file", planFile)
	require.NoError(t, err, out)

	out, err = runPlanCommand(t, root, "lint", "--json")
	require.Error(t, err)
	require.Contains(t, out, "item-acceptance")

	// Approval without review fails; replan bumps the version.
	out, err = runPlanCommand(t, root, "approve")
	require.Error(t, err)
	require.NotContains(t, out, "approved")

	fixedFile := filepath.Join(root, "fixed.json")
	fixed := cliTestPlan()
	fixed.Items = append([]plancore.Item(nil), fixed.Items...)
	fixed.Items[0].Acceptance = []string{"Handler writes status ok with HTTP 200"}
	fixedData, err := json.Marshal(fixed)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(fixedFile, fixedData, 0o644))

	// Replan without a reason is rejected.
	out, err = runPlanCommand(t, root, "replan", "--file", fixedFile)
	require.Error(t, err)
	_ = out
	out, err = runPlanCommand(t, root, "replan", "--file", fixedFile, "--reason", "Clarified acceptance", "--trigger", "T1")
	require.NoError(t, err, out)
	require.Contains(t, out, "v1 -> v2")
	require.Contains(t, out, "plan plan-cli-test v2 [draft]")

	out, err = runPlanCommand(t, root, "history")
	require.NoError(t, err, out)
	require.Contains(t, out, "v1: archived")
	out, err = runPlanCommand(t, root, "diff")
	require.NoError(t, err, out)
	require.Contains(t, out, "v1 -> v2")
}
