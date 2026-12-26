package secops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlaybookHierarchicalContextMemoryAndHistory(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())

	_, err := store.RecordPlaybookOutcome(PlaybookOutcome{
		PlaybookID: "pb-sql-injection", Target: "https://api.example", AssetType: "api",
		Phase: PlaybookPhaseTesting, Result: PlaybookResultConfirmed,
	})
	require.NoError(t, err)
	_, err = store.RecordPlaybookOutcome(PlaybookOutcome{
		PlaybookID: "pb-sql-injection", Target: "https://api.example", AssetType: "api",
		Phase: PlaybookPhaseTesting, Result: PlaybookResultConfirmed,
	})
	require.NoError(t, err)
	for i := 0; i < 3; i++ {
		_, err = store.RecordPlaybookOutcome(PlaybookOutcome{
			PlaybookID: "pb-sql-injection", Target: "10.0.0.5:5432", AssetType: "network",
			Phase: PlaybookPhaseTesting, Result: PlaybookResultNoFinding,
		})
		require.NoError(t, err)
	}
	_, err = store.RecordPlaybookOutcome(PlaybookOutcome{
		PlaybookID: "pb-sql-injection", Result: PlaybookResultNoFinding, AssetType: "mainframe",
	})
	require.ErrorContains(t, err, "unknown asset_type")

	state, err := store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 5, state.Stats["pb-sql-injection"].Trials)
	require.Equal(t, 2, state.Stats["pb-sql-injection"].Wins)
	phaseStat := state.Contexts["phase:testing"]["pb-sql-injection"]
	require.Equal(t, 5, phaseStat.Trials)
	require.Equal(t, 2, phaseStat.Wins)
	apiStat := state.Contexts["asset:api"]["pb-sql-injection"]
	require.Equal(t, 2, apiStat.Trials)
	require.Equal(t, 2, apiStat.Wins)
	networkStat := state.Contexts["asset:network"]["pb-sql-injection"]
	require.Equal(t, 3, networkStat.Trials)
	require.Zero(t, networkStat.Wins)
	require.Equal(t, 5, state.Contexts["category:injection"]["pb-sql-injection"].Trials)

	library, err := store.LoadPlaybookLibrary()
	require.NoError(t, err)
	pb, ok := findPlaybookInLibrary(library, "pb-sql-injection")
	require.True(t, ok)

	effAPI := effectivePlaybookStat(pb, state, PlaybookSelectOptions{Phase: PlaybookPhaseTesting, AssetType: "api"})
	require.Equal(t, 5+5+2, effAPI.Trials, "global, phase and asset buckets pool")
	require.Equal(t, 2+2+2, effAPI.Wins)
	effNetwork := effectivePlaybookStat(pb, state, PlaybookSelectOptions{Phase: PlaybookPhaseTesting, AssetType: "network"})
	require.Equal(t, 5+5+3, effNetwork.Trials)
	require.Equal(t, 2+2+0, effNetwork.Wins)
	require.Less(t, effNetwork.MeanReward(), effAPI.MeanReward(), "context memory separates API from network results")

	// Selection history is opt-in and bounded.
	selections, err := store.SelectPlaybooks(PlaybookSelectOptions{Phase: PlaybookPhaseTesting, AssetType: "api", Limit: 3})
	require.NoError(t, err)
	require.Len(t, selections, 3)
	state, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Empty(t, state.Selections, "a pure selection does not write history")

	selections, err = store.SelectPlaybooks(PlaybookSelectOptions{
		Target: "https://api.example", Phase: PlaybookPhaseTesting, AssetType: "api",
		Tags: []string{"sql"}, Limit: 3, RecordHistory: true,
	})
	require.NoError(t, err)
	state, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Len(t, state.Selections, 1)
	require.Equal(t, "https://api.example", state.Selections[0].Target)
	require.Equal(t, "api", state.Selections[0].AssetType)
	require.Len(t, state.Selections[0].Selected, 3)
	for i := 0; i < maxSelectionHistory+5; i++ {
		_, err = store.SelectPlaybooks(PlaybookSelectOptions{Phase: PlaybookPhaseTesting, Limit: 1, RecordHistory: true})
		require.NoError(t, err)
	}
	state, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Len(t, state.Selections, maxSelectionHistory)
	_ = selections
}

