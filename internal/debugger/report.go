package debugger

import (
	"fmt"
	"path/filepath"
	"strings"
)

// RenderReport renders an investigation as a markdown document: what was
// asked, each hypothesis with its verdict and evidence, the probes that were
// placed and the observation timeline.
func RenderReport(inv *Investigation) string {
	var b strings.Builder
	title := inv.Title
	if title == "" {
		title = inv.Goal
	}
	if title == "" {
		title = inv.Target
	}
	fmt.Fprintf(&b, "# Debug investigation: %s\n\n", oneLine(title))
	fmt.Fprintf(&b, "- ID: `%s`\n", inv.ID)
	fmt.Fprintf(&b, "- Status: %s\n", inv.Status)
	fmt.Fprintf(&b, "- Target: `%s` (%s)\n", oneLine(inv.Target), inv.Language)
	if inv.AttachedPID != 0 {
		fmt.Fprintf(&b, "- Attached to process: %d\n", inv.AttachedPID)
	}
	fmt.Fprintf(&b, "- Started: %s\n", inv.CreatedAt)
	if inv.EndedAt != "" {
		fmt.Fprintf(&b, "- Ended: %s\n", inv.EndedAt)
	}
	fmt.Fprintf(&b, "- Steps used: %d of %d, time budget %ds\n", inv.Steps, inv.Limits.MaxSteps, inv.Limits.MaxDurationSeconds)
	if inv.ExitCode != nil {
		fmt.Fprintf(&b, "- Program exit code: %d\n", *inv.ExitCode)
	}
	b.WriteString("\n")

	if inv.Goal != "" {
		fmt.Fprintf(&b, "## Goal\n\n%s\n\n", strings.TrimSpace(inv.Goal))
	}

	b.WriteString("## Verdict\n\n")
	if inv.Verdict != nil {
		fmt.Fprintf(&b, "**%s**\n\n%s\n\n", strings.ReplaceAll(inv.Verdict.Outcome, "_", " "), strings.TrimSpace(inv.Verdict.Conclusion))
		if len(inv.Verdict.Evidence) > 0 {
			fmt.Fprintf(&b, "Evidence: %s\n\n", strings.Join(inv.Verdict.Evidence, ", "))
		}
	} else {
		b.WriteString("No verdict recorded yet.\n\n")
	}

	if len(inv.PriorFixes) > 0 {
		b.WriteString("## Prior fixes for this error\n\n")
		for _, f := range inv.PriorFixes {
			fmt.Fprintf(&b, "- %s\n", oneLine(f))
		}
		b.WriteString("\n")
	}

	b.WriteString("## Hypotheses\n\n")
	if len(inv.Hypotheses) == 0 {
		b.WriteString("None recorded.\n\n")
	}
	for _, h := range inv.Hypotheses {
		fmt.Fprintf(&b, "### %s: %s [%s]\n\n", h.ID, oneLine(h.Statement), h.Status)
		if h.Summary != "" {
			fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(h.Summary))
		}
		if len(h.Evidence) > 0 {
			fmt.Fprintf(&b, "Evidence: %s\n\n", strings.Join(h.Evidence, ", "))
		}
		var probes []string
		for _, p := range inv.Probes {
			if p.HypothesisID == h.ID {
				probes = append(probes, p.ID)
			}
		}
		if len(probes) > 0 {
			fmt.Fprintf(&b, "Probes: %s\n\n", strings.Join(probes, ", "))
		}
	}

	b.WriteString("## Probes\n\n")
	if len(inv.Probes) == 0 {
		b.WriteString("None placed.\n\n")
	} else {
		b.WriteString("| ID | Kind | Location | Hypothesis | Hits | Details |\n|---|---|---|---|---|---|\n")
		for _, p := range inv.Probes {
			var details []string
			if p.Condition != "" {
				details = append(details, "if `"+p.Condition+"`")
			}
			if p.HitCondition != "" {
				details = append(details, "hit "+p.HitCondition)
			}
			if p.LogMessage != "" {
				details = append(details, "log `"+tableCell(p.LogMessage)+"`")
			}
			if len(p.Expressions) > 0 {
				details = append(details, "eval `"+tableCell(strings.Join(p.Expressions, "`, `"))+"`")
			}
			if p.Removed {
				details = append(details, "removed")
			}
			if !p.Verified && p.Message != "" {
				details = append(details, "not verified: "+tableCell(p.Message))
			}
			fmt.Fprintf(&b, "| %s | %s | %s:%d | %s | %d | %s |\n", p.ID, p.Kind, tableCell(displayPath(inv.Dir, p.File)), p.Line, p.HypothesisID, p.Hits, strings.Join(details, "; "))
		}
		b.WriteString("\n")
	}

	b.WriteString("## Observations\n\n")
	if len(inv.Observations) == 0 {
		b.WriteString("None recorded.\n\n")
	}
	for _, o := range inv.Observations {
		fmt.Fprintf(&b, "### %s (%s)\n\n", o.ID, o.Kind)
		if o.File != "" {
			fmt.Fprintf(&b, "At `%s:%d`", displayPath(inv.Dir, o.File), o.Line)
			if o.Func != "" {
				fmt.Fprintf(&b, " in `%s`", o.Func)
			}
			b.WriteString(".")
		}
		if o.Reason != "" {
			fmt.Fprintf(&b, " Reason: %s.", o.Reason)
		}
		if o.ProbeID != "" {
			fmt.Fprintf(&b, " Probe %s.", o.ProbeID)
		}
		if len(o.HypothesisIDs) > 0 {
			fmt.Fprintf(&b, " Tests %s.", strings.Join(o.HypothesisIDs, ", "))
		}
		b.WriteString("\n\n")
		if o.Note != "" {
			fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(o.Note))
		}
		if len(o.Values) > 0 {
			b.WriteString("Expressions:\n\n")
			for _, v := range o.Values {
				if v.Error != "" {
					fmt.Fprintf(&b, "- `%s` failed: %s\n", v.Expression, oneLine(v.Error))
					continue
				}
				fmt.Fprintf(&b, "- `%s` = `%s`%s\n", v.Expression, oneLine(v.Value), typeSuffix(v.Type))
				for _, c := range v.Children {
					fmt.Fprintf(&b, "  - %s = `%s`%s\n", c.Name, oneLine(c.Value), typeSuffix(c.Type))
				}
			}
			b.WriteString("\n")
		}
		if len(o.Locals) > 0 {
			b.WriteString("Locals:\n\n")
			for _, v := range o.Locals {
				fmt.Fprintf(&b, "- %s = `%s`%s\n", v.Name, oneLine(v.Value), typeSuffix(v.Type))
			}
			b.WriteString("\n")
		}
		if len(o.Frames) > 0 {
			b.WriteString("Stack:\n\n")
			for _, f := range o.Frames {
				if f.File != "" {
					fmt.Fprintf(&b, "%d. `%s` at `%s:%d`\n", f.Index, f.Name, displayPath(inv.Dir, f.File), f.Line)
				} else {
					fmt.Fprintf(&b, "%d. `%s`\n", f.Index, f.Name)
				}
			}
			b.WriteString("\n")
		}
		if o.Output != "" {
			fmt.Fprintf(&b, "Output:\n\n```\n%s\n```\n\n", strings.TrimRight(o.Output, "\n"))
		}
	}
	if inv.DroppedObservations > 0 {
		fmt.Fprintf(&b, "%d further observations were dropped after the limit of %d.\n\n", inv.DroppedObservations, inv.Limits.MaxObservations)
	}

	if inv.ProgramOutput != "" {
		fmt.Fprintf(&b, "## Program output (tail)\n\n```\n%s\n```\n\n", strings.TrimRight(inv.ProgramOutput, "\n"))
	}
	if len(inv.Notes) > 0 {
		b.WriteString("## Notes\n\n")
		for _, n := range inv.Notes {
			fmt.Fprintf(&b, "- %s\n", oneLine(n))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func typeSuffix(t string) string {
	if t == "" {
		return ""
	}
	return " (" + t + ")"
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func tableCell(s string) string {
	return strings.ReplaceAll(oneLine(s), "|", "\\|")
}

// displayPath shortens an absolute path to one relative to the project when
// it lies inside it.
func displayPath(dir, path string) string {
	if dir == "" || path == "" {
		return path
	}
	if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(path)
}
