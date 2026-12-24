package plancore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
	"github.com/stretchr/testify/require"
)

func samplePlan() Plan {
	return Plan{
		ID:      "plan-test",
		Goal:    "Add rate limiting to the login endpoint",
		Success: []string{"Login requests beyond the configured limit receive HTTP 429"},
		NonGoals: []string{
			"Do not change the user model",
		},
		Constraints: []string{"Keep existing API responses compatible"},
		Assumptions: []Assumption{{
			ID: "A1", Text: "Clients tolerate 429 responses", Confidence: "medium",
			ValidateBy: "Read the retry policy in internal/client before implementing",
		}},
		Risks: []Risk{{
			ID: "K1", Text: "Limiter misconfiguration locks out users", Likelihood: "medium", Impact: "high",
			Mitigation: "Bound the configuration and test the first-request allowance",
			Trigger:    "Integration test sees an unexpected 429 on the first request",
		}},
		Decisions: []Decision{{
			ID: "D1", Title: "Limiter placement", Choice: "HTTP middleware",
			Rationale: "Rate limiting applies consistently to every handler", Alternatives: []string{"Per-handler token bucket duplicates state"},
		}},
		Milestones: []Milestone{{
			ID: "M1", Title: "Limiter middleware exists with tests",
			ExitCriteria: []string{"Limiter unit tests and login handler tests pass"},
		}},
		Requirements: []Requirement{{
			ID: "R1", Text: "Requests above the limit receive 429", ItemIDs: []string{"I1", "I2"},
		}},
		Items: []Item{
			{
				ID: "I1", Title: "Implement token bucket limiter", Milestone: "M1", OwnerRole: "backend",
				OwnedPaths: []string{"internal/ratelimit"},
				Acceptance: []string{"Limiter allows the configured burst and rejects excess requests"},
				Verify:     []string{"go test ./internal/ratelimit/..."}, Estimate: "M", Risk: "low",
			},
			{
				ID: "I2", Title: "Wire limiter into login handler", Milestone: "M1", OwnerRole: "backend",
				DependsOn: []string{"I1"}, OwnedPaths: []string{"internal/http/login.go"},
				Acceptance: []string{"Login requests above the limit receive 429"},
				Verify:     []string{"go test ./internal/http/..."},
				Inspect:    []string{"Error response includes Retry-After header"},
				Estimate:   "S", Risk: "low",
			},
		},
		Triggers: []Trigger{{ID: "T1", Kind: TriggerBlocked, Condition: "Any item is blocked", Action: "Replan the blocked item"}},
		Verify:   []string{"go test ./..."},
		Budget:   Budget{MaxItems: 8},
	}
}

func lintCodes(t *testing.T, p *Plan) []string {
	t.Helper()
	errs, _ := SplitProblems(Lint(p))
	var codes []string
	for _, e := range errs {
		codes = append(codes, e.Code)
	}
	return codes
}

