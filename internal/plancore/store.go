package plancore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

var storeMu sync.Mutex

var planIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func planRoot(root string) string     { return filepath.Join(root, filepath.FromSlash(Dir)) }
func planPath(root string) string     { return filepath.Join(planRoot(root), PlanFile) }
func markdownPath(root string) string { return filepath.Join(planRoot(root), MarkdownFile) }
func historyDir(root string) string   { return filepath.Join(planRoot(root), HistoryDir) }
func historyPath(root, id string, version int) string {
	return filepath.Join(historyDir(root), fmt.Sprintf("%s-v%04d.json", id, version))
}

// Load reads the current plan under root. It returns nil, nil when there is
// no plan file. A malformed plan is an error rather than silently ignored.
func Load(root string) (*Plan, error) {
	if root == "" || workplan.IsAtlasHome(root) {
		return nil, nil
	}
	data, err := readBounded(planPath(root), MaxPlanBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse decodes and validates a plan document.
func Parse(data []byte) (*Plan, error) {
	var plan Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return nil, fmt.Errorf("%s/%s is not valid JSON: %w", Dir, PlanFile, err)
	}
	Normalize(&plan)
	if err := Validate(&plan); err != nil {
		return nil, fmt.Errorf("%s/%s: %w", Dir, PlanFile, err)
	}
	plan.Digest = plan.DefinitionDigest()
	return &plan, nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", filepath.Base(path), limit>>10)
	}
	return os.ReadFile(path)
}

// Normalize canonicalizes the fields that are compared, hashed and stored.
func Normalize(p *Plan) {
	if p == nil {
		return
	}
	p.ID = strings.TrimSpace(p.ID)
	p.Goal = strings.TrimSpace(p.Goal)
	if p.Status == "" {
		p.Status = StatusDraft
	}
	p.Success = trimList(p.Success)
	p.NonGoals = trimList(p.NonGoals)
	p.Constraints = trimList(p.Constraints)
	p.Verify = normalizeCommands(p.Verify)
	for i := range p.Assumptions {
		a := &p.Assumptions[i]
		a.ID, a.Text, a.ValidateBy, a.Evidence = strings.TrimSpace(a.ID), strings.TrimSpace(a.Text), strings.TrimSpace(a.ValidateBy), strings.TrimSpace(a.Evidence)
		a.Confidence = strings.ToLower(strings.TrimSpace(a.Confidence))
		a.Status = strings.ToLower(strings.TrimSpace(a.Status))
		if a.Status == "" {
			a.Status = AssumeOpen
		}
	}
	for i := range p.Risks {
		r := &p.Risks[i]
		r.ID, r.Text, r.Mitigation, r.Trigger = strings.TrimSpace(r.ID), strings.TrimSpace(r.Text), strings.TrimSpace(r.Mitigation), strings.TrimSpace(r.Trigger)
		r.Likelihood = strings.ToLower(strings.TrimSpace(r.Likelihood))
		r.Impact = strings.ToLower(strings.TrimSpace(r.Impact))
	}
	for i := range p.Decisions {
		d := &p.Decisions[i]
		d.ID, d.Title, d.Choice, d.Rationale = strings.TrimSpace(d.ID), strings.TrimSpace(d.Title), strings.TrimSpace(d.Choice), strings.TrimSpace(d.Rationale)
		d.Alternatives = trimList(d.Alternatives)
	}
	for i := range p.Milestones {
		m := &p.Milestones[i]
		m.ID, m.Title = strings.TrimSpace(m.ID), strings.TrimSpace(m.Title)
		m.ExitCriteria = trimList(m.ExitCriteria)
	}
	for i := range p.Requirements {
		r := &p.Requirements[i]
		r.ID, r.Text = strings.TrimSpace(r.ID), strings.TrimSpace(r.Text)
		r.ItemIDs = trimList(r.ItemIDs)
	}
	for i := range p.Items {
		it := &p.Items[i]
		it.ID, it.Title, it.Why = strings.TrimSpace(it.ID), strings.TrimSpace(it.Title), strings.TrimSpace(it.Why)
		it.RequirementIDs = trimList(it.RequirementIDs)
		it.Milestone = strings.TrimSpace(it.Milestone)
		it.OwnerRole = strings.TrimSpace(it.OwnerRole)
		it.Rollback = strings.TrimSpace(it.Rollback)
		it.Notes = strings.TrimSpace(it.Notes)
		it.BlockedBy = strings.TrimSpace(it.BlockedBy)
		it.Estimate = strings.ToUpper(strings.TrimSpace(it.Estimate))
		it.Risk = strings.ToLower(strings.TrimSpace(it.Risk))
		it.Status = ItemStatus(strings.ToLower(strings.TrimSpace(string(it.Status))))
		if it.Status == "" {
			it.Status = ItemPending
		}
		it.DependsOn = trimList(it.DependsOn)
		it.OwnedPaths = normalizePaths(it.OwnedPaths)
		it.Acceptance = trimList(it.Acceptance)
		it.Verify = normalizeCommands(it.Verify)
		it.Inspect = trimList(it.Inspect)
		for j := range it.Evidence {
			it.Evidence[j] = trimEvidence(it.Evidence[j])
		}
	}
	for i := range p.Triggers {
		t := &p.Triggers[i]
		t.ID, t.Condition, t.Action, t.Note = strings.TrimSpace(t.ID), strings.TrimSpace(t.Condition), strings.TrimSpace(t.Action), strings.TrimSpace(t.Note)
		t.Kind = strings.ToLower(strings.TrimSpace(t.Kind))
		t.Status = strings.ToLower(strings.TrimSpace(t.Status))
		if t.Status == "" {
			t.Status = TriggerArmed
		}
	}
	for i := range p.ContractProof {
		p.ContractProof[i] = trimEvidence(p.ContractProof[i])
	}
	syncRequirementLinks(p)
}

