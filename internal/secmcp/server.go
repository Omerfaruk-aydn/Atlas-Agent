// Package secmcp exposes Atlas's native security operations core over the
// Model Context Protocol so external agents (Claude Code, Codex and other MCP
// clients) can use the same scope-gated, evidence-backed tools as ATLAS.
package secmcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options configures the security MCP server.
type Options struct {
	// Root is the workspace whose .atlas/security state is used.
	Root string
	// AllowWrite permits scope mutations. Runs are still scope-gated and
	// require active=true plus allow_active for active adapters.
	AllowWrite bool
	// Version is reported as the server implementation version.
	Version string
}

// Server is an MCP server over one workspace's security operations.
type Server struct {
	root       string
	allowWrite bool
	mcp        *mcp.Server
}

// New builds the security MCP server and registers its tools.
func New(opts Options) *Server {
	ver := opts.Version
	if ver == "" {
		ver = version.Version
	}
	s := &Server{root: opts.Root, allowWrite: opts.AllowWrite}
	instructions := "Scope-gated, evidence-backed security operations for one workspace. All targets must be added to the workspace security scope first; active adapters require allow_active on the scope and active=true on the run. Findings are unconfirmed observations until independently validated."
	if !opts.AllowWrite {
		instructions += " This server is read-only for scope configuration: security_scope mutations are disabled until it is started with --allow-write."
	}
	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name:    "atlas-security",
		Title:   "ATLAS Security",
		Version: ver,
	}, &mcp.ServerOptions{Instructions: instructions})
	s.registerTools()
	return s
}

// Run serves MCP on transport until the client disconnects or ctx ends.
func (s *Server) Run(ctx context.Context, transport mcp.Transport) error {
	return s.mcp.Run(ctx, transport)
}

func (s *Server) service() *secops.Service {
	return secops.NewService(s.root)
}

type errorPayload struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func success(v any) (*mcp.CallToolResult, any, error) {
	if text, ok := v.(string); ok {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return failure(err)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: v,
	}, nil, nil
}

func failure(err error) (*mcp.CallToolResult, any, error) {
	if err == nil {
		err = fmt.Errorf("unknown error")
	}
	payload := errorPayload{Error: err.Error(), Code: classifyError(err)}
	encoded, _ := json.Marshal(payload)
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: payload,
	}, nil, nil
}

func classifyError(err error) string {
	switch {
	case err == nil:
		return "failed"
	case strings.Contains(err.Error(), "not found"):
		return "not_found"
	case strings.Contains(err.Error(), "not running"):
		return "not_running"
	case strings.Contains(err.Error(), "allow-write"):
		return "write_disabled"
	case strings.Contains(err.Error(), "outside the authorized scope"), strings.Contains(err.Error(), "no authorized targets"):
		return "out_of_scope"
	case strings.Contains(err.Error(), "not installed"):
		return "tool_missing"
	case strings.Contains(err.Error(), "requires active"), strings.Contains(err.Error(), "allow_active"):
		return "active_required"
	}
	return "invalid_request"
}

func readOnlyAnnotations(title string) *mcp.ToolAnnotations {
	falseVal := false
	return &mcp.ToolAnnotations{
		Title: title, ReadOnlyHint: true, DestructiveHint: &falseVal, IdempotentHint: true, OpenWorldHint: &falseVal,
	}
}

func actionAnnotations(title string, readOnly, openWorld bool) *mcp.ToolAnnotations {
	falseVal := false
	annotations := &mcp.ToolAnnotations{Title: title, ReadOnlyHint: readOnly, DestructiveHint: &falseVal, OpenWorldHint: &openWorld}
	annotations.IdempotentHint = readOnly
	return annotations
}

// --- security_scope ---

type ScopeInput struct {
	Action         string   `json:"action,omitempty" jsonschema:"show (default), add, remove, set, clear, exclude_add or exclude_remove."`
	Targets        []string `json:"targets,omitempty" jsonschema:"Hosts, domains, wildcards, IPs, CIDRs or URLs for add/remove/set or exclude_add/exclude_remove."`
	Excludes       []string `json:"excludes,omitempty" jsonschema:"Out-of-scope targets excluded even when a broader target or wildcard matches (exclude_add/exclude_remove)."`
	AllowActive    *bool    `json:"allow_active,omitempty" jsonschema:"Allow active requests for in-scope targets."`
	RateLimit      *int     `json:"rate_limit,omitempty" jsonschema:"Requests per second cap, 0-1000."`
	TimeoutSeconds *int     `json:"timeout_seconds,omitempty" jsonschema:"Run timeout seconds, 5-1800."`
	Note           *string  `json:"note,omitempty" jsonschema:"Authorization reference for this scope."`
}

