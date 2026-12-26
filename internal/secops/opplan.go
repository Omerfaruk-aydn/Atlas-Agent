package secops

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	opplanVersion = 1

	OpplanStatusDraft     = "draft"
	OpplanStatusActive    = "active"
	OpplanStatusCompleted = "completed"

	ObjectiveStatusPending = "pending"
	ObjectiveStatusActive  = "active"
	ObjectiveStatusDone    = "done"
	ObjectiveStatusBlocked = "blocked"
	ObjectiveStatusSkipped = "skipped"

	maxOpplanObjectives = 40
	maxOpplanEvidence   = 10
	maxOpplanNote       = 500
)

// ErrOpplanMissing is returned when the workspace has no engagement plan.
var ErrOpplanMissing = errors.New("no engagement plan recorded; build one with security_opplan or security_results")

// RoE records the rules of engagement the plan was built from. It mirrors
// the workspace scope and program authorization reference.
type RoE struct {
	Authorized  bool      `json:"authorized"`
	Reference   string    `json:"reference,omitempty"`
	AllowActive bool      `json:"allow_active"`
	RateLimit   int       `json:"rate_limit,omitempty"`
	ExpiresAt   time.Time `json:"expires_at,omitempty"`
}

// Valid reports whether the authorization window allows active work now.
func (r RoE) Valid(now time.Time) bool {
	if !r.Authorized {
		return false
	}
	if !r.ExpiresAt.IsZero() && now.After(r.ExpiresAt) {
		return false
	}
	return true
}

// OpplanObjective is one concrete step in the engagement loop.
type OpplanObjective struct {
	ID          string   `json:"id"`
	Phase       string   `json:"phase"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Status      string   `json:"status"`
	PlaybookID  string   `json:"playbook_id,omitempty"`
	Target      string   `json:"target,omitempty"`
	Adapters    []string `json:"adapters,omitempty"`
	DependsOn   []string `json:"depends_on,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
	// Manual marks an objective whose status is owned by the operator or
	// agent rather than recomputed from workspace evidence on refresh.
	Manual      bool      `json:"manual,omitempty"`
	CompletedAt time.Time `json:"completed_at,omitempty"`
}

// OpplanNextAction is the compact next-step projection for an agent.
type OpplanNextAction struct {
	ObjectiveID string   `json:"objective_id"`
	Phase       string   `json:"phase"`
	Title       string   `json:"title"`
	Target      string   `json:"target,omitempty"`
	PlaybookID  string   `json:"playbook_id,omitempty"`
	Adapters    []string `json:"adapters,omitempty"`
	Reason      string   `json:"reason,omitempty"`
}

// OpplanProgress is the derived progress summary of an engagement plan.
type OpplanProgress struct {
	CurrentPhase string             `json:"current_phase,omitempty"`
	Completed    int                `json:"completed"`
	Total        int                `json:"total"`
	Blocked      int                `json:"blocked"`
	Next         []OpplanNextAction `json:"next,omitempty"`
	Warnings     []string           `json:"warnings,omitempty"`
}

// Opplan is the persistent engagement plan: authorized scope summary,
// phase-ordered objectives linked to playbooks and evidence, and derived
// progress. It is the Atlas counterpart of an attack-surface operation plan.
type Opplan struct {
	Version    int               `json:"version"`
	Goal       string            `json:"goal,omitempty"`
	Status     string            `json:"status"`
	RoE        RoE               `json:"roe"`
	Objectives []OpplanObjective `json:"objectives"`
	Progress   OpplanProgress    `json:"progress,omitempty"`
	CreatedAt  time.Time         `json:"created_at,omitempty"`
	UpdatedAt  time.Time         `json:"updated_at,omitempty"`
}

// OpplanPath returns the file holding the engagement plan.
func (s *Store) OpplanPath() string {
	return filepath.Join(s.Dir(), "opplan.json")
}

// LoadOpplan reads the stored plan. A missing file returns ErrOpplanMissing.
func (s *Store) LoadOpplan() (Opplan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadOpplanLocked()
}

func (s *Store) loadOpplanLocked() (Opplan, error) {
	data, err := os.ReadFile(s.OpplanPath())
	if errors.Is(err, os.ErrNotExist) {
		return Opplan{}, ErrOpplanMissing
	}
	if err != nil {
		return Opplan{}, fmt.Errorf("reading engagement plan: %w", err)
	}
	var plan Opplan
	if err := json.Unmarshal(data, &plan); err != nil {
		return Opplan{}, fmt.Errorf("parsing engagement plan: %w", err)
	}
	if plan.Version <= 0 {
		plan.Version = opplanVersion
	}
	return plan, nil
}

