package debugops

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// Report formats one case and its recent runs. Supported formats are md
// (default), html and json.
func (s *Service) Report(caseID, format string) (string, error) {
	c, err := s.Store().LoadCase(caseID)
	if err != nil {
		return "", err
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "md"
	}
	if format == "json" {
		runs := s.caseRuns(c, 20)
		data, marshalErr := json.MarshalIndent(map[string]any{"case": c, "runs": runs}, "", "  ")
		if marshalErr != nil {
			return "", marshalErr
		}
		return string(data) + "\n", nil
	}
	runs := s.caseRuns(c, 8)
	switch format {
	case "md", "markdown":
		return RenderCaseMarkdown(c, runs), nil
	case "html":
		return RenderCaseHTML(c, runs), nil
	default:
		return "", fmt.Errorf("unsupported report format %q: use md, html or json", format)
	}
}

func (s *Service) caseRuns(c *Case, limit int) []Run {
	if limit <= 0 {
		limit = 8
	}
	var runs []Run
	start := 0
	if len(c.Runs) > limit {
		start = len(c.Runs) - limit
	}
	for i := len(c.Runs) - 1; i >= start; i-- {
		run, err := s.Store().LoadRun(c.Runs[i])
		if err != nil {
			continue
		}
		runs = append(runs, run)
		if len(runs) >= limit {
			break
		}
	}
	return runs
}