func (s *Server) registerScopeTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "security_scope",
		Description: "Show or update the workspace's authorized security-testing scope (.atlas/security/scope.json). " +
			"Targets may be hosts, domains, wildcards, IPs, CIDRs or URLs. allow_active separately authorizes active requests. " +
			"Only configure targets you own or are explicitly authorized to test.",
		Annotations: actionAnnotations("Manage authorized security scope", false, false),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in ScopeInput) (*mcp.CallToolResult, any, error) {
		store := secops.NewStore(s.root)
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if action == "" {
			action = "show"
		}
		switch action {
		case "show", "list", "add", "remove", "set", "clear", "exclude_add", "exclude_remove":
		default:
			return failure(fmt.Errorf("unknown action %q (use show, add, remove, set, clear, exclude_add or exclude_remove)", in.Action))
		}
		if action != "show" && action != "list" && !s.allowWrite {
			return failure(fmt.Errorf("security scope changes require the MCP server to be started with --allow-write"))
		}
		scope, err := store.LoadScope()
		if err != nil {
			return failure(err)
		}
		changed := false
		switch action {
		case "add":
			if len(in.Targets) == 0 {
				return failure(fmt.Errorf("targets is required for add"))
			}
			for _, target := range in.Targets {
				added, addErr := scope.Add(target)
				if addErr != nil {
					return failure(addErr)
				}
				changed = changed || added
			}
		case "remove":
			if len(in.Targets) == 0 {
				return failure(fmt.Errorf("targets is required for remove"))
			}
			for _, target := range in.Targets {
				removed, removeErr := scope.Remove(target)
				if removeErr != nil {
					return failure(removeErr)
				}
				changed = changed || removed
			}
		case "set":
			scope.Targets = append([]string{}, in.Targets...)
			changed = true
		case "clear":
			scope.Targets = []string{}
			scope.Exclude = nil
			scope.AllowActive = false
			changed = true
		case "exclude_add":
			excludes := append(append([]string{}, in.Excludes...), in.Targets...)
			if len(excludes) == 0 {
				return failure(fmt.Errorf("excludes or targets is required for exclude_add"))
			}
			for _, target := range excludes {
				added, addErr := scope.AddExclude(target)
				if addErr != nil {
					return failure(addErr)
				}
				changed = changed || added
			}
		case "exclude_remove":
			excludes := append(append([]string{}, in.Excludes...), in.Targets...)
			if len(excludes) == 0 {
				return failure(fmt.Errorf("excludes or targets is required for exclude_remove"))
			}
			for _, target := range excludes {
				removed, removeErr := scope.RemoveExclude(target)
				if removeErr != nil {
					return failure(removeErr)
				}
				changed = changed || removed
			}
		}
		if action != "show" && action != "list" {
			if in.AllowActive != nil {
				scope.AllowActive = *in.AllowActive
				changed = true
			}
			if in.RateLimit != nil {
				scope.RateLimit = *in.RateLimit
				changed = true
			}
			if in.TimeoutSeconds != nil {
				scope.TimeoutSeconds = *in.TimeoutSeconds
				changed = true
			}
			if in.Note != nil {
				scope.Note = strings.TrimSpace(*in.Note)
				changed = true
			}
			if changed || action == "set" || action == "clear" {
				if err := store.SaveScope(scope); err != nil {
					return failure(err)
				}
			}
		}
		return success(map[string]any{
			"targets": scope.Targets, "exclude": scope.Exclude, "allow_active": scope.AllowActive, "rate_limit": scope.RateLimit,
			"timeout_seconds": scope.TimeoutSeconds, "note": scope.Note, "changed": changed,
			"scope_file": store.ScopePath(),
		})
	})
}

// --- security_run ---

