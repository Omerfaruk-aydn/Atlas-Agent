package speccore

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

// Problem is one deterministic quality finding about a specification.
type Problem struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Where    string `json:"where,omitempty"`
	Message  string `json:"message"`
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$`)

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
// specification quality; Lint does that.
func Validate(s *Spec) error {
	if s == nil {
		return fmt.Errorf("specification is required")
	}
	if !specIDPattern.MatchString(s.ID) {
		return fmt.Errorf("specification id %q must match %s", s.ID, specIDPattern)
	}
	if s.Version < 1 {
		return fmt.Errorf("specification version must be at least 1")
	}
	if !s.Status.Valid() {
		return fmt.Errorf("unknown specification status %q", s.Status)
	}
	if strings.TrimSpace(s.Title) == "" {
		return fmt.Errorf("title is required")
	}
	if utf8.RuneCountInString(s.Title) > MaxShortText {
		return fmt.Errorf("title is longer than %d characters", MaxShortText)
	}
	if strings.TrimSpace(s.Goal) == "" {
		return fmt.Errorf("goal is required")
	}
	if utf8.RuneCountInString(s.Goal) > MaxTextLen {
		return fmt.Errorf("goal is longer than %d characters", MaxTextLen)
	}
	if utf8.RuneCountInString(s.Summary) > MaxTextLen {
		return fmt.Errorf("summary is longer than %d characters", MaxTextLen)
	}
	if len(s.NonGoals) > MaxListLen || len(s.Constraints) > MaxListLen || len(s.Owners) > MaxListLen ||
		len(s.Tags) > MaxListLen || len(s.Requirements) > MaxRequirements || len(s.Decisions) > MaxListLen ||
		len(s.Verify) > 16 || len(s.Approvals) > 50 || len(s.Reviews) > 50 || len(s.Verifications) > 50 ||
		len(s.Revisions) > 200 {
		return fmt.Errorf("specification exceeds the allowed collection bounds (at most %d requirements, %d entries per other list)", MaxRequirements, MaxListLen)
	}
	reqIDs := map[string]bool{}
	for i, req := range s.Requirements {
		if !idPattern.MatchString(req.ID) {
			return fmt.Errorf("requirements[%d]: requirement id %q must match %s", i, req.ID, idPattern)
		}
		if reqIDs[req.ID] {
			return fmt.Errorf("requirements[%d]: duplicate requirement id %q", i, req.ID)
		}
		reqIDs[req.ID] = true
		if strings.TrimSpace(req.Text) == "" {
			return fmt.Errorf("requirement %s has no text", req.ID)
		}
		if utf8.RuneCountInString(req.Text) > MaxTextLen {
			return fmt.Errorf("requirement %s text is longer than %d characters", req.ID, MaxTextLen)
		}
		if utf8.RuneCountInString(req.Title) > MaxShortText {
			return fmt.Errorf("requirement %s title is longer than %d characters", req.ID, MaxShortText)
		}
		if !req.Priority.Valid() {
			return fmt.Errorf("requirement %s has unknown priority %q", req.ID, req.Priority)
		}
		if len(req.Acceptance) > MaxListLen || len(req.Verify) > MaxListLen || len(req.Inspect) > MaxListLen ||
			len(req.Paths) > MaxListLen || len(req.DependsOn) > MaxListLen {
			return fmt.Errorf("requirement %s exceeds field bounds", req.ID)
		}
		for j, cmd := range req.Verify {
			if len(cmd) > 1000 {
				return fmt.Errorf("requirement %q verify[%d] is longer than 1000 bytes", req.ID, j)
			}
		}
	}
	decIDs := map[string]bool{}
	for i, dec := range s.Decisions {
		if !idPattern.MatchString(dec.ID) {
			return fmt.Errorf("decisions[%d]: decision id %q must match %s", i, dec.ID, idPattern)
		}
		if decIDs[dec.ID] {
			return fmt.Errorf("decisions[%d]: duplicate decision id %q", i, dec.ID)
		}
		decIDs[dec.ID] = true
		if !slices.Contains(AllDecisionStatuses, dec.Status) {
			return fmt.Errorf("decision %s has unknown status %q", dec.ID, dec.Status)
		}
		if len(dec.Alternatives) > MaxListLen {
			return fmt.Errorf("decision %s exceeds field bounds", dec.ID)
		}
	}
	for i, cmd := range s.Verify {
		if len(cmd) > 1000 {
			return fmt.Errorf("verify[%d] is longer than 1000 bytes", i)
		}
	}
	for _, a := range s.Approvals {
		if a.Digest == "" {
			return fmt.Errorf("approval is missing its definition digest")
		}
		switch a.Mode {
		case "", ApprovalAlways, ApprovalAuto, ApprovalTurbo:
		default:
			return fmt.Errorf("unknown approval mode %q", a.Mode)
		}
	}
	for _, r := range s.Reviews {
		if r.Digest == "" {
			return fmt.Errorf("review is missing its definition digest")
		}
		if r.Verdict != VerdictPass && r.Verdict != VerdictFail {
			return fmt.Errorf("unknown review verdict %q", r.Verdict)
		}
	}
	for _, v := range s.Verifications {
		if v.Digest == "" {
			return fmt.Errorf("verification is missing its definition digest")
		}
		if len(v.Evidence) > MaxEvidence {
			return fmt.Errorf("verification exceeds %d evidence entries", MaxEvidence)
		}
		for j, ev := range v.Evidence {
			if len(ev.RequirementIDs) > MaxListLen {
				return fmt.Errorf("verification evidence[%d] names more than %d requirements", j, MaxListLen)
			}
			for _, id := range ev.RequirementIDs {
				if !idPattern.MatchString(id) {
					return fmt.Errorf("verification evidence[%d] has invalid requirement id %q", j, id)
				}
			}
		}
	}
	return nil
}

// Lint reports deterministic quality problems that block approval or warn
// about weak specifications.
func Lint(s *Spec) []Problem {
	if s == nil {
		return []Problem{errProblem("spec-missing", "spec", "specification is missing")}
	}
	var out []Problem
	addErr := func(code, where, format string, args ...any) {
		out = append(out, errProblem(code, where, format, args...))
	}
	addWarn := func(code, where, format string, args ...any) {
		out = append(out, warnProblem(code, where, format, args...))
	}
	if strings.TrimSpace(s.Title) == "" {
		addErr("title", "spec", "title is empty; name the capability concisely")
	} else if utf8.RuneCountInString(s.Title) > 100 {
		addWarn("title-long", "spec", "title is long (%d characters); keep it scannable", utf8.RuneCountInString(s.Title))
	}
	if strings.TrimSpace(s.Goal) == "" {
		addErr("goal", "spec", "goal is empty; state the one-sentence observable outcome")
	} else if utf8.RuneCountInString(s.Goal) > 240 {
		addWarn("goal-long", "spec", "goal is long (%d characters); keep the one-sentence outcome and move detail to requirements", utf8.RuneCountInString(s.Goal))
	}
	if len(s.Requirements) == 0 {
		addErr("requirements-empty", "spec", "requirements are empty; every specification needs testable obligations")
	}
	mustCount := 0
	reqByID := map[string]Requirement{}
	for _, req := range s.Requirements {
		if req.Priority == PriorityMust {
			mustCount++
		}
	}
	if len(s.Requirements) > 0 && mustCount == 0 {
		addErr("no-must-requirement", "spec", "no requirement has priority must; at least one obligation defines done")
	}
	dupCheck := func(kind string, ids []string) {
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				addErr(kind+"-duplicate-id", id, "duplicate %s id %q", kind, id)
			}
			seen[id] = true
		}
	}
	reqIDList := make([]string, 0, len(s.Requirements))
	for _, r := range s.Requirements {
		reqIDList = append(reqIDList, r.ID)
	}
	decIDList := make([]string, 0, len(s.Decisions))
	for _, d := range s.Decisions {
		decIDList = append(decIDList, d.ID)
	}
	dupCheck("requirement", reqIDList)
	dupCheck("decision", decIDList)

	for _, req := range s.Requirements {
		reqByID[req.ID] = req
		where := req.ID
		if strings.TrimSpace(req.Text) == "" {
			addErr("requirement-text", where, "requirement %s has no text", req.ID)
		}
		if strings.TrimSpace(req.Title) == "" {
			addWarn("requirement-title", where, "requirement %s has no short title", req.ID)
		}
		if len(req.Acceptance) == 0 {
			addErr("acceptance-empty", where, "requirement %s has no acceptance criteria; done must be observable", req.ID)
		}
		for i, criterion := range req.Acceptance {
			norm := normalizedWhitespace(criterion)
			if vagueCriteria[norm] {
				addErr("acceptance-vague", where, "requirement %s acceptance[%d] %q is not observable; state the concrete behavior or result", req.ID, i, criterion)
			}
			if utf8.RuneCountInString(criterion) > 500 {
				addWarn("acceptance-long", where, "requirement %s acceptance[%d] is long (%d characters)", req.ID, i, utf8.RuneCountInString(criterion))
			}
		}
		if len(req.Verify) == 0 && len(req.Inspect) == 0 {
			addErr("no-verification", where, "requirement %s has no verification; add a verify command or an inspect criterion", req.ID)
		}
		for i, cmd := range req.Verify {
			if strings.TrimSpace(cmd) == "" {
				addErr("verify-empty", where, "requirement %s verify[%d] is empty", req.ID, i)
				continue
			}
			if problem := workplan.CheckProblem(cmd); problem != "" {
				addErr("verify-command", where, "requirement %s check `%s` %s", req.ID, strings.TrimSpace(cmd), problem)
			}
		}
		if len(req.Verify) == 0 && len(req.Inspect) > 0 {
			addWarn("inspect-only", where, "requirement %s is verified only by inspection; add a command that exits 0 where feasible", req.ID)
		}
		if len(req.Paths) == 0 {
			addWarn("requirement-paths", where, "requirement %s links no project paths; traceability to code and tests is weaker", req.ID)
		}
		for _, raw := range req.Paths {
			if problem := pathProblem(raw); problem != "" {
				addErr("path-invalid", where, "requirement %s path %q %s", req.ID, raw, problem)
				continue
			}
			lower := strings.ToLower(normalizePath(raw))
			for _, sensitive := range sensitiveSpecPaths {
				if strings.Contains(lower, sensitive) {
					addWarn("path-sensitive", where, "requirement %s path %q touches a build, CI, dependency or credential path", req.ID, raw)
					break
				}
			}
		}
		for _, dep := range req.DependsOn {
			if dep == req.ID {
				addErr("requirement-dep-self", where, "requirement %s depends on itself", req.ID)
			}
		}
	}
	for _, req := range s.Requirements {
		for _, dep := range req.DependsOn {
			if dep == req.ID {
				continue
			}
			if _, ok := reqByID[dep]; !ok {
				addErr("requirement-dep-unknown", req.ID, "requirement %s depends on unknown requirement %q", req.ID, dep)
			}
		}
	}
	if cycle := requirementCycle(s.Requirements); len(cycle) > 0 {
		addErr("requirement-cycle", "spec", "requirement dependencies form a cycle: %s", strings.Join(cycle, " -> "))
	}
	for _, dec := range s.Decisions {
		where := dec.ID
		if strings.TrimSpace(dec.Title) == "" {
			addErr("decision-title", where, "decision %s has no title", dec.ID)
		}
		if strings.TrimSpace(dec.Choice) == "" {
			addErr("decision-choice", where, "decision %s has no choice", dec.ID)
		}
		if strings.TrimSpace(dec.Rationale) == "" {
			addErr("decision-rationale", where, "decision %s has no rationale; record why this option won", dec.ID)
		}
		if dec.Status == DecisionSuperseded && strings.TrimSpace(dec.SupersededBy) == "" {
			addWarn("decision-superseded-by", where, "decision %s is superseded but names no replacement decision", dec.ID)
		}
	}
	for i, cmd := range s.Verify {
		where := fmt.Sprintf("verify[%d]", i)
		if strings.TrimSpace(cmd) == "" {
			addErr("verify-empty", where, "contract verify command is empty")
			continue
		}
		if problem := workplan.CheckProblem(cmd); problem != "" {
			addErr("verify-command", where, "contract check `%s` %s", strings.TrimSpace(cmd), problem)
		}
	}
	if len(s.Verify) == 0 && len(s.Requirements) > 0 {
		addWarn("verify-none", "spec", "no contract-level verify commands; add the command that proves the whole specification")
	}
	if len(s.Requirements) > 2 {
		if len(s.NonGoals) == 0 {
			addWarn("non-goals-none", "spec", "no non_goals; state what is out of scope to prevent scope creep")
		}
		if len(s.Constraints) == 0 {
			addWarn("constraints-none", "spec", "no constraints; record compatibility, style or environment limits")
		}
	}
	switch s.Status {
	case StatusApproved, StatusImplementing, StatusVerified:
		if _, ok := s.Approved(s.Digest); !ok {
			addErr("approval-missing", "spec", "specification is %s without an approval bound to digest %s; approve the current definition", s.Status, ShortDigest(s.Digest))
		}
	}
	if s.Status == StatusVerified {
		if _, ok := s.LatestVerification(s.Digest); !ok {
			addErr("verification-missing", "spec", "specification is verified without a verification record for digest %s", ShortDigest(s.Digest))
		}
	}
	if s.Status == StatusSuperseded && strings.TrimSpace(s.SupersededBy) == "" {
		addErr("superseded-by", "spec", "specification is superseded but names no replacement")
	}
	return out
}

func requirementCycle(reqs []Requirement) []string {
	adj := make(map[string][]string, len(reqs))
	for _, r := range reqs {
		adj[r.ID] = r.DependsOn
	}
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := map[string]int{}
	var stack []string
	var visit func(string) []string
	visit = func(id string) []string {
		color[id] = gray
		stack = append(stack, id)
		for _, dep := range adj[id] {
			if _, ok := adj[dep]; !ok {
				continue
			}
			switch color[dep] {
			case gray:
				for i, v := range stack {
					if v == dep {
						return append(append([]string(nil), stack[i:]...), dep)
					}
				}
			case white:
				if cycle := visit(dep); len(cycle) > 0 {
					return cycle
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[id] = black
		return nil
	}
	for _, r := range reqs {
		if color[r.ID] == white {
			if cycle := visit(r.ID); len(cycle) > 0 {
				return cycle
			}
		}
	}
	return nil
}

func pathProblem(raw string) string {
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
		if p.Where != "" && p.Where != "spec" {
			b.WriteString(p.Where + ": ")
		}
		b.WriteString(p.Message)
		b.WriteByte('\n')
	}
	return b.String()
}