// RenderCaseMarkdown renders a case and optional diagnostic runs as a
// Markdown debugging report.
func RenderCaseMarkdown(c *Case, runs []Run) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Debug case: %s\n\n", oneLine(c.Title))
	b.WriteString("| Field | Value |\n| --- | --- |\n")
	row := func(k, v string) {
		if strings.TrimSpace(v) == "" {
			return
		}
		fmt.Fprintf(&b, "| %s | %s |\n", k, tableCell(v))
	}
	row("Case ID", c.ID)
	row("Signature", c.Signature)
	row("Status", c.Status)
	row("Severity", c.Severity)
	if c.RootCause != nil {
		if c.RootCause.Confirmed {
			row("Root cause", "confirmed")
		} else {
			row("Root cause", "unconfirmed")
		}
		row("Category", c.RootCause.Category)
	}
	row("Language", c.Language)
	row("Component", c.Component)
	row("Revision", c.Revision)
	row("Environment", c.Environment)
	row("Created", c.CreatedAt)
	row("Updated", c.UpdatedAt)
	if c.ClosedAt != "" {
		row("Closed", c.ClosedAt)
	}
	if len(c.Tags) > 0 {
		row("Tags", strings.Join(c.Tags, ", "))
	}
	if c.DuplicateOf != "" {
		row("Duplicate of", c.DuplicateOf)
	}
	if c.Verification != nil {
		row("Verification", c.Verification.Status)
	}
	b.WriteString("\n")

	if strings.TrimSpace(c.Summary) != "" {
		b.WriteString("## Summary\n\n")
		b.WriteString(strings.TrimSpace(c.Summary))
		b.WriteString("\n\n")
	}

	b.WriteString("## Symptom\n\n")
	writeField := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		fmt.Fprintf(&b, "**%s**\n\n%s\n\n", label, strings.TrimSpace(value))
	}
	writeField("Expected", c.Expected)
	writeField("Actual", c.Actual)
	writeField("Trigger / input", c.Trigger)
	if c.ReproCommand != "" {
		fmt.Fprintf(&b, "**Reproduce**\n\n%s\n\n", fencedCode(c.ReproCommand, "sh"))
	}
	if strings.TrimSpace(c.Error) != "" {
		fmt.Fprintf(&b, "**Observed error output**\n\n%s\n\n", fencedCode(strings.TrimSpace(c.Error), ""))
	}

	if c.RootCause != nil {
		b.WriteString("## Root cause\n\n")
		conf := "unconfirmed"
		if c.RootCause.Confirmed {
			conf = "confirmed"
		}
		fmt.Fprintf(&b, "**Status:** %s\n\n", conf)
		fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(c.RootCause.Summary))
		if c.RootCause.Mechanism != "" {
			fmt.Fprintf(&b, "### Mechanism\n\n%s\n\n", strings.TrimSpace(c.RootCause.Mechanism))
		}
		if c.RootCause.File != "" {
			loc := c.RootCause.File
			if c.RootCause.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, c.RootCause.Line)
			}
			if c.RootCause.Function != "" {
				loc += " (" + c.RootCause.Function + ")"
			}
			fmt.Fprintf(&b, "- **Location:** `%s`\n", loc)
		}
		if c.RootCause.Category != "" {
			fmt.Fprintf(&b, "- **Category:** %s\n", c.RootCause.Category)
		}
		if c.RootCause.Commit != "" {
			fmt.Fprintf(&b, "- **Introduced/touching commit:** `%s`\n", c.RootCause.Commit)
		}
		if len(c.RootCause.EvidenceIDs) > 0 {
			fmt.Fprintf(&b, "- **Evidence:** %s\n", strings.Join(c.RootCause.EvidenceIDs, ", "))
		}
		b.WriteString("\n")
		if len(c.RootCause.CausalChain) > 0 {
			b.WriteString("### Causal chain\n\n")
			for i, step := range c.RootCause.CausalChain {
				fmt.Fprintf(&b, "%d. %s\n", i+1, oneLine(step))
			}
			b.WriteString("\n")
		}
	}

	if len(c.Hypotheses) > 0 {
		b.WriteString("## Hypotheses\n\n")
		b.WriteString("| ID | Status | Confidence | Statement | Evidence |\n| --- | --- | --- | --- | --- |\n")
		for _, h := range c.Hypotheses {
			fmt.Fprintf(&b, "| %s | %s | %d | %s | %s |\n", h.ID, h.Status, h.Confidence, tableCell(h.Statement), tableCell(strings.Join(h.EvidenceIDs, ", ")))
		}
		b.WriteString("\n")
		for _, h := range c.Hypotheses {
			fmt.Fprintf(&b, "### %s: %s [%s, confidence %d]\n\n", h.ID, oneLine(h.Statement), h.Status, h.Confidence)
			if h.Prediction != "" {
				fmt.Fprintf(&b, "- **Prediction:** %s\n", oneLine(h.Prediction))
			}
			if h.TestPlan != "" {
				fmt.Fprintf(&b, "- **Test plan:** %s\n", oneLine(h.TestPlan))
			}
			if len(h.EvidenceIDs) > 0 {
				fmt.Fprintf(&b, "- **Evidence:** %s\n", strings.Join(h.EvidenceIDs, ", "))
			}
			if h.Summary != "" {
				fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(h.Summary))
			}
			if h.DecidedAt != "" {
				fmt.Fprintf(&b, "\n_Decided %s._\n", h.DecidedAt)
			}
			b.WriteString("\n")
		}
	}

	if len(c.Evidence) > 0 {
		b.WriteString("## Evidence\n\n")
		for _, ev := range c.Evidence {
			fmt.Fprintf(&b, "### %s — %s\n\n", ev.ID, oneLine(ev.Summary))
			fmt.Fprintf(&b, "- **Kind:** %s\n", ev.Kind)
			if ev.Source != "" {
				fmt.Fprintf(&b, "- **Source:** %s\n", oneLine(ev.Source))
			}
			if ev.RunID != "" {
				fmt.Fprintf(&b, "- **Run:** %s\n", ev.RunID)
			}
			fmt.Fprintf(&b, "- **SHA-256:** `%s`\n", ev.SHA256)
			if ev.Artifact != "" {
				fmt.Fprintf(&b, "- **Artifact:** `%s`\n", ev.Artifact)
			}
			if len(ev.HypothesisIDs) > 0 {
				fmt.Fprintf(&b, "- **Hypotheses:** %s\n", strings.Join(ev.HypothesisIDs, ", "))
			}
			fmt.Fprintf(&b, "- **Recorded:** %s\n\n", ev.CreatedAt)
			if ev.Excerpt != "" {
				fmt.Fprintf(&b, "%s\n\n", fencedCode(ev.Excerpt, ""))
			}
		}
	}

	if len(runs) > 0 {
		b.WriteString("## Diagnostic runs\n\n")
		for _, run := range runs {
			fmt.Fprintf(&b, "### %s — %s (%s)\n\n", run.ID, run.Kind, run.Status)
			if run.Summary != "" {
				fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(run.Summary))
			}
			if run.Error != "" {
				fmt.Fprintf(&b, "**Error:** %s\n\n", oneLine(run.Error))
			}
			writeRunDetailsMarkdown(&b, &run)
		}
	}

	if c.Fix != nil {
		b.WriteString("## Fix\n\n")
		fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(c.Fix.Summary))
		if c.Fix.Description != "" {
			fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(c.Fix.Description))
		}
		applied := "proposed"
		if c.Fix.Applied {
			applied = "applied"
		}
		fmt.Fprintf(&b, "- **State:** %s\n", applied)
		if len(c.Fix.Files) > 0 {
			fmt.Fprintf(&b, "- **Files:** %s\n", strings.Join(c.Fix.Files, ", "))
		}
		if c.Fix.Commit != "" {
			fmt.Fprintf(&b, "- **Commit:** `%s`\n", c.Fix.Commit)
		}
		if c.Fix.RegressionTest != "" {
			fmt.Fprintf(&b, "- **Regression test:** %s\n", oneLine(c.Fix.RegressionTest))
		}
		b.WriteString("\n")
	}

	if c.Verification != nil {
		v := c.Verification
		b.WriteString("## Verification\n\n")
		fmt.Fprintf(&b, "- **Status:** %s\n", v.Status)
		if v.Summary != "" {
			fmt.Fprintf(&b, "- **Summary:** %s\n", oneLine(v.Summary))
		}
		if v.Command != "" {
			fmt.Fprintf(&b, "- **Command:** `%s`\n", oneLine(v.Command))
		}
		if v.RunID != "" {
			fmt.Fprintf(&b, "- **Run:** %s\n", v.RunID)
		}
		if len(v.EvidenceIDs) > 0 {
			fmt.Fprintf(&b, "- **Evidence:** %s\n", strings.Join(v.EvidenceIDs, ", "))
		}
		if v.VerifiedAt != "" {
			fmt.Fprintf(&b, "- **When:** %s\n", v.VerifiedAt)
		}
		b.WriteString("\n")
	}

	if len(c.Artifacts) > 0 {
		b.WriteString("## Artifacts\n\n")
		b.WriteString("| Name | Path | Size | SHA-256 |\n| --- | --- | --- | --- |\n")
		for _, art := range c.Artifacts {
			fmt.Fprintf(&b, "| %s | `%s` | %d | `%s` |\n", tableCell(art.Name), tableCell(art.Path), art.Size, art.SHA256)
		}
		b.WriteString("\n")
	}

	if len(c.Timeline) > 0 {
		b.WriteString("## Timeline\n\n")
		start := 0
		if len(c.Timeline) > 60 {
			start = len(c.Timeline) - 60
		}
		for _, ev := range c.Timeline[start:] {
			ref := ""
			if ev.RunID != "" {
				ref += " run=" + ev.RunID
			}
			if ev.EvidenceID != "" {
				ref += " evidence=" + ev.EvidenceID
			}
			fmt.Fprintf(&b, "- %s [%s] %s%s\n", ev.Time, ev.Kind, oneLine(ev.Summary), ref)
		}
		b.WriteString("\n")
	}

	linkParts := []string{}
	if len(c.Links.InvestigationIDs) > 0 {
		linkParts = append(linkParts, "DAP investigations: "+strings.Join(c.Links.InvestigationIDs, ", "))
	}
	if len(c.Links.Commits) > 0 {
		linkParts = append(linkParts, "Commits: "+strings.Join(c.Links.Commits, ", "))
	}
	if len(c.Links.Files) > 0 {
		linkParts = append(linkParts, "Files: "+strings.Join(c.Links.Files, ", "))
	}
	if len(c.Links.RelatedCases) > 0 {
		linkParts = append(linkParts, "Related cases: "+strings.Join(c.Links.RelatedCases, ", "))
	}
	if len(c.Links.URLs) > 0 {
		linkParts = append(linkParts, "URLs: "+strings.Join(c.Links.URLs, ", "))
	}
	if len(linkParts) > 0 {
		b.WriteString("## Links\n\n")
		for _, part := range linkParts {
			fmt.Fprintf(&b, "- %s\n", part)
		}
		b.WriteString("\n")
	}
	if len(c.Notes) > 0 {
		b.WriteString("## Notes\n\n")
		for _, note := range c.Notes {
			fmt.Fprintf(&b, "- %s\n", oneLine(note))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// RenderRunMarkdown renders one diagnostic run as a Markdown summary.
func RenderRunMarkdown(run Run, c *Case) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Debug run %s — %s\n\n", run.ID, run.Kind)
	fmt.Fprintf(&b, "- **Case:** %s\n", run.CaseID)
	if c != nil {
		fmt.Fprintf(&b, "- **Title:** %s\n", c.Title)
		fmt.Fprintf(&b, "- **Signature:** %s\n", c.Signature)
	}
	fmt.Fprintf(&b, "- **Status:** %s\n", run.Status)
	if run.Target != "" {
		fmt.Fprintf(&b, "- **Target:** `%s`\n", truncateRunes(run.Target, 300))
	}
	if run.Language != "" {
		fmt.Fprintf(&b, "- **Language:** %s\n", run.Language)
	}
	fmt.Fprintf(&b, "- **Started:** %s\n- **Duration:** %dms\n", run.StartedAt, run.DurationMS)
	if run.Error != "" {
		fmt.Fprintf(&b, "- **Error:** %s\n", oneLine(run.Error))
	}
	if run.ExitCode != nil {
		fmt.Fprintf(&b, "- **Exit code:** %d\n", *run.ExitCode)
	}
	if run.Reproduced != nil {
		fmt.Fprintf(&b, "- **Reproduced:** %v\n", *run.Reproduced)
	}
	b.WriteString("\n")
	if run.Summary != "" {
		fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(run.Summary))
	}
	writeRunDetailsMarkdown(&b, &run)
	if run.Output != "" {
		b.WriteString("## Output (redacted, bounded)\n\n")
		b.WriteString(fencedCode(run.Output, ""))
		b.WriteString("\n\n")
	}
	if len(run.Artifacts) > 0 {
		b.WriteString("## Artifacts\n\n")
		for _, art := range run.Artifacts {
			fmt.Fprintf(&b, "- `%s` (%d bytes, sha256 `%s`)\n", art.Path, art.Size, art.SHA256)
		}
		b.WriteString("\n")
	}
	if len(run.EvidenceIDs) > 0 {
		fmt.Fprintf(&b, "Evidence: %s\n", strings.Join(run.EvidenceIDs, ", "))
	}
	return b.String()
}