func (s *Store) saveOpplan(plan Opplan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan.Version = opplanVersion
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.OpplanPath(), append(data, '\n'))
}

// EnsureOpplan returns the stored plan or builds one from the current scope,
// program, runs, triage, graph and playbook state when none exists yet.
func (s *Store) EnsureOpplan(goal string) (Opplan, error) {
	plan, err := s.LoadOpplan()
	if err == nil {
		return plan, nil
	}
	if !errors.Is(err, ErrOpplanMissing) {
		return Opplan{}, err
	}
	return s.BuildOpplan(goal)
}

type opplanFindingState struct {
	untriaged   int
	unconfirmed int
	confirmed   int
	total       int
}

func (s *Store) opplanFindings(runs []RunSummary, triage map[string]TriageRecord) (opplanFindingState, error) {
	var out opplanFindingState
	for _, summary := range runs {
		if summary.Findings == 0 {
			continue
		}
		run, err := s.LoadRun(summary.ID)
		if err != nil {
			return out, err
		}
		for _, finding := range run.Findings {
			out.total++
			key := FindingKey(run.Target, finding)
			if _, ok := triage[key]; !ok {
				out.untriaged++
			}
		}
	}
	for _, record := range triage {
		switch record.Status {
		case TriageConfirmed, TriageFixed:
			out.confirmed++
		case TriageUnconfirmed:
			out.unconfirmed++
		}
	}
	return out, nil
}

