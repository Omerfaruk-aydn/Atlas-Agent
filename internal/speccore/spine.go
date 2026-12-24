package speccore

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
)

// EvidenceRef binds one piece of proof to the requirement it proves. Source
// is either "item:<item id>" from the active plan or "spec_verification" from
// the latest recorded verification of the specification.
type EvidenceRef struct {
	ID      string `json:"id,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Check   string `json:"check,omitempty"`
	Command string `json:"command,omitempty"`
	Result  string `json:"result,omitempty"`
	Source  string `json:"source"`
	ItemID  string `json:"item_id,omitempty"`
}

// SpineRow is one requirement followed end to end: living spec definition,
// active plan item, observed evidence and test command, changed files and
// the verification verdict.
type SpineRow struct {
	SpecID        string        `json:"spec_id,omitempty"`
	RequirementID string        `json:"requirement_id"`
	Title         string        `json:"title,omitempty"`
	Text          string        `json:"text,omitempty"`
	Priority      Priority      `json:"priority,omitempty"`
	Source        string        `json:"source"` // spec, plan or spec+plan
	Status        string        `json:"status"` // verified, planned, in_progress, unplanned, drifted, missing
	Planned       bool          `json:"planned"`
	Covered       bool          `json:"covered"`
	Satisfied     bool          `json:"satisfied"`
	Items         []string      `json:"items,omitempty"`
	DoneItems     []string      `json:"done_items,omitempty"`
	Evidence      []EvidenceRef `json:"evidence,omitempty"`
	Tests         []string      `json:"tests,omitempty"`
	LinkedPaths   []string      `json:"linked_paths,omitempty"`
	ChangedFiles  []string      `json:"changed_files,omitempty"`
	Verdict       string        `json:"verdict,omitempty"`
	Gaps          []string      `json:"gaps,omitempty"`
}

// SpineReport is the requirement traceability and drift report of one living
// specification against the active plan and the current workspace.
type SpineReport struct {
	SpecID       string      `json:"spec_id"`
	SpecVersion  int         `json:"spec_version"`
	SpecStatus   Status      `json:"spec_status"`
	SpecDigest   string      `json:"spec_digest,omitempty"`
	PlanID       string      `json:"plan_id,omitempty"`
	PlanVersion  int         `json:"plan_version,omitempty"`
	PlanStatus   string      `json:"plan_status,omitempty"`
	Verified     bool        `json:"verified"`
	Rows         []SpineRow  `json:"rows"`
	Drift        DriftReport `json:"drift"`
	Gaps         []string    `json:"gaps,omitempty"`
	ChangedFiles []string    `json:"changed_files,omitempty"`
}

// Spine follows one specification's requirements through the active plan,
// recorded verification evidence, changed files and drift state.
func Spine(root string, s *Spec, plan *plancore.Plan, changedFiles []string) (SpineReport, error) {
	report := SpineReport{SpecID: s.ID, SpecVersion: s.Version, SpecStatus: s.Status, SpecDigest: s.Digest}
	drift, err := Drift(root, s)
	if err != nil {
		return report, err
	}
	report.Drift = drift
	report.ChangedFiles = normalizeChangedFiles(changedFiles)
	trace := Trace(s, plan)
	if plan != nil {
		report.PlanID, report.PlanVersion, report.PlanStatus = plan.ID, plan.Version, string(plan.Status)
	}
	verification, hasVerification := s.LatestVerification(s.Digest)
	report.Verified = hasVerification

	itemByID := map[string]plancore.Item{}
	if plan != nil {
		for _, it := range plan.Items {
			itemByID[it.ID] = it
		}
	}
	traceRows := map[string]TraceRow{}
	for _, row := range trace.Rows {
		traceRows[row.RequirementID] = row
	}
	for _, req := range s.Requirements {
		row := SpineRow{
			SpecID: s.ID, RequirementID: req.ID, Title: req.Title, Text: req.Text,
			Priority: req.Priority, Source: "spec", LinkedPaths: append([]string(nil), req.Paths...),
		}
		if trow, ok := traceRows[req.ID]; ok {
			row.Planned, row.Covered, row.Satisfied = trow.Planned, trow.Covered, trow.Satisfied
			row.Items, row.DoneItems = trow.Items, trow.DoneItems
		}
		for _, itemID := range row.Items {
			it, ok := itemByID[itemID]
			if !ok {
				continue
			}
			row.LinkedPaths = mergeStrings(row.LinkedPaths, it.OwnedPaths)
			if it.Status != plancore.ItemDone {
				continue
			}
			for _, ev := range it.Evidence {
				if len(ev.RequirementIDs) > 0 && !slices.Contains(ev.RequirementIDs, req.ID) {
					continue
				}
				if ev.Result != plancore.ResultPass {
					continue
				}
				row.Evidence = append(row.Evidence, EvidenceRef{
					ID: ev.ID, Kind: ev.Kind, Check: ev.Check, Command: ev.Command, Result: ev.Result,
					Source: "item:" + itemID, ItemID: itemID,
				})
				if ev.Command != "" {
					row.Tests = mergeStrings(row.Tests, []string{ev.Command})
				}
			}
		}
		if hasVerification {
			proven := false
			for _, ev := range verification.Evidence {
				if !evidenceProvesRequirement(&ev, req) {
					continue
				}
				proven = true
				row.Evidence = append(row.Evidence, EvidenceRef{
					ID: ev.ID, Kind: ev.Kind, Check: ev.Check, Command: ev.Command, Result: ev.Result, Source: "spec_verification",
				})
				if ev.Command != "" {
					row.Tests = mergeStrings(row.Tests, []string{ev.Command})
				}
			}
			if proven || len(req.Verify) == 0 && len(req.Inspect) == 0 && requirementProven(s, verification, req) {
				row.Verdict = "pass"
			}
		}
		row.ChangedFiles = matchingChangedFiles(row.LinkedPaths, report.ChangedFiles)
		if len(row.ChangedFiles) > 0 && row.Verdict != "pass" {
			row.Gaps = append(row.Gaps, fmt.Sprintf("changed %s under linked paths is not covered by a current verification", strings.Join(row.ChangedFiles, ", ")))
		}
		if hasVerification && row.Verdict != "pass" {
			row.Gaps = append(row.Gaps, fmt.Sprintf("verification for requirement %s is missing or does not cover its criteria", req.ID))
		}
		row.Gaps = append(row.Gaps, driftRowGaps(drift, req.ID, req.Paths)...)
		row.Status = spineRowStatus(s, row, drift)
		report.Rows = append(report.Rows, row)
	}
	report.Gaps = spineGaps(report)
	return report, nil
}

func evidenceProvesRequirement(ev *Evidence, req Requirement) bool {
	if ev.Result != ResultPass {
		return false
	}
	if len(ev.RequirementIDs) > 0 {
		return slices.Contains(ev.RequirementIDs, req.ID) && evidenceSatisfiesRequirement(ev, req)
	}
	return evidenceSatisfiesRequirement(ev, req)
}

func requirementProven(s *Spec, v Verification, req Requirement) bool {
	for _, cmd := range req.Verify {
		if !hasCommandEvidence(v.Evidence, cmd) {
			return false
		}
	}
	for _, criterion := range req.Inspect {
		if !hasInspectionEvidence(v.Evidence, criterion) {
			return false
		}
	}
	if len(req.Verify) == 0 && len(req.Inspect) == 0 {
		return hasInspectionEvidence(v.Evidence, req.Text)
	}
	return true
}

func driftRowGaps(drift DriftReport, requirementID string, paths []string) []string {
	var gaps []string
	for _, item := range drift.Items {
		switch {
		case item.RequirementID != "" && item.RequirementID == requirementID:
		case item.RequirementID == "" && item.Path != "" && pathInList(item.Path, paths):
		default:
			continue
		}
		switch item.Kind {
		case DriftChanged, DriftMissing, DriftAdded:
			gaps = append(gaps, fmt.Sprintf("%s: %s", item.Path, item.Detail))
		}
	}
	return gaps
}

func pathInList(path string, paths []string) bool {
	path = normalizePath(path)
	for _, p := range paths {
		p = normalizePath(p)
		if p == "" {
			continue
		}
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

func spineRowStatus(s *Spec, row SpineRow, drift DriftReport) string {
	drifted := drift.Stale && len(driftRowGaps(drift, row.RequirementID, row.LinkedPaths)) > 0
	switch {
	case drifted:
		return "drifted"
	case !row.Planned && s.Status != StatusVerified:
		return "unplanned"
	case row.Satisfied && row.Verdict == "pass":
		return "verified"
	case row.Covered:
		return "in_progress"
	case row.Planned:
		return "planned"
	default:
		return "missing"
	}
}

func spineGaps(report SpineReport) []string {
	var gaps []string
	for _, row := range report.Rows {
		if !row.Covered {
			gaps = append(gaps, fmt.Sprintf("requirement %s is not mapped to a plan item", row.RequirementID))
		} else if !row.Satisfied {
			gaps = append(gaps, fmt.Sprintf("requirement %s has open plan items", row.RequirementID))
		}
		for _, gap := range row.Gaps {
			gaps = append(gaps, fmt.Sprintf("requirement %s: %s", row.RequirementID, gap))
		}
	}
	if report.Drift.Unverified {
		gaps = append(gaps, fmt.Sprintf("specification %s v%d has no verification for digest %s", report.SpecID, report.SpecVersion, ShortDigest(report.SpecDigest)))
	}
	if report.Drift.Stale {
		for _, item := range report.Drift.Items {
			if item.Kind == DriftUnverified {
				continue
			}
			if item.RequirementID != "" {
				gaps = append(gaps, fmt.Sprintf("specification %s drifted at requirement %s: %s %s", report.SpecID, item.RequirementID, item.Path, item.Detail))
			} else {
				gaps = append(gaps, fmt.Sprintf("specification %s drifted: %s %s", report.SpecID, item.Path, item.Detail))
			}
		}
	}
	return mergeStrings(nil, gaps)
}

// SpineReports returns a spine report for every active (non-terminal)
// specification under root.
func SpineReports(root string, changedFiles []string) ([]SpineReport, error) {
	specs, err := List(root)
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return nil, nil
	}
	plan, err := plancore.Load(root)
	if err != nil {
		return nil, err
	}
	var reports []SpineReport
	for _, s := range specs {
		if s.Status.Terminal() {
			continue
		}
		report, err := Spine(root, s, plan, changedFiles)
		if err != nil {
			return nil, err
		}
		reports = append(reports, report)
	}
	return reports, nil
}

// DriftGapLines returns completion blockers for the living-spec spine:
// implementing specs must be planned and verified, verified specs must not
// have drifted from their linked files, and approved specs whose linked paths
// changed in this request must be implemented and verified (or revised).
func DriftGapLines(root string, changedFiles []string) []string {
	if root == "" {
		return nil
	}
	specs, err := List(root)
	if err != nil {
		return []string{"specifications could not be read: " + err.Error()}
	}
	if len(specs) == 0 {
		return nil
	}
	plan, err := plancore.Load(root)
	if err != nil {
		return []string{"plan could not be read for specification traceability: " + err.Error()}
	}
	changed := normalizeChangedFiles(changedFiles)
	var gaps []string
	for _, s := range specs {
		switch s.Status {
		case StatusDraft, StatusInReview, StatusSuperseded, StatusDeprecated:
			continue
		}
		touches := false
		for _, req := range s.Requirements {
			if len(matchingChangedFiles(req.Paths, changed)) > 0 {
				touches = true
				break
			}
		}
		switch s.Status {
		case StatusApproved:
			if !touches {
				continue
			}
			if _, ok := s.LatestVerification(s.Digest); ok {
				continue
			}
			ids := requirementIDsForPaths(s, changed)
			gaps = append(gaps, fmt.Sprintf("changes touch files linked to approved specification %s (requirements %s); call spec implement and verify, or revise the specification if scope changed", s.ID, strings.Join(ids, ", ")))
		case StatusImplementing:
			report, err := Spine(root, s, plan, changed)
			if err != nil {
				gaps = append(gaps, fmt.Sprintf("specification %s trace could not be read: %v", s.ID, err))
				continue
			}
			for _, gap := range report.Gaps {
				gaps = append(gaps, "specification "+s.ID+" is implementing: "+gap)
			}
		case StatusVerified:
			report, err := Spine(root, s, plan, changed)
			if err != nil {
				gaps = append(gaps, fmt.Sprintf("specification %s drift could not be read: %v", s.ID, err))
				continue
			}
			if report.Drift.Stale || report.Drift.Unverified {
				for _, gap := range spineGaps(report) {
					gaps = append(gaps, "specification "+s.ID+": "+gap)
				}
			}
		}
	}
	return uniqueStrings(gaps)
}

func requirementIDsForPaths(s *Spec, changed []string) []string {
	var ids []string
	for _, req := range s.Requirements {
		if len(matchingChangedFiles(req.Paths, changed)) > 0 {
			ids = append(ids, req.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

// RequirementRef is one requirement that the independent reviewer must
// answer for: its identity, text, acceptance criteria and linked paths.
type RequirementRef struct {
	ID         string   `json:"requirement_id"`
	SpecID     string   `json:"spec_id,omitempty"`
	Source     string   `json:"source"`
	Title      string   `json:"title,omitempty"`
	Text       string   `json:"text"`
	Acceptance []string `json:"acceptance,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Items      []string `json:"items,omitempty"`
	Status     string   `json:"status,omitempty"`
}

