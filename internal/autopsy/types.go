// Package autopsy turns a production failure artifact (stack trace,
// structured JSON log, Sentry-like event, or HAR request) into a verified
// local reproduction inside an isolated rehearsal copy, coordinates a
// root-cause swarm via Atlas's existing swarm machinery, enforces a strict
// completion gate, and writes a structured autopsy report under
// .atlas/autopsy/<id>/.
package autopsy

import (
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/rehearsal"
)

// Format identifies the recognized incident input format.
type Format string

const (
	FormatGoStack     Format = "go_stack"
	FormatPythonTrace Format = "python_traceback"
	FormatJSStack     Format = "js_stack"
	FormatJavaStack   Format = "java_stack"
	FormatJSONLog     Format = "json_log"
	FormatSentryEvent Format = "sentry_event"
	FormatHAR         Format = "har"
	FormatUnknown     Format = "unknown"
)

// RunStatus tracks the lifecycle of one incident autopsy.
type RunStatus string

const (
	StatusPending     RunStatus = "pending"
	StatusParsing     RunStatus = "parsing"
	StatusReproducing RunStatus = "reproducing"
	StatusReproduced  RunStatus = "reproduced"
	StatusSwarmActive RunStatus = "swarm_running"
	StatusVerifying   RunStatus = "verifying"
	StatusCompleted   RunStatus = "completed"
	StatusFailed      RunStatus = "failed"
	StatusCancelled   RunStatus = "cancelled"
)

// HypothesisVerdict is the outcome of investigating one root-cause hypothesis.
type HypothesisVerdict string

const (
	VerdictPending      HypothesisVerdict = "pending"
	VerdictConfirmed    HypothesisVerdict = "confirmed"
	VerdictRefuted      HypothesisVerdict = "refuted"
	VerdictInconclusive HypothesisVerdict = "inconclusive"
)

// Frame is one stack frame extracted from an incident payload.
type Frame struct {
	Raw      string `json:"raw,omitempty"`
	Function string `json:"function,omitempty"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	RepoPath string `json:"repo_path,omitempty"`
	InRepo   bool   `json:"in_repo"`
	Symbol   string `json:"symbol,omitempty"`
}

// ErrorSignature uniquely identifies an error by its normalized type and top
// in-repo frame so reproduction verification can prove the same bug fired.
type ErrorSignature struct {
	ErrorType         string `json:"error_type"`
	TopRepoFile       string `json:"top_repo_file,omitempty"`
	TopRepoLine       int    `json:"top_repo_line,omitempty"`
	TopFunction       string `json:"top_function,omitempty"`
	NormalizedMessage string `json:"normalized_message,omitempty"`
	Canonical         string `json:"canonical"`
}

// RequestInput captures HTTP request and response context from HAR or event
// payloads.
type RequestInput struct {
	Method         string            `json:"method,omitempty"`
	URL            string            `json:"url,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Query          map[string]string `json:"query,omitempty"`
	Body           string            `json:"body,omitempty"`
	ResponseStatus int               `json:"response_status,omitempty"`
	ResponseBody   string            `json:"response_body,omitempty"`
}

// Incident is the normalized representation of a production failure.
type Incident struct {
	Format        Format            `json:"format"`
	Flagged       bool              `json:"flagged,omitempty"`
	ParseWarnings []string          `json:"parse_warnings,omitempty"`
	ErrorType     string            `json:"error_type,omitempty"`
	Message       string            `json:"message,omitempty"`
	Severity      string            `json:"severity,omitempty"`
	Frames        []Frame           `json:"frames,omitempty"`
	Signature     ErrorSignature    `json:"signature"`
	Request       *RequestInput     `json:"request,omitempty"`
	Environment   map[string]string `json:"environment,omitempty"`
	Timestamps    []time.Time       `json:"timestamps,omitempty"`
	Raw           string            `json:"raw"`
}

// TopRepoFrame returns the first frame mapped inside the repository.
func (inc Incident) TopRepoFrame() (Frame, bool) {
	for _, f := range inc.Frames {
		if f.InRepo && f.RepoPath != "" {
			return f, true
		}
	}
	return Frame{}, false
}

// SignatureMatchResult explains whether an observed failure matches the target
// incident signature.
type SignatureMatchResult struct {
	Matched         bool   `json:"matched"`
	TypeMatched     bool   `json:"type_matched"`
	TopFrameMatched bool   `json:"top_frame_matched"`
	Reason          string `json:"reason"`
}

