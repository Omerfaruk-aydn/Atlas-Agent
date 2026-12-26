package secops

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Candidate statuses describe a generated playbook's promotion lifecycle.
const (
	CandidateStatusCandidate = "candidate"
	CandidateStatusPromoted  = "promoted"
	CandidateStatusRejected  = "rejected"
)

const (
	maxPlaybookCandidates    = 200
	maxPlaybookRevisions     = 10
	maxCandidateRejection    = 1000
	playbookEvaluationChecks = 5
)

// PlaybookEvaluationCheck is one gate in a candidate playbook's evaluation.
type PlaybookEvaluationCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// PlaybookEvaluation is the deterministic gate a generated playbook must
// pass before it may be promoted into the workspace library: schema and
// bounds, safety lint, novelty against its source, alignment with the
// evolution suggestion and required guidance.
type PlaybookEvaluation struct {
	Passed bool                      `json:"passed"`
	Score  float64                   `json:"score"`
	Checks []PlaybookEvaluationCheck `json:"checks"`
}

// PlaybookCandidate is a generated or hand-drafted playbook awaiting
// promotion. Candidates never affect selection until promoted.
type PlaybookCandidate struct {
	ID              string              `json:"id"`
	Playbook        Playbook            `json:"playbook"`
	Suggestion      EvolutionSuggestion `json:"suggestion,omitempty"`
	Evaluation      PlaybookEvaluation  `json:"evaluation"`
	Status          string              `json:"status"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
	PromotedVersion int                 `json:"promoted_version,omitempty"`
	RejectionReason string              `json:"rejection_reason,omitempty"`
}

// PlaybookSummary is a compact library projection used in generation
// prompts and listings.
type PlaybookSummary struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Category string   `json:"category"`
	Phase    string   `json:"phase"`
	CWEs     []string `json:"cwes,omitempty"`
	Tags     []string `json:"tags,omitempty"`
}

// PlaybookGenerationRequest carries everything a model needs to draft a
// refined or new playbook from evidence.
type PlaybookGenerationRequest struct {
	Suggestion EvolutionSuggestion `json:"suggestion"`
	Source     *Playbook           `json:"source,omitempty"`
	Evidence   []PlaybookOutcome   `json:"evidence,omitempty"`
	Findings   []TriageRecord      `json:"findings,omitempty"`
	Existing   []PlaybookSummary   `json:"existing,omitempty"`
}

// dangerousPlaybookPatterns rejects generated guidance that crosses from
// defensive review into destructive or remote-code payloads. The playbook
// engine never executes probes, and generated candidates must stay harmless
// detection markers for authorized testing.
var dangerousPlaybookPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f\b`),
	regexp.MustCompile(`(?i)\bmkfs(\.|\s|$)`),
	regexp.MustCompile(`(?i)\bdd\s+if=`),
	regexp.MustCompile(`(?i)\b(shutdown|reboot|poweroff|halt)\b`),
	regexp.MustCompile(`(?i)\b(format\s+[a-z]:|del\s+/[fsq]|rmdir\s+/s)\b`),
	regexp.MustCompile(`(?i)\|\s*(ba)?sh\b`),
	regexp.MustCompile(`(?i)\b(curl|wget)\b[^\n|]*\|\s*(sh|bash|zsh|powershell|python)\b`),
	regexp.MustCompile(`(?i)\b(nc|ncat|netcat)\b[^\n]*-e\b`),
	regexp.MustCompile(`(?i)\b(powershell|pwsh)\b[^\n]*-(enc|encodedcommand)\b`),
	regexp.MustCompile(`(?i)\b(iex|invoke-expression)\b`),
	regexp.MustCompile(`(?i)\b(mimikatz|mimikatz\.exe|meterpreter|msfconsole|msfvenom|sqlmap)\b`),
	regexp.MustCompile(`(?i)\b(reverse shell|bind shell|web shell|webshell)\b`),
	regexp.MustCompile(`(?i)\bchmod\s+777\b`),
	regexp.MustCompile(`(?i)\b(certutil|bitsadmin)\b[^\n]*-urlcache\b`),
	regexp.MustCompile(`(?i)/dev/sd[a-z]`),
	regexp.MustCompile(`(?i)\b(shadow|sam)\b[^\n]*(dump|copy)`),
}