// RequirementRefs collects the requirements an independent review must
// verify: every requirement of a binding specification (implementing,
// verified, or approved and touched by this request) and every active plan
// requirement. The result is deduplicated by requirement ID preserving order.
func RequirementRefs(root string, changedFiles []string) ([]RequirementRef, error) {
	changed := normalizeChangedFiles(changedFiles)
	var refs []RequirementRef
	seen := map[string]bool{}
	add := func(ref RequirementRef) {
		if ref.ID == "" || seen[ref.ID] {
			return
		}
		seen[ref.ID] = true
		refs = append(refs, ref)
	}
	specs, err := List(root)
	if err != nil {
		return nil, err
	}
	for _, s := range specs {
		if s.Status.Terminal() || s.Status == StatusDraft || s.Status == StatusInReview {
			continue
		}
		touches := false
		for _, req := range s.Requirements {
			if len(matchingChangedFiles(req.Paths, changed)) > 0 {
				touches = true
				break
			}
		}
		if s.Status == StatusApproved && !touches {
			continue
		}
		for _, req := range s.Requirements {
			add(RequirementRef{
				ID: req.ID, SpecID: s.ID, Source: "spec", Title: req.Title, Text: req.Text,
				Acceptance: append([]string(nil), req.Acceptance...), Paths: append([]string(nil), req.Paths...),
				Status: string(s.Status),
			})
		}
	}
	plan, err := plancore.Load(root)
	if err != nil {
		return nil, err
	}
	if plan != nil && plan.Status != plancore.StatusDone && plan.Status != plancore.StatusAbandoned {
		itemsByID := map[string]plancore.Item{}
		for _, it := range plan.Items {
			itemsByID[it.ID] = it
		}
		for _, req := range plan.Requirements {
			ref := RequirementRef{ID: req.ID, Source: "plan", Text: req.Text, Items: append([]string(nil), req.ItemIDs...)}
			var paths, acceptance []string
			for _, itemID := range req.ItemIDs {
				it, ok := itemsByID[itemID]
				if !ok {
					continue
				}
				paths = mergeStrings(paths, it.OwnedPaths)
				acceptance = mergeStrings(acceptance, it.Acceptance)
			}
			ref.Paths = paths
			ref.Acceptance = acceptance
			if existing := refIndex(refs, req.ID); existing >= 0 {
				refs[existing].Source = "spec+plan"
				refs[existing].Items = mergeStrings(refs[existing].Items, ref.Items)
				refs[existing].Acceptance = mergeStrings(refs[existing].Acceptance, ref.Acceptance)
				refs[existing].Paths = mergeStrings(refs[existing].Paths, ref.Paths)
				continue
			}
			add(ref)
		}
	}
	return refs, nil
}

func refIndex(refs []RequirementRef, id string) int {
	for i := range refs {
		if refs[i].ID == id {
			return i
		}
	}
	return -1
}

func normalizeChangedFiles(changed []string) []string {
	var out []string
	for _, raw := range changed {
		clean := normalizePath(raw)
		if clean == "" || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, ".atlas/") {
			continue
		}
		out = mergeStrings(out, []string{clean})
	}
	sort.Strings(out)
	return out
}

func matchingChangedFiles(paths, changed []string) []string {
	var out []string
	for _, file := range changed {
		for _, raw := range paths {
			linked := normalizePath(raw)
			if linked == "" {
				continue
			}
			if file == linked || strings.HasPrefix(file, linked+"/") {
				out = mergeStrings(out, []string{file})
				break
			}
		}
	}
	return out
}

func mergeStrings(base, extra []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(base)+len(extra))
	for _, list := range [][]string{base, extra} {
		for _, raw := range list {
			value := strings.TrimSpace(raw)
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		value := strings.TrimSpace(raw)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
