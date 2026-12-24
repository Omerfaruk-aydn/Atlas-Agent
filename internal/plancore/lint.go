package plancore

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

// Problem severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Problem is one deterministic quality finding about a plan.
type Problem struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Where    string `json:"where,omitempty"`
	Message  string `json:"message"`
}

var (
	idPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$`)
	levelPattern = regexp.MustCompile(`^(low|medium|high)$`)
)

var vagueCriteria = map[string]bool{
	"works": true, "done": true, "ok": true, "fixed": true, "complete": true,
	"completed": true, "passes": true, "tests pass": true, "it works": true,
	"as expected": true, "no errors": true, "good": true, "correct": true,
}

func errProblem(code, where, format string, args ...any) Problem {
	return Problem{Severity: SeverityError, Code: code, Where: where, Message: fmt.Sprintf(format, args...)}
}

func warnProblem(code, where, format string, args ...any) Problem {
	return Problem{Severity: SeverityWarning, Code: code, Where: where, Message: fmt.Sprintf(format, args...)}
}

// Validate checks structural bounds and enum values. It does not enforce
// planning quality; Lint does that.
func Validate(p *Plan) error {
	if p == nil {
		return fmt.Errorf("plan is required")
	}
	if len(p.ID) > 64 {
		return fmt.Errorf("plan id is longer than 64 bytes")
	}
	if p.Version < 1 {
		return fmt.Errorf("plan version must be at least 1")
	}
	if p.Status != "" && !p.Status.Valid() {
		return fmt.Errorf("unknown plan status %q", p.Status)
	}
	if utf8.RuneCountInString(p.Goal) > MaxTextLen {
		return fmt.Errorf("goal is longer than %d characters", MaxTextLen)
	}
	if len(p.Success) > MaxListLen || len(p.NonGoals) > MaxListLen || len(p.Constraints) > MaxListLen ||
		len(p.Requirements) > MaxItems || len(p.Milestones) > MaxItems || len(p.Items) > MaxItems ||
		len(p.Assumptions) > MaxListLen || len(p.Risks) > MaxListLen || len(p.Decisions) > MaxListLen ||
		len(p.Triggers) > MaxListLen || len(p.Verify) > 16 {
		return fmt.Errorf("plan exceeds the allowed collection bounds (at most %d items, %d entries per other list)", MaxItems, MaxListLen)
	}
	if len(p.Verify) > 16 {
		return fmt.Errorf("at most 16 contract verify commands")
	}
	for i, r := range p.Requirements {
		if len(r.ItemIDs) > MaxListLen {
			return fmt.Errorf("requirements[%d] (%s) exceeds field bounds", i, r.ID)
		}
	}
	for i, ev := range p.ContractProof {
		if err := validateEvidence(ev); err != nil {
			return fmt.Errorf("contract_proof[%d]: %w", i, err)
		}
	}
	for i, it := range p.Items {
		if utf8.RuneCountInString(it.Title) > MaxTextLen || utf8.RuneCountInString(it.Why) > MaxTextLen ||
			utf8.RuneCountInString(it.Rollback) > MaxTextLen || utf8.RuneCountInString(it.Notes) > MaxTextLen ||
			len(it.DependsOn) > MaxListLen || len(it.OwnedPaths) > MaxListLen || len(it.Acceptance) > MaxListLen ||
			len(it.Verify) > MaxListLen || len(it.Inspect) > MaxListLen || len(it.RequirementIDs) > MaxListLen || len(it.Evidence) > 64 {
			return fmt.Errorf("items[%d] (%s) exceeds field bounds", i, it.ID)
		}
		if it.Status != "" && !it.Status.Valid() {
			return fmt.Errorf("item %q has unknown status %q", it.ID, it.Status)
		}
		if it.Risk != "" && !levelPattern.MatchString(strings.ToLower(it.Risk)) {
			return fmt.Errorf("item %q has unknown risk level %q", it.ID, it.Risk)
		}
		for j, ev := range it.Evidence {
			if err := validateEvidence(ev); err != nil {
				return fmt.Errorf("item %q evidence[%d]: %w", it.ID, j, err)
			}
		}
		for j, a := range it.Acceptance {
			if utf8.RuneCountInString(a) > MaxTextLen {
				return fmt.Errorf("item %q acceptance[%d] is longer than %d characters", it.ID, j, MaxTextLen)
			}
		}
		for j, cmd := range it.Verify {
			if len(cmd) > 1000 {
				return fmt.Errorf("item %q verify[%d] is longer than 1000 bytes", it.ID, j)
			}
		}
	}
	for i, cmd := range p.Verify {
		if len(cmd) > 1000 {
			return fmt.Errorf("verify[%d] is longer than 1000 bytes", i)
		}
	}
	for i, a := range p.Assumptions {
		if a.Status != "" && a.Status != AssumeOpen && a.Status != AssumeConfirmed && a.Status != AssumeRefuted {
			return fmt.Errorf("assumptions[%d] (%s) has unknown status %q", i, a.ID, a.Status)
		}
		if a.Confidence != "" && !levelPattern.MatchString(a.Confidence) {
			return fmt.Errorf("assumptions[%d] (%s) has unknown confidence %q", i, a.ID, a.Confidence)
		}
	}
	for i, t := range p.Triggers {
		if t.Status != "" && t.Status != TriggerArmed && t.Status != TriggerFired && t.Status != TriggerDismissed {
			return fmt.Errorf("replan_triggers[%d] (%s) has unknown status %q", i, t.ID, t.Status)
		}
	}
	for i, r := range p.Reviews {
		if r.Verdict != VerdictPass && r.Verdict != VerdictFail {
			return fmt.Errorf("reviews[%d] has unknown verdict %q", i, r.Verdict)
		}
	}
	return nil
}

func validateEvidence(ev Evidence) error {
	if len(ev.RequirementIDs) > MaxListLen {
		return fmt.Errorf("evidence names more than %d requirements", MaxListLen)
	}
	for _, id := range ev.RequirementIDs {
		if strings.TrimSpace(id) == "" || !idPattern.MatchString(id) {
			return fmt.Errorf("evidence requirement id %q is invalid", id)
		}
	}
	switch ev.Kind {
	case "", EvidenceCommand, EvidenceTest, EvidenceDebug, EvidenceInspection, EvidenceUser:
	default:
		return fmt.Errorf("unknown evidence kind %q", ev.Kind)
	}
	switch ev.Result {
	case ResultPass, ResultFail, ResultInfo:
	default:
		return fmt.Errorf("unknown evidence result %q", ev.Result)
	}
	if utf8.RuneCountInString(ev.Detail) > 4000 {
		return fmt.Errorf("evidence detail is longer than 4000 characters")
	}
	if len(ev.Command) > 1000 {
		return fmt.Errorf("evidence command is longer than 1000 bytes")
	}
	return nil
}

// Lint runs the deterministic planning quality gate. Errors block approval,
// starting work and finishing; warnings are advisory.
func Lint(p *Plan) []Problem {
	if p == nil {
		return []Problem{errProblem("plan", "", "no plan")}
	}
	var out []Problem
	addErr := func(code, where, format string, args ...any) {
		out = append(out, errProblem(code, where, format, args...))
	}
	addWarn := func(code, where, format string, args ...any) {
		out = append(out, warnProblem(code, where, format, args...))
	}

	if strings.TrimSpace(p.Goal) == "" {
		addErr("goal", "plan", "goal is empty; state the observable outcome in one sentence")
	} else if utf8.RuneCountInString(p.Goal) > 400 {
		addWarn("goal-long", "plan", "goal is long (%d characters); keep the one-sentence outcome and move detail to requirements", utf8.RuneCountInString(p.Goal))
	}
	if len(p.Success) == 0 {
		addErr("success", "plan", "success criteria are empty; list observable conditions that define success")
	}
	for i, s := range p.Success {
		if strings.TrimSpace(s) == "" {
			addErr("success", fmt.Sprintf("success[%d]", i), "empty success criterion")
		}
	}
	if len(p.Requirements) == 0 {
		addErr("requirements", "plan", "requirements are empty; map every user requirement to items")
	}
	if len(p.Milestones) == 0 {
		addErr("milestones", "plan", "milestones are empty; group items into at least one reviewable milestone with exit criteria")
	}
	if len(p.Items) == 0 {
		addErr("items", "plan", "items are empty; decompose the work into dependency-ordered items")
	}

	// Duplicate identifiers across each collection.
	dupCheck := func(kind string, ids []string) {
		seen := map[string]bool{}
		for _, id := range ids {
			if id == "" {
				continue
			}
			if seen[id] {
				addErr("duplicate-"+kind, kind, "duplicate %s ID %q", kind, id)
				continue
			}
			seen[id] = true
			if !idPattern.MatchString(id) {
				addErr("id-format", kind, "%s ID %q must be 1-40 characters of letters, digits, _, . or -", kind, id)
			}
		}
	}
	itemIDs := func(items []Item) []string {
		ids := make([]string, 0, len(items))
		for _, it := range items {
			ids = append(ids, it.ID)
		}
		return ids
	}
	dupCheck("item", itemIDs(p.Items))
	dupCheck("requirement", func() []string {
		ids := make([]string, 0, len(p.Requirements))
		for _, r := range p.Requirements {
			ids = append(ids, r.ID)
		}
		return ids
	}())
	dupCheck("milestone", func() []string {
		ids := make([]string, 0, len(p.Milestones))
		for _, m := range p.Milestones {
			ids = append(ids, m.ID)
		}
		return ids
	}())
	dupCheck("assumption", func() []string {
		ids := make([]string, 0, len(p.Assumptions))
		for _, a := range p.Assumptions {
			ids = append(ids, a.ID)
		}
		return ids
	}())
	dupCheck("risk", func() []string {
		ids := make([]string, 0, len(p.Risks))
		for _, r := range p.Risks {
			ids = append(ids, r.ID)
		}
		return ids
	}())
	dupCheck("decision", func() []string {
		ids := make([]string, 0, len(p.Decisions))
		for _, d := range p.Decisions {
			ids = append(ids, d.ID)
		}
		return ids
	}())
	dupCheck("trigger", func() []string {
		ids := make([]string, 0, len(p.Triggers))
		for _, t := range p.Triggers {
			ids = append(ids, t.ID)
		}
		return ids
	}())

	itemSet := map[string]bool{}
	for _, it := range p.Items {
		itemSet[it.ID] = true
	}
	milestoneSet := map[string]bool{}
	for _, m := range p.Milestones {
		if strings.TrimSpace(m.Title) == "" {
			addErr("milestone-title", m.ID, "milestone %s has no title", m.ID)
		}
		if len(m.ExitCriteria) == 0 {
			addErr("milestone-exit", m.ID, "milestone %s has no exit criteria", m.ID)
		}
		milestoneSet[m.ID] = true
	}

	for _, a := range p.Assumptions {
		if strings.TrimSpace(a.Text) == "" {
			addErr("assumption-text", a.ID, "assumption %s has no text", a.ID)
		}
		if strings.TrimSpace(a.ValidateBy) == "" {
			addErr("assumption-validate", a.ID, "assumption %s has no validate_by check; every assumption must be confirmable or falsifiable", a.ID)
		}
	}
	for _, r := range p.Risks {
		if strings.TrimSpace(r.Text) == "" {
			addErr("risk-text", r.ID, "risk %s has no text", r.ID)
		}
		if strings.TrimSpace(r.Mitigation) == "" {
			addErr("risk-mitigation", r.ID, "risk %s has no mitigation", r.ID)
		}
		if strings.TrimSpace(r.Trigger) == "" {
			addErr("risk-trigger", r.ID, "risk %s has no early-warning trigger", r.ID)
		}
		if r.Likelihood != "" && !levelPattern.MatchString(strings.ToLower(r.Likelihood)) {
			addErr("risk-level", r.ID, "risk %s has unknown likelihood %q", r.ID, r.Likelihood)
		}
		if r.Impact != "" && !levelPattern.MatchString(strings.ToLower(r.Impact)) {
			addErr("risk-level", r.ID, "risk %s has unknown impact %q", r.ID, r.Impact)
		}
	}
	for _, d := range p.Decisions {
		if strings.TrimSpace(d.Title) == "" || strings.TrimSpace(d.Choice) == "" {
			addErr("decision", d.ID, "decision %s needs a title and a choice", d.ID)
		}
		if strings.TrimSpace(d.Rationale) == "" {
			addErr("decision-rationale", d.ID, "decision %s has no rationale", d.ID)
		}
	}
	for i, cmd := range p.Verify {
		if strings.TrimSpace(cmd) == "" {
			addErr("verify-empty", fmt.Sprintf("verify[%d]", i), "contract verify command is empty")
			continue
		}
		if problem := workplan.CheckProblem(cmd); problem != "" {
			addErr("verify-command", fmt.Sprintf("verify[%d]", i), "contract check `%s` %s", strings.TrimSpace(cmd), problem)
		}
	}
	if len(p.Verify) == 0 {
		addWarn("verify-none", "plan", "no contract-level verify commands; add at least one command that must exit 0 before the plan can finish")
	}

	reqSet := map[string]bool{}
	for _, req := range p.Requirements {
		reqSet[req.ID] = true
	}
	for _, ev := range p.ContractProof {
		for _, id := range ev.RequirementIDs {
			if !reqSet[id] {
				addErr("contract-evidence-requirement-unknown", "contract_proof", "contract evidence names unknown requirement %q", id)
			}
		}
	}
	referenced := map[string]bool{}
	for _, req := range p.Requirements {
		if strings.TrimSpace(req.Text) == "" {
			addErr("requirement-text", req.ID, "requirement %s has no text", req.ID)
		}
		if len(req.ItemIDs) == 0 {
			addErr("requirement-items", req.ID, "requirement %s maps to no items", req.ID)
		}
		seen := map[string]bool{}
		for _, id := range req.ItemIDs {
			if seen[id] {
				addErr("requirement-duplicate-item", req.ID, "requirement %s lists item %s more than once", req.ID, id)
			}
			seen[id] = true
			if !itemSet[id] {
				addErr("requirement-item-unknown", req.ID, "requirement %s references unknown item %q", req.ID, id)
			}
			referenced[id] = true
		}
	}

	for _, it := range p.Items {
		where := it.ID
		if strings.TrimSpace(it.ID) == "" {
			addErr("item-id", "items", "an item has no ID")
		}
		for _, rid := range it.RequirementIDs {
			if !reqSet[rid] {
				addErr("item-requirement-unknown", where, "item %s references unknown requirement %q", it.ID, rid)
			}
		}
		for j, ev := range it.Evidence {
			for _, rid := range ev.RequirementIDs {
				if !reqSet[rid] {
					addErr("evidence-requirement-unknown", where, "item %s evidence[%d] names unknown requirement %q", it.ID, j, rid)
					continue
				}
				if len(it.RequirementIDs) > 0 && !slices.Contains(it.RequirementIDs, rid) {
					addErr("evidence-requirement-unrelated", where, "item %s evidence[%d] names requirement %q which the item does not implement", it.ID, j, rid)
				}
			}
		}
		if strings.TrimSpace(it.Title) == "" {
			addErr("item-title", where, "item has no title")
		}
		if !milestoneSet[it.Milestone] {
			addErr("item-milestone", where, "item %s references unknown milestone %q", it.ID, it.Milestone)
		}
		if !referenced[it.ID] {
			addErr("item-unmapped", where, "item %s is not mapped to any requirement; tie it to a requirement or remove it", it.ID)
		}
		if len(it.Acceptance) == 0 {
			addErr("item-acceptance", where, "item %s has no acceptance criteria", it.ID)
		}
		for j, a := range it.Acceptance {
			norm := strings.ToLower(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(a), ".")))
			if norm == "" || vagueCriteria[norm] || utf8.RuneCountInString(norm) < 6 {
				addErr("item-acceptance", where, "item %s acceptance[%d] %q is too vague to judge done", it.ID, j, a)
			}
		}
		if len(it.Verify) == 0 && len(it.Inspect) == 0 {
			addErr("item-verification", where, "item %s has neither verify commands nor inspect criteria", it.ID)
		}
		if len(it.Verify) == 0 && len(it.Inspect) > 0 {
			addWarn("item-no-command", where, "item %s is verified only by inspection; add a command that exits 0 where feasible", it.ID)
		}
		for j, cmd := range it.Verify {
			if strings.TrimSpace(cmd) == "" {
				addErr("item-verify-empty", where, "item %s verify[%d] is empty", it.ID, j)
				continue
			}
			if problem := workplan.CheckProblem(cmd); problem != "" {
				addErr("item-verify-command", where, "item %s verify[%d] `%s` %s", it.ID, j, strings.TrimSpace(cmd), problem)
			}
		}
		if it.Destructive && strings.TrimSpace(it.Rollback) == "" {
			addErr("destructive-rollback", where, "destructive item %s must state how to roll back", it.ID)
		}
		if it.Risk != "" && !levelPattern.MatchString(strings.ToLower(it.Risk)) {
			addErr("item-risk", where, "item %s has unknown risk level %q", it.ID, it.Risk)
		}
		if it.Risk == LevelHigh && strings.TrimSpace(it.Rollback) == "" && !it.Destructive {
			addWarn("high-risk-rollback", where, "high-risk item %s has no rollback plan", it.ID)
		}
		if it.Estimate != "" {
			switch strings.ToUpper(strings.TrimSpace(it.Estimate)) {
			case "S", "M", "L":
			default:
				addErr("item-estimate", where, "item %s estimate %q must be S, M or L", it.ID, it.Estimate)
			}
		} else {
			addWarn("item-estimate", where, "item %s has no size estimate (S, M or L)", it.ID)
		}
		if strings.TrimSpace(it.OwnerRole) == "" && len(it.Verify) > 0 {
			addWarn("item-owner", where, "item %s has no owner_role for delegation", it.ID)
		}
		for j, raw := range it.OwnedPaths {
			if problem := ownedPathProblem(raw); problem != "" {
				addErr("owned-path", where, "item %s owned_paths[%d] %q %s", it.ID, j, raw, problem)
			}
		}
		if len(it.OwnedPaths) == 0 && len(it.Verify) > 0 {
			addWarn("item-owned-paths", where, "item %s has verify commands but no owned_paths; declare what it may change", it.ID)
		}
		for _, dep := range it.DependsOn {
			switch {
			case dep == it.ID:
				addErr("dep-self", where, "item %s depends on itself", it.ID)
			case !itemSet[dep]:
				addErr("dep-unknown", where, "item %s depends on unknown item %q", it.ID, dep)
			}
		}
		seenDep := map[string]bool{}
		for _, dep := range it.DependsOn {
			if seenDep[dep] {
				addErr("dep-duplicate", where, "item %s lists dependency %s more than once", it.ID, dep)
			}
			seenDep[dep] = true
		}
	}

	// Dependency graph: cycles and parallel ownership conflicts.
	g := Analyze(p)
	if len(g.Cycle) > 0 {
		addErr("dep-cycle", "items", "dependency cycle: %s", strings.Join(g.Cycle, " -> "))
	} else {
		for _, conflict := range overlapsWithinLayer(p, g.Layers) {
			parts := strings.SplitN(conflict, ": ", 2)
			addErr("ownership-conflict", "items", "independent items %s both own %s; add a dependency or split ownership so parallel work never writes the same path", parts[0], parts[1])
		}
	}

	for _, t := range p.Triggers {
		if !slices.Contains(AllTriggerKinds, t.Kind) {
			addErr("trigger-kind", t.ID, "trigger %s has unknown kind %q", t.ID, t.Kind)
		}
		if strings.TrimSpace(t.Condition) == "" {
			addErr("trigger-condition", t.ID, "trigger %s has no observable condition", t.ID)
		}
	}
	if len(p.Triggers) == 0 && len(p.Items) > 3 {
		addWarn("trigger-none", "plan", "no replan triggers; name the conditions that should send the work back to planning")
	}

	// Budgets.
	if p.Budget.MaxItems > 0 && len(p.Items) > p.Budget.MaxItems {
		addErr("budget-items", "budget", "%d items exceed the declared budget of %d", len(p.Items), p.Budget.MaxItems)
	}
	if p.Budget.MaxFiles > 0 {
		if n := len(OwnedPaths(p)); n > p.Budget.MaxFiles {
			addErr("budget-files", "budget", "%d owned paths exceed the declared budget of %d", n, p.Budget.MaxFiles)
		}
	}
	if p.Budget.MaxItems < 0 || p.Budget.MaxFiles < 0 || p.Budget.MaxAgents < 0 || p.Budget.MaxMinutes < 0 {
		addErr("budget-negative", "budget", "budget values cannot be negative")
	}
	if p.Budget.MaxAgents > 16 {
		addErr("budget-agents", "budget", "max_agents cannot exceed 16")
	}

	// Advisory completeness checks for nontrivial plans.
	if len(p.Items) > 2 {
		if len(p.NonGoals) == 0 {
			addWarn("non-goals-none", "plan", "no non_goals; state what is out of scope to prevent scope creep")
		}
		if len(p.Constraints) == 0 {
			addWarn("constraints-none", "plan", "no constraints; record compatibility, style or environment limits")
		}
		if len(p.Risks) == 0 {
			addWarn("risks-none", "plan", "no risks; name what could go wrong and its trigger")
		}
		if len(p.Assumptions) == 0 {
			addWarn("assumptions-none", "plan", "no assumptions; record beliefs the request did not settle and how to validate them")
		}
		if len(p.Milestones) < 2 && len(p.Items) > 8 {
			addWarn("large-plan", "plan", "%d items in one milestone; split into reviewable milestones", len(p.Items))
		}
	}
	return out
}

func ownedPathProblem(raw string) string {
	value := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if value == "" {
		return "is empty"
	}
	if len(value) > MaxPathLen {
		return "is longer than allowed"
	}
	if strings.ContainsAny(value, "*?:|\x00\r\n") {
		return "must be a literal path without wildcards or special characters"
	}
	if strings.HasPrefix(value, "/") || strings.Contains(value, ":") || path.IsAbs(value) {
		return "must be project-relative"
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "must stay inside the project"
	}
	return ""
}

// SplitProblems returns errors and warnings separately.
func SplitProblems(problems []Problem) (errs, warnings []Problem) {
	for _, p := range problems {
		if p.Severity == SeverityError {
			errs = append(errs, p)
		} else {
			warnings = append(warnings, p)
		}
	}
	return errs, warnings
}

// FormatProblems renders problems as lines for tool and CLI output.
func FormatProblems(problems []Problem) string {
	var b strings.Builder
	for _, p := range problems {
		b.WriteString("- [")
		b.WriteString(p.Severity)
		b.WriteString("] ")
		if p.Where != "" && p.Where != "plan" {
			b.WriteString(p.Where + ": ")
		}
		b.WriteString(p.Message)
		b.WriteByte('\n')
	}
	return b.String()
}

// AutoProceed reports whether a small, low-risk plan may be approved without
// asking the user. The rules are deterministic and never override a failed
// lint or missing review.
func AutoProceed(p *Plan) (bool, string) {
	if p == nil {
		return false, "there is no plan"
	}
	const maxAutoItems = 8
	errs, _ := SplitProblems(Lint(p))
	if len(errs) > 0 {
		return false, fmt.Sprintf("the plan has %d lint error(s)", len(errs))
	}
	if len(p.Items) > maxAutoItems {
		return false, fmt.Sprintf("it has %d items (auto approval allows %d)", len(p.Items), maxAutoItems)
	}
	if p.Budget.MaxItems > maxAutoItems {
		return false, fmt.Sprintf("its budget allows %d items (auto approval allows %d)", p.Budget.MaxItems, maxAutoItems)
	}
	for _, it := range p.Items {
		if it.Destructive {
			return false, fmt.Sprintf("item %s is destructive", it.ID)
		}
		if strings.EqualFold(strings.TrimSpace(it.Risk), LevelHigh) {
			return false, fmt.Sprintf("item %s is high risk", it.ID)
		}
		for _, raw := range it.OwnedPaths {
			lower := strings.ToLower(normalizePath(raw))
			for _, sensitive := range sensitivePlanPaths {
				if strings.Contains(lower, sensitive) {
					return false, fmt.Sprintf("item %s touches %s, a build, CI, dependency or credential path", it.ID, raw)
				}
			}
		}
	}
	return true, ""
}

var sensitivePlanPaths = []string{
	".github/", ".gitlab-ci", ".circleci/", "dockerfile", "docker-compose", "go.mod", "go.sum",
	"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "cargo.toml", "cargo.lock",
	".env", ".ssh/", "secrets", "credentials", "id_rsa", ".npmrc", "makefile", "taskfile",
}
