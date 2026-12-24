package secops

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// PlanStatus is the lifecycle state of a multi-adapter security plan.
type PlanStatus string

const (
	PlanPending   PlanStatus = "pending"
	PlanRunning   PlanStatus = "running"
	PlanCompleted PlanStatus = "completed"
	PlanPartial   PlanStatus = "partial"
	PlanFailed    PlanStatus = "failed"
	PlanCanceled  PlanStatus = "canceled"
)

// PlanStepStatus is the state of one adapter step inside a plan.
type PlanStepStatus string

const (
	StepPending   PlanStepStatus = "pending"
	StepRunning   PlanStepStatus = "running"
	StepCompleted PlanStepStatus = "completed"
	StepSkipped   PlanStepStatus = "skipped"
	StepFailed    PlanStepStatus = "failed"
)

// PlanStep is one adapter run scheduled by a plan.
type PlanStep struct {
	ID         string         `json:"id"`
	Adapter    string         `json:"adapter"`
	Request    Request        `json:"request"`
	Status     PlanStepStatus `json:"status"`
	RunID      string         `json:"run_id,omitempty"`
	Error      string         `json:"error,omitempty"`
	StartedAt  time.Time      `json:"started_at,omitempty"`
	FinishedAt time.Time      `json:"finished_at,omitempty"`
}

// Plan is a persisted, resumable multi-adapter test plan for one target.
type Plan struct {
	ID          string     `json:"id"`
	Preset      string     `json:"preset"`
	Target      string     `json:"target"`
	Active      bool       `json:"active,omitempty"`
	SkipMissing bool       `json:"skip_missing"`
	Note        string     `json:"note,omitempty"`
	Status      PlanStatus `json:"status"`
	Steps       []PlanStep `json:"steps"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	FinishedAt  time.Time  `json:"finished_at,omitempty"`
}

// PlanRequest asks the service to build a plan from a preset and options.
type PlanRequest struct {
	Preset string `json:"preset"`
	Request
	// Strict fails steps whose external tool is missing instead of marking
	// them skipped.
	Strict bool `json:"strict,omitempty"`
}

// PresetInfo describes one built-in plan preset.
type PresetInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Adapters    []string `json:"adapters"`
}

var planPresets = []PresetInfo{
	{
		ID: "web", Name: "Web baseline",
		Description: "Built-in HTTP/TLS baseline and native template checks, plus Nuclei when installed.",
		Adapters:    []string{"web", "templates", "nuclei"},
	},
	{
		ID: "recon", Name: "Reconnaissance",
		Description: "DNS records, passive subdomain discovery, HTTP probing and bounded same-origin crawling (native crawl plus Katana when installed).",
		Adapters:    []string{"dns", "subfinder", "httpx", "crawl", "katana"},
	},
	{
		ID: "network", Name: "Network services",
		Description: "TCP port and service discovery with the built-in port scanner and Nmap when installed.",
		Adapters:    []string{"ports", "nmap"},
	},
	{
		ID: "content", Name: "Content discovery",
		Description: "Directory and path discovery with ffuf and Gobuster, plus technology fingerprinting.",
		Adapters:    []string{"ffuf", "gobuster", "whatweb"},
	},
	{
		ID: "full", Name: "Full baseline",
		Description: "Recon, web baseline, native templates, Nuclei, native and Katana crawling, technology fingerprinting and native/Nmap port discovery.",
		Adapters:    []string{"dns", "subfinder", "httpx", "web", "templates", "crawl", "katana", "nuclei", "whatweb", "ports", "nmap"},
	},
}

// Presets returns the built-in plan presets in display order.
func Presets() []PresetInfo {
	out := make([]PresetInfo, len(planPresets))
	for i, preset := range planPresets {
		out[i] = preset
		out[i].Adapters = append([]string(nil), preset.Adapters...)
	}
	return out
}

func findPreset(id string) (PresetInfo, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, preset := range planPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	return PresetInfo{}, false
}

// PlansDir returns the directory holding persisted plans.
func (s *Store) PlansDir() string {
	return filepath.Join(s.Dir(), "plans")
}

func (s *Store) planPath(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\..`) {
		return "", fmt.Errorf("invalid plan id")
	}
	return filepath.Join(s.PlansDir(), id+".json"), nil
}