// BuildOpplan creates and persists a fresh engagement plan from the current
// workspace state. Existing manual objective statuses are replaced.
func (s *Store) BuildOpplan(goal string) (Opplan, error) {
	scope, err := s.LoadScope()
	if err != nil {
		return Opplan{}, err
	}
	program, err := s.LoadProgram()
	if err != nil {
		return Opplan{}, err
	}
	runs, err := s.ListRuns(50)
	if err != nil {
		return Opplan{}, err
	}
	triage, err := s.LoadTriage()
	if err != nil {
		return Opplan{}, err
	}
	state, err := s.LoadPlaybookState()
	if err != nil {
		return Opplan{}, err
	}
	now := time.Now().UTC()
	primaryTarget := ""
	if len(scope.Targets) > 0 {
		primaryTarget = scope.Targets[0]
	}
	primaryAssetType := "web"
	for _, asset := range program.InScope {
		if primaryTarget == "" || strings.EqualFold(asset.Target, primaryTarget) {
			if asset.Type != "" {
				primaryAssetType = asset.Type
			}
			if primaryTarget == "" {
				primaryTarget = asset.Target
			}
			break
		}
	}
	plan := Opplan{
		Version:   opplanVersion,
		Goal:      strings.TrimSpace(goal),
		Status:    OpplanStatusDraft,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if plan.Goal == "" {
		if program.Name != "" {
			plan.Goal = "Security assessment of " + program.Name
		} else {
			plan.Goal = "Authorized security assessment"
		}
	}
	reference := strings.TrimSpace(scope.Note)
	if reference == "" {
		reference = strings.TrimSpace(program.Policy)
	}
	if reference == "" {
		reference = strings.TrimSpace(program.Handle)
	}
	rateLimit := scope.RateLimit
	if rateLimit == 0 {
		rateLimit = program.RateLimit
	}
	plan.RoE = RoE{
		Authorized:  len(scope.Targets) > 0 && reference != "",
		Reference:   reference,
		AllowActive: scope.AllowActive,
		RateLimit:   rateLimit,
		ExpiresAt:   scope.ExpiresAt,
	}

	objectives := []OpplanObjective{
		{
			ID: "recon-authorization", Phase: PlaybookPhaseRecon,
			Title:       "Confirm authorization and rules of engagement",
			Description: "Record the written authorization reference, allowed targets, exclusions, active-scan permission and rate limit before any testing.",
			PlaybookID:  "pb-engagement-recon",
		},
		{
			ID: "recon-discovery", Phase: PlaybookPhaseRecon,
			Title:       "Discover authorized targets",
			Description: "Run passive or low-impact discovery (dns, subfinder, httpx, ports) for the authorized targets.",
			PlaybookID:  "pb-engagement-recon",
			Target:      primaryTarget,
			Adapters:    []string{"dns", "subfinder", "httpx", "ports"},
			DependsOn:   []string{"recon-authorization"},
		},
		{
			ID: "map-surface", Phase: PlaybookPhaseMapping,
			Title:       "Map attack surface and coverage",
			Description: "Fingerprint the stack, crawl and render the application, inspect the asset graph and list untested surfaces.",
			PlaybookID:  "pb-engagement-mapping",
			Target:      primaryTarget,
			Adapters:    []string{"httpx", "whatweb", "web", "crawl", "browser", "templates"},
			DependsOn:   []string{"recon-discovery"},
		},
	}
	selections, selErr := s.SelectPlaybooks(PlaybookSelectOptions{
		Target: primaryTarget, AssetType: primaryAssetType, Phase: PlaybookPhaseTesting, Limit: 3,
	})
	if selErr != nil {
		return Opplan{}, selErr
	}
	for _, sel := range selections {
		pb := sel.Playbook
		id := "test-" + pb.ID
		objectives = append(objectives, OpplanObjective{
			ID: id, Phase: PlaybookPhaseTesting,
			Title:       "Test with playbook: " + pb.Title,
			Description: pb.Description,
			PlaybookID:  pb.ID,
			Target:      primaryTarget,
			Adapters:    append([]string(nil), pb.Adapters...),
			DependsOn:   []string{"map-surface"},
		})
	}
	objectives = append(objectives,
		OpplanObjective{
			ID: "validate-findings", Phase: PlaybookPhaseValidation,
			Title:       "Validate and triage findings",
			Description: "Confirm or refute every observed finding with deterministic evidence, assign severity/CWE/CVSS and reject false positives.",
			PlaybookID:  "pb-engagement-validation",
			Target:      primaryTarget,
			Adapters:    []string{"templates", "web"},
			DependsOn:   []string{"map-surface"},
		},
		OpplanObjective{
			ID: "report", Phase: PlaybookPhaseReporting,
			Title:       "Retest fixes and produce the evidence-backed report",
			Description: "Retest confirmed findings, generate the report, record playbook feedback and mark this objective done with the report reference.",
			PlaybookID:  "pb-engagement-reporting",
			Target:      primaryTarget,
			DependsOn:   []string{"validate-findings"},
			Manual:      true,
			Status:      ObjectiveStatusPending,
		},
	)
	if len(objectives) > maxOpplanObjectives {
		objectives = objectives[:maxOpplanObjectives]
	}
	findingState, err := s.opplanFindings(runs, triage)
	if err != nil {
		return Opplan{}, err
	}
	plan.Objectives = objectives
	for i := range plan.Objectives {
		if !plan.Objectives[i].Manual {
			plan.Objectives[i].Status = evaluateOpplanObjective(&plan.Objectives[i], scope, program, runs, triage, state, findingState)
		}
	}
	assignOpplanDependencies(&plan)
	plan.Progress = summarizeOpplan(plan, now)
	plan.Status = opplanStatus(plan)
	plan.UpdatedAt = now
	if err := s.saveOpplan(plan); err != nil {
		return Opplan{}, err
	}
	return plan, nil
}

// RefreshOpplan recomputes auto objectives and progress from current
// workspace evidence and persists the updated plan.
func (s *Store) RefreshOpplan() (Opplan, error) {
	plan, err := s.LoadOpplan()
	if err != nil {
		return Opplan{}, err
	}
	scope, err := s.LoadScope()
	if err != nil {
		return Opplan{}, err
	}
	program, err := s.LoadProgram()
	if err != nil {
		return Opplan{}, err
	}
	runs, err := s.ListRuns(50)
	if err != nil {
		return Opplan{}, err
	}
	triage, err := s.LoadTriage()
	if err != nil {
		return Opplan{}, err
	}
	state, err := s.LoadPlaybookState()
	if err != nil {
		return Opplan{}, err
	}
	now := time.Now().UTC()
	refreshRoE(&plan, scope, program)
	findingState, err := s.opplanFindings(runs, triage)
	if err != nil {
		return Opplan{}, err
	}
	for i := range plan.Objectives {
		obj := &plan.Objectives[i]
		if obj.Manual {
			continue
		}
		obj.Status = evaluateOpplanObjective(obj, scope, program, runs, triage, state, findingState)
		if obj.Status == ObjectiveStatusDone && obj.CompletedAt.IsZero() {
			obj.CompletedAt = now
		}
		if obj.Status != ObjectiveStatusDone {
			obj.CompletedAt = time.Time{}
		}
	}
	assignOpplanDependencies(&plan)
	plan.Progress = summarizeOpplan(plan, now)
	plan.Status = opplanStatus(plan)
	plan.UpdatedAt = now
	if err := s.saveOpplan(plan); err != nil {
		return Opplan{}, err
	}
	return plan, nil
}

// UpdateOpplanObjective sets a manual status and optional evidence note for
// one objective. Manual objectives stay under operator control on refresh.
func (s *Store) UpdateOpplanObjective(id, status, evidence string) (Opplan, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Opplan{}, fmt.Errorf("objective id is required")
	}
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "", ObjectiveStatusPending, ObjectiveStatusActive, ObjectiveStatusDone, ObjectiveStatusBlocked, ObjectiveStatusSkipped:
	default:
		return Opplan{}, fmt.Errorf("unknown objective status %q (use pending, active, done, blocked or skipped)", status)
	}
	evidence = strings.TrimSpace(evidence)
	if len(evidence) > maxOpplanNote || strings.ContainsRune(evidence, '\x00') {
		return Opplan{}, fmt.Errorf("objective evidence is invalid or exceeds %d characters", maxOpplanNote)
	}
	plan, err := s.LoadOpplan()
	if err != nil {
		return Opplan{}, err
	}
	scope, err := s.LoadScope()
	if err != nil {
		return Opplan{}, err
	}
	program, err := s.LoadProgram()
	if err != nil {
		return Opplan{}, err
	}
	now := time.Now().UTC()
	refreshRoE(&plan, scope, program)
	found := false
	for i := range plan.Objectives {
		obj := &plan.Objectives[i]
		if obj.ID != id {
			continue
		}
		found = true
		obj.Manual = true
		if status != "" {
			if status == ObjectiveStatusDone {
				obj.Status = ObjectiveStatusDone
				obj.CompletedAt = now
			} else {
				obj.Status = status
				obj.CompletedAt = time.Time{}
			}
		}
		if evidence != "" {
			obj.Evidence = appendBoundedEvidence(obj.Evidence, evidence)
		}
		break
	}
	if !found {
		return Opplan{}, fmt.Errorf("unknown objective %q", id)
	}
	assignOpplanDependencies(&plan)
	plan.Progress = summarizeOpplan(plan, now)
	plan.Status = opplanStatus(plan)
	plan.UpdatedAt = now
	if err := s.saveOpplan(plan); err != nil {
		return Opplan{}, err
	}
	return plan, nil
}