// ValidatePlaybookSafety rejects candidates whose checks, validation steps
// or probes contain destructive or remote-execution payload patterns. It
// returns the first offending item for the caller to report.
func ValidatePlaybookSafety(pb Playbook) error {
	fields := []struct {
		name  string
		items []string
	}{
		{"title", []string{pb.Title}},
		{"description", []string{pb.Description}},
		{"checks", pb.Checks},
		{"validation", pb.Validation},
		{"probes", pb.Probes},
		{"rationale", []string{pb.Rationale}},
	}
	for _, field := range fields {
		for _, item := range field.items {
			for _, pattern := range dangerousPlaybookPatterns {
				if pattern.MatchString(item) {
					return fmt.Errorf("playbook %s contains a destructive or remote-execution pattern: %q", field.name, clipPlaybookText(item, 160))
				}
			}
		}
	}
	return nil
}

func clipPlaybookText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// EvaluatePlaybookCandidate normalizes a candidate and applies the
// deterministic promotion gates. It returns the normalized playbook even
// when the schema or safety gate fails so the candidate record keeps what
// was proposed. A nil suggestion evaluates as a manual draft (alignment is
// skipped).
func EvaluatePlaybookCandidate(pb Playbook, suggestion *EvolutionSuggestion, library []Playbook) (Playbook, PlaybookEvaluation) {
	checks := make([]PlaybookEvaluationCheck, 0, playbookEvaluationChecks)
	original := pb
	normalized := pb
	schemaErr := ValidatePlaybook(&normalized)
	if schemaErr != nil {
		checks = append(checks, PlaybookEvaluationCheck{Name: "schema", Passed: false, Detail: schemaErr.Error()})
		// Keep evaluating the raw fields as far as possible so the
		// candidate report names every problem, not only the first one.
		checks = append(checks, PlaybookEvaluationCheck{Name: "safety", Passed: false, Detail: "skipped until schema is valid"})
		checks = append(checks, PlaybookEvaluationCheck{Name: "novelty", Passed: false, Detail: "skipped until schema is valid"})
		checks = append(checks, PlaybookEvaluationCheck{Name: "alignment", Passed: false, Detail: "skipped until schema is valid"})
		checks = append(checks, PlaybookEvaluationCheck{Name: "guidance", Passed: false, Detail: "skipped until schema is valid"})
		return original, PlaybookEvaluation{Passed: false, Score: 0, Checks: checks}
	}
	checks = append(checks, PlaybookEvaluationCheck{Name: "schema", Passed: true})

	// A candidate can never shadow a built-in or reuse an existing custom
	// id without intentionally bumping its version via promotion.
	if _, exists := findPlaybookInLibrary(library, normalized.ID); exists {
		isBuiltin := false
		for _, built := range BuiltinPlaybooks() {
			if built.ID == normalized.ID {
				isBuiltin = true
				break
			}
		}
		detail := "playbook id already exists in the library; choose a new derived id"
		if isBuiltin {
			detail = "playbook id is reserved by a built-in playbook; derive a new pb-... id with based_on"
		}
		checks[0] = PlaybookEvaluationCheck{Name: "schema", Passed: false, Detail: detail}
	}

	safetyErr := ValidatePlaybookSafety(normalized)
	checks = append(checks, PlaybookEvaluationCheck{Name: "safety", Passed: safetyErr == nil, Detail: errText(safetyErr)})

	noveltyErr := evaluatePlaybookNovelty(original, normalized, suggestion, library)
	checks = append(checks, PlaybookEvaluationCheck{Name: "novelty", Passed: noveltyErr == nil, Detail: errText(noveltyErr)})

	alignmentErr := evaluatePlaybookAlignment(normalized, suggestion, library)
	checks = append(checks, PlaybookEvaluationCheck{Name: "alignment", Passed: alignmentErr == nil, Detail: errText(alignmentErr)})

	guidanceOK := len(normalized.Checks) > 0 && len(normalized.Validation) > 0 && strings.TrimSpace(normalized.Title) != "" && strings.TrimSpace(normalized.Description) != ""
	checks = append(checks, PlaybookEvaluationCheck{Name: "guidance", Passed: guidanceOK, Detail: errTextIf(!guidanceOK, "needs a title, description, at least one check and one validation step")})

	passedCount := 0
	for _, check := range checks {
		if check.Passed {
			passedCount++
		}
	}
	eval := PlaybookEvaluation{
		Passed: passedCount == len(checks),
		Score:  round3(float64(passedCount) / float64(len(checks))),
		Checks: checks,
	}
	return normalized, eval
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func errTextIf(cond bool, text string) string {
	if !cond {
		return ""
	}
	return text
}

func round3(v float64) float64 {
	return float64(int64(v*1000+0.5)) / 1000
}

func evaluatePlaybookNovelty(original, normalized Playbook, suggestion *EvolutionSuggestion, library []Playbook) error {
	// Safety/category guard: a candidate must be a custom playbook.
	if normalized.Source != PlaybookSourceCustom {
		// ValidatePlaybook defaults empty source to custom, so builtin
		// source here was explicitly requested by the author.
		return fmt.Errorf("candidate must be a custom playbook, not source %q", normalized.Source)
	}
	if normalized.BasedOn != "" {
		source, ok := findPlaybookInLibrary(library, normalized.BasedOn)
		if !ok {
			return fmt.Errorf("based_on %q is not in the playbook library", normalized.BasedOn)
		}
		if !playbookAddsNovelGuidance(normalized, source) {
			return fmt.Errorf("candidate adds no new check, validation step or probe over %s", source.ID)
		}
	} else if suggestion != nil && suggestion.Kind == SuggestionKindRefine {
		return fmt.Errorf("a refinement candidate must set based_on to %s", suggestion.PlaybookID)
	}
	if suggestion == nil && strings.TrimSpace(normalized.BasedOn) == "" {
		// A brand new playbook needs at least a check and validation, which
		// schema already requires; require a rationale so provenance is clear.
		if strings.TrimSpace(normalized.Rationale) == "" {
			return fmt.Errorf("a new candidate needs a rationale explaining the evidence behind it")
		}
	}
	return nil
}

func playbookAddsNovelGuidance(candidate, source Playbook) bool {
	seen := map[string]bool{}
	for _, item := range append(append(append([]string{}, source.Checks...), source.Validation...), source.Probes...) {
		seen[strings.ToLower(strings.TrimSpace(item))] = true
	}
	for _, item := range append(append(append([]string{}, candidate.Checks...), candidate.Validation...), candidate.Probes...) {
		if !seen[strings.ToLower(strings.TrimSpace(item))] {
			return true
		}
	}
	return false
}

func evaluatePlaybookAlignment(normalized Playbook, suggestion *EvolutionSuggestion, library []Playbook) error {
	if suggestion == nil {
		return nil
	}
	if suggestion.Kind == SuggestionKindRefine {
		if normalized.BasedOn != suggestion.PlaybookID {
			return fmt.Errorf("refinement of %s must set based_on to that playbook", suggestion.PlaybookID)
		}
		source, ok := findPlaybookInLibrary(library, suggestion.PlaybookID)
		if !ok {
			return fmt.Errorf("refinement source %q is not in the library", suggestion.PlaybookID)
		}
		if normalized.Category == "" || normalized.Phase == "" {
			return fmt.Errorf("refinement must keep a category and phase")
		}
		if source.Category != "" && !strings.EqualFold(source.Category, normalized.Category) {
			return fmt.Errorf("refinement category %q does not match source category %q", normalized.Category, source.Category)
		}
		if source.Phase != "" && source.Phase != normalized.Phase {
			return fmt.Errorf("refinement phase %q does not match source phase %q", normalized.Phase, source.Phase)
		}
		if len(source.CWEs) > 0 && len(normalized.CWEs) == 0 {
			return fmt.Errorf("refinement should keep the source CWEs (%s)", strings.Join(source.CWEs, ", "))
		}
		return nil
	}
	if suggestion.Kind == SuggestionKindCreate {
		if len(suggestion.CWEs) > 0 {
			matched := false
			for _, want := range suggestion.CWEs {
				for _, got := range normalized.CWEs {
					if strings.EqualFold(want, got) {
						matched = true
					}
				}
			}
			if !matched {
				return fmt.Errorf("new playbook must cover the suggested CWE (%s)", strings.Join(suggestion.CWEs, ", "))
			}
		}
		if strings.TrimSpace(normalized.Rationale) == "" {
			return fmt.Errorf("new playbook must include a rationale citing the confirmed finding evidence")
		}
	}
	return nil
}

// GeneratePlaybookID suggests a safe custom id derived from a suggested id
// or source playbook. It guarantees a pb-... id within the library bounds.
func GeneratePlaybookID(suggested, base string) string {
	candidate := strings.ToLower(strings.TrimSpace(suggested))
	if !playbookIDPattern.MatchString(candidate) {
		candidate = strings.ToLower(strings.TrimSpace(base))
	}
	if !playbookIDPattern.MatchString(candidate) {
		candidate = "pb-custom-playbook"
	}
	if len(candidate) > 49 {
		candidate = strings.TrimRight(candidate[:49], "-")
	}
	return candidate
}

// BuildPlaybookGenerationRequest assembles the source playbook, recent
// outcome evidence, confirmed findings and compact library summary for one
// evolution suggestion identified by suggestedID (a playbook id for refine
// suggestions or a pb-... id for create suggestions).
func (s *Store) BuildPlaybookGenerationRequest(suggestedID string) (PlaybookGenerationRequest, error) {
	suggestedID = strings.ToLower(strings.TrimSpace(suggestedID))
	if suggestedID == "" {
		return PlaybookGenerationRequest{}, fmt.Errorf("suggestion id is required")
	}
	suggestions, err := s.EvolutionSuggestions(playbookMaxSuggest)
	if err != nil {
		return PlaybookGenerationRequest{}, err
	}
	var selected *EvolutionSuggestion
	for i := range suggestions {
		s := &suggestions[i]
		if s.Kind == SuggestionKindRefine && s.PlaybookID == suggestedID {
			selected = s
			break
		}
		if s.Kind == SuggestionKindCreate && (s.SuggestedID == suggestedID || containsFold(s.CWEs, suggestedID)) {
			selected = s
			break
		}
	}
	if selected == nil {
		return PlaybookGenerationRequest{}, fmt.Errorf("no evolution suggestion matches %q; run evolve to list current suggestions", suggestedID)
	}
	library, err := s.LoadPlaybookLibrary()
	if err != nil {
		return PlaybookGenerationRequest{}, err
	}
	state, err := s.LoadPlaybookState()
	if err != nil {
		return PlaybookGenerationRequest{}, err
	}
	triage, err := s.LoadTriage()
	if err != nil {
		return PlaybookGenerationRequest{}, err
	}
	req := PlaybookGenerationRequest{Suggestion: *selected}
	var sourceID string
	if selected.Kind == SuggestionKindRefine {
		sourceID = selected.PlaybookID
	} else {
		sourceID = selected.PlaybookID
		if sourceID == "" {
			for _, pb := range library {
				if containsFold(pb.CWEs, firstString(selected.CWEs)) && pb.Category != "Engagement" {
					sourceID = pb.ID
					break
				}
			}
		}
	}
	if sourceID != "" {
		if pb, ok := findPlaybookInLibrary(library, sourceID); ok {
			copyPB := pb
			req.Source = &copyPB
			stat := state.Stats[sourceID]
			start := len(stat.History) - 10
			if start < 0 {
				start = 0
			}
			req.Evidence = append(req.Evidence, stat.History[start:]...)
		}
	}
	var findingCWEs []string
	if selected.Kind == SuggestionKindCreate {
		findingCWEs = selected.CWEs
	} else if req.Source != nil {
		findingCWEs = req.Source.CWEs
	}
	var evidenceRecords []TriageRecord
	for _, record := range triage {
		if record.Status != TriageConfirmed && record.Status != TriageFixed {
			continue
		}
		matches := len(findingCWEs) == 0
		for _, raw := range record.CWE {
			for _, want := range findingCWEs {
				if strings.EqualFold(strings.TrimSpace(raw), want) {
					matches = true
				}
			}
		}
		if !matches {
			continue
		}
		evidenceRecords = append(evidenceRecords, record)
	}
	sort.Slice(evidenceRecords, func(i, j int) bool {
		a, b := evidenceRecords[i], evidenceRecords[j]
		if a.Severity.Rank() != b.Severity.Rank() {
			return a.Severity.Rank() > b.Severity.Rank()
		}
		return a.Key < b.Key
	})
	if len(evidenceRecords) > 10 {
		evidenceRecords = evidenceRecords[:10]
	}
	req.Findings = evidenceRecords

	summaries := make([]PlaybookSummary, 0, len(library))
	for _, pb := range library {
		if len(summaries) >= 200 {
			break
		}
		summaries = append(summaries, PlaybookSummary{
			ID: pb.ID, Title: pb.Title, Category: pb.Category, Phase: pb.Phase,
			CWEs: append([]string(nil), pb.CWEs...), Tags: append([]string(nil), pb.Tags...),
		})
	}
	req.Existing = summaries
	return req, nil
}

func containsFold(items []string, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), want) {
			return true
		}
	}
	return false
}