// SavePlan persists a plan record.
func (s *Store) SavePlan(plan Plan) error {
	path, err := s.planPath(plan.ID)
	if err != nil {
		return err
	}
	if plan.Steps == nil {
		plan.Steps = []PlanStep{}
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.PlansDir(), 0o755); err != nil {
		return fmt.Errorf("creating security plans directory: %w", err)
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// LoadPlan reads one plan by id.
func (s *Store) LoadPlan(id string) (Plan, error) {
	path, err := s.planPath(id)
	if err != nil {
		return Plan{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Plan{}, fmt.Errorf("security plan %q not found", id)
		}
		return Plan{}, fmt.Errorf("reading security plan: %w", err)
	}
	var plan Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return Plan{}, fmt.Errorf("parsing security plan: %w", err)
	}
	if plan.Steps == nil {
		plan.Steps = []PlanStep{}
	}
	return plan, nil
}

// UpdatePlan applies change atomically under the store lock.
func (s *Store) UpdatePlan(id string, change func(*Plan)) (Plan, error) {
	path, err := s.planPath(id)
	if err != nil {
		return Plan{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Plan{}, fmt.Errorf("security plan %q not found", id)
		}
		return Plan{}, err
	}
	var plan Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return Plan{}, err
	}
	change(&plan)
	if plan.Steps == nil {
		plan.Steps = []PlanStep{}
	}
	out, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return Plan{}, err
	}
	if err := writeFileAtomic(path, append(out, '\n')); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// ListPlans returns recent plans newest first, bounded by limit.
func (s *Store) ListPlans(limit int) ([]Plan, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	entries, err := os.ReadDir(s.PlansDir())
	if errors.Is(err, os.ErrNotExist) {
		return []Plan{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing security plans: %w", err)
	}
	plans := make([]Plan, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(s.PlansDir(), entry.Name()))
		if readErr != nil {
			continue
		}
		var plan Plan
		if unmarshalErr := json.Unmarshal(data, &plan); unmarshalErr != nil || plan.ID == "" {
			continue
		}
		if plan.Steps == nil {
			plan.Steps = []PlanStep{}
		}
		plans = append(plans, plan)
	}
	sort.SliceStable(plans, func(i, j int) bool {
		if plans[i].CreatedAt.Equal(plans[j].CreatedAt) {
			return plans[i].ID > plans[j].ID
		}
		return plans[i].CreatedAt.After(plans[j].CreatedAt)
	})
	if len(plans) > limit {
		plans = plans[:limit]
	}
	return plans, nil
}

func newPlanID(now time.Time) string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("plan-%s-%06d", now.Format("20060102-150405"), now.Nanosecond()%1_000_000)
	}
	return fmt.Sprintf("plan-%s-%s", now.Format("20060102-150405"), hex.EncodeToString(buf[:]))
}

// ValidatePlan validates a plan request without persisting anything. It is
// used by callers that ask for permission before creating a plan.
func (s *Service) ValidatePlan(pr PlanRequest) error {
	_, err := s.buildPlan(pr)
	return err
}

