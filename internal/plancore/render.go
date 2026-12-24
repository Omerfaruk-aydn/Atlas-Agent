package plancore

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// StatusSummary is the compact machine view of a plan used by tools and CLI.
type StatusSummary struct {
	ID           string                `json:"id"`
	Version      int                   `json:"version"`
	Status       Status                `json:"status"`
	Digest       string                `json:"digest"`
	Goal         string                `json:"goal"`
	Progress     Progress              `json:"progress"`
	Next         []string              `json:"next,omitempty"`
	InProgress   []string              `json:"in_progress,omitempty"`
	Blocked      []string              `json:"blocked,omitempty"`
	Firing       []FiringTrigger       `json:"firing_triggers,omitempty"`
	LintErrors   int                   `json:"lint_errors"`
	LintWarnings int                   `json:"lint_warnings"`
	Review       *Review               `json:"review,omitempty"`
	Approved     *Approval             `json:"approved,omitempty"`
	Triggers     []Trigger             `json:"triggers,omitempty"`
	Coverage     []RequirementCoverage `json:"coverage,omitempty"`
	CriticalPath []string              `json:"critical_path,omitempty"`
	ApplyHint    string                `json:"apply_hint,omitempty"`
}

// Summary builds the compact status view of a plan.
func Summary(p *Plan) StatusSummary {
	if p == nil {
		return StatusSummary{}
	}
	s := StatusSummary{
		ID: p.ID, Version: p.Version, Status: p.Status, Digest: p.Digest, Goal: p.Goal,
		Progress: ProgressOf(p), Blocked: []string{}, Triggers: p.Triggers,
		Coverage: Coverage(p), CriticalPath: Analyze(p).CriticalPath,
	}
	errs, warns := SplitProblems(Lint(p))
	s.LintErrors, s.LintWarnings = len(errs), len(warns)
	for _, it := range p.Items {
		switch it.Status {
		case ItemInProgress:
			s.InProgress = append(s.InProgress, it.ID)
		case ItemBlocked:
			s.Blocked = append(s.Blocked, it.ID)
		}
	}
	for _, wave := range NextWaves(p, 1) {
		if len(wave) > 0 {
			s.Next = append(s.Next, wave[0])
		}
	}
	s.Firing = FiringTriggers(p)
	if review, ok := p.LatestReview(p.Digest); ok {
		s.Review = &review
	}
	if approval, ok := p.Approved(p.Digest); ok {
		s.Approved = &approval
	}
	switch p.Status {
	case StatusDraft:
		s.ApplyHint = "next: review, then approve"
	case StatusReviewed:
		s.ApplyHint = "next: approve"
	case StatusApproved, StatusActive:
		s.ApplyHint = "next: start and complete ready items with evidence, then finish"
	}
	return s
}

