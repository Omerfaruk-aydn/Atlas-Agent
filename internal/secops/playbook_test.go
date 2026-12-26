package secops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuiltinPlaybooksAreValidAndCoverTheLibrary(t *testing.T) {
	t.Parallel()
	playbooks := BuiltinPlaybooks()
	require.GreaterOrEqual(t, len(playbooks), len(Topics())+4, "every topic plus the engagement loop has a playbook")

	seen := map[string]bool{}
	phases := map[string]bool{}
	topicIDs := map[string]bool{}
	for _, topic := range Topics() {
		topicIDs["pb-"+topic.ID] = true
	}
	for _, pb := range playbooks {
		require.False(t, seen[pb.ID], "duplicate playbook id %s", pb.ID)
		seen[pb.ID] = true
		require.Equal(t, PlaybookSourceBuiltin, pb.Source, pb.ID)
		require.Equal(t, 1, pb.Version, pb.ID)
		// Validate a copy: the built-in library returns fresh copies.
		copyPB := pb
		require.NoError(t, ValidatePlaybook(&copyPB), "built-in playbook %s must satisfy the library contract", pb.ID)
		require.NotEmpty(t, copyPB.Checks, pb.ID)
		require.NotEmpty(t, copyPB.Validation, pb.ID)
		require.Contains(t, PlaybookPhases(), copyPB.Phase, pb.ID)
		phases[copyPB.Phase] = true
		for _, cwe := range copyPB.CWEs {
			require.True(t, playbookCWEPattern.MatchString(cwe), "%s has malformed CWE %q", pb.ID, cwe)
		}
	}
	for id := range topicIDs {
		require.True(t, seen[id], "missing playbook for topic %s", id)
	}
	for _, phase := range PlaybookPhases() {
		require.True(t, phases[phase], "no built-in playbook covers phase %s", phase)
	}
	require.Contains(t, seen, "pb-engagement-recon")
	require.Contains(t, seen, "pb-engagement-mapping")
	require.Contains(t, seen, "pb-engagement-validation")
	require.Contains(t, seen, "pb-engagement-reporting")
}