func TestCreateLintReviewApproveAndFinish(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plan, err := Create(root, samplePlan(), false)
	require.NoError(t, err)
	require.Equal(t, StatusDraft, plan.Status)
	require.Equal(t, 1, plan.Version)
	require.NotEmpty(t, plan.Digest)
	require.Empty(t, lintCodes(t, plan), "sample plan must pass lint errors:\n%s", FormatProblems(Lint(plan)))

	// Starting before approval is rejected.
	_, err = StartItem(root, "I1")
	require.ErrorContains(t, err, "approve it before starting work")

	// Approval needs a passing review of the exact digest.
	_, err = Approve(root, plan.Digest, "user", ApprovalAlways, "")
	require.ErrorContains(t, err, "passing independent review")

	// A review naming a stale digest is rejected.
	_, err = RecordReview(root, "deadbeef", VerdictPass, nil, "review")
	require.ErrorContains(t, err, "definition digest")

	// Failing review needs findings.
	_, err = RecordReview(root, plan.Digest, VerdictFail, nil, "review")
	require.ErrorContains(t, err, "at least one concrete finding")

	reviewed, err := RecordReview(root, plan.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	require.Equal(t, StatusReviewed, reviewed.Status)

	approved, err := Approve(root, plan.Digest, "user", ApprovalAlways, "looks right")
	require.NoError(t, err)
	require.Equal(t, StatusApproved, approved.Status)
	require.Len(t, approved.Approvals, 1)

	started, err := StartItem(root, "I1")
	require.NoError(t, err)
	require.Equal(t, StatusActive, started.Status)
	// Changing scope of an active plan must go through replan, not update.
	_, err = Update(root, samplePlan())
	require.ErrorContains(t, err, "use replan")
	it, _, _ := started.Item("I1")
	require.Equal(t, ItemInProgress, it.Status)

	// Completing without evidence or with wrong command is rejected.
	_, err = CompleteItem(root, "I1", nil, "")
	require.ErrorContains(t, err, "evidence is required")
	_, err = CompleteItem(root, "I1", []Evidence{{Kind: EvidenceCommand, Command: "go test ./internal/ratelimit/..."}}, "")
	require.ErrorContains(t, err, "result is required")
	_, err = CompleteItem(root, "I1", []Evidence{{Kind: EvidenceCommand, Command: "go test ./other/...", Result: ResultPass}}, "")
	require.ErrorContains(t, err, "not proven yet")
	_, err = CompleteItem(root, "I1", []Evidence{{Kind: EvidenceCommand, Command: "go test ./internal/ratelimit/...", Result: ResultFail, Detail: "boom"}}, "")
	require.ErrorContains(t, err, "failed result")

	done, err := CompleteItem(root, "I1", []Evidence{{
		Kind: EvidenceCommand, Command: "go test ./internal/ratelimit/...", Result: ResultPass, Detail: "ok  internal/ratelimit 0.02s",
	}}, "passing")
	require.NoError(t, err)
	it, _, _ = done.Item("I1")
	require.Equal(t, ItemDone, it.Status)
	require.Len(t, it.Evidence, 1)
	require.True(t, strings.HasPrefix(it.Evidence[0].ID, "E-"))
	require.NotEmpty(t, it.Evidence[0].Hash)

	// Starting a dependent item works once the dependency is done.
	_, err = StartItem(root, "I2")
	require.NoError(t, err)

	// Inspection criterion needs explicit matching evidence.
	_, err = CompleteItem(root, "I2", []Evidence{{
		Kind: EvidenceCommand, Command: "go test ./internal/http/...", Result: ResultPass, Detail: "ok",
	}}, "")
	require.ErrorContains(t, err, "inspection of")

	_, err = CompleteItem(root, "I2", []Evidence{
		{Kind: EvidenceCommand, Command: "go test ./internal/http/...", Result: ResultPass, Detail: "ok  internal/http 0.03s"},
		{Kind: EvidenceInspection, Check: "Error response includes Retry-After header", Result: ResultPass, Detail: "Observed 429 with Retry-After: 60"},
	}, "")
	require.NoError(t, err)

	// Finish requires contract evidence for every plan-level verify command.
	_, err = Finish(root, nil, "")
	require.ErrorContains(t, err, "contract evidence")
	finished, err := Finish(root, []Evidence{{
		Kind: EvidenceCommand, Command: "go test ./...", Result: ResultPass, Detail: "ok all packages",
	}}, "Rate limiting shipped and verified")
	require.NoError(t, err)
	require.Equal(t, StatusDone, finished.Status)
	require.Len(t, finished.ContractProof, 1)
	require.Empty(t, GapLines(root))
	require.Empty(t, PromptBlock(root))
	require.Contains(t, RenderMarkdown(finished), "## Outcome")
}

func TestLintCatchesPlanningDefects(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		mut  func(*Plan)
		code string
	}{
		{"empty goal", func(p *Plan) { p.Goal = "" }, "goal"},
		{"no success", func(p *Plan) { p.Success = nil }, "success"},
		{"no requirements", func(p *Plan) { p.Requirements = nil }, "requirements"},
		{"no milestones", func(p *Plan) { p.Milestones = nil; p.Items[0].Milestone = "" }, "milestones"},
		{"cycle", func(p *Plan) { p.Items[0].DependsOn = []string{"I2"} }, "dep-cycle"},
		{"unknown dep", func(p *Plan) { p.Items[1].DependsOn = []string{"I9"} }, "dep-unknown"},
		{"self dep", func(p *Plan) { p.Items[0].DependsOn = []string{"I1"} }, "dep-self"},
		{"unmapped item", func(p *Plan) {
			p.Items = append(p.Items, Item{ID: "I3", Title: "Extra", Milestone: "M1", Acceptance: []string{"Extra behavior is observed"}, Verify: []string{"go test ./..."}})
		}, "item-unmapped"},
		{"missing acceptance", func(p *Plan) { p.Items[0].Acceptance = nil }, "item-acceptance"},
		{"vague acceptance", func(p *Plan) { p.Items[0].Acceptance = []string{"works"} }, "item-acceptance"},
		{"no verification", func(p *Plan) { p.Items[0].Verify = nil }, "item-verification"},
		{"server command", func(p *Plan) { p.Items[0].Verify = []string{"npm run dev"} }, "item-verify-command"},
		{"destructive no rollback", func(p *Plan) { p.Items[0].Destructive = true }, "destructive-rollback"},
		{"ownership conflict", func(p *Plan) {
			p.Items[0].OwnedPaths = []string{"internal/shared"}
			p.Items[1].DependsOn = nil
			p.Items[1].OwnedPaths = []string{"internal/shared/file.go"}
		}, "ownership-conflict"},
		{"assumption validate", func(p *Plan) { p.Assumptions[0].ValidateBy = "" }, "assumption-validate"},
		{"risk trigger", func(p *Plan) { p.Risks[0].Trigger = "" }, "risk-trigger"},
		{"risk mitigation", func(p *Plan) { p.Risks[0].Mitigation = "" }, "risk-mitigation"},
		{"decision rationale", func(p *Plan) { p.Decisions[0].Rationale = "" }, "decision-rationale"},
		{"requirement unknown item", func(p *Plan) { p.Requirements[0].ItemIDs = []string{"I1", "I9"} }, "requirement-item-unknown"},
		{"duplicate item", func(p *Plan) { p.Items[1].ID = "I1" }, "duplicate-item"},
		{"bad owned path", func(p *Plan) { p.Items[0].OwnedPaths = []string{"../outside"} }, "owned-path"},
		{"budget items", func(p *Plan) { p.Budget.MaxItems = 1 }, "budget-items"},
		{"trigger kind", func(p *Plan) { p.Triggers[0].Kind = "mystery" }, "trigger-kind"},
		{"trigger condition", func(p *Plan) { p.Triggers[0].Condition = "" }, "trigger-condition"},
		{"milestone exit", func(p *Plan) { p.Milestones[0].ExitCriteria = nil }, "milestone-exit"},
		{"bad estimate", func(p *Plan) { p.Items[0].Estimate = "XL" }, "item-estimate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := samplePlan()
			tc.mut(&p)
			require.Contains(t, lintCodes(t, &p), tc.code)
		})
	}
}