func refinementSuggestion(t *testing.T, store *Store, playbookID string) EvolutionSuggestion {
	t.Helper()
	for i := 0; i < 3; i++ {
		_, err := store.RecordPlaybookOutcome(PlaybookOutcome{
			PlaybookID: playbookID, Result: PlaybookResultNoFinding,
			Target: "https://api.example/graphql", Note: "introspection disabled",
		})
		require.NoError(t, err)
	}
	suggestions, err := store.EvolutionSuggestions(20)
	require.NoError(t, err)
	for _, suggestion := range suggestions {
		if suggestion.Kind == SuggestionKindRefine && suggestion.PlaybookID == playbookID {
			return suggestion
		}
	}
	t.Fatalf("no refine suggestion for %s", playbookID)
	return EvolutionSuggestion{}
}

func refinedGraphQLPlaybook() Playbook {
	return Playbook{
		ID:          "pb-graphql-refined",
		Title:       "GraphQL introspection-resistant checks",
		Description: "Refinement for GraphQL endpoints where introspection is disabled.",
		Category:    "API",
		Phase:       PlaybookPhaseTesting,
		BasedOn:     "pb-graphql",
		Rationale:   "Three trials produced no findings when introspection was disabled; test field suggestions and errors.",
		Adapters:    []string{"templates", "web"},
		Tags:        []string{"graphql", "api"},
		Checks:      []string{"Try malformed queries and inspect error-based field suggestions."},
		Validation:  []string{"Confirm errors are generic and suggestions are disabled in production."},
		Probes:      []string{"{__type(name:\"Query\"){fields{name}}}"},
	}
}

func TestPlaybookCandidateEvaluationPromotionAndRevisions(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	suggestion := refinementSuggestion(t, store, "pb-graphql")

	req, err := store.BuildPlaybookGenerationRequest("pb-graphql")
	require.NoError(t, err)
	require.Equal(t, SuggestionKindRefine, req.Suggestion.Kind)
	require.NotNil(t, req.Source)
	require.Equal(t, "pb-graphql", req.Source.ID)
	require.Len(t, req.Evidence, 3)
	require.NotEmpty(t, req.Existing)
	_, err = store.BuildPlaybookGenerationRequest("pb-does-not-exist")
	require.ErrorContains(t, err, "no evolution suggestion matches")

	candidatePB := refinedGraphQLPlaybook()
	normalized, evaluation := EvaluatePlaybookCandidate(candidatePB, &suggestion, mustLibrary(t, store))
	require.True(t, evaluation.Passed, "%+v", evaluation.Checks)
	require.Equal(t, 1.0, evaluation.Score)
	require.Equal(t, "pb-graphql-refined", normalized.ID)

	candidate, err := store.SavePlaybookCandidate(candidatePB, &suggestion)
	require.NoError(t, err)
	require.Equal(t, CandidateStatusCandidate, candidate.Status)
	require.True(t, candidate.Evaluation.Passed)
	require.Equal(t, "pb-graphql", candidate.Suggestion.PlaybookID)

	// Candidates do not enter the active library until promoted.
	exists, err := store.PlaybookExists("pb-graphql-refined")
	require.NoError(t, err)
	require.False(t, exists)
	candidates, err := store.LoadPlaybookCandidates()
	require.NoError(t, err)
	require.Len(t, candidates, 1)

	saved, err := store.PromotePlaybookCandidate("pb-graphql-refined")
	require.NoError(t, err)
	require.Equal(t, "pb-graphql-refined", saved.ID)
	require.Equal(t, PlaybookSourceCustom, saved.Source)
	require.Equal(t, 1, saved.Version)
	exists, err = store.PlaybookExists("pb-graphql-refined")
	require.NoError(t, err)
	require.True(t, exists)

	candidates, err = store.LoadPlaybookCandidates()
	require.NoError(t, err)
	require.Equal(t, CandidateStatusPromoted, candidates[0].Status)
	require.Equal(t, 1, candidates[0].PromotedVersion)
	_, err = store.PromotePlaybookCandidate("pb-graphql-refined")
	require.ErrorContains(t, err, "already promoted")

	// Updating a custom playbook archives the previous version and a
	// rollback restores it as a new version.
	update := saved
	update.Checks = append(update.Checks, "Check batching and alias amplification limits.")
	updated, err := store.SaveCustomPlaybook(update)
	require.NoError(t, err)
	require.Equal(t, 2, updated.Version)
	revisions, err := store.ListPlaybookRevisions(saved.ID)
	require.NoError(t, err)
	require.Equal(t, []int{1}, revisions)

	restored, err := store.RollbackCustomPlaybook(saved.ID, 1)
	require.NoError(t, err)
	require.Equal(t, 3, restored.Version)
	require.Len(t, restored.Checks, 1, "rollback restores the v1 check list")
	revisions, err = store.ListPlaybookRevisions(saved.ID)
	require.NoError(t, err)
	require.Equal(t, []int{1, 2}, revisions)

	// A rollback itself can be rolled back.
	_, err = store.RollbackCustomPlaybook(saved.ID, 2)
	require.NoError(t, err)
	revisions, err = store.ListPlaybookRevisions(saved.ID)
	require.NoError(t, err)
	require.Equal(t, []int{1, 2, 3}, revisions)
	_, err = store.RollbackCustomPlaybook(saved.ID, 99)
	require.ErrorContains(t, err, "no archived revision")

	// Rejection blocks promotion with a stored reason.
	rejectedPB := refinedGraphQLPlaybook()
	rejectedPB.ID = "pb-graphql-rejected"
	_, err = store.SavePlaybookCandidate(rejectedPB, &suggestion)
	require.NoError(t, err)
	require.NoError(t, store.RejectPlaybookCandidate("pb-graphql-rejected", "duplicates source"))
	_, err = store.PromotePlaybookCandidate("pb-graphql-rejected")
	require.ErrorContains(t, err, "rejected")
	candidates, err = store.LoadPlaybookCandidates()
	require.NoError(t, err)
	for _, c := range candidates {
		if c.ID == "pb-graphql-rejected" {
			require.Equal(t, "duplicates source", c.RejectionReason)
		}
	}
}

