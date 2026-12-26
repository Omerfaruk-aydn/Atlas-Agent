package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

const SecurityResultsToolName = "security_results"

//go:embed security_results.md
var securityResultsDescription string

// SecurityResultsParams selects a read-only view over persisted security state.
type SecurityResultsParams struct {
	Action      string `json:"action,omitempty" description:"list (default), findings, diff, report, assets, coverage, templates, plans, plan, notifications, triage, program, traffic, scripts, opplan, chains or auditlog."`
	RunID       string `json:"run_id,omitempty" description:"Run id or latest for findings/report; optional goal for opplan on first build."`
	BaseRunID   string `json:"base_run_id,omitempty" description:"Baseline run for diff; defaults to the previous run."`
	TargetRunID string `json:"target_run_id,omitempty" description:"Target run for diff; defaults to latest."`
	PlanID      string `json:"plan_id,omitempty" description:"Plan id for action plan."`
	Format      string `json:"format,omitempty" description:"Report format: md (default), json, sarif, html, bounty (Markdown) or bounty-html."`
	Limit       int    `json:"limit,omitempty" description:"Max runs/findings/assets/plans to show, 1-50."`
	Status      string `json:"status,omitempty" description:"Filter triage records by status (unconfirmed, confirmed, rejected, duplicate, fixed)."`
	TrafficID   string `json:"traffic_id,omitempty" description:"Traffic log id for action traffic; omit to list logs."`
}

const maxSecurityToolReportRunes = 30_000

