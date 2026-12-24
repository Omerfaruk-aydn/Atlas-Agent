package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// planTool builds the durable planning tool. Its independent review runs the
// built-in read-only review specialist against the exact plan definition, so
// the agent that wrote the plan is never the one that certifies it.
func (c *coordinator) planTool(invoke tools.ToolInvoker, readOnly bool) fantasy.AgentTool {
	return tools.NewPlanTool(tools.PlanToolOptions{
		WorkingDir:  c.cfg.WorkingDir(),
		Permissions: c.permissions,
		Sessions:    c.sessions,
		ReadOnly:    readOnly,
		ApprovalMode: func() string {
			if opts := c.cfg.Config().Options; opts != nil {
				return opts.PlanApproval
			}
			return ""
		},
		Review: func(ctx context.Context, req tools.PlanReviewRequest) (tools.PlanReviewResult, error) {
			return c.reviewPlanWithAgent(ctx, invoke, req)
		},
	})
}

func (c *coordinator) reviewPlanWithAgent(ctx context.Context, invoke tools.ToolInvoker, req tools.PlanReviewRequest) (tools.PlanReviewResult, error) {
	prompt := buildPlanCritiquePrompt(req)
	id := "plan-review"
	if len(req.Digest) > 0 {
		id = "plan-review-" + req.Digest[:min(12, len(req.Digest))]
	}
	resp, err := invoke(ctx, fantasy.ToolCall{
		ID:    id,
		Name:  "agent",
		Input: workflowJSON(AgentParams{AgentName: "review", Prompt: prompt}),
	})
	if err != nil {
		return tools.PlanReviewResult{}, err
	}
	if resp.IsError {
		return tools.PlanReviewResult{}, errors.New(strings.TrimSpace(resp.Content))
	}
	verdict, findings := parsePlanCritique(resp.Content)
	if verdict == "" {
		return tools.PlanReviewResult{}, fmt.Errorf("reviewer reply had no VERDICT line: %s", clipPlanText(resp.Content, 300))
	}
	return tools.PlanReviewResult{Verdict: verdict, Findings: findings, Reviewer: "review"}, nil
}

func buildPlanCritiquePrompt(req tools.PlanReviewRequest) string {
	contextText := strings.TrimSpace(req.Context)
	if contextText == "" {
		contextText = "(not provided; judge whether the plan's own goal, success criteria and requirements are concrete enough to execute)"
	}
	problems := strings.TrimSpace(plancoreProblemsText(req))
	if problems == "" {
		problems = "(none)"
	}
	return fmt.Sprintf(planCritiquePrompt, contextText, problems, req.Markdown)
}

func plancoreProblemsText(req tools.PlanReviewRequest) string {
	var b strings.Builder
	for _, p := range req.Problems {
		if p.Where != "" && p.Where != "plan" {
			fmt.Fprintf(&b, "- [%s] %s: %s\n", p.Severity, p.Where, p.Message)
		} else {
			fmt.Fprintf(&b, "- [%s] %s\n", p.Severity, p.Message)
		}
	}
	return b.String()
}

func clipPlanText(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

const planCritiquePrompt = `You are independently reviewing an implementation plan before any work starts. Do not assume the plan is right; verify it against the request and the repository using your read-only tools when needed.

Fail only for concrete problems that would make the result wrong, incomplete, unverified or unsafe:
- A user requirement is missing from the requirements, or a requirement is not mapped to the items that implement and prove it.
- An item's acceptance criteria or verification cannot tell done from not done, or its verify command cannot fail / does not exercise the claimed behavior (only builds, only lints, swallows the exit status, starts a server, or is a prose sentence).
- Dependencies are wrong or impossible, or independent items own overlapping paths and would conflict when run in parallel.
- A destructive or irreversible step lacks a rollback, or a high-risk area lacks a mitigation or an early-warning trigger.
- A load-bearing assumption is not validated, a decision is unexplained, or scope/constraints contradict the request.
- The plan is too vague to execute without re-deriving the design, or misses an obviously required caller, storage, transport, configuration or UI boundary.
Do not fail for style, wording, nice-to-haves or a different but valid design.

Original request / context:
%s

Deterministic lint (zero errors are required before this review):
%s

Plan document:
%s

Reply in exactly this format and nothing else:
VERDICT: PASS
or
VERDICT: FAIL
- <finding: which item, requirement or field, what is wrong, and what would fix it>
- <one finding per line>`

// parsePlanCritique reads the reviewer's VERDICT line and FAIL findings.
func parsePlanCritique(text string) (string, []string) {
	verdict := ""
	var findings []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		upper := strings.ToUpper(trim)
		if strings.HasPrefix(upper, "VERDICT:") {
			value := strings.TrimSpace(strings.TrimPrefix(upper, "VERDICT:"))
			switch {
			case strings.HasPrefix(value, "PASS"):
				verdict = "pass"
			case strings.HasPrefix(value, "FAIL"):
				verdict = "fail"
			}
			continue
		}
		if verdict != "fail" {
			continue
		}
		for _, prefix := range []string{"- ", "* ", "• "} {
			if strings.HasPrefix(trim, prefix) {
				if finding := strings.TrimSpace(strings.TrimPrefix(trim, prefix)); finding != "" {
					findings = append(findings, finding)
				}
				break
			}
		}
	}
	if verdict == "fail" && len(findings) == 0 {
		findings = append(findings, "reviewer failed the plan without itemized findings; inspect the plan for missing requirements, unverifiable criteria or impossible ordering")
	}
	return verdict, findings
}
