package tools

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

const DebugResultsToolName = "debug_results"

//go:embed debug_results.md
var debugResultsDescription string

// DebugResultsParams selects a read-only view over persisted debug state.
type DebugResultsParams struct {
	Action    string `json:"action,omitempty" description:"list (default), show, runs, run, report, similar, reference or dap_list."`
	CaseID    string `json:"case_id,omitempty" description:"Case id or latest for show/report/similar/filtered runs."`
	RunID     string `json:"run_id,omitempty" description:"Run id or latest for action run."`
	Format    string `json:"format,omitempty" description:"Report format: md (default), html or json."`
	Status    string `json:"status,omitempty" description:"Filter case list by status."`
	Severity  string `json:"severity,omitempty" description:"Filter case list by severity."`
	Component string `json:"component,omitempty" description:"Filter case list by component substring."`
	Query     string `json:"query,omitempty" description:"Search text for case list or reference search."`
	Topic     string `json:"topic,omitempty" description:"Reference topic slug for action reference."`
	Limit     int    `json:"limit,omitempty" description:"Max items to show, 1-100 (default 20)."`
}

// NewDebugResultsTool builds the read-only debug inspection tool.
func NewDebugResultsTool(root string) fantasy.AgentTool {
	return fantasy.NewAgentTool(DebugResultsToolName, debugResultsDescription, func(_ context.Context, p DebugResultsParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		svc := debugops.NewService(root)
		store := svc.Store()
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			action = "list"
		}
		limit := p.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > 100 {
			limit = 100
		}
		switch action {
		case "list", "cases":
			cases, err := store.ListCases(debugops.MaxCasesList)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			cases = debugops.FilterCases(cases, p.Status, p.Severity, p.Component, p.Query)
			if len(cases) == 0 {
				return fantasy.NewTextResponse("No matching debug cases yet. Create one with debug_case action new, or attach an analysis with debug_run action analyze/repro."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Debug cases (%d shown, newest first):\n", len(cases))
			for i, c := range cases {
				if i >= limit {
					fmt.Fprintf(&b, "… %d more case(s) omitted\n", len(cases)-limit)
					break
				}
				state := ""
				if c.RootCauseState != "" {
					state = " | root_cause=" + c.RootCauseState
				}
				verified := ""
				if c.Verified {
					verified = " | verified"
				}
				fmt.Fprintf(&b, "- %s | %s | %s [%s]%s | evidence=%d hypotheses=%d (open=%d) runs=%d | %s | sig=%s | %s\n",
					c.ID, c.Severity, c.Status, c.Language, state, c.Evidence, c.Hypotheses, c.OpenHypotheses, c.Runs, c.Title, c.Signature, c.UpdatedAt)
				if c.Component != "" {
					fmt.Fprintf(&b, "  component: %s%s\n", c.Component, verified)
				}
			}
			return fantasy.NewTextResponse(b.String()), nil
		case "show", "case":
			c, err := loadDebugCase(store, p.CaseID)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(truncateDebugText(formatDebugCaseBrief(store, c), 30000)), nil
		case "runs":
			caseID := strings.TrimSpace(p.CaseID)
			if strings.EqualFold(caseID, "latest") {
				if c, loadErr := store.LoadCase("latest"); loadErr == nil {
					caseID = c.ID
				}
			}
			runs, err := store.ListRuns(caseID, limit)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if len(runs) == 0 {
				return fantasy.NewTextResponse("No diagnostic runs recorded yet (or none for this case). Use debug_run to create one."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Debug runs (%d shown, newest first):\n", len(runs))
			for _, run := range runs {
				fmt.Fprintf(&b, "- %s | case=%s | %s | %s | %dms | %s\n", run.ID, run.CaseID, run.Kind, run.Status, run.DurationMS, truncateDebugText(run.Summary, 300))
			}
			return fantasy.NewTextResponse(b.String()), nil
		case "run":
			runID := strings.TrimSpace(p.RunID)
			if runID == "" {
				runID = "latest"
			}
			run, err := store.LoadRun(runID)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			var caseObj *debugops.Case
			if c, loadErr := store.LoadCase(run.CaseID); loadErr == nil {
				caseObj = c
			}
			return fantasy.NewTextResponse(truncateDebugText(debugops.RenderRunMarkdown(run, caseObj), 30000)), nil
		case "report":
			caseID := strings.TrimSpace(p.CaseID)
			if caseID == "" {
				caseID = "latest"
			}
			rendered, err := svc.Report(caseID, p.Format)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(truncateDebugText(rendered, 32000)), nil
		case "similar":
			if strings.TrimSpace(p.CaseID) == "" {
				return fantasy.NewTextErrorResponse("case_id is required for similar"), nil
			}
			cases, err := svc.SimilarCases(p.CaseID, limit)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if len(cases) == 0 {
				return fantasy.NewTextResponse("No other cases share this signature."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Cases sharing signature %s:\n", cases[0].Signature)
			for _, c := range cases {
				fmt.Fprintf(&b, "- %s | %s [%s] | %s | %s\n", c.ID, c.Severity, c.Status, c.Title, c.UpdatedAt)
			}
			return fantasy.NewTextResponse(b.String()), nil
		case "reference", "reference_list", "reference_show":
			if topic := strings.TrimSpace(p.Topic); topic != "" {
				t, ok := debugops.FindTopic(topic)
				if !ok {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown debug reference topic %q; use action reference with query to list topics", topic)), nil
				}
				return fantasy.NewTextResponse(formatDebugTopic(t)), nil
			}
			topics := debugops.SearchTopics(p.Query, limit)
			if len(topics) == 0 {
				return fantasy.NewTextResponse("No debugging reference topic matched that query. Try nil-deref, bounds, concurrency, deadlock, resource-leak, serialization, time, network, database, environment, frontend, build or test-failure."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Debug reference topics (%d):\n", len(topics))
			for _, t := range topics {
				fmt.Fprintf(&b, "- %s — %s [%s]: %s\n", t.ID, t.Title, t.Category, t.Summary)
			}
			b.WriteString("\nUse action reference with topic=<id> for symptoms, checks and experiments.\n")
			return fantasy.NewTextResponse(b.String()), nil
		case "dap_list":
			investigations := debugops.DAPInvestigations(root)
			if len(investigations) == 0 {
				return fantasy.NewTextResponse("No debug_investigate DAP investigations found under .atlas/debug. Start one with debug_investigate, then import it with debug_run action dap."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "DAP investigations (%d):\n", len(investigations))
			for i, inv := range investigations {
				if i >= limit {
					break
				}
				outcome := inv.Outcome
				if outcome == "" {
					outcome = "-"
				}
				fmt.Fprintf(&b, "- %s | %s | %s | outcome=%s | %s\n", inv.ID, inv.Status, inv.Title, outcome, inv.UpdatedAt)
			}
			b.WriteString("\nImport one with debug_run action dap investigation_id=<id>.\n")
			return fantasy.NewTextResponse(b.String()), nil
		default:
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q; use list, show, runs, run, report, similar, reference or dap_list", p.Action)), nil
		}
	})
}

func loadDebugCase(store *debugops.Store, id string) (*debugops.Case, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "latest"
	}
	return store.LoadCase(id)
}

func formatDebugCaseBrief(store *debugops.Store, c *debugops.Case) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Debug case %s: %s\n\n", c.ID, c.Title)
	fmt.Fprintf(&b, "- Signature: %s\n- Status: %s\n- Severity: %s\n", c.Signature, c.Status, c.Severity)
	if c.Language != "" {
		fmt.Fprintf(&b, "- Language: %s\n", c.Language)
	}
	if c.Component != "" {
		fmt.Fprintf(&b, "- Component: %s\n", c.Component)
	}
	if c.Revision != "" {
		fmt.Fprintf(&b, "- Revision: %s\n", c.Revision)
	}
	if c.RootCause != nil {
		state := "unconfirmed"
		if c.RootCause.Confirmed {
			state = "confirmed"
		}
		fmt.Fprintf(&b, "- Root cause: %s — %s\n", state, c.RootCause.Summary)
		if c.RootCause.File != "" {
			loc := c.RootCause.File
			if c.RootCause.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, c.RootCause.Line)
			}
			fmt.Fprintf(&b, "- Root cause location: %s\n", loc)
		}
	}
	if c.Verification != nil {
		fmt.Fprintf(&b, "- Verification: %s — %s\n", c.Verification.Status, c.Verification.Summary)
	}
	if c.DuplicateOf != "" {
		fmt.Fprintf(&b, "- Duplicate of: %s\n", c.DuplicateOf)
	}
	if len(c.Tags) > 0 {
		fmt.Fprintf(&b, "- Tags: %s\n", strings.Join(c.Tags, ", "))
	}
	b.WriteString("\n")
	if c.Summary != "" {
		b.WriteString("## Summary\n\n" + c.Summary + "\n\n")
	}
	if c.Expected != "" || c.Actual != "" || c.Trigger != "" || c.ReproCommand != "" {
		b.WriteString("## Symptom\n\n")
		if c.Expected != "" {
			b.WriteString("- Expected: " + c.Expected + "\n")
		}
		if c.Actual != "" {
			b.WriteString("- Actual: " + c.Actual + "\n")
		}
		if c.Trigger != "" {
			b.WriteString("- Trigger: " + c.Trigger + "\n")
		}
		if c.ReproCommand != "" {
			b.WriteString("- Reproduce: `" + c.ReproCommand + "`\n")
		}
		b.WriteString("\n")
	}
	if c.Error != "" {
		b.WriteString("## Error output (redacted)\n\n```\n" + truncateDebugText(c.Error, 4000) + "\n```\n\n")
	}
	if len(c.Hypotheses) > 0 {
		b.WriteString("## Hypotheses\n\n")
		for _, h := range c.Hypotheses {
			fmt.Fprintf(&b, "- %s [%s, confidence %d]: %s", h.ID, h.Status, h.Confidence, h.Statement)
			if len(h.EvidenceIDs) > 0 {
				fmt.Fprintf(&b, " (evidence: %s)", strings.Join(h.EvidenceIDs, ", "))
			}
			b.WriteString("\n")
			if h.Summary != "" {
				fmt.Fprintf(&b, "  - Verdict: %s\n", h.Summary)
			}
		}
		b.WriteString("\n")
	}
	if len(c.Evidence) > 0 {
		b.WriteString("## Evidence\n\n")
		for _, ev := range c.Evidence {
			fmt.Fprintf(&b, "- %s [%s] %s | sha256=%s", ev.ID, ev.Kind, ev.Summary, ev.SHA256)
			if ev.Artifact != "" {
				fmt.Fprintf(&b, " | artifact=%s", ev.Artifact)
			}
			if len(ev.HypothesisIDs) > 0 {
				fmt.Fprintf(&b, " | hypotheses=%s", strings.Join(ev.HypothesisIDs, ","))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(c.Runs) > 0 {
		fmt.Fprintf(&b, "## Runs (%d)\n\n", len(c.Runs))
		for _, id := range c.Runs {
			if run, err := store.LoadRun(id); err == nil {
				fmt.Fprintf(&b, "- %s | %s | %s | %s\n", run.ID, run.Kind, run.Status, truncateDebugText(run.Summary, 200))
			} else {
				fmt.Fprintf(&b, "- %s\n", id)
			}
		}
		b.WriteString("\n")
	}
	if len(c.Notes) > 0 {
		b.WriteString("## Notes\n\n")
		for _, note := range c.Notes {
			fmt.Fprintf(&b, "- %s\n", note)
		}
		b.WriteString("\n")
	}
	if len(c.Links.Commits) > 0 || len(c.Links.Files) > 0 || len(c.Links.InvestigationIDs) > 0 || len(c.Links.RelatedCases) > 0 {
		b.WriteString("## Links\n\n")
		if len(c.Links.Commits) > 0 {
			fmt.Fprintf(&b, "- Commits: %s\n", strings.Join(c.Links.Commits, ", "))
		}
		if len(c.Links.Files) > 0 {
			fmt.Fprintf(&b, "- Files: %s\n", strings.Join(c.Links.Files, ", "))
		}
		if len(c.Links.InvestigationIDs) > 0 {
			fmt.Fprintf(&b, "- DAP investigations: %s\n", strings.Join(c.Links.InvestigationIDs, ", "))
		}
		if len(c.Links.RelatedCases) > 0 {
			fmt.Fprintf(&b, "- Related cases: %s\n", strings.Join(c.Links.RelatedCases, ", "))
		}
		b.WriteString("\n")
	}
	b.WriteString("Use debug_results action report for the full Markdown/HTML report with evidence excerpts and run details.\n")
	return b.String()
}

func formatDebugTopic(t debugops.Topic) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (%s)\n\n%s\n\n", t.Title, t.ID, t.Summary)
	if len(t.Symptoms) > 0 {
		b.WriteString("## Symptoms\n\n")
		for _, s := range t.Symptoms {
			fmt.Fprintf(&b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	if len(t.Checks) > 0 {
		b.WriteString("## Checks\n\n")
		for _, s := range t.Checks {
			fmt.Fprintf(&b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	if len(t.Experiments) > 0 {
		b.WriteString("## Discriminating experiments\n\n")
		for _, s := range t.Experiments {
			fmt.Fprintf(&b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	if len(t.Pitfalls) > 0 {
		b.WriteString("## Pitfalls\n\n")
		for _, s := range t.Pitfalls {
			fmt.Fprintf(&b, "- %s\n", s)
		}
		b.WriteString("\n")
	}
	return b.String()
}
