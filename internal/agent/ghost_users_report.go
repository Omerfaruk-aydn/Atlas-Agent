package agent

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

var (
	ghostValidSeverities = []string{"blocker", "major", "minor", "polish"}
	ghostValidCategories = []string{"functional", "accessibility", "performance", "copy", "layout", "security"}
)

// GhostFinding is a single UX bug reported by one persona sub-agent.
type GhostFinding struct {
	ID         string   `json:"id"`
	Persona    string   `json:"persona"`
	Severity   string   `json:"severity"`
	Category   string   `json:"category"`
	Title      string   `json:"title"`
	Steps      []string `json:"steps"`
	Expected   string   `json:"expected"`
	Actual     string   `json:"actual"`
	URL        string   `json:"url"`
	Screenshot string   `json:"screenshot"`
	Selector   string   `json:"selector,omitempty"`
}

// GhostPersonaOutput is the structured JSON reply every persona sub-agent
// must return according to ghostPersonaResultSchema.
type GhostPersonaOutput struct {
	Findings       []GhostFinding `json:"findings"`
	GoalsCompleted []string       `json:"goals_completed"`
	GoalsFailed    []string       `json:"goals_failed"`
	Summary        string         `json:"summary"`
}

// GhostMergedFinding is a deduplicated finding aggregated across one or more
// personas.
type GhostMergedFinding struct {
	ID          string   `json:"id"`
	Personas    []string `json:"personas"`
	Severity    string   `json:"severity"`
	Category    string   `json:"category"`
	Title       string   `json:"title"`
	Steps       []string `json:"steps"`
	Expected    string   `json:"expected"`
	Actual      string   `json:"actual"`
	URL         string   `json:"url"`
	Selector    string   `json:"selector,omitempty"`
	Screenshot  string   `json:"screenshot,omitempty"`
	Screenshots []string `json:"screenshots,omitempty"`
}

// GhostPersonaReport summarizes one persona's execution in the final report.
type GhostPersonaReport struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Viewport       GhostViewport `json:"viewport"`
	Status         string        `json:"status"`
	FindingCount   int           `json:"finding_count"`
	GoalsCompleted []string      `json:"goals_completed"`
	GoalsFailed    []string      `json:"goals_failed"`
	Summary        string        `json:"summary"`
	Screenshots    []string      `json:"screenshots,omitempty"`
	Error          string        `json:"error,omitempty"`
}

// GhostReportSummary holds aggregate finding counts by severity and category.
type GhostReportSummary struct {
	TotalFindings     int            `json:"total_findings"`
	RawFindings       int            `json:"raw_findings"`
	DeduplicatedCount int            `json:"deduplicated_count"`
	BySeverity        map[string]int `json:"by_severity"`
	ByCategory        map[string]int `json:"by_category"`
}

// GhostReport is the complete machine-readable report written to report.json
// and rendered to report.md.
type GhostReport struct {
	RunID      string               `json:"run_id"`
	URL        string               `json:"url"`
	StartedAt  string               `json:"started_at"`
	FinishedAt string               `json:"finished_at"`
	Goals      []string             `json:"goals,omitempty"`
	Summary    GhostReportSummary   `json:"summary"`
	Personas   []GhostPersonaReport `json:"personas"`
	Findings   []GhostMergedFinding `json:"findings"`
}

// ghostPersonaResultSchema returns the JSON Schema enforced on each persona
// sub-agent's final reply via compileResultSchema.
func ghostPersonaResultSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"required": []string{
			"findings",
			"goals_completed",
			"goals_failed",
			"summary",
		},
		"properties": map[string]any{
			"findings": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"required": []string{
						"id",
						"persona",
						"severity",
						"category",
						"title",
						"steps",
						"expected",
						"actual",
						"url",
						"screenshot",
					},
					"properties": map[string]any{
						"id":       map[string]any{"type": "string"},
						"persona":  map[string]any{"type": "string"},
						"severity": map[string]any{"type": "string", "enum": ghostValidSeverities},
						"category": map[string]any{"type": "string", "enum": ghostValidCategories},
						"title":    map[string]any{"type": "string"},
						"steps": map[string]any{
							"type":  "array",
							"items": map[string]any{"type": "string"},
						},
						"expected":   map[string]any{"type": "string"},
						"actual":     map[string]any{"type": "string"},
						"url":        map[string]any{"type": "string"},
						"screenshot": map[string]any{"type": "string"},
						"selector":   map[string]any{"type": "string"},
					},
				},
			},
			"goals_completed": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
			"goals_failed": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
			"summary": map[string]any{"type": "string"},
		},
	}
}