func TestCustomPlaybookValidationSaveVersionAndLoad(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())

	invalid := []Playbook{
		{ID: "bad", Title: "x", Phase: PlaybookPhaseTesting, Checks: []string{"c"}, Validation: []string{"v"}},
		{ID: "pb-sql-injection", Title: "x", Phase: PlaybookPhaseTesting, Checks: []string{"c"}, Validation: []string{"v"}},
		{ID: "pb-ok", Title: "x", Phase: "unknown", Checks: []string{"c"}, Validation: []string{"v"}},
		{ID: "pb-ok", Title: "x", Phase: PlaybookPhaseTesting, Checks: []string{"c"}},
		{ID: "pb-ok", Title: "x", Phase: PlaybookPhaseTesting, Validation: []string{"v"}},
		{ID: "pb-ok", Title: "x", Phase: PlaybookPhaseTesting, Checks: []string{"c"}, Validation: []string{"v"}, Adapters: []string{"curl"}},
		{ID: "pb-ok", Title: "x", Phase: PlaybookPhaseTesting, Checks: []string{"c"}, Validation: []string{"v"}, CWEs: []string{"CWE-89 OR 1=1"}},
		{ID: "pb-ok", Title: "x", Phase: PlaybookPhaseTesting, Checks: []string{"c"}, Validation: []string{"v"}, BasedOn: "pb-ok"},
	}
	for i, pb := range invalid {
		_, err := store.SaveCustomPlaybook(pb)
		require.Error(t, err, "invalid playbook #%d must be rejected", i)
	}

	draft := Playbook{
		ID:          "pb-custom-sqli",
		Title:       "SQL injection with stacked queries",
		Description: "Refinement for SQL injection checks when stacked query support is suspected.",
		Category:    "Injection",
		Phase:       PlaybookPhaseTesting,
		BasedOn:     "pb-sql-injection",
		Rationale:   "Three trials on a database API produced no findings without stacked-query checks.",
		Adapters:    []string{"templates", "web"},
		CWEs:        []string{"cwe-89"},
		Tags:        []string{"SQL", "database"},
		Checks:      []string{"Check stacked query handling in raw query paths."},
		Validation:  []string{"Confirm a test query is parameterized or rejected."},
		Probes:      []string{"'; SELECT 1 --"},
	}
	saved, err := store.SaveCustomPlaybook(draft)
	require.NoError(t, err)
	require.Equal(t, "pb-custom-sqli", saved.ID)
	require.Equal(t, PlaybookSourceCustom, saved.Source)
	require.Equal(t, 1, saved.Version)
	require.Equal(t, []string{"CWE-89"}, saved.CWEs)
	require.Equal(t, []string{"sql", "database"}, saved.Tags)
	require.False(t, saved.CreatedAt.IsZero())
	require.False(t, saved.UpdatedAt.IsZero())

	library, err := store.LoadPlaybookLibrary()
	require.NoError(t, err)
	found, ok := findPlaybookInLibrary(library, "pb-custom-sqli")
	require.True(t, ok)
	require.Equal(t, "SQL injection with stacked queries", found.Title)
	require.Equal(t, "pb-sql-injection", found.BasedOn)

	updated := draft
	updated.Checks = append(updated.Checks, "Check second-order query construction.")
	updated.BasedOn = ""
	time.Sleep(2 * time.Millisecond)
	saved2, err := store.SaveCustomPlaybook(updated)
	require.NoError(t, err)
	require.Equal(t, 2, saved2.Version)
	require.Equal(t, "pb-sql-injection", saved2.BasedOn, "a refinement keeps its lineage when the update omits it")
	require.Equal(t, saved.CreatedAt, saved2.CreatedAt)
	require.True(t, saved2.UpdatedAt.After(saved.UpdatedAt))
	require.Len(t, saved2.Checks, 2)

	exists, err := store.PlaybookExists("pb-custom-sqli")
	require.NoError(t, err)
	require.True(t, exists)
	exists, err = store.PlaybookExists("pb-does-not-exist")
	require.NoError(t, err)
	require.False(t, exists)
}

func TestCustomPlaybookFilesCorruptAndReservedAreReported(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	require.NoError(t, os.MkdirAll(store.CustomPlaybooksDir(), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(store.CustomPlaybooksDir(), "broken.json"), []byte("{not json"), 0o644))
	_, err := store.LoadPlaybookLibrary()
	require.ErrorContains(t, err, "parsing custom playbook")

	store2 := NewStore(t.TempDir())
	require.NoError(t, os.MkdirAll(store2.CustomPlaybooksDir(), 0o755))
	reserved := `{"id":"pb-xss","title":"override","phase":"testing","checks":["c"],"validation":["v"]}`
	require.NoError(t, os.WriteFile(filepath.Join(store2.CustomPlaybooksDir(), "pb-xss.json"), []byte(reserved), 0o644))
	_, err = store2.LoadPlaybookLibrary()
	require.ErrorContains(t, err, "reuses built-in id")
}

