package debugops

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Service is the high-level debug workbench API. Every surface (CLI, agent
// tools, REST API, MCP) calls the same service so validation and evidence
// rules stay identical.
type Service struct {
	store *Store
	mu    sync.Mutex
}

// NewService returns a service rooted at a workspace directory.
func NewService(root string) *Service {
	return &Service{store: NewStore(root)}
}

// Store returns the underlying persistence store.
func (s *Service) Store() *Store { return s.store }

// Root returns the workspace root.
func (s *Service) Root() string { return s.store.Root() }

// CreateCase validates input and stores a new open bug case.
func (s *Service) CreateCase(input CaseInput) (*Case, error) {
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return nil, fmt.Errorf("title is required")
	}
	if len(title) > 240 {
		title = title[:240]
	}
	severity, err := NormalizeSeverity(input.Severity)
	if err != nil {
		return nil, err
	}
	language := NormalizeLanguage(input.Language)
	if language == "auto" {
		language = ""
	}
	duplicateOf := strings.TrimSpace(input.DuplicateOf)
	if duplicateOf != "" && !ValidCaseID(duplicateOf) {
		return nil, fmt.Errorf("duplicate_of %q is not a valid case id", duplicateOf)
	}
	errorText := boundText(Redact(strings.TrimSpace(input.Error)), MaxAnalysisInput)
	now := nowUTC()
	id := NewCaseID(timeNow())
	component := strings.TrimSpace(input.Component)
	signature := SignatureForCase(s.store.Root(), language, errorText, title, component)
	c := &Case{
		ID:           id,
		Signature:    signature,
		Title:        title,
		Summary:      boundText(strings.TrimSpace(input.Summary), 8000),
		Status:       CaseOpen,
		Severity:     severity,
		Language:     language,
		Component:    component,
		Environment:  boundText(strings.TrimSpace(input.Environment), 4000),
		Revision:     boundText(strings.TrimSpace(input.Revision), 200),
		ReproCommand: boundText(strings.TrimSpace(input.ReproCommand), 2000),
		Trigger:      boundText(strings.TrimSpace(input.Trigger), 4000),
		Expected:     boundText(strings.TrimSpace(input.Expected), 4000),
		Actual:       boundText(strings.TrimSpace(input.Actual), 4000),
		Error:        errorText,
		Tags:         normalizeTags(input.Tags),
		DuplicateOf:  duplicateOf,
		CreatedAt:    now,
		UpdatedAt:    now,
		Hypotheses:   []*Hypothesis{},
		Evidence:     []*Evidence{},
		Timeline:     []*TimelineEvent{},
		Artifacts:    []Artifact{},
		Runs:         []string{},
		Notes:        []string{},
	}
	if c.DuplicateOf != "" {
		c.Status = CaseDuplicate
		c.ClosedAt = now
	}
	c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "case_created", Summary: "Case created: " + title})
	if err := s.store.SaveCase(c); err != nil {
		return nil, err
	}
	return c, nil
}

