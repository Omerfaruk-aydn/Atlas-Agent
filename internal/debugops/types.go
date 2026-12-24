// Package debugops is Atlas's workspace-local debugging workbench. It persists
// bug cases, evidence, hypotheses, diagnostic runs and verification records
// under .atlas/debug/ so the agent, CLI, web UI and MCP surfaces share one
// evidence-backed debugging workflow.
package debugops

import (
	"fmt"
	"strings"
	"time"
)

// StateDir is the workspace-relative state directory. The older DAP
// investigation store uses the same root with dbg-* directories; debugops
// keeps its own cases, runs and artifacts subdirectories beside them.
const StateDir = ".atlas/debug"

// Case statuses.
const (
	CaseOpen          = "open"
	CaseInvestigating = "investigating"
	CaseRootCause     = "root_cause_found"
	CaseFixProposed   = "fix_proposed"
	CaseFixed         = "fixed"
	CaseVerified      = "verified"
	CaseWontFix       = "wontfix"
	CaseDuplicate     = "duplicate"
)

// Severity levels.
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
	SeverityInfo     = "info"
)

// Hypothesis statuses.
const (
	HypothesisOpen         = "open"
	HypothesisSupported    = "supported"
	HypothesisRefuted      = "refuted"
	HypothesisInconclusive = "inconclusive"
)

// Verification statuses.
const (
	VerificationPending = "pending"
	VerificationPassed  = "passed"
	VerificationFailed  = "failed"
	VerificationPartial = "partial"
)

// Run kinds.
const (
	RunAnalyze     = "analyze"
	RunLogs        = "logs"
	RunRepro       = "repro"
	RunCommand     = "command"
	RunGit         = "git"
	RunBisect      = "bisect"
	RunScan        = "scan"
	RunEnvironment = "environment"
	RunDAP         = "dap"
	RunVerify      = "verify"
	RunSymbolize   = "symbolize"
	RunMinidump    = "minidump"
)

// Run statuses.
const (
	RunCompleted = "completed"
	RunFailed    = "failed"
	RunCanceled  = "canceled"
)

// Evidence kinds.
const (
	EvidenceStack    = "stacktrace"
	EvidenceLog      = "log"
	EvidenceCommand  = "command"
	EvidenceSource   = "source"
	EvidenceGit      = "git"
	EvidenceBisect   = "bisect"
	EvidenceDAP      = "dap"
	EvidenceScan     = "scan"
	EvidenceEnv      = "environment"
	EvidenceSymbol   = "symbols"
	EvidenceMinidump = "minidump"
	EvidenceTest     = "test"
	EvidenceArtifact = "artifact"
	EvidenceNote     = "note"
)

// Bounds that keep the workspace state, tool output and artifacts bounded.
const (
	MaxEvidenceExcerpt    = 16 << 10
	MaxEvidencePerCase    = 200
	MaxHypothesesPerCase  = 50
	MaxArtifactsPerCase   = 24
	MaxArtifactBytes      = 4 << 20
	MaxCommandOutput      = 256 << 10
	MaxAnalysisInput      = 1 << 20
	MaxLogLines           = 50000
	MaxRunHistoryPerCase  = 100
	MaxCasesList          = 200
	DefaultCommandTimeout = 60
	MaxCommandTimeout     = 300
)