func writeRunDetailsMarkdown(b *strings.Builder, run *Run) {
	if run.Analysis != nil {
		a := run.Analysis
		if a.Exception != "" || a.Message != "" {
			fmt.Fprintf(b, "**Failure:** `%s` — %s\n\n", firstNonEmpty(a.Exception, "error"), oneLine(a.Message))
		}
		if len(a.Frames) > 0 {
			b.WriteString("Frames:\n\n")
			limit := len(a.Frames)
			if limit > 15 {
				limit = 15
			}
			for _, f := range a.Frames[:limit] {
				marker := ""
				if f.Project {
					marker = " **[project]**"
				}
				loc := ""
				if f.File != "" {
					loc = fmt.Sprintf(" at %s", f.File)
					if f.Line > 0 {
						loc += fmt.Sprintf(":%d", f.Line)
					}
				}
				fmt.Fprintf(b, "%d. `%s`%s%s\n", f.Index, oneLine(f.Func), loc, marker)
			}
			b.WriteString("\n")
		}
		if len(a.Signals) > 0 {
			b.WriteString("Signals:\n\n")
			for _, sig := range a.Signals {
				fmt.Fprintf(b, "- **%s** (%s): %s", sig.Title, sig.Strength, oneLine(sig.Matched))
				if sig.Advice != "" {
					fmt.Fprintf(b, " — %s", sig.Advice)
				}
				b.WriteString("\n")
			}
			b.WriteString("\n")
		}
		if len(a.SuggestedNextSteps()) > 0 {
			b.WriteString("Suggested next steps:\n\n")
			for _, step := range a.NextSteps {
				fmt.Fprintf(b, "- %s\n", oneLine(step))
			}
			b.WriteString("\n")
		}
		if len(a.Hypotheses) > 0 {
			b.WriteString("Suggested hypotheses (unverified candidates):\n\n")
			for _, h := range a.Hypotheses {
				fmt.Fprintf(b, "- %s\n", oneLine(h.Statement))
				if h.Prediction != "" {
					fmt.Fprintf(b, "  - Prediction: %s\n", oneLine(h.Prediction))
				}
				if h.TestPlan != "" {
					fmt.Fprintf(b, "  - Test: %s\n", oneLine(h.TestPlan))
				}
			}
			b.WriteString("\n")
		}
		if len(a.SourceContext) > 0 {
			for _, s := range a.SourceContext {
				fmt.Fprintf(b, "Source `%s` (around line %d%s):\n\n", s.File, s.Line, funcSuffix(s.Function))
				b.WriteString(fencedCode(s.Excerpt, ""))
				b.WriteString("\n\n")
			}
		}
	}
	if run.Logs != nil {
		l := run.Logs
		fmt.Fprintf(b, "- **Lines:** %d — error=%d fatal=%d warn=%d info=%d\n", l.Lines, l.Counts["error"], l.Counts["fatal"], l.Counts["warn"], l.Counts["info"])
		if len(l.Errors) > 0 {
			b.WriteString("\nTop error groups:\n\n")
			for i, g := range l.Errors {
				if i >= 8 {
					break
				}
				fmt.Fprintf(b, "- x%d `%s` (first line %d)\n", g.Count, tableCell(truncateRunes(g.Template, 140)), g.Line)
			}
			b.WriteString("\n")
		}
		if len(l.Correlations) > 0 {
			b.WriteString("Correlations: " + strings.Join(l.Correlations, "; ") + "\n\n")
		}
	}
	if run.Git != nil {
		fmt.Fprintf(b, "%s\n\n", strings.TrimSpace(run.Git.Summary))
		for i, c := range run.Git.Commits {
			if i >= 8 {
				break
			}
			fmt.Fprintf(b, "- `%s` %s %s — %s\n", c.ShortHash, c.Date, c.Subject, c.Why)
		}
		for _, bl := range run.Git.Blames {
			fmt.Fprintf(b, "- blame `%s:%d` `%s` %s — %s\n", bl.File, bl.Line, bl.Commit, bl.Date, bl.Summary)
		}
		b.WriteString("\n")
	}
	if run.Bisect != nil {
		fmt.Fprintf(b, "%s\n\n", strings.TrimSpace(run.Bisect.Summary))
		if run.Bisect.Culprit != "" {
			fmt.Fprintf(b, "- Culprit: `%s` %s\n", run.Bisect.Culprit, run.Bisect.CulpritSubject)
		}
		for i, s := range run.Bisect.Steps {
			if i >= 10 {
				break
			}
			fmt.Fprintf(b, "- `%s` exit=%d -> %s\n", s.Revision, s.ExitCode, s.Verdict)
		}
		fmt.Fprintf(b, "- Bisect reset: %v\n\n", run.Bisect.ResetDone)
	}
	if run.Scan != nil {
		fmt.Fprintf(b, "%s\n\n", strings.TrimSpace(run.Scan.Summary))
		for i, f := range run.Scan.Findings {
			if i >= 20 {
				fmt.Fprintf(b, "- ... %d more lead(s)\n", len(run.Scan.Findings)-20)
				break
			}
			fmt.Fprintf(b, "- `%s:%d` [%s] %s: %s\n", f.File, f.Line, f.Severity, f.Rule, f.Message)
		}
		b.WriteString("\n")
	}
	if run.Env != nil {
		b.WriteString(formatEnvEvidence(run.Env))
		b.WriteString("\n\n")
	}
	if run.DAP != nil {
		fmt.Fprintf(b, "- Investigation: `%s` %s\n", run.DAP.InvestigationID, run.DAP.Title)
		if run.DAP.Outcome != "" {
			fmt.Fprintf(b, "- Outcome: %s — %s\n", run.DAP.Outcome, oneLine(run.DAP.Conclusion))
		}
		fmt.Fprintf(b, "- Imported evidence: %d, hypotheses: %d\n\n", len(run.DAP.EvidenceIDs), run.DAP.Hypotheses)
	}
	if run.Verification != nil {
		fmt.Fprintf(b, "- Verification: **%s** — %s\n\n", run.Verification.Status, oneLine(run.Verification.Summary))
	}
	if run.Symbols != nil {
		s := run.Symbols
		fmt.Fprintf(b, "- Binary: `%s` (%s/%s, image base `%s`)\n", s.File, s.Format, s.Arch, s.ImageBase)
		if s.HasDWARF {
			b.WriteString("- Symbols: DWARF\n")
		} else if s.HasGoSymbols {
			b.WriteString("- Symbols: Go pclntab\n")
		} else {
			b.WriteString("- Symbols: symbol table / unresolved\n")
		}
		b.WriteString("\n")
		for i, f := range s.Frames {
			line := fmt.Sprintf("%d. `%s` `%s`", i, f.Address, oneLine(f.Func))
			if f.File != "" {
				line += fmt.Sprintf(" at %s", f.File)
				if f.Line > 0 {
					line += fmt.Sprintf(":%d", f.Line)
				}
				if f.Column > 0 {
					line += fmt.Sprintf(":%d", f.Column)
				}
			}
			if f.Source != "" {
				line += " [" + f.Source + "]"
			}
			if len(f.Inline) > 0 {
				line += " (inline: " + strings.Join(f.Inline, " <- ") + ")"
			}
			if f.Project {
				line += " **[project]**"
			}
			b.WriteString(line + "\n")
		}
		for _, token := range s.Unresolved {
			fmt.Fprintf(b, "- unresolved: `%s`\n", token)
		}
		b.WriteString("\n")
	}
	if run.Minidump != nil {
		m := run.Minidump
		fmt.Fprintf(b, "- Dump: `%s` (%s", m.File, m.Arch)
		if m.OS != "" {
			fmt.Fprintf(b, " %s", m.OS)
		}
		fmt.Fprintf(b, ")\n- Crash thread: %d; unwind: %s; symbolized: %d/%d\n", m.CrashThread, m.UnwindStrategy, m.Symbolized, m.TotalFrames)
		if m.Exception != "" {
			fmt.Fprintf(b, "- Exception: **%s** (%s) — %s\n", m.Exception, m.ExceptionCode, oneLine(m.Message))
		}
		if m.FaultAddress != "" {
			fmt.Fprintf(b, "- Fault address: `%s`\n", m.FaultAddress)
		}
		b.WriteString("\n")
		if len(m.Modules) > 0 {
			b.WriteString("Modules:\n\n")
			for i, mod := range m.Modules {
				if i >= 20 {
					fmt.Fprintf(b, "- ... %d more module(s)\n", len(m.Modules)-20)
					break
				}
				line := fmt.Sprintf("- `%s` base=%s size=%d", mod.Name, mod.Base, mod.Size)
				if mod.SymbolFile != "" {
					line += " symbols=" + mod.SymbolFile
				}
				if mod.Symbolized > 0 {
					line += fmt.Sprintf(" resolved=%d", mod.Symbolized)
				}
				b.WriteString(line + "\n")
			}
			b.WriteString("\n")
		}
		if len(m.Frames) > 0 || len(m.Unresolved) > 0 {
			b.WriteString("Stack frames:\n\n")
			for _, f := range m.Frames {
				line := fmt.Sprintf("%d. `%s` `%s`", f.Index, f.Address, oneLine(f.Func))
				if f.File != "" {
					line += fmt.Sprintf(" at %s:%d", f.File, f.Line)
				}
				if f.Module != "" {
					line += fmt.Sprintf(" (%s+%s)", f.Module, f.Offset)
				}
				if f.Project {
					line += " **[project]**"
				}
				b.WriteString(line + "\n")
			}
			for _, f := range m.Unresolved {
				b.WriteString(fmt.Sprintf("%d. `%s` `%s` (unresolved)\n", f.Index, f.Address, oneLine(f.Func)))
			}
			b.WriteString("\n")
		}
	}
}