// syncRequirementLinks keeps the requirement-to-item mapping bidirectional:
// requirement.item_ids and item.requirement_ids always name each other, so
// traceability holds whichever side a caller populated.
func syncRequirementLinks(p *Plan) {
	if p == nil {
		return
	}
	reqIndex := make(map[string]int, len(p.Requirements))
	for i := range p.Requirements {
		p.Requirements[i].ID = strings.TrimSpace(p.Requirements[i].ID)
		p.Requirements[i].ItemIDs = trimList(p.Requirements[i].ItemIDs)
		if p.Requirements[i].ID != "" {
			reqIndex[p.Requirements[i].ID] = i
		}
	}
	itemIndex := make(map[string]int, len(p.Items))
	for i := range p.Items {
		p.Items[i].ID = strings.TrimSpace(p.Items[i].ID)
		p.Items[i].RequirementIDs = trimList(p.Items[i].RequirementIDs)
		if p.Items[i].ID != "" {
			itemIndex[p.Items[i].ID] = i
		}
	}
	for i := range p.Requirements {
		req := &p.Requirements[i]
		for _, itemID := range req.ItemIDs {
			idx, ok := itemIndex[itemID]
			if !ok || req.ID == "" || slices.Contains(p.Items[idx].RequirementIDs, req.ID) {
				continue
			}
			p.Items[idx].RequirementIDs = append(p.Items[idx].RequirementIDs, req.ID)
		}
	}
	for i := range p.Items {
		it := &p.Items[i]
		for _, reqID := range it.RequirementIDs {
			idx, ok := reqIndex[reqID]
			if !ok || it.ID == "" || slices.Contains(p.Requirements[idx].ItemIDs, it.ID) {
				continue
			}
			p.Requirements[idx].ItemIDs = append(p.Requirements[idx].ItemIDs, it.ID)
		}
	}
}

func trimEvidence(ev Evidence) Evidence {
	ev.Kind = strings.ToLower(strings.TrimSpace(ev.Kind))
	ev.Check = strings.TrimSpace(ev.Check)
	ev.Command = strings.TrimSpace(ev.Command)
	ev.Result = strings.ToLower(strings.TrimSpace(ev.Result))
	ev.Detail = strings.TrimSpace(ev.Detail)
	ev.RequirementIDs = normalizedRequirementIDs(ev.RequirementIDs)
	return ev
}

