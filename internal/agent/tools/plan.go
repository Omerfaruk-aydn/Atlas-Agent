package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
)

// PlanToolName is the agent tool for the durable planning core.
const PlanToolName = "plan"

//go:embed plan.md
var planDescription string

var planActions = []string{
	"create", "show", "update", "lint", "review", "approve", "next", "start",
	"complete", "block", "skip", "assumption", "finish", "replan", "status",
	"dismiss_trigger", "history", "diff", "apply", "sync_todos", "abandon",
}

var planReadOnlyActions = []string{"show", "lint", "next", "status", "history", "diff"}

// PlanParams is the input for the plan tool.
type PlanParams struct {
	Action    string              `json:"action" description:"create, show, update, lint, review, approve, next, start, complete, block, skip, assumption, finish, replan, status, dismiss_trigger, history, diff, apply, sync_todos or abandon."`
	Plan      *plancore.Plan      `json:"plan,omitempty" description:"Full plan document for create, update or replan. On create, id/version/status/digest are assigned; on replan this is the revised complete plan."`
	ItemID    string              `json:"item_id,omitempty" description:"Item ID for start, complete, block and skip; assumption ID for assumption."`
	Reason    string              `json:"reason,omitempty" description:"Reason for replan, block, skip, abandon or dismiss_trigger; observed evidence for assumption."`
	Note      string              `json:"note,omitempty" description:"Optional closing note for complete/finish; confirmed or refuted status for assumption."`
	TriggerID string              `json:"trigger_id,omitempty" description:"Trigger ID fired by replan or dismissed by dismiss_trigger."`
	Digest    string              `json:"digest,omitempty" description:"Optional expected definition digest; approve and review reject a stale digest."`
	Context   string              `json:"context,omitempty" description:"review: original user request or task context the independent reviewer needs."`
	Evidence  []plancore.Evidence `json:"evidence,omitempty" description:"complete/finish: observed proof entries (kind, check, command, result, detail)."`
	Replace   bool                `json:"replace,omitempty" description:"create: archive an existing plan and start a new one."`
	Version   int                 `json:"version,omitempty" description:"diff: archived version to compare with the current plan; 0 uses the previous version."`
}

// PlanReviewRequest is what the independent reviewer receives.
type PlanReviewRequest struct {
	Plan     *plancore.Plan
	Markdown string
	Problems []plancore.Problem
	Digest   string
	Context  string
}

// PlanReviewResult is the reviewer's verdict.
type PlanReviewResult struct {
	Verdict  string
	Findings []string
	Reviewer string
}

// PlanToolOptions wires the plan tool into the coordinator.
type PlanToolOptions struct {
	WorkingDir   string
	Permissions  permission.Service
	Sessions     session.Service
	ApprovalMode func() string
	Review       func(ctx context.Context, req PlanReviewRequest) (PlanReviewResult, error)
	// ReadOnly limits a sub-agent to plan read actions. The parent agent owns
	// the durable plan; workers report evidence instead of mutating it.
	ReadOnly bool
}

// PlanResponseMetadata summarizes the mutated plan for UI and harness metrics.
type PlanResponseMetadata struct {
	Action  string `json:"action"`
	PlanID  string `json:"plan_id,omitempty"`
	Version int    `json:"version,omitempty"`
	Status  string `json:"status,omitempty"`
	Digest  string `json:"digest,omitempty"`
}

// NewPlanTool builds the plan tool.
func NewPlanTool(opts PlanToolOptions) fantasy.AgentTool {
	root := opts.WorkingDir
	return fantasy.NewAgentTool(PlanToolName, planDescription, func(ctx context.Context, p PlanParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			return fantasy.NewTextErrorResponse("action is required: " + strings.Join(planActions, ", ")), nil
		}
		if !planActionAllowed(action) {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q; use one of: %s", p.Action, strings.Join(planActions, ", "))), nil
		}
		if planReadOnlyAction(action) {
			return runPlanReadAction(root, action, p)
		}
		if opts.ReadOnly {
			return fantasy.NewTextErrorResponse("sub-agents cannot modify the project plan; report the evidence or needed change to the parent agent"), nil
		}
		if action == "approve" {
			return runPlanApprove(ctx, opts, call, p)
		}
		if opts.Permissions != nil {
			ok, err := opts.Permissions.Request(ctx, permission.CreatePermissionRequest{
				SessionID:   GetSessionFromContext(ctx),
				Path:        root,
				ToolCallID:  call.ID,
				ToolName:    PlanToolName,
				Action:      action,
				Description: fmt.Sprintf("Plan action %q", action),
				Params:      p,
			})
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			if !ok {
				return NewPermissionDeniedResponse(opts.Permissions), nil
			}
		}
		return runPlanMutation(ctx, opts, action, p)
	})
}