// Case is one persistent bug investigation: the symptom, evidence,
// hypotheses, root cause, fix and verification.
type Case struct {
	ID           string   `json:"id"`
	Signature    string   `json:"signature"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary,omitempty"`
	Status       string   `json:"status"`
	Severity     string   `json:"severity"`
	Language     string   `json:"language,omitempty"`
	Component    string   `json:"component,omitempty"`
	Environment  string   `json:"environment,omitempty"`
	Revision     string   `json:"revision,omitempty"`
	ReproCommand string   `json:"repro_command,omitempty"`
	Trigger      string   `json:"trigger,omitempty"`
	Expected     string   `json:"expected,omitempty"`
	Actual       string   `json:"actual,omitempty"`
	Error        string   `json:"error,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	DuplicateOf  string   `json:"duplicate_of,omitempty"`

	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	ClosedAt  string `json:"closed_at,omitempty"`

	RootCause    *RootCause       `json:"root_cause,omitempty"`
	Fix          *FixRecord       `json:"fix,omitempty"`
	Verification *Verification    `json:"verification,omitempty"`
	Hypotheses   []*Hypothesis    `json:"hypotheses,omitempty"`
	Evidence     []*Evidence      `json:"evidence,omitempty"`
	Timeline     []*TimelineEvent `json:"timeline,omitempty"`
	Artifacts    []Artifact       `json:"artifacts,omitempty"`
	Runs         []string         `json:"runs,omitempty"`
	Notes        []string         `json:"notes,omitempty"`
	Links        Links            `json:"links,omitempty"`
}

// Links collects external or adjacent records linked to a case.
type Links struct {
	InvestigationIDs []string `json:"investigation_ids,omitempty"`
	Files            []string `json:"files,omitempty"`
	Commits          []string `json:"commits,omitempty"`
	RelatedCases     []string `json:"related_cases,omitempty"`
	URLs             []string `json:"urls,omitempty"`
}

// RootCause is the demonstrated mechanism behind the failure. Confirmed is
// only true when evidence IDs back it; otherwise it is an unconfirmed lead.
type RootCause struct {
	Summary     string   `json:"summary"`
	Mechanism   string   `json:"mechanism,omitempty"`
	Category    string   `json:"category,omitempty"`
	File        string   `json:"file,omitempty"`
	Line        int      `json:"line,omitempty"`
	Function    string   `json:"function,omitempty"`
	Commit      string   `json:"commit,omitempty"`
	CausalChain []string `json:"causal_chain,omitempty"`
	Confirmed   bool     `json:"confirmed"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	RecordedAt  string   `json:"recorded_at"`
}

// FixRecord describes the proposed or applied repair.
type FixRecord struct {
	Summary        string   `json:"summary"`
	Description    string   `json:"description,omitempty"`
	Files          []string `json:"files,omitempty"`
	Commit         string   `json:"commit,omitempty"`
	RegressionTest string   `json:"regression_test,omitempty"`
	Applied        bool     `json:"applied"`
	RecordedAt     string   `json:"recorded_at"`
}

// Verification records one post-fix reproduction check.
type Verification struct {
	Status      string   `json:"status"`
	Command     string   `json:"command,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	RunID       string   `json:"run_id,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	VerifiedAt  string   `json:"verified_at,omitempty"`
}

// Hypothesis is one falsifiable explanation under test.
type Hypothesis struct {
	ID          string   `json:"id"`
	Statement   string   `json:"statement"`
	Status      string   `json:"status"`
	Confidence  int      `json:"confidence"`
	Prediction  string   `json:"prediction,omitempty"`
	TestPlan    string   `json:"test_plan,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	CreatedAt   string   `json:"created_at"`
	DecidedAt   string   `json:"decided_at,omitempty"`
}

// Evidence is one hashed observation attached to a case.
type Evidence struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Source        string   `json:"source,omitempty"`
	Summary       string   `json:"summary"`
	Excerpt       string   `json:"excerpt,omitempty"`
	SHA256        string   `json:"sha256"`
	Artifact      string   `json:"artifact,omitempty"`
	RunID         string   `json:"run_id,omitempty"`
	HypothesisIDs []string `json:"hypothesis_ids,omitempty"`
	CreatedAt     string   `json:"created_at"`
}

// TimelineEvent records one event in a case's investigation timeline.
type TimelineEvent struct {
	Time       string `json:"time"`
	Kind       string `json:"kind"`
	Summary    string `json:"summary"`
	RunID      string `json:"run_id,omitempty"`
	EvidenceID string `json:"evidence_id,omitempty"`
}

// Artifact is a workspace-relative stored file attached to a case or run.
type Artifact struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int    `json:"size"`
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type,omitempty"`
	CreatedAt string `json:"created_at"`
}

