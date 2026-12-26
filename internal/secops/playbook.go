package secops

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Playbook phases follow the engagement loop an operator or agent walks
// through: authorize and discover (recon), map the surface (mapping), test
// hypotheses (testing), prove findings (validation) and deliver (reporting).
const (
	PlaybookPhaseRecon      = "recon"
	PlaybookPhaseMapping    = "mapping"
	PlaybookPhaseTesting    = "testing"
	PlaybookPhaseValidation = "validation"
	PlaybookPhaseReporting  = "reporting"
)

// Playbook sources distinguish the embedded library from workspace-authored
// playbooks that are evolved from engagement outcomes.
const (
	PlaybookSourceBuiltin = "builtin"
	PlaybookSourceCustom  = "custom"
)

// Playbook result values accepted as outcome feedback.
const (
	PlaybookResultConfirmed     = "confirmed"
	PlaybookResultNoFinding     = "no_finding"
	PlaybookResultRefuted       = "refuted"
	PlaybookResultFalsePositive = "false_positive"
)

const (
	maxPlaybookTitle       = 160
	maxPlaybookDescription = 2000
	maxPlaybookCategory    = 60
	maxPlaybookItems       = 25
	maxPlaybookItemLength  = 500
	maxPlaybookProbeLength = 200
	maxPlaybookTags        = 20
	maxPlaybookRationale   = 2000
	maxPlaybookCWEs        = 20
)

var (
	playbookIDPattern  = regexp.MustCompile(`^pb-[a-z0-9][a-z0-9-]{1,48}$`)
	playbookCWEPattern = regexp.MustCompile(`^CWE-[0-9]{1,5}$`)
)

// Playbook is a reusable, diagnosable security-review skill. Built-in
// playbooks are derived from the application-security reference topics and
// the engagement loop; custom playbooks live in the workspace and can be
// refined from recorded outcomes. A playbook is guidance only: it never runs
// anything by itself and its probes are harmless detection strings meant for
// authorized targets.
type Playbook struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Category    string    `json:"category"`
	Phase       string    `json:"phase"`
	Source      string    `json:"source,omitempty"`
	Version     int       `json:"version,omitempty"`
	BasedOn     string    `json:"based_on,omitempty"`
	Rationale   string    `json:"rationale,omitempty"`
	Adapters    []string  `json:"adapters,omitempty"`
	CWEs        []string  `json:"cwes,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
	Checks      []string  `json:"checks,omitempty"`
	Validation  []string  `json:"validation,omitempty"`
	Probes      []string  `json:"probes,omitempty"`
	CreatedAt   time.Time `json:"created_at,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

// PlaybookPhases lists the accepted phases in engagement order.
func PlaybookPhases() []string {
	return []string{
		PlaybookPhaseRecon,
		PlaybookPhaseMapping,
		PlaybookPhaseTesting,
		PlaybookPhaseValidation,
		PlaybookPhaseReporting,
	}
}

// NormalizePlaybookPhase validates and lowercases a phase name. Empty is
// allowed only when allowEmpty is true.
func NormalizePlaybookPhase(raw string, allowEmpty bool) (string, error) {
	phase := strings.ToLower(strings.TrimSpace(raw))
	if phase == "" && allowEmpty {
		return "", nil
	}
	if !slices.Contains(PlaybookPhases(), phase) {
		return "", fmt.Errorf("unknown playbook phase %q (use %s)", raw, strings.Join(PlaybookPhases(), ", "))
	}
	return phase, nil
}

// ParsePlaybookResult validates an outcome result name.
func ParsePlaybookResult(raw string) (string, error) {
	result := strings.ToLower(strings.TrimSpace(raw))
	switch result {
	case PlaybookResultConfirmed, PlaybookResultNoFinding, PlaybookResultRefuted, PlaybookResultFalsePositive:
		return result, nil
	default:
		return "", fmt.Errorf("unknown playbook result %q (use %s, %s, %s or %s)",
			raw, PlaybookResultConfirmed, PlaybookResultNoFinding, PlaybookResultRefuted, PlaybookResultFalsePositive)
	}
}

