package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

// In normal (default) mode the independent reviewer does not run by itself;
// the model gets its work back without an extra paid review turn.
func TestNormalAuditModeDoesNotRunEvaluatorAutomatically(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{steps: []scriptedStep{
		{tool: "edit", input: `{"file_path":"a.go"}`},
		{text: "Done."},
	}}
	reviewer := &scriptedModel{repeat: &scriptedStep{text: `{"verdict":"fail","findings":[{"severity":"high","file":"a.go","line":1,"summary":"broken","evidence":"fixture"}]}`}}
	a, env, _ := newWorkLoopAgent(t, model, fakeEditTool())
	a.taskContextConfig = config.NewTestStore(&config.Config{Options: &config.Options{AuditMode: config.AuditModeNormal}})
	withEvaluator(a, reviewer, 2)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)

	_, err = a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "fix it", MaxOutputTokens: 1000})
	require.NoError(t, err)
	require.Len(t, model.calls(), 2, "no automatic reviewer send-back in normal mode")
	require.Empty(t, reviewer.calls())
}

// Strict mode keeps the old automatic end-of-turn review.
func TestStrictAuditModeRunsEvaluatorAutomatically(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{steps: []scriptedStep{
		{tool: "edit", input: `{"file_path":"a.go"}`},
		{text: "Done."},
		{tool: "edit", input: `{"file_path":"a.go"}`},
		{text: "Fixed."},
	}}
	reviewer := &scriptedModel{steps: []scriptedStep{
		{text: `{"verdict":"fail","findings":[{"severity":"high","file":"a.go","line":1,"summary":"broken","evidence":"fixture"}]}`},
		{text: `{"verdict":"pass","findings":[]}`},
	}}
	a, env, _ := newWorkLoopAgent(t, model, fakeEditTool())
	a.taskContextConfig = config.NewTestStore(&config.Config{Options: &config.Options{AuditMode: config.AuditModeStrict}})
	withEvaluator(a, reviewer, 2)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)

	_, err = a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "fix it", MaxOutputTokens: 1000})
	require.NoError(t, err)
	require.Len(t, model.calls(), 4)
	require.Len(t, reviewer.calls(), 2)
}

func TestAuditModeOffSkipsCompletionGates(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{steps: []scriptedStep{
		{tool: "edit", input: `{"file_path":"a.go"}`},
		{text: "Done."},
	}}
	reviewer := &scriptedModel{repeat: &scriptedStep{text: `{"verdict":"fail","findings":[{"severity":"high","file":"a.go","line":1,"summary":"broken","evidence":"fixture"}]}`}}
	a, env, _ := newWorkLoopAgent(t, model, fakeEditTool())
	a.taskContextConfig = config.NewTestStore(&config.Config{Options: &config.Options{AuditMode: config.AuditModeOff}})
	withEvaluator(a, reviewer, 2)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)

	_, err = a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "fix it", MaxOutputTokens: 1000})
	require.NoError(t, err)
	require.Len(t, model.calls(), 2)
	require.Empty(t, reviewer.calls())
}

// The model can request an independent review at any time without the gate
// blocking the turn or consuming an automatic continuation.
func TestOnDemandAuditReviewReturnsFindings(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{steps: []scriptedStep{
		{tool: "edit", input: `{"file_path":"a.go"}`},
		{text: "Done."},
	}}
	reviewer := &scriptedModel{steps: []scriptedStep{
		{text: `{"verdict":"fail","findings":[{"severity":"high","file":"a.go","line":3,"summary":"nil map write","evidence":"TestCache fails"}]}`},
	}}
	a, env, _ := newWorkLoopAgent(t, model, fakeEditTool())
	a.taskContextConfig = config.NewTestStore(&config.Config{Options: &config.Options{AuditMode: config.AuditModeNormal}})
	withEvaluator(a, reviewer, 2)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)
	ledger := a.evaluatorLedgerFor(sess.ID)
	ledger.request = "add the cache"
	ledger.changed = true

	result, err := a.runAudit(t.Context(), sess.ID, AuditParams{Action: "review", Report: "All done."})
	require.NoError(t, err)
	require.Contains(t, result, "nil map write")
	require.Contains(t, result, "a.go:3")
	require.Len(t, reviewer.calls(), 1)
	require.Contains(t, requestText(reviewer.calls()[0]), "All done.")
}

func TestOnDemandAuditBreakerPassesFeaturesToReviewer(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{steps: []scriptedStep{
		{tool: "edit", input: `{"file_path":"a.go"}`},
		{text: "Done."},
	}}
	reviewer := &scriptedModel{steps: []scriptedStep{{text: "Empty input crashes the parser."}}}
	a, env, _ := newWorkLoopAgent(t, model, fakeEditTool())
	a.taskContextConfig = config.NewTestStore(&config.Config{Options: &config.Options{AuditMode: config.AuditModeNormal}})
	withEvaluator(a, reviewer, 2)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)
	writeWorkPlan(t, env.workingDir, `{"goal":"export","features":[{"id":"F1","title":"CSV export","acceptance":"empty input works","done":true}]}`)
	ledger := a.evaluatorLedgerFor(sess.ID)
	ledger.request = "add CSV export"
	ledger.files = []string{"a.go"}

	result, err := a.runAudit(t.Context(), sess.ID, AuditParams{Action: "breaker"})
	require.NoError(t, err)
	require.Contains(t, result, "Empty input crashes the parser.")
	require.Len(t, reviewer.calls(), 1)
	request := requestText(reviewer.calls()[0])
	require.Contains(t, request, "F1")
	require.Contains(t, request, "CSV export")
	require.Contains(t, request, "Try to break")
}

func TestAuditToolIsNotRunWhenAuditModeOff(t *testing.T) {
	t.Parallel()
	a, env, _ := newWorkLoopAgent(t, &scriptedModel{})
	a.taskContextConfig = config.NewTestStore(&config.Config{Options: &config.Options{AuditMode: config.AuditModeOff}})
	withEvaluator(a, &scriptedModel{}, 2)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)
	_, err = a.runAudit(t.Context(), sess.ID, AuditParams{})
	require.ErrorContains(t, err, "audit is off")
}