func mustLibrary(t *testing.T, store *Store) []Playbook {
	t.Helper()
	library, err := store.LoadPlaybookLibrary()
	require.NoError(t, err)
	return library
}

func TestPlaybookCandidateGuardsRejectUnsafeAndUnrelatedProposals(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	suggestion := refinementSuggestion(t, store, "pb-graphql")
	library := mustLibrary(t, store)

	unsafe := refinedGraphQLPlaybook()
	unsafe.ID = "pb-unsafe"
	unsafe.Probes = []string{"discover hosts with nmap", "cleanup with rm -rf /tmp/target"}
	_, evaluation := EvaluatePlaybookCandidate(unsafe, &suggestion, library)
	require.False(t, evaluation.Passed)
	require.Contains(t, failedEvaluationSummary(evaluation), "safety")
	saved, err := store.SavePlaybookCandidate(unsafe, &suggestion)
	require.NoError(t, err)
	require.False(t, saved.Evaluation.Passed)
	_, err = store.PromotePlaybookCandidate("pb-unsafe")
	require.ErrorContains(t, err, "did not pass evaluation")

	noNovelty := refinedGraphQLPlaybook()
	noNovelty.ID = "pb-copycat"
	source, ok := findPlaybookInLibrary(library, "pb-graphql")
	require.True(t, ok)
	noNovelty.Checks = append([]string(nil), source.Checks...)
	noNovelty.Validation = append([]string(nil), source.Validation...)
	noNovelty.Probes = append([]string(nil), source.Probes...)
	_, evaluation = EvaluatePlaybookCandidate(noNovelty, &suggestion, library)
	require.False(t, evaluation.Passed)
	require.Contains(t, failedEvaluationSummary(evaluation), "novelty")

	wrongSource := refinedGraphQLPlaybook()
	wrongSource.ID = "pb-wrong-source"
	wrongSource.BasedOn = "pb-xss"
	_, evaluation = EvaluatePlaybookCandidate(wrongSource, &suggestion, library)
	require.False(t, evaluation.Passed)
	require.Contains(t, failedEvaluationSummary(evaluation), "alignment")

	unknownSource := refinedGraphQLPlaybook()
	unknownSource.ID = "pb-unknown-source"
	unknownSource.BasedOn = "pb-not-in-library"
	_, evaluation = EvaluatePlaybookCandidate(unknownSource, &suggestion, library)
	require.False(t, evaluation.Passed)
	require.Contains(t, failedEvaluationSummary(evaluation), "based_on")

	reserved := refinedGraphQLPlaybook()
	reserved.ID = "pb-xss"
	_, evaluation = EvaluatePlaybookCandidate(reserved, &suggestion, library)
	require.False(t, evaluation.Passed)
	require.Contains(t, failedEvaluationSummary(evaluation), "reserved")

	// Creation suggestion for an uncovered confirmed CWE.
	require.NoError(t, store.SaveTriageRecord(TriageRecord{
		Key: "K-999", Status: TriageConfirmed, Title: "Merge prototype pollution",
		Target: "https://api.example", Severity: SeverityHigh, CWE: []string{"CWE-999"},
	}))
	suggestions, err := store.EvolutionSuggestions(20)
	require.NoError(t, err)
	var createSuggestion *EvolutionSuggestion
	for i := range suggestions {
		if suggestions[i].Kind == SuggestionKindCreate && containsFold(suggestions[i].CWEs, "CWE-999") {
			createSuggestion = &suggestions[i]
		}
	}
	require.NotNil(t, createSuggestion)
	createReq, err := store.BuildPlaybookGenerationRequest("pb-cwe-999")
	require.NoError(t, err)
	require.Equal(t, SuggestionKindCreate, createReq.Suggestion.Kind)
	require.Len(t, createReq.Findings, 1)
	require.Equal(t, "K-999", createReq.Findings[0].Key)

	newPB := Playbook{
		ID: "pb-cwe-999", Title: "Prototype merge check", Description: "Checks recursive merge of untrusted objects.",
		Category: "Client", Phase: PlaybookPhaseTesting, Rationale: "Confirmed finding K-999.",
		Checks:     []string{"Check recursive merge rejects __proto__ keys."},
		Validation: []string{"Confirm polluted properties are ignored."},
	}
	_, evaluation = EvaluatePlaybookCandidate(newPB, createSuggestion, library)
	require.False(t, evaluation.Passed)
	require.Contains(t, failedEvaluationSummary(evaluation), "must cover the suggested CWE")
	newPB.CWEs = []string{"CWE-999"}
	_, evaluation = EvaluatePlaybookCandidate(newPB, createSuggestion, library)
	require.True(t, evaluation.Passed, "%+v", evaluation.Checks)

	// Manual drafts need a rationale and cannot shadow built-ins.
	manual := newPB
	manual.ID = "pb-custom-manual"
	manual.Rationale = ""
	_, evaluation = EvaluatePlaybookCandidate(manual, nil, library)
	require.False(t, evaluation.Passed)
	require.Contains(t, failedEvaluationSummary(evaluation), "rationale")
	manual.Rationale = "Manual review playbook for a real incident."
	_, evaluation = EvaluatePlaybookCandidate(manual, nil, library)
	require.True(t, evaluation.Passed, "%+v", evaluation.Checks)
}