type RunInput struct {
	Adapter            string            `json:"adapter,omitempty" jsonschema:"Adapter id: web, templates, crawl, ports, dns, browser, script, nuclei, nmap, ffuf, gobuster, httpx, katana, subfinder, whatweb or nikto."`
	Preset             string            `json:"preset,omitempty" jsonschema:"Optional plan preset (web, recon, network, content, full). Takes precedence over adapter."`
	Target             string            `json:"target" jsonschema:"In-scope host or URL."`
	Active             bool              `json:"active,omitempty" jsonschema:"Confirm active requests; needs allow_active on the scope."`
	Severity           []string          `json:"severity,omitempty" jsonschema:"Severity filter for nuclei/templates."`
	Tags               []string          `json:"tags,omitempty" jsonschema:"Tag filter for nuclei/templates."`
	Templates          []string          `json:"templates,omitempty" jsonschema:"Template ids or workspace-relative YAML paths (max 16)."`
	Wordlist           string            `json:"wordlist,omitempty" jsonschema:"Workspace-relative wordlist for ffuf/gobuster."`
	Ports              string            `json:"ports,omitempty" jsonschema:"Port expression for nmap/native ports."`
	Headers            map[string]string `json:"headers,omitempty" jsonschema:"Extra request headers for web/templates/crawl/browser; redacted in persisted records."`
	Cookies            string            `json:"cookies,omitempty" jsonschema:"Extra Cookie header for web/templates/crawl/browser; redacted in persisted records."`
	MaxDurationSeconds int               `json:"max_duration_seconds,omitempty" jsonschema:"Timeout seconds, 5-1800."`
	RateLimit          int               `json:"rate_limit,omitempty" jsonschema:"Requests per second cap, 0-1000."`
	Note               string            `json:"note,omitempty" jsonschema:"Purpose of this run."`
	Strict             bool              `json:"strict,omitempty" jsonschema:"For plans: fail instead of skipping missing external tools."`
	Script             string            `json:"script,omitempty" jsonschema:"script adapter: workspace script name with extension from .atlas/security/scripts."`
	ScriptArgs         []string          `json:"script_args,omitempty" jsonschema:"script adapter: arguments (max 16)."`
	BrowserScript      string            `json:"browser_script,omitempty" jsonschema:"browser adapter: JavaScript evaluated in the page, or file:<script name>."`
	WaitMS             int               `json:"wait_ms,omitempty" jsonschema:"browser adapter: settle delay after navigation in ms (0-15000)."`
	Vars               map[string]string `json:"vars,omitempty" jsonschema:"templates adapter: extra {{name}} variables (max 32)."`
}

func (s *Server) registerRunTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "security_run",
		Description: "Run one native security adapter, or a resumable multi-adapter preset when preset is set, against an in-scope target. " +
			"Scope, allow_active, active=true, tool availability and bounds are enforced by the core. Findings are persisted with hashed, redacted evidence and remain unconfirmed until independently validated.",
		Annotations: actionAnnotations("Run authorized security checks", false, true),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in RunInput) (*mcp.CallToolResult, any, error) {
		req := secops.Request{
			Adapter: in.Adapter, Target: in.Target, Active: in.Active, Severity: in.Severity, Tags: in.Tags,
			Templates: in.Templates, Wordlist: in.Wordlist, Ports: in.Ports, Headers: in.Headers, Cookies: in.Cookies,
			MaxDurationSeconds: in.MaxDurationSeconds, RateLimit: in.RateLimit, Note: in.Note,
			Script: in.Script, ScriptArgs: in.ScriptArgs, BrowserScript: in.BrowserScript, WaitMS: in.WaitMS, Vars: in.Vars,
		}
		svc := s.service()
		if preset := strings.TrimSpace(in.Preset); preset != "" {
			plan, err := svc.CreatePlan(secops.PlanRequest{Preset: preset, Request: req, Strict: in.Strict})
			if err != nil {
				return failure(err)
			}
			plan, err = svc.RunPlan(ctx, plan.ID)
			if err != nil {
				return failure(err)
			}
			return success(plan)
		}
		if strings.TrimSpace(in.Adapter) == "" {
			return failure(fmt.Errorf("adapter or preset is required"))
		}
		run, err := svc.Run(ctx, req)
		if err != nil {
			return failure(err)
		}
		return success(run)
	})
}

// --- security_results ---

