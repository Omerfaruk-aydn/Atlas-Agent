// Package plancore is the agent's durable planning core: one versioned,
// digest-bound plan document (goal, success criteria, scope boundaries,
// assumptions, risks, decisions, requirements, milestones, dependency-aware
// items with acceptance and verification, replan triggers and budget) plus
// deterministic quality gates, wave scheduling, evidence-bound item
// completion, independent review, approval, replanning and bridges to the
// existing workplan contract and session task ledger.
//
// A plan lives under .atlas/plan/plan.json and is the source of truth for
// what the work is. The agent edits it only through validated operations so
// scope changes are versioned, approvals stay bound to an exact definition
// digest, and an item cannot be marked done without passing evidence.
package plancore

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// Dir is the plan directory relative to the project root.
	Dir = ".atlas/plan"
	// PlanFile is the canonical plan document.
	PlanFile = "plan.json"
	// MarkdownFile is the rendered human-readable view written on every save.
	MarkdownFile = "plan.md"
	// HistoryDir keeps superseded versions inside Dir.
	HistoryDir = "history"

	// MaxPlanBytes bounds the serialized plan document.
	MaxPlanBytes = 512 << 10
	// MaxItems bounds the number of work items in one plan.
	MaxItems = 100
	// MaxTextLen bounds a single free-text field.
	MaxTextLen = 2000
	// MaxShortText bounds an identifier-like or one-line text field.
	MaxShortText = 240
	// MaxListLen bounds a single list field.
	MaxListLen = 40
	// MaxPathLen bounds one owned path.
	MaxPathLen = 240
)

// Status is the plan lifecycle state.
type Status string

const (
	StatusDraft     Status = "draft"
	StatusReviewed  Status = "reviewed"
	StatusApproved  Status = "approved"
	StatusActive    Status = "active"
	StatusDone      Status = "done"
	StatusAbandoned Status = "abandoned"
)

// AllStatuses lists every plan status in lifecycle order.
var AllStatuses = []Status{StatusDraft, StatusReviewed, StatusApproved, StatusActive, StatusDone, StatusAbandoned}

// Valid reports whether s is a known plan status.
func (s Status) Valid() bool { return slices.Contains(AllStatuses, s) }

// ItemStatus is the lifecycle state of one work item.
type ItemStatus string

const (
	ItemPending    ItemStatus = "pending"
	ItemInProgress ItemStatus = "in_progress"
	ItemBlocked    ItemStatus = "blocked"
	ItemDone       ItemStatus = "done"
	ItemSkipped    ItemStatus = "skipped"
)

// AllItemStatuses lists every item status.
var AllItemStatuses = []ItemStatus{ItemPending, ItemInProgress, ItemBlocked, ItemDone, ItemSkipped}

// Valid reports whether s is a known item status.
func (s ItemStatus) Valid() bool { return slices.Contains(AllItemStatuses, s) }

// Evidence kinds and results.
const (
	EvidenceCommand    = "command"
	EvidenceTest       = "test"
	EvidenceDebug      = "debug"
	EvidenceInspection = "inspection"
	EvidenceUser       = "user"

	ResultPass = "pass"
	ResultFail = "fail"
	ResultInfo = "info"
)

// Review verdicts.
const (
	VerdictPass = "pass"
	VerdictFail = "fail"
)

// Assumption lifecycle statuses.
const (
	AssumeOpen      = "open"
	AssumeConfirmed = "confirmed"
	AssumeRefuted   = "refuted"
)

// Replan trigger kinds.
const (
	TriggerManual            = "manual"
	TriggerBlocked           = "blocked"
	TriggerCheckFailed       = "check_failed"
	TriggerBudget            = "budget"
	TriggerAssumptionRefuted = "assumption_refuted"
	TriggerSourceDrift       = "source_drift"
	TriggerScopeChange       = "scope_change"
	TriggerRisk              = "risk"
)

// AllTriggerKinds lists every supported replan trigger kind.
var AllTriggerKinds = []string{
	TriggerManual, TriggerBlocked, TriggerCheckFailed, TriggerBudget,
	TriggerAssumptionRefuted, TriggerSourceDrift, TriggerScopeChange, TriggerRisk,
}

// Trigger statuses.
const (
	TriggerArmed     = "armed"
	TriggerFired     = "fired"
	TriggerDismissed = "dismissed"
)

// Risk levels used for risks, items and assumptions.
const (
	LevelLow    = "low"
	LevelMedium = "medium"
	LevelHigh   = "high"
)

// Approval modes mirror planspec's plan approval modes.
const (
	ApprovalAlways = "always"
	ApprovalAuto   = "auto"
	ApprovalTurbo  = "turbo"
)