func TestWavesCriticalPathAndOwnership(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	codes := lintCodes(t, &p)
	require.Empty(t, codes)

	g := Analyze(&p)
	require.Empty(t, g.Cycle)
	require.Equal(t, []string{"I1", "I2"}, g.Order)
	require.Equal(t, []string{"I1", "I2"}, g.CriticalPath)
	require.Equal(t, [][]string{{"I1"}, {"I2"}}, PlanWaves(&p, 4))
	Normalize(&p)
	require.Equal(t, [][]string{{"I1"}}, NextWaves(&p, 4))
	p.Items[0].Status = ItemDone
	require.Equal(t, [][]string{{"I2"}}, NextWaves(&p, 4))

	// Two independent items with disjoint ownership can share a wave; with
	// overlapping ownership they cannot.
	p2 := samplePlan()
	p2.Items[1].DependsOn = nil
	require.Equal(t, [][]string{{"I1", "I2"}}, PlanWaves(&p2, 4))
	require.Equal(t, [][]string{{"I1"}, {"I2"}}, PlanWaves(&p2, 1))
	p2.Items[1].OwnedPaths = []string{"internal/ratelimit/login.go"}
	require.Equal(t, [][]string{{"I1"}, {"I2"}}, PlanWaves(&p2, 4))
	// Capacity from budget is respected.
	p2.Items[1].OwnedPaths = []string{"internal/http/login.go"}
	p2.Budget.MaxAgents = 1
	require.Equal(t, [][]string{{"I1"}, {"I2"}}, PlanWaves(&p2, 0))
}

