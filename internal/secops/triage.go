package secops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Validation statuses describe what a controlled re-test established.
const (
	ValidationConfirmed    = "confirmed"
	ValidationRefuted      = "refuted"
	ValidationInconclusive = "inconclusive"
)

// Validation is one controlled proof attempt attached to a triage record.
type Validation struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	Summary    string    `json:"summary"`
	Request    string    `json:"request,omitempty"`
	Response   string    `json:"response,omitempty"`
	EvidenceID string    `json:"evidence_id,omitempty"`
	Excerpt    string    `json:"excerpt,omitempty"`
	SHA256     string    `json:"sha256,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	At         time.Time `json:"at"`

	// evidence is attached transiently while the validation is recorded.
	evidence *Evidence
}

// TriageRecord is the persistent bug-bounty workflow state of one finding.
// Records are keyed by FindingKey so the same observation keeps its triage
// state across re-runs and retests.
type TriageRecord struct {
	Key            string       `json:"key"`
	RunID          string       `json:"run_id,omitempty"`
	FindingID      string       `json:"finding_id,omitempty"`
	Target         string       `json:"target,omitempty"`
	Title          string       `json:"title,omitempty"`
	Tool           string       `json:"tool,omitempty"`
	Template       string       `json:"template,omitempty"`
	Status         TriageStatus `json:"status"`
	Severity       Severity     `json:"severity,omitempty"`
	CVSS           string       `json:"cvss,omitempty"`
	CVSSScore      float64      `json:"cvss_score,omitempty"`
	CVSSRating     string       `json:"cvss_rating,omitempty"`
	CWE            []string     `json:"cwe,omitempty"`
	Impact         string       `json:"impact,omitempty"`
	Steps          string       `json:"steps,omitempty"`
	ProofOfConcept string       `json:"poc,omitempty"`
	Notes          string       `json:"notes,omitempty"`
	DuplicateOf    string       `json:"duplicate_of,omitempty"`
	FirstSeenAt    time.Time    `json:"first_seen_at,omitempty"`
	LastSeenAt     time.Time    `json:"last_seen_at,omitempty"`
	UpdatedAt      time.Time    `json:"updated_at,omitempty"`
	FirstSeenRunID string       `json:"first_seen_run_id,omitempty"`
	LastSeenRunID  string       `json:"last_seen_run_id,omitempty"`
	ResolvedRunID  string       `json:"resolved_run_id,omitempty"`
	Validations    []Validation `json:"validations,omitempty"`
	// Playbook attributes the finding to the playbook that led to it.
	// Confirming or rejecting the finding records one outcome for that
	// playbook; the credited flag prevents counting the same finding twice.
	Playbook         string `json:"playbook,omitempty"`
	PlaybookCredited bool   `json:"playbook_credited,omitempty"`
}

// TriageUpdate is the caller-supplied change applied to a triage record.
// Text fields are pointers so an explicit empty string clears the value.
type TriageUpdate struct {
	RunID          string   `json:"run_id,omitempty"`
	FindingID      string   `json:"finding_id,omitempty"`
	Key            string   `json:"key,omitempty"`
	Status         string   `json:"status,omitempty"`
	Severity       string   `json:"severity,omitempty"`
	CVSS           string   `json:"cvss,omitempty"`
	ClearCVSS      bool     `json:"clear_cvss,omitempty"`
	CWE            []string `json:"cwe,omitempty"`
	Impact         *string  `json:"impact,omitempty"`
	Steps          *string  `json:"steps,omitempty"`
	Notes          *string  `json:"notes,omitempty"`
	ProofOfConcept *string  `json:"poc,omitempty"`
	DuplicateOf    *string  `json:"duplicate_of,omitempty"`
	// Playbook attributes the finding to a playbook (empty clears).
	Playbook *string `json:"playbook,omitempty"`
}

// playbookOutcomeForTransition decides whether a triage status change earns
// a playbook outcome. The credited flag prevents counting the same finding
// twice; changing the attribution resets it.
func playbookOutcomeForTransition(record *TriageRecord, previous TriageStatus, findingKey, rejectedResult, note string) (PlaybookOutcome, bool) {
	if record == nil || record.Playbook == "" || record.PlaybookCredited {
		return PlaybookOutcome{}, false
	}
	if previous == "" {
		previous = TriageUnconfirmed
	}
	base := PlaybookOutcome{
		PlaybookID: record.Playbook,
		Target:     record.Target,
		Severity:   string(record.Severity),
		FindingKey: findingKey,
		Note:       note,
	}
	switch record.Status {
	case TriageConfirmed:
		if previous == TriageConfirmed {
			return PlaybookOutcome{}, false
		}
		base.Result = PlaybookResultConfirmed
		record.PlaybookCredited = true
		return base, true
	case TriageRejected:
		if previous != TriageUnconfirmed {
			return PlaybookOutcome{}, false
		}
		if rejectedResult == "" {
			rejectedResult = PlaybookResultFalsePositive
		}
		base.Result = rejectedResult
		record.PlaybookCredited = true
		return base, true
	default:
		return PlaybookOutcome{}, false
	}
}

// FindingKey returns the stable triage identity of a finding. MatchedAt
// fragments are dropped and the URL is lowercased so small response
// differences do not create a new identity.
func FindingKey(target string, f Finding) string {
	location := strings.ToLower(strings.TrimSpace(f.MatchedAtOrTarget()))
	if i := strings.IndexByte(location, '#'); i >= 0 {
		location = location[:i]
	}
	raw := strings.Join([]string{
		strings.ToLower(strings.TrimSpace(target)),
		strings.ToLower(strings.TrimSpace(f.Tool)),
		strings.ToLower(strings.TrimSpace(f.TemplateOrTitle())),
		strings.ToLower(strings.TrimSpace(f.Title)),
		location,
	}, "|")
	return "K-" + ShortHash(raw, 16)
}

// FindingView pairs a finding with its key and optional triage record.
type FindingView struct {
	Finding
	Key    string        `json:"key"`
	Triage *TriageRecord `json:"triage,omitempty"`
}

type triageFile struct {
	Records map[string]TriageRecord `json:"records"`
}

func (s *Store) TriagePath() string {
	return filepath.Join(s.Dir(), "triage.json")
}

// LoadTriage reads all triage records. A missing file yields an empty map.
func (s *Store) LoadTriage() (map[string]TriageRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadTriageLocked()
}

func (s *Store) loadTriageLocked() (map[string]TriageRecord, error) {
	data, err := os.ReadFile(s.TriagePath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]TriageRecord{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading security triage: %w", err)
	}
	var file triageFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parsing security triage: %w", err)
	}
	if file.Records == nil {
		file.Records = map[string]TriageRecord{}
	}
	return file.Records, nil
}

// SaveTriage writes all triage records atomically.
func (s *Store) SaveTriage(records map[string]TriageRecord) error {
	if records == nil {
		records = map[string]TriageRecord{}
	}
	data, err := json.MarshalIndent(triageFile{Records: records}, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	return writeFileAtomic(s.TriagePath(), append(data, '\n'))
}

// SaveTriageRecord inserts or replaces one record.
func (s *Store) SaveTriageRecord(record TriageRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	records, err := s.loadTriageLocked()
	if err != nil {
		return err
	}
	records[record.Key] = record
	data, marshalErr := json.MarshalIndent(triageFile{Records: records}, "", "  ")
	if marshalErr != nil {
		return marshalErr
	}
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	return writeFileAtomic(s.TriagePath(), append(data, '\n'))
}

// ListTriage returns triage records sorted by severity then recency.
func (s *Store) ListTriage() ([]TriageRecord, error) {
	records, err := s.LoadTriage()
	if err != nil {
		return nil, err
	}
	out := make([]TriageRecord, 0, len(records))
	for _, record := range records {
		out = append(out, record)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Severity.Rank() != out[j].Severity.Rank() {
			return out[i].Severity.Rank() > out[j].Severity.Rank()
		}
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// ViewFindings returns the run's findings paired with their triage records.
func (s *Store) ViewFindings(run Run) ([]FindingView, error) {
	records, err := s.LoadTriage()
	if err != nil {
		return nil, err
	}
	views := make([]FindingView, 0, len(run.Findings))
	for _, finding := range run.Findings {
		key := FindingKey(run.Target, finding)
		view := FindingView{Finding: finding, Key: key}
		if record, ok := records[key]; ok {
			copyRecord := record
			view.Triage = &copyRecord
		}
		views = append(views, view)
	}
	return views, nil
}

// EffectiveSeverity returns the triage severity override or the finding's
// original severity.
func (v FindingView) EffectiveSeverity() Severity {
	if v.Triage != nil && v.Triage.Severity.Valid() {
		return v.Triage.Severity
	}
	return v.Finding.Severity
}

// EffectiveStatus returns the triage status when present.
func (v FindingView) EffectiveStatus() string {
	if v.Triage != nil && v.Triage.Status != "" {
		return string(v.Triage.Status)
	}
	return string(v.Finding.Status)
}

// findingStatusForTriage maps a triage state onto the run finding status.
func findingStatusForTriage(status TriageStatus) FindingStatus {
	switch status {
	case TriageConfirmed:
		return StatusConfirmed
	case TriageRejected, TriageDuplicate:
		return StatusRejected
	case TriageFixed:
		return StatusFixed
	default:
		return StatusUnconfirmed
	}
}

func (s *Service) resolveFinding(runID, findingID, key string) (Run, Finding, string, error) {
	if strings.TrimSpace(runID) == "" {
		runID = "latest"
	}
	run, err := s.store.LoadRun(runID)
	if err != nil {
		return Run{}, Finding{}, "", err
	}
	key = strings.TrimSpace(key)
	if findingID == "" && key != "" {
		for _, finding := range run.Findings {
			if FindingKey(run.Target, finding) == key {
				return run, finding, key, nil
			}
		}
		return Run{}, Finding{}, "", fmt.Errorf("no finding with key %q in run %s", key, run.ID)
	}
	findingID = strings.TrimSpace(findingID)
	if findingID == "" {
		return Run{}, Finding{}, "", fmt.Errorf("finding_id or key is required")
	}
	for _, finding := range run.Findings {
		if finding.ID == findingID {
			return run, finding, FindingKey(run.Target, finding), nil
		}
	}
	return Run{}, Finding{}, "", fmt.Errorf("finding %q not found in run %s", findingID, run.ID)
}

// UpdateTriage applies a manual triage change to one finding and returns the
// stored record. It performs no outbound requests.
func (s *Service) UpdateTriage(ctx context.Context, update TriageUpdate) (TriageRecord, error) {
	if err := ctx.Err(); err != nil {
		return TriageRecord{}, err
	}
	records, err := s.store.LoadTriage()
	if err != nil {
		return TriageRecord{}, err
	}
	runID, findingID, key := update.RunID, update.FindingID, update.Key
	if (findingID == "" && key != "") && runID == "" {
		if existing, ok := records[strings.TrimSpace(key)]; ok {
			runID = existing.RunID
			if findingID == "" {
				findingID = existing.FindingID
			}
		}
	}
	run, finding, key, err := s.resolveFinding(runID, findingID, key)
	if err != nil {
		return TriageRecord{}, err
	}
	record, exists := records[key]
	now := s.runner.Now().UTC()
	if !exists {
		record = TriageRecord{
			Key:            key,
			Status:         TriageUnconfirmed,
			FirstSeenAt:    run.StartedAt,
			FirstSeenRunID: run.ID,
		}
		if record.FirstSeenAt.IsZero() {
			record.FirstSeenAt = now
		}
	}
	record.RunID = run.ID
	record.FindingID = finding.ID
	record.Target = run.Target
	record.Title = finding.Title
	record.Tool = finding.Tool
	record.Template = finding.Template
	if record.Severity == "" {
		record.Severity = finding.Severity
	}
	if len(record.CWE) == 0 {
		record.CWE = append([]string(nil), finding.CWE...)
	}
	record.LastSeenAt = run.StartedAt
	record.LastSeenRunID = run.ID
	previousStatus := record.Status
	if previousStatus == "" {
		previousStatus = TriageUnconfirmed
	}
	if update.Playbook != nil {
		pbID := strings.ToLower(strings.TrimSpace(*update.Playbook))
		if pbID != "" {
			exists, existsErr := s.store.PlaybookExists(pbID)
			if existsErr != nil {
				return TriageRecord{}, existsErr
			}
			if !exists {
				return TriageRecord{}, fmt.Errorf("unknown playbook %q", pbID)
			}
		}
		if pbID != record.Playbook {
			record.Playbook = pbID
			record.PlaybookCredited = false
			// Fresh attribution is a fresh trial: a re-attributed confirmed
			// or rejected finding credits the new playbook once.
			previousStatus = TriageUnconfirmed
		}
	}

	if raw := strings.TrimSpace(update.Status); raw != "" {
		status, statusErr := ParseTriageStatus(raw)
		if statusErr != nil {
			return TriageRecord{}, statusErr
		}
		record.Status = status
		if status == TriageConfirmed || status == TriageFixed {
			record.ResolvedRunID = ""
		}
	}
	if raw := strings.TrimSpace(update.Severity); raw != "" {
		severity, sevErr := ParseSeverity(raw)
		if sevErr != nil {
			return TriageRecord{}, sevErr
		}
		record.Severity = severity
	}
	if update.ClearCVSS {
		record.CVSS = ""
		record.CVSSScore = 0
		record.CVSSRating = ""
	}
	if raw := strings.TrimSpace(update.CVSS); raw != "" {
		result, cvssErr := ParseCVSS(raw)
		if cvssErr != nil {
			return TriageRecord{}, cvssErr
		}
		record.CVSS = result.Vector
		record.CVSSScore = result.Score
		record.CVSSRating = result.Rating
		if strings.TrimSpace(update.Severity) == "" {
			record.Severity = SeverityFromCVSS(result.Score)
		}
	}
	if len(update.CWE) > 0 {
		cleaned := make([]string, 0, len(update.CWE))
		for _, value := range update.CWE {
			value = strings.ToUpper(strings.TrimSpace(value))
			if value != "" {
				cleaned = append(cleaned, value)
			}
		}
		record.CWE = uniqueStrings(cleaned)
	}
	applyText := func(dst *string, src *string, maxLen int, label string) error {
		if src == nil {
			return nil
		}
		value := strings.TrimSpace(*src)
		if len(value) > maxLen {
			return fmt.Errorf("%s exceeds %d characters", label, maxLen)
		}
		*dst = value
		return nil
	}
	if err := applyText(&record.Impact, update.Impact, 4000, "impact"); err != nil {
		return TriageRecord{}, err
	}
	if err := applyText(&record.Steps, update.Steps, 8000, "steps"); err != nil {
		return TriageRecord{}, err
	}
	if err := applyText(&record.Notes, update.Notes, 4000, "notes"); err != nil {
		return TriageRecord{}, err
	}
	if err := applyText(&record.ProofOfConcept, update.ProofOfConcept, 8000, "poc"); err != nil {
		return TriageRecord{}, err
	}
	if err := applyText(&record.DuplicateOf, update.DuplicateOf, 256, "duplicate_of"); err != nil {
		return TriageRecord{}, err
	}
	record.UpdatedAt = now
	record.Key = key
	if record.Status == "" {
		record.Status = TriageUnconfirmed
	}
	outcome, credit := playbookOutcomeForTransition(&record, previousStatus, key, PlaybookResultFalsePositive, "manual triage "+string(record.Status))
	records[key] = record
	if err := s.store.SaveTriage(records); err != nil {
		return TriageRecord{}, err
	}
	if credit {
		if _, outcomeErr := s.store.RecordPlaybookOutcome(outcome); outcomeErr != nil {
			return TriageRecord{}, outcomeErr
		}
	}
	// Reflect the triage status on the run's finding so every existing view
	// agrees with the triage record.
	if _, err := s.store.UpdateRun(run.ID, func(r *Run) {
		for i := range r.Findings {
			if r.Findings[i].ID == finding.ID {
				r.Findings[i].Status = findingStatusForTriage(record.Status)
			}
		}
	}); err != nil {
		return TriageRecord{}, err
	}
	_ = s.store.AppendAudit(AuditEvent{
		Event: "triage", Target: record.Target, FindingKey: key, Status: string(record.Status),
		Detail: fmt.Sprintf("severity=%s playbook=%s", record.Severity, record.Playbook),
	})
	return record, nil
}