// Frame is one normalized stack frame.
type Frame struct {
	Index   int    `json:"index"`
	Func    string `json:"func"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Module  string `json:"module,omitempty"`
	Project bool   `json:"project,omitempty"`
}

// Signal is a deterministic clue found in a trace or log.
type Signal struct {
	Category string `json:"category"`
	Strength string `json:"strength"`
	Title    string `json:"title"`
	Matched  string `json:"matched,omitempty"`
	Line     int    `json:"line,omitempty"`
	Advice   string `json:"advice,omitempty"`
	Topic    string `json:"topic,omitempty"`
}

// Suspect ranks a code location or component for inspection.
type Suspect struct {
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Function string `json:"function,omitempty"`
	Reason   string `json:"reason"`
	Score    int    `json:"score"`
}

// SuggestedHypothesis is a candidate explanation and the experiment that
// would distinguish it. It is never evidence by itself.
type SuggestedHypothesis struct {
	Statement  string `json:"statement"`
	Prediction string `json:"prediction,omitempty"`
	TestPlan   string `json:"test_plan,omitempty"`
	Category   string `json:"category,omitempty"`
	Topic      string `json:"topic,omitempty"`
}

// SourceSnippet is a bounded excerpt of project source around a frame.
type SourceSnippet struct {
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	Line      int    `json:"line,omitempty"`
	Function  string `json:"function,omitempty"`
	Excerpt   string `json:"excerpt"`
}

// AnalysisResult is the deterministic result of parsing a trace, error or
// source clue. It separates observations from suggested hypotheses.
type AnalysisResult struct {
	Language      string                `json:"language,omitempty"`
	Exception     string                `json:"exception,omitempty"`
	Message       string                `json:"message,omitempty"`
	Category      string                `json:"category,omitempty"`
	Signature     string                `json:"signature,omitempty"`
	Crash         bool                  `json:"crash,omitempty"`
	Frames        []Frame               `json:"frames,omitempty"`
	ProjectFrames []Frame               `json:"project_frames,omitempty"`
	Signals       []Signal              `json:"signals,omitempty"`
	Suspects      []Suspect             `json:"suspects,omitempty"`
	Hypotheses    []SuggestedHypothesis `json:"suggested_hypotheses,omitempty"`
	NextSteps     []string              `json:"next_steps,omitempty"`
	SourceContext []SourceSnippet       `json:"source_context,omitempty"`
	ErrorLines    []string              `json:"error_lines,omitempty"`
}

// LogGroup is one normalized log message template and its occurrences.
type LogGroup struct {
	Template string `json:"template"`
	Level    string `json:"level"`
	Count    int    `json:"count"`
	FirstAt  string `json:"first_at,omitempty"`
	LastAt   string `json:"last_at,omitempty"`
	Example  string `json:"example"`
	Line     int    `json:"line,omitempty"`
}

// LogBucket is one time bucket of error/warn events.
type LogBucket struct {
	Start string `json:"start"`
	Count int    `json:"count"`
}

// LogAnalysis summarizes a log file or log excerpt.
type LogAnalysis struct {
	Lines        int            `json:"lines"`
	Counts       map[string]int `json:"counts"`
	Groups       []LogGroup     `json:"top_messages,omitempty"`
	Errors       []LogGroup     `json:"errors,omitempty"`
	Signals      []Signal       `json:"signals,omitempty"`
	Buckets      []LogBucket    `json:"error_buckets,omitempty"`
	Correlations []string       `json:"correlations,omitempty"`
	FirstError   string         `json:"first_error,omitempty"`
	LastError    string         `json:"last_error,omitempty"`
	Signature    string         `json:"signature,omitempty"`
	Summary      string         `json:"summary"`
}

// RunFinding is one source-scan lead (advisory, not a confirmed bug).
type RunFinding struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Category string `json:"category"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
	Excerpt  string `json:"excerpt,omitempty"`
	Topic    string `json:"topic,omitempty"`
}