func appendBoundedEvidence(existing []string, item string) []string {
	if item == "" {
		return existing
	}
	for _, have := range existing {
		if have == item {
			return existing
		}
	}
	existing = append(existing, item)
	if len(existing) > maxOpplanEvidence {
		existing = existing[len(existing)-maxOpplanEvidence:]
	}
	return existing
}

func refreshRoE(plan *Opplan, scope Scope, program Program) {
	reference := strings.TrimSpace(scope.Note)
	if reference == "" {
		reference = strings.TrimSpace(program.Policy)
	}
	if reference == "" {
		reference = strings.TrimSpace(program.Handle)
	}
	rateLimit := scope.RateLimit
	if rateLimit == 0 {
		rateLimit = program.RateLimit
	}
	plan.RoE.Authorized = len(scope.Targets) > 0 && reference != ""
	plan.RoE.Reference = reference
	plan.RoE.AllowActive = scope.AllowActive
	plan.RoE.RateLimit = rateLimit
	if !scope.ExpiresAt.IsZero() {
		plan.RoE.ExpiresAt = scope.ExpiresAt
	}
}

func evaluateOpplanObjective(obj *OpplanObjective, scope Scope, program Program, runs []RunSummary, triage map[string]TriageRecord, state PlaybookState, findings opplanFindingState) string {
	switch {
	case obj.ID == "recon-authorization":
		if len(scope.Targets) > 0 && (strings.TrimSpace(scope.Note) != "" || strings.TrimSpace(program.Policy) != "" || strings.TrimSpace(program.Handle) != "" || strings.TrimSpace(program.Name) != "") {
			obj.Evidence = appendBoundedEvidence(obj.Evidence, fmt.Sprintf("scope targets=%d, authorization reference recorded", len(scope.Targets)))
			return ObjectiveStatusDone
		}
		return ObjectiveStatusPending
	case obj.ID == "recon-discovery":
		if matchedRuns(obj, runs, []string{"dns", "subfinder", "httpx", "ports", "nmap"}) {
			return ObjectiveStatusDone
		}
		return ObjectiveStatusPending
	case obj.ID == "map-surface":
		if matchedRuns(obj, runs, []string{"web", "templates", "crawl", "browser", "whatweb", "katana", "httpx"}) {
			return ObjectiveStatusDone
		}
		return ObjectiveStatusPending
	case strings.HasPrefix(obj.ID, "test-"):
		pbID := obj.PlaybookID
		if pbID == "" {
			pbID = strings.TrimPrefix(obj.ID, "test-")
		}
		stat := state.Stats[pbID]
		for _, outcome := range stat.History {
			target := strings.TrimSpace(outcome.Target)
			if obj.Target == "" || target == "" || strings.EqualFold(target, obj.Target) {
				obj.Evidence = appendBoundedEvidence(obj.Evidence, fmt.Sprintf("playbook %s outcome %s", pbID, outcome.Result))
				return ObjectiveStatusDone
			}
		}
		return ObjectiveStatusPending
	case obj.ID == "validate-findings":
		if findings.total == 0 && len(triage) == 0 {
			return ObjectiveStatusPending
		}
		if findings.untriaged > 0 || findings.unconfirmed > 0 {
			return ObjectiveStatusPending
		}
		if findings.total == 0 && findings.confirmed == 0 {
			return ObjectiveStatusPending
		}
		obj.Evidence = appendBoundedEvidence(obj.Evidence, fmt.Sprintf("triage records=%d confirmed/fixed=%d untriaged=%d", len(triage), findings.confirmed, findings.untriaged))
		return ObjectiveStatusDone
	case obj.ID == "report":
		if obj.Status == "" {
			return ObjectiveStatusPending
		}
		return obj.Status
	default:
		return obj.Status
	}
}

