package tools

import (
	"context"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/stretchr/testify/require"
)

func runSecurityPlaybookTool(t *testing.T, tool fantasy.AgentTool, input string) fantasy.ToolResponse {
	t.Helper()
	resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "1", Name: SecurityPlaybookToolName, Input: input})
	require.NoError(t, err)
	return resp
}

func TestSecurityPlaybookToolListSelectShow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tool := NewSecurityPlaybookTool(&mockPermissionService{}, root)

	list := runSecurityPlaybookTool(t, tool, `{}`)
	require.False(t, list.IsError, list.Content)
	require.Contains(t, list.Content, "Security playbooks (")
	require.Contains(t, list.Content, "pb-sql-injection")
	require.Contains(t, list.Content, "pb-engagement-recon")

	filtered := runSecurityPlaybookTool(t, tool, `{"action":"list","phase":"recon"}`)
	require.False(t, filtered.IsError, filtered.Content)
	require.Contains(t, filtered.Content, "pb-engagement-recon")
	require.NotContains(t, filtered.Content, "pb-sql-injection")

	show := runSecurityPlaybookTool(t, tool, `{"action":"show","id":"pb-sql-injection"}`)
	require.False(t, show.IsError, show.Content)
	require.Contains(t, show.Content, "title: SQL Injection")
	require.Contains(t, show.Content, "phase: testing")
	require.Contains(t, show.Content, "checks:")
	require.Contains(t, show.Content, "validation:")
	require.Contains(t, show.Content, "stats: trials=0 wins=0")

	selected := runSecurityPlaybookTool(t, tool, `{"action":"select","target":"https://app.example","asset_type":"web","phase":"testing","tags":["xss"],"limit":2}`)
	require.False(t, selected.IsError, selected.Content)
	require.Contains(t, selected.Content, "Selected 2 playbook(s)")
	require.Contains(t, selected.Content, "pb-xss")
	require.Contains(t, selected.Content, "score=")
	require.Contains(t, selected.Content, "templates")
	require.Contains(t, selected.Content, "adapters:")
	history, err := secops.NewStore(root).LoadPlaybookState()
	require.NoError(t, err)
	require.Len(t, history.Selections, 1, "select records bounded selection history")
	require.Equal(t, "web", history.Selections[0].AssetType)

	badPhase := runSecurityPlaybookTool(t, tool, `{"action":"select","phase":"bogus"}`)
	require.True(t, badPhase.IsError)
	require.Contains(t, badPhase.Content, "unknown playbook phase")

	badAsset := runSecurityPlaybookTool(t, tool, `{"action":"select","asset_type":"mainframe"}`)
	require.True(t, badAsset.IsError)
	require.Contains(t, badAsset.Content, "unknown asset_type")
}

func TestSecurityPlaybookToolFeedbackSaveAndEvolve(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tool := NewSecurityPlaybookTool(&mockPermissionService{}, root)
	store := secops.NewStore(root)

	feedback := runSecurityPlaybookTool(t, tool, `{"action":"feedback","id":"pb-xss","result":"confirmed","target":"https://app.example","severity":"high","note":"reflected marker"}`)
	require.False(t, feedback.IsError, feedback.Content)
	require.Contains(t, feedback.Content, "Recorded confirmed for pb-xss")
	require.Contains(t, feedback.Content, "wins=1")
	state, err := store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-xss"].Trials)
	require.Equal(t, 1, state.Stats["pb-xss"].Wins)

	for i := 0; i < 3; i++ {
		resp := runSecurityPlaybookTool(t, tool, `{"action":"feedback","id":"pb-graphql","result":"no_finding","target":"https://api.example/graphql","note":"introspection disabled"}`)
		require.False(t, resp.IsError, resp.Content)
	}
	evolve := runSecurityPlaybookTool(t, tool, `{"action":"evolve"}`)
	require.False(t, evolve.IsError, evolve.Content)
	require.Contains(t, evolve.Content, "[refine]")
	require.Contains(t, evolve.Content, "pb-graphql")
	require.Contains(t, evolve.Content, "introspection disabled")

	saveInput := `{"action":"save","playbook":{
		"id":"pb-custom-sqli","title":"Stacked query check","description":"Refinement for stacked SQL queries.",
		"category":"Injection","phase":"testing","based_on":"pb-sql-injection","rationale":"no findings so far",
		"adapters":["templates"],"cwes":["CWE-89"],"tags":["sql"],
		"checks":["Check stacked query handling in raw query paths."],
		"validation":["Confirm a test query is parameterized or rejected."]
	}}`
	saved := runSecurityPlaybookTool(t, tool, saveInput)
	require.False(t, saved.IsError, saved.Content)
	require.Contains(t, saved.Content, "Saved custom playbook pb-custom-sqli (v1)")
	savedAgain := runSecurityPlaybookTool(t, tool, saveInput)
	require.False(t, savedAgain.IsError, savedAgain.Content)
	require.Contains(t, savedAgain.Content, "(v2)")

	show := runSecurityPlaybookTool(t, tool, `{"action":"show","id":"pb-custom-sqli"}`)
	require.False(t, show.IsError, show.Content)
	require.Contains(t, show.Content, "Stacked query check")
	require.Contains(t, show.Content, "based_on: pb-sql-injection")
	require.Contains(t, show.Content, "version: 2")

	list := runSecurityPlaybookTool(t, tool, `{"action":"list","phase":"testing"}`)
	require.False(t, list.IsError, list.Content)
	require.Contains(t, list.Content, "pb-custom-sqli")
}

