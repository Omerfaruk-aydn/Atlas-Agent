package subagents

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// RoleContract separates responsibility and routing from provider/model choice.
type RoleContract struct {
	TaskTypes         []string `yaml:"task_types" json:"task_types"`
	Responsibilities  []string `yaml:"responsibilities" json:"responsibilities"`
	Inputs            []string `yaml:"inputs" json:"inputs"`
	Outputs           []string `yaml:"outputs" json:"outputs"`
	Completion        []string `yaml:"completion" json:"completion"`
	DecisionRights    []string `yaml:"decision_rights,omitempty" json:"decision_rights,omitempty"`
	OutOfScope        []string `yaml:"out_of_scope,omitempty" json:"out_of_scope,omitempty"`
	StopConditions    []string `yaml:"stop_conditions,omitempty" json:"stop_conditions,omitempty"`
	EvidenceRequired  []string `yaml:"evidence_required,omitempty" json:"evidence_required,omitempty"`
	RequiredTools     []string `yaml:"required_tools,omitempty" json:"required_tools,omitempty"`
	IndependentReview bool     `yaml:"independent_review,omitempty" json:"independent_review,omitempty"`
}

func (r *RoleContract) Validate() error {
	if r == nil {
		return nil
	}
	for _, list := range [][]string{r.TaskTypes, r.Responsibilities, r.Inputs, r.Outputs, r.Completion} {
		if len(list) == 0 || len(list) > 16 {
			return fmt.Errorf("role contract lists require 1-16 entries")
		}
		for _, entry := range list {
			if strings.TrimSpace(entry) == "" || len(entry) > 512 {
				return fmt.Errorf("invalid role contract entry")
			}
		}
	}
	if len(r.RequiredTools) > 32 {
		return fmt.Errorf("too many required tools")
	}
	for _, list := range [][]string{r.DecisionRights, r.OutOfScope, r.StopConditions, r.EvidenceRequired} {
		if len(list) > 16 {
			return fmt.Errorf("role policy lists require at most 16 entries")
		}
		for _, entry := range list {
			if strings.TrimSpace(entry) == "" || len(entry) > 512 {
				return fmt.Errorf("invalid role policy entry")
			}
		}
	}
	for _, tool := range r.RequiredTools {
		if !namePattern.MatchString(strings.ReplaceAll(tool, "_", "-")) {
			return fmt.Errorf("invalid required tool %q", tool)
		}
	}
	return nil
}

func (s *Subagent) RolePrompt() string {
	if s.Contract == nil {
		return ""
	}
	data, _ := json.Marshal(s.Contract)
	bindings, _ := json.Marshal(s.PreferredSkills)
	return "\n\n<role_contract>\n" + string(data) + "\nPreferred skill names: " + string(bindings) + ". Use selected role guidance when applicable; unavailable skills do not grant substitute capabilities.\nUse the assignment's owned paths and acceptance criteria as the task boundary. " +
		"Missing inputs must be investigated or reported as blocked. Report actual checks and unresolved risks; do not infer successful execution. " +
		"Decision rights describe routine choices inside the assignment; they do not grant new tool permissions or publication authority. Stop only the affected dependency and continue independent authorized work. " +
		"For workflow assignments return only the requested JSON handoff. The coordinator independently integrates and verifies completion.\n</role_contract>"
}

// AutoMode is the explicit configuration value that enables automatic mode
// selection. An empty SessionMode carries the same meaning.
const AutoMode = "auto"

// AutoStrongScore is the minimum Route score produced when inferTaskType or an
// explicit TaskType matches a specialist's contract.
const AutoStrongScore = 100

// AutoMinKeywordScore is the minimum keyword overlap score required for
// automatic mode selection when inferTaskType did not identify a task type.
// Requiring at least two overlapping distinctive words avoids switching modes
// on a single coincidental word match.
const AutoMinKeywordScore = 2

// IsAutoSessionMode reports whether configured leaves session mode selection
// to the automatic router (empty or "auto", case-insensitively).
func IsAutoSessionMode(configured string) bool {
	trimmed := strings.TrimSpace(configured)
	return trimmed == "" || strings.EqualFold(trimmed, AutoMode)
}