// ValidatePlaybook normalizes and checks a playbook before it is persisted
// or executed as guidance. Built-in playbooks pass the same checks as custom
// ones so the library has one contract.
func ValidatePlaybook(pb *Playbook) error {
	if pb == nil {
		return fmt.Errorf("playbook is required")
	}
	pb.ID = strings.ToLower(strings.TrimSpace(pb.ID))
	if !playbookIDPattern.MatchString(pb.ID) {
		return fmt.Errorf("playbook id %q must match pb-<lowercase letters, digits, hyphens> (2-49 chars)", pb.ID)
	}
	pb.Title = strings.TrimSpace(pb.Title)
	if pb.Title == "" || len(pb.Title) > maxPlaybookTitle || hasControlChars(pb.Title) {
		return fmt.Errorf("playbook title is required and must be 1-%d characters without control characters", maxPlaybookTitle)
	}
	pb.Description = strings.TrimSpace(pb.Description)
	if len(pb.Description) > maxPlaybookDescription || hasControlChars(pb.Description) {
		return fmt.Errorf("playbook description exceeds %d characters or contains control characters", maxPlaybookDescription)
	}
	pb.Category = strings.TrimSpace(pb.Category)
	if pb.Category == "" {
		pb.Category = "Custom"
	}
	if len(pb.Category) > maxPlaybookCategory || hasControlChars(pb.Category) {
		return fmt.Errorf("playbook category must be 1-%d characters without control characters", maxPlaybookCategory)
	}
	phase, err := NormalizePlaybookPhase(pb.Phase, false)
	if err != nil {
		return err
	}
	pb.Phase = phase
	if pb.Source == "" {
		pb.Source = PlaybookSourceCustom
	}
	if pb.Source != PlaybookSourceBuiltin && pb.Source != PlaybookSourceCustom {
		return fmt.Errorf("playbook source must be %q or %q", PlaybookSourceBuiltin, PlaybookSourceCustom)
	}
	if pb.Version <= 0 {
		pb.Version = 1
	}
	if pb.BasedOn != "" {
		pb.BasedOn = strings.ToLower(strings.TrimSpace(pb.BasedOn))
		if !playbookIDPattern.MatchString(pb.BasedOn) {
			return fmt.Errorf("playbook based_on %q is not a valid playbook id", pb.BasedOn)
		}
		if pb.BasedOn == pb.ID {
			return fmt.Errorf("playbook cannot be based on itself")
		}
	}
	pb.Rationale = strings.TrimSpace(pb.Rationale)
	if len(pb.Rationale) > maxPlaybookRationale || hasControlChars(pb.Rationale) {
		return fmt.Errorf("playbook rationale exceeds %d characters or contains control characters", maxPlaybookRationale)
	}

	adapters, err := normalizePlaybookAdapters(pb.Adapters)
	if err != nil {
		return err
	}
	pb.Adapters = adapters
	cwes, err := normalizePlaybookCWEs(pb.CWEs)
	if err != nil {
		return err
	}
	pb.CWEs = cwes
	pb.Tags = normalizePlaybookTags(pb.Tags)

	checks, err := normalizePlaybookItems("checks", pb.Checks, maxPlaybookItemLength, true)
	if err != nil {
		return err
	}
	pb.Checks = checks
	validation, err := normalizePlaybookItems("validation", pb.Validation, maxPlaybookItemLength, true)
	if err != nil {
		return err
	}
	pb.Validation = validation
	probes, err := normalizePlaybookItems("probes", pb.Probes, maxPlaybookProbeLength, false)
	if err != nil {
		return err
	}
	pb.Probes = probes
	if len(pb.Description) == 0 {
		pb.Description = pb.Title
	}
	return nil
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r == '\x00' || r == '\r' || (r < 0x20 && r != '\n' && r != '\t') {
			return true
		}
	}
	return false
}