// RenderMarkdown renders the complete human-readable plan document.
func RenderMarkdown(p *Plan) string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Plan %s v%d — %s\n\n", p.ID, p.Version, p.Status)
	if p.Digest != "" {
		fmt.Fprintf(&b, "Definition digest: `%s`\n\n", p.Digest)
	}
	fmt.Fprintf(&b, "## Goal\n\n%s\n\n", p.Goal)
	if len(p.Success) > 0 {
		b.WriteString("## Success criteria\n\n")
		for _, s := range p.Success {
			fmt.Fprintf(&b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	if len(p.NonGoals) > 0 {
		b.WriteString("## Non-goals\n\n")
		for _, s := range p.NonGoals {
			fmt.Fprintf(&b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	if len(p.Constraints) > 0 {
		b.WriteString("## Constraints\n\n")
		for _, s := range p.Constraints {
			fmt.Fprintf(&b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	pr := ProgressOf(p)
	fmt.Fprintf(&b, "## Progress\n\n%d/%d items done, %d in progress, %d blocked, %d pending, %d skipped; %d/%d requirements satisfied.\n\n",
		pr.Done, pr.Total, pr.InProgress, pr.Blocked, pr.Pending, pr.Skipped, pr.RequirementsDone, pr.RequirementsTotal)

	if len(p.Assumptions) > 0 {
		b.WriteString("## Assumptions\n\n")
		for _, a := range p.Assumptions {
			fmt.Fprintf(&b, "- **%s** (%s, %s): %s — validate by: %s", a.ID, a.Status, a.Confidence, a.Text, a.ValidateBy)
			if a.Evidence != "" {
				fmt.Fprintf(&b, " — evidence: %s", a.Evidence)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(p.Risks) > 0 {
		b.WriteString("## Risks\n\n")
		for _, r := range p.Risks {
			fmt.Fprintf(&b, "- **%s** (%s/%s): %s — mitigation: %s — trigger: %s\n", r.ID, r.Likelihood, r.Impact, r.Text, r.Mitigation, r.Trigger)
		}
		b.WriteString("\n")
	}
	if len(p.Decisions) > 0 {
		b.WriteString("## Decisions\n\n")
		for _, d := range p.Decisions {
			fmt.Fprintf(&b, "- **%s — %s**: %s. Rationale: %s", d.ID, d.Title, d.Choice, d.Rationale)
			if len(d.Alternatives) > 0 {
				fmt.Fprintf(&b, " Alternatives: %s.", strings.Join(d.Alternatives, "; "))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	b.WriteString("## Requirements\n\n")
	for _, req := range p.Requirements {
		state := "open"
		if cov, ok := coverageFor(p, req.ID); ok && cov.Satisfied {
			state = "satisfied"
		} else if cov, ok := coverageFor(p, req.ID); ok && cov.Covered {
			state = "mapped"
		}
		fmt.Fprintf(&b, "- **%s** [%s]: %s — items: %s\n", req.ID, state, req.Text, strings.Join(req.ItemIDs, ", "))
	}
	b.WriteString("\n## Milestones and items\n\n")
	for _, m := range p.Milestones {
		fmt.Fprintf(&b, "### %s — %s\n\n", m.ID, m.Title)
		for _, c := range m.ExitCriteria {
			fmt.Fprintf(&b, "- Exit: %s\n", c)
		}
		for _, it := range p.Items {
			if it.Milestone != m.ID {
				continue
			}
			writeItemMarkdown(&b, it)
		}
		b.WriteString("\n")
	}
	var orphan []Item
	for _, it := range p.Items {
		if _, ok := p.Milestone(it.Milestone); !ok {
			orphan = append(orphan, it)
		}
	}
	if len(orphan) > 0 {
		b.WriteString("### Items without a valid milestone\n\n")
		for _, it := range orphan {
			writeItemMarkdown(&b, it)
		}
		b.WriteString("\n")
	}

	if len(p.Triggers) > 0 {
		b.WriteString("## Re-plan triggers\n\n")
		for _, t := range p.Triggers {
			fmt.Fprintf(&b, "- **%s** [%s, %s]: %s", t.ID, t.Kind, t.Status, t.Condition)
			if t.Action != "" {
				fmt.Fprintf(&b, " — response: %s", t.Action)
			}
			if t.Note != "" {
				fmt.Fprintf(&b, " — note: %s", t.Note)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(p.Verify) > 0 {
		b.WriteString("## Contract checks\n\n")
		for _, cmd := range p.Verify {
			fmt.Fprintf(&b, "- `%s`\n", cmd)
		}
		b.WriteString("\n")
	}
	if p.Budget != (Budget{}) {
		b.WriteString("## Budget\n\n")
		if p.Budget.MaxItems > 0 {
			fmt.Fprintf(&b, "- Max items: %d\n", p.Budget.MaxItems)
		}
		if p.Budget.MaxFiles > 0 {
			fmt.Fprintf(&b, "- Max owned paths: %d\n", p.Budget.MaxFiles)
		}
		if p.Budget.MaxAgents > 0 {
			fmt.Fprintf(&b, "- Max parallel agents: %d\n", p.Budget.MaxAgents)
		}
		if p.Budget.MaxMinutes > 0 {
			fmt.Fprintf(&b, "- Time budget: %d minutes\n", p.Budget.MaxMinutes)
		}
		b.WriteString("\n")
	}
	if len(p.Reviews) > 0 || len(p.Approvals) > 0 {
		b.WriteString("## Review and approval\n\n")
		for _, r := range p.Reviews {
			fmt.Fprintf(&b, "- Review `%s` %s by %s", ShortDigest(r.Digest), r.Verdict, r.Reviewer)
			if len(r.Findings) > 0 {
				fmt.Fprintf(&b, ": %s", strings.Join(r.Findings, "; "))
			}
			b.WriteString("\n")
		}
		for _, a := range p.Approvals {
			fmt.Fprintf(&b, "- Approved `%s` by %s (%s)", ShortDigest(a.Digest), a.By, a.Mode)
			if a.Note != "" {
				fmt.Fprintf(&b, ": %s", a.Note)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(p.Revisions) > 0 {
		b.WriteString("## Revisions\n\n")
		for _, r := range p.Revisions {
			fmt.Fprintf(&b, "- v%d: %s", r.Version, r.Reason)
			if r.TriggerID != "" {
				fmt.Fprintf(&b, " (trigger %s)", r.TriggerID)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if p.Status == StatusDone {
		b.WriteString("## Outcome\n\n")
		if p.FinishNote != "" {
			b.WriteString(p.FinishNote + "\n\n")
		}
		for _, ev := range p.ContractProof {
			fmt.Fprintf(&b, "- %s `%s` %s (%s)\n", ev.ID, ev.Command, ev.Result, ev.Detail)
		}
	}
	return b.String()
}

func coverageFor(p *Plan, reqID string) (RequirementCoverage, bool) {
	for _, cov := range Coverage(p) {
		if cov.Requirement.ID == reqID {
			return cov, true
		}
	}
	return RequirementCoverage{}, false
}

func writeItemMarkdown(b *strings.Builder, it Item) {
	box := " "
	if it.Status == ItemDone {
		box = "x"
	}
	status := string(it.Status)
	if status == "" {
		status = string(ItemPending)
	}
	fmt.Fprintf(b, "- [%s] **%s** %s — %s", box, it.ID, it.Title, status)
	if it.OwnerRole != "" {
		fmt.Fprintf(b, "; owner: %s", it.OwnerRole)
	}
	if len(it.DependsOn) > 0 {
		fmt.Fprintf(b, "; depends on: %s", strings.Join(it.DependsOn, ", "))
	}
	if len(it.OwnedPaths) > 0 {
		fmt.Fprintf(b, "; owns: %s", strings.Join(it.OwnedPaths, ", "))
	}
	if it.Risk != "" {
		fmt.Fprintf(b, "; risk: %s", it.Risk)
	}
	if it.Estimate != "" {
		fmt.Fprintf(b, "; size: %s", it.Estimate)
	}
	if it.Destructive {
		fmt.Fprintf(b, "; destructive (rollback: %s)", it.Rollback)
	}
	b.WriteString("\n")
	for _, a := range it.Acceptance {
		fmt.Fprintf(b, "  - Accept: %s\n", a)
	}
	for _, cmd := range it.Verify {
		fmt.Fprintf(b, "  - Verify: `%s`\n", cmd)
	}
	for _, ins := range it.Inspect {
		fmt.Fprintf(b, "  - Inspect: %s\n", ins)
	}
	if it.BlockedBy != "" {
		fmt.Fprintf(b, "  - Blocked by: %s\n", it.BlockedBy)
	}
	if it.Notes != "" {
		fmt.Fprintf(b, "  - Notes: %s\n", it.Notes)
	}
	for _, ev := range it.Evidence {
		fmt.Fprintf(b, "  - Evidence %s [%s %s]: %s %s\n", ev.ID, ev.Kind, ev.Result, ev.Command, ev.Detail)
	}
}

// PromptBlock is the plan status shown at the start of every request. It is
// empty when there is no plan or the plan is closed.
func PromptBlock(root string) string {
	plan, err := Load(root)
	if err != nil {
		return "\n\n<plan status=\"unreadable\">\n" + clip(err.Error(), MaxShortText) +
			"\nFix .atlas/plan/plan.json so the plan can be checked.\n</plan>"
	}
	if plan == nil || plan.Status == StatusDone || plan.Status == StatusAbandoned {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n\n<plan path=\"%s/%s\" id=\"%s\" version=\"%d\" status=\"%s\" digest=\"%s\">\n",
		Dir, PlanFile, plan.ID, plan.Version, plan.Status, ShortDigest(plan.Digest))
	fmt.Fprintf(&b, "Goal: %s\n", clip(plan.Goal, 400))
	pr := ProgressOf(plan)
	fmt.Fprintf(&b, "Progress: %d/%d done, %d in progress, %d blocked, %d pending, %d skipped; requirements %d/%d satisfied.\n",
		pr.Done, pr.Total, pr.InProgress, pr.Blocked, pr.Pending, pr.Skipped, pr.RequirementsDone, pr.RequirementsTotal)
	if open := openItemIDs(plan); len(open) > 0 {
		b.WriteString("Open items: " + strings.Join(open, ", ") + "\n")
	}
	if ready := ReadyItems(plan); len(ready) > 0 {
		b.WriteString("Ready now: ")
		limit := min(len(ready), 5)
		for i := 0; i < limit; i++ {
			if i > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "%s %s", ready[i].ID, clip(ready[i].Title, 80))
		}
		if len(ready) > limit {
			fmt.Fprintf(&b, "; +%d more", len(ready)-limit)
		}
		b.WriteString("\n")
	}
	if firing := FiringTriggers(plan); len(firing) > 0 {
		fmt.Fprintf(&b, "FIRING TRIGGER %s: %s - replan before continuing.\n", firing[0].Trigger.ID, clip(firing[0].Reason, 200))
	}
	if (plan.Status == StatusApproved || plan.Status == StatusActive) && len(plan.Triggers) > 0 {
		if watch := ArmedQualitativeTriggers(plan); len(watch) > 0 {
			b.WriteString("Armed watch triggers to evaluate as you work (replan if the condition occurred; dismiss_trigger with a reason if it no longer applies; every one must be resolved before finish):\n")
			limit := min(len(watch), 5)
			for i := 0; i < limit; i++ {
				t := watch[i]
				fmt.Fprintf(&b, "- %s (%s): %s\n", t.ID, t.Kind, clip(t.Condition, 160))
			}
			if len(watch) > limit {
				fmt.Fprintf(&b, "- +%d more\n", len(watch)-limit)
			}
		}
	}
	errs, warns := SplitProblems(Lint(plan))
	if len(errs) > 0 {
		fmt.Fprintf(&b, "Lint: %d error(s), %d warning(s); approval and completion are blocked until errors are fixed.\n", len(errs), len(warns))
	} else if len(warns) > 0 {
		fmt.Fprintf(&b, "Lint: 0 errors, %d warning(s).\n", len(warns))
	}
	switch plan.Status {
	case StatusDraft:
		b.WriteString("State: draft — call plan lint, then plan review, address findings, and call plan approve.\n")
	case StatusReviewed:
		b.WriteString("State: reviewed — call plan approve.\n")
	case StatusApproved, StatusActive:
		if approval, ok := plan.Approved(plan.Digest); ok {
			fmt.Fprintf(&b, "Approved by %s (%s).\n", approval.By, approval.Mode)
		}
		b.WriteString("Continue with plan next/start, record passing evidence with plan complete, and call plan finish only when every item and contract check is proven. Do not stop while the approved plan is incomplete.\n")
	}
	b.WriteString("</plan>")
	return b.String()
}

// GapLines reports why an open plan withholds completion. It is empty when
// there is no plan, the plan is closed, or nothing is outstanding.
func GapLines(root string) []string {
	plan, err := Load(root)
	if err != nil {
		return []string{"plan file could not be read: " + err.Error()}
	}
	if plan == nil || plan.Status == StatusDone || plan.Status == StatusAbandoned {
		return nil
	}
	pr := ProgressOf(plan)
	var gaps []string
	switch plan.Status {
	case StatusDraft, StatusReviewed:
		gaps = append(gaps, fmt.Sprintf("plan v%d (%s) has %d open item(s) but is not approved; review and approve it or abandon it with the plan tool", plan.Version, plan.Status, pr.Open))
	case StatusApproved, StatusActive:
		if pr.Open > 0 {
			open := openItemIDs(plan)
			if len(open) > 8 {
				open = append(open[:8], fmt.Sprintf("+%d more", len(open)-8))
			}
			gaps = append(gaps, fmt.Sprintf("plan v%d has %d open item(s): %s; continue via plan next/start and prove each with evidence via plan complete, then call plan finish", plan.Version, pr.Open, strings.Join(open, ", ")))
		} else {
			gaps = append(gaps, fmt.Sprintf("plan v%d has all items closed but is not finished; call plan finish with contract evidence", plan.Version))
		}
		watch := ArmedQualitativeTriggers(plan)
		for i, t := range watch {
			if i == 4 {
				gaps = append(gaps, fmt.Sprintf("plan has %d more armed watch triggers to resolve before finish", len(watch)-4))
				break
			}
			gaps = append(gaps, fmt.Sprintf("plan trigger %s (%s) is armed and unresolved: %s; replan if the condition occurred or dismiss_trigger with a reason before finish", t.ID, t.Kind, clip(t.Condition, 160)))
		}
	}
	for _, f := range FiringTriggers(plan) {
		gaps = append(gaps, fmt.Sprintf("plan trigger %s is firing: %s", f.Trigger.ID, f.Reason))
	}
	errs, _ := SplitProblems(Lint(plan))
	if len(errs) > 0 {
		gaps = append(gaps, fmt.Sprintf("plan v%d has %d lint error(s); fix them before claiming completion", plan.Version, len(errs)))
	}
	return gaps
}

// openItemIDs lists open item IDs in plan order.
func openItemIDs(p *Plan) []string {
	if p == nil {
		return nil
	}
	var out []string
	for _, it := range p.Items {
		if it.Status != ItemDone && it.Status != ItemSkipped {
			out = append(out, it.ID)
		}
	}
	return out
}

func clip(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= max {
		return s
	}
	if max <= 1 {
		return s[:max]
	}
	cut := max - 1
	for cut > 0 && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

// Diff summarizes definition changes between two plan versions.
type Diff struct {
	FromVersion   int      `json:"from_version"`
	ToVersion     int      `json:"to_version"`
	DigestChanged bool     `json:"digest_changed"`
	GoalChanged   bool     `json:"goal_changed"`
	AddedItems    []string `json:"added_items,omitempty"`
	RemovedItems  []string `json:"removed_items,omitempty"`
	ChangedItems  []string `json:"changed_items,omitempty"`
	AddedReqs     []string `json:"added_requirements,omitempty"`
	RemovedReqs   []string `json:"removed_requirements,omitempty"`
	ChangedReqs   []string `json:"changed_requirements,omitempty"`
	AddedMiles    []string `json:"added_milestones,omitempty"`
	RemovedMiles  []string `json:"removed_milestones,omitempty"`
	ChangedMiles  []string `json:"changed_milestones,omitempty"`
	AddedRisks    []string `json:"added_risks,omitempty"`
	RemovedRisks  []string `json:"removed_risks,omitempty"`
	ChangedRisks  []string `json:"changed_risks,omitempty"`
	AddedAssumes  []string `json:"added_assumptions,omitempty"`
	RemovedAssum  []string `json:"removed_assumptions,omitempty"`
	ChangedAssum  []string `json:"changed_assumptions,omitempty"`
	AddedDecs     []string `json:"added_decisions,omitempty"`
	RemovedDecs   []string `json:"removed_decisions,omitempty"`
	ChangedDecs   []string `json:"changed_decisions,omitempty"`
	VerifyChanged bool     `json:"verify_changed"`
	TriggersDiff  bool     `json:"triggers_changed"`
	BudgetChanged bool     `json:"budget_changed"`
}

func jsonOf(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func diffByKey(oldItems, newItems []string, oldJSON, newJSON map[string]string) (added, removed, changed []string) {
	oldSet := map[string]bool{}
	for _, id := range oldItems {
		oldSet[id] = true
	}
	newSet := map[string]bool{}
	for _, id := range newItems {
		newSet[id] = true
		if !oldSet[id] {
			added = append(added, id)
		} else if oldJSON[id] != newJSON[id] {
			changed = append(changed, id)
		}
	}
	for _, id := range oldItems {
		if !newSet[id] {
			removed = append(removed, id)
		}
	}
	return added, removed, changed
}

// ComputeDiff compares the definitions of two plan versions.
func ComputeDiff(oldPlan, newPlan *Plan) *Diff {
	d := &Diff{}
	if oldPlan != nil {
		d.FromVersion = oldPlan.Version
	}
	if newPlan != nil {
		d.ToVersion = newPlan.Version
	}
	if oldPlan == nil || newPlan == nil {
		return d
	}
	d.DigestChanged = oldPlan.DefinitionDigest() != newPlan.DefinitionDigest()
	d.GoalChanged = oldPlan.Goal != newPlan.Goal

	oldItems, newItems := map[string]Item{}, map[string]Item{}
	var oldItemIDs, newItemIDs []string
	for _, it := range oldPlan.Items {
		if _, ok := oldItems[it.ID]; !ok {
			oldItems[it.ID] = it
			oldItemIDs = append(oldItemIDs, it.ID)
		}
	}
	for _, it := range newPlan.Items {
		if _, ok := newItems[it.ID]; !ok {
			newItems[it.ID] = it
			newItemIDs = append(newItemIDs, it.ID)
		}
	}
	oldItemJSON, newItemJSON := map[string]string{}, map[string]string{}
	for id, it := range oldItems {
		oldItemJSON[id] = ItemDefinitionDigest(it)
	}
	for id, it := range newItems {
		newItemJSON[id] = ItemDefinitionDigest(it)
	}
	d.AddedItems, d.RemovedItems, d.ChangedItems = diffByKey(oldItemIDs, newItemIDs, oldItemJSON, newItemJSON)

	reqIDs, reqJSON := keyedJSON(oldPlan.Requirements, newPlan.Requirements)
	d.AddedReqs, d.RemovedReqs, d.ChangedReqs = diffByKey(reqIDs[0], reqIDs[1], reqJSON[0], reqJSON[1])
	mileIDs, mileJSON := keyedJSON(oldPlan.Milestones, newPlan.Milestones)
	d.AddedMiles, d.RemovedMiles, d.ChangedMiles = diffByKey(mileIDs[0], mileIDs[1], mileJSON[0], mileJSON[1])
	riskIDs, riskJSON := keyedJSON(oldPlan.Risks, newPlan.Risks)
	d.AddedRisks, d.RemovedRisks, d.ChangedRisks = diffByKey(riskIDs[0], riskIDs[1], riskJSON[0], riskJSON[1])
	assumeIDs, assumeJSON := keyedJSON(oldPlan.Assumptions, newPlan.Assumptions)
	d.AddedAssumes, d.RemovedAssum, d.ChangedAssum = diffByKey(assumeIDs[0], assumeIDs[1], assumeJSON[0], assumeJSON[1])
	decIDs, decJSON := keyedJSON(oldPlan.Decisions, newPlan.Decisions)
	d.AddedDecs, d.RemovedDecs, d.ChangedDecs = diffByKey(decIDs[0], decIDs[1], decJSON[0], decJSON[1])

	d.VerifyChanged = jsonOf(oldPlan.Verify) != jsonOf(newPlan.Verify)
	d.TriggersDiff = jsonOf(triggerDefs(oldPlan)) != jsonOf(triggerDefs(newPlan))
	d.BudgetChanged = oldPlan.Budget != newPlan.Budget
	return d
}

func triggerDefs(p *Plan) []triggerDef {
	var out []triggerDef
	for _, t := range p.Triggers {
		out = append(out, triggerDef{ID: t.ID, Kind: t.Kind, Condition: t.Condition, Action: t.Action})
	}
	return out
}

// keyedJSON returns the ordered IDs and per-ID JSON of two lists.
func keyedJSON(a any, b any) ([2][]string, [2]map[string]string) {
	ids := [2][]string{}
	rows := [2]map[string]string{{}, {}}
	for i, v := range []any{a, b} {
		data, _ := json.Marshal(v)
		var list []json.RawMessage
		if json.Unmarshal(data, &list) != nil {
			continue
		}
		for _, row := range list {
			var cell struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(row, &cell) == nil && cell.ID != "" {
				ids[i] = append(ids[i], cell.ID)
				rows[i][cell.ID] = string(row)
			}
		}
	}
	return ids, rows
}

// Render renders the diff as readable lines.
func (d *Diff) Render() string {
	if d == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "v%d -> v%d (digest changed: %t)\n", d.FromVersion, d.ToVersion, d.DigestChanged)
	if d.GoalChanged {
		b.WriteString("- goal changed\n")
	}
	row := func(label string, add, remove, change []string) {
		if len(add)+len(remove)+len(change) == 0 {
			return
		}
		fmt.Fprintf(&b, "- %s:", label)
		if len(add) > 0 {
			fmt.Fprintf(&b, " +%s", strings.Join(add, ", +"))
		}
		if len(remove) > 0 {
			fmt.Fprintf(&b, " -%s", strings.Join(remove, ", -"))
		}
		if len(change) > 0 {
			fmt.Fprintf(&b, " ~%s", strings.Join(change, ", ~"))
		}
		b.WriteByte('\n')
	}
	row("items", d.AddedItems, d.RemovedItems, d.ChangedItems)
	row("requirements", d.AddedReqs, d.RemovedReqs, d.ChangedReqs)
	row("milestones", d.AddedMiles, d.RemovedMiles, d.ChangedMiles)
	row("risks", d.AddedRisks, d.RemovedRisks, d.ChangedRisks)
	row("assumptions", d.AddedAssumes, d.RemovedAssum, d.ChangedAssum)
	row("decisions", d.AddedDecs, d.RemovedDecs, d.ChangedDecs)
	if d.VerifyChanged {
		b.WriteString("- contract verify commands changed\n")
	}
	if d.TriggersDiff {
		b.WriteString("- replan triggers changed\n")
	}
	if d.BudgetChanged {
		b.WriteString("- budget changed\n")
	}
	return b.String()
}

// PlanPath returns the canonical plan path for messages.
func PlanPath(root string) string {
	return filepath.ToSlash(filepath.Join(Dir, PlanFile))
}