// RouteRequest supplies explicit task requirements; text inference is a fallback.
type RouteRequest struct {
	Prompt        string   `json:"prompt"`
	TaskType      string   `json:"task_type,omitempty"`
	RequiredTools []string `json:"required_tools,omitempty"`
	Output        string   `json:"output,omitempty"`
	// Exclude lists mode names (case-insensitive) that Route must skip.
	Exclude []string `json:"-"`
}

// RouteResult describes the specialist selected by Route or AutoRoute.
type RouteResult struct {
	Agent  *Subagent `json:"-"`
	Name   string    `json:"agent"`
	Reason string    `json:"reason"`
	Score  int       `json:"score,omitempty"`
}

// Route filters incompatible capabilities before ranking task and output matches.
func Route(all []*Subagent, req RouteRequest, available []string) (RouteResult, bool) {
	taskType := strings.ToLower(strings.TrimSpace(req.TaskType))
	if taskType == "" {
		taskType = inferTaskType(req.Prompt)
	}
	promptWords := matchWords(req.Prompt)
	var best *Subagent
	bestScore := 0
	for _, s := range all {
		if slices.ContainsFunc(req.Exclude, func(name string) bool {
			return strings.EqualFold(name, s.Name)
		}) {
			continue
		}
		required := append([]string{}, req.RequiredTools...)
		if s.Contract != nil {
			required = append(required, s.Contract.RequiredTools...)
		}
		compatible := true
		for _, tool := range required {
			if !s.SupportsTool(tool) || (available != nil && !slices.Contains(available, tool)) {
				compatible = false
				break
			}
		}
		if !compatible {
			continue
		}
		score := overlapCount(promptWords, matchWords(s.Name+" "+s.Description))
		if s.Contract != nil && taskType != "" {
			if !slices.Contains(s.Contract.TaskTypes, taskType) {
				continue
			}
			score += AutoStrongScore
		} else if req.TaskType != "" {
			continue
		}
		if req.Output != "" {
			if s.Contract == nil || !slices.Contains(s.Contract.Outputs, req.Output) {
				continue
			}
			score += 50
		}
		if score > bestScore {
			best, bestScore = s, score
		}
	}
	if best == nil {
		return RouteResult{}, false
	}
	return RouteResult{
		Agent:  best,
		Name:   best.Name,
		Reason: fmt.Sprintf("task_type=%s; compatible tools; score=%d", taskType, bestScore),
		Score:  bestScore,
	}, true
}

// AutoRoute selects the best-matching mode for prompt using Route while
// excluding OrchestratorMode and rejecting low-confidence matches. Returns
// false when the prompt does not clearly match a specialist, signalling the
// caller to stay on the ordinary coder prompt or its sticky active mode.
func AutoRoute(all []*Subagent, prompt string, available []string) (RouteResult, bool) {
	if strings.TrimSpace(prompt) == "" {
		return RouteResult{}, false
	}
	res, ok := Route(all, RouteRequest{
		Prompt:  prompt,
		Exclude: []string{OrchestratorMode},
	}, available)
	if !ok {
		return RouteResult{}, false
	}
	if strings.EqualFold(res.Name, OrchestratorMode) {
		return RouteResult{}, false
	}
	if res.Score < AutoStrongScore && res.Score < AutoMinKeywordScore {
		return RouteResult{}, false
	}
	return res, true
}

// SupportsTool matches the restricted specialist policy without granting tools.
func (s *Subagent) SupportsTool(tool string) bool {
	if len(s.Tools) > 0 && !slices.Contains(s.Tools, tool) {
		return false
	}
	if s.ReadOnly {
		if slices.Contains(CommandTools, tool) {
			return s.AllowCommands
		}
		return slices.Contains(ReadTools, tool)
	}
	if len(s.Tools) == 0 && slices.Contains([]string{"agent", "delegate", "orchestrate", "debate", "workflow", "worktree"}, tool) {
		return false
	}
	return true
}

var (
	CommandTools = []string{"bash", "test_run", "lint_run", "verify", "job_output", "job_kill"}
	ReadTools    = []string{"view", "glob", "grep", "ls", "lsp_symbols", "lsp_definition", "lsp_call_hierarchy", "lsp_references", "lsp_edit_plan", "git_status", "git_diff", "git_log", "git_blame", "import_graph", "impact_analysis", "api_surface", "design_search", "project_map", "sourcegraph", "web_search", "fetch", "usage", "session_search"}
)

