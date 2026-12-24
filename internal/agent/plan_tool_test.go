package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/stretchr/testify/require"
)

func TestParsePlanCritique(t *testing.T) {
	t.Parallel()
	verdict, findings := parsePlanCritique("VERDICT: PASS\n")
	require.Equal(t, "pass", verdict)
	require.Empty(t, findings)

	verdict, findings = parsePlanCritique("VERDICT: FAIL\n- Missing requirement R2\n- `go test ./...` cannot fail\n")
	require.Equal(t, "fail", verdict)
	require.Equal(t, []string{"Missing requirement R2", "`go test ./...` cannot fail"}, findings)

	verdict, findings = parsePlanCritique("VERDICT: FAIL\nno itemized lines")
	require.Equal(t, "fail", verdict)
	require.Len(t, findings, 1)

	verdict, _ = parsePlanCritique("Looks fine to me")
	require.Empty(t, verdict)
}

func TestReviewPlanWithAgentUsesIndependentReviewerAndParsesVerdict(t *testing.T) {
	c := &coordinator{}
	var got AgentParams
	invoke := func(_ context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		require.Equal(t, "agent", call.Name)
		require.NoError(t, json.Unmarshal([]byte(call.Input), &got))
		return fantasy.NewTextResponse("VERDICT: FAIL\n- Item I1 verify cannot fail\n"), nil
	}
	result, err := c.reviewPlanWithAgent(t.Context(), invoke, tools.PlanReviewRequest{
		Plan:     &plancore.Plan{Goal: "Ship the feature", Version: 1},
		Markdown: "# Plan plan-x v1 — draft",
		Problems: []plancore.Problem{{Severity: "warning", Where: "plan", Message: "no risks"}},
		Digest:   "abcdef0123456789deadbeef",
		Context:  "The user asked for a verified migration",
	})
	require.NoError(t, err)
	require.Equal(t, "review", got.AgentName, "the plan must be reviewed by a separate read-only specialist")
	require.Contains(t, got.Prompt, "The user asked for a verified migration")
	require.Contains(t, got.Prompt, "# Plan plan-x v1 — draft")
	require.Contains(t, got.Prompt, "VERDICT: PASS")
	require.Equal(t, "fail", result.Verdict)
	require.Equal(t, []string{"Item I1 verify cannot fail"}, result.Findings)
	require.Equal(t, "review", result.Reviewer)
}

func TestReviewPlanWithAgentRejectsUnreadableVerdict(t *testing.T) {
	c := &coordinator{}
	invoke := func(context.Context, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse("I think this plan is fine."), nil
	}
	_, err := c.reviewPlanWithAgent(t.Context(), invoke, tools.PlanReviewRequest{
		Plan: &plancore.Plan{Goal: "g"}, Digest: "abcdef0123456789",
	})
	require.ErrorContains(t, err, "no VERDICT line")
}