func planActionAllowed(action string) bool {
	for _, a := range planActions {
		if a == action {
			return true
		}
	}
	return false
}

func planReadOnlyAction(action string) bool {
	for _, a := range planReadOnlyActions {
		if a == action {
			return true
		}
	}
	return false
}

func planJSON(v any) (fantasy.ToolResponse, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	return fantasy.NewTextResponse(string(data)), nil
}

func planMutationResponse(action string, plan *plancore.Plan, payload map[string]any) (fantasy.ToolResponse, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["action"] = action
	if plan != nil {
		payload["summary"] = plancore.Summary(plan)
		payload["problems"] = plancore.Lint(plan)
	}
	resp, err := planJSON(payload)
	if err != nil {
		return resp, err
	}
	meta := PlanResponseMetadata{Action: action}
	if plan != nil {
		meta.PlanID, meta.Version, meta.Status, meta.Digest = plan.ID, plan.Version, string(plan.Status), plan.Digest
	}
	return fantasy.WithResponseMetadata(resp, meta), nil
}

func runPlanReadAction(root, action string, p PlanParams) (fantasy.ToolResponse, error) {
	plan, err := plancore.Load(root)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if plan == nil {
		return fantasy.NewTextResponse("No plan exists for this project. Create one with action=create, or continue without one for a one-step task."), nil
	}
	switch action {
	case "show":
		return planJSON(map[string]any{
			"summary":  plancore.Summary(plan),
			"problems": plancore.Lint(plan),
			"markdown": plancore.RenderMarkdown(plan),
		})
	case "lint":
		problems := plancore.Lint(plan)
		errs, warns := plancore.SplitProblems(problems)
		message := fmt.Sprintf("Plan lint: %d error(s), %d warning(s).", len(errs), len(warns))
		if len(errs) == 0 {
			message += " No blocking errors."
		}
		return planJSON(map[string]any{
			"message": message, "errors": len(errs), "warnings": len(warns),
			"problems": problems, "summary": plancore.Summary(plan),
		})
	case "next":
		waves := plancore.NextWaves(plan, 0)
		var waveItems [][]plancore.Item
		for _, wave := range waves {
			var items []plancore.Item
			for _, id := range wave {
				if it, _, err := plan.Item(id); err == nil {
					items = append(items, it)
				}
			}
			if len(items) > 0 {
				waveItems = append(waveItems, items)
			}
		}
		var inProgress, blocked []plancore.Item
		for _, it := range plan.Items {
			switch it.Status {
			case plancore.ItemInProgress:
				inProgress = append(inProgress, it)
			case plancore.ItemBlocked:
				blocked = append(blocked, it)
			}
		}
		message := "Ready work ordered by dependency and non-conflicting ownership."
		switch plan.Status {
		case plancore.StatusDraft:
			message = "Plan is a draft: fix lint errors, run review, then approve before starting work."
		case plancore.StatusReviewed:
			message = "Plan is reviewed but not approved: call approve before starting work."
		case plancore.StatusDone, plancore.StatusAbandoned:
			message = "Plan is closed; there is no ready work."
		default:
			if len(waveItems) == 0 && len(inProgress) == 0 && len(blocked) == 0 {
				message = "No pending items remain. Call finish with contract evidence to close the plan."
			}
		}
		return planJSON(map[string]any{
			"message": message, "status": plancore.Summary(plan),
			"ready_waves": waveItems, "in_progress": inProgress, "blocked": blocked,
		})
	case "status":
		return planJSON(plancore.Summary(plan))
	case "history":
		versions, err := plancore.History(root)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return planJSON(map[string]any{"current_version": plan.Version, "archived_versions": versions})
	case "diff":
		base := p.Version
		if base == 0 {
			base = plan.Version - 1
		}
		if base < 1 {
			return fantasy.NewTextErrorResponse("no earlier plan version to diff against"), nil
		}
		old, err := plancore.LoadVersion(root, base)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		diff := plancore.ComputeDiff(old, plan)
		return planJSON(map[string]any{"from_version": old.Version, "to_version": plan.Version, "diff": diff, "text": diff.Render()})
	}
	return fantasy.NewTextErrorResponse("unknown read action"), nil
}