// ScanResult is the result of a bounded source scan.
type ScanResult struct {
	FilesScanned int          `json:"files_scanned"`
	FilesSkipped int          `json:"files_skipped"`
	Findings     []RunFinding `json:"findings,omitempty"`
	Summary      string       `json:"summary"`
	Truncated    bool         `json:"truncated,omitempty"`
}

// ToolVersion is one detected runtime or build tool.
type ToolVersion struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// EnvFact is one diagnostic environment property. Secret-looking values are
// never stored.
type EnvFact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Note  string `json:"note,omitempty"`
}

// RepoState describes the git checkout the case is being debugged in.
type RepoState struct {
	Available bool   `json:"available"`
	Branch    string `json:"branch,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Dirty     bool   `json:"dirty,omitempty"`
	Error     string `json:"error,omitempty"`
}

// EnvResult is an environment diagnostic snapshot.
type EnvResult struct {
	OS         string        `json:"os"`
	Arch       string        `json:"arch"`
	WorkingDir string        `json:"working_dir"`
	Repo       RepoState     `json:"repo"`
	Tools      []ToolVersion `json:"tools,omitempty"`
	Manifests  []string      `json:"manifests,omitempty"`
	EnvNames   []string      `json:"env_names,omitempty"`
	Summary    string        `json:"summary"`
}

// GitCommit is one candidate commit touching stack frames.
type GitCommit struct {
	Hash      string   `json:"hash"`
	ShortHash string   `json:"short_hash"`
	Author    string   `json:"author,omitempty"`
	Date      string   `json:"date,omitempty"`
	Subject   string   `json:"subject"`
	Files     []string `json:"files,omitempty"`
	Why       string   `json:"why,omitempty"`
}

// GitBlameLine is one blamed line for a top frame.
type GitBlameLine struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Commit  string `json:"commit"`
	Author  string `json:"author,omitempty"`
	Date    string `json:"date,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// GitResult is the output of a suspect/ownership git analysis.
type GitResult struct {
	Repo    RepoState      `json:"repo"`
	Files   []string       `json:"files,omitempty"`
	Commits []GitCommit    `json:"commits,omitempty"`
	Blames  []GitBlameLine `json:"blames,omitempty"`
	Summary string         `json:"summary"`
}

// BisectStep is one revision tested during bisect.
type BisectStep struct {
	Revision   string `json:"revision"`
	ExitCode   int    `json:"exit_code"`
	Verdict    string `json:"verdict"`
	DurationMS int64  `json:"duration_ms"`
	Output     string `json:"output,omitempty"`
}

// BisectResult is the outcome of an automated git bisect.
type BisectResult struct {
	Good           string       `json:"good"`
	Bad            string       `json:"bad"`
	Command        string       `json:"command"`
	Culprit        string       `json:"culprit,omitempty"`
	CulpritSubject string       `json:"culprit_subject,omitempty"`
	CulpritFiles   []string     `json:"culprit_files,omitempty"`
	Steps          []BisectStep `json:"steps,omitempty"`
	ResetDone      bool         `json:"reset_done"`
	Summary        string       `json:"summary"`
}

// DAPImportResult links an existing DAP investigation into a case.
type DAPImportResult struct {
	InvestigationID string   `json:"investigation_id"`
	Title           string   `json:"title,omitempty"`
	Outcome         string   `json:"outcome,omitempty"`
	Conclusion      string   `json:"conclusion,omitempty"`
	Hypotheses      int      `json:"hypotheses"`
	EvidenceIDs     []string `json:"evidence_ids,omitempty"`
	Summary         string   `json:"summary"`
}

// Run is one persisted diagnostic execution.
type Run struct {
	ID         string `json:"id"`
	CaseID     string `json:"case_id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
	DurationMS int64  `json:"duration_ms"`
	Target     string `json:"target,omitempty"`
	Language   string `json:"language,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Error      string `json:"error,omitempty"`
	Signature  string `json:"signature,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Reproduced *bool  `json:"reproduced,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`

	Analysis     *AnalysisResult      `json:"analysis,omitempty"`
	Logs         *LogAnalysis         `json:"logs,omitempty"`
	Git          *GitResult           `json:"git,omitempty"`
	Bisect       *BisectResult        `json:"bisect,omitempty"`
	Scan         *ScanResult          `json:"scan,omitempty"`
	Env          *EnvResult           `json:"env,omitempty"`
	DAP          *DAPImportResult     `json:"dap,omitempty"`
	Verification *Verification        `json:"verification,omitempty"`
	Symbols      *SymbolizationResult `json:"symbols,omitempty"`
	Minidump     *MinidumpResult      `json:"minidump,omitempty"`

	Output      string     `json:"output,omitempty"`
	EvidenceIDs []string   `json:"evidence_ids,omitempty"`
	Artifacts   []Artifact `json:"artifacts,omitempty"`
}

// CaseInput carries the initial fields for a new case.
type CaseInput struct {
	Title        string   `json:"title"`
	Summary      string   `json:"summary,omitempty"`
	Severity     string   `json:"severity,omitempty"`
	Language     string   `json:"language,omitempty"`
	Component    string   `json:"component,omitempty"`
	Environment  string   `json:"environment,omitempty"`
	Revision     string   `json:"revision,omitempty"`
	ReproCommand string   `json:"repro_command,omitempty"`
	Trigger      string   `json:"trigger,omitempty"`
	Expected     string   `json:"expected,omitempty"`
	Actual       string   `json:"actual,omitempty"`
	Error        string   `json:"error,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	DuplicateOf  string   `json:"duplicate_of,omitempty"`
}

// CaseUpdate carries optional field updates. Nil fields are unchanged.
type CaseUpdate struct {
	Title            *string   `json:"title,omitempty"`
	Summary          *string   `json:"summary,omitempty"`
	Status           *string   `json:"status,omitempty"`
	Severity         *string   `json:"severity,omitempty"`
	Language         *string   `json:"language,omitempty"`
	Component        *string   `json:"component,omitempty"`
	Environment      *string   `json:"environment,omitempty"`
	Revision         *string   `json:"revision,omitempty"`
	ReproCommand     *string   `json:"repro_command,omitempty"`
	Trigger          *string   `json:"trigger,omitempty"`
	Expected         *string   `json:"expected,omitempty"`
	Actual           *string   `json:"actual,omitempty"`
	Error            *string   `json:"error,omitempty"`
	Tags             *[]string `json:"tags,omitempty"`
	DuplicateOf      *string   `json:"duplicate_of,omitempty"`
	RelatedCases     *[]string `json:"related_cases,omitempty"`
	Files            *[]string `json:"files,omitempty"`
	Commits          *[]string `json:"commits,omitempty"`
	URLs             *[]string `json:"urls,omitempty"`
	InvestigationIDs *[]string `json:"investigation_ids,omitempty"`
}

// HypothesisInput creates a hypothesis.
type HypothesisInput struct {
	Statement  string `json:"statement"`
	Prediction string `json:"prediction,omitempty"`
	TestPlan   string `json:"test_plan,omitempty"`
}

// HypothesisDecision records a verdict on a hypothesis.
type HypothesisDecision struct {
	Status      string   `json:"status"`
	Confidence  *int     `json:"confidence,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
}

// RootCauseInput sets or updates the root cause.
type RootCauseInput struct {
	Summary     string   `json:"summary"`
	Mechanism   string   `json:"mechanism,omitempty"`
	Category    string   `json:"category,omitempty"`
	File        string   `json:"file,omitempty"`
	Line        int      `json:"line,omitempty"`
	Function    string   `json:"function,omitempty"`
	Commit      string   `json:"commit,omitempty"`
	CausalChain []string `json:"causal_chain,omitempty"`
	Confirmed   bool     `json:"confirmed"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
}

// FixInput sets or updates the fix record.
type FixInput struct {
	Summary        string   `json:"summary"`
	Description    string   `json:"description,omitempty"`
	Files          []string `json:"files,omitempty"`
	Commit         string   `json:"commit,omitempty"`
	RegressionTest string   `json:"regression_test,omitempty"`
	Applied        bool     `json:"applied"`
}

// EvidenceInput adds an evidence record.
type EvidenceInput struct {
	Kind          string   `json:"kind,omitempty"`
	Source        string   `json:"source,omitempty"`
	Summary       string   `json:"summary"`
	Excerpt       string   `json:"excerpt,omitempty"`
	Artifact      string   `json:"artifact,omitempty"`
	RunID         string   `json:"run_id,omitempty"`
	HypothesisIDs []string `json:"hypothesis_ids,omitempty"`
}

// RunRequest asks the service to execute one diagnostic run.
type RunRequest struct {
	Kind   string `json:"kind"`
	CaseID string `json:"case_id,omitempty"`
	Note   string `json:"note,omitempty"`
	// Analyze and logs input.
	Text     string `json:"text,omitempty"`
	File     string `json:"file,omitempty"`
	Language string `json:"language,omitempty"`
	// Command/repro/verify input.
	Argv           []string          `json:"argv,omitempty"`
	Shell          string            `json:"shell,omitempty"`
	Stdin          string            `json:"stdin,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
	ExpectedExit   *int              `json:"expected_exit,omitempty"`
	FailureMarker  string            `json:"failure_marker,omitempty"`
	// Git and bisect input.
	Paths    []string `json:"paths,omitempty"`
	Since    string   `json:"since,omitempty"`
	Good     string   `json:"good,omitempty"`
	Bad      string   `json:"bad,omitempty"`
	MaxSteps int      `json:"max_steps,omitempty"`
	// DAP import input.
	InvestigationID string `json:"investigation_id,omitempty"`
	// Scan input.
	Categories []string `json:"categories,omitempty"`
	// Native symbolization and minidump input.
	Addresses []string `json:"addresses,omitempty"`
	Base      uint64   `json:"base,omitempty"`
}

// RunOutcome returns the stored run and the updated case.
type RunOutcome struct {
	Run  Run   `json:"run"`
	Case *Case `json:"case,omitempty"`
}

// CaseSummary is the list view of one case.
type CaseSummary struct {
	ID             string `json:"id"`
	Signature      string `json:"signature"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	Severity       string `json:"severity"`
	Language       string `json:"language,omitempty"`
	Component      string `json:"component,omitempty"`
	Category       string `json:"category,omitempty"`
	RootCauseState string `json:"root_cause_state,omitempty"`
	UpdatedAt      string `json:"updated_at"`
	Evidence       int    `json:"evidence"`
	Hypotheses     int    `json:"hypotheses"`
	OpenHypotheses int    `json:"open_hypotheses"`
	Runs           int    `json:"runs"`
	HasFix         bool   `json:"has_fix,omitempty"`
	Verified       bool   `json:"verified,omitempty"`
}

// Overview is the workspace-level debug panel summary.
type Overview struct {
	Cases          []CaseSummary  `json:"cases"`
	Total          int            `json:"total"`
	ByStatus       map[string]int `json:"by_status"`
	BySeverity     map[string]int `json:"by_severity"`
	ReferenceCount int            `json:"reference_count"`
	RecentRuns     []RunSummary   `json:"recent_runs,omitempty"`
}

// RunSummary is a compact run view.
type RunSummary struct {
	ID         string `json:"id"`
	CaseID     string `json:"case_id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Summary    string `json:"summary,omitempty"`
	StartedAt  string `json:"started_at"`
	DurationMS int64  `json:"duration_ms"`
}

// NormalizeSeverity validates a severity name and returns its canonical form.
func NormalizeSeverity(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", SeverityMedium:
		return SeverityMedium, nil
	case SeverityCritical, "blocker", "severe":
		return SeverityCritical, nil
	case SeverityHigh, "major":
		return SeverityHigh, nil
	case "normal", "moderate":
		return SeverityMedium, nil
	case SeverityLow, "minor", "trivial":
		return SeverityLow, nil
	case SeverityInfo, "informational":
		return SeverityInfo, nil
	default:
		return "", fmt.Errorf("invalid severity %q: use critical, high, medium, low or info", raw)
	}
}

