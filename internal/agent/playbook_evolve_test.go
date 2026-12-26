package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/stretchr/testify/require"
)

// rejectedModel simulates a configured reviewer model whose provider refuses
// the model itself, which is the case the fallback chain must recover from.
type rejectedModel struct{}

func (*rejectedModel) Provider() string { return "rejected" }
func (*rejectedModel) Model() string    { return "missing-model" }
func (*rejectedModel) Generate(context.Context, fantasy.Call) (*fantasy.Response, error) {
	return nil, errors.New("model not found: missing-model")
}

func (*rejectedModel) Stream(context.Context, fantasy.Call) (fantasy.StreamResponse, error) {
	return nil, errors.New("model not found: missing-model")
}

func (*rejectedModel) GenerateObject(context.Context, fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	return nil, errors.New("model not found: missing-model")
}

func (*rejectedModel) StreamObject(context.Context, fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	return nil, errors.New("model not found: missing-model")
}

func TestGenerateSecurityPlaybookParsesAndFillsDerivedDefaults(t *testing.T) {
	t.Parallel()
	candidate := secops.Playbook{
		ID: "pb-graphql-refined", Title: "GraphQL error-based checks",
		Description: "Refinement for GraphQL endpoints where introspection is disabled.",
		Category:    "API", Phase: secops.PlaybookPhaseTesting, BasedOn: "pb-graphql",
		Rationale:  "Three trials without findings when introspection was disabled.",
		Adapters:   []string{"templates", "web"},
		Tags:       []string{"graphql"},
		Checks:     []string{"Try malformed queries and inspect error-based field suggestions."},
		Validation: []string{"Confirm errors are generic and field suggestions are disabled."},
	}

	for _, tc := range []struct {
		name string
		body secops.Playbook
	}{
		{name: "full", body: candidate},
		{name: "defaults", body: secops.Playbook{
			Title:       "GraphQL error-based checks",
			Description: "Refinement for GraphQL endpoints.",
			Rationale:   "evidence", Checks: []string{"Try malformed queries."},
			Validation: []string{"Confirm errors are generic."},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body, marshalErr := json.Marshal(tc.body)
			require.NoError(t, marshalErr)
			reviewer := &scriptedModel{steps: []scriptedStep{{text: "Here is the playbook:\n\n```json\n" + string(body) + "\n```"}}}
			a, env, _ := newWorkLoopAgent(t, &scriptedModel{}, fakeEditTool())
			withEvaluator(a, reviewer, 2)
			store := secops.NewStore(env.workingDir)
			for i := 0; i < 3; i++ {
				_, outcomeErr := store.RecordPlaybookOutcome(secops.PlaybookOutcome{
					PlaybookID: "pb-graphql", Result: secops.PlaybookResultNoFinding,
					Target: "https://api.example/graphql", Note: "introspection disabled",
				})
				require.NoError(t, outcomeErr)
			}
			req, buildErr := store.BuildPlaybookGenerationRequest("pb-graphql")
			require.NoError(t, buildErr)
			sess, sessErr := env.sessions.Create(t.Context(), "playbook generation")
			require.NoError(t, sessErr)

			pb, genErr := a.generateSecurityPlaybook(t.Context(), sess.ID, req)
			require.NoError(t, genErr)
			require.Equal(t, "pb-graphql-refined", pb.ID)
			require.Equal(t, "pb-graphql", pb.BasedOn, "a refinement inherits the source id when omitted")
			require.Equal(t, "API", pb.Category, "a refinement inherits the source category when omitted")
			require.Equal(t, secops.PlaybookPhaseTesting, pb.Phase)
			require.Equal(t, secops.PlaybookSourceCustom, pb.Source)
			require.Len(t, reviewer.calls(), 1)
			prompt := requestText(reviewer.calls()[0])
			require.Contains(t, prompt, "Evolution suggestion")
			require.Contains(t, prompt, "pb-graphql")
			require.Contains(t, prompt, "Output contract")
			require.Contains(t, prompt, "introspection disabled")
		})
	}
}