// CreatePlan builds and persists a pending plan for a preset. Options are
// validated against the workspace scope, but individual adapter steps are
// validated again when they execute.
func (s *Service) CreatePlan(pr PlanRequest) (Plan, error) {
	plan, err := s.buildPlan(pr)
	if err != nil {
		return Plan{}, err
	}
	if err := s.store.SavePlan(plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (s *Service) buildPlan(pr PlanRequest) (Plan, error) {
	preset, ok := findPreset(pr.Preset)
	if !ok {
		names := make([]string, 0, len(planPresets))
		for _, item := range planPresets {
			names = append(names, item.ID)
		}
		return Plan{}, fmt.Errorf("%w: unknown plan preset %q (use %s)", ErrInvalidRun, pr.Preset, strings.Join(names, ", "))
	}
	req := pr.Request
	req = normalizeRequestHeaders(req)
	req.Target = strings.TrimSpace(req.Target)
	if req.Target == "" {
		return Plan{}, fmt.Errorf("%w: target is required", ErrInvalidRun)
	}
	ref, err := ParseTarget(req.Target)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	scope, err := s.store.LoadScope()
	if err != nil {
		return Plan{}, err
	}
	if err := scope.Check(req.Target); err != nil {
		return Plan{}, err
	}
	if req.Active && !scope.AllowActive {
		return Plan{}, fmt.Errorf("%w: enable allow_active in the workspace security scope", ErrInvalidRun)
	}
	if len(req.Headers) > 0 || req.Cookies != "" {
		return Plan{}, fmt.Errorf("%w: plans do not persist credentials; run authenticated web/templates checks directly with security_run", ErrInvalidRun)
	}
	if req.RateLimit < 0 || req.RateLimit > 1000 {
		return Plan{}, fmt.Errorf("%w: rate_limit must be between 0 and 1000", ErrInvalidRun)
	}
	if len(req.Note) > 2000 {
		return Plan{}, fmt.Errorf("%w: note is too long", ErrInvalidRun)
	}
	timeout := req.MaxDurationSeconds
	if timeout == 0 {
		timeout = scope.TimeoutSeconds
	}
	if timeout == 0 {
		timeout = DefaultTimeoutSeconds
	}
	if timeout < 5 || timeout > MaxTimeoutSeconds {
		return Plan{}, fmt.Errorf("%w: max_duration_seconds must be between 5 and %d", ErrInvalidRun, MaxTimeoutSeconds)
	}
	req.MaxDurationSeconds = timeout
	severities, err := ValidateSeverities(req.Severity)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	req.Severity = req.Severity[:0]
	for _, sev := range severities {
		req.Severity = append(req.Severity, string(sev))
	}
	tags, err := ValidateTags(req.Tags)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	req.Tags = tags
	if len(req.Templates) > 16 {
		return Plan{}, fmt.Errorf("%w: at most 16 template paths are allowed", ErrInvalidRun)
	}
	for _, template := range req.Templates {
		if len(template) > 512 || strings.ContainsAny(template, "\x00\r\n") {
			return Plan{}, fmt.Errorf("%w: invalid template path", ErrInvalidRun)
		}
	}
	if err := ValidatePorts(req.Ports); err != nil {
		return Plan{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	if req.Script != "" || len(req.ScriptArgs) > 0 || req.BrowserScript != "" || req.WaitMS != 0 {
		return Plan{}, fmt.Errorf("%w: plans do not support script or browser adapter options; run the script or browser adapter directly with security_run", ErrInvalidRun)
	}
	if len(req.Vars) > 0 {
		if err := validateTemplateVars(req.Vars); err != nil {
			return Plan{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
		}
	}

	adapters := make([]string, 0, len(preset.Adapters))
	for _, id := range preset.Adapters {
		adapter, exists := s.adapters[id]
		if !exists {
			continue
		}
		info := adapter.Info()
		if info.Active && !req.Active {
			continue
		}
		if (id == "dns" || id == "subfinder") && ref.IP != nil {
			continue
		}
		adapters = append(adapters, id)
	}
	if len(adapters) == 0 {
		if req.Active {
			return Plan{}, fmt.Errorf("%w: preset %s has no applicable steps for %s", ErrInvalidRun, preset.ID, req.Target)
		}
		return Plan{}, fmt.Errorf("%w: preset %s requires active=true for %s", ErrInvalidRun, preset.ID, req.Target)
	}
	now := s.runner.Now().UTC()
	plan := Plan{
		ID:          newPlanID(now),
		Preset:      preset.ID,
		Target:      req.Target,
		Active:      req.Active,
		SkipMissing: !pr.Strict,
		Note:        strings.TrimSpace(req.Note),
		Status:      PlanPending,
		Steps:       make([]PlanStep, 0, len(adapters)),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	for i, id := range adapters {
		stepReq := sanitizeRequest(req)
		stepReq.Adapter = id
		if id != "templates" {
			stepReq.Vars = nil
		}
		stepReq.Active = req.Active && s.adapters[id].Info().Active
		plan.Steps = append(plan.Steps, PlanStep{
			ID: fmt.Sprintf("step-%d", i+1), Adapter: id, Request: stepReq, Status: StepPending,
		})
	}
	return plan, nil
}

var (
	activePlansMu sync.Mutex
	activePlans   = map[string]context.CancelFunc{}
)

func activePlanKey(root, id string) string { return root + "\x00plan\x00" + id }

// RunPlan executes or resumes a plan synchronously. Completed steps are kept;
// pending, failed, skipped and interrupted steps are run again.
func (s *Service) RunPlan(ctx context.Context, id string) (Plan, error) {
	if _, err := s.store.LoadPlan(id); err != nil {
		return Plan{}, err
	}
	return s.runPlan(ctx, id)
}

// StartPlan executes or resumes a plan asynchronously and returns the plan
// marked running. Poll LoadPlan or use the server API for progress.
func (s *Service) StartPlan(id string) (Plan, error) {
	if _, err := s.store.LoadPlan(id); err != nil {
		return Plan{}, err
	}
	key := activePlanKey(s.root, id)
	activePlansMu.Lock()
	if _, running := activePlans[key]; running {
		activePlansMu.Unlock()
		return Plan{}, fmt.Errorf("security plan %q is already running", id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	activePlans[key] = cancel
	activePlansMu.Unlock()

	plan, err := s.store.UpdatePlan(id, func(p *Plan) {
		p.Status = PlanRunning
		p.FinishedAt = time.Time{}
		p.UpdatedAt = s.runner.Now().UTC()
	})
	if err != nil {
		activePlansMu.Lock()
		delete(activePlans, key)
		activePlansMu.Unlock()
		cancel()
		return Plan{}, err
	}
	go func() {
		defer func() {
			cancel()
			activePlansMu.Lock()
			delete(activePlans, key)
			activePlansMu.Unlock()
		}()
		_, _ = s.runPlan(ctx, id)
	}()
	return plan, nil
}

// CancelPlan stops a plan running in this process and cancels its current
// adapter run. Remaining steps stay pending for a later resume.
func (s *Service) CancelPlan(id string) error {
	key := activePlanKey(s.root, id)
	activePlansMu.Lock()
	cancel, ok := activePlans[key]
	activePlansMu.Unlock()
	if !ok {
		return fmt.Errorf("security plan %q is not running in this process", id)
	}
	cancel()
	return nil
}

func (s *Service) runPlan(ctx context.Context, id string) (Plan, error) {
	// Plan steps run under a context that suppresses per-run notifications;
	// one plan-level notification is delivered when the plan finishes.
	ctx = context.WithValue(ctx, suppressRunNotifyKey{}, true)
	now := s.runner.Now().UTC()
	plan, err := s.store.UpdatePlan(id, func(p *Plan) {
		p.Status = PlanRunning
		p.FinishedAt = time.Time{}
		p.UpdatedAt = now
		for i := range p.Steps {
			if p.Steps[i].Status == StepRunning {
				// A previous process was interrupted mid-step.
				p.Steps[i].Status = StepPending
			}
		}
	})
	if err != nil {
		return Plan{}, err
	}
	canceled := false
	for i := range plan.Steps {
		if ctx.Err() != nil {
			canceled = true
			break
		}
		if plan.Steps[i].Status == StepCompleted {
			continue
		}
		stepNow := s.runner.Now().UTC()
		updated, updateErr := s.store.UpdatePlan(id, func(p *Plan) {
			if i < len(p.Steps) {
				p.Steps[i].Status = StepRunning
				p.Steps[i].Error = ""
				p.Steps[i].RunID = ""
				p.Steps[i].StartedAt = stepNow
				p.Steps[i].FinishedAt = time.Time{}
			}
			p.Status = PlanRunning
			p.UpdatedAt = stepNow
		})
		if updateErr != nil {
			return Plan{}, updateErr
		}
		plan = updated
		req := plan.Steps[i].Request
		run, runErr := s.Run(ctx, req)
		finishNow := s.runner.Now().UTC()
		stepStatus := StepCompleted
		stepRunID := run.ID
		stepError := ""
		if runErr != nil {
			stepRunID = run.ID
			stepError = truncateText(RedactSecrets(runErr.Error()), 1000)
			switch {
			case errors.Is(runErr, ErrToolMissing) && plan.SkipMissing:
				stepStatus = StepSkipped
			case ctx.Err() != nil || errors.Is(runErr, context.Canceled) || strings.Contains(runErr.Error(), "run canceled"):
				stepStatus = StepFailed
				canceled = true
			default:
				stepStatus = StepFailed
			}
		}
		plan, err = s.store.UpdatePlan(id, func(p *Plan) {
			if i < len(p.Steps) {
				p.Steps[i].Status = stepStatus
				p.Steps[i].RunID = stepRunID
				p.Steps[i].Error = stepError
				p.Steps[i].FinishedAt = finishNow
			}
			p.UpdatedAt = finishNow
		})
		if err != nil {
			return Plan{}, err
		}
		if canceled {
			break
		}
	}
	finalNow := s.runner.Now().UTC()
	finalPlan, err := s.store.UpdatePlan(id, func(p *Plan) {
		completed, skipped, failed := 0, 0, 0
		for i := range p.Steps {
			if p.Steps[i].Status == StepRunning {
				p.Steps[i].Status = StepPending
			}
			switch p.Steps[i].Status {
			case StepCompleted:
				completed++
			case StepSkipped:
				skipped++
			case StepFailed:
				failed++
			}
		}
		switch {
		case canceled:
			p.Status = PlanCanceled
		case failed > 0 && completed > 0:
			p.Status = PlanPartial
		case failed > 0:
			p.Status = PlanFailed
		case skipped > 0 && completed > 0:
			p.Status = PlanPartial
		case skipped > 0:
			p.Status = PlanPartial
		default:
			p.Status = PlanCompleted
		}
		p.UpdatedAt = finalNow
		p.FinishedAt = finalNow
	})
	if err != nil {
		return Plan{}, err
	}
	_ = s.notifyPlan(context.WithoutCancel(ctx), finalPlan)
	return finalPlan, nil
}

// RenderPlanMarkdown renders a plan with its step statuses and run ids.
func RenderPlanMarkdown(plan Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Security plan %s\n\n", plan.ID)
	fmt.Fprintf(&b, "- **Preset:** %s\n- **Target:** %s\n- **Active:** %t\n- **Status:** %s\n", plan.Preset, plan.Target, plan.Active, plan.Status)
	if !plan.CreatedAt.IsZero() {
		fmt.Fprintf(&b, "- **Created:** %s\n", plan.CreatedAt.UTC().Format(time.RFC3339))
	}
	if plan.Note != "" {
		fmt.Fprintf(&b, "- **Note:** %s\n", plan.Note)
	}
	b.WriteString("\n## Steps\n\n")
	for _, step := range plan.Steps {
		line := fmt.Sprintf("- **%s** [%s] %s", step.Adapter, step.Status, step.ID)
		if step.RunID != "" {
			line += " — run " + step.RunID
		}
		if step.Error != "" {
			line += " — " + step.Error
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}