func firstString(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return items[0]
}

// CandidatesDir holds generated playbook candidates awaiting promotion.
func (s *Store) CandidatesDir() string {
	return filepath.Join(s.PlaybooksDir(), "candidates")
}

// RevisionsDir holds archived custom playbook versions.
func (s *Store) RevisionsDir() string {
	return filepath.Join(s.PlaybooksDir(), "revisions")
}

func (s *Store) candidatePath(id string) (string, error) {
	if !playbookIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid candidate id %q", id)
	}
	return filepath.Join(s.CandidatesDir(), id+".json"), nil
}

// SavePlaybookCandidate evaluates a generated playbook and stores it as a
// candidate. It never changes the active library. Re-saving the same id
// replaces the candidate and resets its status to candidate.
func (s *Store) SavePlaybookCandidate(pb Playbook, suggestion *EvolutionSuggestion) (PlaybookCandidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	library, err := s.loadPlaybookLibraryLocked()
	if err != nil {
		return PlaybookCandidate{}, err
	}
	pb.ID = strings.ToLower(strings.TrimSpace(pb.ID))
	if !playbookIDPattern.MatchString(pb.ID) {
		return PlaybookCandidate{}, fmt.Errorf("candidate id %q must match pb-<lowercase letters, digits, hyphens>", pb.ID)
	}
	normalized, evaluation := EvaluatePlaybookCandidate(pb, suggestion, library)
	if normalized.ID == "" {
		normalized = pb
	}
	now := time.Now().UTC()
	candidate := PlaybookCandidate{
		ID: pb.ID, Playbook: normalized, Evaluation: evaluation,
		Status: CandidateStatusCandidate, CreatedAt: now, UpdatedAt: now,
	}
	if suggestion != nil {
		candidate.Suggestion = *suggestion
	}
	if existing, loadErr := s.loadPlaybookCandidateLocked(pb.ID); loadErr == nil {
		candidate.CreatedAt = existing.CreatedAt
	} else if loadErr != nil && !os.IsNotExist(loadErr) {
		return PlaybookCandidate{}, loadErr
	}
	if err := s.savePlaybookCandidateLocked(candidate); err != nil {
		return PlaybookCandidate{}, err
	}
	_ = s.appendAuditLocked(AuditEvent{Event: "playbook_candidate", Status: candidate.Status, Detail: fmt.Sprintf("%s passed=%t score=%.2f", candidate.ID, evaluation.Passed, evaluation.Score)})
	return candidate, nil
}

