// Package invariantforge derives invariants for changed functions, turns
// them into property-based tests, and proves the tests are meaningful by
// mutation testing: a generated test is kept only when it kills mutants of
// the changed code that the project's existing tests did not kill.
//
// The result of a run is the stable JSON document described by Report.
package invariantforge

import (
	"time"
)

// SchemaVersion is the version of the Report JSON shape. It is bumped only
// for breaking changes to field names or meaning.
const SchemaVersion = 1

// Language identifies a source language the forge understands.
type Language string

const (
	LangGo     Language = "go"
	LangPython Language = "python"
	LangTS     Language = "typescript"
)

// InvariantKind names a family of derived properties.
type InvariantKind string

const (
	KindNoPanic     InvariantKind = "no_panic"
	KindRoundTrip   InvariantKind = "round_trip"
	KindIdempotent  InvariantKind = "idempotent"
	KindMonotonic   InvariantKind = "monotonic"
	KindLengthLE    InvariantKind = "length_not_greater"
	KindLengthEQ    InvariantKind = "length_preserved"
	KindLengthGE    InvariantKind = "length_not_smaller"
	KindSorted      InvariantKind = "sorted_output"
	KindCommutative InvariantKind = "commutative"
	KindAgent       InvariantKind = "agent_proposed"
)

// Invariant statuses and rejection reasons.
const (
	StatusKept     = "kept"
	StatusRejected = "rejected"

	ReasonKilledNew        = "kills mutants the existing tests did not kill"
	ReasonVacuous          = "vacuous: holds for every mutant"
	ReasonRedundant        = "redundant: only kills mutants already killed by existing or earlier forge tests"
	ReasonNoMutants        = "no mutants could be generated for the function"
	ReasonCompileError     = "does not compile"
	ReasonFailsOnOriginal  = "fails on the original code (suspected bug or wrong invariant)"
	ReasonNotExercising    = "vacuous: never calls the function under test"
	ReasonNotRun           = "not run: time budget exhausted"
	ReasonBaselineMissing  = "not evaluated: baseline did not complete"
	ReasonInvalidProposal  = "invalid proposal"
	ReasonUnsupportedTypes = "unsupported parameter types"
)

// Options configure a forge run. The zero value is usable.
type Options struct {
	// Root is the project root (the directory holding go.mod, package.json or
	// the Python sources). Required.
	Root string
	// Base is the git revision the working tree is compared against.
	// Empty means HEAD. Untracked files count as fully changed.
	Base string
	// Paths restricts change detection to these files or directories
	// (slash-separated, relative to Root).
	Paths []string
	// Functions names functions to analyse explicitly ("Name", "Recv.Name" or
	// "path/file.go:Name") instead of consulting git.
	Functions []string
	// MaxFunctions bounds how many changed functions are processed.
	// Zero means 8.
	MaxFunctions int
	// MaxMutantsPerFunction bounds mutants per function. Zero means 24.
	MaxMutantsPerFunction int
	// Timeout bounds the whole validation. Zero means 5 minutes.
	Timeout time.Duration
	// RunTimeout bounds one test run (one mutant). Zero means 30 seconds.
	RunTimeout time.Duration
	// Proposals are invariants written by the agent.
	Proposals []Proposal
	// WorkDir is the parent directory for temporary workspaces. Empty means
	// the operating system's temp directory.
	WorkDir string
	// ID reuses an existing run directory. Empty creates a new run.
	ID string
	// DryRun validates but installs nothing into the project.
	DryRun bool
	// Runner overrides test execution. It exists so tests can inject
	// failures; production code leaves it nil.
	Runner Runner
}

// Proposal is an invariant written by the agent. The forge only validates it:
// it must compile, run green on the original code, call the function under
// test and kill at least one mutant that the existing tests miss.
type Proposal struct {
	// Function is the changed function the property is about.
	Function string `json:"function"`
	// Name is a short identifier, letters and digits only.
	Name string `json:"name"`
	// Description states the invariant in one sentence.
	Description string `json:"description"`
	// Code is source text. Go: one or more Test/Fuzz functions whose names
	// start with TestForge or FuzzForge, plus optional helpers starting with
	// forge. Python: pytest functions named test_forge_*. TypeScript: the
	// body of test(...) calls, written in full.
	Code string `json:"code"`
	// Imports are extra Go import paths, Python import lines, or TypeScript
	// import statements the code needs.
	Imports []string `json:"imports,omitempty"`
}