func trimList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if v := strings.TrimSpace(s); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizePaths(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		v := normalizePath(s)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeCommands(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, cmd := range in {
		if v := strings.Join(strings.Fields(cmd), " "); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// writePlanLocked writes the canonical JSON, history-free, and refreshes the
// rendered Markdown view. Callers hold storeMu and have validated the plan.
func writePlanLocked(root string, p *Plan) error {
	Normalize(p)
	if err := Validate(p); err != nil {
		return err
	}
	p.Digest = p.DefinitionDigest()
	if err := os.MkdirAll(planRoot(root), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicWrite(planPath(root), append(data, '\n')); err != nil {
		return err
	}
	return atomicWrite(markdownPath(root), []byte(RenderMarkdown(p)))
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".plan-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func archiveLocked(root string, p *Plan) error {
	if p == nil {
		return nil
	}
	if err := os.MkdirAll(historyDir(root), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(historyPath(root, p.ID, p.Version), append(data, '\n'))
}

// History returns the archived version numbers of the current plan, ascending.
func History(root string) ([]int, error) {
	plan, err := Load(root)
	if err != nil || plan == nil {
		return nil, err
	}
	entries, err := os.ReadDir(historyDir(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix := plan.ID + "-v"
	var versions []int
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		num := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json")
		if v, err := strconv.Atoi(num); err == nil {
			versions = append(versions, v)
		}
	}
	sort.Ints(versions)
	return versions, nil
}

// LoadVersion reads one archived plan version.
func LoadVersion(root string, version int) (*Plan, error) {
	plan, err := Load(root)
	if err != nil || plan == nil {
		if err == nil {
			err = fmt.Errorf("no plan to read history for")
		}
		return nil, err
	}
	data, err := readBounded(historyPath(root, plan.ID, version), MaxPlanBytes)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Create registers a new draft plan. If a plan already exists it is rejected
// unless replace is true, in which case the old plan is archived.
func Create(root string, input Plan, replace bool) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current != nil && !replace {
		return nil, fmt.Errorf("a plan already exists (version %d, status %s); edit it with update while draft/reviewed or change scope with replan", current.Version, current.Status)
	}
	now := time.Now()
	plan := input
	Normalize(&plan)
	if plan.ID == "" {
		plan.ID = newID("plan", now)
	}
	if !planIDPattern.MatchString(plan.ID) {
		return nil, fmt.Errorf("plan id %q must match %s", plan.ID, planIDPattern)
	}
	plan.Version = 1
	plan.Status = StatusDraft
	plan.Approvals, plan.Reviews, plan.ContractProof, plan.Revisions = nil, nil, nil, nil
	plan.FinishNote = ""
	plan.Revision = 0
	plan.CreatedAt = now.Unix()
	plan.UpdatedAt = now.Unix()
	for i := range plan.Items {
		plan.Items[i].Status = ItemPending
		plan.Items[i].Evidence = nil
		plan.Items[i].Notes = ""
		plan.Items[i].BlockedBy = ""
	}
	for i := range plan.Triggers {
		plan.Triggers[i].Status = TriggerArmed
		plan.Triggers[i].FiredAt = 0
		plan.Triggers[i].Note = ""
	}
	if current != nil {
		if err := archiveLocked(root, current); err != nil {
			return nil, err
		}
	}
	if err := writePlanLocked(root, &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

// Update replaces a draft or reviewed plan. Progress on items whose
// definition is unchanged is preserved. Changing the definition sends the
// plan back to draft and requires a fresh review and approval.
func Update(root string, input Plan) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan; call create first")
	}
	if current.Status != StatusDraft && current.Status != StatusReviewed {
		return nil, fmt.Errorf("plan version %d is %s; use replan to change an approved or active plan", current.Version, current.Status)
	}
	next := input
	Normalize(&next)
	next.ID = current.ID
	next.Version = current.Version
	next.CreatedAt = current.CreatedAt
	next.Revision = current.Revision
	next.Approvals = current.Approvals
	next.Reviews = current.Reviews
	next.Revisions = current.Revisions
	next.Digest = next.DefinitionDigest()
	mergeItemProgress(current, &next)
	next.Status = current.Status
	if next.DefinitionDigest() != current.Digest {
		next.Status = StatusDraft
	}
	if err := writePlanLocked(root, &next); err != nil {
		return nil, err
	}
	return &next, nil
}

func mergeItemProgress(old *Plan, next *Plan) {
	if old == nil {
		return
	}
	oldByID := map[string]Item{}
	for _, it := range old.Items {
		oldByID[it.ID] = it
	}
	for i := range next.Items {
		it := &next.Items[i]
		prev, ok := oldByID[it.ID]
		if !ok {
			it.Status = ItemPending
			it.Evidence, it.Notes, it.BlockedBy = nil, "", ""
			continue
		}
		if ItemDefinitionDigest(prev) == ItemDefinitionDigest(*it) {
			it.Status = prev.Status
			it.Evidence = slices.Clone(prev.Evidence)
			it.Notes = prev.Notes
			it.BlockedBy = prev.BlockedBy
			continue
		}
		// The definition changed: earlier proof no longer proves this item.
		it.Status = ItemPending
		it.Evidence, it.Notes, it.BlockedBy = nil, "", ""
	}
}

func loadLocked(root string) (*Plan, error) { return Load(root) }

// RecordReview stores an independent review verdict bound to the current
// definition digest. A passing review moves a draft to reviewed; a failing
// review returns a reviewed plan to draft.
func RecordReview(root, digest, verdict string, findings []string, reviewer string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan to review")
	}
	if digest != "" && digest != current.Digest {
		return nil, fmt.Errorf("review names digest %s but the current definition digest is %s; reload the plan and review the current version", ShortDigest(digest), ShortDigest(current.Digest))
	}
	verdict = strings.ToLower(strings.TrimSpace(verdict))
	if verdict != VerdictPass && verdict != VerdictFail {
		return nil, fmt.Errorf("review verdict must be %q or %q", VerdictPass, VerdictFail)
	}
	var clean []string
	for _, f := range findings {
		if v := strings.TrimSpace(f); v != "" {
			clean = append(clean, v)
		}
	}
	if len(clean) > 30 {
		clean = clean[:30]
	}
	if verdict == VerdictFail && len(clean) == 0 {
		return nil, fmt.Errorf("a failing review must include at least one concrete finding")
	}
	if current.Status == StatusDone || current.Status == StatusAbandoned {
		return nil, fmt.Errorf("plan version %d is %s and cannot be reviewed", current.Version, current.Status)
	}
	current.Reviews = append(current.Reviews, Review{Digest: current.Digest, Verdict: verdict, Findings: clean, Reviewer: reviewer, At: time.Now().Unix()})
	if verdict == VerdictPass && current.Status == StatusDraft {
		current.Status = StatusReviewed
	}
	if verdict == VerdictFail && current.Status == StatusReviewed {
		current.Status = StatusDraft
	}
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// Approve binds an approval to the current definition digest. Approval
// requires a clean lint and, unless mode is turbo, a passing independent
// review of the exact same digest.
func Approve(root, digest, by, mode, note string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan to approve")
	}
	if digest != "" && digest != current.Digest {
		return nil, fmt.Errorf("approval names digest %s but the current definition digest is %s; reload the plan and approve the current version", ShortDigest(digest), ShortDigest(current.Digest))
	}
	if mode == "" {
		mode = ApprovalAlways
	}
	switch mode {
	case ApprovalAlways, ApprovalAuto, ApprovalTurbo:
	default:
		return nil, fmt.Errorf("unknown approval mode %q", mode)
	}
	errs, _ := SplitProblems(Lint(current))
	if len(errs) > 0 {
		return nil, fmt.Errorf("the plan has %d lint error(s) and cannot be approved:\n%s", len(errs), FormatProblems(errs))
	}
	switch current.Status {
	case StatusApproved, StatusActive:
		if _, ok := current.Approved(current.Digest); ok {
			return current, nil
		}
		return nil, fmt.Errorf("plan version %d is already %s", current.Version, current.Status)
	case StatusDone, StatusAbandoned:
		return nil, fmt.Errorf("plan version %d is %s and cannot be approved", current.Version, current.Status)
	}
	if mode != ApprovalTurbo {
		review, ok := current.LatestReview(current.Digest)
		if !ok || review.Verdict != VerdictPass {
			return nil, fmt.Errorf("plan version %d needs a passing independent review of digest %s before approval; call review first", current.Version, ShortDigest(current.Digest))
		}
	}
	if strings.TrimSpace(by) == "" {
		by = "auto"
	}
	current.Approvals = append(current.Approvals, Approval{Digest: current.Digest, By: by, Mode: mode, Note: strings.TrimSpace(note), At: time.Now().Unix()})
	current.Status = StatusApproved
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// StartItem moves a pending item to in_progress after checking approval,
// lint, firing triggers, dependencies and ownership conflicts.
func StartItem(root, id string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	if current.Status != StatusApproved && current.Status != StatusActive {
		return nil, fmt.Errorf("plan version %d is %s; approve it before starting work", current.Version, current.Status)
	}
	errs, _ := SplitProblems(Lint(current))
	if len(errs) > 0 {
		return nil, fmt.Errorf("the plan has %d lint error(s); fix them before starting work:\n%s", len(errs), FormatProblems(errs))
	}
	if firing := FiringTriggers(current); len(firing) > 0 {
		return nil, fmt.Errorf("re-plan required before starting work: trigger %s is firing (%s)", firing[0].Trigger.ID, firing[0].Reason)
	}
	it, idx, err := current.Item(id)
	if err != nil {
		return nil, err
	}
	if it.Status != ItemPending {
		return nil, fmt.Errorf("item %s is %s, not pending", id, it.Status)
	}
	status := map[string]ItemStatus{}
	for _, other := range current.Items {
		status[other.ID] = other.Status
	}
	var unmet []string
	for _, dep := range it.DependsOn {
		if status[dep] != ItemDone && status[dep] != ItemSkipped {
			unmet = append(unmet, dep)
		}
	}
	if len(unmet) > 0 {
		return nil, fmt.Errorf("item %s has unmet dependencies: %s", id, strings.Join(unmet, ", "))
	}
	for _, other := range current.Items {
		if other.ID == id || other.Status != ItemInProgress {
			continue
		}
		for _, a := range it.OwnedPaths {
			for _, b := range other.OwnedPaths {
				if pathsOverlap(a, b) {
					return nil, fmt.Errorf("item %s owns %s which overlaps in-progress item %s (%s); finish it first or split ownership", id, a, other.ID, b)
				}
			}
		}
	}
	current.Items[idx].Status = ItemInProgress
	current.Status = StatusActive
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// CompleteItem records passing evidence and marks an in-progress item done.
func CompleteItem(root, id string, evidence []Evidence, note string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	it, idx, err := current.Item(id)
	if err != nil {
		return nil, err
	}
	if it.Status != ItemInProgress {
		return nil, fmt.Errorf("item %s is %s; start it before completing it", id, it.Status)
	}
	now := time.Now().Unix()
	reqIDs := normalizedRequirementIDs(it.RequirementIDs)
	allowed := make(map[string]bool, len(current.Requirements))
	for _, req := range current.Requirements {
		allowed[req.ID] = true
	}
	if len(reqIDs) > 0 {
		itemAllowed := make(map[string]bool, len(reqIDs))
		for _, id := range reqIDs {
			itemAllowed[id] = true
		}
		allowed = itemAllowed
	}
	recorded, err := prepareEvidenceFor(evidence, now, reqIDs, allowed)
	if err != nil {
		return nil, err
	}
	if err := checkItemEvidence(it, recorded); err != nil {
		return nil, err
	}
	current.Items[idx].Evidence = append(current.Items[idx].Evidence, recorded...)
	current.Items[idx].Status = ItemDone
	if v := strings.TrimSpace(note); v != "" {
		current.Items[idx].Notes = v
	}
	current.Items[idx].BlockedBy = ""
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

func prepareEvidence(in []Evidence, now int64) ([]Evidence, error) {
	return prepareEvidenceFor(in, now, nil, nil)
}

// prepareEvidenceFor validates evidence and binds omitted requirement IDs to
// defaultIDs. When allowed is non-nil, every requirement ID must belong to
// it so an item cannot claim evidence for an unrelated requirement.
func prepareEvidenceFor(in []Evidence, now int64, defaultIDs []string, allowed map[string]bool) ([]Evidence, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("evidence is required; record what was actually observed")
	}
	if len(in) > 64 {
		return nil, fmt.Errorf("at most 64 evidence entries per record")
	}
	out := make([]Evidence, 0, len(in))
	for i, raw := range in {
		if strings.TrimSpace(raw.Result) == "" {
			return nil, fmt.Errorf("evidence[%d]: result is required (pass, fail or info); record what was actually observed", i)
		}
		raw.RequirementIDs = normalizedRequirementIDs(raw.RequirementIDs)
		if len(raw.RequirementIDs) == 0 && len(defaultIDs) > 0 {
			raw.RequirementIDs = slices.Clone(defaultIDs)
		}
		if allowed != nil {
			for _, id := range raw.RequirementIDs {
				if !allowed[id] {
					return nil, fmt.Errorf("evidence[%d]: requirement %q is unknown or not mapped to this item", i, id)
				}
			}
		}
		ev := NormalizeEvidence(raw, now)
		if err := validateEvidence(ev); err != nil {
			return nil, fmt.Errorf("evidence[%d]: %w", i, err)
		}
		if ev.Kind == "" {
			return nil, fmt.Errorf("evidence[%d]: kind is required (command, test, debug, inspection or user)", i)
		}
		if ev.Kind == EvidenceCommand || ev.Kind == EvidenceTest || ev.Kind == EvidenceDebug {
			if strings.TrimSpace(ev.Command) == "" {
				return nil, fmt.Errorf("evidence[%d]: %s evidence requires the exact command that was run", i, ev.Kind)
			}
			if ev.Result != ResultPass && ev.Result != ResultFail && ev.Result != ResultInfo {
				return nil, fmt.Errorf("evidence[%d]: result must be pass, fail or info", i)
			}
		}
		if ev.Result == ResultFail {
			return nil, fmt.Errorf("evidence[%d] reports a failed result; fix the problem or replan instead of completing", i)
		}
		if strings.TrimSpace(ev.Detail) == "" && ev.Kind == EvidenceInspection {
			return nil, fmt.Errorf("evidence[%d]: inspection evidence requires what was observed in detail", i)
		}
		out = append(out, ev)
	}
	return out, nil
}

func checkItemEvidence(it Item, evidence []Evidence) error {
	var missing []string
	for _, cmd := range it.Verify {
		if !hasCommandEvidence(evidence, cmd) {
			missing = append(missing, "command `"+cmd+"`")
		}
	}
	for _, criterion := range it.Inspect {
		if !hasInspectionEvidence(evidence, criterion) {
			missing = append(missing, "inspection of `"+criterion+"`")
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("item %s is not proven yet; missing passing evidence for: %s", it.ID, strings.Join(missing, "; "))
	}
	if len(it.Verify) == 0 && len(it.Inspect) == 0 && len(evidence) == 0 {
		return fmt.Errorf("item %s has no verification and no evidence", it.ID)
	}
	return nil
}

func hasCommandEvidence(evidence []Evidence, required string) bool {
	for _, ev := range evidence {
		if ev.Result != ResultPass {
			continue
		}
		switch ev.Kind {
		case EvidenceCommand, EvidenceTest, EvidenceDebug:
			if workplan.Satisfies(ev.Command, required) {
				return true
			}
		}
	}
	return false
}

func hasInspectionEvidence(evidence []Evidence, criterion string) bool {
	want := normalizedWhitespace(criterion)
	for _, ev := range evidence {
		if ev.Result != ResultPass {
			continue
		}
		if ev.Kind != EvidenceInspection && ev.Kind != EvidenceUser {
			continue
		}
		if normalizedWhitespace(ev.Check) == want || strings.Contains(normalizedWhitespace(ev.Detail), want) {
			return true
		}
	}
	return false
}

// BlockItem marks an item blocked with a reason. It can be unblocked only
// through a replan (or by finishing the blocking problem and replanning).
func BlockItem(root, id, reason string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("blocked requires a reason")
	}
	_, idx, err := current.Item(id)
	if err != nil {
		return nil, err
	}
	switch current.Items[idx].Status {
	case ItemDone, ItemSkipped:
		return nil, fmt.Errorf("item %s is %s and cannot be blocked", id, current.Items[idx].Status)
	}
	current.Items[idx].Status = ItemBlocked
	current.Items[idx].BlockedBy = reason
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// SkipItem deliberately drops an item with a reason. Requirements still
// need at least one completed item at finish time.
func SkipItem(root, id, reason string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("skipping item %s requires a reason", id)
	}
	_, idx, err := current.Item(id)
	if err != nil {
		return nil, err
	}
	if current.Items[idx].Status == ItemDone {
		return nil, fmt.Errorf("item %s is already done; reopen or replan instead of skipping it", id)
	}
	current.Items[idx].Status = ItemSkipped
	current.Items[idx].Notes = reason
	current.Items[idx].BlockedBy = ""
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// SetAssumption records whether an assumption was confirmed or refuted.
func SetAssumption(root, id, status, evidence string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status != AssumeOpen && status != AssumeConfirmed && status != AssumeRefuted {
		return nil, fmt.Errorf("assumption status must be open, confirmed or refuted")
	}
	evidence = strings.TrimSpace(evidence)
	if status != AssumeOpen && evidence == "" {
		return nil, fmt.Errorf("recording an assumption as %s requires the observed evidence", status)
	}
	found := false
	for i := range current.Assumptions {
		if current.Assumptions[i].ID == id {
			current.Assumptions[i].Status = status
			current.Assumptions[i].Evidence = evidence
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("unknown assumption ID %q", id)
	}
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// DismissTrigger marks an armed trigger dismissed with a reason.
func DismissTrigger(root, triggerID, note string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return nil, fmt.Errorf("dismissing a trigger requires a reason")
	}
	found := false
	for i := range current.Triggers {
		if current.Triggers[i].ID != triggerID {
			continue
		}
		if current.Triggers[i].Status != TriggerArmed {
			return nil, fmt.Errorf("trigger %s is %s, not armed", triggerID, current.Triggers[i].Status)
		}
		current.Triggers[i].Status = TriggerDismissed
		current.Triggers[i].Note = note
		current.Triggers[i].FiredAt = time.Now().Unix()
		found = true
		break
	}
	if !found {
		return nil, fmt.Errorf("unknown trigger ID %q", triggerID)
	}
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// Replan archives the current plan and saves a revised version as a new
// draft. Progress on items whose definition is unchanged survives; changed
// items restart as pending. The previous approval never carries over.
func Replan(root string, input Plan, reason, triggerID string) (*Plan, *Diff, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, nil, err
	}
	if current == nil {
		return nil, nil, fmt.Errorf("there is no plan to replan")
	}
	if current.Status == StatusDone || current.Status == StatusAbandoned {
		return nil, nil, fmt.Errorf("plan version %d is %s; create a new plan instead", current.Version, current.Status)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, nil, fmt.Errorf("replan requires the reason the plan changed")
	}
	now := time.Now()
	next := input
	Normalize(&next)
	next.ID = current.ID
	next.Version = current.Version + 1
	next.Status = StatusDraft
	next.CreatedAt = current.CreatedAt
	next.UpdatedAt = now.Unix()
	next.Revision = current.Revision
	next.Approvals, next.Reviews, next.ContractProof = nil, nil, nil
	next.FinishNote = ""
	next.Revisions = append(slices.Clone(current.Revisions), RevisionNote{Version: next.Version, Reason: reason, TriggerID: strings.TrimSpace(triggerID), At: now.Unix()})
	mergeItemProgress(current, &next)
	mergeAssumptionProgress(current, &next)
	mergeTriggerOutcomes(current, &next)
	if triggerID = strings.TrimSpace(triggerID); triggerID != "" {
		matched := false
		for i := range next.Triggers {
			if next.Triggers[i].ID == triggerID {
				next.Triggers[i].Status = TriggerFired
				next.Triggers[i].FiredAt = now.Unix()
				next.Triggers[i].Note = reason
				matched = true
			}
		}
		if !matched {
			return nil, nil, fmt.Errorf("trigger %q is not present in the revised plan; keep it or omit trigger_id", triggerID)
		}
	}
	if err := Validate(&next); err != nil {
		return nil, nil, err
	}
	next.Digest = next.DefinitionDigest()
	diff := ComputeDiff(current, &next)
	if err := archiveLocked(root, current); err != nil {
		return nil, nil, err
	}
	if err := writePlanLocked(root, &next); err != nil {
		return nil, nil, err
	}
	return &next, diff, nil
}

func mergeAssumptionProgress(old *Plan, next *Plan) {
	oldByID := map[string]Assumption{}
	for _, a := range old.Assumptions {
		oldByID[a.ID] = a
	}
	for i := range next.Assumptions {
		a := &next.Assumptions[i]
		prev, ok := oldByID[a.ID]
		if !ok {
			continue
		}
		if prev.Text == a.Text && prev.ValidateBy == a.ValidateBy && a.Status == AssumeOpen && prev.Status != AssumeOpen {
			a.Status, a.Evidence = prev.Status, prev.Evidence
		}
	}
}

func mergeTriggerOutcomes(old *Plan, next *Plan) {
	oldByID := map[string]Trigger{}
	for _, t := range old.Triggers {
		oldByID[t.ID] = t
	}
	for i := range next.Triggers {
		t := &next.Triggers[i]
		prev, ok := oldByID[t.ID]
		if !ok {
			continue
		}
		if prev.Status == TriggerFired || prev.Status == TriggerDismissed {
			if t.Status == TriggerArmed || t.Status == "" {
				t.Status, t.FiredAt, t.Note = prev.Status, prev.FiredAt, prev.Note
			}
		}
	}
}

// Finish closes an active plan after every required check is proven.
func Finish(root string, evidence []Evidence, note string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	if current.Status != StatusActive {
		return nil, fmt.Errorf("plan version %d is %s; only an active plan can finish", current.Version, current.Status)
	}
	errs, _ := SplitProblems(Lint(current))
	if len(errs) > 0 {
		return nil, fmt.Errorf("the plan has %d lint error(s); fix them before finishing:\n%s", len(errs), FormatProblems(errs))
	}
	if firing := FiringTriggers(current); len(firing) > 0 {
		return nil, fmt.Errorf("re-plan required before finishing: trigger %s is firing (%s)", firing[0].Trigger.ID, firing[0].Reason)
	}
	var unresolved []string
	for _, t := range ArmedQualitativeTriggers(current) {
		unresolved = append(unresolved, fmt.Sprintf("%s (%s)", t.ID, t.Kind))
	}
	if len(unresolved) > 0 {
		return nil, fmt.Errorf("armed trigger(s) must be resolved before finishing: %s; replan if the condition occurred or dismiss_trigger with a reason", strings.Join(unresolved, ", "))
	}
	var open []string
	for _, it := range current.Items {
		if it.Status != ItemDone && it.Status != ItemSkipped {
			open = append(open, it.ID+"("+string(it.Status)+")")
		}
	}
	if len(open) > 0 {
		return nil, fmt.Errorf("plan cannot finish with open items: %s", strings.Join(open, ", "))
	}
	var uncovered []string
	for _, cov := range Coverage(current) {
		if !cov.Satisfied {
			uncovered = append(uncovered, cov.Requirement.ID)
		}
	}
	if len(uncovered) > 0 {
		return nil, fmt.Errorf("requirements have no completed item: %s", strings.Join(uncovered, ", "))
	}
	now := time.Now().Unix()
	knownReqIDs := make(map[string]bool, len(current.Requirements))
	for _, req := range current.Requirements {
		knownReqIDs[req.ID] = true
	}
	recorded, err := prepareEvidenceFor(evidence, now, nil, knownReqIDs)
	if err != nil && (len(current.Verify) > 0 || len(evidence) > 0) {
		return nil, fmt.Errorf("contract evidence is required for the plan verify commands: %w", err)
	}
	for _, cmd := range current.Verify {
		if !hasCommandEvidence(recorded, cmd) {
			return nil, fmt.Errorf("missing passing contract evidence for `%s`", cmd)
		}
	}
	current.ContractProof = append(current.ContractProof, recorded...)
	current.Status = StatusDone
	current.FinishNote = strings.TrimSpace(note)
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}

// Abandon closes a plan without completing it.
func Abandon(root, reason string) (*Plan, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	current, err := loadLocked(root)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("there is no plan")
	}
	if current.Status == StatusDone || current.Status == StatusAbandoned {
		return nil, fmt.Errorf("plan version %d is already %s", current.Version, current.Status)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("abandon requires a reason")
	}
	current.Status = StatusAbandoned
	current.FinishNote = reason
	if err := writePlanLocked(root, current); err != nil {
		return nil, err
	}
	return current, nil
}