// foldTurkish lowercases s and folds Turkish diacritics to ASCII equivalents
// so both diacritic ("erişilebilirlik", "arayüz") and ASCII-typed Turkish
// ("erisilebilirlik", "arayuz") match the same routing keywords.
func foldTurkish(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case 'İ', 'I', 'ı':
			b.WriteByte('i')
		case 'Ş', 'ş':
			b.WriteByte('s')
		case 'Ğ', 'ğ':
			b.WriteByte('g')
		case 'Ü', 'ü':
			b.WriteByte('u')
		case 'Ö', 'ö':
			b.WriteByte('o')
		case 'Ç', 'ç':
			b.WriteByte('c')
		case '\u0307':
			// Drop combining dot above produced by lowercasing 'İ'.
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func hasWordPrefix(words []string, prefix string) bool {
	for _, w := range words {
		if strings.HasPrefix(w, prefix) {
			return true
		}
	}
	return false
}

func inferTaskType(prompt string) string {
	lowered := foldTurkish(prompt)
	words := strings.FieldsFunc(lowered, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if (slices.Contains(words, "visual") || slices.Contains(words, "gorsel")) && (slices.Contains(words, "review") || slices.Contains(words, "kontrol") || slices.Contains(words, "incele")) {
		return "visual-quality"
	}
	// Work on a computer connected through /support is IT support whatever
	// the symptom; "inspect" or "error" there still means the remote
	// computer, so this precedes review and debug.
	for _, phrase := range []string{"uzak destek", "uzaktan destek", "remote support", "it support", "bt destek", "bt uzman", "sistem analist", "karsi bilgisayar", "karsidaki bilgisayar", "bagli bilgisayar", "baglandigim bilgisayar", "connected computer", "supported computer", "destek oturumu", "support session", "helpdesk"} {
		if strings.Contains(lowered, phrase) {
			return "it-support"
		}
	}
	// Accessibility and WCAG audits are specialized frontend work even when
	// phrased with generic inspection verbs like "review" or "incele".
	for _, word := range []string{"accessibility", "a11y", "wcag", "aria"} {
		if slices.Contains(words, word) {
			return "frontend"
		}
	}
	if hasWordPrefix(words, "erisilebilir") {
		return "frontend"
	}
	// Review and diagnosis take precedence over the subject being inspected.
	for _, group := range []struct {
		kind     string
		words    []string
		prefixes []string
	}{
		{"review", []string{"review", "incele", "denetle"}, nil},
		{"debug", []string{"debug", "diagnose", "reproduce", "hata"}, nil},
		{"test", []string{"test", "tests", "testing", "regression"}, nil},
		{"security", []string{"security", "vulnerability", "guvenlik"}, nil},
		{"architecture", []string{"architecture", "architect", "mimari"}, nil},
		{"planning", []string{"plan", "planner", "planning", "planla"}, nil},
		{"template", []string{"template", "templates", "sablon", "sablonu"}, nil},
		{"presentation", []string{"presentation", "presentations", "slides", "pptx", "sunum", "slayt"}, nil},
		{"document", []string{"docx", "pdf", "document", "belge"}, nil},
		{"data-analysis", []string{"spreadsheet", "xlsx", "csv", "analytics", "istatistik", "tablo"}, nil},
		{"desktop", []string{"desktop", "masaustu", "computer"}, nil},
		{"browser", []string{"browser"}, []string{"tarayici"}},
		{"integration", []string{"mcp", "connector", "integration", "entegrasyon"}, nil},
		{"operations", []string{"slack", "calendar", "takvim", "toplanti", "scheduling"}, nil},
		{"motion", []string{"motion", "animation", "animasyon", "animasyonu"}, nil},
		{"product-design", []string{"figma", "tasarla", "tasarimi", "designer"}, nil},
		{"frontend", []string{"frontend", "ui", "ux", "responsive", "html", "css", "dom"}, []string{"arayuz"}},
		{"backend", []string{"backend", "api", "database", "veritabani"}, nil},
		{"docs", []string{"documentation", "docs", "dokumantasyon"}, nil},
		{"refactor", []string{"refactor", "refactoring"}, nil},
		{"research", []string{"research", "investigate", "arastir"}, nil},
	} {
		for _, word := range group.words {
			if slices.Contains(words, word) {
				return group.kind
			}
		}
		for _, prefix := range group.prefixes {
			if hasWordPrefix(words, prefix) {
				return group.kind
			}
		}
	}
	return ""
}
