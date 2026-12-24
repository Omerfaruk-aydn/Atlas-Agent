package agent

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
)

// changedFilesFor returns the project-relative files the current request
// changed, read from the evaluator ledger without leaving the session's
// project root.
func (a *sessionAgent) changedFilesFor(sessionID, root string) []string {
	if a.evaluatorLedgers == nil {
		return nil
	}
	ledger, ok := a.evaluatorLedgers.Get(sessionID)
	if !ok {
		return nil
	}
	ledger.mu.Lock()
	files := slices.Clone(ledger.files)
	ledger.mu.Unlock()
	var out []string
	for _, raw := range files {
		clean := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
		if clean == "" {
			continue
		}
		if filepath.IsAbs(clean) && root != "" {
			if rel, err := filepath.Rel(root, filepath.FromSlash(clean)); err == nil && !strings.HasPrefix(rel, "..") {
				clean = filepath.ToSlash(rel)
			}
		}
		clean = strings.TrimPrefix(clean, "./")
		if clean == "" || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, ".atlas/") {
			continue
		}
		out = append(out, clean)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// spineRequirementData builds the requirement traceability matrix for the
// completion decision: living spec requirements linked to plan items, observed
// evidence and test commands, changed files, and the independent reviewer's
// verdict for each requirement. The returned gaps block completion.
func (a *sessionAgent) spineRequirementData(root string, changed []string, evaluation evaluatorDecision) ([]engineering.RequirementTrace, []string) {
	var rows []engineering.RequirementTrace
	var gaps []string
	indexByID := map[string]int{}
	addRow := func(row engineering.RequirementTrace) {
		if idx, ok := indexByID[row.RequirementID]; ok {
			existing := &rows[idx]
			existing.Items = mergeRequirementStrings(existing.Items, row.Items)
			existing.Evidence = mergeRequirementStrings(existing.Evidence, row.Evidence)
			existing.Tests = mergeRequirementStrings(existing.Tests, row.Tests)
			existing.FilesChanged = mergeRequirementStrings(existing.FilesChanged, row.FilesChanged)
			existing.Gaps = mergeRequirementStrings(existing.Gaps, row.Gaps)
			if existing.SpecID == "" {
				existing.SpecID = row.SpecID
			}
			if existing.Title == "" {
				existing.Title = row.Title
			}
			if existing.Status == "" || existing.Status == "planned" {
				existing.Status = row.Status
			}
			if row.Source != "" && !strings.Contains(existing.Source, row.Source) {
				existing.Source = strings.Trim(existing.Source+"+"+row.Source, "+")
			}
			return
		}
		indexByID[row.RequirementID] = len(rows)
		rows = append(rows, row)
	}

	reports, err := speccore.SpineReports(root, changed)
	if err != nil {
		gaps = append(gaps, "living specifications could not be read for requirement traceability: "+err.Error())
	}
	for _, report := range reports {
		for _, row := range report.Rows {
			evidence := make([]string, 0, len(row.Evidence))
			for _, ev := range row.Evidence {
				evidence = append(evidence, requirementEvidenceLabel(ev))
			}
			addRow(engineering.RequirementTrace{
				SpecID: row.SpecID, RequirementID: row.RequirementID, Title: row.Title,
				Source: row.Source, Status: row.Status, Items: slices.Clone(row.Items),
				Evidence: evidence, Tests: slices.Clone(row.Tests), FilesChanged: slices.Clone(row.ChangedFiles),
				Verdict: row.Verdict, Gaps: slices.Clone(row.Gaps),
			})
		}
	}
	if gaps = append(gaps, speccore.DriftGapLines(root, changed)...); len(gaps) > 0 {
		gaps = uniqueRequirementStrings(gaps)
	}

	plan, planErr := plancore.Load(root)
	if planErr != nil {
		gaps = append(gaps, "plan could not be read for requirement traceability: "+planErr.Error())
	}
	if plan != nil && plan.Status != plancore.StatusAbandoned {
		items := make(map[string]plancore.Item, len(plan.Items))
		for _, it := range plan.Items {
			items[it.ID] = it
		}
		for _, req := range plan.Requirements {
			row := engineering.RequirementTrace{
				RequirementID: req.ID, Source: "plan", Status: "planned",
			}
			var owned []string
			allDone, anyProgress := true, false
			for _, itemID := range req.ItemIDs {
				row.Items = append(row.Items, itemID)
				it, ok := items[itemID]
				if !ok {
					allDone = false
					continue
				}
				owned = mergeRequirementStrings(owned, it.OwnedPaths)
				if it.Status == plancore.ItemDone {
					row.Status = "completed"
					anyProgress = true
					for _, ev := range it.Evidence {
						if ev.Result != plancore.ResultPass {
							continue
						}
						row.Evidence = mergeRequirementStrings(row.Evidence, []string{plancoreEvidenceLabel(itemID, ev)})
						if ev.Command != "" {
							row.Tests = mergeRequirementStrings(row.Tests, []string{ev.Command})
						}
					}
				} else if it.Status == plancore.ItemInProgress || it.Status == plancore.ItemBlocked {
					anyProgress = true
					allDone = false
				} else if it.Status != plancore.ItemSkipped {
					allDone = false
				}
			}
			if allDone && len(row.Items) > 0 {
				row.Status = "completed"
			} else if anyProgress {
				row.Status = "in_progress"
			}
			for _, file := range changed {
				for _, raw := range owned {
					linked := strings.Trim(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "/")
					if linked == "" {
						continue
					}
					if file == linked || strings.HasPrefix(file, linked+"/") {
						row.FilesChanged = mergeRequirementStrings(row.FilesChanged, []string{file})
						break
					}
				}
			}
			addRow(row)
		}
	}

	// Overlay the independent reviewer's per-requirement verdicts.
	for _, verdict := range evaluation.Requirements {
		id := strings.TrimSpace(verdict.RequirementID)
		if id == "" {
			continue
		}
		idx, ok := indexByID[id]
		if !ok {
			addRow(engineering.RequirementTrace{RequirementID: id, Source: "review", Status: "reviewed"})
			idx = indexByID[id]
		}
		rows[idx].Verdict = verdict.Status
		rows[idx].Note = verdict.Note
		if verdict.Status != "met" && verdict.Status != "" {
			gap := fmt.Sprintf("independent review marked requirement %s %s", id, verdict.Status)
			if strings.TrimSpace(verdict.Note) != "" {
				gap += ": " + verdict.Note
			}
			rows[idx].Gaps = mergeRequirementStrings(rows[idx].Gaps, []string{gap})
		}
	}
	for i := range rows {
		for _, gap := range rows[i].Gaps {
			if rows[i].Verdict != "" && rows[i].Verdict != "met" {
				gaps = append(gaps, "requirement "+rows[i].RequirementID+": "+gap)
				break
			}
		}
	}
	for i := range rows {
		if rows[i].Verdict == "missing" || rows[i].Verdict == "partial" {
			gaps = append(gaps, fmt.Sprintf("requirement %s is %s per independent review", rows[i].RequirementID, rows[i].Verdict))
		}
	}
	return rows, uniqueRequirementStrings(gaps)
}

func requirementEvidenceLabel(ev speccore.EvidenceRef) string {
	if ev.ID != "" {
		return ev.ID
	}
	if ev.Command != "" {
		return ev.Command
	}
	return ev.Check
}

func plancoreEvidenceLabel(itemID string, ev plancore.Evidence) string {
	if ev.ID != "" {
		return ev.ID
	}
	if ev.Command != "" {
		return ev.Command
	}
	if ev.Check != "" {
		return itemID + ":" + ev.Check
	}
	return itemID + ":" + ev.Kind
}

func mergeRequirementStrings(base, extra []string) []string {
	seen := make(map[string]bool, len(base)+len(extra))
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

func uniqueRequirementStrings(in []string) []string {
	return mergeRequirementStrings(nil, in)
}
