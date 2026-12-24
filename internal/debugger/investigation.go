package debugger

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// HypothesisStatus is where a hypothesis stands.
type HypothesisStatus string

// Hypothesis states. A hypothesis is only ever decided (confirmed or
// refuted) with recorded evidence.
const (
	HypothesisOpen         HypothesisStatus = "open"
	HypothesisConfirmed    HypothesisStatus = "confirmed"
	HypothesisRefuted      HypothesisStatus = "refuted"
	HypothesisInconclusive HypothesisStatus = "inconclusive"
)

// Status values of an Investigation.
const (
	StatusPending  = "pending"
	StatusActive   = "active"
	StatusFinished = "finished"
	StatusStopped  = "stopped"
	StatusFailed   = "failed"
	StatusTimedOut = "timed_out"
)

// Overall outcomes of an investigation.
const (
	OutcomeRootCause    = "root_cause_found"
	OutcomeNotReproduce = "not_reproduced"
	OutcomeInconclusive = "inconclusive"
)

// ProbeKind is what a probe does when execution reaches it.
type ProbeKind string

// Probe kinds.
const (
	ProbeBreakpoint ProbeKind = "breakpoint"
	ProbeLogpoint   ProbeKind = "logpoint"
)

// Hypothesis is a falsifiable statement about why the program misbehaves,
// for example "parseHeader returns a nil map when the input is empty".
type Hypothesis struct {
	ID        string           `json:"id"`
	Statement string           `json:"statement"`
	Status    HypothesisStatus `json:"status"`
	Summary   string           `json:"summary,omitempty"`
	// Evidence lists the observation IDs the verdict rests on.
	Evidence  []string `json:"evidence,omitempty"`
	CreatedAt string   `json:"created_at"`
	DecidedAt string   `json:"decided_at,omitempty"`
}

// Probe is a breakpoint or logpoint placed to test a hypothesis, with the
// expressions to evaluate whenever it is reached.
type Probe struct {
	ID           string    `json:"id"`
	HypothesisID string    `json:"hypothesis_id,omitempty"`
	Kind         ProbeKind `json:"kind"`
	File         string    `json:"file"`
	Line         int       `json:"line"`
	// ActualLine is where the adapter really placed the probe when it
	// moved it to the next executable line.
	ActualLine   int      `json:"actual_line,omitempty"`
	Condition    string   `json:"condition,omitempty"`
	HitCondition string   `json:"hit_condition,omitempty"`
	LogMessage   string   `json:"log_message,omitempty"`
	Expressions  []string `json:"expressions,omitempty"`
	MaxHits      int      `json:"max_hits,omitempty"`
	Hits         int      `json:"hits"`
	Verified     bool     `json:"verified"`
	Message      string   `json:"message,omitempty"`
	Removed      bool     `json:"removed,omitempty"`
}

// FrameRecord is one stack frame at the time of an observation.
type FrameRecord struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	File  string `json:"file,omitempty"`
	Line  int    `json:"line,omitempty"`
	// Address is the adapter's instructionPointerReference when provided. The
	// debug lab can resolve it against DWARF/Go symbols without external tools.
	Address string `json:"address,omitempty"`
}

// VarRecord is one captured variable. Values are redacted and length
// limited before they are stored.
type VarRecord struct {
	Scope string `json:"scope,omitempty"`
	Name  string `json:"name"`
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
}

// ExprRecord is the result of evaluating one expression in a frame.
type ExprRecord struct {
	Expression string      `json:"expression"`
	Value      string      `json:"value,omitempty"`
	Type       string      `json:"type,omitempty"`
	Error      string      `json:"error,omitempty"`
	Children   []VarRecord `json:"children,omitempty"`
}

// Observation kinds.
const (
	ObsHit     = "hit"
	ObsLog     = "log"
	ObsStep    = "step"
	ObsStop    = "stop"
	ObsInspect = "inspect"
	ObsExit    = "exit"
	ObsTimeout = "timeout"
)

// Observation is one piece of recorded evidence: where execution was, what
// the stack and variables looked like, and what each probe expression
// evaluated to.
type Observation struct {
	ID            string        `json:"id"`
	Seq           int           `json:"seq"`
	Kind          string        `json:"kind"`
	Time          string        `json:"time"`
	ProbeID       string        `json:"probe_id,omitempty"`
	HypothesisIDs []string      `json:"hypothesis_ids,omitempty"`
	Reason        string        `json:"reason,omitempty"`
	File          string        `json:"file,omitempty"`
	Line          int           `json:"line,omitempty"`
	Func          string        `json:"func,omitempty"`
	Frames        []FrameRecord `json:"frames,omitempty"`
	Locals        []VarRecord   `json:"locals,omitempty"`
	Values        []ExprRecord  `json:"values,omitempty"`
	Output        string        `json:"output,omitempty"`
	Note          string        `json:"note,omitempty"`
	ExitCode      *int          `json:"exit_code,omitempty"`
}

// Verdict is the closing statement of an investigation.
type Verdict struct {
	Outcome    string   `json:"outcome"`
	Conclusion string   `json:"conclusion"`
	Evidence   []string `json:"evidence,omitempty"`
	Time       string   `json:"time"`
}