func TestPlaybookOutcomesAggregateAndPersist(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	_, err := store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-unknown", Result: PlaybookResultConfirmed})
	require.ErrorContains(t, err, "unknown playbook")
	_, err = store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-xss", Result: "maybe"})
	require.ErrorContains(t, err, "unknown playbook result")
	_, err = store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-xss", Result: PlaybookResultNoFinding, Phase: "bogus"})
	require.ErrorContains(t, err, "unknown playbook phase")
	_, err = store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-xss", Result: PlaybookResultNoFinding, Severity: "scary"})
	require.ErrorContains(t, err, "unknown severity")

	stat, err := store.RecordPlaybookOutcome(PlaybookOutcome{
		PlaybookID: "PB-XSS", Target: "https://app.example", Phase: PlaybookPhaseTesting,
		Result: PlaybookResultConfirmed, Severity: "high", FindingKey: "K-1", Note: "reflected in search",
	})
	require.NoError(t, err)
	require.Equal(t, "pb-xss", stat.PlaybookID)
	require.Equal(t, 1, stat.Trials)
	require.Equal(t, 1, stat.Wins)
	require.Equal(t, 1.0, stat.MeanReward())
	require.Equal(t, PlaybookResultConfirmed, stat.LastResult)
	require.Len(t, stat.History, 1)
	require.Equal(t, 1.0, stat.History[0].Reward)
	require.Equal(t, "high", stat.History[0].Severity)

	results := []string{PlaybookResultNoFinding, PlaybookResultRefuted, PlaybookResultFalsePositive, PlaybookResultNoFinding}
	for _, result := range results {
		stat, err = store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-xss", Target: "https://app.example", Result: result})
		require.NoError(t, err)
	}
	require.Equal(t, 5, stat.Trials)
	require.Equal(t, 1, stat.Wins)
	require.Equal(t, 2, stat.NoFindings)
	require.Equal(t, 1, stat.Refuted)
	require.Equal(t, 1, stat.FalsePositives)
	require.Equal(t, 4, stat.Failures())
	require.InDelta(t, 0.2, stat.MeanReward(), 1e-9)

	loaded, err := NewStore(store.Root()).LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 5, loaded.Stats["pb-xss"].Trials)
	require.Equal(t, 1, loaded.Stats["pb-xss"].Wins)
	require.NotEmpty(t, loaded.Stats["pb-xss"].History)

	// History is bounded so state stays small across long engagements.
	for i := 0; i < maxPlaybookHistory+5; i++ {
		_, err = store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-csrf", Result: PlaybookResultNoFinding})
		require.NoError(t, err)
	}
	loaded, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Len(t, loaded.Stats["pb-csrf"].History, maxPlaybookHistory)
	require.Equal(t, maxPlaybookHistory+5, loaded.Stats["pb-csrf"].Trials)
}

func TestPlaybookSelectionUsesUCBPhaseFilterAndContext(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())

	// Every playbook is untried at first; selection is deterministic and
	// honours the phase filter.
	recon, err := store.SelectPlaybooks(PlaybookSelectOptions{Phase: PlaybookPhaseRecon, Limit: 5})
	require.NoError(t, err)
	require.Len(t, recon, 1)
	require.Equal(t, "pb-engagement-recon", recon[0].Playbook.ID)
	require.Contains(t, recon[0].Reason, "untried")

	_, err = store.SelectPlaybooks(PlaybookSelectOptions{Phase: "bogus"})
	require.ErrorContains(t, err, "unknown playbook phase")
	_, err = store.SelectPlaybooks(PlaybookSelectOptions{AssetType: "mainframe"})
	require.ErrorContains(t, err, "unknown asset_type")

	// A matching tag and adapter context lifts a playbook above equal-score
	// untried playbooks: XSS ranks first for an XSS-tagged web target and
	// CSRF ranks first for a CSRF-tagged one.
	byTag, err := store.SelectPlaybooks(PlaybookSelectOptions{
		Phase: PlaybookPhaseTesting, AssetType: "web", Tags: []string{"xss"}, Limit: 10,
	})
	require.NoError(t, err)
	require.Equal(t, "pb-xss", byTag[0].Playbook.ID)
	require.InDelta(t, 0.19, byTag[0].ContextBoost, 1e-6)
	byCSRF, err := store.SelectPlaybooks(PlaybookSelectOptions{
		Phase: PlaybookPhaseTesting, AssetType: "web", Tags: []string{"csrf"}, Limit: 10,
	})
	require.NoError(t, err)
	require.Equal(t, "pb-csrf", byCSRF[0].Playbook.ID)
	require.InDelta(t, 0.19, byCSRF[0].ContextBoost, 1e-6)

	// A proven playbook earns reward and stays competitive; an untried one
	// is still explored within the limit.
	for i := 0; i < 4; i++ {
		_, err = store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-sql-injection", Result: PlaybookResultConfirmed, Target: "https://app.example"})
		require.NoError(t, err)
	}
	selected, err := store.SelectPlaybooks(PlaybookSelectOptions{Phase: PlaybookPhaseTesting, Tags: []string{"sql"}, Limit: 3})
	require.NoError(t, err)
	require.Len(t, selected, 3)
	var sawSQL, sawUntried bool
	for _, sel := range selected {
		switch sel.Playbook.ID {
		case "pb-sql-injection":
			sawSQL = true
			require.Equal(t, 4, sel.Trials)
			require.Equal(t, 4, sel.Wins)
			require.InDelta(t, 1.0, sel.MeanReward, 1e-9)
		default:
			if sel.Trials == 0 {
				sawUntried = true
			}
		}
	}
	require.True(t, sawSQL, "a winning playbook stays selected")
	require.True(t, sawUntried, "untried playbooks are still explored")

	// Repeated failures lower the mean and push a playbook behind an
	// untried one with the same context.
	for i := 0; i < 6; i++ {
		_, err = store.RecordPlaybookOutcome(PlaybookOutcome{PlaybookID: "pb-csrf", Result: PlaybookResultNoFinding, Target: "https://app.example"})
		require.NoError(t, err)
	}
	afterFail, err := store.SelectPlaybooks(PlaybookSelectOptions{Phase: PlaybookPhaseTesting, Tags: []string{"csrf"}, Limit: 10})
	require.NoError(t, err)
	for _, sel := range afterFail {
		require.NotEqual(t, "pb-csrf", sel.Playbook.ID, "a repeatedly failing playbook fades out of the top selection")
	}
	state, err := store.LoadPlaybookState()
	require.NoError(t, err)
	failed := state.Stats["pb-csrf"]
	require.Equal(t, 6, failed.Trials)
	require.Zero(t, failed.Wins)
	require.Less(t, failed.MeanReward(), 0.01)
}

