package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
)

// SpecToolName is the agent tool for durable living specifications.
const SpecToolName = "spec"

//go:embed spec.md
var specDescription string

var specActions = []string{
	"list", "show", "lint", "trace", "drift", "history", "seed_plan",
	"create", "update", "revise", "review", "approve", "implement",
	"verify", "supersede", "deprecate",
}

var specReadOnlyActions = []string{"list", "show", "lint", "trace", "drift", "history", "seed_plan"}

// SpecParams is the input for the spec tool.
type SpecParams struct {
	Action   string              `json:"action" description:"list, show, lint, trace, drift, history, seed_plan, create, update, revise, review, approve, implement, verify, supersede or deprecate."`
	SpecID   string              `json:"spec_id,omitempty" description:"Specification ID; optional on create (derived from title when empty)."`
	Spec     *speccore.Spec      `json:"spec,omitempty" description:"Full specification document for create, update or revise."`
	Digest   string              `json:"digest,omitempty" description:"Optional expected definition digest; review and approve reject a stale digest."`
	Reason   string              `json:"reason,omitempty" description:"Reason for revise, supersede or deprecate; observed evidence for verify."`
	Note     string              `json:"note,omitempty" description:"Optional closing note for approve or verify."`
	Context  string              `json:"context,omitempty" description:"review: original user request or context the independent reviewer needs."`
	ByID     string              `json:"by_id,omitempty" description:"supersede: ID of the replacement specification."`
	Evidence []speccore.Evidence `json:"evidence,omitempty" description:"verify: passing proof for every requirement check and contract verify command."`
	Replace  bool                `json:"replace,omitempty" description:"create: archive an existing specification with the same ID and start fresh."`
	Version  int                 `json:"version,omitempty" description:"history: archived version to load; 0 lists versions only."`
}

// SpecReviewRequest is what the independent specification reviewer receives.
type SpecReviewRequest struct {
	Spec     *speccore.Spec
	Markdown string
	Problems []speccore.Problem
	Digest   string
	Context  string
}

// SpecReviewResult is the reviewer's verdict.
type SpecReviewResult struct {
	Verdict  string
	Findings []string
	Reviewer string
}

// SpecToolOptions wires the spec tool into the coordinator.
type SpecToolOptions struct {
	WorkingDir   string
	Permissions  permission.Service
	ApprovalMode func() string
	Review       func(ctx context.Context, req SpecReviewRequest) (SpecReviewResult, error)
	// ReadOnly limits a sub-agent to specification read actions. The parent
	// agent owns the durable specification; workers report findings instead.
	ReadOnly bool
}

// SpecResponseMetadata summarizes the mutated specification for UI and
// harness metrics.
type SpecResponseMetadata struct {
	Action  string `json:"action"`
	SpecID  string `json:"spec_id,omitempty"`
	Version int    `json:"version,omitempty"`
	Status  string `json:"status,omitempty"`
	Digest  string `json:"digest,omitempty"`
}

// NewSpecTool builds the spec tool.
func NewSpecTool(opts SpecToolOptions) fantasy.AgentTool {
	root := opts.WorkingDir
	return fantasy.NewAgentTool(SpecToolName, specDescription, func(ctx context.Context, p SpecParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			return fantasy.NewTextErrorResponse("action is required: " + strings.Join(specActions, ", ")), nil
		}
		if !specActionAllowed(action) {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q; use one of: %s", p.Action, strings.Join(specActions, ", "))), nil
		}
		if specReadOnlyAction(action) {
			return runSpecReadAction(root, action, p)
		}
		if opts.ReadOnly {
			return fantasy.NewTextErrorResponse("sub-agents cannot modify project specifications; report findings or needed changes to the parent agent"), nil
		}
		if action == "approve" {
			return runSpecApprove(ctx, opts, call, p)
		}
		if opts.Permissions != nil {
			ok, err := opts.Permissions.Request(ctx, permission.CreatePermissionRequest{
				SessionID:   GetSessionFromContext(ctx),
				Path:        root,
				ToolCallID:  call.ID,
				ToolName:    SpecToolName,
				Action:      action,
				Description: fmt.Sprintf("Spec action %q", action),
				Params:      p,
			})
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			if !ok {
				return NewPermissionDeniedResponse(opts.Permissions), nil
			}
		}
		if action == "review" {
			return runSpecReview(ctx, opts, p)
		}
		return runSpecMutation(opts, action, p)
	})
}

func specActionAllowed(action string) bool {
	for _, a := range specActions {
		if a == action {
			return true
		}
	}
	return false
}

func specReadOnlyAction(action string) bool {
	for _, a := range specReadOnlyActions {
		if a == action {
			return true
		}
	}
	return false
}