// Assumption is a belief the plan relies on that the request did not settle.
type Assumption struct {
	ID         string `json:"id" description:"Stable assumption ID, e.g. A1"`
	Text       string `json:"text" description:"What is assumed to be true"`
	Confidence string `json:"confidence,omitempty" description:"low, medium or high"`
	ValidateBy string `json:"validate_by" description:"Concrete check that confirms or falsifies this assumption before it is relied on"`
	Status     string `json:"status,omitempty" description:"open, confirmed or refuted"`
	Evidence   string `json:"evidence,omitempty" description:"Observed result of the validation"`
}

// Risk is a way the plan could fail, with an early-warning trigger.
type Risk struct {
	ID         string `json:"id" description:"Stable risk ID, e.g. K1"`
	Text       string `json:"text" description:"What could go wrong"`
	Likelihood string `json:"likelihood,omitempty" description:"low, medium or high"`
	Impact     string `json:"impact,omitempty" description:"low, medium or high"`
	Mitigation string `json:"mitigation" description:"What the plan does to prevent or contain it"`
	Trigger    string `json:"trigger" description:"Observable early-warning signal that the risk is materializing"`
}

// Decision records a design choice and why it was made.
type Decision struct {
	ID           string   `json:"id" description:"Stable decision ID, e.g. D1"`
	Title        string   `json:"title" description:"Short decision title"`
	Choice       string   `json:"choice" description:"The option chosen"`
	Rationale    string   `json:"rationale" description:"Why this option, grounded in the codebase or constraints"`
	Alternatives []string `json:"alternatives,omitempty" description:"Rejected alternatives and why they lost"`
}

// Milestone groups items into a reviewable phase with an exit gate.
type Milestone struct {
	ID           string   `json:"id" description:"Stable milestone ID, e.g. M1"`
	Title        string   `json:"title" description:"Observable outcome of this milestone"`
	ExitCriteria []string `json:"exit_criteria" description:"Conditions that must hold before the milestone is complete"`
}

// Requirement is a user requirement or derived obligation the plan must satisfy.
type Requirement struct {
	ID      string   `json:"id" description:"Stable requirement ID, e.g. R1"`
	Text    string   `json:"text" description:"What must be true when the work is complete"`
	ItemIDs []string `json:"item_ids" description:"Item IDs that implement and prove this requirement"`
}

// Evidence is one observed proof for an item or the plan contract.
type Evidence struct {
	ID             string   `json:"id,omitempty" description:"Assigned hash ID, e.g. E-1a2b3c4d5e"`
	Kind           string   `json:"kind,omitempty" description:"command, test, debug, inspection or user"`
	Check          string   `json:"check,omitempty" description:"Acceptance or inspect criterion this evidence proves"`
	Command        string   `json:"command,omitempty" description:"Exact command that was run (for command/test/debug evidence)"`
	Result         string   `json:"result,omitempty" description:"pass, fail or info"`
	Detail         string   `json:"detail,omitempty" description:"Observed output, inspection finding or user statement"`
	RequirementIDs []string `json:"requirement_ids,omitempty" description:"Requirement IDs this evidence proves; the store binds item evidence to the item's requirements when omitted"`
	At             int64    `json:"at,omitempty" description:"Unix timestamp when recorded; assigned by the tool"`
	Hash           string   `json:"hash,omitempty" description:"SHA-256 of the normalized evidence; assigned by the tool"`
}

// Item is one unit of work in the plan.
type Item struct {
	ID             string     `json:"id" description:"Stable item ID, e.g. I1"`
	Title          string     `json:"title" description:"Imperative, observable outcome of this unit of work"`
	Why            string     `json:"why,omitempty" description:"Which requirement or success criterion this serves"`
	RequirementIDs []string   `json:"requirement_ids,omitempty" description:"Requirement IDs this item implements; synchronized with requirement item_ids"`
	Milestone      string     `json:"milestone" description:"Milestone ID this item belongs to"`
	OwnerRole      string     `json:"owner_role,omitempty" description:"Named specialist or role that owns this work, e.g. backend, test"`
	DependsOn      []string   `json:"depends_on,omitempty" description:"Item IDs that must be done before this item can start"`
	OwnedPaths     []string   `json:"owned_paths,omitempty" description:"Literal project-relative files or directories this item may change"`
	Acceptance     []string   `json:"acceptance" description:"Observable acceptance criteria; done is judged against these"`
	Verify         []string   `json:"verify,omitempty" description:"Commands that exit 0 when this item is done"`
	Inspect        []string   `json:"inspect,omitempty" description:"Checks that need inspection/tool evidence rather than an exit-code command"`
	Rollback       string     `json:"rollback,omitempty" description:"How to undo this item's changes; required for destructive items"`
	Destructive    bool       `json:"destructive,omitempty" description:"True when the item can delete or irreversibly change data or state"`
	Estimate       string     `json:"estimate,omitempty" description:"Size hint: S, M or L"`
	Risk           string     `json:"risk,omitempty" description:"low, medium or high"`
	Status         ItemStatus `json:"status,omitempty" description:"pending, in_progress, blocked, done or skipped; managed by the tool"`
	Evidence       []Evidence `json:"evidence,omitempty" description:"Proof recorded when the item completed; managed by the tool"`
	Notes          string     `json:"notes,omitempty" description:"Progress notes or reason for blocked/skipped"`
	BlockedBy      string     `json:"blocked_by,omitempty" description:"What is blocking this item, when status is blocked"`
}

