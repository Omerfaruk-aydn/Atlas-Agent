// Package speccore is the durable specification core: versioned, digest-bound
// specifications (goal, non-goals, constraints, requirements with acceptance
// and verification, architecture decisions, contract checks, independent
// reviews, approvals and verification evidence) plus deterministic lint,
// traceability against the active plan, and drift detection between verified
// specifications and the files they depend on.
//
// A specification lives under .atlas/specs/<id>/spec.json and is the long-lived
// statement of intent for a feature or system. Plans are per-task work orders;
// specifications outlive them. The agent edits a specification only through
// validated operations so scope changes are versioned, approvals stay bound to
// an exact definition digest, and a specification is marked verified only when
// passing evidence proves every requirement.
package speccore

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	// Dir is the specification directory relative to the project root.
	Dir = ".atlas/specs"
	// SpecFile is the canonical specification document name.
	SpecFile = "spec.json"
	// MarkdownFile is the rendered human-readable view written on every save.
	MarkdownFile = "spec.md"
	// HistoryDir keeps superseded versions inside a specification's directory.
	HistoryDir = "history"

	// MaxSpecBytes bounds the serialized specification document.
	MaxSpecBytes = 512 << 10
	// MaxRequirements bounds one specification's requirement count.
	MaxRequirements = 100
	// MaxTextLen bounds a single free-text field.
	MaxTextLen = 2000
	// MaxShortText bounds an identifier-like or one-line text field.
	MaxShortText = 240
	// MaxListLen bounds a single list field.
	MaxListLen = 40
	// MaxPathLen bounds one linked path.
	MaxPathLen = 240
	// MaxEvidence bounds evidence entries in one verification record.
	MaxEvidence = 64
	// MaxFingerprintFiles bounds files hashed under one linked path.
	MaxFingerprintFiles = 2000
)

// Status is the specification lifecycle state.
type Status string

const (
	StatusDraft        Status = "draft"
	StatusInReview     Status = "in_review"
	StatusApproved     Status = "approved"
	StatusImplementing Status = "implementing"
	StatusVerified     Status = "verified"
	StatusSuperseded   Status = "superseded"
	StatusDeprecated   Status = "deprecated"
)

// AllStatuses lists every specification status in lifecycle order.
var AllStatuses = []Status{
	StatusDraft, StatusInReview, StatusApproved, StatusImplementing,
	StatusVerified, StatusSuperseded, StatusDeprecated,
}

// Valid reports whether s is a known specification status.
func (s Status) Valid() bool { return slices.Contains(AllStatuses, s) }

// Terminal reports whether s closes the specification's active life.
func (s Status) Terminal() bool {
	return s == StatusSuperseded || s == StatusDeprecated
}

// Active reports whether the specification still describes intended behavior.
func (s Status) Active() bool {
	return s != StatusSuperseded && s != StatusDeprecated
}

// Priority is the obligation strength of a requirement.
type Priority string

const (
	PriorityMust   Priority = "must"
	PriorityShould Priority = "should"
	PriorityMay    Priority = "may"
)

// AllPriorities lists every requirement priority.
var AllPriorities = []Priority{PriorityMust, PriorityShould, PriorityMay}

// Valid reports whether p is a known requirement priority.
func (p Priority) Valid() bool { return slices.Contains(AllPriorities, p) }

// Decision statuses.
const (
	DecisionProposed   = "proposed"
	DecisionAccepted   = "accepted"
	DecisionSuperseded = "superseded"
	DecisionDeprecated = "deprecated"
)

// AllDecisionStatuses lists every architecture decision status.
var AllDecisionStatuses = []string{DecisionProposed, DecisionAccepted, DecisionSuperseded, DecisionDeprecated}

// Review verdicts.
const (
	VerdictPass = "pass"
	VerdictFail = "fail"
)

// Approval modes mirror plancore's plan approval modes.
const (
	ApprovalAlways = "always"
	ApprovalAuto   = "auto"
	ApprovalTurbo  = "turbo"
)

// Evidence kinds.
const (
	EvidenceCommand    = "command"
	EvidenceTest       = "test"
	EvidenceDebug      = "debug"
	EvidenceInspection = "inspection"
	EvidenceUser       = "user"
)

// Evidence results.
const (
	ResultPass = "pass"
	ResultFail = "fail"
	ResultInfo = "info"
)