// UpdateCase applies partial field updates to a case.
func (s *Service) UpdateCase(id string, update CaseUpdate) (*Case, error) {
	var updated *Case
	err := s.mutateCase(id, func(c *Case, now string) error {
		if update.Title != nil {
			title := strings.TrimSpace(*update.Title)
			if title == "" {
				return fmt.Errorf("title cannot be empty")
			}
			if len(title) > 240 {
				title = title[:240]
			}
			c.Title = title
		}
		if update.Summary != nil {
			c.Summary = boundText(strings.TrimSpace(*update.Summary), 8000)
		}
		if update.Status != nil {
			status, err := NormalizeCaseStatus(*update.Status)
			if err != nil {
				return err
			}
			if status == CaseDuplicate && strings.TrimSpace(c.DuplicateOf) == "" && (update.DuplicateOf == nil || strings.TrimSpace(*update.DuplicateOf) == "") {
				return fmt.Errorf("duplicate status requires duplicate_of set to another case id")
			}
			if status != c.Status {
				c.Status = status
				if IsClosedStatus(status) {
					c.ClosedAt = now
				} else {
					c.ClosedAt = ""
				}
				c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "status", Summary: "Status changed to " + status})
			}
		}
		if update.Severity != nil {
			severity, err := NormalizeSeverity(*update.Severity)
			if err != nil {
				return err
			}
			c.Severity = severity
		}
		if update.Language != nil {
			lang := NormalizeLanguage(*update.Language)
			if lang == "auto" {
				lang = ""
			}
			c.Language = lang
		}
		if update.Component != nil {
			c.Component = boundText(strings.TrimSpace(*update.Component), 240)
		}
		if update.Environment != nil {
			c.Environment = boundText(strings.TrimSpace(*update.Environment), 4000)
		}
		if update.Revision != nil {
			c.Revision = boundText(strings.TrimSpace(*update.Revision), 200)
		}
		if update.ReproCommand != nil {
			c.ReproCommand = boundText(strings.TrimSpace(*update.ReproCommand), 2000)
		}
		if update.Trigger != nil {
			c.Trigger = boundText(strings.TrimSpace(*update.Trigger), 4000)
		}
		if update.Expected != nil {
			c.Expected = boundText(strings.TrimSpace(*update.Expected), 4000)
		}
		if update.Actual != nil {
			c.Actual = boundText(strings.TrimSpace(*update.Actual), 4000)
		}
		if update.Error != nil {
			c.Error = boundText(Redact(strings.TrimSpace(*update.Error)), MaxAnalysisInput)
			c.Signature = SignatureForCase(s.store.Root(), c.Language, c.Error, c.Title, c.Component)
		}
		if update.Tags != nil {
			c.Tags = normalizeTags(*update.Tags)
		}
		if update.DuplicateOf != nil {
			dup := strings.TrimSpace(*update.DuplicateOf)
			if dup != "" && !ValidCaseID(dup) {
				return fmt.Errorf("duplicate_of %q is not a valid case id", dup)
			}
			if dup == c.ID {
				return fmt.Errorf("a case cannot be a duplicate of itself")
			}
			c.DuplicateOf = dup
		}
		if update.RelatedCases != nil {
			c.Links.RelatedCases = normalizeIDs(*update.RelatedCases)
		}
		if update.Files != nil {
			c.Links.Files = normalizeStrings(*update.Files, 200)
		}
		if update.Commits != nil {
			c.Links.Commits = normalizeStrings(*update.Commits, 200)
		}
		if update.URLs != nil {
			c.Links.URLs = normalizeStrings(*update.URLs, 100)
		}
		if update.InvestigationIDs != nil {
			c.Links.InvestigationIDs = normalizeStrings(*update.InvestigationIDs, 100)
		}
		updated = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// AddNote appends a note to the case timeline and notes list.
func (s *Service) AddNote(id, text string) (*Case, error) {
	note := strings.TrimSpace(text)
	if note == "" {
		return nil, fmt.Errorf("note text is required")
	}
	note = boundText(Redact(note), 8000)
	var updated *Case
	err := s.mutateCase(id, func(c *Case, now string) error {
		c.Notes = append(c.Notes, note)
		c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "note", Summary: note})
		updated = c
		return nil
	})
	return updated, err
}

// DeleteCase removes a case and its artifacts and runs.
func (s *Service) DeleteCase(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.DeleteCase(id)
}

// AddEvidence hashes, redacts and links an evidence record. Adding identical
// evidence is idempotent and merges hypothesis links.
func (s *Service) AddEvidence(caseID string, input EvidenceInput) (*Case, *Evidence, error) {
	if strings.TrimSpace(input.Summary) == "" && strings.TrimSpace(input.Excerpt) == "" {
		return nil, nil, fmt.Errorf("evidence requires a summary or excerpt")
	}
	kind := NormalizeEvidenceKind(input.Kind)
	summary := boundText(redactOneLine(input.Summary), 500)
	if summary == "" {
		summary = boundText(redactOneLine(firstNonEmptyLine(strings.Split(input.Excerpt, "\n"))), 500)
	}
	if summary == "" {
		summary = kind + " evidence"
	}
	excerpt := Excerpt(input.Excerpt, MaxEvidenceExcerpt)
	artifactPath := strings.TrimSpace(input.Artifact)
	var sha string
	if artifactPath != "" {
		if data, err := s.readWorkspaceArtifact(artifactPath); err == nil {
			sha = HashText(string(data))
		}
	}
	if sha == "" {
		if excerpt != "" {
			sha = HashText(excerpt)
		} else {
			sha = HashText(kind + "|" + input.Source + "|" + summary)
		}
	}
	source := boundText(redactOneLine(input.Source), 400)
	evidenceID := "E-" + shortHash(kind+"|"+source+"|"+sha, 10)
	var added *Evidence
	var updated *Case
	err := s.mutateCase(caseID, func(c *Case, now string) error {
		hypIDs, err := validateHypothesisIDs(c, input.HypothesisIDs)
		if err != nil {
			return err
		}
		for _, existing := range c.Evidence {
			if existing.ID == evidenceID {
				for _, hid := range hypIDs {
					existing.HypothesisIDs = appendUnique(existing.HypothesisIDs, hid)
					linkEvidenceToHypothesis(c, existing.ID, hid)
				}
				if existing.Summary == "" && summary != "" {
					existing.Summary = summary
				}
				added = existing
				updated = c
				return nil
			}
		}
		if len(c.Evidence) >= MaxEvidencePerCase {
			return fmt.Errorf("case already has %d evidence records; remove or consolidate old evidence", MaxEvidencePerCase)
		}
		ev := &Evidence{
			ID:            evidenceID,
			Kind:          kind,
			Source:        source,
			Summary:       summary,
			Excerpt:       excerpt,
			SHA256:        sha,
			Artifact:      artifactPath,
			RunID:         strings.TrimSpace(input.RunID),
			HypothesisIDs: hypIDs,
			CreatedAt:     now,
		}
		c.Evidence = append(c.Evidence, ev)
		for _, hid := range hypIDs {
			linkEvidenceToHypothesis(c, ev.ID, hid)
		}
		c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "evidence", Summary: "Evidence added: " + summary, EvidenceID: ev.ID})
		added = ev
		updated = c
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return updated, added, nil
}

