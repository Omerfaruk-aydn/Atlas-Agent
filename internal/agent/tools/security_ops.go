package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

const (
	SecurityScopeToolName     = "security_scope"
	SecurityRunToolName       = "security_run"
	SecurityReferenceToolName = "security_reference"
)

//go:embed security_scope.md
var securityScopeDescription string

//go:embed security_run.md
var securityRunDescription string

//go:embed security_reference.md
var securityReferenceDescription string

// SecurityScopeParams controls the workspace's authorized testing boundary.
type SecurityScopeParams struct {
	Action         string   `json:"action,omitempty" description:"show, add, remove, set or clear."`
	Targets        []string `json:"targets,omitempty" description:"Hosts, domains, wildcards, IPs, CIDRs or URLs (add/remove/set)."`
	AllowActive    *bool    `json:"allow_active,omitempty" description:"Allow active requests for in-scope targets."`
	RateLimit      *int     `json:"rate_limit,omitempty" description:"Requests per second, 0-1000."`
	TimeoutSeconds *int     `json:"timeout_seconds,omitempty" description:"Run timeout seconds, 5-1800."`
	Note           *string  `json:"note,omitempty" description:"Authorization reference for this scope."`
	// Notification and OOB settings are managed with the notify_* and oob_*
	// actions so agents can configure integrations without a new tool.
	Notification *SecurityNotificationParams `json:"notification,omitempty" description:"Notification target for notify_add."`
	OOB          *SecurityOOBParams          `json:"oob,omitempty" description:"OOB callback settings for oob_set."`
	// Excludes, program and script settings support bug bounty engagement
	// management without adding a separate tool.
	Excludes     []string               `json:"excludes,omitempty" description:"Out-of-scope targets excluded even when a broader target matches (exclude_add/exclude_remove)."`
	AuthorizedBy *string                `json:"authorized_by,omitempty" description:"Who authorized the scope (empty clears). Recorded with authorized_at."`
	ExpiresAt    *string                `json:"expires_at,omitempty" description:"Authorization expiry: RFC3339 timestamp or YYYY-MM-DD date (empty clears). An expired authorization blocks every request."`
	Program      *SecurityProgramParams `json:"program,omitempty" description:"Bug bounty program profile for program_* actions."`
	Script       *SecurityScriptParams  `json:"script,omitempty" description:"Workspace security script for script_save/script_remove."`
}

// SecurityScopeResponseMetadata summarizes the current scope.
type SecurityScopeResponseMetadata struct {
	Targets       int    `json:"targets"`
	AllowActive   bool   `json:"allow_active"`
	Changed       bool   `json:"changed"`
	ChangedAction string `json:"changed_action,omitempty"`
}