func TestPlaybookEvolutionSuggestsRefineAndCreate(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())

	for i := 0; i < 3; i++ {
		_, err := store.RecordPlaybookOutcome(PlaybookOutcome{
			PlaybookID: "pb-graphql", Result: PlaybookResultNoFinding,
			Target: "https://api.example/graphql", Note: "schema introspection disabled",
		})
		require.NoError(t, err)
	}
	// Confirmed finding in a CWE class no built-in playbook covers.
	require.NoError(t, store.SaveTriageRecord(TriageRecord{
		Key: "K-uncovered", Status: TriageConfirmed, Title: "Server-side prototype merge",
		Target: "https://api.example", CWE: []string{"CWE-999"},
	}))
	// Covered CWE and non-confirmed records must not produce creation ideas.
	require.NoError(t, store.SaveTriageRecord(TriageRecord{
		Key: "K-covered", Status: TriageConfirmed, Title: "Reflected XSS",
		Target: "https://app.example", CWE: []string{"CWE-79"},
	}))
	require.NoError(t, store.SaveTriageRecord(TriageRecord{
		Key: "K-rejected", Status: TriageRejected, Title: "Rejected",
		Target: "https://app.example", CWE: []string{"CWE-888"},
	}))

	suggestions, err := store.EvolutionSuggestions(10)
	require.NoError(t, err)
	var refine, create *EvolutionSuggestion
	for i := range suggestions {
		switch suggestions[i].Kind {
		case SuggestionKindRefine:
			if suggestions[i].PlaybookID == "pb-graphql" {
				refine = &suggestions[i]
			}
		case SuggestionKindCreate:
			if len(suggestions[i].CWEs) == 1 && suggestions[i].CWEs[0] == "CWE-999" {
				create = &suggestions[i]
			}
		}
	}
	require.NotNil(t, refine, "failing playbook must have a refine suggestion")
	require.Equal(t, 3, refine.Trials)
	require.Equal(t, 3, refine.Failures)
	require.NotEmpty(t, refine.Evidence)
	require.Contains(t, refine.Reason, "0 confirmed")

	require.NotNil(t, create, "uncovered confirmed CWE must have a create suggestion")
	require.Equal(t, "pb-cwe-999", create.SuggestedID)
	require.Contains(t, create.Evidence[0], "K-uncovered")
	require.Equal(t, SuggestionKindCreate, suggestions[0].Kind, "creation suggestions rank first")
	for _, s := range suggestions {
		if s.Kind == SuggestionKindCreate {
			require.NotEqual(t, []string{"CWE-79"}, s.CWEs)
			require.NotEqual(t, []string{"CWE-888"}, s.CWEs)
		}
	}

	// Saving a custom playbook that covers CWE-999 closes the creation gap.
	_, err = store.SaveCustomPlaybook(Playbook{
		ID: "pb-cwe-999", Title: "Prototype merge check", Category: "Client", Phase: PlaybookPhaseTesting,
		BasedOn: "pb-prototype-pollution", Rationale: "Confirmed server-side merge issue.",
		CWEs: []string{"CWE-999"}, Checks: []string{"Check recursive merge of untrusted objects."},
		Validation: []string{"Confirm privileged target is ignored."},
	})
	require.NoError(t, err)
	suggestions, err = store.EvolutionSuggestions(10)
	require.NoError(t, err)
	for _, s := range suggestions {
		if s.Kind == SuggestionKindCreate {
			require.NotEqual(t, []string{"CWE-999"}, s.CWEs)
		}
	}
	// Limit is respected.
	limited, err := store.EvolutionSuggestions(1)
	require.NoError(t, err)
	require.Len(t, limited, 1)
}

