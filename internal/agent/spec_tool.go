package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// specTool builds the living specification tool. Its independent review runs
// the built-in read-only review specialist against the exact specification
// definition, so the agent that wrote it is never the one that certifies it.
func (c *coordinator) specTool(invoke tools.ToolInvoker, readOnly bool) fantasy.AgentTool {
	return tools.NewSpecTool(tools.SpecToolOptions{
		WorkingDir:  c.cfg.WorkingDir(),
		Permissions: c.permissions,
		ReadOnly:    readOnly,
		ApprovalMode: func() string {
			if opts := c.cfg.Config().Options; opts != nil {
				return opts.PlanApproval
			}
			return ""
		},
		Review: func(ctx context.Context, req tools.SpecReviewRequest) (tools.SpecReviewResult, error) {
			return c.reviewSpecWithAgent(ctx, invoke, req)
		},
	})
}

func (c *coordinator) reviewSpecWithAgent(ctx context.Context, invoke tools.ToolInvoker, req tools.SpecReviewRequest) (tools.SpecReviewResult, error) {
	prompt := buildSpecCritiquePrompt(req)
	id := "spec-review"
	if len(req.Digest) > 0 {
		id = "spec-review-" + req.Digest[:min(12, len(req.Digest))]
	}
	resp, err := invoke(ctx, fantasy.ToolCall{
		ID:    id,
		Name:  "agent",
		Input: workflowJSON(AgentParams{AgentName: "review", Prompt: prompt}),
	})
	if err != nil {
		return tools.SpecReviewResult{}, err
	}
	if resp.IsError {
		return tools.SpecReviewResult{}, errors.New(strings.TrimSpace(resp.Content))
	}
	verdict, findings := parsePlanCritique(resp.Content)
	if verdict == "" {
		return tools.SpecReviewResult{}, fmt.Errorf("reviewer reply had no VERDICT line: %s", clipPlanText(resp.Content, 300))
	}
	return tools.SpecReviewResult{Verdict: verdict, Findings: findings, Reviewer: "review"}, nil
}

func buildSpecCritiquePrompt(req tools.SpecReviewRequest) string {
	contextText := strings.TrimSpace(req.Context)
	if contextText == "" {
		contextText = "(not provided; judge whether the specification's own goal, requirements and decisions are concrete enough to implement and verify)"
	}
	problems := strings.TrimSpace(specProblemsText(req))
	if problems == "" {
		problems = "(none)"
	}
	return fmt.Sprintf(specCritiquePrompt, contextText, problems, req.Markdown)
}

func specProblemsText(req tools.SpecReviewRequest) string {
	var b strings.Builder
	for _, p := range req.Problems {
		if p.Where != "" && p.Where != "spec" {
			fmt.Fprintf(&b, "- [%s] %s: %s\n", p.Severity, p.Where, p.Message)
		} else {
			fmt.Fprintf(&b, "- [%s] %s\n", p.Severity, p.Message)
		}
	}
	return b.String()
}

const specCritiquePrompt = `You are independently reviewing a living specification before implementation starts. Do not assume the specification is right; verify it against the request and the repository using your read-only tools when needed.

Fail only for concrete problems that would make the result wrong, incomplete, unverifiable or unsafe:
- A user requirement is missing, or a requirement's acceptance criteria cannot distinguish done from not done.
- A requirement has no verification, or its verify command cannot fail / does not exercise the claimed behavior (only builds, only lints, swallows the exit status, starts a server, or is a prose sentence).
- Linked paths do not point at where the behavior will actually live, or two requirements conflict over the same behavior.
- A decision lacks a rationale or contradicts the request/constraints.
- Dependencies between requirements are wrong or cyclic, or scope/constraints contradict the request.
- The specification misses an obviously required caller, storage, transport, configuration or UI boundary, or is too vague to implement without re-deriving the design.
Do not fail for style, wording, nice-to-haves or a different but valid design.

Original request / context:
%s

Deterministic lint (zero errors are required before this review):
%s

Specification document:
%s

Reply in exactly this format and nothing else:
VERDICT: PASS
or
VERDICT: FAIL
- <finding: which requirement or field, what is wrong, and what would fix it>
- <one finding per line>`