// Requirement is one testable obligation of the specification.
type Requirement struct {
	ID         string   `json:"id" description:"Stable requirement ID, e.g. R1"`
	Title      string   `json:"title" description:"Short requirement title"`
	Text       string   `json:"text" description:"What must be true when the work is complete"`
	Priority   Priority `json:"priority,omitempty" description:"must, should or may; defaults to should"`
	Acceptance []string `json:"acceptance" description:"Observable acceptance criteria; done is judged against these"`
	Verify     []string `json:"verify,omitempty" description:"Commands that exit 0 when this requirement is satisfied"`
	Inspect    []string `json:"inspect,omitempty" description:"Checks that need inspection evidence rather than an exit-code command"`
	Paths      []string `json:"paths,omitempty" description:"Project-relative files or directories that implement or document this requirement"`
	DependsOn  []string `json:"depends_on,omitempty" description:"Requirement IDs that must hold before this one"`
	Notes      string   `json:"notes,omitempty" description:"Clarifications or implementation notes"`
}

// Decision records an architecture decision (ADR) behind the specification.
type Decision struct {
	ID           string   `json:"id" description:"Stable decision ID, e.g. D1"`
	Title        string   `json:"title" description:"Short decision title"`
	Status       string   `json:"status,omitempty" description:"proposed, accepted, superseded or deprecated; defaults to accepted"`
	Context      string   `json:"context,omitempty" description:"The forces and constraints that led to the decision"`
	Choice       string   `json:"choice" description:"The option chosen"`
	Rationale    string   `json:"rationale" description:"Why this option, grounded in the codebase or constraints"`
	Alternatives []string `json:"alternatives,omitempty" description:"Rejected alternatives and why they lost"`
	SupersededBy string   `json:"superseded_by,omitempty" description:"Decision ID that replaces this one, when superseded"`
	At           int64    `json:"at,omitempty" description:"Unix timestamp when the decision was recorded"`
}

// Approval binds a user or policy approval to one exact definition digest.
type Approval struct {
	Digest string `json:"digest" description:"Definition digest this approval binds to"`
	By     string `json:"by" description:"user, auto or policy"`
	Mode   string `json:"mode,omitempty" description:"always, auto or turbo"`
	Note   string `json:"note,omitempty" description:"Approval note or conditions"`
	At     int64  `json:"at" description:"Unix timestamp when approved"`
}

// Review records an independent critique of one exact definition digest.
type Review struct {
	Digest   string   `json:"digest" description:"Definition digest this review binds to"`
	Verdict  string   `json:"verdict" description:"pass or fail"`
	Findings []string `json:"findings,omitempty" description:"Concrete findings for a failing review"`
	Reviewer string   `json:"reviewer,omitempty" description:"Who or what reviewed the specification"`
	At       int64    `json:"at" description:"Unix timestamp when reviewed"`
}

// Evidence is one observed proof recorded during verification.
type Evidence struct {
	ID             string   `json:"id,omitempty" description:"Assigned hash ID, e.g. E-1a2b3c4d5e"`
	Kind           string   `json:"kind,omitempty" description:"command, test, debug, inspection or user"`
	Check          string   `json:"check,omitempty" description:"Acceptance or inspect criterion this evidence proves"`
	Command        string   `json:"command,omitempty" description:"Exact command that was run (for command/test/debug evidence)"`
	Result         string   `json:"result,omitempty" description:"pass, fail or info"`
	Detail         string   `json:"detail,omitempty" description:"Observed output, inspection finding or user statement"`
	RequirementIDs []string `json:"requirement_ids,omitempty" description:"Requirement IDs this evidence proves; the store binds omitted IDs to the requirements the evidence satisfies"`
	At             int64    `json:"at,omitempty" description:"Unix timestamp when recorded; assigned by the store"`
	Hash           string   `json:"hash,omitempty" description:"SHA-256 of the normalized evidence; assigned by the store"`
}

// Verification proves one exact definition digest and snapshots the linked
// files so later changes can be detected as drift.
type Verification struct {
	Digest       string            `json:"digest" description:"Definition digest this verification proves"`
	By           string            `json:"by,omitempty" description:"Who or what recorded the verification"`
	At           int64             `json:"at" description:"Unix timestamp when verified"`
	Note         string            `json:"note,omitempty" description:"Closing note for the verification"`
	Evidence     []Evidence        `json:"evidence" description:"Passing evidence covering every requirement and contract check"`
	Fingerprints map[string]string `json:"fingerprints,omitempty" description:"SHA-256 of linked files at verification time"`
}