func specJSON(v any) (fantasy.ToolResponse, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	return fantasy.NewTextResponse(string(data)), nil
}

func specMutationResponse(action string, spec *speccore.Spec, payload map[string]any) (fantasy.ToolResponse, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["action"] = action
	if spec != nil {
		payload["summary"] = speccore.Summary(spec)
		payload["problems"] = speccore.Lint(spec)
	}
	resp, err := specJSON(payload)
	if err != nil {
		return resp, err
	}
	meta := SpecResponseMetadata{Action: action}
	if spec != nil {
		meta.SpecID, meta.Version, meta.Status, meta.Digest = spec.ID, spec.Version, string(spec.Status), spec.Digest
		payload["spec_id"] = spec.ID
		payload["version"] = spec.Version
		payload["status"] = string(spec.Status)
		payload["digest"] = spec.Digest
		resp, err = specJSON(payload)
		if err != nil {
			return resp, err
		}
	}
	return fantasy.WithResponseMetadata(resp, meta), nil
}

func runSpecReadAction(root, action string, p SpecParams) (fantasy.ToolResponse, error) {
	switch action {
	case "list":
		specs, err := speccore.List(root)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		summaries := make([]speccore.StatusSummary, 0, len(specs))
		for _, s := range specs {
			summaries = append(summaries, speccore.Summary(s))
		}
		return specJSON(map[string]any{"specs": summaries, "count": len(summaries)})
	case "seed_plan":
		spec, resp, ok := specLoadOrError(root, p.SpecID)
		if !ok {
			return resp, nil
		}
		plan := speccore.SeedPlan(spec)
		return specJSON(map[string]any{
			"message": "Draft plan skeleton derived from the specification. Review and complete it (ownership, ordering, budget, triggers), then pass it to plan action=create.",
			"spec_id": spec.ID, "plan": plan,
		})
	}
	spec, resp, ok := specLoadOrError(root, p.SpecID)
	if !ok {
		return resp, nil
	}
	switch action {
	case "show":
		drift, err := speccore.Drift(root, spec)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return specJSON(map[string]any{
			"summary":  speccore.Summary(spec),
			"problems": speccore.Lint(spec),
			"markdown": speccore.RenderMarkdown(spec),
			"drift":    drift,
		})
	case "lint":
		problems := speccore.Lint(spec)
		errs, warns := speccore.SplitProblems(problems)
		message := fmt.Sprintf("Spec lint: %d error(s), %d warning(s).", len(errs), len(warns))
		if len(errs) == 0 {
			message += " No blocking errors."
		}
		return specJSON(map[string]any{
			"message": message, "errors": len(errs), "warnings": len(warns),
			"problems": problems, "summary": speccore.Summary(spec),
		})
	case "drift":
		report, err := speccore.Drift(root, spec)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return specJSON(map[string]any{
			"message": speccore.RenderDrift(report), "report": report,
			"stale": report.Stale, "unverified": report.Unverified,
		})
	case "trace":
		plan, err := plancore.Load(root)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		trace := speccore.Trace(spec, plan)
		spine, err := speccore.Spine(root, spec, plan, nil)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		gaps := append([]string(nil), trace.Gaps...)
		for _, gap := range spine.Gaps {
			if !strings.Contains(strings.Join(gaps, "\n"), gap) {
				gaps = append(gaps, gap)
			}
		}
		return specJSON(map[string]any{"trace": trace, "spine": spine, "rows": spine.Rows, "drift": spine.Drift, "gaps": gaps})
	case "history":
		versions, err := speccore.History(root, spec.ID)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		if p.Version > 0 {
			old, err := speccore.LoadVersion(root, spec.ID, p.Version)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return specJSON(map[string]any{
				"version": old.Version, "summary": speccore.Summary(old), "markdown": speccore.RenderMarkdown(old),
			})
		}
		return specJSON(map[string]any{"current_version": spec.Version, "archived_versions": versions})
	}
	return fantasy.NewTextErrorResponse("unknown read action"), nil
}

func specLoadOrError(root, id string) (*speccore.Spec, fantasy.ToolResponse, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fantasy.NewTextErrorResponse("spec_id is required"), false
	}
	spec, err := speccore.Load(root, id)
	if err != nil {
		return nil, fantasy.NewTextErrorResponse(err.Error()), false
	}
	if spec == nil {
		return nil, fantasy.NewTextErrorResponse(fmt.Sprintf("specification %q does not exist; call action=list or create one", id)), false
	}
	return spec, fantasy.ToolResponse{}, true
}