// Trigger is an armed condition that sends the work back to planning.
type Trigger struct {
	ID        string `json:"id" description:"Stable trigger ID, e.g. T1"`
	Kind      string `json:"kind" description:"manual, blocked, check_failed, budget, assumption_refuted, source_drift, scope_change or risk"`
	Condition string `json:"condition" description:"Concrete observable condition that requires re-planning"`
	Action    string `json:"action,omitempty" description:"The default response when the condition fires"`
	Status    string `json:"status,omitempty" description:"armed, fired or dismissed; managed by the tool"`
	FiredAt   int64  `json:"fired_at,omitempty" description:"Unix timestamp when the trigger fired; assigned by the tool"`
	Note      string `json:"note,omitempty" description:"What happened when the trigger fired or was dismissed"`
}

// Budget bounds the approved plan's scope.
type Budget struct {
	MaxItems   int `json:"max_items,omitempty" description:"Maximum number of items; zero means no explicit cap"`
	MaxFiles   int `json:"max_files,omitempty" description:"Maximum distinct owned paths; zero means no explicit cap"`
	MaxAgents  int `json:"max_agents,omitempty" description:"Maximum parallel workers for ready waves; zero means default"`
	MaxMinutes int `json:"max_minutes,omitempty" description:"Time budget in minutes; zero means no explicit cap"`
}

// Approval binds a user or policy approval to one exact definition digest.
type Approval struct {
	Digest string `json:"digest"`
	By     string `json:"by"` // user, auto or policy
	Mode   string `json:"mode,omitempty"`
	Note   string `json:"note,omitempty"`
	At     int64  `json:"at"`
}

// Review records an independent critique of one exact definition digest.
type Review struct {
	Digest   string   `json:"digest"`
	Verdict  string   `json:"verdict"` // pass or fail
	Findings []string `json:"findings,omitempty"`
	Reviewer string   `json:"reviewer,omitempty"`
	At       int64    `json:"at"`
}

// RevisionNote explains one replanning version bump.
type RevisionNote struct {
	Version   int    `json:"version"`
	Reason    string `json:"reason"`
	TriggerID string `json:"trigger_id,omitempty"`
	At        int64  `json:"at"`
}

// Plan is the complete plan document.
type Plan struct {
	ID            string         `json:"id"`
	Version       int            `json:"version"`
	Status        Status         `json:"status"`
	Goal          string         `json:"goal" description:"One-sentence observable outcome of the whole plan"`
	Success       []string       `json:"success" description:"Observable conditions that define success for the request"`
	NonGoals      []string       `json:"non_goals,omitempty" description:"Explicitly out of scope to prevent scope creep"`
	Constraints   []string       `json:"constraints,omitempty" description:"Binding constraints: compatibility, style, environment, authorization"`
	Assumptions   []Assumption   `json:"assumptions,omitempty" description:"Beliefs the request did not settle, each with a validation check"`
	Risks         []Risk         `json:"risks,omitempty" description:"What could go wrong, with mitigation and early-warning trigger"`
	Decisions     []Decision     `json:"decisions,omitempty" description:"Design choices with rationale and rejected alternatives"`
	Milestones    []Milestone    `json:"milestones" description:"Reviewable phases with exit criteria"`
	Requirements  []Requirement  `json:"requirements" description:"Every user requirement mapped to items"`
	Items         []Item         `json:"items" description:"Dependency-ordered units of work with acceptance and verification"`
	Triggers      []Trigger      `json:"replan_triggers,omitempty" description:"Conditions that send work back to planning"`
	Budget        Budget         `json:"budget,omitempty" description:"Scope and execution bounds"`
	Verify        []string       `json:"verify,omitempty" description:"Contract-level commands that must exit 0 before the plan can finish"`
	Digest        string         `json:"digest,omitempty" description:"Definition digest; computed by the store"`
	Approvals     []Approval     `json:"approvals,omitempty" description:"Approvals bound to definition digests"`
	Reviews       []Review       `json:"reviews,omitempty" description:"Independent review verdicts bound to definition digests"`
	ContractProof []Evidence     `json:"contract_proof,omitempty" description:"Evidence recorded when the plan finished"`
	Revisions     []RevisionNote `json:"revisions,omitempty" description:"Why each version was replanned"`
	FinishNote    string         `json:"finish_note,omitempty" description:"Closing summary recorded when the plan finished"`
	CreatedAt     int64          `json:"created_at,omitempty"`
	UpdatedAt     int64          `json:"updated_at,omitempty"`
	Revision      uint64         `json:"revision,omitempty"`
}

