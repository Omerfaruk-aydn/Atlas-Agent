package secops

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// RetestRequest re-runs the adapter and options of an earlier run against the
// same target and compares findings by stable triage key.
type RetestRequest struct {
	RunID   string            `json:"run_id,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Cookies string            `json:"cookies,omitempty"`
	Note    string            `json:"note,omitempty"`
}

// RetestFinding is one finding in a retest comparison.
type RetestFinding struct {
	Key       string   `json:"key"`
	FindingID string   `json:"finding_id,omitempty"`
	Title     string   `json:"title"`
	Severity  Severity `json:"severity"`
	Status    string   `json:"status,omitempty"`
	Target    string   `json:"target,omitempty"`
}

// RetestResult is the comparison of a baseline run and its retest run.
type RetestResult struct {
	BaselineRunID string          `json:"baseline_run_id"`
	NewRunID      string          `json:"new_run_id"`
	Status        RunStatus       `json:"status"`
	TotalBaseline int             `json:"total_baseline"`
	TotalNew      int             `json:"total_new"`
	Resolved      []RetestFinding `json:"resolved"`
	StillPresent  []RetestFinding `json:"still_present"`
	New           []RetestFinding `json:"new"`
	Error         string          `json:"error,omitempty"`
}

// Retest executes the baseline run's adapter and options again and compares
// the findings. Confirmed findings that disappeared are marked fixed in the
// triage store; previously fixed findings that reappear are reopened.
func (s *Service) Retest(ctx context.Context, req RetestRequest) (RetestResult, error) {
	runID := strings.TrimSpace(req.RunID)
	if runID == "" {
		runID = "latest"
	}
	baseline, err := s.store.LoadRun(runID)
	if err != nil {
		return RetestResult{}, err
	}
	request := baseline.Options
	request.Adapter = baseline.Adapter
	request.Target = baseline.Target
	request.Active = baseline.Active
	if request.Headers == nil {
		request.Headers = map[string]string{}
	}
	for name, value := range req.Headers {
		request.Headers[name] = value
	}
	if req.Cookies != "" {
		request.Cookies = req.Cookies
	}
	if strings.TrimSpace(req.Note) != "" {
		request.Note = req.Note
	}
	rerun, err := s.Run(ctx, request)
	if err != nil {
		if rerun.ID != "" {
			return RetestResult{
				BaselineRunID: baseline.ID, NewRunID: rerun.ID, Status: rerun.Status,
				TotalBaseline: len(baseline.Findings), Error: rerun.Error,
				Resolved: []RetestFinding{}, StillPresent: []RetestFinding{}, New: []RetestFinding{},
			}, nil
		}
		return RetestResult{}, err
	}
	result := compareRuns(baseline, rerun)
	if err := s.applyRetestTriage(baseline, rerun, result); err != nil {
		return RetestResult{}, err
	}
	return result, nil
}

func compareRuns(baseline, rerun Run) RetestResult {
	result := RetestResult{
		BaselineRunID: baseline.ID,
		NewRunID:      rerun.ID,
		Status:        rerun.Status,
		TotalBaseline: len(baseline.Findings),
		TotalNew:      len(rerun.Findings),
		Resolved:      []RetestFinding{},
		StillPresent:  []RetestFinding{},
		New:           []RetestFinding{},
		Error:         rerun.Error,
	}
	baselineByKey := map[string]Finding{}
	baselineOrder := make([]string, 0, len(baseline.Findings))
	for _, finding := range baseline.Findings {
		key := FindingKey(baseline.Target, finding)
		if _, exists := baselineByKey[key]; !exists {
			baselineOrder = append(baselineOrder, key)
		}
		baselineByKey[key] = finding
	}
	newByKey := map[string]Finding{}
	newOrder := make([]string, 0, len(rerun.Findings))
	for _, finding := range rerun.Findings {
		key := FindingKey(rerun.Target, finding)
		if _, exists := newByKey[key]; !exists {
			newOrder = append(newOrder, key)
		}
		newByKey[key] = finding
	}
	view := func(key string, finding Finding) RetestFinding {
		return RetestFinding{
			Key: key, FindingID: finding.ID, Title: finding.Title, Severity: finding.Severity,
			Status: string(finding.Status), Target: finding.MatchedAtOrTarget(),
		}
	}
	for _, key := range baselineOrder {
		finding := baselineByKey[key]
		if _, present := newByKey[key]; present {
			result.StillPresent = append(result.StillPresent, view(key, finding))
		} else {
			result.Resolved = append(result.Resolved, view(key, finding))
		}
	}
	for _, key := range newOrder {
		if _, existed := baselineByKey[key]; !existed {
			result.New = append(result.New, view(key, newByKey[key]))
		}
	}
	sortRetestFindings := func(items []RetestFinding) {
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Severity.Rank() != items[j].Severity.Rank() {
				return items[i].Severity.Rank() > items[j].Severity.Rank()
			}
			return items[i].Title < items[j].Title
		})
	}
	sortRetestFindings(result.Resolved)
	sortRetestFindings(result.StillPresent)
	sortRetestFindings(result.New)
	return result
}

func (s *Service) applyRetestTriage(baseline, rerun Run, result RetestResult) error {
	records, err := s.store.LoadTriage()
	if err != nil {
		return err
	}
	now := s.runner.Now().UTC()
	byKey := map[string]Finding{}
	for _, finding := range rerun.Findings {
		key := FindingKey(rerun.Target, finding)
		if _, exists := byKey[key]; !exists {
			byKey[key] = finding
		}
	}
	baseByKey := map[string]Finding{}
	for _, finding := range baseline.Findings {
		key := FindingKey(baseline.Target, finding)
		if _, exists := baseByKey[key]; !exists {
			baseByKey[key] = finding
		}
	}
	changed := false
	ensure := func(key string, finding Finding) TriageRecord {
		record, exists := records[key]
		if !exists {
			record = TriageRecord{
				Key: key, Status: TriageUnconfirmed, Severity: finding.Severity,
				FirstSeenAt: rerun.StartedAt, FirstSeenRunID: rerun.ID,
				CWE: append([]string(nil), finding.CWE...),
			}
			if record.FirstSeenAt.IsZero() {
				record.FirstSeenAt = now
			}
		}
		if record.Severity == "" {
			record.Severity = finding.Severity
		}
		if len(record.CWE) == 0 {
			record.CWE = append([]string(nil), finding.CWE...)
		}
		record.RunID = rerun.ID
		record.FindingID = finding.ID
		record.Target = rerun.Target
		record.Title = finding.Title
		record.Tool = finding.Tool
		record.Template = finding.Template
		return record
	}
	for _, item := range result.Resolved {
		record, exists := records[item.Key]
		if !exists {
			continue
		}
		if record.Status == TriageConfirmed {
			record.Status = TriageFixed
			record.ResolvedRunID = rerun.ID
			record.UpdatedAt = now
			records[item.Key] = record
			changed = true
		}
	}
	for _, item := range result.StillPresent {
		finding, ok := byKey[item.Key]
		if !ok {
			continue
		}
		record := ensure(item.Key, finding)
		record.LastSeenAt = rerun.StartedAt
		record.LastSeenRunID = rerun.ID
		if record.Status == TriageFixed {
			record.Status = TriageConfirmed
			record.ResolvedRunID = ""
		}
		record.UpdatedAt = now
		records[item.Key] = record
		changed = true
	}
	for _, item := range result.New {
		finding, ok := byKey[item.Key]
		if !ok {
			continue
		}
		record := ensure(item.Key, finding)
		record.LastSeenAt = rerun.StartedAt
		record.LastSeenRunID = rerun.ID
		record.UpdatedAt = now
		records[item.Key] = record
		changed = true
	}
	if !changed {
		return nil
	}
	return s.store.SaveTriage(records)
}

// RenderRetestMarkdown formats a retest comparison for terminals and tools.
func RenderRetestMarkdown(result RetestResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Security retest %s → %s\n\n", result.BaselineRunID, result.NewRunID)
	fmt.Fprintf(&b, "- **Status:** %s\n", result.Status)
	if result.Error != "" {
		fmt.Fprintf(&b, "- **Error:** %s\n", result.Error)
	}
	fmt.Fprintf(&b, "- **Findings:** baseline %d, retest %d\n", result.TotalBaseline, result.TotalNew)
	writeSection := func(title string, items []RetestFinding) {
		fmt.Fprintf(&b, "\n## %s (%d)\n\n", title, len(items))
		if len(items) == 0 {
			b.WriteString("None.\n")
			return
		}
		for _, item := range items {
			fmt.Fprintf(&b, "- [%s] %s — %s (key %s)\n", strings.ToUpper(string(item.Severity)), item.Title, item.Target, item.Key)
		}
	}
	writeSection("Resolved (no longer observed)", result.Resolved)
	writeSection("Still present", result.StillPresent)
	writeSection("New", result.New)
	return b.String()
}
