package invariantforge

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func removeAll(p string) error { return os.RemoveAll(p) }

func mkdirAllFor(file string) error { return os.MkdirAll(filepath.Dir(file), 0o755) }

func round4(x float64) float64 { return math.Round(x*1e4) / 1e4 }

// buildReport assembles the stable Report from the run state and, after
// validation, the measured mutation results.
func (f *Forge) buildReport(st *runState, out *valOutput, status string, dur time.Duration) *Report {
	rep := &Report{
		SchemaVersion: SchemaVersion, ID: st.ID, Root: st.Root, Base: st.Base, Status: status,
		StartedAt: st.Created, DurationMS: dur.Milliseconds(),
		Functions: []FunctionResult{}, Findings: []Finding{}, Warnings: append([]string{}, st.Warnings...),
	}
	var sum Summary
	for _, sf := range st.Functions {
		fr := FunctionResult{
			Function: sf.Name, File: sf.File, Language: sf.Language, Signature: sf.Signature,
			StartLine: sf.Start, EndLine: sf.End, Callers: sf.Callers,
			Invariants: []InvariantRecord{}, TestsAdded: []TestAdded{}, Survived: []SurvivedInfo{},
		}
		for _, c := range st.Candidates {
			if c.File != sf.File || c.Func != sf.Name {
				continue
			}
			rec := InvariantRecord{ID: c.ID, Kind: c.Kind, Description: c.Desc, Source: c.Source, Status: c.Status, Reason: c.Reason}
			if c.Status == StatusKept || c.Status == "candidate" {
				rec.Tests = c.Tests
			}
			fr.Invariants = append(fr.Invariants, rec)
			if c.Status == StatusRejected {
				sum.TestsRejected++
			}
		}
		if out != nil {
			if mt := out.metrics[fkey(sf.File, sf.Name)]; mt != nil {
				fr.MutantsTotal, fr.KilledBefore, fr.KilledAfter = mt.total, mt.before, mt.after
				fr.InvalidMutants, fr.SkippedMutants = mt.invalid, mt.skipped
				if mt.survived != nil {
					fr.Survived = mt.survived
				}
				fr.ScoreBefore = round4(Score(mt.before, mt.total))
				fr.ScoreAfter = round4(Score(mt.after, mt.total))
				fr.ScoreDelta = round4(fr.ScoreAfter - fr.ScoreBefore)
			}
			if added := out.added[fkey(sf.File, sf.Name)]; added != nil {
				fr.TestsAdded = added
			}
		}
		sum.Functions++
		sum.Invariants += len(fr.Invariants)
		sum.TestsAdded += len(fr.TestsAdded)
		sum.MutantsTotal += fr.MutantsTotal
		sum.KilledBefore += fr.KilledBefore
		sum.KilledAfter += fr.KilledAfter
		rep.Functions = append(rep.Functions, fr)
	}
	sum.ScoreBefore = round4(Score(sum.KilledBefore, sum.MutantsTotal))
	sum.ScoreAfter = round4(Score(sum.KilledAfter, sum.MutantsTotal))
	sum.ScoreDelta = round4(sum.ScoreAfter - sum.ScoreBefore)
	rep.Summary = sum
	if out != nil {
		rep.Findings = append(rep.Findings, out.findings...)
		rep.Warnings = append(rep.Warnings, out.warnings...)
	}
	return rep
}

// persistReport writes report.json and report.md into the run directory.
func (f *Forge) persistReport(st *runState, rep *Report) error {
	dir := f.runDir(st.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeJSONAtomic(filepath.Join(dir, "report.json"), rep); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "report.md"), []byte(RenderMarkdown(rep)))
}

func pct(x float64) string { return fmt.Sprintf("%.1f%%", x*100) }

// RenderMarkdown renders a human-readable summary of a report.
func RenderMarkdown(rep *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Invariant Forge report %s\n\n", rep.ID)
	fmt.Fprintf(&b, "Status: %s. Base: %s. Duration: %dms.\n\n", rep.Status, rep.Base, rep.DurationMS)
	s := rep.Summary
	fmt.Fprintf(&b, "## Summary\n\n- Functions: %d\n- Invariants: %d (tests added: %d, rejected: %d)\n", s.Functions, s.Invariants, s.TestsAdded, s.TestsRejected)
	if s.MutantsTotal > 0 {
		fmt.Fprintf(&b, "- Mutation score: %s -> %s (delta %+.1f points) over %d mutants (killed before: %d, after: %d)\n",
			pct(s.ScoreBefore), pct(s.ScoreAfter), s.ScoreDelta*100, s.MutantsTotal, s.KilledBefore, s.KilledAfter)
	}
	b.WriteString("\n")
	for _, fn := range rep.Functions {
		fmt.Fprintf(&b, "## %s (%s:%d-%d)\n\n`%s`\n\n", fn.Function, fn.File, fn.StartLine, fn.EndLine, fn.Signature)
		if len(fn.Callers) > 0 {
			fmt.Fprintf(&b, "Callers: %s\n\n", strings.Join(fn.Callers, ", "))
		}
		if fn.MutantsTotal > 0 || fn.InvalidMutants > 0 {
			fmt.Fprintf(&b, "Mutants: %d valid (%d invalid, %d skipped). Killed before: %d (%s). Killed after: %d (%s).\n\n",
				fn.MutantsTotal, fn.InvalidMutants, fn.SkippedMutants, fn.KilledBefore, pct(fn.ScoreBefore), fn.KilledAfter, pct(fn.ScoreAfter))
		}
		if len(fn.Invariants) > 0 {
			b.WriteString("| Invariant | Kind | Source | Status | Reason |\n|---|---|---|---|---|\n")
			for _, inv := range fn.Invariants {
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", mdCell(inv.Description), inv.Kind, inv.Source, inv.Status, mdCell(inv.Reason))
			}
			b.WriteString("\n")
		}
		for _, t := range fn.TestsAdded {
			fmt.Fprintf(&b, "- Added `%s` in `%s` (%s, %d new kills)\n", t.Name, t.File, t.Kind, t.NewKills)
		}
		if len(fn.Survived) > 0 {
			b.WriteString("\nSurviving mutants:\n\n")
			for _, m := range fn.Survived {
				fmt.Fprintf(&b, "- line %d [%s] %s\n", m.Line, m.Operator, m.Description)
			}
		}
		b.WriteString("\n")
	}
	if len(rep.Findings) > 0 {
		b.WriteString("## Findings\n\nThese properties fail on the original code: a bug, or a wrong invariant.\n\n")
		for _, fd := range rep.Findings {
			fmt.Fprintf(&b, "### %s: %s\n\n```\n%s\n```\n\n", fd.Function, fd.Description, fd.Output)
		}
	}
	if len(rep.Warnings) > 0 {
		b.WriteString("## Warnings\n\n")
		for _, w := range rep.Warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
	}
	return b.String()
}

func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}