func playbookTriageFixture(t *testing.T, store *Store) (Run, Finding, string) {
	t.Helper()
	now := time.Now().UTC()
	run := Run{
		ID: "run-1", Adapter: "templates", Target: "https://app.example", Status: RunCompleted,
		StartedAt: now, FinishedAt: now,
		Findings: []Finding{{
			ID: "F1", Title: "Reflected XSS in search", Severity: SeverityHigh, Status: StatusUnconfirmed,
			Tool: "templates", Template: "template:xss", Target: "https://app.example/search", CWE: []string{"CWE-79"},
		}},
	}
	require.NoError(t, store.SaveRun(run))
	finding := run.Findings[0]
	key := FindingKey(run.Target, finding)
	return run, finding, key
}

func TestTriageAttributionCreditsPlaybookOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := NewService(root)
	store := service.Store()
	_, _, _ = playbookTriageFixture(t, store)

	playbook := "pb-xss"
	record, err := service.UpdateTriage(t.Context(), TriageUpdate{
		RunID: "run-1", FindingID: "F1", Status: string(TriageConfirmed), Playbook: &playbook,
	})
	require.NoError(t, err)
	require.Equal(t, "pb-xss", record.Playbook)
	require.True(t, record.PlaybookCredited)

	state, err := store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-xss"].Trials)
	require.Equal(t, 1, state.Stats["pb-xss"].Wins)

	// Re-saving the same confirmed status must not count another trial.
	_, err = service.UpdateTriage(t.Context(), TriageUpdate{RunID: "run-1", FindingID: "F1", Status: string(TriageConfirmed)})
	require.NoError(t, err)
	state, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-xss"].Trials)

	// Re-attributing to another playbook resets credit and records the new one.
	other := "pb-sql-injection"
	record, err = service.UpdateTriage(t.Context(), TriageUpdate{RunID: "run-1", FindingID: "F1", Playbook: &other})
	require.NoError(t, err)
	require.Equal(t, "pb-sql-injection", record.Playbook)
	state, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-sql-injection"].Trials)
	require.Equal(t, 1, state.Stats["pb-sql-injection"].Wins)

	_, err = service.UpdateTriage(t.Context(), TriageUpdate{
		RunID: "run-1", FindingID: "F1", Playbook: stringPtr("pb-unknown-playbook"),
	})
	require.ErrorContains(t, err, "unknown playbook")
}

