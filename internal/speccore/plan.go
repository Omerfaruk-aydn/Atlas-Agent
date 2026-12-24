package speccore

import (
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
)

// itemIDFor maps a specification requirement to the plan item that carries it.
func itemIDFor(requirementID string) string { return "I-" + requirementID }

// SeedPlan builds a draft plan skeleton from a specification. Requirement IDs
// are preserved so Trace can follow requirements through the plan into
// completed items. The agent still owns design details (ownership, ordering,
// rollback, budgets); SeedPlan only guarantees the specification's obligations
// are carried over without loss.
func SeedPlan(s *Spec) plancore.Plan {
	plan := plancore.Plan{Status: plancore.StatusDraft}
	if s == nil {
		return plan
	}
	plan.Goal = s.Goal
	plan.NonGoals = append([]string(nil), s.NonGoals...)
	plan.Constraints = append([]string(nil), s.Constraints...)
	plan.Verify = append([]string(nil), s.Verify...)

	reqIDs := map[string]bool{}
	for _, r := range s.Requirements {
		reqIDs[r.ID] = true
	}
	for _, r := range s.Requirements {
		items := []string{itemIDFor(r.ID)}
		plan.Requirements = append(plan.Requirements, plancore.Requirement{
			ID: r.ID, Text: r.Text, ItemIDs: items,
		})
		for _, criterion := range r.Acceptance {
			if len(plan.Success) < plancore.MaxListLen {
				plan.Success = append(plan.Success, fmt.Sprintf("%s: %s", r.ID, criterion))
			}
		}
	}
	if len(plan.Success) == 0 {
		plan.Success = append(plan.Success, s.Goal)
	}
	plan.Milestones = []plancore.Milestone{{
		ID:    "M1",
		Title: "Implement " + s.Title,
		ExitCriteria: []string{
			"Every requirement item is done with passing evidence",
			"Contract verification commands pass",
		},
	}}
	for _, r := range s.Requirements {
		acceptance := append([]string(nil), r.Acceptance...)
		if len(acceptance) == 0 {
			acceptance = []string{r.Text}
		}
		title := r.Title
		if strings.TrimSpace(title) == "" {
			title = clipText(r.Text, 120)
		}
		var deps []string
		for _, dep := range r.DependsOn {
			if reqIDs[dep] {
				deps = append(deps, itemIDFor(dep))
			}
		}
		why := r.ID + ": " + clipText(r.Text, 160)
		plan.Items = append(plan.Items, plancore.Item{
			ID:             itemIDFor(r.ID),
			Title:          title,
			Why:            why,
			RequirementIDs: []string{r.ID},
			Milestone:      "M1",
			DependsOn:      deps,
			OwnedPaths:     append([]string(nil), r.Paths...),
			Acceptance:     acceptance,
			Verify:         append([]string(nil), r.Verify...),
			Inspect:        append([]string(nil), r.Inspect...),
			Status:         plancore.ItemPending,
		})
	}
	for _, d := range s.Decisions {
		if d.Status == DecisionSuperseded || d.Status == DecisionDeprecated {
			continue
		}
		plan.Decisions = append(plan.Decisions, plancore.Decision{
			ID:           d.ID,
			Title:        d.Title,
			Choice:       d.Choice,
			Rationale:    d.Rationale,
			Alternatives: append([]string(nil), d.Alternatives...),
		})
	}
	return plan
}

// TraceRow is one specification requirement followed through the active plan.
type TraceRow struct {
	RequirementID string   `json:"requirement_id"`
	Title         string   `json:"title,omitempty"`
	Priority      Priority `json:"priority"`
	Planned       bool     `json:"planned"`
	Items         []string `json:"items,omitempty"`
	DoneItems     []string `json:"done_items,omitempty"`
	Covered       bool     `json:"covered"`
	Satisfied     bool     `json:"satisfied"`
}