func runPlanMutation(ctx context.Context, opts PlanToolOptions, action string, p PlanParams) (fantasy.ToolResponse, error) {
	root := opts.WorkingDir
	fail := func(err error) (fantasy.ToolResponse, error) { return fantasy.NewTextErrorResponse(err.Error()), nil }
	switch action {
	case "create":
		if p.Plan == nil {
			return fantasy.NewTextErrorResponse("create requires the plan document"), nil
		}
		plan, err := plancore.Create(root, *p.Plan, p.Replace)
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{
			"message": "Plan created as a draft. Fix every lint error, run review, address findings, then approve.",
		})
	case "update":
		if p.Plan == nil {
			return fantasy.NewTextErrorResponse("update requires the revised full plan document"), nil
		}
		plan, err := plancore.Update(root, *p.Plan)
		if err != nil {
			return fail(err)
		}
		message := "Plan updated."
		if plan.Status == plancore.StatusDraft {
			message += " The definition changed: review and approval are required again."
		}
		return planMutationResponse(action, plan, map[string]any{"message": message})
	case "review":
		return runPlanReview(ctx, opts, p)
	case "start":
		plan, err := plancore.StartItem(root, strings.TrimSpace(p.ItemID))
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{
			"message": fmt.Sprintf("Item %s is in progress. Do the work, run its verification, then record passing evidence with complete.", p.ItemID),
		})
	case "complete":
		plan, err := plancore.CompleteItem(root, strings.TrimSpace(p.ItemID), p.Evidence, p.Note)
		if err != nil {
			return fail(err)
		}
		ready := plancore.ReadyItems(plan)
		message := fmt.Sprintf("Item %s is done and its evidence is recorded.", p.ItemID)
		if len(ready) > 0 {
			ids := make([]string, 0, len(ready))
			for _, it := range ready {
				ids = append(ids, it.ID)
			}
			message += " Ready next: " + strings.Join(ids, ", ") + "."
		} else if pr := plancore.ProgressOf(plan); pr.Open == 0 {
			message += " All items are closed; call finish with contract evidence."
		}
		return planMutationResponse(action, plan, map[string]any{"message": message})
	case "block":
		plan, err := plancore.BlockItem(root, strings.TrimSpace(p.ItemID), p.Reason)
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{
			"message": "Item is blocked. If a trigger now fires, replan with the reason and a revised plan; do not work around the approved scope.",
		})
	case "skip":
		plan, err := plancore.SkipItem(root, strings.TrimSpace(p.ItemID), p.Reason)
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{"message": "Item skipped with its reason recorded."})
	case "assumption":
		plan, err := plancore.SetAssumption(root, strings.TrimSpace(p.ItemID), p.Note, p.Reason)
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{"message": "Assumption status recorded."})
	case "finish":
		plan, err := plancore.Finish(root, p.Evidence, p.Note)
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{
			"message": "Plan finished: every item and contract check is proven. Report the outcome with the recorded evidence.",
		})
	case "replan":
		if p.Plan == nil {
			return fantasy.NewTextErrorResponse("replan requires the revised full plan document"), nil
		}
		plan, diff, err := plancore.Replan(root, *p.Plan, p.Reason, p.TriggerID)
		if err != nil {
			return fail(err)
		}
		message := "Plan replanned as a new draft version. Progress survived only for unchanged items. Run lint, review and approve again."
		return planMutationResponse(action, plan, map[string]any{
			"message": message, "diff": diff, "diff_text": diff.Render(),
		})
	case "dismiss_trigger":
		plan, err := plancore.DismissTrigger(root, strings.TrimSpace(p.TriggerID), p.Reason)
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{"message": "Trigger dismissed with its reason recorded."})
	case "apply":
		plan, err := plancore.Load(root)
		if err != nil {
			return fail(err)
		}
		if plan == nil {
			return fantasy.NewTextErrorResponse("there is no plan to apply"), nil
		}
		if errs, _ := plancore.SplitProblems(plancore.Lint(plan)); len(errs) > 0 {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("plan has %d lint error(s); fix them before applying its verification contract:\n%s", len(errs), plancore.FormatProblems(errs))), nil
		}
		if plan.Status == plancore.StatusDraft || plan.Status == plancore.StatusReviewed {
			return fantasy.NewTextErrorResponse("approve the plan before applying its verification contract"), nil
		}
		if err := plancore.ApplyWorkplan(root, plan); err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{
			"message": "Applied to .atlas/work.json; the harness verification contract now enforces the plan's checks at turn end.",
		})
	case "sync_todos":
		plan, err := plancore.Load(root)
		if err != nil {
			return fail(err)
		}
		if plan == nil {
			return fantasy.NewTextErrorResponse("there is no plan to materialize"), nil
		}
		if opts.Sessions == nil {
			return fantasy.NewTextErrorResponse("session task ledger is unavailable"), nil
		}
		sessionID := GetSessionFromContext(ctx)
		if sessionID == "" {
			return fantasy.NewTextErrorResponse("session ID is required to materialize tasks"), nil
		}
		todos, err := plancore.TodosFromPlan(plan)
		if err != nil {
			return fail(err)
		}
		currentSession, err := opts.Sessions.Get(ctx, sessionID)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		currentSession.Todos = todos
		if _, err := opts.Sessions.Save(ctx, currentSession); err != nil {
			if errors.Is(err, session.ErrTodosRejected) {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Task list update rejected: %s", err)), nil
			}
			return fantasy.ToolResponse{}, err
		}
		return planMutationResponse(action, plan, map[string]any{
			"message": fmt.Sprintf("Materialized %d plan item(s) into the session task ledger.", len(todos)),
		})
	case "abandon":
		plan, err := plancore.Abandon(root, p.Reason)
		if err != nil {
			return fail(err)
		}
		return planMutationResponse(action, plan, map[string]any{"message": "Plan abandoned; its reason is recorded."})
	}
	return fantasy.NewTextErrorResponse("unknown plan action"), nil
}