func normalizePlaybookAdapters(raw []string) ([]string, error) {
	allowed := map[string]bool{
		"browser": true, "crawl": true, "dns": true, "ffuf": true, "gobuster": true,
		"httpx": true, "katana": true, "nmap": true, "nikto": true, "nuclei": true,
		"ports": true, "script": true, "subfinder": true, "templates": true, "web": true, "whatweb": true,
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		name := strings.ToLower(strings.TrimSpace(item))
		if name == "" {
			continue
		}
		if !allowed[name] {
			return nil, fmt.Errorf("playbook adapter %q is not a known security adapter", item)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

func normalizePlaybookCWEs(raw []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		cwe := strings.ToUpper(strings.TrimSpace(item))
		if cwe == "" {
			continue
		}
		if !playbookCWEPattern.MatchString(cwe) {
			return nil, fmt.Errorf("playbook CWE %q must look like CWE-123", item)
		}
		if seen[cwe] {
			continue
		}
		seen[cwe] = true
		out = append(out, cwe)
	}
	if len(out) > maxPlaybookCWEs {
		return nil, fmt.Errorf("playbook lists more than %d CWEs", maxPlaybookCWEs)
	}
	return out, nil
}

func normalizePlaybookTags(raw []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		tag := strings.ToLower(strings.TrimSpace(item))
		if tag == "" || len(tag) > 40 || hasControlChars(tag) || seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
		if len(out) == maxPlaybookTags {
			break
		}
	}
	return out
}

func normalizePlaybookItems(label string, raw []string, maxLen int, required bool) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		value := strings.TrimSpace(item)
		if value == "" {
			continue
		}
		if len(value) > maxLen {
			return nil, fmt.Errorf("playbook %s entry exceeds %d characters", label, maxLen)
		}
		if strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("playbook %s entry contains a NUL character", label)
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if len(out) > maxPlaybookItems {
			return nil, fmt.Errorf("playbook has more than %d %s entries", maxPlaybookItems, label)
		}
	}
	if required && len(out) == 0 {
		return nil, fmt.Errorf("playbook needs at least one %s entry", label)
	}
	return out, nil
}

// playbookCWEs maps the built-in topics onto their primary weakness classes.
// Topics without a confident mapping carry no CWE rather than a guessed one.
var playbookCWEs = map[string][]string{
	"sql-injection":           {"CWE-89"},
	"xss":                     {"CWE-79"},
	"csrf":                    {"CWE-352"},
	"ssrf":                    {"CWE-918"},
	"access-control":          {"CWE-639", "CWE-862"},
	"authentication":          {"CWE-287"},
	"jwt":                     {"CWE-347"},
	"file-upload":             {"CWE-434"},
	"path-traversal":          {"CWE-22"},
	"xxe":                     {"CWE-611"},
	"ssti":                    {"CWE-1336"},
	"command-injection":       {"CWE-78"},
	"open-redirect":           {"CWE-601"},
	"cors":                    {"CWE-942"},
	"deserialization":         {"CWE-502"},
	"race-conditions":         {"CWE-362"},
	"request-smuggling":       {"CWE-444"},
	"business-logic":          {"CWE-840"},
	"secrets-management":      {"CWE-798"},
	"input-validation":        {"CWE-20"},
	"logging-monitoring":      {"CWE-778"},
	"oauth-oidc":              {"CWE-287"},
	"session-management":      {"CWE-384"},
	"clickjacking":            {"CWE-1021"},
	"subdomain-takeover":      {"CWE-350"},
	"ci-cd-security":          {"CWE-829"},
	"dependency-supply-chain": {"CWE-1104"},
	"nosql-injection":         {"CWE-943"},
	"ldap-xpath-injection":    {"CWE-90"},
	"prototype-pollution":     {"CWE-1321"},
	"host-header-injection":   {"CWE-644"},
	"mass-assignment":         {"CWE-915"},
	"cryptography-secrets":    {"CWE-327", "CWE-916"},
	"error-handling-debug":    {"CWE-209"},
	"rate-limiting-abuse":     {"CWE-307"},
	"backup-file-exposure":    {"CWE-538"},
	"source-map-exposure":     {"CWE-540"},
	"http-methods":            {"CWE-650"},
	"web-cache-deception":     {"CWE-524"},
	"email-security":          {"CWE-93"},
	"csv-injection":           {"CWE-1236"},
	"file-inclusion":          {"CWE-98"},
	"insecure-randomness":     {"CWE-338"},
}