// NewSecurityScopeTool builds the scope management tool for root.
func NewSecurityScopeTool(perms permission.Service, root string) fantasy.AgentTool {
	return fantasy.NewAgentTool(SecurityScopeToolName, securityScopeDescription, func(ctx context.Context, p SecurityScopeParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		store := secops.NewStore(root)
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			action = "show"
		}
		switch action {
		case "show", "list", "add", "remove", "set", "clear", "exclude_add", "exclude_remove",
			"notifications", "notify_add", "notify_remove", "notify_enable", "notify_disable", "notify_test",
			"oob_show", "oob_set",
			"program_show", "program_set", "program_add", "program_remove", "program_exclude", "program_unexclude",
			"program_import", "program_sync", "scripts", "script_save", "script_remove":
		default:
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q (use show, add, remove, set, clear, exclude_add, exclude_remove, notifications, notify_add, notify_remove, notify_enable, notify_disable, notify_test, oob_show, oob_set, program_show, program_set, program_add, program_remove, program_exclude, program_unexclude, program_import, program_sync, scripts, script_save or script_remove)", p.Action)), nil
		}
		switch action {
		case "notifications", "notify_add", "notify_remove", "notify_enable", "notify_disable", "notify_test", "oob_show", "oob_set":
			return runSecurityIntegrationAction(ctx, perms, root, store, action, p, call)
		case "program_show", "program_set", "program_add", "program_remove", "program_exclude", "program_unexclude",
			"program_import", "program_sync", "scripts", "script_save", "script_remove":
			return runSecurityProgramOrScriptAction(ctx, perms, root, store, action, p, call)
		}

		scope, err := store.LoadScope()
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		changed := false
		if action != "show" && action != "list" {
			ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
				SessionID:   GetSessionFromContext(ctx),
				Path:        root,
				ToolCallID:  call.ID,
				ToolName:    SecurityScopeToolName,
				Action:      "write",
				Description: fmt.Sprintf("Update workspace security scope (%s)", action),
				Params:      p,
			})
			if permErr != nil {
				return fantasy.ToolResponse{}, permErr
			}
			if !ok {
				return NewPermissionDeniedResponse(perms), nil
			}

			switch action {
			case "add":
				if len(p.Targets) == 0 {
					return fantasy.NewTextErrorResponse("targets is required for add"), nil
				}
				for _, target := range p.Targets {
					added, addErr := scope.Add(target)
					if addErr != nil {
						return fantasy.NewTextErrorResponse(addErr.Error()), nil
					}
					changed = changed || added
				}
			case "remove":
				if len(p.Targets) == 0 {
					return fantasy.NewTextErrorResponse("targets is required for remove"), nil
				}
				for _, target := range p.Targets {
					removed, removeErr := scope.Remove(target)
					if removeErr != nil {
						return fantasy.NewTextErrorResponse(removeErr.Error()), nil
					}
					changed = changed || removed
				}
			case "clear":
				if len(scope.Targets) > 0 || len(scope.Exclude) > 0 {
					changed = true
				}
				scope.Targets = []string{}
				scope.Exclude = nil
				scope.AllowActive = false
				changed = true
			case "set":
				scope.Targets = p.Targets
				changed = true
			case "exclude_add":
				excludes := append(append([]string{}, p.Excludes...), p.Targets...)
				if len(excludes) == 0 {
					return fantasy.NewTextErrorResponse("excludes or targets is required for exclude_add"), nil
				}
				for _, target := range excludes {
					added, addErr := scope.AddExclude(target)
					if addErr != nil {
						return fantasy.NewTextErrorResponse(addErr.Error()), nil
					}
					changed = changed || added
				}
			case "exclude_remove":
				excludes := append(append([]string{}, p.Excludes...), p.Targets...)
				if len(excludes) == 0 {
					return fantasy.NewTextErrorResponse("excludes or targets is required for exclude_remove"), nil
				}
				for _, target := range excludes {
					removed, removeErr := scope.RemoveExclude(target)
					if removeErr != nil {
						return fantasy.NewTextErrorResponse(removeErr.Error()), nil
					}
					changed = changed || removed
				}
			}
			if p.AllowActive != nil {
				if scope.AllowActive != *p.AllowActive {
					changed = true
				}
				scope.AllowActive = *p.AllowActive
			}
			if p.RateLimit != nil {
				scope.RateLimit = *p.RateLimit
				changed = true
			}
			if p.TimeoutSeconds != nil {
				scope.TimeoutSeconds = *p.TimeoutSeconds
				changed = true
			}
			if p.Note != nil {
				scope.Note = strings.TrimSpace(*p.Note)
				changed = true
			}
			if p.AuthorizedBy != nil {
				by := strings.TrimSpace(*p.AuthorizedBy)
				if by != scope.AuthorizedBy {
					changed = true
				}
				scope.AuthorizedBy = by
				if by == "" {
					scope.AuthorizedAt = time.Time{}
					scope.ExpiresAt = time.Time{}
				} else if scope.AuthorizedAt.IsZero() {
					scope.AuthorizedAt = time.Now().UTC()
				}
			}
			if p.ExpiresAt != nil {
				expiry, expiryErr := parseSecurityExpiry(*p.ExpiresAt)
				if expiryErr != nil {
					return fantasy.NewTextErrorResponse(expiryErr.Error()), nil
				}
				if !expiry.Equal(scope.ExpiresAt) {
					changed = true
				}
				scope.ExpiresAt = expiry
				if !expiry.IsZero() && scope.AuthorizedAt.IsZero() {
					scope.AuthorizedAt = time.Now().UTC()
				}
			}
			if err := store.SaveScope(scope); err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
		}

		out, err := json.MarshalIndent(map[string]any{
			"targets":             scope.Targets,
			"exclude":             scope.Exclude,
			"allow_active":        scope.AllowActive,
			"rate_limit":          scope.RateLimit,
			"timeout_seconds":     scope.TimeoutSeconds,
			"note":                scope.Note,
			"authorized_by":       scope.AuthorizedBy,
			"authorized_at":       formatSecurityTime(scope.AuthorizedAt),
			"expires_at":          formatSecurityTime(scope.ExpiresAt),
			"authorization_valid": scope.AuthorizationValid(time.Now().UTC()),
			"scope_file":          store.ScopePath(),
		}, "", "  ")
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		meta := SecurityScopeResponseMetadata{
			Targets:       len(scope.Targets),
			AllowActive:   scope.AllowActive,
			Changed:       changed,
			ChangedAction: action,
		}
		return fantasy.WithResponseMetadata(fantasy.NewTextResponse(string(out)), meta), nil
	})
}