// ReproCandidate is a generated minimal failing reproduction.
type ReproCandidate struct {
	File        rehearsal.File `json:"file"`
	Command     string         `json:"command"`
	Description string         `json:"description,omitempty"`
}

// ReproAttempt records one bounded reproduction run inside the rehearsal copy.
type ReproAttempt struct {
	Attempt           int                  `json:"attempt"`
	ReproFile         rehearsal.File       `json:"repro_file"`
	Command           string               `json:"command"`
	ExitCode          int                  `json:"exit_code"`
	TimedOut          bool                 `json:"timed_out,omitempty"`
	Output            string               `json:"output,omitempty"`
	ObservedSignature ErrorSignature       `json:"observed_signature"`
	SignatureMatch    SignatureMatchResult `json:"signature_match"`
	Verified          bool                 `json:"verified"`
	DurationMs        int64                `json:"duration_ms"`
	Error             string               `json:"error,omitempty"`
	Timestamp         time.Time            `json:"timestamp"`
}

// ReproductionSummary aggregates all reproduction attempts and the final
// verified artifact.
type ReproductionSummary struct {
	Verified        bool           `json:"verified"`
	MaxAttempts     int            `json:"max_attempts"`
	VerifiedAttempt int            `json:"verified_attempt,omitempty"`
	ReproFilePath   string         `json:"repro_file_path,omitempty"`
	Command         string         `json:"command,omitempty"`
	Attempts        []ReproAttempt `json:"attempts"`
}

// Hypothesis records one root-cause hypothesis owned by a read-only swarm
// worker.
type Hypothesis struct {
	ID        string            `json:"id"`
	Statement string            `json:"statement"`
	Owner     string            `json:"owner,omitempty"`
	Evidence  []string          `json:"evidence,omitempty"`
	Verdict   HypothesisVerdict `json:"verdict"`
}

// RootCause summarizes the confirmed root cause of the incident.
type RootCause struct {
	Summary     string `json:"summary,omitempty"`
	File        string `json:"file,omitempty"`
	Line        int    `json:"line,omitempty"`
	Symbol      string `json:"symbol,omitempty"`
	Explanation string `json:"explanation,omitempty"`
}

// RegressionTest records the verified regression test produced for the fix.
type RegressionTest struct {
	Path    string `json:"path,omitempty"`
	Command string `json:"command,omitempty"`
	Passed  bool   `json:"passed"`
}

// GateResult captures the outcome of the autopsy completion gate.
type GateResult struct {
	Passed              bool     `json:"passed"`
	ReproPassed         bool     `json:"repro_passed"`
	ExistingTestsPassed bool     `json:"existing_tests_passed"`
	NoUnrelatedChanges  bool     `json:"no_unrelated_changes"`
	VerifierPassed      bool     `json:"verifier_passed"`
	UnrelatedFiles      []string `json:"unrelated_files,omitempty"`
	Reasons             []string `json:"reasons,omitempty"`
}

// TimelineEvent records one milestone in the autopsy run.
type TimelineEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Phase     string    `json:"phase"`
	Summary   string    `json:"summary"`
	Details   string    `json:"details,omitempty"`
}

// Report is the complete persisted autopsy artifact under
// .atlas/autopsy/<id>/.
type Report struct {
	ID             string              `json:"id"`
	SessionID      string              `json:"session_id,omitempty"`
	SwarmSessionID string              `json:"swarm_session_id,omitempty"`
	RepoRoot       string              `json:"repo_root"`
	Status         RunStatus           `json:"status"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
	CompletedAt    *time.Time          `json:"completed_at,omitempty"`
	Incident       Incident            `json:"incident"`
	Timeline       []TimelineEvent     `json:"timeline"`
	Reproduction   ReproductionSummary `json:"reproduction"`
	Hypotheses     []Hypothesis        `json:"hypotheses,omitempty"`
	RootCause      RootCause           `json:"root_cause"`
	FixDiff        string              `json:"fix_diff,omitempty"`
	ChangedFiles   []string            `json:"changed_files,omitempty"`
	RegressionTest RegressionTest      `json:"regression_test"`
	Gate           GateResult          `json:"gate"`
	ResidualRisk   []string            `json:"residual_risk,omitempty"`
	LessonsStored  bool                `json:"lessons_stored"`
	Error          string              `json:"error,omitempty"`
	ReportJSONPath string              `json:"report_json_path,omitempty"`
	ReportMDPath   string              `json:"report_markdown_path,omitempty"`
}
