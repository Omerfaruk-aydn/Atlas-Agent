package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/db"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/stretchr/testify/require"
)

type planPermissionStub struct {
	*mockPermissionService
	approveGrant    bool
	approveCalls    int
	lastDescription string
}

func (p *planPermissionStub) Request(_ context.Context, req permission.CreatePermissionRequest) (bool, error) {
	// Ordinary plan mutations are allowed; only approve is a user decision
	// whose prompt and answer the tests observe.
	if req.Action == "approve" {
		p.approveCalls++
		p.lastDescription = req.Description
		return p.approveGrant, nil
	}
	return true, nil
}

func toolTestPlan() plancore.Plan {
	return plancore.Plan{
		ID:       "plan-tool-test",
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

func runPlanTool(t *testing.T, tool fantasy.AgentTool, payload map[string]any) fantasy.ToolResponse {
	t.Helper()
	data, err := json.Marshal(payload)
	require.NoError(t, err)
	resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "plan-call", Name: PlanToolName, Input: string(data)})
	require.NoError(t, err)
	return resp
}

func planMeta(t *testing.T, resp fantasy.ToolResponse) PlanResponseMetadata {
	t.Helper()
	var meta PlanResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	return meta
}

func TestPlanToolFullLifecycle(t *testing.T) {
	root := t.TempDir()
	perms := &planPermissionStub{mockPermissionService: &mockPermissionService{}, approveGrant: true}
	reviews := 0
	var seenContext string
	tool := NewPlanTool(PlanToolOptions{
		WorkingDir:   root,
		Permissions:  perms,
		ApprovalMode: func() string { return plancore.ApprovalAlways },
		Review: func(_ context.Context, req PlanReviewRequest) (PlanReviewResult, error) {
			reviews++
			seenContext = req.Context
			if reviews == 1 {
				return PlanReviewResult{Verdict: plancore.VerdictFail, Findings: []string{"R1 does not mention the response body"}, Reviewer: "test-reviewer"}, nil
			}
			return PlanReviewResult{Verdict: plancore.VerdictPass, Reviewer: "test-reviewer"}, nil
		},
	})

	// create assigns draft status.
	resp := runPlanTool(t, tool, map[string]any{"action": "create", "plan": toolTestPlan()})
	require.False(t, resp.IsError, resp.Content)
	meta := planMeta(t, resp)
	require.Equal(t, "create", meta.Action)
	require.Equal(t, 1, meta.Version)
	require.Equal(t, "draft", meta.Status)

	// A second create without replace is rejected.
	resp = runPlanTool(t, tool, map[string]any{"action": "create", "plan": toolTestPlan()})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "already exists")

	// lint is clean.
	resp = runPlanTool(t, tool, map[string]any{"action": "lint"})
	require.False(t, resp.IsError, resp.Content)
	var lintOut struct {
		Errors int `json:"errors"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &lintOut))
	require.Zero(t, lintOut.Errors)

	// First review fails with findings; the reviewer sees the supplied context.
	resp = runPlanTool(t, tool, map[string]any{"action": "review", "context": "User asked for a health endpoint"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "R1 does not mention the response body")
	require.Equal(t, "User asked for a health endpoint", seenContext)

	// Approval is refused until a review passes.
	resp = runPlanTool(t, tool, map[string]any{"action": "approve"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "passing independent review")

	// Second review passes; approve asks the user once with the plan attached.
	resp = runPlanTool(t, tool, map[string]any{"action": "review", "context": "User asked for a health endpoint"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Independent review passed")
	resp = runPlanTool(t, tool, map[string]any{"action": "approve", "digest": planMeta(t, resp).Digest})
	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, 1, perms.approveCalls)
	require.Contains(t, perms.lastDescription, "Approve plan plan-tool-test v1")
	require.Contains(t, perms.lastDescription, "Add a health endpoint")
	meta = planMeta(t, resp)
	require.Equal(t, "approved", meta.Status)

	// next lists the dependency-ready first item.
	resp = runPlanTool(t, tool, map[string]any{"action": "next"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"ready_waves"`)
	var nextOut struct {
		ReadyWaves [][]plancore.Item `json:"ready_waves"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &nextOut))
	require.Len(t, nextOut.ReadyWaves, 1)
	require.Equal(t, "I1", nextOut.ReadyWaves[0][0].ID)

	// Cannot complete before starting.
	resp = runPlanTool(t, tool, map[string]any{"action": "complete", "item_id": "I1", "evidence": []map[string]any{{"kind": "command", "command": "go test ./internal/server/...", "result": "pass"}}})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "start it before completing")

	resp = runPlanTool(t, tool, map[string]any{"action": "start", "item_id": "I1"})
	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, "active", planMeta(t, resp).Status)

	// Wrong command evidence is rejected.
	resp = runPlanTool(t, tool, map[string]any{"action": "complete", "item_id": "I1", "evidence": []map[string]any{{"kind": "command", "command": "go test ./other/...", "result": "pass"}}})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "not proven yet")

	// Passing evidence completes I1.
	resp = runPlanTool(t, tool, map[string]any{"action": "complete", "item_id": "I1", "evidence": []map[string]any{{"kind": "command", "command": "go test ./internal/server/...", "result": "pass", "detail": "ok internal/server 0.02s"}}})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Ready next: I2")

	// I2 needs both command and inspection evidence.
	require.False(t, runPlanTool(t, tool, map[string]any{"action": "start", "item_id": "I2"}).IsError)
	resp = runPlanTool(t, tool, map[string]any{"action": "complete", "item_id": "I2", "evidence": []map[string]any{{"kind": "command", "command": "go test ./internal/server/...", "result": "pass"}}})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "inspection of")
	resp = runPlanTool(t, tool, map[string]any{"action": "complete", "item_id": "I2", "evidence": []map[string]any{
		{"kind": "command", "command": "go test ./internal/server/...", "result": "pass", "detail": "ok"},
		{"kind": "inspection", "check": "HEAD /healthz returns headers without a body", "result": "pass", "detail": "Observed 200 with Content-Length: 0 and no body"},
	}})
	require.False(t, resp.IsError, resp.Content)

	// Finish requires contract evidence.
	resp = runPlanTool(t, tool, map[string]any{"action": "finish"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "contract evidence")
	resp = runPlanTool(t, tool, map[string]any{"action": "finish", "note": "Health endpoint verified", "evidence": []map[string]any{{"kind": "command", "command": "go test ./...", "result": "pass", "detail": "ok all packages"}}})
	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, "done", planMeta(t, resp).Status)

	// show returns the rendered markdown with the finisher's note.
	resp = runPlanTool(t, tool, map[string]any{"action": "show"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Health endpoint verified")
}

func TestPlanToolApprovalPolicies(t *testing.T) {
	t.Run("auto approves a small low-risk plan without prompting", func(t *testing.T) {
		root := t.TempDir()
		perms := &planPermissionStub{mockPermissionService: &mockPermissionService{}, approveGrant: true}
		tool := NewPlanTool(PlanToolOptions{
			WorkingDir: root, Permissions: perms,
			ApprovalMode: func() string { return plancore.ApprovalAuto },
			Review: func(context.Context, PlanReviewRequest) (PlanReviewResult, error) {
				return PlanReviewResult{Verdict: plancore.VerdictPass, Reviewer: "r"}, nil
			},
		})
		require.False(t, runPlanTool(t, tool, map[string]any{"action": "create", "plan": toolTestPlan()}).IsError)
		require.False(t, runPlanTool(t, tool, map[string]any{"action": "review"}).IsError)
		resp := runPlanTool(t, tool, map[string]any{"action": "approve"})
		require.False(t, resp.IsError, resp.Content)
		require.Zero(t, perms.approveCalls, "auto approval must not prompt for a small plan")
		require.Contains(t, resp.Content, `"approved_by":"auto"`)
	})

	t.Run("auto prompts and records user approval for a risky plan", func(t *testing.T) {
		root := t.TempDir()
		perms := &planPermissionStub{mockPermissionService: &mockPermissionService{}, approveGrant: false}
		tool := NewPlanTool(PlanToolOptions{
			WorkingDir: root, Permissions: perms,
			ApprovalMode: func() string { return plancore.ApprovalAuto },
			Review: func(context.Context, PlanReviewRequest) (PlanReviewResult, error) {
				return PlanReviewResult{Verdict: plancore.VerdictPass, Reviewer: "r"}, nil
			},
		})
		plan := toolTestPlan()
		plan.Items[0].OwnedPaths = []string{"go.mod"}
		require.False(t, runPlanTool(t, tool, map[string]any{"action": "create", "plan": plan}).IsError)
		require.False(t, runPlanTool(t, tool, map[string]any{"action": "review"}).IsError)
		resp := runPlanTool(t, tool, map[string]any{"action": "approve"})
		require.False(t, resp.IsError, resp.Content)
		require.Equal(t, 1, perms.approveCalls)
		require.Contains(t, resp.Content, "did not approve")

		perms.approveGrant = true
		resp = runPlanTool(t, tool, map[string]any{"action": "approve"})
		require.False(t, resp.IsError, resp.Content)
		require.Equal(t, 2, perms.approveCalls)
		require.Contains(t, resp.Content, `"approved_by":"user"`)
	})

	t.Run("turbo skips prompting and review", func(t *testing.T) {
		root := t.TempDir()
		perms := &planPermissionStub{mockPermissionService: &mockPermissionService{}, approveGrant: false}
		tool := NewPlanTool(PlanToolOptions{
			WorkingDir: root, Permissions: perms,
			ApprovalMode: func() string { return plancore.ApprovalTurbo },
			Review: func(context.Context, PlanReviewRequest) (PlanReviewResult, error) {
				return PlanReviewResult{}, context.DeadlineExceeded
			},
		})
		require.False(t, runPlanTool(t, tool, map[string]any{"action": "create", "plan": toolTestPlan()}).IsError)
		resp := runPlanTool(t, tool, map[string]any{"action": "approve"})
		require.False(t, resp.IsError, resp.Content)
		require.Zero(t, perms.approveCalls)
		require.Contains(t, resp.Content, `"approved_by":"auto"`)
	})
}

func TestPlanToolRejectsDefectsBeforeReview(t *testing.T) {
	root := t.TempDir()
	reviewCalls := 0
	tool := NewPlanTool(PlanToolOptions{
		WorkingDir: root,
		Permissions: &planPermissionStub{
			mockPermissionService: &mockPermissionService{}, approveGrant: true,
		},
		Review: func(context.Context, PlanReviewRequest) (PlanReviewResult, error) {
			reviewCalls++
			return PlanReviewResult{Verdict: plancore.VerdictPass, Reviewer: "r"}, nil
		},
	})
	weak := toolTestPlan()
	weak.Items[0].Acceptance = []string{"works"}
	resp := runPlanTool(t, tool, map[string]any{"action": "create", "plan": weak})
	require.False(t, resp.IsError, resp.Content)
	resp = runPlanTool(t, tool, map[string]any{"action": "review"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "lint error")
	require.Zero(t, reviewCalls, "reviewer must not run on a plan with lint errors")

	// Update fixes the definition and returns to draft; then review and approve.
	fixed := toolTestPlan()
	resp = runPlanTool(t, tool, map[string]any{"action": "update", "plan": fixed})
	require.False(t, resp.IsError, resp.Content)
	resp = runPlanTool(t, tool, map[string]any{"action": "review"})
	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, 1, reviewCalls)

	// A stale digest is rejected by approve and review.
	resp = runPlanTool(t, tool, map[string]any{"action": "approve", "digest": "stale-digest"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "definition digest")

	// Replanning requires a reason and archives the old version.
	revised := fixed
	revised.NonGoals = append(append([]string{}, fixed.NonGoals...), "No auth changes")
	resp = runPlanTool(t, tool, map[string]any{"action": "replan", "plan": revised})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "reason")
	resp = runPlanTool(t, tool, map[string]any{"action": "replan", "plan": revised, "reason": "User narrowed scope", "trigger_id": "T1"})
	require.False(t, resp.IsError, resp.Content)
	meta := planMeta(t, resp)
	require.Equal(t, 2, meta.Version)
	require.Equal(t, "draft", meta.Status)
	require.Contains(t, resp.Content, "diff_text")
	resp = runPlanTool(t, tool, map[string]any{"action": "history"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, `"archived_versions":[1]`)
}

func TestPlanToolSyncTodosAndApply(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { require.NoError(t, db.Release(dir)) })
	conn, err := db.Connect(t.Context(), dir)
	require.NoError(t, err)
	sessions := session.NewService(db.New(conn), conn)
	created, err := sessions.Create(t.Context(), "Plan task ledger")
	require.NoError(t, err)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, created.ID)

	root := t.TempDir()
	tool := NewPlanTool(PlanToolOptions{
		WorkingDir:  root,
		Permissions: &planPermissionStub{mockPermissionService: &mockPermissionService{}, approveGrant: true},
		Sessions:    sessions,
		ApprovalMode: func() string {
			return plancore.ApprovalTurbo
		},
	})
	data, err := json.Marshal(map[string]any{"action": "create", "plan": toolTestPlan()})
	require.NoError(t, err)
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "create", Name: PlanToolName, Input: string(data)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)

	run := func(payload map[string]any) fantasy.ToolResponse {
		raw, err := json.Marshal(payload)
		require.NoError(t, err)
		out, err := tool.Run(ctx, fantasy.ToolCall{ID: "plan", Name: PlanToolName, Input: string(raw)})
		require.NoError(t, err)
		return out
	}
	// Apply is refused before approval.
	resp = run(map[string]any{"action": "apply"})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "approve the plan")

	require.False(t, run(map[string]any{"action": "approve"}).IsError)
	require.False(t, run(map[string]any{"action": "start", "item_id": "I1"}).IsError)
	require.False(t, run(map[string]any{"action": "complete", "item_id": "I1", "evidence": []map[string]any{{"kind": "command", "command": "go test ./internal/server/...", "result": "pass"}}}).IsError)

	// Materialize into the session task ledger.
	resp = run(map[string]any{"action": "sync_todos"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Materialized 2 plan item(s)")
	stored, err := sessions.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Len(t, stored.Todos, 2)
	require.Equal(t, "I1", stored.Todos[0].ID)
	require.Equal(t, session.TodoStatusCompleted, stored.Todos[0].Status)
	require.Equal(t, []string{"I1"}, stored.Todos[1].DependsOn)
	require.Equal(t, session.TodoStatusPending, stored.Todos[1].Status)

	// Apply projects the verification contract the harness reads.
	resp = run(map[string]any{"action": "apply"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, ".atlas/work.json")

	// Status is compact JSON.
	resp = run(map[string]any{"action": "status"})
	require.False(t, resp.IsError, resp.Content)
	var summary plancore.StatusSummary
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &summary))
	require.Equal(t, plancore.StatusActive, summary.Status)
	require.Equal(t, 2, summary.Progress.Total)
	require.Equal(t, 1, summary.Progress.Done)
}