// AddHypothesis adds an open hypothesis to a case.
func (s *Service) AddHypothesis(caseID string, input HypothesisInput) (*Case, *Hypothesis, error) {
	statement := strings.TrimSpace(input.Statement)
	if statement == "" {
		return nil, nil, fmt.Errorf("hypothesis statement is required")
	}
	statement = boundText(redactOneLine(statement), 1200)
	var added *Hypothesis
	var updated *Case
	err := s.mutateCase(caseID, func(c *Case, now string) error {
		if len(c.Hypotheses) >= MaxHypothesesPerCase {
			return fmt.Errorf("case already has %d hypotheses; limit reached", MaxHypothesesPerCase)
		}
		id := nextHypothesisID(c)
		h := &Hypothesis{
			ID:         id,
			Statement:  statement,
			Status:     HypothesisOpen,
			Prediction: boundText(redactOneLine(input.Prediction), 1000),
			TestPlan:   boundText(redactOneLine(input.TestPlan), 1500),
			CreatedAt:  now,
		}
		c.Hypotheses = append(c.Hypotheses, h)
		c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "hypothesis", Summary: fmt.Sprintf("Hypothesis %s added: %s", h.ID, statement)})
		added = h
		updated = c
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return updated, added, nil
}

// DecideHypothesis records a verdict with evidence IDs. A supported or
// refuted verdict requires at least one existing evidence ID and a summary.
func (s *Service) DecideHypothesis(caseID, hypothesisID string, decision HypothesisDecision) (*Case, *Hypothesis, error) {
	hypothesisID = strings.TrimSpace(strings.ToLower(hypothesisID))
	status, err := NormalizeHypothesisStatus(decision.Status)
	if err != nil {
		return nil, nil, err
	}
	if status == HypothesisOpen {
		// Reopening resets decision fields.
	}
	summary := boundText(redactOneLine(decision.Summary), 2000)
	if (status == HypothesisSupported || status == HypothesisRefuted) && summary == "" {
		return nil, nil, fmt.Errorf("a %s verdict requires a summary explaining the evidence", status)
	}
	var updated *Case
	var decided *Hypothesis
	err = s.mutateCase(caseID, func(c *Case, now string) error {
		h := findHypothesis(c, hypothesisID)
		if h == nil {
			return fmt.Errorf("hypothesis %q not found in case %s", hypothesisID, c.ID)
		}
		evidenceIDs := normalizeIDs(decision.EvidenceIDs)
		for _, eid := range evidenceIDs {
			if findEvidence(c, eid) == nil {
				return fmt.Errorf("evidence %q is not attached to case %s", eid, c.ID)
			}
		}
		if status == HypothesisSupported || status == HypothesisRefuted {
			if len(evidenceIDs) == 0 {
				return fmt.Errorf("a %s verdict requires at least one evidence id from this case", status)
			}
		}
		confidence := h.Confidence
		if decision.Confidence != nil {
			if *decision.Confidence < 0 || *decision.Confidence > 100 {
				return fmt.Errorf("confidence must be between 0 and 100")
			}
			confidence = *decision.Confidence
		} else if h.Confidence == 0 {
			switch status {
			case HypothesisSupported:
				confidence = 70
			case HypothesisRefuted:
				confidence = 80
			case HypothesisInconclusive:
				confidence = 30
			case HypothesisOpen:
				confidence = 0
			}
		}
		h.Status = status
		h.Confidence = confidence
		h.Summary = summary
		h.EvidenceIDs = evidenceIDs
		if status == HypothesisOpen {
			h.DecidedAt = ""
		} else {
			h.DecidedAt = now
		}
		for _, eid := range evidenceIDs {
			if ev := findEvidence(c, eid); ev != nil {
				ev.HypothesisIDs = appendUnique(ev.HypothesisIDs, h.ID)
			}
		}
		c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "hypothesis_verdict", Summary: fmt.Sprintf("Hypothesis %s %s (confidence %d)", h.ID, status, confidence)})
		decided = h
		updated = c
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return updated, decided, nil
}