func matchedRuns(obj *OpplanObjective, runs []RunSummary, adapters []string) bool {
	for _, run := range runs {
		if obj.Target != "" && !strings.EqualFold(strings.TrimSpace(run.Target), strings.TrimSpace(obj.Target)) {
			continue
		}
		if slices.Contains(adapters, strings.ToLower(run.Adapter)) && run.Status == RunCompleted {
			obj.Evidence = appendBoundedEvidence(obj.Evidence, fmt.Sprintf("run %s (%s)", run.ID, run.Adapter))
			return true
		}
	}
	return false
}

func assignOpplanDependencies(plan *Opplan) {
	if plan == nil {
		return
	}
	byID := map[string]*OpplanObjective{}
	for i := range plan.Objectives {
		byID[plan.Objectives[i].ID] = &plan.Objectives[i]
	}
	roeValid := plan.RoE.Valid(time.Now().UTC())
	for i := range plan.Objectives {
		obj := &plan.Objectives[i]
		if obj.Status == ObjectiveStatusDone || obj.Status == ObjectiveStatusSkipped {
			continue
		}
		if obj.Manual && obj.Status == ObjectiveStatusBlocked {
			continue
		}
		depsReady := true
		for _, dep := range obj.DependsOn {
			depObj, ok := byID[dep]
			if !ok || depObj.Status != ObjectiveStatusDone && depObj.Status != ObjectiveStatusSkipped {
				depsReady = false
				break
			}
		}
		if !roeValid && obj.Phase != PlaybookPhaseRecon && obj.Phase != PlaybookPhaseReporting && obj.ID != "recon-authorization" {
			obj.Status = ObjectiveStatusBlocked
			continue
		}
		if !depsReady {
			if obj.Manual && obj.Status == ObjectiveStatusDone {
				continue
			}
			obj.Status = ObjectiveStatusPending
			continue
		}
		obj.Status = ObjectiveStatusActive
	}
}