func TestDecodePlaybookJSON(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(refinedGraphQLPlaybook())
	require.NoError(t, err)
	reply := "Here is the refined playbook:\n\n```json\n" + string(raw) + "\n```\n"
	pb, err := DecodePlaybookJSON(reply)
	require.NoError(t, err)
	require.Equal(t, "pb-graphql-refined", pb.ID)
	require.Equal(t, PlaybookSourceCustom, pb.Source)
	pb, err = DecodePlaybookJSON(string(raw))
	require.NoError(t, err)
	require.Equal(t, "pb-graphql-refined", pb.ID)
	_, err = DecodePlaybookJSON("```json\n{not json}\n```")
	require.ErrorContains(t, err, "decode playbook JSON")
	_, err = DecodePlaybookJSON("no json here")
	require.Error(t, err)
	_, err = DecodePlaybookJSON(strings.Repeat("x", 200<<10))
	require.ErrorContains(t, err, "exceeds")
}

func TestPlaybookRevisionsCappedAndCorruptCandidateReported(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	pb := Playbook{
		ID: "pb-versioned", Title: "Versioned", Description: "d", Category: "Custom",
		Phase: PlaybookPhaseTesting, Checks: []string{"c1"}, Validation: []string{"v1"},
	}
	saved, err := store.SaveCustomPlaybook(pb)
	require.NoError(t, err)
	for i := 2; i <= maxPlaybookRevisions+3; i++ {
		pb.Checks = []string{"check version " + strings.Repeat("x", i)}
		saved, err = store.SaveCustomPlaybook(pb)
		require.NoError(t, err)
		require.Equal(t, i, saved.Version)
	}
	revisions, err := store.ListPlaybookRevisions(pb.ID)
	require.NoError(t, err)
	require.LessOrEqual(t, len(revisions), maxPlaybookRevisions)

	require.NoError(t, os.MkdirAll(store.CandidatesDir(), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(store.CandidatesDir(), "pb-candidate.json"), []byte("{broken"), 0o644))
	_, err = store.LoadPlaybookCandidates()
	require.ErrorContains(t, err, "parsing playbook candidate")
}