// SetRootCause saves the root-cause analysis. Confirming requires case
// evidence; when evidence IDs are omitted, all current case evidence is
// linked.
func (s *Service) SetRootCause(caseID string, input RootCauseInput) (*Case, *RootCause, error) {
	summary := strings.TrimSpace(input.Summary)
	if summary == "" {
		return nil, nil, fmt.Errorf("root cause summary is required")
	}
	summary = boundText(redactOneLine(summary), 2000)
	var updated *Case
	var cause *RootCause
	err := s.mutateCase(caseID, func(c *Case, now string) error {
		evidenceIDs := normalizeIDs(input.EvidenceIDs)
		if input.Confirmed && len(evidenceIDs) == 0 {
			for _, ev := range c.Evidence {
				evidenceIDs = append(evidenceIDs, ev.ID)
			}
		}
		for _, eid := range evidenceIDs {
			if findEvidence(c, eid) == nil {
				return fmt.Errorf("evidence %q is not attached to case %s", eid, c.ID)
			}
		}
		if input.Confirmed && len(evidenceIDs) == 0 {
			return fmt.Errorf("confirming a root cause requires at least one evidence record; run analyze/repro or add evidence first")
		}
		rc := &RootCause{
			Summary:     summary,
			Mechanism:   boundText(Redact(strings.TrimSpace(input.Mechanism)), 8000),
			Category:    strings.TrimSpace(input.Category),
			File:        strings.TrimSpace(input.File),
			Line:        input.Line,
			Function:    strings.TrimSpace(input.Function),
			Commit:      strings.TrimSpace(input.Commit),
			CausalChain: normalizeStrings(input.CausalChain, 30),
			Confirmed:   input.Confirmed,
			EvidenceIDs: evidenceIDs,
			RecordedAt:  now,
		}
		if rc.Line < 0 {
			return fmt.Errorf("root cause line must be positive")
		}
		c.RootCause = rc
		if input.Confirmed && (c.Status == CaseOpen || c.Status == CaseInvestigating) {
			c.Status = CaseRootCause
			c.ClosedAt = ""
		}
		c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "root_cause", Summary: fmt.Sprintf("Root cause %s: %s", confirmationLabel(rc.Confirmed), summary)})
		cause = rc
		updated = c
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return updated, cause, nil
}