type ResultsInput struct {
	Action      string `json:"action,omitempty" jsonschema:"list (default), findings, diff, report, assets, coverage, templates, plans, plan, notifications, triage, program, traffic or scripts."`
	RunID       string `json:"run_id,omitempty" jsonschema:"Run id or latest for findings/report."`
	BaseRunID   string `json:"base_run_id,omitempty" jsonschema:"Baseline run id for diff."`
	TargetRunID string `json:"target_run_id,omitempty" jsonschema:"Target run id for diff; defaults to latest."`
	PlanID      string `json:"plan_id,omitempty" jsonschema:"Plan id for plan."`
	Format      string `json:"format,omitempty" jsonschema:"Report format: md (default), json, sarif, html, pdf (base64), bounty or bounty-html."`
	Limit       int    `json:"limit,omitempty" jsonschema:"Maximum items to show, 1-100."`
	Status      string `json:"status,omitempty" jsonschema:"Filter triage records by status."`
	TrafficID   string `json:"traffic_id,omitempty" jsonschema:"Traffic log id for action traffic; omit to list logs."`
}

func (s *Server) registerResultsTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "security_results",
		Description: "Read persisted security runs, findings/evidence, retest diffs, reports (md/json/sarif/html/pdf), the workspace asset graph, adapter coverage, native templates and plans. Read-only.",
		Annotations: readOnlyAnnotations("Read security results"),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in ResultsInput) (*mcp.CallToolResult, any, error) {
		store := secops.NewStore(s.root)
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if action == "" {
			action = "list"
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > 100 {
			limit = 100
		}
		switch action {
		case "list", "runs":
			runs, err := store.ListRuns(limit)
			if err != nil {
				return failure(err)
			}
			return success(runs)
		case "findings", "get":
			id := strings.TrimSpace(in.RunID)
			if id == "" {
				id = "latest"
			}
			run, err := store.LoadRun(id)
			if err != nil {
				return failure(err)
			}
			views, err := store.ViewFindings(run)
			if err != nil {
				return failure(err)
			}
			return success(map[string]any{"run": run, "findings": views})
		case "diff", "compare":
			baseID, targetID := strings.TrimSpace(in.BaseRunID), strings.TrimSpace(in.TargetRunID)
			if targetID == "" {
				targetID = "latest"
			}
			target, err := store.LoadRun(targetID)
			if err != nil {
				return failure(err)
			}
			if baseID == "" {
				runs, listErr := store.ListRuns(10)
				if listErr != nil {
					return failure(listErr)
				}
				for _, summary := range runs {
					if summary.ID != target.ID {
						baseID = summary.ID
						break
					}
				}
			}
			if baseID == "" {
				return failure(fmt.Errorf("need two runs to diff"))
			}
			base, err := store.LoadRun(baseID)
			if err != nil {
				return failure(err)
			}
			return success(secops.DiffRuns(base, target))
		case "report":
			id := strings.TrimSpace(in.RunID)
			if id == "" {
				id = "latest"
			}
			run, err := store.LoadRun(id)
			if err != nil {
				return failure(err)
			}
			switch strings.ToLower(strings.TrimSpace(in.Format)) {
			case "", "md", "markdown", "text":
				return success(secops.RenderMarkdown(run))
			case "json":
				data, err := secops.RenderJSON(run)
				if err != nil {
					return failure(err)
				}
				return success(string(data))
			case "sarif":
				data, err := secops.RenderSARIF(run)
				if err != nil {
					return failure(err)
				}
				return success(string(data))
			case "html":
				return success(secops.RenderHTML(run))
			case "pdf":
				data, err := secops.RenderPDF(run)
				if err != nil {
					return failure(err)
				}
				return success(map[string]any{"format": "pdf", "base64": base64.StdEncoding.EncodeToString(data), "bytes": len(data)})
			case "bounty", "bounty-html":
				program, err := store.LoadProgram()
				if err != nil {
					return failure(err)
				}
				records, err := store.LoadTriage()
				if err != nil {
					return failure(err)
				}
				if strings.EqualFold(strings.TrimSpace(in.Format), "bounty") {
					return success(secops.RenderBountyMarkdown(run, program, records))
				}
				rendered, err := secops.RenderBountyHTML(run, program, records)
				if err != nil {
					return failure(err)
				}
				return success(rendered)
			default:
				return failure(fmt.Errorf("unknown report format %q (use md, json, sarif, html, pdf, bounty or bounty-html)", in.Format))
			}
		case "assets", "graph":
			graph, err := store.LoadGraph()
			if err != nil {
				return failure(err)
			}
			return success(map[string]any{
				"assets": graph.Assets, "edges": graph.Edges, "processed_runs": graph.ProcessedRuns, "updated_at": graph.UpdatedAt,
			})
		case "coverage":
			report, err := s.service().Coverage()
			if err != nil {
				return failure(err)
			}
			return success(report)
		case "templates":
			templates, err := s.service().Templates()
			if err != nil {
				return failure(err)
			}
			return success(templates)
		case "plans":
			plans, err := store.ListPlans(limit)
			if err != nil {
				return failure(err)
			}
			return success(plans)
		case "plan":
			plan, err := store.LoadPlan(strings.TrimSpace(in.PlanID))
			if err != nil {
				return failure(err)
			}
			return success(plan)
		case "notifications", "integrations":
			cfg, err := store.LoadIntegrations()
			if err != nil {
				return failure(err)
			}
			return success(cfg.Sanitized())
		case "triage":
			records, err := store.ListTriage()
			if err != nil {
				return failure(err)
			}
			filter := strings.ToLower(strings.TrimSpace(in.Status))
			if filter != "" {
				if _, statusErr := secops.ParseTriageStatus(filter); statusErr != nil {
					return failure(statusErr)
				}
			}
			filtered := make([]secops.TriageRecord, 0, len(records))
			for _, record := range records {
				if filter != "" && string(record.Status) != filter {
					continue
				}
				filtered = append(filtered, record)
			}
			if len(filtered) > limit {
				filtered = filtered[:limit]
			}
			return success(filtered)
		case "program":
			program, err := store.LoadProgram()
			if err != nil {
				return failure(err)
			}
			scope, err := store.LoadScope()
			if err != nil {
				return failure(err)
			}
			return success(map[string]any{"program": program, "scope": scope, "program_file": store.ProgramPath()})
		case "traffic":
			if id := strings.TrimSpace(in.TrafficID); id != "" {
				log, err := store.LoadTrafficLog(id)
				if err != nil {
					return failure(err)
				}
				return success(log)
			}
			logs, err := store.ListTrafficLogs(limit)
			if err != nil {
				return failure(err)
			}
			return success(logs)
		case "scripts":
			scripts, err := store.ListScripts()
			if err != nil {
				return failure(err)
			}
			return success(map[string]any{"directory": store.ScriptsDir(), "scripts": scripts})
		default:
			return failure(fmt.Errorf("unknown action %q (use list, findings, diff, report, assets, coverage, templates, plans, plan, notifications, triage, program, traffic or scripts)", in.Action))
		}
	})
}