// NormalizeCaseStatus validates a case status.
func NormalizeCaseStatus(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", CaseOpen:
		return CaseOpen, nil
	case CaseInvestigating, "in_progress", "in-progress":
		return CaseInvestigating, nil
	case CaseRootCause, "root-cause", "rootcause":
		return CaseRootCause, nil
	case CaseFixProposed, "fix-proposed":
		return CaseFixProposed, nil
	case CaseFixed, "resolved":
		return CaseFixed, nil
	case CaseVerified, "closed":
		return CaseVerified, nil
	case CaseWontFix, "won't_fix":
		return CaseWontFix, nil
	case CaseDuplicate, "dup":
		return CaseDuplicate, nil
	default:
		return "", fmt.Errorf("invalid case status %q: use open, investigating, root_cause_found, fix_proposed, fixed, verified, wontfix or duplicate", raw)
	}
}

// NormalizeHypothesisStatus validates a hypothesis verdict.
func NormalizeHypothesisStatus(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", HypothesisOpen:
		return HypothesisOpen, nil
	case HypothesisSupported, "confirmed", "true":
		return HypothesisSupported, nil
	case HypothesisRefuted, "rejected", "false":
		return HypothesisRefuted, nil
	case HypothesisInconclusive, "unknown":
		return HypothesisInconclusive, nil
	default:
		return "", fmt.Errorf("invalid hypothesis status %q: use open, supported, refuted or inconclusive", raw)
	}
}