func TestReplanPreservesProgressAndRequiresReapproval(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plan, err := Create(root, samplePlan(), false)
	require.NoError(t, err)
	_, err = RecordReview(root, plan.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	_, err = Approve(root, plan.Digest, "auto", ApprovalAuto, "")
	require.NoError(t, err)
	_, err = StartItem(root, "I1")
	require.NoError(t, err)
	_, err = CompleteItem(root, "I1", []Evidence{{Kind: EvidenceCommand, Command: "go test ./internal/ratelimit/...", Result: ResultPass}}, "")
	require.NoError(t, err)

	revised := samplePlan()
	revised.Items[1].Title = "Wire limiter into login handler with config guard"
	revised.Items = append(revised.Items, Item{
		ID: "I3", Title: "Document the limiter settings", Milestone: "M1", OwnerRole: "docs",
		DependsOn: []string{"I1"}, OwnedPaths: []string{"docs/ratelimit.md"},
		Acceptance: []string{"Docs describe configuration keys and defaults"},
		Verify:     []string{"go test ./internal/ratelimit/..."}, Estimate: "S", Risk: "low",
	})
	revised.Requirements[0].ItemIDs = []string{"I1", "I2", "I3"}

	next, diff, err := Replan(root, revised, "Login response needs Retry-After documentation", "T1")
	require.NoError(t, err)
	require.Equal(t, 2, next.Version)
	require.Equal(t, StatusDraft, next.Status)
	require.Empty(t, next.Approvals)
	require.Empty(t, next.Reviews)
	require.Len(t, next.Revisions, 1)
	require.Equal(t, "Login response needs Retry-After documentation", next.Revisions[0].Reason)
	require.NotEqual(t, plan.Digest, next.Digest)

	it1, _, _ := next.Item("I1")
	require.Equal(t, ItemDone, it1.Status)
	require.Len(t, it1.Evidence, 1)
	it2, _, _ := next.Item("I2")
	require.Equal(t, ItemPending, it2.Status, "changed definition must require fresh proof")
	require.Equal(t, []string{"I2"}, diff.ChangedItems)
	require.Equal(t, []string{"I3"}, diff.AddedItems)
	require.Contains(t, diff.Render(), "~I2")
	require.Contains(t, diff.Render(), "+I3")

	// The fired trigger is recorded in the revised plan.
	for _, tr := range next.Triggers {
		if tr.ID == "T1" {
			require.Equal(t, TriggerFired, tr.Status)
		}
	}

	// Old version is archived and loadable.
	versions, err := History(root)
	require.NoError(t, err)
	require.Equal(t, []int{1}, versions)
	old, err := LoadVersion(root, 1)
	require.NoError(t, err)
	require.Equal(t, 1, old.Version)
	require.Equal(t, StatusActive, old.Status)

	// A new version cannot start or finish without review and approval again.
	_, err = StartItem(root, "I2")
	require.ErrorContains(t, err, "approve it before starting work")
}

func TestUpdateDraftInvalidatesReviewOnDefinitionChange(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plan, err := Create(root, samplePlan(), false)
	require.NoError(t, err)
	_, err = RecordReview(root, plan.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)

	revised := samplePlan()
	revised.NonGoals = append(revised.NonGoals, "Do not add a database dependency")
	updated, err := Update(root, revised)
	require.NoError(t, err)
	require.Equal(t, StatusDraft, updated.Status)
	require.NotEqual(t, plan.Digest, updated.Digest)

	// Editing without changing the definition keeps reviewed status.
	revised2 := samplePlan()
	revised2.Goal = updated.Goal
	renudge, err := Update(root, revised2)
	require.NoError(t, err)
	require.Equal(t, StatusDraft, renudge.Status)
	_, err = RecordReview(root, renudge.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	same, err := Update(root, revised2)
	require.NoError(t, err)
	require.Equal(t, StatusReviewed, same.Status)
}

func TestTriggersBlockProgressUntilResolved(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	p := samplePlan()
	p.Triggers = append(p.Triggers, Trigger{ID: "T2", Kind: TriggerAssumptionRefuted, Condition: "A1 is refuted"})
	plan, err := Create(root, p, false)
	require.NoError(t, err)
	_, err = RecordReview(root, plan.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	_, err = Approve(root, plan.Digest, "user", ApprovalAlways, "")
	require.NoError(t, err)
	_, err = StartItem(root, "I1")
	require.NoError(t, err)
	blocked, err := BlockItem(root, "I1", "Upstream package does not expose the bucket API")
	require.NoError(t, err)
	it, _, _ := blocked.Item("I1")
	require.Equal(t, ItemBlocked, it.Status)
	require.Contains(t, it.BlockedBy, "Upstream package")

	firing := FiringTriggers(blocked)
	require.NotEmpty(t, firing)
	require.Contains(t, PromptBlock(root), "FIRING TRIGGER")
	require.NotEmpty(t, GapLines(root))

	// A firing trigger from a refuted assumption is reported too.
	state, err := SetAssumption(root, "A1", AssumeRefuted, "Client retry policy treats 429 as fatal")
	require.NoError(t, err)
	var kinds []string
	for _, f := range FiringTriggers(state) {
		kinds = append(kinds, f.Trigger.Kind)
	}
	require.Contains(t, kinds, TriggerBlocked)
	require.Contains(t, kinds, TriggerAssumptionRefuted)

	// Dismissing one trigger leaves the other firing.
	dismissed, err := DismissTrigger(root, "T1", "Handled directly in replan")
	require.NoError(t, err)
	_, err = DismissTrigger(root, "T1", "again")
	require.ErrorContains(t, err, "not armed")
	for _, f := range FiringTriggers(dismissed) {
		require.NotEqual(t, "T1", f.Trigger.ID)
	}
	_, err = DismissTrigger(root, "T2", "Fixed by new design")
	require.NoError(t, err)
	final, err := Load(root)
	require.NoError(t, err)
	require.Empty(t, FiringTriggers(final))
}

func TestQualitativeTriggersMustBeResolvedBeforeFinish(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	p := samplePlan()
	p.Triggers = []Trigger{
		{ID: "T1", Kind: TriggerScopeChange, Condition: "User asks for changes outside the limiter scope"},
		{ID: "T2", Kind: TriggerRisk, Condition: "Login flow sees unexpected 429 responses"},
	}
	plan, err := Create(root, p, false)
	require.NoError(t, err)
	_, err = RecordReview(root, plan.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	_, err = Approve(root, plan.Digest, "user", ApprovalAlways, "")
	require.NoError(t, err)

	// Qualitative triggers never fire on their own; they are surfaced to the
	// agent as armed watch conditions instead of being silently ignored.
	require.Empty(t, FiringTriggers(plan))
	require.Len(t, ArmedQualitativeTriggers(plan), 2)
	block := PromptBlock(root)
	require.Contains(t, block, "Armed watch triggers")
	require.Contains(t, block, "T1 (scope_change)")
	require.Contains(t, block, "T2 (risk)")

	_, err = StartItem(root, "I1")
	require.NoError(t, err)
	_, err = CompleteItem(root, "I1", []Evidence{{
		Kind: EvidenceCommand, Command: "go test ./internal/ratelimit/...", Result: ResultPass, Detail: "ok internal/ratelimit 0.02s",
	}}, "")
	require.NoError(t, err)
	_, err = StartItem(root, "I2")
	require.NoError(t, err)
	_, err = CompleteItem(root, "I2", []Evidence{
		{Kind: EvidenceCommand, Command: "go test ./internal/http/...", Result: ResultPass, Detail: "ok internal/http 0.03s"},
		{Kind: EvidenceInspection, Check: "Error response includes Retry-After header", Result: ResultPass, Detail: "Observed 429 with Retry-After: 60"},
	}, "")
	require.NoError(t, err)

	joinedGaps := strings.Join(GapLines(root), "\n")
	require.Contains(t, joinedGaps, "T1 (scope_change) is armed and unresolved")
	require.Contains(t, joinedGaps, "T2 (risk) is armed and unresolved")

	contract := []Evidence{{Kind: EvidenceCommand, Command: "go test ./...", Result: ResultPass, Detail: "ok all packages"}}
	_, err = Finish(root, contract, "")
	require.ErrorContains(t, err, "T1 (scope_change), T2 (risk)")

	// Resolving one watch trigger is not enough; each needs a replan or a
	// reasoned dismissal.
	_, err = DismissTrigger(root, "T1", "User confirmed no scope change")
	require.NoError(t, err)
	_, err = Finish(root, contract, "")
	require.ErrorContains(t, err, "T2 (risk)")
	_, err = DismissTrigger(root, "T2", "No unexpected 429 was observed in the login tests")
	require.NoError(t, err)
	require.Empty(t, ArmedQualitativeTriggers(mustLoadPlan(t, root)))
	finished, err := Finish(root, contract, "")
	require.NoError(t, err)
	require.Equal(t, StatusDone, finished.Status)
	require.Empty(t, GapLines(root))
}

func mustLoadPlan(t *testing.T, root string) *Plan {
	t.Helper()
	plan, err := Load(root)
	require.NoError(t, err)
	require.NotNil(t, plan)
	return plan
}

func TestStorePersistenceAndErrors(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plan, err := Create(root, samplePlan(), false)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(root, Dir, PlanFile))
	require.NoError(t, err)
	require.Contains(t, string(data), `"goal"`)
	md, err := os.ReadFile(filepath.Join(root, Dir, MarkdownFile))
	require.NoError(t, err)
	require.Contains(t, string(md), "# Plan plan-test v1")
	require.Contains(t, string(md), "## Requirements")

	loaded, err := Load(root)
	require.NoError(t, err)
	require.Equal(t, plan.Digest, loaded.Digest)
	require.Equal(t, plan.Digest, loaded.DefinitionDigest())

	// A second create is rejected until replace is requested.
	other := samplePlan()
	other.ID = "plan-other"
	_, err = Create(root, other, false)
	require.ErrorContains(t, err, "already exists")
	replaced, err := Create(root, other, true)
	require.NoError(t, err)
	require.Equal(t, "plan-other", replaced.ID)
	require.Equal(t, 1, replaced.Version)

	// Malformed JSON is an error rather than a silent empty plan.
	require.NoError(t, os.WriteFile(filepath.Join(root, Dir, PlanFile), []byte("{not json"), 0o644))
	_, err = Load(root)
	require.ErrorContains(t, err, "not valid JSON")
	require.Contains(t, PromptBlock(root), "unreadable")
	require.NotEmpty(t, GapLines(root))

	// Missing plan is nil, not an error.
	empty := t.TempDir()
	missing, err := Load(empty)
	require.NoError(t, err)
	require.Nil(t, missing)
	require.Empty(t, PromptBlock(empty))
	require.Empty(t, GapLines(empty))
}

func TestPromptBlockAndGapsTrackLifecycle(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plan, err := Create(root, samplePlan(), false)
	require.NoError(t, err)
	block := PromptBlock(root)
	require.Contains(t, block, `status="draft"`)
	require.Contains(t, block, "Goal: Add rate limiting")
	require.Contains(t, block, "I1")
	gaps := GapLines(root)
	require.NotEmpty(t, gaps)
	require.Contains(t, gaps[0], "not approved")

	_, err = RecordReview(root, plan.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	_, err = Approve(root, plan.Digest, "auto", ApprovalAuto, "")
	require.NoError(t, err)
	block = PromptBlock(root)
	require.Contains(t, block, "Continue with plan next/start")
	require.Contains(t, block, "Ready now: I1")
	gaps = GapLines(root)
	require.NotEmpty(t, gaps)
	require.Contains(t, gaps[0], "open item")

	_, err = Abandon(root, "Superseded by a different task")
	require.NoError(t, err)
	closed, err := Load(root)
	require.NoError(t, err)
	require.Equal(t, StatusAbandoned, closed.Status)
	require.Empty(t, PromptBlock(root))
	require.Empty(t, GapLines(root))
}

func TestAutoProceedPolicy(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	ok, reason := AutoProceed(&p)
	require.True(t, ok, reason)

	p.Items[0].Destructive = true
	p.Items[0].Rollback = "Restore the previous file from git"
	ok, reason = AutoProceed(&p)
	require.False(t, ok)
	require.Contains(t, reason, "destructive")

	p = samplePlan()
	p.Items[1].Risk = LevelHigh
	ok, reason = AutoProceed(&p)
	require.False(t, ok)
	require.Contains(t, reason, "high risk")

	p = samplePlan()
	p.Items[0].OwnedPaths = []string{"go.mod"}
	ok, reason = AutoProceed(&p)
	require.False(t, ok)
	require.Contains(t, reason, "dependency")

	p = samplePlan()
	p.Items[0].Acceptance = nil
	ok, reason = AutoProceed(&p)
	require.False(t, ok)
	require.Contains(t, reason, "lint error")
}

func TestBridgeWorkplanAndTodos(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plan, err := Create(root, samplePlan(), false)
	require.NoError(t, err)
	_, err = RecordReview(root, plan.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	_, err = Approve(root, plan.Digest, "user", ApprovalAlways, "")
	require.NoError(t, err)
	_, err = StartItem(root, "I1")
	require.NoError(t, err)
	_, err = CompleteItem(root, "I1", []Evidence{{Kind: EvidenceCommand, Command: "go test ./internal/ratelimit/...", Result: ResultPass, Detail: "ok"}}, "")
	require.NoError(t, err)
	_, err = StartItem(root, "I2")
	require.NoError(t, err)
	updated, err := Load(root)
	require.NoError(t, err)

	todos, err := TodosFromPlan(updated)
	require.NoError(t, err)
	require.Len(t, todos, 2)
	require.Equal(t, "I1", todos[0].ID)
	require.Equal(t, "completed", string(todos[0].Status))
	require.Equal(t, "passed", todos[0].Verification)
	require.NotEmpty(t, todos[0].Evidence)
	require.Equal(t, "in_progress", string(todos[1].Status))
	require.Equal(t, []string{"I1"}, todos[1].DependsOn)

	require.NoError(t, ApplyWorkplan(root, updated))
	contract, _, err := workplan.Load(root)
	require.NoError(t, err)
	require.NotNil(t, contract)
	require.Equal(t, updated.Goal, contract.Goal)
	require.Len(t, contract.Verify, 1)
	require.Len(t, contract.Features, 2)
	require.True(t, contract.Features[0].Done)
	require.False(t, contract.Features[1].Done)
	require.Equal(t, "go test ./internal/http/...", contract.Features[1].Verify)
	require.Contains(t, workplan.PromptBlock(root), "Features: 1 of 2 done")
	// The plan-projected contract must be loadable by the harness parser.
	require.Empty(t, contract.CheckProblems())
}

func TestVerifyCommandProblemIsLintError(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	p := samplePlan()
	p.Verify = []string{"npm run dev"}
	_, err := Create(root, p, false)
	require.NoError(t, err)
	loaded, err := Load(root)
	require.NoError(t, err)
	// A server command is a lint error; Finish/Apply must not let it slip
	// through as a passing contract check.
	require.Contains(t, lintCodes(t, loaded), "verify-command")
}

func TestDiffReportsEveryDefinitionBucket(t *testing.T) {
	t.Parallel()
	old := samplePlan()
	new := samplePlan()
	new.Goal = "Harden login endpoint with rate limiting"
	new.Milestones[0].Title = "Limiter middleware and handler wiring tested"
	new.Requirements[0].Text = "Requests above the limit receive 429 with Retry-After"
	new.Risks[0].Mitigation = "Bound configuration and verify first request"
	new.Assumptions[0].ValidateBy = "Read the retry policy and run a client retry test"
	new.Decisions[0].Choice = "In-process middleware"
	new.Verify = []string{"go test ./...", "go vet ./..."}
	new.Budget.MaxItems = 6
	new.Triggers[0].Condition = "Any item is blocked for one turn"
	new.Items[0].OwnedPaths = []string{"internal/ratelimit", "internal/config"}
	diff := ComputeDiff(&old, &new)
	require.True(t, diff.DigestChanged)
	require.True(t, diff.GoalChanged)
	require.Equal(t, []string{"I1"}, diff.ChangedItems)
	require.Equal(t, []string{"M1"}, diff.ChangedMiles)
	require.Equal(t, []string{"R1"}, diff.ChangedReqs)
	require.Equal(t, []string{"K1"}, diff.ChangedRisks)
	require.Equal(t, []string{"A1"}, diff.ChangedAssum)
	require.Equal(t, []string{"D1"}, diff.ChangedDecs)
	require.True(t, diff.VerifyChanged)
	require.True(t, diff.TriggersDiff)
	require.True(t, diff.BudgetChanged)
	rendered := diff.Render()
	for _, want := range []string{"goal changed", "~I1", "~M1", "~R1", "~K1", "~A1", "~D1", "contract verify", "triggers", "budget"} {
		require.Contains(t, rendered, want)
	}
}