// parseGhostPersonaOutput extracts and parses a persona sub-agent's JSON
// response into GhostPersonaOutput, normalizing severity/category and
// ensuring every finding carries the persona's ID.
func parseGhostPersonaOutput(raw, personaID string) (GhostPersonaOutput, error) {
	body, ok := extractJSON(raw)
	if !ok {
		return GhostPersonaOutput{}, fmt.Errorf("persona %q reply contained no JSON object", personaID)
	}
	var out GhostPersonaOutput
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		return GhostPersonaOutput{}, fmt.Errorf("persona %q reply is not valid JSON: %w", personaID, err)
	}
	if out.Findings == nil {
		out.Findings = []GhostFinding{}
	}
	if out.GoalsCompleted == nil {
		out.GoalsCompleted = []string{}
	}
	if out.GoalsFailed == nil {
		out.GoalsFailed = []string{}
	}
	for i := range out.Findings {
		f := &out.Findings[i]
		if strings.TrimSpace(f.Persona) == "" {
			f.Persona = personaID
		}
		f.Severity = normalizeGhostSeverity(f.Severity)
		f.Category = normalizeGhostCategory(f.Category)
		f.Title = strings.TrimSpace(f.Title)
		f.Expected = strings.TrimSpace(f.Expected)
		f.Actual = strings.TrimSpace(f.Actual)
		f.URL = strings.TrimSpace(f.URL)
		f.Selector = strings.TrimSpace(f.Selector)
		f.Screenshot = strings.TrimSpace(f.Screenshot)
	}
	out.Summary = strings.TrimSpace(out.Summary)
	return out, nil
}

func normalizeGhostSeverity(sev string) string {
	s := strings.ToLower(strings.TrimSpace(sev))
	if slices.Contains(ghostValidSeverities, s) {
		return s
	}
	return "minor"
}

func normalizeGhostCategory(cat string) string {
	c := strings.ToLower(strings.TrimSpace(cat))
	if slices.Contains(ghostValidCategories, c) {
		return c
	}
	return "functional"
}

func ghostSeverityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "blocker":
		return 0
	case "major":
		return 1
	case "minor":
		return 2
	case "polish":
		return 3
	default:
		return 4
	}
}

// newGhostRunID generates a sortable, filesystem-safe run identifier.
func newGhostRunID(now time.Time) string {
	return fmt.Sprintf("%s-%s", now.UTC().Format("20060102-150405"), uuid.NewString()[:8])
}

// validateGhostRunID checks that a run ID cannot escape the ghost-users
// artifact directory.
func validateGhostRunID(id string) error {
	if id == "" || len(id) > 64 {
		return fmt.Errorf("invalid run id %q: must be 1-64 characters", id)
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return fmt.Errorf("invalid run id %q: only lowercase letters, digits, and hyphens are allowed", id)
	}
	return nil
}

// validateGhostPersonaSlug checks that a persona directory name is safe.
func validateGhostPersonaSlug(slug string) error {
	if slug == "" || len(slug) > 48 {
		return fmt.Errorf("invalid persona slug %q", slug)
	}
	for _, r := range slug {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return fmt.Errorf("invalid persona slug %q", slug)
	}
	return nil
}

// ghostRunDir returns <workDir>/.atlas/ghost-users/<runID> after verifying
// that the path cannot traverse outside the ghost-users root.
func ghostRunDir(workDir, runID string) (string, error) {
	if err := validateGhostRunID(runID); err != nil {
		return "", err
	}
	baseDir := filepath.Join(workDir, ".atlas", "ghost-users")
	runDir := filepath.Join(baseDir, runID)
	rel, err := filepath.Rel(baseDir, runDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("run id %q escapes ghost-users directory", runID)
	}
	return runDir, nil
}

// ghostPersonaDir returns <runDir>/<personaID> after verifying path safety.
func ghostPersonaDir(runDir, personaID string) (string, error) {
	if err := validateGhostPersonaSlug(personaID); err != nil {
		return "", err
	}
	dir := filepath.Join(runDir, personaID)
	rel, err := filepath.Rel(runDir, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("persona %q escapes run directory", personaID)
	}
	return dir, nil
}