func runSpecMutation(opts SpecToolOptions, action string, p SpecParams) (fantasy.ToolResponse, error) {
	root := opts.WorkingDir
	fail := func(err error) (fantasy.ToolResponse, error) { return fantasy.NewTextErrorResponse(err.Error()), nil }
	switch action {
	case "create":
		if p.Spec == nil {
			return fantasy.NewTextErrorResponse("create requires the specification document in spec"), nil
		}
		input := *p.Spec
		if strings.TrimSpace(input.ID) == "" {
			input.ID = strings.TrimSpace(p.SpecID)
		}
		spec, err := speccore.Create(root, input, p.Replace)
		if err != nil {
			return fail(err)
		}
		return specMutationResponse(action, spec, map[string]any{
			"message": "Specification created as a draft. Add acceptance and verification, fix every lint error, run review, address findings, then approve.",
		})
	case "update":
		if p.Spec == nil {
			return fantasy.NewTextErrorResponse("update requires the revised full specification document in spec"), nil
		}
		spec, err := speccore.Update(root, strings.TrimSpace(p.SpecID), *p.Spec)
		if err != nil {
			return fail(err)
		}
		message := "Specification updated."
		if spec.Status == speccore.StatusDraft {
			message += " The definition changed: review and approval are required again."
		}
		return specMutationResponse(action, spec, map[string]any{"message": message})
	case "revise":
		if p.Spec == nil {
			return fantasy.NewTextErrorResponse("revise requires the revised full specification document in spec"), nil
		}
		spec, err := speccore.Revise(root, strings.TrimSpace(p.SpecID), *p.Spec, p.Reason)
		if err != nil {
			return fail(err)
		}
		return specMutationResponse(action, spec, map[string]any{
			"message": "Specification revised as a new draft version. The previous version is archived; run lint, review and approve the new definition.",
		})
	case "implement":
		spec, err := speccore.Implement(root, strings.TrimSpace(p.SpecID))
		if err != nil {
			return fail(err)
		}
		return specMutationResponse(action, spec, map[string]any{
			"message": "Specification is in implementation. Prove each requirement with evidence and record it with verify.",
		})
	case "verify":
		spec, err := speccore.Verify(root, strings.TrimSpace(p.SpecID), p.Evidence, p.Note, "agent")
		if err != nil {
			return fail(err)
		}
		return specMutationResponse(action, spec, map[string]any{
			"message": "Specification verified: every requirement and contract check is proven and linked files are fingerprinted. Future changes under linked paths will surface as drift.",
		})
	case "supersede":
		spec, err := speccore.Supersede(root, strings.TrimSpace(p.SpecID), p.ByID, p.Note)
		if err != nil {
			return fail(err)
		}
		return specMutationResponse(action, spec, map[string]any{
			"message": fmt.Sprintf("Specification superseded by %s.", p.ByID),
		})
	case "deprecate":
		spec, err := speccore.Deprecate(root, strings.TrimSpace(p.SpecID), p.Reason)
		if err != nil {
			return fail(err)
		}
		return specMutationResponse(action, spec, map[string]any{"message": "Specification deprecated; its reason is recorded."})
	}
	return fantasy.NewTextErrorResponse("unknown specification action"), nil
}

func runSpecReview(ctx context.Context, opts SpecToolOptions, p SpecParams) (fantasy.ToolResponse, error) {
	root := opts.WorkingDir
	spec, err := speccore.Load(root, strings.TrimSpace(p.SpecID))
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if spec == nil {
		return fantasy.NewTextErrorResponse("there is no specification to review"), nil
	}
	if p.Digest != "" && p.Digest != spec.Digest {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("review names digest %s but the current definition digest is %s; reload the specification and review the current version", speccore.ShortDigest(p.Digest), speccore.ShortDigest(spec.Digest))), nil
	}
	errs, _ := speccore.SplitProblems(speccore.Lint(spec))
	if len(errs) > 0 {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("fix the %d lint error(s) before requesting an independent review:\n%s", len(errs), speccore.FormatProblems(errs))), nil
	}
	if opts.Review == nil {
		return fantasy.NewTextErrorResponse("no independent specification reviewer is configured; resolve lint errors and ask the user to approve the specification"), nil
	}
	req := SpecReviewRequest{
		Spec: spec, Markdown: speccore.RenderMarkdown(spec), Problems: speccore.Lint(spec),
		Digest: spec.Digest, Context: strings.TrimSpace(p.Context),
	}
	result, err := opts.Review(ctx, req)
	if err != nil {
		return fantasy.NewTextErrorResponse("independent specification review failed to run: " + err.Error()), nil
	}
	verdict := strings.ToLower(strings.TrimSpace(result.Verdict))
	if verdict != speccore.VerdictPass && verdict != speccore.VerdictFail {
		return fantasy.NewTextErrorResponse("independent specification reviewer returned an unreadable verdict; expected VERDICT: PASS or VERDICT: FAIL with findings"), nil
	}
	reviewer := strings.TrimSpace(result.Reviewer)
	if reviewer == "" {
		reviewer = "independent reviewer"
	}
	updated, err := speccore.RecordReview(root, spec.ID, spec.Digest, verdict, result.Findings, reviewer)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	message := "Independent review passed. Call approve to bind approval to this definition digest."
	if verdict == speccore.VerdictFail {
		message = "Independent review failed. Address every finding with update, re-run lint and review, then approve."
	}
	return specMutationResponse("review", updated, map[string]any{
		"message": message, "verdict": verdict, "findings": result.Findings, "reviewer": reviewer,
	})
}