func summarizeOpplan(plan Opplan, now time.Time) OpplanProgress {
	progress := OpplanProgress{Total: len(plan.Objectives)}
	phaseSeen := map[string]bool{}
	for _, obj := range plan.Objectives {
		if obj.Status == ObjectiveStatusDone || obj.Status == ObjectiveStatusSkipped {
			progress.Completed++
		} else {
			phaseSeen[obj.Phase] = true
		}
		if obj.Status == ObjectiveStatusBlocked {
			progress.Blocked++
		}
	}
	for _, phase := range PlaybookPhases() {
		if phaseSeen[phase] {
			progress.CurrentPhase = phase
			break
		}
	}
	if !plan.RoE.Authorized {
		progress.Warnings = append(progress.Warnings, "scope has no authorized targets or no authorization reference recorded")
	}
	if !plan.RoE.ExpiresAt.IsZero() && now.After(plan.RoE.ExpiresAt) {
		progress.Warnings = append(progress.Warnings, "authorization window expired at "+plan.RoE.ExpiresAt.UTC().Format(time.RFC3339))
	}
	for _, obj := range plan.Objectives {
		if obj.Status != ObjectiveStatusActive {
			continue
		}
		action := OpplanNextAction{
			ObjectiveID: obj.ID, Phase: obj.Phase, Title: obj.Title,
			Target: obj.Target, PlaybookID: obj.PlaybookID, Adapters: append([]string(nil), obj.Adapters...),
			Reason: "prerequisites satisfied",
		}
		if obj.PlaybookID != "" && obj.ID != "report" {
			action.Reason = "select playbook " + obj.PlaybookID + " and record its outcome"
		}
		progress.Next = append(progress.Next, action)
		if len(progress.Next) == 5 {
			break
		}
	}
	return progress
}

func opplanStatus(plan Opplan) string {
	if len(plan.Objectives) == 0 {
		return OpplanStatusDraft
	}
	allDone := true
	for _, obj := range plan.Objectives {
		if obj.Status != ObjectiveStatusDone && obj.Status != ObjectiveStatusSkipped {
			allDone = false
			break
		}
	}
	if allDone {
		return OpplanStatusCompleted
	}
	if plan.RoE.Authorized {
		return OpplanStatusActive
	}
	return OpplanStatusDraft
}

// RenderOpplanMarkdown formats a plan for terminals and tools.
func RenderOpplanMarkdown(plan Opplan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Engagement plan: %s\n\n", plan.Goal)
	fmt.Fprintf(&b, "- **Status:** %s\n", plan.Status)
	fmt.Fprintf(&b, "- **Phase:** %s\n", plan.Progress.CurrentPhase)
	fmt.Fprintf(&b, "- **Progress:** %d/%d done, %d blocked\n", plan.Progress.Completed, plan.Progress.Total, plan.Progress.Blocked)
	fmt.Fprintf(&b, "- **RoE authorized:** %t (reference: %s; active: %t; rate limit: %d/s)\n",
		plan.RoE.Authorized, orDefaultText(plan.RoE.Reference, "none"), plan.RoE.AllowActive, plan.RoE.RateLimit)
	if !plan.RoE.ExpiresAt.IsZero() {
		fmt.Fprintf(&b, "- **Authorization expires:** %s\n", plan.RoE.ExpiresAt.UTC().Format(time.RFC3339))
	}
	for _, warning := range plan.Progress.Warnings {
		fmt.Fprintf(&b, "- **Warning:** %s\n", warning)
	}
	b.WriteString("\n## Objectives\n\n")
	for _, obj := range plan.Objectives {
		line := fmt.Sprintf("- [%s] %s (%s)", obj.Status, obj.Title, obj.ID)
		if obj.PlaybookID != "" {
			line += " | playbook: " + obj.PlaybookID
		}
		if obj.Target != "" {
			line += " | target: " + obj.Target
		}
		b.WriteString(line + "\n")
		if obj.Description != "" {
			b.WriteString("  " + obj.Description + "\n")
		}
		if len(obj.Adapters) > 0 {
			fmt.Fprintf(&b, "  adapters: %s\n", strings.Join(obj.Adapters, ", "))
		}
		if len(obj.DependsOn) > 0 {
			fmt.Fprintf(&b, "  depends on: %s\n", strings.Join(obj.DependsOn, ", "))
		}
		for _, evidence := range obj.Evidence {
			fmt.Fprintf(&b, "  evidence: %s\n", evidence)
		}
	}
	if len(plan.Progress.Next) > 0 {
		b.WriteString("\n## Next actions\n\n")
		for _, action := range plan.Progress.Next {
			fmt.Fprintf(&b, "- %s — %s (%s)", action.ObjectiveID, action.Title, action.Phase)
			if action.PlaybookID != "" {
				fmt.Fprintf(&b, " | playbook %s", action.PlaybookID)
			}
			if len(action.Adapters) > 0 {
				fmt.Fprintf(&b, " | adapters %s", strings.Join(action.Adapters, ", "))
			}
			fmt.Fprintf(&b, "\n  %s\n", action.Reason)
		}
	}
	return b.String()
}

func orDefaultText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
