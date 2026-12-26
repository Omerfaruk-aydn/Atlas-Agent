// Package secops is Atlas's native security operations core.
//
// It turns dynamic security work into scope-gated, evidence-backed runs in
// the workspace itself. Tool adapters only prepare an argv and parse a
// result into the shared finding/evidence model; scope checks, permissions,
// output bounds, persistence and reports stay in one place so the CLI, the
// agent tools, the server API and both UI clients share identical behavior.
package secops

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// StateDir is the workspace-relative directory holding scope and run history.
const StateDir = ".atlas/security"

// Timeout limits for a single adapter run.
const (
	DefaultTimeoutSeconds = 300
	MaxTimeoutSeconds     = 1800
	MaxOutputBytes        = 8 << 20
	MaxEvidenceBytes      = 12 << 10
	MaxFindingsPerRun     = 2000
)

// Errors returned by scope and run validation.
var (
	ErrScopeEmpty    = errors.New("no authorized targets are configured")
	ErrOutOfScope    = errors.New("target is outside the authorized scope")
	ErrInvalidTarget = errors.New("invalid target")
	ErrInvalidScope  = errors.New("invalid scope")
	ErrInvalidRun    = errors.New("invalid security run")
	ErrToolMissing   = errors.New("security tool is not installed")
)

// Severity ranks the impact of a finding.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
	SeverityInfo     Severity = "info"
)

// Rank orders severities, higher is worse.
func (s Severity) Rank() int {
	switch s {
	case SeverityCritical:
		return 5
	case SeverityHigh:
		return 4
	case SeverityMedium:
		return 3
	case SeverityLow:
		return 2
	case SeverityInfo:
		return 1
	}
	return 0
}

// Valid reports whether s is one of the known severities.
func (s Severity) Valid() bool { return s.Rank() > 0 }

// ParseSeverity accepts a severity name in any case.
func ParseSeverity(v string) (Severity, error) {
	s := Severity(strings.ToLower(strings.TrimSpace(v)))
	if !s.Valid() {
		return "", fmt.Errorf("unknown severity %q (use critical, high, medium, low or info)", v)
	}
	return s, nil
}

// FindingStatus says how far a finding has been established. Tool output
// never marks itself confirmed; confirmation requires independent validation.
type FindingStatus string

const (
	StatusUnconfirmed FindingStatus = "unconfirmed"
	StatusConfirmed   FindingStatus = "confirmed"
	StatusRejected    FindingStatus = "rejected"
	StatusFixed       FindingStatus = "fixed"
)

// TriageStatus is the bug-bounty workflow state of a finding. It extends
// FindingStatus with duplicate tracking while keeping the same spelling.
type TriageStatus string

const (
	TriageUnconfirmed TriageStatus = "unconfirmed"
	TriageConfirmed   TriageStatus = "confirmed"
	TriageRejected    TriageStatus = "rejected"
	TriageDuplicate   TriageStatus = "duplicate"
	TriageFixed       TriageStatus = "fixed"
)

// TriageStatuses lists every accepted triage state.
func TriageStatuses() []string {
	return []string{string(TriageUnconfirmed), string(TriageConfirmed), string(TriageRejected), string(TriageDuplicate), string(TriageFixed)}
}

// ParseTriageStatus validates a triage state name.
func ParseTriageStatus(raw string) (TriageStatus, error) {
	status := TriageStatus(strings.ToLower(strings.TrimSpace(raw)))
	switch status {
	case TriageUnconfirmed, TriageConfirmed, TriageRejected, TriageDuplicate, TriageFixed:
		return status, nil
	default:
		return "", fmt.Errorf("unknown triage status %q (use %s)", raw, strings.Join(TriageStatuses(), ", "))
	}
}

// RunStatus is the lifecycle state of one adapter run.
type RunStatus string