func parseSecurityExpiry(raw string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, nil
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.UTC(), nil
	}
	if parsed, err := time.Parse("2006-01-02", value); err == nil {
		return parsed.Add(24*time.Hour - time.Second).UTC(), nil
	}
	return time.Time{}, fmt.Errorf("expires_at must be an RFC3339 timestamp (2026-01-31T18:00:00Z) or a date (2026-01-31)")
}

func formatSecurityTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// SecurityRunParams describes one dynamic security adapter run, a plan
// preset, or a validation/retest/triage action on an existing finding.
type SecurityRunParams struct {
	Action             string                    `json:"action,omitempty" description:"run (default), validate, retest or triage."`
	Adapter            string                    `json:"adapter,omitempty" description:"web, templates, crawl, ports, dns, browser, script, nuclei, nmap, ffuf, gobuster, httpx, katana, subfinder, whatweb or nikto (omit when preset is set)."`
	Preset             string                    `json:"preset,omitempty" description:"Run a resumable multi-adapter preset instead: web, recon, network, content or full."`
	Target             string                    `json:"target,omitempty" description:"In-scope host or URL."`
	Active             bool                      `json:"active,omitempty" description:"Confirm active requests; needs allow_active."`
	Severity           []string                  `json:"severity,omitempty" description:"Severity filter for nuclei/templates (and preset steps)."`
	Tags               []string                  `json:"tags,omitempty" description:"Tag filter for nuclei/templates (and preset steps)."`
	Templates          []string                  `json:"templates,omitempty" description:"nuclei paths or native template ids/workspace YAML paths (max 16)."`
	Wordlist           string                    `json:"wordlist,omitempty" description:"ffuf/gobuster workspace-relative wordlist; built-in default when omitted."`
	Ports              string                    `json:"ports,omitempty" description:"nmap/native ports expression, e.g. 80,443 or 1-1024; native default top 31."`
	Headers            map[string]string         `json:"headers,omitempty" description:"Extra request headers for web/templates/crawl/browser (e.g. Authorization); redacted in records."`
	Cookies            string                    `json:"cookies,omitempty" description:"Extra Cookie header for web/templates/crawl/browser; redacted in records."`
	Strict             bool                      `json:"strict,omitempty" description:"Plans only: fail instead of skipping missing external tools."`
	MaxDurationSeconds int                       `json:"max_duration_seconds,omitempty" description:"Timeout seconds, 5-1800."`
	RateLimit          int                       `json:"rate_limit,omitempty" description:"Requests per second, 0-1000."`
	Note               string                    `json:"note,omitempty" description:"Purpose of this run."`
	Script             string                    `json:"script,omitempty" description:"script adapter: workspace script name from .atlas/security/scripts (with extension)."`
	ScriptArgs         []string                  `json:"script_args,omitempty" description:"script adapter: arguments (max 16)."`
	BrowserScript      string                    `json:"browser_script,omitempty" description:"browser adapter: JavaScript evaluated in the rendered page, or file:<script name>."`
	WaitMS             int                       `json:"wait_ms,omitempty" description:"browser adapter: settle delay after navigation in ms (0-15000, default 1500)."`
	Vars               map[string]string         `json:"vars,omitempty" description:"templates adapter: extra {{name}} variables (max 32)."`
	RunID              string                    `json:"run_id,omitempty" description:"validate/retest/triage: run id (default latest)."`
	FindingID          string                    `json:"finding_id,omitempty" description:"validate/triage: finding id inside the run."`
	FindingKey         string                    `json:"finding_key,omitempty" description:"validate/triage: stable finding key (K-...) from security_results."`
	Validation         *SecurityValidationParams `json:"validation,omitempty" description:"validate: controlled proof request settings."`
	Triage             *SecurityTriageParams     `json:"triage,omitempty" description:"triage: metadata/status/CVSS update."`
}

// SecurityRunResponseMetadata identifies the persisted run or plan.
type SecurityRunResponseMetadata struct {
	RunID      string         `json:"run_id,omitempty"`
	PlanID     string         `json:"plan_id,omitempty"`
	Adapter    string         `json:"adapter,omitempty"`
	Status     string         `json:"status"`
	Findings   int            `json:"findings"`
	BySeverity map[string]int `json:"by_severity,omitempty"`
}