// definition is the part of a plan that approvals and reviews bind to.
// Progress, evidence and history do not change it, so marking work done
// never invalidates an approval.
type definition struct {
	Goal         string        `json:"goal"`
	Success      []string      `json:"success,omitempty"`
	NonGoals     []string      `json:"non_goals,omitempty"`
	Constraints  []string      `json:"constraints,omitempty"`
	Assumptions  []Assumption  `json:"assumptions,omitempty"`
	Risks        []Risk        `json:"risks,omitempty"`
	Decisions    []Decision    `json:"decisions,omitempty"`
	Milestones   []Milestone   `json:"milestones,omitempty"`
	Requirements []Requirement `json:"requirements,omitempty"`
	Items        []itemDef     `json:"items,omitempty"`
	Triggers     []triggerDef  `json:"replan_triggers,omitempty"`
	Budget       Budget        `json:"budget"`
	Verify       []string      `json:"verify,omitempty"`
}

type itemDef struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Why            string   `json:"why,omitempty"`
	RequirementIDs []string `json:"requirement_ids,omitempty"`
	Milestone      string   `json:"milestone"`
	OwnerRole      string   `json:"owner_role,omitempty"`
	DependsOn      []string `json:"depends_on,omitempty"`
	OwnedPaths     []string `json:"owned_paths,omitempty"`
	Acceptance     []string `json:"acceptance,omitempty"`
	Verify         []string `json:"verify,omitempty"`
	Inspect        []string `json:"inspect,omitempty"`
	Rollback       string   `json:"rollback,omitempty"`
	Destructive    bool     `json:"destructive,omitempty"`
	Estimate       string   `json:"estimate,omitempty"`
	Risk           string   `json:"risk,omitempty"`
}

type triggerDef struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Condition string `json:"condition"`
	Action    string `json:"action,omitempty"`
}

// toDefinition builds the digest-bound view of a plan.
func (p *Plan) toDefinition() definition {
	d := definition{
		Goal: p.Goal, Success: p.Success, NonGoals: p.NonGoals, Constraints: p.Constraints,
		Milestones: p.Milestones, Requirements: p.Requirements, Budget: p.Budget, Verify: p.Verify,
	}
	for _, a := range p.Assumptions {
		d.Assumptions = append(d.Assumptions, Assumption{ID: a.ID, Text: a.Text, Confidence: a.Confidence, ValidateBy: a.ValidateBy})
	}
	d.Risks = slices.Clone(p.Risks)
	d.Decisions = slices.Clone(p.Decisions)
	for _, it := range p.Items {
		d.Items = append(d.Items, itemDef{
			ID: it.ID, Title: it.Title, Why: it.Why, RequirementIDs: it.RequirementIDs, Milestone: it.Milestone, OwnerRole: it.OwnerRole,
			DependsOn: it.DependsOn, OwnedPaths: it.OwnedPaths, Acceptance: it.Acceptance, Verify: it.Verify,
			Inspect: it.Inspect, Rollback: it.Rollback, Destructive: it.Destructive, Estimate: it.Estimate, Risk: it.Risk,
		})
	}
	for _, t := range p.Triggers {
		d.Triggers = append(d.Triggers, triggerDef{ID: t.ID, Kind: t.Kind, Condition: t.Condition, Action: t.Action})
	}
	return d
}