const (
	RunQueued    RunStatus = "queued"
	RunRunning   RunStatus = "running"
	RunCompleted RunStatus = "completed"
	RunFailed    RunStatus = "failed"
)

// Scope is the workspace's authorized testing boundary.
type Scope struct {
	// Targets are normalized hosts, domains, wildcards, IPs or CIDRs. A
	// plain domain also covers its subdomains; "*.example.com" covers only
	// subdomains; an explicit port restricts matching to that port.
	Targets []string `json:"targets"`
	// Exclude holds targets that stay out of scope even when a broader
	// target or wildcard covers them (for example a bug bounty program's
	// out-of-scope assets). Exclusions are evaluated after inclusion.
	Exclude        []string `json:"exclude,omitempty"`
	AllowActive    bool     `json:"allow_active"`
	RateLimit      int      `json:"rate_limit,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	Note           string   `json:"note,omitempty"`
	// Authorization records who authorized the scope and, optionally, until
	// when. An expired window blocks every scope check (adapters, browser,
	// proxy and validation).
	AuthorizedBy string    `json:"authorized_by,omitempty"`
	AuthorizedAt time.Time `json:"authorized_at,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// AuthorizationValid reports whether the authorization window is open at
// now. A scope without an expiry never expires on time alone.
func (s Scope) AuthorizationValid(now time.Time) bool {
	if !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt) {
		return false
	}
	return true
}

// DefaultScope returns an empty, passive scope with default limits.
func DefaultScope() Scope {
	return Scope{Targets: []string{}, TimeoutSeconds: DefaultTimeoutSeconds}
}

// Request describes one adapter invocation.
type Request struct {
	Adapter            string            `json:"adapter"`
	Target             string            `json:"target"`
	Active             bool              `json:"active,omitempty"`
	Severity           []string          `json:"severity,omitempty"`
	Tags               []string          `json:"tags,omitempty"`
	Templates          []string          `json:"templates,omitempty"`
	Wordlist           string            `json:"wordlist,omitempty"`
	Ports              string            `json:"ports,omitempty"`
	Headers            map[string]string `json:"headers,omitempty"`
	Cookies            string            `json:"cookies,omitempty"`
	MaxDurationSeconds int               `json:"max_duration_seconds,omitempty"`
	RateLimit          int               `json:"rate_limit,omitempty"`
	Note               string            `json:"note,omitempty"`
	// Script selects a workspace script from .atlas/security/scripts for the
	// native script adapter, and ScriptArgs are passed to it as argv.
	Script     string   `json:"script,omitempty"`
	ScriptArgs []string `json:"script_args,omitempty"`
	// BrowserScript is inline JavaScript (or a workspace-relative path under
	// .atlas/security/scripts when prefixed with "file:") evaluated in the
	// page after the browser adapter loads the target.
	BrowserScript string `json:"browser_script,omitempty"`
	// WaitMS is how long the browser adapter settles after navigation.
	WaitMS int `json:"wait_ms,omitempty"`
	// Vars are extra {{name}} variables available to native templates.
	Vars map[string]string `json:"vars,omitempty"`
}

// Evidence is a bounded, hashed excerpt proving a finding was observed.
type Evidence struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Source    string    `json:"source"`
	Summary   string    `json:"summary"`
	Excerpt   string    `json:"excerpt"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

// Finding is one observed security issue or asset. It is never confirmed by
// the adapter that discovered it.
type Finding struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Severity    Severity      `json:"severity"`
	Status      FindingStatus `json:"status"`
	Category    string        `json:"category,omitempty"`
	Tool        string        `json:"tool"`
	Template    string        `json:"template,omitempty"`
	Target      string        `json:"target"`
	MatchedAt   string        `json:"matched_at,omitempty"`
	Description string        `json:"description,omitempty"`
	Remediation string        `json:"remediation,omitempty"`
	CWE         []string      `json:"cwe,omitempty"`
	CVE         []string      `json:"cve,omitempty"`
	References  []string      `json:"references,omitempty"`
	Tags        []string      `json:"tags,omitempty"`
	EvidenceIDs []string      `json:"evidence_ids,omitempty"`
}

// Result is the parsed output of an adapter.
type Result struct {
	Findings []Finding
	Evidence []Evidence
	// Artifacts are binary or text files produced during the run (for example
	// browser screenshots). The runner stores them under the security state
	// directory with a SHA-256 digest and records the path on the Run.
	Artifacts []ArtifactData
}

// ArtifactData is an artifact produced in memory by an adapter.
type ArtifactData struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
	Data    []byte `json:"-"`
}

// Artifact describes a stored run artifact.
type Artifact struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Path      string    `json:"path"`
	Summary   string    `json:"summary,omitempty"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