func playbookAdaptersForTopic(topic Topic) []string {
	set := map[string]bool{"templates": true, "web": true}
	category := strings.ToLower(topic.Category)
	tags := strings.ToLower(strings.Join(topic.Tags, " ") + " " + topic.ID)
	switch category {
	case "dns":
		set["dns"] = true
		set["subfinder"] = true
		set["httpx"] = true
	case "network":
		set["dns"] = true
		set["ports"] = true
	case "client":
		set["browser"] = true
		set["crawl"] = true
	case "api":
		set["crawl"] = true
	case "cloud":
		set["dns"] = true
	}
	if strings.Contains(tags, "xss") || strings.Contains(tags, "csrf") || strings.Contains(tags, "clickjacking") ||
		strings.Contains(tags, "prototype") || strings.Contains(tags, "websocket") || strings.Contains(tags, "cors") {
		set["browser"] = true
		set["crawl"] = true
	}
	if strings.Contains(tags, "subdomain") || strings.Contains(tags, "dns") {
		set["dns"] = true
		set["subfinder"] = true
		set["httpx"] = true
	}
	if strings.Contains(tags, "port") || strings.Contains(tags, "service") {
		set["ports"] = true
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// BuiltinPlaybooks returns a copy of the embedded playbook library: one
// playbook per application-security topic plus the engagement loop
// playbooks for authorization, mapping, validation and reporting.
func BuiltinPlaybooks() []Playbook {
	topics := Topics()
	out := make([]Playbook, 0, len(topics)+4)
	out = append(out,
		Playbook{
			ID:          "pb-engagement-recon",
			Title:       "Engagement recon and authorization check",
			Description: "Verify written authorization, the workspace scope and exclusions before any discovery, then collect passive and low-impact inventory for the authorized targets.",
			Category:    "Engagement",
			Phase:       PlaybookPhaseRecon,
			Adapters:    []string{"dns", "httpx", "ports", "subfinder"},
			Tags:        []string{"engagement", "recon", "scope", "roe", "authorization"},
			Checks: []string{
				"Confirm the user owns the target or has written authorization; record the reference in the scope note.",
				"Confirm the target and every subdomain or URL are covered by .atlas/security/scope.json and not in exclude.",
				"Keep allow_active off until the program's rules allow active requests; set conservative rate_limit and timeout.",
				"Check which adapters are installed before planning a run; native adapters work without external binaries.",
				"Start with passive discovery (dns, subfinder, httpx) before any active probe.",
			},
			Validation: []string{
				"Every planned target matches the workspace scope and no excluded asset is included.",
				"Authorization note, rate limit and active-scan flag are recorded before the first run.",
			},
		},
		Playbook{
			ID:          "pb-engagement-mapping",
			Title:       "Attack-surface mapping and coverage",
			Description: "Map hosts, paths, forms, APIs, technologies and parameters, and keep the asset graph and coverage matrix current so untested surfaces stay visible.",
			Category:    "Engagement",
			Phase:       PlaybookPhaseMapping,
			Adapters:    []string{"browser", "crawl", "httpx", "katana", "templates", "web", "whatweb"},
			Tags:        []string{"engagement", "mapping", "assets", "coverage", "crawl", "fingerprint"},
			Checks: []string{
				"Fingerprint the stack with httpx/whatweb and the built-in web baseline (headers, cookies, CORS, TLS).",
				"Crawl same-origin links, scripts, forms and API paths; render JavaScript apps with the browser adapter to observe XHR/fetch traffic.",
				"Run the built-in template checks and review authentication boundaries and roles.",
				"Inspect workspace assets, graph and coverage after the run; record which authorized targets or adapters remain untested.",
			},
			Validation: []string{
				"Every discovered host, URL and endpoint stays within the authorized scope.",
				"The asset graph and coverage report were refreshed and the remaining untested surfaces are listed.",
			},
		},
		Playbook{
			ID:          "pb-engagement-validation",
			Title:       "Evidence-backed finding validation and triage",
			Description: "Turn unconfirmed adapter observations into confirmed or refuted findings with reproducible, hashed evidence and accurate severity.",
			Category:    "Engagement",
			Phase:       PlaybookPhaseValidation,
			Adapters:    []string{"templates", "web"},
			Tags:        []string{"engagement", "validation", "triage", "evidence", "cvss", "cwe"},
			Checks: []string{
				"Treat adapter findings as unconfirmed until an independent replay, request, OOB callback or source review confirms them.",
				"Use security_run action validate with expect_status, body_contains, regex or an OOB callback so the verdict is deterministic.",
				"Assign CWE, CVSS 3.1 vector, impact, steps and proof-of-concept; separate confirmed, rejected and duplicate findings.",
				"Never present an inconclusive validation as confirmed and never test outside the authorized scope.",
			},
			Validation: []string{
				"Each confirmed finding has a validation with hashed evidence and a stated expected versus observed result.",
				"Rejected and duplicate findings carry a reason; severity reflects demonstrated impact.",
			},
		},
		Playbook{
			ID:          "pb-engagement-reporting",
			Title:       "Remediation retest and submission report",
			Description: "Verify fixes by retesting, record fixed versus reopened findings, and generate a report that states only what the evidence supports.",
			Category:    "Engagement",
			Phase:       PlaybookPhaseReporting,
			Adapters:    []string{},
			Tags:        []string{"engagement", "reporting", "report", "bounty", "retest", "remediation"},
			Checks: []string{
				"Retest confirmed findings after a fix and let the diff move resolved findings to fixed and reappearing ones back to confirmed.",
				"Generate md, json, sarif, html or bounty reports from the persisted triage state instead of retyping findings.",
				"Include scope, methodology, limitations, evidence references, impact, reproduction steps and remediation.",
				"Record playbook outcomes (confirmed, no_finding, refuted, false_positive) so future selections learn from this engagement.",
			},
			Validation: []string{
				"Every reported finding is confirmed and not rejected, duplicate or fixed unless the report states otherwise.",
				"The report matches the persisted run and triage records; fixed findings have a retest or validation reference.",
			},
		},
	)
	for _, topic := range topics {
		pb := Playbook{
			ID:          "pb-" + topic.ID,
			Title:       topic.Title,
			Description: topic.Summary,
			Category:    topic.Category,
			Phase:       PlaybookPhaseTesting,
			Adapters:    playbookAdaptersForTopic(topic),
			CWEs:        append([]string(nil), playbookCWEs[topic.ID]...),
			Tags:        normalizePlaybookTags(append(append([]string(nil), topic.Tags...), topic.ID)),
			Checks:      append([]string(nil), topic.Checks...),
			Validation:  append([]string(nil), topic.Validation...),
			Probes:      append([]string(nil), topic.Probes...),
		}
		out = append(out, pb)
	}
	for i := range out {
		out[i].Source = PlaybookSourceBuiltin
		out[i].Version = 1
	}
	return out
}