// RevisionNote explains one version bump of the specification.
type RevisionNote struct {
	Version int    `json:"version" description:"Version created by this revision"`
	Reason  string `json:"reason" description:"Why the definition changed"`
	At      int64  `json:"at" description:"Unix timestamp when revised"`
}

// Spec is the complete specification document.
type Spec struct {
	ID            string         `json:"id"`
	Version       int            `json:"version"`
	Status        Status         `json:"status"`
	Title         string         `json:"title" description:"Short specification title"`
	Summary       string         `json:"summary,omitempty" description:"One-paragraph overview"`
	Goal          string         `json:"goal" description:"One-sentence observable outcome of the whole specification"`
	NonGoals      []string       `json:"non_goals,omitempty" description:"Explicitly out of scope to prevent scope creep"`
	Constraints   []string       `json:"constraints,omitempty" description:"Binding constraints: compatibility, style, environment, authorization"`
	Owners        []string       `json:"owners,omitempty" description:"People, roles or teams accountable for this specification"`
	Tags          []string       `json:"tags,omitempty" description:"Free-form tags for grouping and filtering"`
	Requirements  []Requirement  `json:"requirements" description:"Every testable obligation with acceptance and verification"`
	Decisions     []Decision     `json:"decisions,omitempty" description:"Architecture decisions with rationale and rejected alternatives"`
	Verify        []string       `json:"verify,omitempty" description:"Contract-level commands that must exit 0 before the specification is verified"`
	Approvals     []Approval     `json:"approvals,omitempty" description:"Approvals bound to definition digests"`
	Reviews       []Review       `json:"reviews,omitempty" description:"Independent review verdicts bound to definition digests"`
	Verifications []Verification `json:"verifications,omitempty" description:"Verification records bound to definition digests"`
	Supersedes    string         `json:"supersedes,omitempty" description:"Specification ID this one replaces"`
	SupersededBy  string         `json:"superseded_by,omitempty" description:"Specification ID that replaces this one"`
	ClosureNote   string         `json:"closure_note,omitempty" description:"Reason recorded when superseded or deprecated"`
	Revisions     []RevisionNote `json:"revisions,omitempty" description:"Why each version was revised"`
	Digest        string         `json:"digest,omitempty" description:"Definition digest; computed by the store"`
	CreatedAt     int64          `json:"created_at,omitempty" description:"Unix timestamp when created"`
	UpdatedAt     int64          `json:"updated_at,omitempty" description:"Unix timestamp when last updated"`
	ClosedAt      int64          `json:"closed_at,omitempty" description:"Unix timestamp when superseded or deprecated"`
}

// definition is the part of a specification that approvals, reviews and
// verifications bind to. Status, closure state and recorded evidence do not
// change it.
type definition struct {
	Title        string        `json:"title"`
	Summary      string        `json:"summary,omitempty"`
	Goal         string        `json:"goal"`
	NonGoals     []string      `json:"non_goals,omitempty"`
	Constraints  []string      `json:"constraints,omitempty"`
	Owners       []string      `json:"owners,omitempty"`
	Tags         []string      `json:"tags,omitempty"`
	Requirements []Requirement `json:"requirements"`
	Decisions    []decisionDef `json:"decisions,omitempty"`
	Verify       []string      `json:"verify,omitempty"`
}

type decisionDef struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Status       string   `json:"status,omitempty"`
	Context      string   `json:"context,omitempty"`
	Choice       string   `json:"choice"`
	Rationale    string   `json:"rationale"`
	Alternatives []string `json:"alternatives,omitempty"`
	SupersededBy string   `json:"superseded_by,omitempty"`
}

func (s *Spec) toDefinition() definition {
	d := definition{
		Title:        s.Title,
		Summary:      s.Summary,
		Goal:         s.Goal,
		NonGoals:     s.NonGoals,
		Constraints:  s.Constraints,
		Owners:       s.Owners,
		Tags:         s.Tags,
		Requirements: s.Requirements,
		Verify:       s.Verify,
	}
	for _, dec := range s.Decisions {
		d.Decisions = append(d.Decisions, decisionDef{
			ID: dec.ID, Title: dec.Title, Status: dec.Status, Context: dec.Context,
			Choice: dec.Choice, Rationale: dec.Rationale, Alternatives: dec.Alternatives,
			SupersededBy: dec.SupersededBy,
		})
	}
	return d
}