// Run is one persisted adapter execution.
type Run struct {
	ID          string     `json:"id"`
	Adapter     string     `json:"adapter"`
	Target      string     `json:"target"`
	Active      bool       `json:"active,omitempty"`
	Status      RunStatus  `json:"status"`
	Error       string     `json:"error,omitempty"`
	Summary     string     `json:"summary,omitempty"`
	Command     []string   `json:"command,omitempty"`
	ExitCode    int        `json:"exit_code,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  time.Time  `json:"finished_at,omitempty"`
	DurationMS  int64      `json:"duration_ms,omitempty"`
	OutputBytes int        `json:"output_bytes,omitempty"`
	Truncated   bool       `json:"truncated,omitempty"`
	Findings    []Finding  `json:"findings"`
	Evidence    []Evidence `json:"evidence,omitempty"`
	Artifacts   []Artifact `json:"artifacts,omitempty"`
	Options     Request    `json:"options"`
}

// RunSummary is the compact run form used in lists and overviews.
type RunSummary struct {
	ID         string         `json:"id"`
	Adapter    string         `json:"adapter"`
	Target     string         `json:"target"`
	Active     bool           `json:"active,omitempty"`
	Status     RunStatus      `json:"status"`
	Error      string         `json:"error,omitempty"`
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt time.Time      `json:"finished_at,omitempty"`
	DurationMS int64          `json:"duration_ms,omitempty"`
	Findings   int            `json:"findings"`
	BySeverity map[string]int `json:"by_severity,omitempty"`
	Summary    string         `json:"summary,omitempty"`
}

// ToolInfo describes an adapter for the agent and both UIs.
type ToolInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Binary      string `json:"binary"`
	InstallHint string `json:"install_hint,omitempty"`
	Active      bool   `json:"active"`
	Native      bool   `json:"native,omitempty"`
	Installed   bool   `json:"installed"`
	Path        string `json:"path,omitempty"`
}

// Summarize builds the list projection of a run.
func (r Run) Summarize() RunSummary {
	out := RunSummary{
		ID:         r.ID,
		Adapter:    r.Adapter,
		Target:     r.Target,
		Active:     r.Active,
		Status:     r.Status,
		Error:      r.Error,
		StartedAt:  r.StartedAt,
		FinishedAt: r.FinishedAt,
		DurationMS: r.DurationMS,
		Findings:   len(r.Findings),
		Summary:    r.Summary,
	}
	if len(r.Findings) > 0 {
		out.BySeverity = map[string]int{}
		for _, f := range r.Findings {
			out.BySeverity[string(f.Severity)]++
		}
	}
	return out
}

// HashString returns the short content identity used for evidence hashes.
func HashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ShortHash returns the first n hex characters of a SHA-256 digest.
func ShortHash(s string, n int) string {
	h := HashString(s)
	if n > len(h) {
		n = len(h)
	}
	return h[:n]
}

func truncateText(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	// Keep the text valid UTF-8 when truncating in the middle of a rune.
	cut := max
	for cut > 0 && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut] + "\n… [truncated]"
}

func truncateBytes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut] + "\n… [truncated]"
}