func TestTriageRejectionCreditsFalsePositive(t *testing.T) {
	t.Parallel()
	service := NewService(t.TempDir())
	store := service.Store()
	_, _, key := playbookTriageFixture(t, store)
	playbook := "pb-xss"
	record, err := service.UpdateTriage(t.Context(), TriageUpdate{
		RunID: "run-1", Key: key, Status: string(TriageRejected), Playbook: &playbook,
	})
	require.NoError(t, err)
	require.True(t, record.PlaybookCredited)
	state, err := store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-xss"].Trials)
	require.Equal(t, 1, state.Stats["pb-xss"].FalsePositives)
	require.Zero(t, state.Stats["pb-xss"].Wins)
}

func TestValidationRecordsPlaybookOutcome(t *testing.T) {
	t.Parallel()
	service := NewService(t.TempDir())
	store := service.Store()
	run, finding, key := playbookTriageFixture(t, store)
	require.NoError(t, store.SaveTriageRecord(TriageRecord{
		Key: key, RunID: run.ID, FindingID: finding.ID, Target: run.Target,
		Title: finding.Title, Status: TriageUnconfirmed, Severity: finding.Severity,
		CWE: finding.CWE, Playbook: "pb-xss",
	}))

	_, err := service.recordValidation(run, finding, key, Validation{
		ID: "V1", Kind: "request", Status: ValidationConfirmed, Summary: "payload reflected",
		At: time.Now().UTC(),
	})
	require.NoError(t, err)
	state, err := store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-xss"].Trials)
	require.Equal(t, 1, state.Stats["pb-xss"].Wins)

	// A second validation on the same credited finding must not double count.
	_, err = service.recordValidation(run, finding, key, Validation{
		ID: "V2", Kind: "request", Status: ValidationConfirmed, Summary: "still reflected",
		At: time.Now().UTC(),
	})
	require.NoError(t, err)
	state, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-xss"].Trials)

	// A refuted validation on a fresh attributed finding records a failure.
	other := Run{
		ID: "run-2", Adapter: "templates", Target: "https://app.example", Status: RunCompleted,
		StartedAt: time.Now().UTC(),
		Findings: []Finding{{
			ID: "F2", Title: "Possible SSRF", Severity: SeverityMedium, Status: StatusUnconfirmed,
			Tool: "templates", Template: "template:ssrf", Target: "https://app.example/fetch", CWE: []string{"CWE-918"},
		}},
	}
	require.NoError(t, store.SaveRun(other))
	otherFinding := other.Findings[0]
	otherKey := FindingKey(other.Target, otherFinding)
	require.NoError(t, store.SaveTriageRecord(TriageRecord{
		Key: otherKey, RunID: other.ID, FindingID: otherFinding.ID, Target: other.Target,
		Title: otherFinding.Title, Status: TriageUnconfirmed, Severity: otherFinding.Severity,
		CWE: otherFinding.CWE, Playbook: "pb-ssrf",
	}))
	_, err = service.recordValidation(other, otherFinding, otherKey, Validation{
		ID: "V3", Kind: "request", Status: ValidationRefuted, Summary: "blocked internal url",
		At: time.Now().UTC(),
	})
	require.NoError(t, err)
	state, err = store.LoadPlaybookState()
	require.NoError(t, err)
	require.Equal(t, 1, state.Stats["pb-ssrf"].Trials)
	require.Equal(t, 1, state.Stats["pb-ssrf"].Refuted)
	require.Zero(t, state.Stats["pb-ssrf"].Wins)
}

func TestPlaybookStateCorruptReturnsError(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	require.NoError(t, os.MkdirAll(store.PlaybooksDir(), 0o755))
	require.NoError(t, os.WriteFile(store.PlaybookStatePath(), []byte("not json"), 0o644))
	_, err := store.LoadPlaybookState()
	require.ErrorContains(t, err, "parsing playbook state")
	_, err = store.SelectPlaybooks(PlaybookSelectOptions{})
	require.Error(t, err)
}

// Ensure the outcome result names are the documented set.
func TestPlaybookResultNames(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"confirmed", "no_finding", "refuted", "false_positive"} {
		got, err := ParsePlaybookResult(" " + strings.ToUpper(raw) + " ")
		require.NoError(t, err)
		require.Equal(t, raw, got)
	}
}