// DefinitionDigest hashes the exact definition the spec asserts.
func (s *Spec) DefinitionDigest() string {
	return digestValue(s.toDefinition())
}

// Approved reports whether an approval exists for digest.
func (s *Spec) Approved(digest string) (Approval, bool) {
	for i := len(s.Approvals) - 1; i >= 0; i-- {
		if s.Approvals[i].Digest == digest {
			return s.Approvals[i], true
		}
	}
	return Approval{}, false
}

// LatestReview returns the most recent review for digest.
func (s *Spec) LatestReview(digest string) (Review, bool) {
	for i := len(s.Reviews) - 1; i >= 0; i-- {
		if s.Reviews[i].Digest == digest {
			return s.Reviews[i], true
		}
	}
	return Review{}, false
}

// LatestVerification returns the most recent verification for digest.
func (s *Spec) LatestVerification(digest string) (Verification, bool) {
	for i := len(s.Verifications) - 1; i >= 0; i-- {
		if s.Verifications[i].Digest == digest {
			return s.Verifications[i], true
		}
	}
	return Verification{}, false
}

// Requirement returns the requirement with the given ID.
func (s *Spec) Requirement(id string) (Requirement, int, error) {
	for i, r := range s.Requirements {
		if r.ID == id {
			return r, i, nil
		}
	}
	return Requirement{}, -1, fmt.Errorf("specification %s has no requirement %q", s.ID, id)
}

// Decision returns the decision with the given ID.
func (s *Spec) Decision(id string) (Decision, int, error) {
	for i, d := range s.Decisions {
		if d.ID == id {
			return d, i, nil
		}
	}
	return Decision{}, -1, fmt.Errorf("specification %s has no decision %q", s.ID, id)
}

func digestValue(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ShortDigest trims the "sha256:" prefix and keeps 12 hex characters.
func ShortDigest(digest string) string {
	digest = strings.TrimPrefix(digest, "sha256:")
	if len(digest) > 12 {
		return digest[:12]
	}
	return digest
}

var specIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// EvidenceHash computes the stable hash of one evidence entry.
func EvidenceHash(ev Evidence) string {
	payload := struct {
		Kind           string   `json:"kind"`
		Check          string   `json:"check"`
		Command        string   `json:"command"`
		Result         string   `json:"result"`
		Detail         string   `json:"detail"`
		RequirementIDs []string `json:"requirement_ids,omitempty"`
	}{ev.Kind, ev.Check, ev.Command, ev.Result, ev.Detail, normalizedRequirementIDs(ev.RequirementIDs)}
	return digestValue(payload)
}

// normalizedRequirementIDs trims, deduplicates and sorts requirement IDs so
// evidence hashes and traceability rows are deterministic.
func normalizedRequirementIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// NormalizeEvidence trims and hashes one evidence entry.
func NormalizeEvidence(ev Evidence, now int64) Evidence {
	ev.Kind = strings.ToLower(strings.TrimSpace(ev.Kind))
	ev.Check = strings.TrimSpace(ev.Check)
	ev.Command = strings.Join(strings.Fields(ev.Command), " ")
	ev.Result = strings.ToLower(strings.TrimSpace(ev.Result))
	ev.Detail = strings.TrimSpace(ev.Detail)
	ev.RequirementIDs = normalizedRequirementIDs(ev.RequirementIDs)
	if ev.At == 0 {
		ev.At = now
	}
	ev.Hash = EvidenceHash(ev)
	if ev.ID == "" {
		ev.ID = "E-" + strings.TrimPrefix(ev.Hash, "sha256:")[:10]
	}
	return ev
}

func normalizedWhitespace(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func newID(prefix string, now time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%s-%s", prefix, now.UTC().Format("20060102"), hex.EncodeToString(b[:]))
}

// newSpecID derives a readable identifier from the title.
func newSpecID(title string, now time.Time) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevDash = false
		case !prevDash && b.Len() > 0:
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 28 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	suffix := hex.EncodeToString(rnd[:])
	if slug == "" {
		return "spec-" + suffix
	}
	return slug + "-" + suffix
}