// Report is the stable, machine-readable result of a forge run. It is stored
// as report.json under .atlas/invariants/<id>/ and consumed by other tools.
type Report struct {
	SchemaVersion int              `json:"schema_version"`
	ID            string           `json:"id"`
	Root          string           `json:"root"`
	Base          string           `json:"base"`
	Status        string           `json:"status"` // "analyzed", "generated", "validated" or "partial".
	StartedAt     time.Time        `json:"started_at"`
	DurationMS    int64            `json:"duration_ms"`
	Functions     []FunctionResult `json:"functions"`
	Summary       Summary          `json:"summary"`
	Findings      []Finding        `json:"findings"`
	Warnings      []string         `json:"warnings"`
}

// Summary aggregates all functions of a run.
type Summary struct {
	Functions     int     `json:"functions"`
	Invariants    int     `json:"invariants"`
	TestsAdded    int     `json:"tests_added"`
	TestsRejected int     `json:"tests_rejected"`
	MutantsTotal  int     `json:"mutants_total"`
	KilledBefore  int     `json:"killed_before"`
	KilledAfter   int     `json:"killed_after"`
	ScoreBefore   float64 `json:"score_before"`
	ScoreAfter    float64 `json:"score_after"`
	ScoreDelta    float64 `json:"score_delta"`
}

// FunctionResult is the per-function record other tools rely on.
type FunctionResult struct {
	Function  string   `json:"function"`
	File      string   `json:"file"`
	Language  Language `json:"language"`
	Signature string   `json:"signature"`
	StartLine int      `json:"start_line"`
	EndLine   int      `json:"end_line"`
	Callers   []string `json:"callers,omitempty"`

	Invariants []InvariantRecord `json:"invariants"`
	TestsAdded []TestAdded       `json:"tests_added"`

	MutantsTotal   int            `json:"mutants_total"`
	KilledBefore   int            `json:"killed_before"`
	KilledAfter    int            `json:"killed_after"`
	InvalidMutants int            `json:"invalid_mutants"`
	SkippedMutants int            `json:"skipped_mutants"`
	Survived       []SurvivedInfo `json:"survived"`
	ScoreBefore    float64        `json:"score_before"`
	ScoreAfter     float64        `json:"score_after"`
	ScoreDelta     float64        `json:"score_delta"`
}

// InvariantRecord describes one candidate invariant and its fate.
type InvariantRecord struct {
	ID          string        `json:"id"`
	Kind        InvariantKind `json:"kind"`
	Description string        `json:"description"`
	Source      string        `json:"source"` // "heuristic" or "agent".
	Status      string        `json:"status"` // "candidate", "kept" or "rejected".
	Reason      string        `json:"reason,omitempty"`
	Tests       []string      `json:"tests,omitempty"`
}

// TestAdded is a generated test that survived validation.
type TestAdded struct {
	Name        string `json:"name"`
	File        string `json:"file"`
	InvariantID string `json:"invariant_id"`
	Kind        string `json:"kind"` // "property", "fuzz".
	NewKills    int    `json:"new_kills"`
}

// SurvivedInfo is a mutant no test killed.
type SurvivedInfo struct {
	ID          string `json:"id"`
	Line        int    `json:"line"`
	Operator    string `json:"operator"`
	Description string `json:"description"`
}

// Finding reports an invariant that fails on the original code, which is
// either a real bug or a wrong invariant. The test is never written.
type Finding struct {
	Function    string `json:"function"`
	InvariantID string `json:"invariant_id"`
	Description string `json:"description"`
	Output      string `json:"output"`
}

// Score returns killed/total, or 0 when total is 0.
func Score(killed, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(killed) / float64(total)
}