// NewSecurityRunTool builds the native security adapter tool for root.
func NewSecurityRunTool(perms permission.Service, root string) fantasy.AgentTool {
	return fantasy.NewAgentTool(SecurityRunToolName, securityRunDescription, func(ctx context.Context, p SecurityRunParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			action = "run"
		}
		if action != "run" {
			return runSecurityAuxAction(ctx, perms, root, action, p, call)
		}
		req := secops.Request{
			Adapter:            p.Adapter,
			Target:             p.Target,
			Active:             p.Active,
			Severity:           p.Severity,
			Tags:               p.Tags,
			Templates:          p.Templates,
			Wordlist:           p.Wordlist,
			Ports:              p.Ports,
			Headers:            p.Headers,
			Cookies:            p.Cookies,
			MaxDurationSeconds: p.MaxDurationSeconds,
			RateLimit:          p.RateLimit,
			Note:               p.Note,
			Script:             p.Script,
			ScriptArgs:         p.ScriptArgs,
			BrowserScript:      p.BrowserScript,
			WaitMS:             p.WaitMS,
			Vars:               p.Vars,
		}
		service := secops.NewService(root)
		if preset := strings.ToLower(strings.TrimSpace(p.Preset)); preset != "" {
			planReq := secops.PlanRequest{Preset: preset, Request: req, Strict: p.Strict}
			if err := service.ValidatePlan(planReq); err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			kind := "passive"
			if p.Active {
				kind = "active"
			}
			ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
				SessionID:   GetSessionFromContext(ctx),
				Path:        root,
				ToolCallID:  call.ID,
				ToolName:    SecurityRunToolName,
				Action:      "execute",
				Description: fmt.Sprintf("Run %s security plan %s against %s", kind, preset, strings.TrimSpace(p.Target)),
				Params:      p,
			})
			if permErr != nil {
				return fantasy.ToolResponse{}, permErr
			}
			if !ok {
				return NewPermissionDeniedResponse(perms), nil
			}
			plan, err := service.CreatePlan(planReq)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			plan, err = service.RunPlan(ctx, plan.ID)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "plan: %s\npreset: %s\ntarget: %s\nstatus: %s\n\n", plan.ID, plan.Preset, plan.Target, plan.Status)
			bySeverity := map[string]int{}
			totalFindings := 0
			for _, step := range plan.Steps {
				line := fmt.Sprintf("- %s [%s]", step.Adapter, step.Status)
				if step.RunID != "" {
					summary, loadErr := service.Store().LoadRun(step.RunID)
					if loadErr == nil {
						totalFindings += len(summary.Findings)
						for sev, count := range summary.Summarize().BySeverity {
							bySeverity[sev] += count
						}
						line += fmt.Sprintf(" — run %s (%d finding(s))", step.RunID, len(summary.Findings))
					} else {
						line += " — run " + step.RunID
					}
				}
				if step.Error != "" {
					line += " — " + truncateSecurityText(step.Error, 300)
				}
				b.WriteString(line + "\n")
			}
			b.WriteString("\nCompleted steps keep their run records; inspect them with security_results (run_id, diff, assets, coverage, report). Findings are unconfirmed until independently validated.\n")
			meta := SecurityRunResponseMetadata{
				PlanID: plan.ID, Adapter: "plan:" + plan.Preset, Status: string(plan.Status),
				Findings: totalFindings, BySeverity: bySeverity,
			}
			return fantasy.WithResponseMetadata(fantasy.NewTextResponse(b.String()), meta), nil
		}
		// Validate scope, active-scan opt-in, options and tool availability
		// before prompting the user, so a rejected request never asks for
		// permission to run.
		if err := service.Validate(req); err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		kind := "passive"
		if p.Active {
			kind = "active"
		}
		ok, err := perms.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   GetSessionFromContext(ctx),
			Path:        root,
			ToolCallID:  call.ID,
			ToolName:    SecurityRunToolName,
			Action:      "execute",
			Description: fmt.Sprintf("Run %s %s against %s", kind, strings.TrimSpace(p.Adapter), strings.TrimSpace(p.Target)),
			Params:      p,
		})
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if !ok {
			return NewPermissionDeniedResponse(perms), nil
		}

		run, err := service.Run(ctx, req)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}

		var b strings.Builder
		fmt.Fprintf(&b, "run: %s\n", run.ID)
		fmt.Fprintf(&b, "adapter: %s\ntarget: %s\nstatus: %s\n", run.Adapter, run.Target, run.Status)
		fmt.Fprintf(&b, "summary: %s\n", run.Summary)
		if run.Truncated {
			b.WriteString("note: output was truncated at the safety limit.\n")
		}
		if len(run.Findings) == 0 {
			b.WriteString("\nno findings were recorded.\n")
		} else {
			fmt.Fprintf(&b, "\nfindings (%d):\n", len(run.Findings))
			limit := len(run.Findings)
			if limit > 40 {
				limit = 40
			}
			for _, f := range run.Findings[:limit] {
				fmt.Fprintf(&b, "- [%s] %s | %s | %s | evidence: %d\n", strings.ToUpper(string(f.Severity)), f.Title, f.Status, f.MatchedAtOrTarget(), len(f.EvidenceIDs))
			}
			if len(run.Findings) > limit {
				fmt.Fprintf(&b, "… and %d more finding(s); use the run report for the full list.\n", len(run.Findings)-limit)
			}
			b.WriteString("Findings are unconfirmed observations until independently validated. Report the run id and do not claim more than the recorded evidence shows.\n")
		}
		summary := run.Summarize()
		meta := SecurityRunResponseMetadata{
			RunID:      run.ID,
			Adapter:    run.Adapter,
			Status:     string(run.Status),
			Findings:   len(run.Findings),
			BySeverity: summary.BySeverity,
		}
		return fantasy.WithResponseMetadata(fantasy.NewTextResponse(b.String()), meta), nil
	})
}

