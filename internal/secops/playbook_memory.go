package secops

import (
	"fmt"
	"strings"
	"time"
)

// normalizePlaybookAssetType validates an optional asset-type context used
// for hierarchical outcome memory and selection.
func normalizePlaybookAssetType(raw string) (string, error) {
	assetType := strings.ToLower(strings.TrimSpace(raw))
	switch assetType {
	case "", "web", "api", "mobile", "source", "network", "cloud", "other":
		return assetType, nil
	default:
		return "", fmt.Errorf("unknown asset_type %q (use web, api, mobile, source, network, cloud or other)", raw)
	}
}

// playbookContextBuckets lists the hierarchical memory buckets an outcome
// contributes to besides the global playbook stat.
func playbookContextBuckets(pb Playbook, outcome PlaybookOutcome) []string {
	buckets := make([]string, 0, 3)
	if outcome.Phase != "" {
		buckets = append(buckets, "phase:"+outcome.Phase)
	}
	if outcome.AssetType != "" {
		buckets = append(buckets, "asset:"+outcome.AssetType)
	}
	if category := strings.ToLower(strings.TrimSpace(pb.Category)); category != "" {
		buckets = append(buckets, "category:"+category)
	}
	return buckets
}

// playbookContextBucketsForSelection lists the buckets relevant to one
// selection call for a playbook. Category buckets are stored for reporting
// and evolution, but selection only pools phase and asset-type contexts:
// category is intrinsic to the playbook and pooling it would double-count
// every global trial.
func playbookContextBucketsForSelection(pb Playbook, opts PlaybookSelectOptions) []string {
	buckets := make([]string, 0, 2)
	if phase := strings.ToLower(strings.TrimSpace(opts.Phase)); phase != "" {
		buckets = append(buckets, "phase:"+phase)
	}
	if assetType := strings.ToLower(strings.TrimSpace(opts.AssetType)); assetType != "" {
		buckets = append(buckets, "asset:"+assetType)
	}
	return buckets
}

func applyPlaybookOutcome(stat *PlaybookStat, outcome PlaybookOutcome, now time.Time) {
	stat.PlaybookID = outcome.PlaybookID
	stat.Trials++
	stat.Reward += outcome.Reward
	stat.LastResult = outcome.Result
	stat.LastPlayedAt = now
	switch outcome.Result {
	case PlaybookResultConfirmed:
		stat.Wins++
	case PlaybookResultNoFinding:
		stat.NoFindings++
	case PlaybookResultRefuted:
		stat.Refuted++
	case PlaybookResultFalsePositive:
		stat.FalsePositives++
	}
	stat.History = append(stat.History, outcome)
	if len(stat.History) > maxPlaybookHistory {
		stat.History = stat.History[len(stat.History)-maxPlaybookHistory:]
	}
}

// effectivePlaybookStat pools the global stats with every matching context
// bucket. Context outcomes therefore count twice when the context matches,
// which makes a playbook with a strong API record outrank a generalist on an
// API engagement while the global record still provides a prior.
func effectivePlaybookStat(pb Playbook, state PlaybookState, opts PlaybookSelectOptions) PlaybookStat {
	eff := state.Stats[pb.ID]
	for _, bucket := range playbookContextBucketsForSelection(pb, opts) {
		ctxStat, ok := state.Contexts[bucket][pb.ID]
		if !ok || ctxStat.Trials == 0 {
			continue
		}
		eff.Trials += ctxStat.Trials
		eff.Wins += ctxStat.Wins
		eff.NoFindings += ctxStat.NoFindings
		eff.Refuted += ctxStat.Refuted
		eff.FalsePositives += ctxStat.FalsePositives
		eff.Reward += ctxStat.Reward
		if ctxStat.LastPlayedAt.After(eff.LastPlayedAt) {
			eff.LastPlayedAt = ctxStat.LastPlayedAt
			eff.LastResult = ctxStat.LastResult
		}
	}
	return eff
}

// recordPlaybookSelection appends a bounded selection history entry.
func (s *Store) recordPlaybookSelection(record PlaybookSelectionRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadPlaybookStateLocked()
	if err != nil {
		return err
	}
	if record.At.IsZero() {
		record.At = time.Now().UTC()
	}
	state.Selections = append(state.Selections, record)
	if len(state.Selections) > maxSelectionHistory {
		state.Selections = state.Selections[len(state.Selections)-maxSelectionHistory:]
	}
	state.UpdatedAt = record.At
	return s.savePlaybookStateLocked(state)
}