// NewSecurityResultsTool builds the read-only results/diff/report tool.
func NewSecurityResultsTool(root string) fantasy.AgentTool {
	return fantasy.NewAgentTool(SecurityResultsToolName, securityResultsDescription, func(_ context.Context, p SecurityResultsParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		store := secops.NewStore(root)
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			action = "list"
		}
		limit := p.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > 50 {
			limit = 50
		}
		switch action {
		case "list", "runs":
			runs, err := store.ListRuns(limit)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if len(runs) == 0 {
				return fantasy.NewTextResponse("No security runs recorded yet. Authorize a target with security_scope, then use security_run."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Security runs (%d shown, newest first):\n", len(runs))
			for _, run := range runs {
				sev := formatSeverityCounts(run.BySeverity)
				fmt.Fprintf(&b, "- %s | %s | %s | %s | findings=%d%s | started=%s\n",
					run.ID, run.Adapter, run.Target, run.Status, run.Findings, sev, run.StartedAt.UTC().Format("2006-01-02T15:04:05Z"))
				if run.Error != "" {
					fmt.Fprintf(&b, "  error: %s\n", truncateSecurityText(run.Error, 300))
				}
				if run.Summary != "" {
					fmt.Fprintf(&b, "  %s\n", truncateSecurityText(run.Summary, 300))
				}
			}
			return fantasy.NewTextResponse(b.String()), nil
		case "findings", "get":
			id := strings.TrimSpace(p.RunID)
			if id == "" {
				id = "latest"
			}
			run, err := store.LoadRun(id)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			views, viewErr := store.ViewFindings(run)
			if viewErr != nil {
				return fantasy.NewTextErrorResponse(viewErr.Error()), nil
			}
			return fantasy.NewTextResponse(formatSecurityViews(run, views, limit)), nil
		case "diff", "compare":
			return securityDiffResult(store, p)
		case "report":
			id := strings.TrimSpace(p.RunID)
			if id == "" {
				id = "latest"
			}
			run, err := store.LoadRun(id)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			var rendered string
			if format := strings.ToLower(strings.TrimSpace(p.Format)); format == "bounty" || format == "bounty-html" {
				program, programErr := store.LoadProgram()
				if programErr != nil {
					return fantasy.NewTextErrorResponse(programErr.Error()), nil
				}
				records, triageErr := store.LoadTriage()
				if triageErr != nil {
					return fantasy.NewTextErrorResponse(triageErr.Error()), nil
				}
				if format == "bounty" {
					rendered = secops.RenderBountyMarkdown(run, program, records)
				} else {
					rendered, err = secops.RenderBountyHTML(run, program, records)
				}
			} else {
				rendered, err = renderSecurityReport(run, p.Format)
			}
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if len([]rune(rendered)) > maxSecurityToolReportRunes {
				rendered = truncateSecurityText(rendered, maxSecurityToolReportRunes) + "\n[Report truncated; narrow the limit or use security_results findings for specific records.]"
			}
			return fantasy.NewTextResponse(rendered), nil
		case "assets", "graph":
			graph, err := store.LoadGraph()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			assetLimit := p.Limit
			if assetLimit <= 0 {
				assetLimit = 40
			}
			return fantasy.NewTextResponse(secops.RenderGraphMarkdown(graph, assetLimit)), nil
		case "coverage":
			report, err := secops.NewService(root).Coverage()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderCoverageMarkdown(report)), nil
		case "templates":
			templates, err := secops.NewService(root).Templates()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Native templates (%d):\n", len(templates))
			shown := len(templates)
			if limit < shown {
				shown = limit
			}
			for _, tpl := range templates[:shown] {
				source := tpl.Source
				if tpl.Path != "" {
					source += ":" + tpl.Path
				}
				fmt.Fprintf(&b, "- %s [%s] (%s) %s", tpl.ID, tpl.Severity, source, tpl.Name)
				if len(tpl.Tags) > 0 {
					fmt.Fprintf(&b, " — tags: %s", strings.Join(tpl.Tags, ", "))
				}
				b.WriteString("\n")
			}
			if shown < len(templates) {
				fmt.Fprintf(&b, "... and %d more; raise limit.\n", len(templates)-shown)
			}
			b.WriteString("Run them with adapter templates, optionally filtering by severity, tags or templates (ids or workspace .yaml paths).\n")
			return fantasy.NewTextResponse(b.String()), nil
		case "plans":
			plans, err := store.ListPlans(limit)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if len(plans) == 0 {
				return fantasy.NewTextResponse("No security plans recorded yet. Use security_run with a preset (web, recon, network, content, full) to create one."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Security plans (%d shown, newest first):\n", len(plans))
			for _, plan := range plans {
				completed := 0
				for _, step := range plan.Steps {
					if step.Status == secops.StepCompleted {
						completed++
					}
				}
				fmt.Fprintf(&b, "- %s | %s | %s | %s | steps=%d/%d | created=%s\n",
					plan.ID, plan.Preset, plan.Target, plan.Status, completed, len(plan.Steps), plan.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"))
			}
			return fantasy.NewTextResponse(b.String()), nil
		case "plan":
			plan, err := store.LoadPlan(strings.TrimSpace(p.PlanID))
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderPlanMarkdown(plan)), nil
		case "notifications", "integrations":
			cfg, err := store.LoadIntegrations()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			data, marshalErr := json.MarshalIndent(cfg.Sanitized(), "", "  ")
			if marshalErr != nil {
				return fantasy.ToolResponse{}, marshalErr
			}
			return fantasy.NewTextResponse(string(data)), nil
		case "triage":
			records, err := store.ListTriage()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			filter := strings.ToLower(strings.TrimSpace(p.Status))
			if filter != "" {
				if _, statusErr := secops.ParseTriageStatus(filter); statusErr != nil {
					return fantasy.NewTextErrorResponse(statusErr.Error()), nil
				}
			}
			filtered := make([]secops.TriageRecord, 0, len(records))
			for _, record := range records {
				if filter != "" && string(record.Status) != filter {
					continue
				}
				filtered = append(filtered, record)
			}
			if len(filtered) == 0 {
				return fantasy.NewTextResponse("No triage records match. Triage a finding with security_run action triage (status, CVSS, impact, steps) or validate it with security_run action validate."), nil
			}
			if limit < len(filtered) {
				filtered = filtered[:limit]
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Triage records (%d):\n", len(filtered))
			for _, record := range filtered {
				cvss := ""
				if record.CVSS != "" {
					cvss = fmt.Sprintf(" cvss=%.1f(%s)", record.CVSSScore, record.CVSSRating)
				}
				fmt.Fprintf(&b, "- %s | %s | [%s] %s | %s | run=%s | validations=%d%s\n",
					record.Key, record.Status, strings.ToUpper(string(record.Severity)), record.Title, record.Target, record.RunID, len(record.Validations), cvss)
				if record.Template != "" {
					fmt.Fprintf(&b, "  template: %s\n", record.Template)
				}
				if len(record.CWE) > 0 {
					fmt.Fprintf(&b, "  cwe: %s\n", strings.Join(record.CWE, ", "))
				}
				if len(record.Validations) > 0 {
					last := record.Validations[len(record.Validations)-1]
					fmt.Fprintf(&b, "  last validation: %s (%s, %s) evidence=%s sha256=%s\n", last.Status, last.Kind, last.At.UTC().Format("2006-01-02T15:04:05Z"), last.EvidenceID, last.SHA256)
				}
			}
			return fantasy.NewTextResponse(b.String()), nil
		case "program":
			program, err := store.LoadProgram()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			scope, scopeErr := store.LoadScope()
			if scopeErr != nil {
				return fantasy.NewTextErrorResponse(scopeErr.Error()), nil
			}
			data, marshalErr := json.MarshalIndent(map[string]any{
				"program": program, "program_file": store.ProgramPath(),
				"scope": scope, "scope_in_sync": scopesMatch(scope, program),
			}, "", "  ")
			if marshalErr != nil {
				return fantasy.ToolResponse{}, marshalErr
			}
			return fantasy.NewTextResponse(string(data)), nil
		case "traffic":
			if id := strings.TrimSpace(p.TrafficID); id != "" {
				log, err := store.LoadTrafficLog(id)
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return fantasy.NewTextResponse(secops.RenderTrafficLogMarkdown(log, limit)), nil
			}
			logs, err := store.ListTrafficLogs(limit)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if len(logs) == 0 {
				return fantasy.NewTextResponse("No traffic logs recorded yet. Start the local recording proxy with `atlas security proxy` (CLI) or use the browser/script adapters which record traffic through the same proxy."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Traffic logs (%d, newest first):\n", len(logs))
			for _, log := range logs {
				fmt.Fprintf(&b, "- %s | listen=%s | requests=%d | blocked=%d | started=%s\n", log.ID, log.Listen, log.Requests, log.Blocked, log.StartedAt.UTC().Format("2006-01-02T15:04:05Z"))
			}
			b.WriteString("Use action traffic with traffic_id to read one log.\n")
			return fantasy.NewTextResponse(b.String()), nil
		case "scripts":
			scripts, err := store.ListScripts()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if len(scripts) == 0 {
				return fantasy.NewTextResponse("No workspace security scripts yet. Save one with security_scope action script_save (name + content, .py/.js/.ps1/.sh), then run it with security_run adapter script and script: <name>."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Workspace scripts in %s (%d):\n", store.ScriptsDir(), len(scripts))
			for _, script := range scripts {
				fmt.Fprintf(&b, "- %s | %d bytes | %s | sha256=%s\n", script.Name, script.Size, script.Interpreter, script.SHA256[:min(16, len(script.SHA256))])
			}
			return fantasy.NewTextResponse(b.String()), nil
		case "opplan":
			if _, err := store.EnsureOpplan(strings.TrimSpace(p.RunID)); err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			plan, err := store.RefreshOpplan()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderOpplanMarkdown(plan)), nil
		case "chains", "chain":
			graph, err := store.BuildChainGraph()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderChainGraphMarkdown(graph)), nil
		case "auditlog", "audit":
			events, err := store.ListAudit(limit)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderAuditLog(events)), nil
		default:
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q (use list, findings, diff, report, assets, coverage, templates, plans, plan, notifications, triage, program, traffic, scripts, opplan, chains or auditlog)", p.Action)), nil
		}
	})
}

func formatSeverityCounts(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(counts))
	for _, severity := range []string{"critical", "high", "medium", "low", "info"} {
		if n := counts[severity]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s:%d", severity, n))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func formatSecurityRun(run secops.Run, limit int) string {
	views := make([]secops.FindingView, 0, len(run.Findings))
	for _, finding := range run.Findings {
		views = append(views, secops.FindingView{Finding: finding, Key: secops.FindingKey(run.Target, finding)})
	}
	return formatSecurityViews(run, views, limit)
}

func formatSecurityViews(run secops.Run, views []secops.FindingView, limit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "run: %s\nadapter: %s\ntarget: %s\nstatus: %s\n", run.ID, run.Adapter, run.Target, run.Status)
	if run.DurationMS > 0 {
		fmt.Fprintf(&b, "duration_ms: %d\n", run.DurationMS)
	}
	if run.Error != "" {
		fmt.Fprintf(&b, "error: %s\n", truncateSecurityText(run.Error, 500))
	}
	if run.Summary != "" {
		fmt.Fprintf(&b, "summary: %s\n", truncateSecurityText(run.Summary, 500))
	}
	if len(run.Artifacts) > 0 {
		fmt.Fprintf(&b, "artifacts: %d\n", len(run.Artifacts))
		for _, artifact := range run.Artifacts {
			fmt.Fprintf(&b, "- %s %s sha256=%s size=%d\n", artifact.Kind, artifact.Path, artifact.SHA256, artifact.Size)
		}
	}
	if len(views) == 0 {
		b.WriteString("\nfindings: none\n")
		return b.String()
	}
	shown := min(len(views), limit)
	fmt.Fprintf(&b, "\nfindings: %d shown of %d (observations start unconfirmed; confirm with security_run action validate or triage)\n", shown, len(views))
	evidence := make(map[string]secops.Evidence, len(run.Evidence))
	for _, ev := range run.Evidence {
		evidence[ev.ID] = ev
	}
	for _, view := range views[:shown] {
		f := view.Finding
		fmt.Fprintf(&b, "- %s [%s] %s (%s) | tool=%s template=%s | %s\n",
			view.Key, strings.ToUpper(string(view.EffectiveSeverity())), f.Title, view.EffectiveStatus(), f.Tool, f.TemplateOrTitle(), f.MatchedAtOrTarget())
		if view.Triage != nil {
			if view.Triage.CVSS != "" {
				fmt.Fprintf(&b, "  cvss: %s (%.1f %s)\n", view.Triage.CVSS, view.Triage.CVSSScore, view.Triage.CVSSRating)
			}
			if view.Triage.Impact != "" {
				fmt.Fprintf(&b, "  impact: %s\n", truncateSecurityText(view.Triage.Impact, 400))
			}
			if view.Triage.ProofOfConcept != "" {
				fmt.Fprintf(&b, "  poc: %s\n", truncateSecurityText(view.Triage.ProofOfConcept, 400))
			}
			if len(view.Triage.Validations) > 0 {
				last := view.Triage.Validations[len(view.Triage.Validations)-1]
				fmt.Fprintf(&b, "  last validation: %s (%s) — %s\n", last.Status, last.Kind, truncateSecurityText(last.Summary, 300))
			}
		}
		if f.Description != "" {
			fmt.Fprintf(&b, "  %s\n", truncateSecurityText(f.Description, 600))
		}
		if f.Remediation != "" {
			fmt.Fprintf(&b, "  remediation: %s\n", truncateSecurityText(f.Remediation, 400))
		}
		if len(f.CWE) > 0 {
			fmt.Fprintf(&b, "  cwe: %s\n", strings.Join(f.CWE, ", "))
		}
		if len(f.CVE) > 0 {
			fmt.Fprintf(&b, "  cve: %s\n", strings.Join(f.CVE, ", "))
		}
		for _, eid := range f.EvidenceIDs {
			ev, ok := evidence[eid]
			if !ok {
				continue
			}
			fmt.Fprintf(&b, "  evidence %s sha256=%s kind=%s: %s\n", ev.ID, ev.SHA256, ev.Kind, truncateSecurityText(ev.Summary, 200))
			excerpt := strings.ReplaceAll(truncateSecurityText(ev.Excerpt, 700), "\n", "\n    ")
			fmt.Fprintf(&b, "    %s\n", excerpt)
		}
	}
	if len(views) > shown {
		fmt.Fprintf(&b, "... and %d more finding(s); raise limit or request a report.\n", len(views)-shown)
	}
	return b.String()
}

func securityDiffResult(store *secops.Store, p SecurityResultsParams) (fantasy.ToolResponse, error) {
	targetID := strings.TrimSpace(p.TargetRunID)
	if targetID == "" {
		targetID = "latest"
	}
	target, err := store.LoadRun(targetID)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	baseID := strings.TrimSpace(p.BaseRunID)
	if baseID == "" {
		runs, listErr := store.ListRuns(10)
		if listErr != nil {
			return fantasy.NewTextErrorResponse(listErr.Error()), nil
		}
		for _, summary := range runs {
			if summary.ID != target.ID {
				baseID = summary.ID
				break
			}
		}
		if baseID == "" {
			return fantasy.NewTextErrorResponse("need at least two security runs to diff; pass base_run_id once another run exists"), nil
		}
	}
	base, err := store.LoadRun(baseID)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	return fantasy.NewTextResponse(secops.RenderDiffMarkdown(secops.DiffRuns(base, target))), nil
}

func renderSecurityReport(run secops.Run, format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "md", "markdown", "text":
		return secops.RenderMarkdown(run), nil
	case "json":
		data, err := secops.RenderJSON(run)
		if err != nil {
			return "", err
		}
		return string(data), nil
	case "sarif":
		data, err := secops.RenderSARIF(run)
		if err != nil {
			return "", err
		}
		return string(data), nil
	case "html":
		return secops.RenderHTML(run), nil
	default:
		return "", fmt.Errorf("unknown report format %q (use md, json, sarif or html; use the CLI/server for PDF)", format)
	}
}

func truncateSecurityText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}