func TestGenerateSecurityPlaybookRejectsUnusableReply(t *testing.T) {
	t.Parallel()
	reviewer := &scriptedModel{steps: []scriptedStep{{text: "no json here"}}}
	a, env, _ := newWorkLoopAgent(t, &scriptedModel{}, fakeEditTool())
	withEvaluator(a, reviewer, 2)
	store := secops.NewStore(env.workingDir)
	for i := 0; i < 3; i++ {
		_, err := store.RecordPlaybookOutcome(secops.PlaybookOutcome{PlaybookID: "pb-graphql", Result: secops.PlaybookResultNoFinding})
		require.NoError(t, err)
	}
	req, err := store.BuildPlaybookGenerationRequest("pb-graphql")
	require.NoError(t, err)
	sess, err := env.sessions.Create(t.Context(), "playbook generation invalid")
	require.NoError(t, err)
	_, genErr := a.generateSecurityPlaybook(t.Context(), sess.ID, req)
	require.Error(t, genErr)
}

func playbookCandidateJSON() string {
	body, _ := json.Marshal(secops.Playbook{
		ID: "pb-graphql-refined", Title: "GraphQL error-based checks",
		Description: "Refinement for GraphQL endpoints where introspection is disabled.",
		Category:    "API", Phase: secops.PlaybookPhaseTesting, BasedOn: "pb-graphql",
		Rationale: "Three trials without findings when introspection was disabled.",
		Adapters:  []string{"templates", "web"}, Tags: []string{"graphql"},
		Checks:     []string{"Try malformed queries and inspect error-based field suggestions."},
		Validation: []string{"Confirm errors are generic and field suggestions are disabled."},
	})
	return "```json\n" + string(body) + "\n```"
}

func TestGenerateSecurityPlaybookFallsBackToSessionModelWhenReviewerMissing(t *testing.T) {
	t.Parallel()
	large := &scriptedModel{steps: []scriptedStep{{text: playbookCandidateJSON()}}}
	a, env, _ := newWorkLoopAgent(t, large, fakeEditTool())
	store := secops.NewStore(env.workingDir)
	for i := 0; i < 3; i++ {
		_, err := store.RecordPlaybookOutcome(secops.PlaybookOutcome{PlaybookID: "pb-graphql", Result: secops.PlaybookResultNoFinding})
		require.NoError(t, err)
	}
	req, err := store.BuildPlaybookGenerationRequest("pb-graphql")
	require.NoError(t, err)
	sess, err := env.sessions.Create(t.Context(), "playbook generation fallback")
	require.NoError(t, err)

	pb, genErr := a.generateSecurityPlaybook(t.Context(), sess.ID, req)
	require.NoError(t, genErr)
	require.Equal(t, "pb-graphql-refined", pb.ID)
	require.Len(t, large.calls(), 1, "the session model drafts the playbook when no reviewer is configured")
	require.NotNil(t, a.evaluatorModel.Get().v, "the working model is adopted for later reviews")
}

func TestGenerateSecurityPlaybookFallsBackWhenReviewerModelIsRejected(t *testing.T) {
	t.Parallel()
	large := &scriptedModel{steps: []scriptedStep{{text: playbookCandidateJSON()}}}
	a, env, _ := newWorkLoopAgent(t, large, fakeEditTool())
	withEvaluator(a, &rejectedModel{}, 2)
	store := secops.NewStore(env.workingDir)
	for i := 0; i < 3; i++ {
		_, err := store.RecordPlaybookOutcome(secops.PlaybookOutcome{PlaybookID: "pb-graphql", Result: secops.PlaybookResultNoFinding})
		require.NoError(t, err)
	}
	req, err := store.BuildPlaybookGenerationRequest("pb-graphql")
	require.NoError(t, err)
	sess, err := env.sessions.Create(t.Context(), "playbook generation rejected")
	require.NoError(t, err)

	pb, genErr := a.generateSecurityPlaybook(t.Context(), sess.ID, req)
	require.NoError(t, genErr)
	require.Equal(t, "pb-graphql-refined", pb.ID)
	require.Len(t, large.calls(), 1)
	require.Equal(t, "fake/fake-model", reviewerModelKey(*a.evaluatorModel.Get().v))
}