// SecurityReferenceParams controls lookups in the built-in reference library.
type SecurityReferenceParams struct {
	Action string `json:"action,omitempty" description:"search, list or read."`
	Query  string `json:"query,omitempty" description:"Search keywords."`
	Topic  string `json:"topic,omitempty" description:"Topic slug for read."`
	Limit  int    `json:"limit,omitempty" description:"Max results, 1-20 (default 5)."`
}

// NewSecurityReferenceTool builds the read-only application-security reference tool.
func NewSecurityReferenceTool() fantasy.AgentTool {
	return fantasy.NewAgentTool(SecurityReferenceToolName, securityReferenceDescription, func(_ context.Context, p SecurityReferenceParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			action = "search"
		}
		switch action {
		case "list":
			limit := p.Limit
			if limit <= 0 {
				limit = 50
			}
			return fantasy.NewTextResponse(formatTopics(secops.Topics()[:min(len(secops.Topics()), limit)])), nil
		case "search":
			results := secops.SearchTopics(p.Query, p.Limit)
			if len(results) == 0 {
				return fantasy.NewTextResponse("No matching security reference topic was found. Try a broader query such as sql, xss, ssrf, auth or upload."), nil
			}
			return fantasy.NewTextResponse(formatTopics(results)), nil
		case "read":
			topic, ok := secops.FindTopic(p.Topic)
			if !ok {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("no reference topic with id %q; search or list first", p.Topic)), nil
			}
			return fantasy.NewTextResponse(formatTopic(topic, true)), nil
		default:
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q (use search, list or read)", p.Action)), nil
		}
	})
}

func formatTopics(topics []secops.Topic) string {
	var b strings.Builder
	for _, topic := range topics {
		b.WriteString(formatTopic(topic, false))
		b.WriteString("\n")
	}
	return b.String()
}

func formatTopic(topic secops.Topic, detail bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s (%s) — %s\n", topic.Title, topic.ID, topic.Category)
	fmt.Fprintf(&b, "%s\n", topic.Summary)
	if detail {
		if len(topic.Checks) > 0 {
			b.WriteString("\nChecks:\n")
			for _, check := range topic.Checks {
				fmt.Fprintf(&b, "- %s\n", check)
			}
		}
		if len(topic.Validation) > 0 {
			b.WriteString("\nValidation:\n")
			for _, step := range topic.Validation {
				fmt.Fprintf(&b, "- %s\n", step)
			}
		}
		if len(topic.Probes) > 0 {
			b.WriteString("\nProbes (harmless detection markers for authorized tests):\n")
			for _, probe := range topic.Probes {
				fmt.Fprintf(&b, "- %s\n", probe)
			}
		}
	}
	if topic.OWASP != "" || topic.Payloads != "" {
		b.WriteString("\nSources:\n")
		if topic.OWASP != "" {
			fmt.Fprintf(&b, "- OWASP: %s\n", topic.OWASP)
		}
		if topic.Payloads != "" {
			fmt.Fprintf(&b, "- Payloads All The Things: %s\n", topic.Payloads)
		}
	}
	return b.String()
}