func runSpecApprove(ctx context.Context, opts SpecToolOptions, call fantasy.ToolCall, p SpecParams) (fantasy.ToolResponse, error) {
	root := opts.WorkingDir
	id := strings.TrimSpace(p.SpecID)
	spec, err := speccore.Load(root, id)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if spec == nil {
		return fantasy.NewTextErrorResponse("there is no specification to approve"), nil
	}
	if p.Digest != "" && p.Digest != spec.Digest {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("approval names digest %s but the current definition digest is %s; reload the specification and approve the current version", speccore.ShortDigest(p.Digest), speccore.ShortDigest(spec.Digest))), nil
	}
	mode := speccore.ApprovalAlways
	if opts.ApprovalMode != nil {
		switch strings.ToLower(strings.TrimSpace(opts.ApprovalMode())) {
		case speccore.ApprovalAuto:
			mode = speccore.ApprovalAuto
		case speccore.ApprovalTurbo:
			mode = speccore.ApprovalTurbo
		}
	}
	// Reject everything that would make approval invalid before asking the
	// user, so a prompt never appears for a specification that cannot be
	// approved.
	if errs, _ := speccore.SplitProblems(speccore.Lint(spec)); len(errs) > 0 {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("the specification has %d lint error(s) and cannot be approved:\n%s", len(errs), speccore.FormatProblems(errs))), nil
	}
	if mode != speccore.ApprovalTurbo {
		if review, ok := spec.LatestReview(spec.Digest); !ok || review.Verdict != speccore.VerdictPass {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("specification %s version %d needs a passing independent review of digest %s before approval; call review first", spec.ID, spec.Version, speccore.ShortDigest(spec.Digest))), nil
		}
	}
	if spec.Status == speccore.StatusApproved || spec.Status == speccore.StatusImplementing || spec.Status == speccore.StatusVerified {
		if _, ok := spec.Approved(spec.Digest); ok {
			return specMutationResponse("approve", spec, map[string]any{
				"message": fmt.Sprintf("Specification %s v%d is already approved for digest %s.", spec.ID, spec.Version, speccore.ShortDigest(spec.Digest)),
			})
		}
	}
	by := "user"
	needPrompt := true
	switch mode {
	case speccore.ApprovalTurbo:
		by = "auto"
		needPrompt = false
	case speccore.ApprovalAuto:
		if ok, _ := speccore.AutoProceed(spec); ok {
			by = "auto"
			needPrompt = false
		}
	}
	if needPrompt && opts.Permissions != nil {
		granted, err := opts.Permissions.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   GetSessionFromContext(ctx),
			Path:        root,
			ToolCallID:  call.ID,
			ToolName:    SpecToolName,
			Action:      "approve",
			Description: specApprovalDescription(spec),
			Params:      p,
		})
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if !granted {
			if feedback := permission.TakeDenyFeedback(call.ID); feedback != "" {
				return fantasy.NewTextResponse("The user requested changes before approving the specification. Revise it with update or revise, re-run lint and review, then call approve again. Their comment:\n" + feedback), nil
			}
			return fantasy.NewTextResponse("The user did not approve the specification. Stay on it: revise it or discuss it, and do not implement until it is approved."), nil
		}
	}
	approved, err := speccore.Approve(root, spec.ID, spec.Digest, by, mode, p.Note)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	message := fmt.Sprintf("Specification %s v%d approved (by %s, mode %s). Derive a plan with seed_plan, keep working within the approved definition, and record verification evidence with verify.", approved.ID, approved.Version, by, mode)
	return specMutationResponse("approve", approved, map[string]any{"message": message, "approved_by": by, "mode": mode})
}

func specApprovalDescription(spec *speccore.Spec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Approve specification %s v%d (%d requirements, %d decisions, digest %s)\n\n",
		spec.ID, spec.Version, len(spec.Requirements), len(spec.Decisions), speccore.ShortDigest(spec.Digest))
	b.WriteString("Goal: " + spec.Goal + "\n\n")
	md := speccore.RenderMarkdown(spec)
	const limit = 12000
	if len(md) > limit {
		md = md[:limit] + "\n... (truncated)"
	}
	b.WriteString(md)
	return b.String()
}
