package secops

import (
	"fmt"
	"sort"
	"strings"
)

// Evolution suggestion kinds. A suggestion is advice for the operator or
// agent; nothing changes the library until SaveCustomPlaybook stores a
// validated custom playbook.
const (
	SuggestionKindCreate = "create"
	SuggestionKindRefine = "refine"
)

const (
	playbookRefineMinTrials = 3
	playbookDefaultSuggest  = 10
	playbookMaxSuggest      = 50
)

// EvolutionSuggestion is one concrete gap or underperforming playbook found
// by failure analysis over recorded outcomes and confirmed findings.
type EvolutionSuggestion struct {
	Kind        string   `json:"kind"`
	PlaybookID  string   `json:"playbook_id,omitempty"`
	SuggestedID string   `json:"suggested_id,omitempty"`
	Category    string   `json:"category,omitempty"`
	CWEs        []string `json:"cwes,omitempty"`
	Reason      string   `json:"reason"`
	Trials      int      `json:"trials,omitempty"`
	Wins        int      `json:"wins,omitempty"`
	Failures    int      `json:"failures,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
}

// EvolutionSuggestions analyzes playbook stats and triage records and
// returns concrete refinement and creation ideas. It covers the two
// recurring failure shapes: a playbook that keeps being selected without
// confirming anything, and confirmed findings whose CWE no playbook covers.
func (s *Store) EvolutionSuggestions(limit int) ([]EvolutionSuggestion, error) {
	if limit <= 0 {
		limit = playbookDefaultSuggest
	}
	if limit > playbookMaxSuggest {
		limit = playbookMaxSuggest
	}
	library, err := s.LoadPlaybookLibrary()
	if err != nil {
		return nil, err
	}
	state, err := s.LoadPlaybookState()
	if err != nil {
		return nil, err
	}
	triage, err := s.LoadTriage()
	if err != nil {
		return nil, err
	}
	var suggestions []EvolutionSuggestion

	// Refinement: playbooks with enough trials and no or very little success.
	for _, pb := range library {
		stat, ok := state.Stats[pb.ID]
		if !ok || stat.Trials < playbookRefineMinTrials {
			continue
		}
		if stat.Wins > 0 && stat.MeanReward() >= 0.25 {
			continue
		}
		reason := fmt.Sprintf("%d trials ended with %d confirmed finding(s) and %d failure(s); refine checks or validation steps",
			stat.Trials, stat.Wins, stat.Failures())
		var evidence []string
		for i := len(stat.History) - 1; i >= 0 && len(evidence) < 4; i-- {
			item := stat.History[i]
			line := item.Result
			if item.Target != "" {
				line += " on " + item.Target
			}
			if item.Note != "" {
				line += ": " + item.Note
			}
			evidence = append(evidence, line)
		}
		suggestions = append(suggestions, EvolutionSuggestion{
			Kind:       SuggestionKindRefine,
			PlaybookID: pb.ID,
			Category:   pb.Category,
			CWEs:       append([]string(nil), pb.CWEs...),
			Reason:     reason,
			Trials:     stat.Trials,
			Wins:       stat.Wins,
			Failures:   stat.Failures(),
			Evidence:   evidence,
		})
	}

	// Creation: confirmed findings whose CWE is not represented in any
	// playbook. Only confirmed or fixed records count as evidence of a real
	// weakness class worth a dedicated playbook.
	covered := map[string]bool{}
	for _, pb := range library {
		for _, cwe := range pb.CWEs {
			covered[strings.ToUpper(cwe)] = true
		}
	}
	byCWE := map[string][]TriageRecord{}
	for _, record := range triage {
		if record.Status != TriageConfirmed && record.Status != TriageFixed {
			continue
		}
		for _, raw := range record.CWE {
			cwe := strings.ToUpper(strings.TrimSpace(raw))
			if cwe == "" || covered[cwe] {
				continue
			}
			byCWE[cwe] = append(byCWE[cwe], record)
		}
	}
	cwes := make([]string, 0, len(byCWE))
	for cwe := range byCWE {
		cwes = append(cwes, cwe)
	}
	sort.Strings(cwes)
	for _, cwe := range cwes {
		records := byCWE[cwe]
		sort.Slice(records, func(i, j int) bool { return records[i].Key < records[j].Key })
		evidence := make([]string, 0, 4)
		for _, record := range records {
			if len(evidence) == 4 {
				break
			}
			line := record.Key
			if record.Title != "" {
				line += " " + record.Title
			}
			if record.Target != "" {
				line += " (" + record.Target + ")"
			}
			evidence = append(evidence, line)
		}
		category := "Uncovered"
		suggestedID := "pb-" + strings.ToLower(strings.ReplaceAll(cwe, "_", "-"))
		suggestions = append(suggestions, EvolutionSuggestion{
			Kind:        SuggestionKindCreate,
			SuggestedID: suggestedID,
			Category:    category,
			CWEs:        []string{cwe},
			Reason:      fmt.Sprintf("%d confirmed finding(s) use %s, which no playbook covers", len(records), cwe),
			Evidence:    evidence,
		})
	}

	sort.SliceStable(suggestions, func(i, j int) bool {
		a, b := suggestions[i], suggestions[j]
		if a.Kind != b.Kind {
			return suggestionRank(a.Kind) < suggestionRank(b.Kind)
		}
		if a.Kind == SuggestionKindRefine {
			af, bf := a.Failures, b.Failures
			if a.Trials > 0 {
				af = a.Failures * 100 / a.Trials
			}
			if b.Trials > 0 {
				bf = b.Failures * 100 / b.Trials
			}
			if af != bf {
				return af > bf
			}
			if a.Trials != b.Trials {
				return a.Trials > b.Trials
			}
			return a.PlaybookID < b.PlaybookID
		}
		if len(a.Evidence) != len(b.Evidence) {
			return len(a.Evidence) > len(b.Evidence)
		}
		return a.SuggestedID < b.SuggestedID
	})
	if len(suggestions) > limit {
		suggestions = suggestions[:limit]
	}
	return suggestions, nil
}

func suggestionRank(kind string) int {
	if kind == SuggestionKindCreate {
		return 0
	}
	return 1
}