// --- security_reference ---

type ReferenceInput struct {
	Action string `json:"action,omitempty" jsonschema:"search (default), list or read."`
	Query  string `json:"query,omitempty" jsonschema:"Search keywords."`
	Topic  string `json:"topic,omitempty" jsonschema:"Topic slug for read."`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum results, 1-50."`
}

func (s *Server) registerReferenceTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "security_reference",
		Description: "Read-only lookup in Atlas's application-security reference (original checks, validation steps, harmless detection probes and links to OWASP Cheat Sheets and Payloads All The Things).",
		Annotations: readOnlyAnnotations("Look up security guidance"),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in ReferenceInput) (*mcp.CallToolResult, any, error) {
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if action == "" {
			action = "search"
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 5
		}
		if limit > 50 {
			limit = 50
		}
		switch action {
		case "list":
			topics := secops.Topics()
			if len(topics) > limit {
				topics = topics[:limit]
			}
			return success(topics)
		case "search":
			return success(secops.SearchTopics(in.Query, limit))
		case "read":
			topic, ok := secops.FindTopic(in.Topic)
			if !ok {
				return failure(fmt.Errorf("no reference topic with id %q", in.Topic))
			}
			return success(topic)
		default:
			return failure(fmt.Errorf("unknown action %q (use search, list or read)", in.Action))
		}
	})
}

// --- security_plan ---