func runPlanReview(ctx context.Context, opts PlanToolOptions, p PlanParams) (fantasy.ToolResponse, error) {
	root := opts.WorkingDir
	plan, err := plancore.Load(root)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if plan == nil {
		return fantasy.NewTextErrorResponse("there is no plan to review"), nil
	}
	if p.Digest != "" && p.Digest != plan.Digest {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("review names digest %s but the current definition digest is %s; reload the plan and review the current version", plancore.ShortDigest(p.Digest), plancore.ShortDigest(plan.Digest))), nil
	}
	errs, _ := plancore.SplitProblems(plancore.Lint(plan))
	if len(errs) > 0 {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("fix the %d lint error(s) before requesting an independent review:\n%s", len(errs), plancore.FormatProblems(errs))), nil
	}
	if opts.Review == nil {
		return fantasy.NewTextErrorResponse("no independent plan reviewer is configured; resolve lint errors and ask the user to approve the plan"), nil
	}
	req := PlanReviewRequest{
		Plan: plan, Markdown: plancore.RenderMarkdown(plan), Problems: plancore.Lint(plan),
		Digest: plan.Digest, Context: strings.TrimSpace(p.Context),
	}
	result, err := opts.Review(ctx, req)
	if err != nil {
		return fantasy.NewTextErrorResponse("independent plan review failed to run: " + err.Error()), nil
	}
	verdict := strings.ToLower(strings.TrimSpace(result.Verdict))
	if verdict != plancore.VerdictPass && verdict != plancore.VerdictFail {
		return fantasy.NewTextErrorResponse("independent plan reviewer returned an unreadable verdict; expected VERDICT: PASS or VERDICT: FAIL with findings"), nil
	}
	reviewer := strings.TrimSpace(result.Reviewer)
	if reviewer == "" {
		reviewer = "independent reviewer"
	}
	updated, err := plancore.RecordReview(root, plan.Digest, verdict, result.Findings, reviewer)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	message := "Independent review passed. Call approve to bind approval to this definition digest."
	if verdict == plancore.VerdictFail {
		message = "Independent review failed. Address every finding with update, re-run lint and review, then approve."
	}
	return planMutationResponse("review", updated, map[string]any{
		"message": message, "verdict": verdict, "findings": result.Findings, "reviewer": reviewer,
	})
}