// SetFix records the proposed or applied repair.
func (s *Service) SetFix(caseID string, input FixInput) (*Case, *FixRecord, error) {
	summary := strings.TrimSpace(input.Summary)
	if summary == "" {
		return nil, nil, fmt.Errorf("fix summary is required")
	}
	var updated *Case
	var fix *FixRecord
	err := s.mutateCase(caseID, func(c *Case, now string) error {
		f := &FixRecord{
			Summary:        boundText(redactOneLine(summary), 1000),
			Description:    boundText(Redact(strings.TrimSpace(input.Description)), 8000),
			Files:          normalizeStrings(input.Files, 100),
			Commit:         strings.TrimSpace(input.Commit),
			RegressionTest: boundText(strings.TrimSpace(input.RegressionTest), 2000),
			Applied:        input.Applied,
			RecordedAt:     now,
		}
		c.Fix = f
		if input.Applied && (c.Status == CaseOpen || c.Status == CaseInvestigating || c.Status == CaseRootCause) {
			c.Status = CaseFixProposed
			c.ClosedAt = ""
		}
		c.Timeline = append(c.Timeline, &TimelineEvent{Time: now, Kind: "fix", Summary: "Fix recorded: " + f.Summary})
		fix = f
		updated = c
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return updated, fix, nil
}

// SimilarCases returns other cases sharing the case's signature.
func (s *Service) SimilarCases(caseID string, limit int) ([]CaseSummary, error) {
	c, err := s.store.LoadCase(caseID)
	if err != nil {
		return nil, err
	}
	return s.store.SimilarCases(c, limit)
}

// Overview aggregates case counts and recent diagnostic runs.
func (s *Service) Overview() (Overview, error) {
	cases, err := s.store.ListCases(MaxCasesList)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{
		Cases:          cases,
		Total:          len(cases),
		ByStatus:       map[string]int{},
		BySeverity:     map[string]int{},
		ReferenceCount: len(Topics()),
	}
	for _, c := range cases {
		out.ByStatus[c.Status]++
		out.BySeverity[c.Severity]++
	}
	runs, err := s.store.ListRuns("", 10)
	if err != nil {
		return Overview{}, err
	}
	out.RecentRuns = runs
	return out, nil
}

// FilterCases filters a case list in memory.
func FilterCases(cases []CaseSummary, status, severity, component, query string) []CaseSummary {
	status = strings.ToLower(strings.TrimSpace(status))
	severity = strings.ToLower(strings.TrimSpace(severity))
	component = strings.ToLower(strings.TrimSpace(component))
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]CaseSummary, 0, len(cases))
	for _, c := range cases {
		if status != "" && c.Status != status {
			continue
		}
		if severity != "" && c.Severity != severity {
			continue
		}
		if component != "" && !strings.Contains(strings.ToLower(c.Component), component) {
			continue
		}
		if query != "" {
			hay := strings.ToLower(strings.Join([]string{c.Title, c.ID, c.Signature, c.Component, c.Category, c.Language}, " "))
			if !strings.Contains(hay, query) {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// mutateCase loads the case under the service lock, applies fn, updates the
// timestamp and saves it.
func (s *Service) mutateCase(id string, fn func(c *Case, now string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.store.LoadCase(id)
	if err != nil {
		return err
	}
	now := nowUTC()
	if err := fn(c, now); err != nil {
		return err
	}
	c.UpdatedAt = now
	return s.store.SaveCase(c)
}

func (s *Service) readWorkspaceArtifact(rel string) ([]byte, error) {
	clean := strings.TrimSpace(rel)
	if clean == "" {
		return nil, fmt.Errorf("empty artifact path")
	}
	abs, ok := resolveInsideRoot(s.store.Root(), clean)
	if !ok {
		return nil, fmt.Errorf("artifact path is outside the workspace")
	}
	return readBoundedFile(abs, MaxArtifactBytes)
}

func validateHypothesisIDs(c *Case, ids []string) ([]string, error) {
	out := normalizeIDs(ids)
	for _, id := range out {
		if findHypothesis(c, id) == nil {
			return nil, fmt.Errorf("hypothesis %q not found in case %s", id, c.ID)
		}
	}
	return out, nil
}

func linkEvidenceToHypothesis(c *Case, evidenceID, hypothesisID string) {
	if h := findHypothesis(c, hypothesisID); h != nil {
		h.EvidenceIDs = appendUnique(h.EvidenceIDs, evidenceID)
	}
}

func findHypothesis(c *Case, id string) *Hypothesis {
	for _, h := range c.Hypotheses {
		if strings.EqualFold(h.ID, id) {
			return h
		}
	}
	return nil
}

func findEvidence(c *Case, id string) *Evidence {
	for _, ev := range c.Evidence {
		if strings.EqualFold(ev.ID, id) {
			return ev
		}
	}
	return nil
}

func nextHypothesisID(c *Case) string {
	maxN := 0
	for _, h := range c.Hypotheses {
		var n int
		if _, err := fmt.Sscanf(h.ID, "h%d", &n); err == nil && n > maxN {
			maxN = n
		}
	}
	return fmt.Sprintf("h%d", maxN+1)
}

func appendUnique(list []string, value string) []string {
	if value == "" {
		return list
	}
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func normalizeTags(tags []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		for _, part := range strings.Split(raw, ",") {
			tag := strings.TrimSpace(strings.ToLower(part))
			if tag == "" || seen[tag] || len(tag) > 40 {
				continue
			}
			seen[tag] = true
			out = append(out, tag)
			if len(out) >= 20 {
				return out
			}
		}
	}
	return out
}

func normalizeIDs(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func normalizeStrings(values []string, max int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" || seen[value] {
			continue
		}
		if len(value) > 500 {
			value = value[:500]
		}
		seen[value] = true
		out = append(out, value)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

func boundText(text string, max int) string {
	if max <= 0 || len(text) <= max {
		return text
	}
	return text[:max]
}

func confirmationLabel(confirmed bool) string {
	if confirmed {
		return "confirmed"
	}
	return "unconfirmed"
}

func sortCaseSummaries(cases []CaseSummary) {
	sort.SliceStable(cases, func(i, j int) bool { return cases[i].UpdatedAt > cases[j].UpdatedAt })
}