type PlanInput struct {
	Action             string   `json:"action,omitempty" jsonschema:"list (default), show, presets, create, run or cancel."`
	PlanID             string   `json:"plan_id,omitempty" jsonschema:"Plan id for show/run/cancel."`
	Preset             string   `json:"preset,omitempty" jsonschema:"Preset for create/run: web, recon, network, content or full."`
	Target             string   `json:"target,omitempty" jsonschema:"Target for create/run."`
	Active             bool     `json:"active,omitempty" jsonschema:"Confirm active requests for applicable steps."`
	Strict             bool     `json:"strict,omitempty" jsonschema:"Fail instead of skipping missing external tools."`
	Severity           []string `json:"severity,omitempty" jsonschema:"Severity filter for nuclei/templates steps."`
	Tags               []string `json:"tags,omitempty" jsonschema:"Tag filter for nuclei/templates steps."`
	Templates          []string `json:"templates,omitempty" jsonschema:"Template selectors/paths."`
	Wordlist           string   `json:"wordlist,omitempty" jsonschema:"Workspace-relative wordlist for ffuf/gobuster."`
	Ports              string   `json:"ports,omitempty" jsonschema:"Ports for nmap steps."`
	MaxDurationSeconds int      `json:"max_duration_seconds,omitempty" jsonschema:"Per-step timeout seconds."`
	RateLimit          int      `json:"rate_limit,omitempty" jsonschema:"Requests per second cap."`
	Note               string   `json:"note,omitempty" jsonschema:"Plan purpose note."`
	Limit              int      `json:"limit,omitempty" jsonschema:"Maximum plans to list, 1-100."`
}

func (s *Server) registerPlanTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "security_plan",
		Description: "Create, inspect, resume, cancel or list resumable multi-adapter plans. Presets: web, recon, network, content, full. " +
			"Plans persist step statuses under .atlas/security/plans and keep completed steps when resumed. Credentials cannot be stored in plans.",
		Annotations: actionAnnotations("Manage security plans", false, true),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in PlanInput) (*mcp.CallToolResult, any, error) {
		store := secops.NewStore(s.root)
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if action == "" {
			action = "list"
		}
		switch action {
		case "list":
			limit := in.Limit
			if limit <= 0 {
				limit = 20
			}
			plans, err := store.ListPlans(limit)
			if err != nil {
				return failure(err)
			}
			return success(plans)
		case "presets":
			return success(secops.Presets())
		case "show":
			plan, err := store.LoadPlan(strings.TrimSpace(in.PlanID))
			if err != nil {
				return failure(err)
			}
			return success(plan)
		case "create":
			plan, err := s.service().CreatePlan(secops.PlanRequest{
				Preset: in.Preset, Strict: in.Strict,
				Request: secops.Request{
					Target: in.Target, Active: in.Active, Severity: in.Severity, Tags: in.Tags,
					Templates: in.Templates, Wordlist: in.Wordlist, Ports: in.Ports,
					MaxDurationSeconds: in.MaxDurationSeconds, RateLimit: in.RateLimit, Note: in.Note,
				},
			})
			if err != nil {
				return failure(err)
			}
			return success(plan)
		case "run", "resume":
			id := strings.TrimSpace(in.PlanID)
			if id == "" {
				if strings.TrimSpace(in.Preset) == "" || strings.TrimSpace(in.Target) == "" {
					return failure(fmt.Errorf("plan_id, or preset and target, is required for run"))
				}
				created, err := s.service().CreatePlan(secops.PlanRequest{
					Preset: in.Preset, Strict: in.Strict,
					Request: secops.Request{
						Target: in.Target, Active: in.Active, Severity: in.Severity, Tags: in.Tags,
						Templates: in.Templates, Wordlist: in.Wordlist, Ports: in.Ports,
						MaxDurationSeconds: in.MaxDurationSeconds, RateLimit: in.RateLimit, Note: in.Note,
					},
				})
				if err != nil {
					return failure(err)
				}
				id = created.ID
			}
			plan, err := s.service().RunPlan(ctx, id)
			if err != nil {
				return failure(err)
			}
			return success(plan)
		case "cancel":
			if err := s.service().CancelPlan(strings.TrimSpace(in.PlanID)); err != nil {
				return failure(err)
			}
			return success(map[string]any{"plan_id": in.PlanID, "status": "canceling"})
		default:
			return failure(fmt.Errorf("unknown action %q (use list, show, presets, create, run or cancel)", in.Action))
		}
	})
}

// --- security_notify ---