// SuggestedNextSteps exists so nil analysis pointers stay safe in templates.
func (a *AnalysisResult) SuggestedNextSteps() []string {
	if a == nil {
		return nil
	}
	return a.NextSteps
}

func funcSuffix(fn string) string {
	if fn == "" {
		return ""
	}
	return ", in " + fn
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func tableCell(s string) string {
	return strings.ReplaceAll(oneLine(s), "|", "\\|")
}

func fencedCode(text, lang string) string {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	if lang != "" {
		return fence + lang + "\n" + strings.TrimRight(text, "\n") + "\n" + fence
	}
	return fence + "\n" + strings.TrimRight(text, "\n") + "\n" + fence
}

// RenderCaseHTML renders a case and runs as a self-contained HTML report.
func RenderCaseHTML(c *Case, runs []Run) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">")
	fmt.Fprintf(&b, "<title>Debug case: %s</title>", html.EscapeString(c.Title))
	b.WriteString(`<style>
body{font-family:system-ui,-apple-system,Segoe UI,sans-serif;line-height:1.5;max-width:980px;margin:2rem auto;padding:0 1rem;color:#111827;background:#fff}
h1,h2,h3{line-height:1.25} code,pre{font-family:ui-monospace,SFMono-Regular,Consolas,monospace}
pre{background:#f3f4f6;border:1px solid #e5e7eb;border-radius:6px;padding:.75rem;overflow:auto;white-space:pre-wrap;word-break:break-word}
table{border-collapse:collapse;width:100%;margin:.75rem 0} th,td{border:1px solid #e5e7eb;padding:.4rem .55rem;text-align:left;vertical-align:top}
th{background:#f9fafb} .badge{display:inline-block;padding:.1rem .45rem;border-radius:999px;background:#eef2ff;color:#3730a3;font-size:.8rem;margin-right:.35rem}
details{margin:.5rem 0} summary{cursor:pointer;font-weight:600} .meta{color:#4b5563}
</style></head><body>`)
	fmt.Fprintf(&b, "<h1>Debug case: %s</h1>", html.EscapeString(c.Title))
	b.WriteString("<table><tbody>")
	htmlRow := func(k, v string) {
		if strings.TrimSpace(v) == "" {
			return
		}
		fmt.Fprintf(&b, "<tr><th>%s</th><td>%s</td></tr>", html.EscapeString(k), html.EscapeString(v))
	}
	htmlRow("Case ID", c.ID)
	htmlRow("Signature", c.Signature)
	htmlRow("Status", c.Status)
	htmlRow("Severity", c.Severity)
	if c.RootCause != nil {
		state := "unconfirmed"
		if c.RootCause.Confirmed {
			state = "confirmed"
		}
		htmlRow("Root cause", state)
		htmlRow("Category", c.RootCause.Category)
	}
	htmlRow("Language", c.Language)
	htmlRow("Component", c.Component)
	htmlRow("Revision", c.Revision)
	htmlRow("Environment", c.Environment)
	htmlRow("Updated", c.UpdatedAt)
	htmlRow("Tags", strings.Join(c.Tags, ", "))
	b.WriteString("</tbody></table>")

	htmlSection := func(title string, body string) {
		if strings.TrimSpace(body) == "" {
			return
		}
		fmt.Fprintf(&b, "<h2>%s</h2>%s", html.EscapeString(title), body)
	}
	htmlP := func(text string) string {
		if strings.TrimSpace(text) == "" {
			return ""
		}
		return "<p>" + html.EscapeString(strings.TrimSpace(text)) + "</p>"
	}
	htmlPre := func(text string) string {
		if strings.TrimSpace(text) == "" {
			return ""
		}
		return "<pre>" + html.EscapeString(strings.TrimSpace(text)) + "</pre>"
	}
	htmlSection("Summary", htmlP(c.Summary))
	var symptom strings.Builder
	if c.Expected != "" {
		symptom.WriteString("<p><strong>Expected</strong></p>" + htmlP(c.Expected))
	}
	if c.Actual != "" {
		symptom.WriteString("<p><strong>Actual</strong></p>" + htmlP(c.Actual))
	}
	if c.Trigger != "" {
		symptom.WriteString("<p><strong>Trigger / input</strong></p>" + htmlP(c.Trigger))
	}
	if c.ReproCommand != "" {
		symptom.WriteString("<p><strong>Reproduce</strong></p>" + htmlPre(c.ReproCommand))
	}
	if c.Error != "" {
		symptom.WriteString("<p><strong>Observed error output</strong></p>" + htmlPre(c.Error))
	}
	htmlSection("Symptom", symptom.String())

	if c.RootCause != nil {
		rc := c.RootCause
		var rb strings.Builder
		state := "unconfirmed"
		if rc.Confirmed {
			state = "confirmed"
		}
		fmt.Fprintf(&rb, "<p><span class=\"badge\">%s</span> %s</p>", html.EscapeString(state), html.EscapeString(rc.Summary))
		if rc.Mechanism != "" {
			rb.WriteString("<h3>Mechanism</h3>" + htmlP(rc.Mechanism))
		}
		rb.WriteString("<ul>")
		if rc.File != "" {
			loc := rc.File
			if rc.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, rc.Line)
			}
			if rc.Function != "" {
				loc += " (" + rc.Function + ")"
			}
			fmt.Fprintf(&rb, "<li>Location: <code>%s</code></li>", html.EscapeString(loc))
		}
		if rc.Commit != "" {
			fmt.Fprintf(&rb, "<li>Commit: <code>%s</code></li>", html.EscapeString(rc.Commit))
		}
		if len(rc.EvidenceIDs) > 0 {
			fmt.Fprintf(&rb, "<li>Evidence: %s</li>", html.EscapeString(strings.Join(rc.EvidenceIDs, ", ")))
		}
		rb.WriteString("</ul>")
		if len(rc.CausalChain) > 0 {
			rb.WriteString("<h3>Causal chain</h3><ol>")
			for _, step := range rc.CausalChain {
				fmt.Fprintf(&rb, "<li>%s</li>", html.EscapeString(step))
			}
			rb.WriteString("</ol>")
		}
		htmlSection("Root cause", rb.String())
	}

	if len(c.Hypotheses) > 0 {
		var hb strings.Builder
		hb.WriteString("<table><thead><tr><th>ID</th><th>Status</th><th>Confidence</th><th>Statement</th><th>Evidence</th></tr></thead><tbody>")
		for _, h := range c.Hypotheses {
			fmt.Fprintf(&hb, "<tr><td>%s</td><td>%s</td><td>%d</td><td>%s</td><td>%s</td></tr>",
				html.EscapeString(h.ID), html.EscapeString(h.Status), h.Confidence, html.EscapeString(h.Statement), html.EscapeString(strings.Join(h.EvidenceIDs, ", ")))
		}
		hb.WriteString("</tbody></table>")
		for _, h := range c.Hypotheses {
			fmt.Fprintf(&hb, "<h3>%s: %s <span class=\"badge\">%s</span></h3>", html.EscapeString(h.ID), html.EscapeString(h.Statement), html.EscapeString(h.Status))
			hb.WriteString("<ul>")
			if h.Prediction != "" {
				fmt.Fprintf(&hb, "<li>Prediction: %s</li>", html.EscapeString(h.Prediction))
			}
			if h.TestPlan != "" {
				fmt.Fprintf(&hb, "<li>Test plan: %s</li>", html.EscapeString(h.TestPlan))
			}
			hb.WriteString("</ul>")
			if h.Summary != "" {
				hb.WriteString(htmlP(h.Summary))
			}
		}
		htmlSection("Hypotheses", hb.String())
	}

	if len(c.Evidence) > 0 {
		var eb strings.Builder
		for _, ev := range c.Evidence {
			fmt.Fprintf(&eb, "<details><summary>%s — %s <span class=\"badge\">%s</span></summary>", html.EscapeString(ev.ID), html.EscapeString(ev.Summary), html.EscapeString(ev.Kind))
			eb.WriteString("<p class=\"meta\">")
			if ev.Source != "" {
				fmt.Fprintf(&eb, "Source: %s · ", html.EscapeString(ev.Source))
			}
			if ev.RunID != "" {
				fmt.Fprintf(&eb, "Run: %s · ", html.EscapeString(ev.RunID))
			}
			fmt.Fprintf(&eb, "SHA-256: <code>%s</code>", html.EscapeString(ev.SHA256))
			if ev.Artifact != "" {
				fmt.Fprintf(&eb, " · Artifact: <code>%s</code>", html.EscapeString(ev.Artifact))
			}
			if len(ev.HypothesisIDs) > 0 {
				fmt.Fprintf(&eb, " · Hypotheses: %s", html.EscapeString(strings.Join(ev.HypothesisIDs, ", ")))
			}
			eb.WriteString("</p>")
			if ev.Excerpt != "" {
				eb.WriteString(htmlPre(ev.Excerpt))
			}
			eb.WriteString("</details>")
		}
		htmlSection("Evidence", eb.String())
	}

	if len(runs) > 0 {
		var rb strings.Builder
		for i := range runs {
			run := runs[i]
			fmt.Fprintf(&rb, "<details><summary>%s — %s <span class=\"badge\">%s</span></summary>", html.EscapeString(run.ID), html.EscapeString(run.Kind), html.EscapeString(run.Status))
			rb.WriteString(htmlP(run.Summary))
			appendRunDetailsHTML(&rb, &run, htmlEscape, htmlPre)
			rb.WriteString("</details>")
		}
		htmlSection("Diagnostic runs", rb.String())
	}

	if c.Fix != nil {
		var fb strings.Builder
		fb.WriteString(htmlP(c.Fix.Summary))
		if c.Fix.Description != "" {
			fb.WriteString(htmlP(c.Fix.Description))
		}
		fb.WriteString("<ul>")
		state := "proposed"
		if c.Fix.Applied {
			state = "applied"
		}
		fmt.Fprintf(&fb, "<li>State: %s</li>", state)
		if len(c.Fix.Files) > 0 {
			fmt.Fprintf(&fb, "<li>Files: %s</li>", html.EscapeString(strings.Join(c.Fix.Files, ", ")))
		}
		if c.Fix.Commit != "" {
			fmt.Fprintf(&fb, "<li>Commit: <code>%s</code></li>", html.EscapeString(c.Fix.Commit))
		}
		if c.Fix.RegressionTest != "" {
			fmt.Fprintf(&fb, "<li>Regression test: %s</li>", html.EscapeString(c.Fix.RegressionTest))
		}
		fb.WriteString("</ul>")
		htmlSection("Fix", fb.String())
	}
	if c.Verification != nil {
		v := c.Verification
		var vb strings.Builder
		fmt.Fprintf(&vb, "<p><span class=\"badge\">%s</span> %s</p>", html.EscapeString(v.Status), html.EscapeString(v.Summary))
		if v.Command != "" {
			vb.WriteString(htmlPre(v.Command))
		}
		if len(v.EvidenceIDs) > 0 {
			fmt.Fprintf(&vb, "<p class=\"meta\">Evidence: %s · %s</p>", html.EscapeString(strings.Join(v.EvidenceIDs, ", ")), html.EscapeString(v.VerifiedAt))
		}
		htmlSection("Verification", vb.String())
	}
	if len(c.Artifacts) > 0 {
		var ab strings.Builder
		ab.WriteString("<table><thead><tr><th>Name</th><th>Path</th><th>Size</th><th>SHA-256</th></tr></thead><tbody>")
		for _, art := range c.Artifacts {
			fmt.Fprintf(&ab, "<tr><td>%s</td><td><code>%s</code></td><td>%d</td><td><code>%s</code></td></tr>",
				html.EscapeString(art.Name), html.EscapeString(art.Path), art.Size, html.EscapeString(art.SHA256))
		}
		ab.WriteString("</tbody></table>")
		htmlSection("Artifacts", ab.String())
	}
	if len(c.Timeline) > 0 {
		var tb strings.Builder
		tb.WriteString("<ul>")
		start := 0
		if len(c.Timeline) > 60 {
			start = len(c.Timeline) - 60
		}
		for _, ev := range c.Timeline[start:] {
			fmt.Fprintf(&tb, "<li><code>%s</code> <strong>%s</strong> %s", html.EscapeString(ev.Time), html.EscapeString(ev.Kind), html.EscapeString(ev.Summary))
			if ev.RunID != "" {
				fmt.Fprintf(&tb, " <span class=\"meta\">run=%s</span>", html.EscapeString(ev.RunID))
			}
			if ev.EvidenceID != "" {
				fmt.Fprintf(&tb, " <span class=\"meta\">evidence=%s</span>", html.EscapeString(ev.EvidenceID))
			}
			tb.WriteString("</li>")
		}
		tb.WriteString("</ul>")
		htmlSection("Timeline", tb.String())
	}
	if len(c.Notes) > 0 {
		var nb strings.Builder
		nb.WriteString("<ul>")
		for _, note := range c.Notes {
			fmt.Fprintf(&nb, "<li>%s</li>", html.EscapeString(note))
		}
		nb.WriteString("</ul>")
		htmlSection("Notes", nb.String())
	}
	b.WriteString("</body></html>\n")
	return b.String()
}