// NormalizeEvidenceKind validates an evidence kind.
func NormalizeEvidenceKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case EvidenceStack, "stack", "trace", "panic":
		return EvidenceStack
	case EvidenceLog, "logs":
		return EvidenceLog
	case EvidenceCommand, "repro", "shell":
		return EvidenceCommand
	case EvidenceSource, "code", "snippet":
		return EvidenceSource
	case EvidenceGit, "blame", "commit":
		return EvidenceGit
	case EvidenceBisect, "git_bisect":
		return EvidenceBisect
	case EvidenceDAP, "debugger", "investigation":
		return EvidenceDAP
	case EvidenceScan, "static":
		return EvidenceScan
	case EvidenceEnv:
		return EvidenceEnv
	case EvidenceSymbol, "symbolize", "symbolized":
		return EvidenceSymbol
	case EvidenceMinidump, "dump", "crash_dump", "mdmp":
		return EvidenceMinidump
	case EvidenceTest, "verification":
		return EvidenceTest
	case EvidenceArtifact, "file":
		return EvidenceArtifact
	case EvidenceNote, "manual", "":
		return EvidenceNote
	default:
		return EvidenceNote
	}
}

// NormalizeRunKind validates a run kind.
func NormalizeRunKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case RunAnalyze, "stack", "stacktrace", "error", "trace":
		return RunAnalyze, nil
	case RunLogs, "log":
		return RunLogs, nil
	case RunRepro, "reproduce":
		return RunRepro, nil
	case RunCommand, "run", "exec":
		return RunCommand, nil
	case RunGit, "suspects", "git_suspects":
		return RunGit, nil
	case RunBisect, "git_bisect":
		return RunBisect, nil
	case RunScan, "source_scan", "static":
		return RunScan, nil
	case RunEnvironment, "env":
		return RunEnvironment, nil
	case RunDAP, "dap_import", "debugger":
		return RunDAP, nil
	case RunVerify, "verification":
		return RunVerify, nil
	case RunSymbolize, "symbolicate", "symbols", "addr2line", "dwarf":
		return RunSymbolize, nil
	case RunMinidump, "dump", "crash_dump", "mdmp":
		return RunMinidump, nil
	default:
		return "", fmt.Errorf("invalid run kind %q: use analyze, logs, repro, command, git, bisect, scan, environment, dap, verify, symbolize or minidump", raw)
	}
}

