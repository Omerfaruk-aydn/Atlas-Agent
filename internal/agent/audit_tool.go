package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

// AuditToolName is the on-demand audit tool the model calls when it judges
// that an independent review or an adversarial breaker pass is worth the
// extra model call.
const AuditToolName = "audit"

const breakerSystemPrompt = `You are a red-team breaker for an AI coding agent. The agent believes the work is finished. Your job is to try to break the finished work by finding concrete inputs, states and sequences that make it misbehave.

You have read-only tools. Inspect the changed files and their callers. Focus on edge cases, invalid or hostile input, empty and very large data, repeated and concurrent actions, interrupted operations, slow or failing dependencies, and, for anything with a user interface, keyboard-only use and narrow screens.

Report only concrete, reproducible problems. For each one give a failing test or reproduction script, the expected behavior, and the actual broken behavior. Do not change files and do not report style preferences. If you cannot find a real failure, say so in one line.`

// AuditParams is the input of the audit tool.
type AuditParams struct {
	Action string `json:"action,omitempty" description:"review (default) runs the independent reviewer on the request so far; breaker runs an adversarial pass that tries to break the finished features and files."`
	Focus  string `json:"focus,omitempty" description:"Optional focus for this audit, for example a feature, file, or risk the reviewer should examine first."`
	Report string `json:"report,omitempty" description:"Optional draft final report the reviewer should check claims against."`
}

type auditToolParams = AuditParams

// auditTool builds the model-invoked audit tool. It resolves the current
// session agent at call time so a config change or rebuilt agent is used.
func (c *coordinator) auditTool() fantasy.AgentTool {
	return fantasy.NewAgentTool(AuditToolName, "Run an independent audit when the user asks for one or you judge it useful: action review runs the read-only evaluator reviewer on the request and change so far; action breaker runs an adversarial red-team pass over the finished features and changed files. Returns concrete findings for you to fix or refute. Does not block the turn or send it back automatically.", func(ctx context.Context, p auditToolParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		worker, ok := c.currentAgent.(*sessionAgent)
		if !ok {
			return fantasy.NewTextErrorResponse("audit is unavailable in this session"), nil
		}
		sessionID := tools.GetSessionFromContext(ctx)
		result, err := worker.runAudit(ctx, sessionID, p)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return fantasy.NewTextResponse(result), nil
	})
}

// runAudit runs the requested on-demand audit and formats its findings for
// the model. It never starts an automatic continuation: the model receives
// the result as a tool result and decides what to do next.
func (a *sessionAgent) runAudit(ctx context.Context, sessionID string, p AuditParams) (string, error) {
	if !a.auditEnabled() {
		return "", errors.New("audit is off (options.audit_mode=off)")
	}
	if !a.harnessOptions().GateEnabled("evaluator") {
		return "", errors.New("audit reviewer is disabled (harness.disabled_gates contains evaluator)")
	}
	if len(a.reviewerModelCandidates()) == 0 {
		return "", errors.New("audit reviewer is not configured (no usable model is available)")
	}
	action := strings.ToLower(strings.TrimSpace(p.Action))
	switch action {
	case "", "review":
		return a.runAuditReview(ctx, sessionID, p)
	case "breaker", "red_team", "red-team":
		return a.runAuditBreaker(ctx, sessionID, p)
	default:
		return "", fmt.Errorf("unknown audit action %q: use review or breaker", p.Action)
	}
}

func (a *sessionAgent) runAuditReview(ctx context.Context, sessionID string, p AuditParams) (string, error) {
	ctx, observation := startGate(ctx, "audit_review")
	defer func() {
		if observation != nil {
			observation.finish("finished", "on_demand")
		}
	}()
	ledger := a.evaluatorLedgerFor(sessionID)
	ledger.mu.Lock()
	review := ledger.review(p.Report)
	review += changeEvidence(ctx, a.ledgerRoot(ledger), ledger.files)
	if focus := strings.TrimSpace(p.Focus); focus != "" {
		review += "\n\nFocus for this audit: " + evaluatorTruncate(focus)
	}
	images := slices.Clone(ledger.images)
	ledger.mu.Unlock()

	reply, err := a.runEvaluator(ctx, sessionID, review, images)
	if err != nil {
		return "", fmt.Errorf("audit review failed: %w", err)
	}
	parsed, err := decodeReview(reply)
	if err != nil {
		return "Audit review returned no usable verdict: " + err.Error() + "\n\nRaw reply:\n" + evaluatorTruncate(reply), nil
	}
	if parsed.Verdict == "pass" {
		return "Audit review passed: no material findings for the request and changes inspected.", nil
	}
	findings := parsed.findingsText()
	if findings == "" {
		findings = "(the reviewer failed the work without naming a finding)"
	}
	return "Audit review found problems that must be fixed or credibly refuted with concrete evidence:\n\n" + findings, nil
}

func (a *sessionAgent) runAuditBreaker(ctx context.Context, sessionID string, p AuditParams) (string, error) {
	ctx, observation := startGate(ctx, "audit_breaker")
	defer func() {
		if observation != nil {
			observation.finish("finished", "on_demand")
		}
	}()
	ledger := a.evaluatorLedgerFor(sessionID)
	ledger.mu.Lock()
	prompt := a.breakerPrompt(ledger, p.Focus)
	ledger.mu.Unlock()

	reply, used, fellBack, err := a.runReviewerWithFallback(ctx, sessionID, a.reviewerModelCandidates(), breakerSystemPrompt, prompt, nil, a.evaluatorTools.Copy(), evaluatorMaxSteps)
	if err != nil {
		return "", fmt.Errorf("audit breaker failed: %w", err)
	}
	if fellBack {
		a.adoptReviewerModel(used)
	}
	text := strings.TrimSpace(reply)
	if text == "" {
		text = "The breaker pass returned no findings."
	}
	return "Breaker pass (read-only red-team review):\n\n" + text, nil
}

func (a *sessionAgent) breakerPrompt(ledger *evaluatorLedger, focus string) string {
	var b strings.Builder
	b.WriteString("User request:\n")
	b.WriteString(orDefault(evaluatorTruncate(ledger.request), "(not recorded)"))
	b.WriteString("\n\n")
	plan, _, _ := workplan.Load(a.ledgerRoot(ledger))
	var features []workplan.Feature
	if plan != nil {
		for _, f := range plan.Features {
			if f.Done {
				features = append(features, f)
			}
		}
		if len(features) == 0 {
			features = plan.Features
		}
	}
	if len(features) > 0 {
		b.WriteString("Finished work to try to break:\n")
		for _, f := range features {
			fmt.Fprintf(&b, "- %s (%s)", f.ID, f.Title)
			if f.Acceptance != "" {
				b.WriteString("; acceptance: " + f.Acceptance)
			}
			if f.Verify != "" {
				b.WriteString("; check: " + f.Verify)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(ledger.files) > 0 {
		b.WriteString("Files changed in this request:\n")
		for _, f := range ledger.files {
			b.WriteString("- " + f + "\n")
		}
		b.WriteString("\n")
	}
	if len(ledger.files) == 0 && len(features) == 0 {
		b.WriteString("No plan features or changed files were recorded; inspect the working tree with git_status/git_diff.\n\n")
	}
	if focus := strings.TrimSpace(focus); focus != "" {
		b.WriteString("Focus for this breaker pass: " + evaluatorTruncate(focus) + "\n\n")
	}
	b.WriteString("Try to break the work now and report concrete failures with a failing test or reproduction.")
	return b.String()
}

func orDefault(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