// Limits bound an investigation's resource use.
type Limits struct {
	// MaxDurationSeconds is the wall-clock budget; the debuggee is killed
	// when it runs out.
	MaxDurationSeconds int `json:"max_duration_seconds"`
	// MaxSteps bounds continue/step operations.
	MaxSteps int `json:"max_steps"`
	// StepWaitSeconds bounds how long one continue/step waits for the next
	// stop before the program is paused for inspection.
	StepWaitSeconds int `json:"step_wait_seconds"`
	// MaxObservations bounds stored observations.
	MaxObservations int `json:"max_observations"`
}

// Default limits.
const (
	DefaultMaxDurationSeconds = 600
	DefaultMaxSteps           = 200
	DefaultStepWaitSeconds    = 60
	DefaultMaxObservations    = 500

	// Hard ceilings: a caller may lower limits but not raise them past
	// these.
	CeilingMaxDurationSeconds = 3600
	CeilingMaxSteps           = 1000
	CeilingStepWaitSeconds    = 600
)

// WithDefaults fills zero fields with defaults and clamps to the ceilings.
func (l Limits) WithDefaults() Limits {
	if l.MaxDurationSeconds <= 0 {
		l.MaxDurationSeconds = DefaultMaxDurationSeconds
	}
	if l.MaxSteps <= 0 {
		l.MaxSteps = DefaultMaxSteps
	}
	if l.StepWaitSeconds <= 0 {
		l.StepWaitSeconds = DefaultStepWaitSeconds
	}
	if l.MaxObservations <= 0 {
		l.MaxObservations = DefaultMaxObservations
	}
	l.MaxDurationSeconds = min(l.MaxDurationSeconds, CeilingMaxDurationSeconds)
	l.MaxSteps = min(l.MaxSteps, CeilingMaxSteps)
	l.StepWaitSeconds = min(l.StepWaitSeconds, CeilingStepWaitSeconds)
	return l
}

// Investigation is the persisted record of one debugging session:
// hypotheses, the probes that test them, the observations those produced
// and the verdict.
type Investigation struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Goal     string `json:"goal,omitempty"`
	Language Kind   `json:"language"`
	Target   string `json:"target"`
	// Dir is the project directory the debuggee ran in.
	Dir string `json:"dir"`
	// AttachedPID is set when the investigation attached to a process.
	AttachedPID int    `json:"attached_pid,omitempty"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	EndedAt     string `json:"ended_at,omitempty"`

	Limits       Limits         `json:"limits"`
	Steps        int            `json:"steps"`
	Hypotheses   []*Hypothesis  `json:"hypotheses"`
	Probes       []*Probe       `json:"probes"`
	Observations []*Observation `json:"observations"`
	Verdict      *Verdict       `json:"verdict,omitempty"`

	ExitCode *int `json:"exit_code,omitempty"`
	// DroppedObservations counts observations discarded past the cap.
	DroppedObservations int `json:"dropped_observations,omitempty"`
	// ProgramOutput is the redacted tail of what the debuggee printed.
	ProgramOutput string   `json:"program_output,omitempty"`
	PriorFixes    []string `json:"prior_fixes,omitempty"`
	Notes         []string `json:"notes,omitempty"`
}

func newInvestigationID(now time.Time) string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("dbg-%s-%s", now.UTC().Format("20060102-150405"), hex.EncodeToString(b[:]))
}

func (inv *Investigation) hypothesis(id string) *Hypothesis {
	for _, h := range inv.Hypotheses {
		if h.ID == id {
			return h
		}
	}
	return nil
}

func (inv *Investigation) probe(id string) *Probe {
	for _, p := range inv.Probes {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (inv *Investigation) observation(id string) *Observation {
	for _, o := range inv.Observations {
		if o.ID == id {
			return o
		}
	}
	return nil
}

func (inv *Investigation) addHypothesis(statement string, now time.Time) *Hypothesis {
	h := &Hypothesis{
		ID:        fmt.Sprintf("h%d", len(inv.Hypotheses)+1),
		Statement: statement,
		Status:    HypothesisOpen,
		CreatedAt: now.UTC().Format(time.RFC3339),
	}
	inv.Hypotheses = append(inv.Hypotheses, h)
	return h
}

// evidenceFor returns the IDs of observations linked to a hypothesis,
// directly or through one of its probes.
func (inv *Investigation) evidenceFor(hypothesisID string) []string {
	var ids []string
	for _, o := range inv.Observations {
		for _, hid := range o.HypothesisIDs {
			if hid == hypothesisID {
				ids = append(ids, o.ID)
				break
			}
		}
	}
	return ids
}

// ActiveProbes returns the probes that are currently placed.
func (inv *Investigation) ActiveProbes() []*Probe {
	var out []*Probe
	for _, p := range inv.Probes {
		if !p.Removed {
			out = append(out, p)
		}
	}
	return out
}

// Active reports whether the investigation still owns a debuggee.
func (inv *Investigation) Active() bool {
	return inv.Status == StatusActive || inv.Status == StatusPending
}