type NotifyInput struct {
	Action      string   `json:"action,omitempty" jsonschema:"list (default), add, remove, enable, disable, test, oob_show or oob_set."`
	ID          string   `json:"id,omitempty" jsonschema:"Notification id (lowercase letters, digits, dots, dashes, underscores)."`
	Kind        string   `json:"kind,omitempty" jsonschema:"add: webhook (default), slack or discord."`
	URL         string   `json:"url,omitempty" jsonschema:"add: webhook URL. Stored only in .atlas/security/integrations.json and masked in listings."`
	Events      []string `json:"events,omitempty" jsonschema:"add: events to deliver (run.completed, run.failed, plan.completed, plan.partial, plan.failed, plan.canceled); empty means all."`
	MinSeverity string   `json:"min_severity,omitempty" jsonschema:"add: only notify when a completed run/plan has a finding at or above this severity."`
	Secret      string   `json:"secret,omitempty" jsonschema:"add: optional HMAC-SHA256 signing secret for generic webhooks."`
	Note        string   `json:"note,omitempty" jsonschema:"add: optional note."`
	Disabled    bool     `json:"disabled,omitempty" jsonschema:"add: create disabled."`
	Listen      string   `json:"listen,omitempty" jsonschema:"oob_set: callback listen address host:port (default 127.0.0.1:0)."`
	PublicBase  string   `json:"public_base,omitempty" jsonschema:"oob_set: public base URL forwarding to the listener."`
	WaitMS      int      `json:"wait_ms,omitempty" jsonschema:"oob_set: callback wait window in milliseconds (100-5000)."`
}

func (s *Server) registerNotifyTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "security_notify",
		Description: "List or configure outbound notifications (webhook/Slack/Discord) for completed, failed or partial runs and plans, " +
			"and inspect or configure the OOB callback listener used by native templates. URLs and secrets are always masked in responses. " +
			"Mutations and test deliveries require the server to be started with --allow-write.",
		Annotations: actionAnnotations("Manage security notifications", false, true),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in NotifyInput) (*mcp.CallToolResult, any, error) {
		store := secops.NewStore(s.root)
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if action == "" {
			action = "list"
		}
		requireWrite := func() error {
			if !s.allowWrite {
				return fmt.Errorf("notification changes require starting the security MCP server with --allow-write")
			}
			return nil
		}
		switch action {
		case "list":
			cfg, err := store.LoadIntegrations()
			if err != nil {
				return failure(err)
			}
			return success(cfg.Sanitized())
		case "oob_show", "oob":
			cfg, err := store.LoadIntegrations()
			if err != nil {
				return failure(err)
			}
			return success(cfg.OOB.Normalized())
		case "add":
			if err := requireWrite(); err != nil {
				return failure(err)
			}
			target := secops.NotificationTarget{
				ID: in.ID, Kind: in.Kind, URL: in.URL, Events: in.Events,
				MinSeverity: in.MinSeverity, Secret: in.Secret, Note: in.Note, Disabled: in.Disabled,
			}
			cfg, err := store.UpsertNotification(target)
			if err != nil {
				return failure(err)
			}
			return success(cfg.Sanitized())
		case "remove":
			if err := requireWrite(); err != nil {
				return failure(err)
			}
			cfg, err := store.RemoveNotification(in.ID)
			if err != nil {
				return failure(err)
			}
			return success(cfg.Sanitized())
		case "enable", "disable":
			if err := requireWrite(); err != nil {
				return failure(err)
			}
			enable := action == "enable"
			cfg, err := store.UpdateNotification(in.ID, func(target *secops.NotificationTarget) error {
				target.Disabled = !enable
				return nil
			})
			if err != nil {
				return failure(err)
			}
			return success(cfg.Sanitized())
		case "test":
			if err := requireWrite(); err != nil {
				return failure(err)
			}
			result, err := s.service().SendTestNotification(ctx, in.ID)
			if err != nil {
				return failure(err)
			}
			return success(result)
		case "oob_set":
			if err := requireWrite(); err != nil {
				return failure(err)
			}
			cfg, err := store.SetOOB(secops.OOBConfig{Listen: in.Listen, PublicBase: in.PublicBase, WaitMS: in.WaitMS})
			if err != nil {
				return failure(err)
			}
			return success(cfg.OOB.Normalized())
		default:
			return failure(fmt.Errorf("unknown action %q (use list, add, remove, enable, disable, test, oob_show or oob_set)", in.Action))
		}
	})
}

func (s *Server) registerTools() {
	s.registerScopeTool()
	s.registerRunTool()
	s.registerResultsTool()
	s.registerReferenceTool()
	s.registerPlanTool()
	s.registerNotifyTool()
	s.registerBountyTool()
}