// relativeScreenshotPath normalizes a screenshot path reported by a persona
// into a clean forward-slash path relative to runDir. Paths outside runDir
// are rejected and returned as "".
func relativeScreenshotPath(workDir, runDir, rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return ""
	}
	cleaned := filepath.FromSlash(rawPath)
	var candidate string
	switch {
	case filepath.IsAbs(cleaned):
		candidate = filepath.Clean(cleaned)
	default:
		// Try relative to workDir first (the format ghostBrowserCaptureTool prints),
		// then relative to runDir.
		tryWork := filepath.Clean(filepath.Join(workDir, cleaned))
		if rel, err := filepath.Rel(runDir, tryWork); err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) && rel != "." {
			candidate = tryWork
		} else {
			candidate = filepath.Clean(filepath.Join(runDir, cleaned))
		}
	}
	rel, err := filepath.Rel(runDir, candidate)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func normalizeGhostURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return strings.ToLower(raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	if u.Path != "/" {
		u.Path = strings.TrimRight(u.Path, "/")
	}
	return u.String()
}

func normalizeGhostSelector(sel string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(sel)), " "))
}

var ghostTitleStopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true,
	"that": true, "this": true, "when": true, "does": true, "not": true,
	"are": true, "was": true, "has": true, "have": true, "into": true,
}

func normalizeGhostTitle(title string) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func ghostTitleTokens(title string) map[string]struct{} {
	norm := normalizeGhostTitle(title)
	tokens := make(map[string]struct{})
	for _, tok := range strings.Fields(norm) {
		if len(tok) < 2 || ghostTitleStopWords[tok] {
			continue
		}
		tokens[tok] = struct{}{}
	}
	return tokens
}

func jaccardSimilarity(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func findingsAreSimilar(a, b GhostMergedFinding) bool {
	if normalizeGhostURL(a.URL) != normalizeGhostURL(b.URL) {
		return false
	}
	selA := normalizeGhostSelector(a.Selector)
	selB := normalizeGhostSelector(b.Selector)
	if selA != "" && selB != "" && selA == selB {
		return true
	}
	normTitleA := normalizeGhostTitle(a.Title)
	normTitleB := normalizeGhostTitle(b.Title)
	if normTitleA != "" && normTitleA == normTitleB {
		return true
	}
	if jaccardSimilarity(ghostTitleTokens(a.Title), ghostTitleTokens(b.Title)) >= 0.65 {
		return true
	}
	return false
}

// aggregateGhostFindings merges findings from all personas, deduplicates
// similar findings while retaining every persona that hit each one, sorts by
// severity (then persona count, category, title), and assigns stable IDs.
func aggregateGhostFindings(workDir, runDir string, raw []GhostFinding) []GhostMergedFinding {
	merged := make([]GhostMergedFinding, 0, len(raw))

	for _, f := range raw {
		shot := relativeScreenshotPath(workDir, runDir, f.Screenshot)
		candidate := GhostMergedFinding{
			Personas: []string{f.Persona},
			Severity: normalizeGhostSeverity(f.Severity),
			Category: normalizeGhostCategory(f.Category),
			Title:    strings.TrimSpace(f.Title),
			Steps:    slices.Clone(f.Steps),
			Expected: strings.TrimSpace(f.Expected),
			Actual:   strings.TrimSpace(f.Actual),
			URL:      strings.TrimSpace(f.URL),
			Selector: strings.TrimSpace(f.Selector),
		}
		if shot != "" {
			candidate.Screenshot = shot
			candidate.Screenshots = []string{shot}
		}

		matchedIdx := -1
		for i := range merged {
			if findingsAreSimilar(merged[i], candidate) {
				matchedIdx = i
				break
			}
		}
		if matchedIdx < 0 {
			merged = append(merged, candidate)
			continue
		}

		dst := &merged[matchedIdx]
		if !slices.Contains(dst.Personas, f.Persona) {
			dst.Personas = append(dst.Personas, f.Persona)
			slices.Sort(dst.Personas)
		}
		if ghostSeverityRank(candidate.Severity) < ghostSeverityRank(dst.Severity) {
			dst.Severity = candidate.Severity
		}
		if dst.Selector == "" && candidate.Selector != "" {
			dst.Selector = candidate.Selector
		}
		if len(candidate.Steps) > len(dst.Steps) {
			dst.Steps = candidate.Steps
		}
		if len(candidate.Expected) > len(dst.Expected) {
			dst.Expected = candidate.Expected
		}
		if len(candidate.Actual) > len(dst.Actual) {
			dst.Actual = candidate.Actual
		}
		if shot != "" && !slices.Contains(dst.Screenshots, shot) {
			dst.Screenshots = append(dst.Screenshots, shot)
			if dst.Screenshot == "" {
				dst.Screenshot = shot
			}
		}
	}

	slices.SortFunc(merged, func(a, b GhostMergedFinding) int {
		if c := ghostSeverityRank(a.Severity) - ghostSeverityRank(b.Severity); c != 0 {
			return c
		}
		if c := len(b.Personas) - len(a.Personas); c != 0 {
			return c
		}
		if c := strings.Compare(a.Category, b.Category); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})

	for i := range merged {
		merged[i].ID = fmt.Sprintf("GU-%03d", i+1)
	}
	return merged
}

func buildGhostReportSummary(rawCount int, findings []GhostMergedFinding) GhostReportSummary {
	bySev := make(map[string]int, len(ghostValidSeverities))
	for _, s := range ghostValidSeverities {
		bySev[s] = 0
	}
	byCat := make(map[string]int, len(ghostValidCategories))
	for _, c := range ghostValidCategories {
		byCat[c] = 0
	}
	for _, f := range findings {
		bySev[f.Severity]++
		byCat[f.Category]++
	}
	deduped := max(rawCount-len(findings), 0)
	return GhostReportSummary{
		TotalFindings:     len(findings),
		RawFindings:       rawCount,
		DeduplicatedCount: deduped,
		BySeverity:        bySev,
		ByCategory:        byCat,
	}
}

func escapeMarkdownCell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "|", `\|`)
}