// TraceResult is the requirement traceability matrix between a specification
// and the active plan.
type TraceResult struct {
	SpecID       string       `json:"spec_id"`
	SpecVersion  int          `json:"spec_version"`
	SpecStatus   Status       `json:"spec_status"`
	SpecVerified bool         `json:"spec_verified"`
	PlanID       string       `json:"plan_id,omitempty"`
	PlanVersion  int          `json:"plan_version,omitempty"`
	PlanStatus   string       `json:"plan_status,omitempty"`
	PlanDigest   string       `json:"plan_digest,omitempty"`
	Rows         []TraceRow   `json:"rows"`
	Spine        []SpineRow   `json:"spine,omitempty"`
	Drift        *DriftReport `json:"drift,omitempty"`
	Covered      int          `json:"covered"`
	Satisfied    int          `json:"satisfied"`
	Requirements int          `json:"requirements"`
	Gaps         []string     `json:"gaps,omitempty"`
}

// Trace follows every specification requirement into the active plan's
// requirements and items. Plan requirements must reuse the specification
// requirement IDs; SeedPlan does this by construction.
func Trace(s *Spec, plan *plancore.Plan) TraceResult {
	res := TraceResult{}
	if s == nil {
		return res
	}
	res.SpecID, res.SpecVersion, res.SpecStatus = s.ID, s.Version, s.Status
	_, res.SpecVerified = s.LatestVerification(s.Digest)
	res.Requirements = len(s.Requirements)
	if plan == nil {
		for _, r := range s.Requirements {
			res.Rows = append(res.Rows, TraceRow{RequirementID: r.ID, Title: r.Title, Priority: r.Priority})
			res.Gaps = append(res.Gaps, fmt.Sprintf("requirement %s is not planned: no active plan exists", r.ID))
		}
		if !res.SpecVerified {
			res.Gaps = append(res.Gaps, "specification is not verified")
		}
		return res
	}
	res.PlanID, res.PlanVersion, res.PlanStatus, res.PlanDigest = plan.ID, plan.Version, string(plan.Status), plan.Digest
	reqByID := map[string]plancore.Requirement{}
	for _, r := range plan.Requirements {
		if _, ok := reqByID[r.ID]; !ok {
			reqByID[r.ID] = r
		}
	}
	itemByID := map[string]plancore.Item{}
	for _, it := range plan.Items {
		itemByID[it.ID] = it
	}
	for _, r := range s.Requirements {
		row := TraceRow{RequirementID: r.ID, Title: r.Title, Priority: r.Priority}
		pReq, planned := reqByID[r.ID]
		row.Planned = planned
		if planned {
			for _, id := range pReq.ItemIDs {
				it, ok := itemByID[id]
				if !ok {
					continue
				}
				row.Items = append(row.Items, id)
				if it.Status == plancore.ItemDone {
					row.DoneItems = append(row.DoneItems, id)
				}
			}
			row.Covered = len(row.Items) > 0
			row.Satisfied = row.Covered && len(row.DoneItems) == len(row.Items)
			if !row.Covered {
				res.Gaps = append(res.Gaps, fmt.Sprintf("requirement %s maps to no plan items", r.ID))
			} else if !row.Satisfied {
				open := make([]string, 0, len(row.Items)-len(row.DoneItems))
				for _, id := range row.Items {
					if itemByID[id].Status != plancore.ItemDone {
						open = append(open, id)
					}
				}
				res.Gaps = append(res.Gaps, fmt.Sprintf("requirement %s has open plan items: %s", r.ID, strings.Join(open, ", ")))
			}
		} else {
			res.Gaps = append(res.Gaps, fmt.Sprintf("requirement %s is missing from plan %s", r.ID, plan.ID))
		}
		if row.Covered {
			res.Covered++
		}
		if row.Satisfied {
			res.Satisfied++
		}
		res.Rows = append(res.Rows, row)
	}
	if !res.SpecVerified {
		res.Gaps = append(res.Gaps, "specification has no verification for the current definition")
	}
	if plan.Status != plancore.StatusDone {
		res.Gaps = append(res.Gaps, fmt.Sprintf("plan %s is %s, not done", plan.ID, plan.Status))
	}
	return res
}