// NormalizeLanguage folds language aliases into canonical names. Empty or
// "auto" stays empty so detection can run.
func NormalizeLanguage(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return ""
	case "go", "golang":
		return "go"
	case "js", "javascript", "node", "nodejs", "ecmascript":
		return "javascript"
	case "ts", "typescript":
		return "typescript"
	case "py", "python", "python3":
		return "python"
	case "java", "jvm":
		return "java"
	case "kt", "kotlin":
		return "kotlin"
	case "cs", "c#", "csharp", ".net", "dotnet":
		return "dotnet"
	case "rs", "rust":
		return "rust"
	case "c":
		return "c"
	case "c++", "cxx", "cpp":
		return "cpp"
	case "rb", "ruby":
		return "ruby"
	case "php":
		return "php"
	case "swift":
		return "swift"
	case "sh", "bash", "shell", "powershell", "pwsh", "ps1":
		return "shell"
	case "other", "unknown":
		return "other"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// LanguageFromFile guesses a language from a file extension.
func LanguageFromFile(path string) string {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".go"):
		return "go"
	case strings.HasSuffix(lower, ".ts"), strings.HasSuffix(lower, ".tsx"), strings.HasSuffix(lower, ".mts"), strings.HasSuffix(lower, ".cts"):
		return "typescript"
	case strings.HasSuffix(lower, ".js"), strings.HasSuffix(lower, ".jsx"), strings.HasSuffix(lower, ".mjs"), strings.HasSuffix(lower, ".cjs"):
		return "javascript"
	case strings.HasSuffix(lower, ".py"), strings.HasSuffix(lower, ".pyi"):
		return "python"
	case strings.HasSuffix(lower, ".java"):
		return "java"
	case strings.HasSuffix(lower, ".kt"), strings.HasSuffix(lower, ".kts"):
		return "kotlin"
	case strings.HasSuffix(lower, ".cs"), strings.HasSuffix(lower, ".fs"), strings.HasSuffix(lower, ".vb"):
		return "dotnet"
	case strings.HasSuffix(lower, ".rs"):
		return "rust"
	case strings.HasSuffix(lower, ".c"), strings.HasSuffix(lower, ".h"):
		return "c"
	case strings.HasSuffix(lower, ".cc"), strings.HasSuffix(lower, ".cpp"), strings.HasSuffix(lower, ".cxx"), strings.HasSuffix(lower, ".hpp"), strings.HasSuffix(lower, ".hh"):
		return "cpp"
	case strings.HasSuffix(lower, ".rb"):
		return "ruby"
	case strings.HasSuffix(lower, ".php"):
		return "php"
	case strings.HasSuffix(lower, ".swift"):
		return "swift"
	case strings.HasSuffix(lower, ".sh"), strings.HasSuffix(lower, ".bash"), strings.HasSuffix(lower, ".zsh"), strings.HasSuffix(lower, ".ps1"):
		return "shell"
	case strings.HasSuffix(lower, ".log"), strings.HasSuffix(lower, ".txt"):
		return "log"
	}
	return ""
}

// FocusLanguage returns the first non-empty language in input order, or "".
func FocusLanguage(values ...string) string {
	for _, value := range values {
		if normalized := NormalizeLanguage(value); normalized != "" {
			return normalized
		}
	}
	return ""
}

// IsClosedStatus reports whether a status closes the case.
func IsClosedStatus(status string) bool {
	return status == CaseVerified || status == CaseWontFix || status == CaseDuplicate
}

func nowUTC() string { return time.Now().UTC().Format(time.RFC3339) }