func digestValue(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// DefinitionDigest returns the digest of the plan's scope definition.
func (p *Plan) DefinitionDigest() string {
	if p == nil {
		return ""
	}
	return digestValue(p.toDefinition())
}

// ItemDefinitionDigest returns the definition digest of one item, used to
// decide whether progress survives a replan.
func ItemDefinitionDigest(it Item) string {
	return digestValue(itemDef{
		ID: it.ID, Title: it.Title, Why: it.Why, RequirementIDs: it.RequirementIDs, Milestone: it.Milestone, OwnerRole: it.OwnerRole,
		DependsOn: it.DependsOn, OwnedPaths: it.OwnedPaths, Acceptance: it.Acceptance, Verify: it.Verify,
		Inspect: it.Inspect, Rollback: it.Rollback, Destructive: it.Destructive, Estimate: it.Estimate, Risk: it.Risk,
	})
}

// ShortDigest is the display prefix of a digest.
func ShortDigest(digest string) string {
	if len(digest) <= 12 {
		return digest
	}
	return digest[:12]
}

// LatestReview returns the newest review recorded for digest.
func (p *Plan) LatestReview(digest string) (Review, bool) {
	for i := len(p.Reviews) - 1; i >= 0; i-- {
		if p.Reviews[i].Digest == digest {
			return p.Reviews[i], true
		}
	}
	return Review{}, false
}

// Approved reports whether an approval exists for digest.
func (p *Plan) Approved(digest string) (Approval, bool) {
	for i := len(p.Approvals) - 1; i >= 0; i-- {
		if p.Approvals[i].Digest == digest {
			return p.Approvals[i], true
		}
	}
	return Approval{}, false
}

// Item returns the item with id. It reports an error when the id is missing
// or ambiguous, so an operation cannot silently act on the wrong item.
func (p *Plan) Item(id string) (Item, int, error) {
	if p == nil {
		return Item{}, -1, fmt.Errorf("no plan")
	}
	index := -1
	for i, it := range p.Items {
		if it.ID != id {
			continue
		}
		if index >= 0 {
			return Item{}, -1, fmt.Errorf("item ID %q is used more than once", id)
		}
		index = i
	}
	if index < 0 {
		return Item{}, -1, fmt.Errorf("unknown item ID %q", id)
	}
	return p.Items[index], index, nil
}

// Requirement returns the requirement with id.
func (p *Plan) Requirement(id string) (Requirement, bool) {
	if p == nil {
		return Requirement{}, false
	}
	for _, req := range p.Requirements {
		if req.ID == id {
			return req, true
		}
	}
	return Requirement{}, false
}

// Milestone returns the milestone with id.
func (p *Plan) Milestone(id string) (Milestone, bool) {
	if p == nil {
		return Milestone{}, false
	}
	for _, m := range p.Milestones {
		if m.ID == id {
			return m, true
		}
	}
	return Milestone{}, false
}

// EvidenceHash is the stable identity of an evidence entry after its content
// is normalized.
func EvidenceHash(ev Evidence) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.ToLower(strings.TrimSpace(ev.Kind)),
		strings.ToLower(strings.Join(strings.Fields(ev.Check), " ")),
		strings.ToLower(strings.Join(strings.Fields(ev.Command), " ")),
		strings.ToLower(strings.TrimSpace(ev.Result)),
		strings.ToLower(strings.Join(strings.Fields(ev.Detail), " ")),
		strings.Join(normalizedRequirementIDs(ev.RequirementIDs), ","),
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// normalizedRequirementIDs trims, deduplicates and sorts requirement IDs so
// hashes are stable regardless of input order.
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

// NormalizeEvidence trims fields, fills defaults and stamps hash/time.
func NormalizeEvidence(ev Evidence, now int64) Evidence {
	ev.Kind = strings.ToLower(strings.TrimSpace(ev.Kind))
	ev.Check = strings.TrimSpace(ev.Check)
	ev.Command = strings.TrimSpace(ev.Command)
	ev.Result = strings.ToLower(strings.TrimSpace(ev.Result))
	ev.Detail = strings.TrimSpace(ev.Detail)
	ev.RequirementIDs = normalizedRequirementIDs(ev.RequirementIDs)
	if ev.Kind == "" {
		switch {
		case ev.Command != "":
			ev.Kind = EvidenceCommand
		case ev.Result == ResultPass:
			ev.Kind = EvidenceInspection
		}
	}
	if ev.Result == "" {
		ev.Result = ResultPass
	}
	if ev.At == 0 {
		ev.At = now
	}
	full := EvidenceHash(ev)
	ev.Hash = full
	if ev.ID == "" {
		ev.ID = "E-" + full[:10]
	}
	return ev
}

func normalizedWhitespace(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func newID(prefix string, now time.Time) string {
	var buf [3]byte
	_, _ = rand.Read(buf[:])
	return fmt.Sprintf("%s-%s-%s", prefix, now.UTC().Format("20060102-150405"), hex.EncodeToString(buf[:]))
}
