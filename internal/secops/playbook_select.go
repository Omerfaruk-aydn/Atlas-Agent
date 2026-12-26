package secops

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

const (
	playbookUCBExploration = 1.25
	playbookDefaultLimit   = 3
	playbookMaxLimit       = 10

	playbookUntriedScore   = 1.5
	playbookAdapterBoost   = 0.15
	playbookTagBoost       = 0.04
	playbookMaxTagBoost    = 0.16
	playbookTargetBoost    = 0.03
	playbookMaxTargetBoost = 0.09
)

// PlaybookSelectOptions describes the engagement context used to rank
// playbooks. Phase narrows the library to one engagement phase; the other
// fields only add a bounded context boost so UCB exploration still works.
type PlaybookSelectOptions struct {
	Target    string   `json:"target,omitempty"`
	AssetType string   `json:"asset_type,omitempty"`
	Phase     string   `json:"phase,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Limit     int      `json:"limit,omitempty"`
	// RecordHistory appends the selection to the bounded workspace history
	// so operators can audit what was offered and when.
	RecordHistory bool `json:"record_history,omitempty"`
}

// PlaybookSelection is one ranked playbook with the components of its
// score for inspection by the agent or operator.
type PlaybookSelection struct {
	Playbook     Playbook `json:"playbook"`
	Score        float64  `json:"score"`
	MeanReward   float64  `json:"mean_reward"`
	Exploration  float64  `json:"exploration"`
	ContextBoost float64  `json:"context_boost"`
	Trials       int      `json:"trials"`
	Wins         int      `json:"wins"`
	Reason       string   `json:"reason"`
}

func preferredAdaptersForAssetType(assetType string) []string {
	switch strings.ToLower(strings.TrimSpace(assetType)) {
	case "web", "api", "":
		return []string{"browser", "crawl", "httpx", "templates", "web", "whatweb"}
	case "network":
		return []string{"dns", "nmap", "ports", "subfinder"}
	case "cloud":
		return []string{"dns", "httpx", "templates", "web"}
	case "mobile":
		return []string{"browser", "crawl", "templates", "web"}
	case "source":
		return []string{"templates", "web"}
	default:
		return []string{"templates", "web"}
	}
}

func playbookContextBoost(pb Playbook, opts PlaybookSelectOptions) float64 {
	boost := 0.0
	target := strings.ToLower(strings.TrimSpace(opts.Target))
	assetType := strings.ToLower(strings.TrimSpace(opts.AssetType))
	preferred := preferredAdaptersForAssetType(assetType)
	for _, adapter := range pb.Adapters {
		if slices.Contains(preferred, adapter) {
			boost += playbookAdapterBoost
			break
		}
	}
	tagSet := map[string]bool{}
	for _, tag := range opts.Tags {
		if tag = strings.ToLower(strings.TrimSpace(tag)); tag != "" {
			tagSet[tag] = true
		}
	}
	tagHits := 0
	for _, tag := range pb.Tags {
		if tagSet[tag] {
			tagHits++
		}
	}
	if tagHits > 0 {
		boost += math.Min(playbookMaxTagBoost, float64(tagHits)*playbookTagBoost)
	}
	if target != "" {
		targetHits := 0
		for _, tag := range pb.Tags {
			if len(tag) >= 3 && strings.Contains(target, tag) {
				targetHits++
			}
		}
		if targetHits > 0 {
			boost += math.Min(playbookMaxTargetBoost, float64(targetHits)*playbookTargetBoost)
		}
	}
	return math.Round(boost*1e6) / 1e6
}

// SelectPlaybooks ranks the workspace library for one engagement context
// using UCB1 over recorded outcomes with a bounded contextual boost. Untried
// playbooks get an optimistic score so new or evolved playbooks are tested,
// while proven playbooks keep being selected and repeatedly failing ones
// fade behind their exploration term. The result is deterministic for a
// given library, state and options.
func (s *Store) SelectPlaybooks(opts PlaybookSelectOptions) ([]PlaybookSelection, error) {
	phase, err := NormalizePlaybookPhase(opts.Phase, true)
	if err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = playbookDefaultLimit
	}
	if limit > playbookMaxLimit {
		limit = playbookMaxLimit
	}
	assetType, err := normalizePlaybookAssetType(opts.AssetType)
	if err != nil {
		return nil, err
	}
	opts.AssetType = assetType

	library, err := s.LoadPlaybookLibrary()
	if err != nil {
		return nil, err
	}
	state, err := s.LoadPlaybookState()
	if err != nil {
		return nil, err
	}
	candidates := make([]Playbook, 0, len(library))
	for _, pb := range library {
		if phase != "" && pb.Phase != phase {
			continue
		}
		candidates = append(candidates, pb)
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no playbooks match phase %q", phase)
	}
	effective := make(map[string]PlaybookStat, len(candidates))
	total := 0
	for _, pb := range candidates {
		stat := effectivePlaybookStat(pb, state, opts)
		effective[pb.ID] = stat
		total += stat.Trials
	}
	selections := make([]PlaybookSelection, 0, len(candidates))
	for _, pb := range candidates {
		stat := effective[pb.ID]
		boost := math.Round(playbookContextBoost(pb, opts)*1e6) / 1e6
		sel := PlaybookSelection{
			Playbook:     pb,
			ContextBoost: boost,
			Trials:       stat.Trials,
			Wins:         stat.Wins,
		}
		if stat.Trials == 0 {
			sel.Score = math.Round((playbookUntriedScore+boost)*1e6) / 1e6
			sel.Exploration = playbookUntriedScore
			sel.Reason = "untried playbook"
		} else {
			mean := stat.MeanReward()
			exploration := playbookUCBExploration * math.Sqrt(math.Log(float64(total)+1)/float64(stat.Trials))
			sel.MeanReward = math.Round(mean*1e6) / 1e6
			sel.Exploration = math.Round(exploration*1e6) / 1e6
			sel.Score = math.Round((mean+exploration+boost)*1e6) / 1e6
			sel.Reason = fmt.Sprintf("UCB mean %.2f + exploration %.2f over %d trial(s)", mean, exploration, stat.Trials)
		}
		selections = append(selections, sel)
	}
	sort.SliceStable(selections, func(i, j int) bool {
		if selections[i].Score != selections[j].Score {
			return selections[i].Score > selections[j].Score
		}
		if selections[i].ContextBoost != selections[j].ContextBoost {
			return selections[i].ContextBoost > selections[j].ContextBoost
		}
		return selections[i].Playbook.ID < selections[j].Playbook.ID
	})
	if len(selections) > limit {
		selections = selections[:limit]
	}
	if opts.RecordHistory {
		record := PlaybookSelectionRecord{
			Target: strings.TrimSpace(opts.Target), AssetType: assetType, Phase: phase,
			Tags: append([]string(nil), opts.Tags...),
		}
		for _, sel := range selections {
			record.Selected = append(record.Selected, sel.Playbook.ID)
		}
		if historyErr := s.recordPlaybookSelection(record); historyErr != nil {
			return nil, historyErr
		}
	}
	return selections, nil
}