func TestSecurityPlaybookToolGeneratePromoteRejectRollback(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := secops.NewStore(root)
	for i := 0; i < 3; i++ {
		_, err := store.RecordPlaybookOutcome(secops.PlaybookOutcome{
			PlaybookID: "pb-graphql", Result: secops.PlaybookResultNoFinding,
			Target: "https://api.example/graphql", Note: "introspection disabled",
		})
		require.NoError(t, err)
	}
	baseCandidate := secops.Playbook{
		ID: "pb-graphql-refined", Title: "GraphQL error-based checks",
		Description: "Refinement for GraphQL endpoints where introspection is disabled.",
		Category:    "API", Phase: secops.PlaybookPhaseTesting, BasedOn: "pb-graphql",
		Rationale: "Three trials without findings when introspection was disabled.",
		Adapters:  []string{"templates", "web"}, Tags: []string{"graphql", "api"},
		Checks:     []string{"Try malformed queries and inspect error-based field suggestions."},
		Validation: []string{"Confirm errors are generic and field suggestions are disabled."},
	}
	var gotRequest secops.PlaybookGenerationRequest
	generator := func(_ context.Context, req secops.PlaybookGenerationRequest) (secops.Playbook, error) {
		gotRequest = req
		return baseCandidate, nil
	}
	tool := NewSecurityPlaybookTool(&mockPermissionService{}, root, generator)

	generated := runSecurityPlaybookTool(t, tool, `{"action":"generate","suggestion":"pb-graphql"}`)
	require.False(t, generated.IsError, generated.Content)
	require.Contains(t, generated.Content, "Generated candidate pb-graphql-refined")
	require.Contains(t, generated.Content, "passed=true")
	require.Equal(t, secops.SuggestionKindRefine, gotRequest.Suggestion.Kind)
	require.NotNil(t, gotRequest.Source)
	require.Equal(t, "pb-graphql", gotRequest.Source.ID)
	require.Len(t, gotRequest.Evidence, 3)
	exists, err := store.PlaybookExists("pb-graphql-refined")
	require.NoError(t, err)
	require.False(t, exists, "a candidate never affects selection before promotion")

	candidates := runSecurityPlaybookTool(t, tool, `{"action":"candidates","status":"candidate"}`)
	require.False(t, candidates.IsError, candidates.Content)
	require.Contains(t, candidates.Content, "pb-graphql-refined")
	require.Contains(t, candidates.Content, "| candidate |")
	require.Contains(t, candidates.Content, "eval passed=true score=1.00")

	promoted := runSecurityPlaybookTool(t, tool, `{"action":"promote","id":"pb-graphql-refined"}`)
	require.False(t, promoted.IsError, promoted.Content)
	require.Contains(t, promoted.Content, "Promoted candidate pb-graphql-refined into the library as custom playbook v1")
	exists, err = store.PlaybookExists("pb-graphql-refined")
	require.NoError(t, err)
	require.True(t, exists)

	// Save an update (creating a revision) and roll it back through the tool.
	updateInput := `{"action":"save","playbook":{
		"id":"pb-graphql-refined","title":"GraphQL error-based checks","description":"Refinement for GraphQL endpoints where introspection is disabled.",
		"category":"API","phase":"testing","based_on":"pb-graphql","rationale":"follow-up",
		"adapters":["templates"],"tags":["graphql"],
		"checks":["Try malformed queries and inspect error-based field suggestions.","Check alias batching limits."],
		"validation":["Confirm errors are generic and field suggestions are disabled."]
	}}`
	updated := runSecurityPlaybookTool(t, tool, updateInput)
	require.False(t, updated.IsError, updated.Content)
	require.Contains(t, updated.Content, "(v2)")
	rollback := runSecurityPlaybookTool(t, tool, `{"action":"rollback","id":"pb-graphql-refined","version":1}`)
	require.False(t, rollback.IsError, rollback.Content)
	require.Contains(t, rollback.Content, "as new version v3")
	restored, ok, err := store.FindPlaybook("pb-graphql-refined")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 3, restored.Version)
	require.Len(t, restored.Checks, 1)

	// A second candidate is rejected and can never be promoted.
	secondGenerator := func(_ context.Context, _ secops.PlaybookGenerationRequest) (secops.Playbook, error) {
		pb := baseCandidate
		pb.ID = "pb-graphql-rejected"
		return pb, nil
	}
	rejectTool := NewSecurityPlaybookTool(&mockPermissionService{}, root, secondGenerator)
	generated = runSecurityPlaybookTool(t, rejectTool, `{"action":"generate","suggestion":"pb-graphql"}`)
	require.False(t, generated.IsError, generated.Content)
	require.Contains(t, generated.Content, "pb-graphql-rejected")
	rejected := runSecurityPlaybookTool(t, rejectTool, `{"action":"reject","id":"pb-graphql-rejected","reason":"duplicate"}`)
	require.False(t, rejected.IsError, rejected.Content)
	require.Contains(t, rejected.Content, "Rejected candidate pb-graphql-rejected")
	promoteRejected := runSecurityPlaybookTool(t, rejectTool, `{"action":"promote","id":"pb-graphql-rejected"}`)
	require.True(t, promoteRejected.IsError)
	require.Contains(t, promoteRejected.Content, "rejected")

	// Generation without a wired model fails clearly.
	plain := NewSecurityPlaybookTool(&mockPermissionService{}, root)
	noModel := runSecurityPlaybookTool(t, plain, `{"action":"generate","suggestion":"pb-graphql"}`)
	require.True(t, noModel.IsError)
	require.Contains(t, noModel.Content, "generation is unavailable")
	missingSuggestion := runSecurityPlaybookTool(t, tool, `{"action":"generate"}`)
	require.True(t, missingSuggestion.IsError)
	require.Contains(t, missingSuggestion.Content, "suggestion is required")
	missingRollback := runSecurityPlaybookTool(t, tool, `{"action":"rollback","id":"pb-graphql-refined"}`)
	require.True(t, missingRollback.IsError)
	require.Contains(t, missingRollback.Content, "version is required")
}

func TestSecurityPlaybookToolRejectsBadRequests(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tool := NewSecurityPlaybookTool(&mockPermissionService{}, root)

	cases := []string{
		`{"action":"bogus"}`,
		`{"action":"show"}`,
		`{"action":"show","id":"pb-missing"}`,
		`{"action":"feedback","result":"confirmed"}`,
		`{"action":"feedback","id":"pb-xss","result":"maybe"}`,
		`{"action":"feedback","id":"pb-missing","result":"confirmed"}`,
		`{"action":"save"}`,
		`{"action":"save","playbook":{"id":"pb-custom","title":"x","phase":"testing","checks":["c"]}}`,
	}
	for _, input := range cases {
		resp := runSecurityPlaybookTool(t, tool, input)
		require.True(t, resp.IsError, "input %s should be rejected: %s", input, resp.Content)
	}
}