// renderGhostReportMarkdown formats a GhostReport into a human-readable
// Markdown document with a persona summary table, severity counts, and
// detailed findings with relative screenshot links.
func renderGhostReportMarkdown(report GhostReport) string {
	var b strings.Builder
	b.WriteString("# Ghost Users UX Report\n\n")
	fmt.Fprintf(&b, "- **Run ID:** `%s`\n", report.RunID)
	fmt.Fprintf(&b, "- **Target URL:** %s\n", report.URL)
	fmt.Fprintf(&b, "- **Started:** %s\n", report.StartedAt)
	fmt.Fprintf(&b, "- **Finished:** %s\n", report.FinishedAt)
	if len(report.Goals) > 0 {
		fmt.Fprintf(&b, "- **Goals:** %s\n", strings.Join(report.Goals, "; "))
	} else {
		b.WriteString("- **Goals:** Exploratory (main user flows)\n")
	}
	fmt.Fprintf(&b, "- **Findings:** %d unique (%d raw, %d deduplicated) — blocker: %d, major: %d, minor: %d, polish: %d\n\n",
		report.Summary.TotalFindings,
		report.Summary.RawFindings,
		report.Summary.DeduplicatedCount,
		report.Summary.BySeverity["blocker"],
		report.Summary.BySeverity["major"],
		report.Summary.BySeverity["minor"],
		report.Summary.BySeverity["polish"],
	)

	b.WriteString("## Persona Summary\n\n")
	b.WriteString("| Persona | Viewport | Status | Findings | Goals Completed | Goals Failed | Summary |\n")
	b.WriteString("| --- | --- | --- | ---: | ---: | ---: | --- |\n")
	for _, p := range report.Personas {
		vp := fmt.Sprintf("%dx%d", p.Viewport.Width, p.Viewport.Height)
		if p.Viewport.Mobile {
			vp += " (mobile)"
		}
		summary := p.Summary
		if p.Error != "" {
			if summary != "" {
				summary += " — Error: " + p.Error
			} else {
				summary = "Error: " + p.Error
			}
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %d | %d | %d | %s |\n",
			escapeMarkdownCell(p.ID),
			vp,
			escapeMarkdownCell(p.Status),
			p.FindingCount,
			len(p.GoalsCompleted),
			len(p.GoalsFailed),
			escapeMarkdownCell(summary),
		)
	}

	b.WriteString("\n## Findings\n\n")
	if len(report.Findings) == 0 {
		b.WriteString("_No UX findings reported._\n")
		return b.String()
	}

	for _, f := range report.Findings {
		fmt.Fprintf(&b, "### %s [%s] (%s) %s\n\n",
			f.ID,
			strings.ToUpper(f.Severity),
			f.Category,
			f.Title,
		)
		fmt.Fprintf(&b, "- **Personas:** %s\n", strings.Join(f.Personas, ", "))
		fmt.Fprintf(&b, "- **URL:** %s\n", f.URL)
		if f.Selector != "" {
			fmt.Fprintf(&b, "- **Selector:** `%s`\n", f.Selector)
		}
		if len(f.Steps) > 0 {
			b.WriteString("\n**Steps to reproduce:**\n")
			for i, step := range f.Steps {
				fmt.Fprintf(&b, "%d. %s\n", i+1, step)
			}
		}
		fmt.Fprintf(&b, "\n**Expected:** %s\n\n", f.Expected)
		fmt.Fprintf(&b, "**Actual:** %s\n\n", f.Actual)
		if len(f.Screenshots) > 0 {
			b.WriteString("**Screenshots:**\n")
			for _, shot := range f.Screenshots {
				fmt.Fprintf(&b, "- ![%s](%s) (`%s`)\n", f.ID, shot, shot)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// writeGhostReports writes report.md and report.json inside runDir and
// returns their workspace-relative (or absolute) paths.
func writeGhostReports(runDir string, report GhostReport) (mdPath, jsonPath string, err error) {
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return "", "", fmt.Errorf("creating ghost-users run directory: %w", err)
	}
	mdPath = filepath.Join(runDir, "report.md")
	jsonPath = filepath.Join(runDir, "report.json")

	md := renderGhostReportMarkdown(report)
	if err := os.WriteFile(mdPath, []byte(md), 0o644); err != nil {
		return "", "", fmt.Errorf("writing report.md: %w", err)
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", "", fmt.Errorf("marshaling report.json: %w", err)
	}
	encoded = append(encoded, '\n')
	if err := os.WriteFile(jsonPath, encoded, 0o644); err != nil {
		return "", "", fmt.Errorf("writing report.json: %w", err)
	}
	return mdPath, jsonPath, nil
}

// formatGhostToolResponse builds the compact summary returned to the model
// along with the report file paths.
func formatGhostToolResponse(workDir string, report GhostReport, mdPath, jsonPath string) string {
	relOrAbs := func(p string) string {
		if rel, err := filepath.Rel(workDir, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
		return filepath.ToSlash(p)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Ghost Users run `%s` completed for %s.\n\n", report.RunID, report.URL)
	fmt.Fprintf(&b, "Findings: %d unique (%d raw, %d deduplicated) — blocker: %d, major: %d, minor: %d, polish: %d.\n\n",
		report.Summary.TotalFindings,
		report.Summary.RawFindings,
		report.Summary.DeduplicatedCount,
		report.Summary.BySeverity["blocker"],
		report.Summary.BySeverity["major"],
		report.Summary.BySeverity["minor"],
		report.Summary.BySeverity["polish"],
	)

	b.WriteString("Personas:\n")
	for _, p := range report.Personas {
		line := fmt.Sprintf("- %s (%s): %d finding(s), %d/%d goals completed",
			p.ID, p.Status, p.FindingCount, len(p.GoalsCompleted), len(p.GoalsCompleted)+len(p.GoalsFailed))
		if p.Error != "" {
			line += " — " + p.Error
		}
		b.WriteString(line + "\n")
	}

	if len(report.Findings) > 0 {
		b.WriteString("\nTop findings:\n")
		limit := min(len(report.Findings), 10)
		for i := range limit {
			f := report.Findings[i]
			fmt.Fprintf(&b, "- %s [%s/%s] %s (personas: %s)\n",
				f.ID, f.Severity, f.Category, f.Title, strings.Join(f.Personas, ", "))
		}
		if len(report.Findings) > limit {
			fmt.Fprintf(&b, "- ... and %d more finding(s) in the full report.\n", len(report.Findings)-limit)
		}
	}

	fmt.Fprintf(&b, "\nReports:\n- Markdown: %s\n- JSON: %s\n", relOrAbs(mdPath), relOrAbs(jsonPath))
	return b.String()
}