func runPlanApprove(ctx context.Context, opts PlanToolOptions, call fantasy.ToolCall, p PlanParams) (fantasy.ToolResponse, error) {
	root := opts.WorkingDir
	plan, err := plancore.Load(root)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if plan == nil {
		return fantasy.NewTextErrorResponse("there is no plan to approve"), nil
	}
	if p.Digest != "" && p.Digest != plan.Digest {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("approval names digest %s but the current definition digest is %s; reload the plan and approve the current version", plancore.ShortDigest(p.Digest), plancore.ShortDigest(plan.Digest))), nil
	}
	mode := plancore.ApprovalAlways
	if opts.ApprovalMode != nil {
		switch strings.ToLower(strings.TrimSpace(opts.ApprovalMode())) {
		case plancore.ApprovalAuto:
			mode = plancore.ApprovalAuto
		case plancore.ApprovalTurbo:
			mode = plancore.ApprovalTurbo
		}
	}
	// Reject everything that would make approval invalid before asking the
	// user, so a prompt never appears for a plan that cannot be approved.
	if errs, _ := plancore.SplitProblems(plancore.Lint(plan)); len(errs) > 0 {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("the plan has %d lint error(s) and cannot be approved:\n%s", len(errs), plancore.FormatProblems(errs))), nil
	}
	if mode != plancore.ApprovalTurbo {
		if review, ok := plan.LatestReview(plan.Digest); !ok || review.Verdict != plancore.VerdictPass {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("plan version %d needs a passing independent review of digest %s before approval; call review first", plan.Version, plancore.ShortDigest(plan.Digest))), nil
		}
	}
	if plan.Status == plancore.StatusApproved || plan.Status == plancore.StatusActive {
		if _, ok := plan.Approved(plan.Digest); ok {
			return planMutationResponse("approve", plan, map[string]any{
				"message": fmt.Sprintf("Plan v%d is already approved for digest %s.", plan.Version, plancore.ShortDigest(plan.Digest)),
			})
		}
	}
	by := "user"
	needPrompt := true
	switch mode {
	case plancore.ApprovalTurbo:
		by = "auto"
		needPrompt = false
	case plancore.ApprovalAuto:
		if ok, _ := plancore.AutoProceed(plan); ok {
			by = "auto"
			needPrompt = false
		}
	}
	if needPrompt && opts.Permissions != nil {
		granted, err := opts.Permissions.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   GetSessionFromContext(ctx),
			Path:        root,
			ToolCallID:  call.ID,
			ToolName:    PlanToolName,
			Action:      "approve",
			Description: planApprovalDescription(plan),
			Params:      p,
		})
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if !granted {
			if feedback := permission.TakeDenyFeedback(call.ID); feedback != "" {
				return fantasy.NewTextResponse("The user requested changes before approving the plan. Revise the plan with update, re-run lint and review, then call approve again. Their comment:\n" + feedback), nil
			}
			return fantasy.NewTextResponse("The user did not approve the plan. Stay on the plan: revise it or discuss it, and do not start work until it is approved."), nil
		}
	}
	approved, err := plancore.Approve(root, plan.Digest, by, mode, p.Note)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	message := fmt.Sprintf("Plan v%d approved (by %s, mode %s). Start ready items with next/start; prove each with passing evidence; finish only when all required checks pass.", approved.Version, by, mode)
	return planMutationResponse("approve", approved, map[string]any{"message": message, "approved_by": by, "mode": mode})
}

func planApprovalDescription(plan *plancore.Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Approve plan %s v%d (%d items, digest %s)\n\n", plan.ID, plan.Version, len(plan.Items), plancore.ShortDigest(plan.Digest))
	b.WriteString("Goal: " + plan.Goal + "\n\n")
	md := plancore.RenderMarkdown(plan)
	const limit = 12000
	if len(md) > limit {
		md = md[:limit] + "\n… (truncated)"
	}
	b.WriteString(md)
	return b.String()
}
