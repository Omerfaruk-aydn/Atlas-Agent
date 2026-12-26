package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/stretchr/testify/require"
)

func TestGateContinuationBudgetStopsExtraGateRounds(t *testing.T) {
	t.Parallel()
	a := &sessionAgent{}
	evaluation := evaluatorDecision{
		Continue:       "Verification contract not met: run the tests.",
		ContinueKind:   "contract",
		ContinueReason: "Verification contract not met.",
	}

	first := a.enforceGateContinuationBudget(SessionAgentCall{gateContinuationRounds: 1}, evaluation)
	require.Equal(t, evaluation.Continue, first.Continue, "the second gate round is within the default budget")

	second := a.enforceGateContinuationBudget(SessionAgentCall{gateContinuationRounds: 2}, evaluation)
	require.Empty(t, second.Continue)
	require.Empty(t, second.ContinueKind)
	require.Empty(t, second.ContinueReason)
	require.Contains(t, second.Unresolved, "limit reached (2)")
	require.Contains(t, second.Unresolved, evaluation.Continue)
}

func TestGateContinuationBudgetLeavesOtherContinuationsAlone(t *testing.T) {
	t.Parallel()
	a := &sessionAgent{}
	call := SessionAgentCall{gateContinuationRounds: 5}
	for _, evaluation := range []evaluatorDecision{
		{Continue: "hook asked", ContinueKind: "stop_hook", stopHook: true},
		{Continue: "more output", ContinueKind: "truncation", truncated: true},
		{Continue: "hook by kind", ContinueKind: "stop_hook"},
	} {
		got := a.enforceGateContinuationBudget(call, evaluation)
		require.Equal(t, evaluation.Continue, got.Continue)
		require.Empty(t, got.Unresolved)
	}
}

func TestGateContinuationBudgetStopsTheAgentLoop(t *testing.T) {
	t.Parallel()
	script := []scriptedStep{
		{tool: "edit", input: `{"file_path":"a.go"}`},
		{tool: "bash", input: `{"command":"make fail V=0","description":"Run checks"}`},
		{text: "Done."},
		{tool: "bash", input: `{"command":"make fail V=1","description":"Run checks"}`},
		{text: "Done again."},
	}
	model := &scriptedModel{steps: script}
	a, env, _ := newWorkLoopAgent(t, model, fakeEditTool(), fakeBashTool())
	a.taskContextConfig = config.NewTestStore(&config.Config{Options: &config.Options{
		Harness: &config.Harness{MaxGateContinuations: 1},
	}})
	writeWorkPlan(t, a.workingDir, `{"verify":[{"command":"make fail"}]}`)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)

	_, err = a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "fix it", MaxOutputTokens: 1000})
	require.NoError(t, err)
	require.Len(t, model.calls(), len(script), "a second gate round must not start another model call")

	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	var last *message.Message
	for i := range msgs {
		if msgs[i].Role == message.Assistant {
			last = &msgs[i]
		}
	}
	require.NotNil(t, last)
	finish := last.FinishPart()
	require.NotNil(t, finish)
	require.Contains(t, finish.Details, "Automatic gate continuation limit reached (1)")
	require.Contains(t, finish.Details, "verification contract in .atlas/work.json is not met")
}

func TestGateContinuationBudgetHonorsConfiguredBounds(t *testing.T) {
	t.Parallel()
	evaluation := evaluatorDecision{Continue: "fix", ContinueKind: "diff_guard"}

	a := &sessionAgent{taskContextConfig: config.NewTestStore(&config.Config{Options: &config.Options{
		Harness: &config.Harness{MaxGateContinuations: 1},
	}})}
	got := a.enforceGateContinuationBudget(SessionAgentCall{gateContinuationRounds: 1}, evaluation)
	require.Empty(t, got.Continue)
	require.Contains(t, got.Unresolved, "limit reached (1)")

	unlimited := &sessionAgent{taskContextConfig: config.NewTestStore(&config.Config{Options: &config.Options{
		Harness: &config.Harness{MaxGateContinuations: -1},
	}})}
	got = unlimited.enforceGateContinuationBudget(SessionAgentCall{gateContinuationRounds: 50}, evaluation)
	require.Equal(t, evaluation.Continue, got.Continue)
	require.Empty(t, got.Unresolved)
}