func htmlEscape(s string) string { return html.EscapeString(s) }

func appendRunDetailsHTML(b *strings.Builder, run *Run, esc func(string) string, pre func(string) string) {
	if run.Analysis != nil {
		a := run.Analysis
		if len(a.Frames) > 0 {
			b.WriteString("<h4>Frames</h4><ol>")
			limit := len(a.Frames)
			if limit > 15 {
				limit = 15
			}
			for _, f := range a.Frames[:limit] {
				loc := f.File
				if loc != "" && f.Line > 0 {
					loc = fmt.Sprintf("%s:%d", loc, f.Line)
				}
				fmt.Fprintf(b, "<li><code>%s</code> %s</li>", esc(f.Func), esc(loc))
			}
			b.WriteString("</ol>")
		}
		if len(a.Signals) > 0 {
			b.WriteString("<h4>Signals</h4><ul>")
			for _, sig := range a.Signals {
				fmt.Fprintf(b, "<li><strong>%s</strong> (%s): %s — %s</li>", esc(sig.Title), esc(sig.Strength), esc(sig.Matched), esc(sig.Advice))
			}
			b.WriteString("</ul>")
		}
		if len(a.NextSteps) > 0 {
			b.WriteString("<h4>Suggested next steps</h4><ul>")
			for _, step := range a.NextSteps {
				fmt.Fprintf(b, "<li>%s</li>", esc(step))
			}
			b.WriteString("</ul>")
		}
		if len(a.Hypotheses) > 0 {
			b.WriteString("<h4>Suggested hypotheses</h4><ul>")
			for _, h := range a.Hypotheses {
				fmt.Fprintf(b, "<li>%s", esc(h.Statement))
				if h.TestPlan != "" {
					fmt.Fprintf(b, " <em>Test: %s</em>", esc(h.TestPlan))
				}
				b.WriteString("</li>")
			}
			b.WriteString("</ul>")
		}
		for _, s := range a.SourceContext {
			fmt.Fprintf(b, "<p class=\"meta\">Source <code>%s</code> around line %d%s</p>", esc(s.File), s.Line, esc(funcSuffix(s.Function)))
			b.WriteString(pre(s.Excerpt))
		}
	}
	if run.Logs != nil {
		l := run.Logs
		fmt.Fprintf(b, "<p class=\"meta\">Lines: %d · error=%d fatal=%d warn=%d info=%d</p>", l.Lines, l.Counts["error"], l.Counts["fatal"], l.Counts["warn"], l.Counts["info"])
		if len(l.Errors) > 0 {
			b.WriteString("<ul>")
			for i, g := range l.Errors {
				if i >= 8 {
					break
				}
				fmt.Fprintf(b, "<li>x%d <code>%s</code> (first line %d)</li>", g.Count, esc(g.Template), g.Line)
			}
			b.WriteString("</ul>")
		}
		if len(l.Correlations) > 0 {
			fmt.Fprintf(b, "<p class=\"meta\">Correlations: %s</p>", esc(strings.Join(l.Correlations, "; ")))
		}
	}
	if run.Git != nil {
		b.WriteString("<ul>")
		for i, c := range run.Git.Commits {
			if i >= 8 {
				break
			}
			fmt.Fprintf(b, "<li><code>%s</code> %s %s — %s</li>", esc(c.ShortHash), esc(c.Date), esc(c.Subject), esc(c.Why))
		}
		for _, bl := range run.Git.Blames {
			fmt.Fprintf(b, "<li>blame <code>%s:%d</code> <code>%s</code> %s — %s</li>", esc(bl.File), bl.Line, esc(bl.Commit), esc(bl.Date), esc(bl.Summary))
		}
		b.WriteString("</ul>")
	}
	if run.Bisect != nil {
		fmt.Fprintf(b, "<p><strong>Culprit:</strong> <code>%s</code> %s</p>", esc(run.Bisect.Culprit), esc(run.Bisect.CulpritSubject))
		b.WriteString("<ul>")
		for i, s := range run.Bisect.Steps {
			if i >= 10 {
				break
			}
			fmt.Fprintf(b, "<li><code>%s</code> exit=%d → %s</li>", esc(s.Revision), s.ExitCode, esc(s.Verdict))
		}
		b.WriteString("</ul>")
	}
	if run.Scan != nil {
		b.WriteString("<ul>")
		for i, f := range run.Scan.Findings {
			if i >= 20 {
				break
			}
			fmt.Fprintf(b, "<li><code>%s:%d</code> [%s] %s: %s</li>", esc(f.File), f.Line, esc(f.Severity), esc(f.Rule), esc(f.Message))
		}
		b.WriteString("</ul>")
	}
	if run.Env != nil {
		b.WriteString(pre(formatEnvEvidence(run.Env)))
	}
	if run.DAP != nil {
		fmt.Fprintf(b, "<p>Investigation <code>%s</code> %s — outcome %s</p>", esc(run.DAP.InvestigationID), esc(run.DAP.Title), esc(run.DAP.Outcome))
		fmt.Fprintf(b, "<p>%s</p>", esc(run.DAP.Conclusion))
	}
	if run.Verification != nil {
		fmt.Fprintf(b, "<p><strong>Verification:</strong> %s — %s</p>", esc(run.Verification.Status), esc(run.Verification.Summary))
	}
	if run.Symbols != nil {
		s := run.Symbols
		fmt.Fprintf(b, "<p>Binary <code>%s</code> (%s/%s, image base %s)</p>", esc(s.File), esc(s.Format), esc(s.Arch), esc(s.ImageBase))
		if len(s.Frames) > 0 {
			b.WriteString("<ol>")
			for _, f := range s.Frames {
				loc := f.File
				if loc != "" && f.Line > 0 {
					loc = fmt.Sprintf("%s:%d", loc, f.Line)
				}
				fmt.Fprintf(b, "<li><code>%s</code> <code>%s</code> %s [%s]</li>", esc(f.Address), esc(f.Func), esc(loc), esc(f.Source))
			}
			b.WriteString("</ol>")
		}
		if len(s.Unresolved) > 0 {
			b.WriteString("<ul>")
			for _, token := range s.Unresolved {
				fmt.Fprintf(b, "<li>unresolved <code>%s</code></li>", esc(token))
			}
			b.WriteString("</ul>")
		}
	}
	if run.Minidump != nil {
		m := run.Minidump
		fmt.Fprintf(b, "<p>Dump <code>%s</code> (%s %s) — crash thread %d, unwind %s, symbolized %d/%d</p>", esc(m.File), esc(m.Arch), esc(m.OS), m.CrashThread, esc(m.UnwindStrategy), m.Symbolized, m.TotalFrames)
		if m.Exception != "" {
			fmt.Fprintf(b, "<p><strong>%s</strong> (%s) — %s</p>", esc(m.Exception), esc(m.ExceptionCode), esc(m.Message))
		}
		if len(m.Frames) > 0 || len(m.Unresolved) > 0 {
			b.WriteString("<ol>")
			for _, f := range m.Frames {
				loc := f.File
				if loc != "" && f.Line > 0 {
					loc = fmt.Sprintf("%s:%d", loc, f.Line)
				}
				fmt.Fprintf(b, "<li><code>%s</code> <code>%s</code> %s (%s+%s)</li>", esc(f.Address), esc(f.Func), esc(loc), esc(f.Module), esc(f.Offset))
			}
			for _, f := range m.Unresolved {
				fmt.Fprintf(b, "<li><code>%s</code> <code>%s</code> (unresolved)</li>", esc(f.Address), esc(f.Func))
			}
			b.WriteString("</ol>")
		}
	}
}