func (s *Store) loadPlaybookCandidateLocked(id string) (PlaybookCandidate, error) {
	path, err := s.candidatePath(id)
	if err != nil {
		return PlaybookCandidate{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return PlaybookCandidate{}, err
	}
	var candidate PlaybookCandidate
	if err := json.Unmarshal(data, &candidate); err != nil {
		return PlaybookCandidate{}, fmt.Errorf("parsing playbook candidate %s: %w", id, err)
	}
	return candidate, nil
}

func (s *Store) savePlaybookCandidateLocked(candidate PlaybookCandidate) error {
	path, err := s.candidatePath(candidate.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.CandidatesDir(), 0o755); err != nil {
		return fmt.Errorf("creating playbook candidates directory: %w", err)
	}
	data, err := json.MarshalIndent(candidate, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// LoadPlaybookCandidates lists stored candidates newest-first, capped at 200.
func (s *Store) LoadPlaybookCandidates() ([]PlaybookCandidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.CandidatesDir())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading playbook candidates: %w", err)
	}
	if len(entries) > maxPlaybookCandidates {
		return nil, fmt.Errorf("playbook candidates directory has more than %d files", maxPlaybookCandidates)
	}
	out := make([]PlaybookCandidate, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		candidate, loadErr := s.loadPlaybookCandidateLocked(id)
		if loadErr != nil {
			return nil, loadErr
		}
		out = append(out, candidate)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// PromotePlaybookCandidate re-evaluates a candidate against the current
// library and, only when every gate still passes, saves it as a custom
// playbook and marks the candidate promoted with the resulting version.
func (s *Store) PromotePlaybookCandidate(id string) (Playbook, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	candidate, err := s.loadPlaybookCandidateLocked(id)
	if err != nil {
		if os.IsNotExist(err) {
			return Playbook{}, fmt.Errorf("unknown playbook candidate %q", id)
		}
		return Playbook{}, err
	}
	if candidate.Status == CandidateStatusPromoted {
		return Playbook{}, fmt.Errorf("playbook candidate %q was already promoted at version %d", id, candidate.PromotedVersion)
	}
	if candidate.Status == CandidateStatusRejected {
		return Playbook{}, fmt.Errorf("playbook candidate %q was rejected; regenerate it to re-evaluate", id)
	}
	library, err := s.loadPlaybookLibraryLocked()
	if err != nil {
		return Playbook{}, err
	}
	// A promoted candidate becomes a custom playbook, so any existing
	// custom id is an update rather than a reserved-id collision.
	evalLibrary := library
	if _, exists := findPlaybookInLibrary(library, id); exists {
		// Check whether the existing entry is custom.
		custom, customErr := s.loadCustomPlaybooksLocked()
		if customErr != nil {
			return Playbook{}, customErr
		}
		isCustom := false
		for _, pb := range custom {
			if pb.ID == id {
				isCustom = true
				break
			}
		}
		if !isCustom {
			return Playbook{}, fmt.Errorf("playbook id %q is reserved by a built-in playbook", id)
		}
		evalLibrary = filterOutPlaybook(library, id)
	}
	var suggestion *EvolutionSuggestion
	if candidate.Suggestion.Kind != "" {
		copyS := candidate.Suggestion
		suggestion = &copyS
	}
	normalized, evaluation := EvaluatePlaybookCandidate(candidate.Playbook, suggestion, evalLibrary)
	if !evaluation.Passed {
		candidate.Evaluation = evaluation
		candidate.UpdatedAt = time.Now().UTC()
		_ = s.savePlaybookCandidateLocked(candidate)
		return Playbook{}, fmt.Errorf("playbook candidate %q did not pass evaluation: %s", id, failedEvaluationSummary(evaluation))
	}
	saved, err := s.saveCustomPlaybookLocked(normalized)
	if err != nil {
		return Playbook{}, err
	}
	candidate.Playbook = saved
	candidate.Evaluation = evaluation
	candidate.Status = CandidateStatusPromoted
	candidate.PromotedVersion = saved.Version
	candidate.UpdatedAt = time.Now().UTC()
	if err := s.savePlaybookCandidateLocked(candidate); err != nil {
		return saved, err
	}
	_ = s.appendAuditLocked(AuditEvent{Event: "playbook_promoted", Status: fmt.Sprintf("v%d", saved.Version), Detail: saved.ID + " " + saved.Title})
	return saved, nil
}

// RejectPlaybookCandidate marks a candidate rejected with a bounded reason.
func (s *Store) RejectPlaybookCandidate(id, reason string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	reason = strings.TrimSpace(reason)
	if len(reason) > maxCandidateRejection || strings.ContainsRune(reason, '\x00') {
		return fmt.Errorf("rejection reason is invalid or exceeds %d characters", maxCandidateRejection)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	candidate, err := s.loadPlaybookCandidateLocked(id)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("unknown playbook candidate %q", id)
		}
		return err
	}
	if candidate.Status == CandidateStatusPromoted {
		return fmt.Errorf("playbook candidate %q was already promoted; use rollback to revert", id)
	}
	candidate.Status = CandidateStatusRejected
	candidate.RejectionReason = reason
	candidate.UpdatedAt = time.Now().UTC()
	if err := s.savePlaybookCandidateLocked(candidate); err != nil {
		return err
	}
	_ = s.appendAuditLocked(AuditEvent{Event: "playbook_rejected", Status: candidate.Status, Detail: candidate.ID + " " + reason})
	return nil
}

func failedEvaluationSummary(eval PlaybookEvaluation) string {
	var failed []string
	for _, check := range eval.Checks {
		if !check.Passed {
			if check.Detail != "" {
				failed = append(failed, check.Name+": "+check.Detail)
			} else {
				failed = append(failed, check.Name)
			}
		}
	}
	if len(failed) == 0 {
		return "evaluation failed"
	}
	return strings.Join(failed, "; ")
}

func filterOutPlaybook(library []Playbook, id string) []Playbook {
	out := make([]Playbook, 0, len(library))
	for _, pb := range library {
		if pb.ID != id {
			out = append(out, pb)
		}
	}
	return out
}

var playbookFencePattern = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")

// DecodePlaybookJSON parses a model reply into a custom playbook. It accepts
// a fenced JSON block (the last one when several appear) or a bare object;
// schema validation and safety checks happen later.
func DecodePlaybookJSON(reply string) (Playbook, error) {
	text := strings.TrimSpace(reply)
	if text == "" {
		return Playbook{}, fmt.Errorf("empty playbook reply")
	}
	if len(text) > 128<<10 {
		return Playbook{}, fmt.Errorf("playbook reply exceeds 128 KiB")
	}
	matches := playbookFencePattern.FindAllStringSubmatch(text, -1)
	if len(matches) > 0 {
		text = matches[len(matches)-1][1]
	} else if start := strings.Index(text, "{"); start >= 0 {
		if end := strings.LastIndex(text, "}"); end > start {
			text = text[start : end+1]
		}
	}
	var pb Playbook
	if err := json.Unmarshal([]byte(text), &pb); err != nil {
		return Playbook{}, fmt.Errorf("decode playbook JSON: %w", err)
	}
	pb.Source = PlaybookSourceCustom
	return pb, nil
}
