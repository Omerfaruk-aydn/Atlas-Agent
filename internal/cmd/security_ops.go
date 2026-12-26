package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/spf13/cobra"
)

func newSecurityScopeCommand() *cobra.Command {
	var (
		add, remove  []string
		clear        bool
		asJSON       bool
		allowActive  bool
		rateLimit    int
		timeout      int
		note         string
		authorizedBy string
		expiresAt    string
	)
	command := &cobra.Command{
		Use:   "scope",
		Short: "Show or update the workspace's authorized security-testing targets",
		Long: "Manage .atlas/security/scope.json. Targets can be hosts, domains, " +
			"wildcards (*.example.com), IPs, CIDRs or URLs. Dynamic security runs " +
			"are refused for targets outside this scope. Only test systems you own " +
			"or have explicit written authorization to test.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			scope, err := store.LoadScope()
			if err != nil {
				return err
			}
			changed := false
			if clear {
				scope.Targets = []string{}
				scope.AllowActive = false
				changed = true
			}
			for _, target := range add {
				added, addErr := scope.Add(target)
				if addErr != nil {
					return addErr
				}
				changed = changed || added
			}
			for _, target := range remove {
				removed, removeErr := scope.Remove(target)
				if removeErr != nil {
					return removeErr
				}
				if !removed {
					return fmt.Errorf("target %q is not in the scope", target)
				}
				changed = true
			}
			if cmd.Flags().Changed("allow-active") {
				if scope.AllowActive != allowActive {
					scope.AllowActive = allowActive
					changed = true
				}
			}
			if cmd.Flags().Changed("rate-limit") {
				scope.RateLimit = rateLimit
				changed = true
			}
			if cmd.Flags().Changed("timeout") {
				scope.TimeoutSeconds = timeout
				changed = true
			}
			if cmd.Flags().Changed("note") {
				scope.Note = strings.TrimSpace(note)
				changed = true
			}
			if cmd.Flags().Changed("authorized-by") {
				scope.AuthorizedBy = strings.TrimSpace(authorizedBy)
				if scope.AuthorizedBy == "" {
					scope.AuthorizedAt = time.Time{}
					scope.ExpiresAt = time.Time{}
				} else if scope.AuthorizedAt.IsZero() {
					scope.AuthorizedAt = time.Now().UTC()
				}
				changed = true
			}
			if cmd.Flags().Changed("expires-at") {
				expiry, expiryErr := parseSecurityAuditExpiry(expiresAt)
				if expiryErr != nil {
					return expiryErr
				}
				scope.ExpiresAt = expiry
				if !expiry.IsZero() && scope.AuthorizedAt.IsZero() {
					scope.AuthorizedAt = time.Now().UTC()
				}
				changed = true
			}
			if changed {
				if err := store.SaveScope(scope); err != nil {
					return err
				}
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(scope, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Scope file: %s\n", store.ScopePath())
			if len(scope.Targets) == 0 {
				fmt.Fprintln(out, "Targets: (none)")
			} else {
				fmt.Fprintln(out, "Targets:")
				for _, target := range scope.Targets {
					fmt.Fprintf(out, "  - %s\n", target)
				}
			}
			fmt.Fprintf(out, "Active scans: %s\n", enabledLabel(scope.AllowActive))
			rate := "adapter default"
			if scope.RateLimit > 0 {
				rate = fmt.Sprintf("%d req/s", scope.RateLimit)
			}
			fmt.Fprintf(out, "Rate limit: %s\n", rate)
			timeoutSeconds := scope.TimeoutSeconds
			if timeoutSeconds == 0 {
				timeoutSeconds = secops.DefaultTimeoutSeconds
			}
			fmt.Fprintf(out, "Run timeout: %ds\n", timeoutSeconds)
			if scope.Note != "" {
				fmt.Fprintf(out, "Note: %s\n", scope.Note)
			}
			if scope.AuthorizedBy != "" {
				fmt.Fprintf(out, "Authorized by: %s\n", scope.AuthorizedBy)
			}
			if !scope.AuthorizedAt.IsZero() {
				fmt.Fprintf(out, "Authorized at: %s\n", scope.AuthorizedAt.UTC().Format(time.RFC3339))
			}
			if !scope.ExpiresAt.IsZero() {
				state := "valid"
				if !scope.AuthorizationValid(time.Now().UTC()) {
					state = "EXPIRED"
				}
				fmt.Fprintf(out, "Authorization expires: %s (%s)\n", scope.ExpiresAt.UTC().Format(time.RFC3339), state)
			}
			return nil
		},
	}
	command.Flags().StringArrayVar(&add, "add", nil, "Authorize a target (repeatable)")
	command.Flags().StringArrayVar(&remove, "remove", nil, "Remove a target (repeatable)")
	command.Flags().BoolVar(&clear, "clear", false, "Remove every target and disable active scans")
	command.Flags().BoolVar(&allowActive, "allow-active", false, "Allow active scanning against in-scope targets")
	command.Flags().IntVar(&rateLimit, "rate-limit", 0, "Requests per second cap (0 = adapter default)")
	command.Flags().IntVar(&timeout, "timeout", secops.DefaultTimeoutSeconds, "Per-run timeout in seconds")
	command.Flags().StringVar(&note, "note", "", "Authorization note for the scope")
	command.Flags().StringVar(&authorizedBy, "authorized-by", "", "Who authorized the scope (empty clears authorization metadata)")
	command.Flags().StringVar(&expiresAt, "expires-at", "", "Authorization expiry: RFC3339 timestamp or YYYY-MM-DD date (empty clears)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the scope as JSON")
	return command
}

func parseSecurityAuditExpiry(raw string) (time.Time, error) {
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
	return time.Time{}, fmt.Errorf("expires-at must be an RFC3339 timestamp (2026-01-31T18:00:00Z) or a date (2026-01-31)")
}

func enabledLabel(v bool) string {
	if v {
		return "allowed"
	}
	return "blocked (passive only)"
}

func newSecurityToolsCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "tools",
		Short: "List the built-in security adapters and whether their binaries are installed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			tools := secops.NewService(root).Tools()
			if asJSON {
				data, marshalErr := json.MarshalIndent(tools, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			for _, tool := range tools {
				state := "missing"
				if tool.Installed {
					state = "installed"
				}
				fmt.Fprintf(out, "%s (%s) — %s — active: %t\n", tool.ID, tool.Name, state, tool.Active)
				fmt.Fprintf(out, "  %s\n", tool.Description)
				if !tool.Installed && tool.InstallHint != "" {
					fmt.Fprintf(out, "  install: %s\n", tool.InstallHint)
				}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print tool information as JSON")
	return command
}

func newSecurityRunCommand() *cobra.Command {
	var (
		active        bool
		severity      []string
		tags          []string
		templates     []string
		wordlist      string
		ports         string
		headers       []string
		cookie        string
		duration      int
		rateLimit     int
		note          string
		format        string
		output        string
		script        string
		scriptArgs    []string
		browserScript string
		waitMS        int
		vars          []string
	)
	command := &cobra.Command{
		Use:   "run <adapter> <target>",
		Short: "Run a security adapter against a target inside the authorized scope",
		Long: "Run one security adapter (nuclei, templates, nmap, ffuf, gobuster, " +
			"httpx, katana, subfinder, whatweb, nikto, or the built-in binary-free web, templates, dns, crawl, ports, browser and script adapters) " +
			"through Atlas's native secops core. The target must already be in the workspace security " +
			"scope and active scanning must be allowed (see `atlas security scope`). Findings are " +
			"recorded with hashed evidence, and reported as unconfirmed observations. Custom headers " +
			"and cookies apply to the native web, templates, crawl and browser adapters and are redacted in stored records. " +
			"The script adapter runs workspace scripts from .atlas/security/scripts with --script; " +
			"the browser adapter renders JS pages through a scope-enforcing recording proxy and can " +
			"evaluate JavaScript with --browser-script (or file:<script name>).",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			parsedHeaders, err := parseSecurityHeaderFlags(headers)
			if err != nil {
				return err
			}
			parsedVars, err := parseSecurityVarFlags(vars)
			if err != nil {
				return err
			}
			service := secops.NewService(root)
			req := secops.Request{
				Adapter:            args[0],
				Target:             args[1],
				Active:             active,
				Severity:           severity,
				Tags:               tags,
				Templates:          templates,
				Wordlist:           wordlist,
				Ports:              ports,
				Headers:            parsedHeaders,
				Cookies:            cookie,
				MaxDurationSeconds: duration,
				RateLimit:          rateLimit,
				Note:               note,
				Script:             script,
				ScriptArgs:         scriptArgs,
				BrowserScript:      browserScript,
				WaitMS:             waitMS,
				Vars:               parsedVars,
			}
			run, err := service.Run(cmd.Context(), req)
			if err != nil && run.ID == "" {
				return err
			}
			if err != nil {
				return err
			}
			rendered, err := renderSecurityRunAt(root, run, format)
			if err != nil {
				return err
			}
			if output != "" {
				path := output
				if !filepath.IsAbs(path) {
					path = filepath.Join(root, path)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(path, rendered, 0o644); err != nil {
					return err
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s report to %s\n", formatLabel(format), path)
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), string(rendered))
			return err
		},
	}
	command.Flags().BoolVar(&active, "active", false, "Confirm active scanning of the authorized target")
	command.Flags().StringSliceVar(&severity, "severity", nil, "nuclei severities to include (critical,high,medium,low,info)")
	command.Flags().StringSliceVar(&tags, "tags", nil, "nuclei template tags to include")
	command.Flags().StringArrayVar(&templates, "template", nil, "nuclei template path (repeatable)")
	command.Flags().StringVar(&wordlist, "wordlist", "", "Workspace-relative wordlist for ffuf/gobuster")
	command.Flags().StringVar(&ports, "ports", "", "Port expression for nmap and the native ports adapter, for example 80,443 or 1-1024")
	command.Flags().StringArrayVar(&headers, "header", nil, "Extra request header Name: Value for web/templates/crawl/browser (repeatable, redacted in records)")
	command.Flags().StringVar(&cookie, "cookie", "", "Extra Cookie header for web/templates/crawl/browser (redacted in records)")
	command.Flags().IntVar(&duration, "duration", 0, "Run timeout in seconds (overrides the scope timeout)")
	command.Flags().IntVar(&rateLimit, "rate-limit", 0, "Requests per second cap (overrides the scope limit)")
	command.Flags().StringVar(&note, "note", "", "Note about the purpose of this run")
	command.Flags().StringVar(&script, "script", "", "Workspace script name for the script adapter (from .atlas/security/scripts)")
	command.Flags().StringArrayVar(&scriptArgs, "script-arg", nil, "Argument passed to the workspace script (repeatable)")
	command.Flags().StringVar(&browserScript, "browser-script", "", "JavaScript evaluated by the browser adapter, or file:<script name>")
	command.Flags().IntVar(&waitMS, "wait-ms", 0, "Browser settle delay after navigation in milliseconds (default 1500)")
	command.Flags().StringArrayVar(&vars, "var", nil, "Extra template variable Name=Value for the templates adapter (repeatable)")
	command.Flags().StringVar(&format, "format", "text", "Output format: text, json, sarif, html, pdf, bounty or bounty-html")
	command.Flags().StringVar(&output, "output", "", "Write the report to this path instead of stdout")
	return command
}

func parseSecurityVarFlags(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for _, raw := range values {
		name, value, ok := strings.Cut(raw, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return nil, fmt.Errorf("invalid --var %q: use Name=Value", raw)
		}
		out[name] = value
	}
	return out, nil
}

func parseSecurityHeaderFlags(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for _, raw := range values {
		idx := strings.Index(raw, ":")
		if idx <= 0 {
			return nil, fmt.Errorf("invalid --header %q: use Name: Value", raw)
		}
		name := strings.TrimSpace(raw[:idx])
		value := strings.TrimSpace(raw[idx+1:])
		if name == "" || value == "" {
			return nil, fmt.Errorf("invalid --header %q: use Name: Value", raw)
		}
		out[name] = value
	}
	return out, nil
}

func renderSecurityRun(run secops.Run, format string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "text", "md", "markdown":
		return []byte(secops.RenderMarkdown(run)), nil
	case "json":
		return secops.RenderJSON(run)
	case "sarif":
		return secops.RenderSARIF(run)
	case "html":
		return []byte(secops.RenderHTML(run)), nil
	case "pdf":
		return secops.RenderPDF(run)
	default:
		return nil, fmt.Errorf("unknown format %q (use text, json, sarif, html, pdf, bounty or bounty-html)", format)
	}
}

// renderSecurityRunAt renders a run report, including triage-aware bounty
// formats that need the workspace store.
func renderSecurityRunAt(root string, run secops.Run, format string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "bounty", "bounty-html":
		store := secops.NewStore(root)
		program, err := store.LoadProgram()
		if err != nil {
			return nil, err
		}
		records, err := store.LoadTriage()
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(strings.TrimSpace(format), "bounty") {
			return []byte(secops.RenderBountyMarkdown(run, program, records)), nil
		}
		rendered, err := secops.RenderBountyHTML(run, program, records)
		if err != nil {
			return nil, err
		}
		return []byte(rendered), nil
	default:
		return renderSecurityRun(run, format)
	}
}

func formatLabel(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		return "JSON"
	case "sarif":
		return "SARIF"
	case "html":
		return "HTML"
	case "pdf":
		return "PDF"
	case "bounty":
		return "Bounty Markdown"
	case "bounty-html":
		return "Bounty HTML"
	default:
		return "Markdown"
	}
}

func newSecurityFindingsCommand() *cobra.Command {
	var asJSON bool
	var runID string
	command := &cobra.Command{
		Use:   "findings [run-id]",
		Short: "Show the findings recorded by a security run (defaults to the latest)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			id := runID
			if id == "" && len(args) == 1 {
				id = args[0]
			}
			if id == "" {
				id = "latest"
			}
			run, err := secops.NewStore(root).LoadRun(id)
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := secops.RenderJSON(run)
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Run %s — %s against %s — %s\n", run.ID, run.Adapter, run.Target, run.Status)
			if run.Error != "" {
				fmt.Fprintf(out, "Error: %s\n", run.Error)
			}
			if run.Summary != "" {
				fmt.Fprintf(out, "%s\n", run.Summary)
			}
			if len(run.Findings) == 0 {
				fmt.Fprintln(out, "No findings recorded.")
				return nil
			}
			for _, finding := range run.Findings {
				fmt.Fprintf(out, "- [%s] %s (%s) — %s — evidence: %d\n", strings.ToUpper(string(finding.Severity)), finding.Title, finding.Status, finding.MatchedAtOrTarget(), len(finding.EvidenceIDs))
				if finding.Description != "" {
					fmt.Fprintf(out, "  %s\n", finding.Description)
				}
			}
			return nil
		},
	}
	command.Flags().StringVar(&runID, "run", "", "Run ID to inspect (defaults to latest)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the full run as JSON")
	return command
}

func newSecurityReportCommand() *cobra.Command {
	var format string
	var output string
	var runID string
	command := &cobra.Command{
		Use:   "report [run-id]",
		Short: "Render a security run report as Markdown, JSON or SARIF",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			id := runID
			if id == "" && len(args) == 1 {
				id = args[0]
			}
			if id == "" {
				id = "latest"
			}
			run, err := secops.NewStore(root).LoadRun(id)
			if err != nil {
				return err
			}
			rendered, err := renderSecurityRunAt(root, run, format)
			if err != nil {
				return err
			}
			if output != "" {
				path := output
				if !filepath.IsAbs(path) {
					path = filepath.Join(root, path)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(path, rendered, 0o644); err != nil {
					return err
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s report to %s\n", formatLabel(format), path)
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), string(rendered))
			return err
		},
	}
	command.Flags().StringVar(&runID, "run", "", "Run ID to report (defaults to latest)")
	command.Flags().StringVar(&format, "format", "md", "Report format: md, json, sarif, html, pdf, bounty or bounty-html")
	command.Flags().StringVar(&output, "output", "", "Write the report to this path instead of stdout")
	return command
}

func newSecurityTemplatesCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "templates",
		Short: "List built-in and workspace-native HTTP template checks",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			templates, err := secops.NewService(root).Templates()
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(templates, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			for _, tpl := range templates {
				source := tpl.Source
				if tpl.Path != "" {
					source += ":" + tpl.Path
				}
				fmt.Fprintf(out, "%-28s %-8s %-18s %s\n", tpl.ID, tpl.Severity, "["+source+"]", tpl.Name)
				if len(tpl.Tags) > 0 {
					fmt.Fprintf(out, "  tags: %s\n", strings.Join(tpl.Tags, ", "))
				}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print templates as JSON")
	return command
}

func newSecurityAssetsCommand() *cobra.Command {
	var (
		asJSON bool
		limit  int
	)
	command := &cobra.Command{
		Use:   "assets",
		Short: "Show the persistent asset and exploration graph built from security runs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			graph, err := secops.NewStore(root).LoadGraph()
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(graph, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), secops.RenderGraphMarkdown(graph, limit))
			return err
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the graph as JSON")
	command.Flags().IntVar(&limit, "limit", 100, "Maximum assets and edges to print (0 = all)")
	return command
}

func newSecurityCoverageCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "coverage",
		Short: "Show which adapters have run against each authorized target",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			report, err := secops.NewService(root).Coverage()
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(report, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), secops.RenderCoverageMarkdown(report))
			return err
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print coverage as JSON")
	return command
}

type securityPlanFlags struct {
	active    bool
	strict    bool
	severity  []string
	tags      []string
	templates []string
	wordlist  string
	ports     string
	duration  int
	rateLimit int
	note      string
}

func (f *securityPlanFlags) bind(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&f.active, "active", false, "Confirm active requests for steps that need them")
	cmd.Flags().BoolVar(&f.strict, "strict", false, "Fail steps whose external tool is missing instead of skipping them")
	cmd.Flags().StringSliceVar(&f.severity, "severity", nil, "Severity filter for nuclei/templates steps")
	cmd.Flags().StringSliceVar(&f.tags, "tags", nil, "Tag filter for nuclei/templates steps")
	cmd.Flags().StringArrayVar(&f.templates, "template", nil, "Template selector/path for nuclei/templates steps (repeatable)")
	cmd.Flags().StringVar(&f.wordlist, "wordlist", "", "Workspace-relative wordlist for ffuf/gobuster steps")
	cmd.Flags().StringVar(&f.ports, "ports", "", "Port expression for nmap steps")
	cmd.Flags().IntVar(&f.duration, "duration", 0, "Per-step timeout in seconds")
	cmd.Flags().IntVar(&f.rateLimit, "rate-limit", 0, "Requests per second cap")
	cmd.Flags().StringVar(&f.note, "note", "", "Note about the purpose of this plan")
}

func (f securityPlanFlags) planRequest(preset, target string) secops.PlanRequest {
	return secops.PlanRequest{
		Preset: preset,
		Strict: f.strict,
		Request: secops.Request{
			Target:             target,
			Active:             f.active,
			Severity:           f.severity,
			Tags:               f.tags,
			Templates:          f.templates,
			Wordlist:           f.wordlist,
			Ports:              f.ports,
			MaxDurationSeconds: f.duration,
			RateLimit:          f.rateLimit,
			Note:               f.note,
		},
	}
}

func printPlan(cmd *cobra.Command, plan secops.Plan, asJSON bool) error {
	if asJSON {
		data, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	_, err := fmt.Fprint(cmd.OutOrStdout(), secops.RenderPlanMarkdown(plan))
	return err
}

func planExitError(plan secops.Plan) error {
	if plan.Status == secops.PlanFailed || plan.Status == secops.PlanCanceled {
		return fmt.Errorf("security plan %s finished with status %s", plan.ID, plan.Status)
	}
	return nil
}

func newSecurityBatchCommand() *cobra.Command {
	var (
		asJSON bool
		flags  securityPlanFlags
	)
	command := &cobra.Command{
		Use:   "batch <preset> <target>",
		Short: "Run a multi-adapter security preset against an authorized target",
		Long: "Create and execute a resumable plan from a built-in preset (web, recon, network, content, full). " +
			"Each step runs through the same scope, active-scan and evidence pipeline as `atlas security run`. " +
			"Missing external binaries are skipped unless --strict is set. Use `atlas security plan` to create, " +
			"resume or inspect plans separately.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			service := secops.NewService(root)
			plan, err := service.CreatePlan(flags.planRequest(args[0], args[1]))
			if err != nil {
				return err
			}
			plan, err = service.RunPlan(cmd.Context(), plan.ID)
			if err != nil {
				return err
			}
			if printErr := printPlan(cmd, plan, asJSON); printErr != nil {
				return printErr
			}
			return planExitError(plan)
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the plan as JSON")
	flags.bind(command)
	return command
}

func newSecurityPlanCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "plan",
		Short: "Create, inspect, resume or cancel resumable multi-adapter security plans",
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List recent plans",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			limit, _ := cmd.Flags().GetInt("limit")
			plans, err := secops.NewStore(root).ListPlans(limit)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("json") {
				asJSON, _ := cmd.Flags().GetBool("json")
				if asJSON {
					data, marshalErr := json.MarshalIndent(plans, "", "  ")
					if marshalErr != nil {
						return marshalErr
					}
					_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
					return err
				}
			}
			out := cmd.OutOrStdout()
			if len(plans) == 0 {
				fmt.Fprintln(out, "No security plans yet.")
				return nil
			}
			for _, plan := range plans {
				fmt.Fprintf(out, "%s | %s | %s | %s | steps=%d\n", plan.ID, plan.Preset, plan.Target, plan.Status, len(plan.Steps))
			}
			return nil
		},
	}
	list.Flags().Int("limit", 20, "Maximum number of plans")
	list.Flags().Bool("json", false, "Print plans as JSON")

	show := &cobra.Command{
		Use:   "show <plan-id>",
		Short: "Show one plan with step statuses and run ids",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := secops.NewStore(root).LoadPlan(args[0])
			if err != nil {
				return err
			}
			asJSON, _ := cmd.Flags().GetBool("json")
			return printPlan(cmd, plan, asJSON)
		},
	}
	show.Flags().Bool("json", false, "Print the plan as JSON")

	presets := &cobra.Command{
		Use:   "presets",
		Short: "List built-in plan presets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			presets := secops.Presets()
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				data, err := json.MarshalIndent(presets, "", "  ")
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			for _, preset := range presets {
				fmt.Fprintf(out, "%-8s %s — %s\n", preset.ID, preset.Name, strings.Join(preset.Adapters, ", "))
				fmt.Fprintf(out, "  %s\n", preset.Description)
			}
			return nil
		},
	}
	presets.Flags().Bool("json", false, "Print presets as JSON")

	var newJSON bool
	var newFlags securityPlanFlags
	create := &cobra.Command{
		Use:   "new <preset> <target>",
		Short: "Create a pending plan without running it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := secops.NewService(root).CreatePlan(newFlags.planRequest(args[0], args[1]))
			if err != nil {
				return err
			}
			return printPlan(cmd, plan, newJSON)
		},
	}
	create.Flags().BoolVar(&newJSON, "json", false, "Print the plan as JSON")
	newFlags.bind(create)

	for _, name := range []string{"run", "resume"} {
		verb := name
		runCmd := &cobra.Command{
			Use:   verb + " <plan-id>",
			Short: "Execute or resume a plan (completed steps are kept)",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				root, err := workflowRoot(cmd)
				if err != nil {
					return err
				}
				plan, err := secops.NewService(root).RunPlan(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				asJSON, _ := cmd.Flags().GetBool("json")
				if printErr := printPlan(cmd, plan, asJSON); printErr != nil {
					return printErr
				}
				return planExitError(plan)
			},
		}
		runCmd.Flags().Bool("json", false, "Print the plan as JSON")
		command.AddCommand(runCmd)
	}
	cancel := &cobra.Command{
		Use:   "cancel <plan-id>",
		Short: "Cancel a plan running in this process",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if err := secops.NewService(root).CancelPlan(args[0]); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Plan %s is canceling.\n", args[0])
			return err
		},
	}
	command.AddCommand(list, show, presets, create, cancel)
	return command
}

func newSecurityDiffCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "diff <base-run> <target-run>",
		Short: "Compare two security runs (new, resolved and unchanged findings)",
		Long: "Compare two persisted runs by finding identity. Use after a retest " +
			"or fix to see which findings were added, removed or unchanged. " +
			"Both arguments accept a run id or \"latest\".",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			base, err := store.LoadRun(args[0])
			if err != nil {
				return err
			}
			target, err := store.LoadRun(args[1])
			if err != nil {
				return err
			}
			diff := secops.DiffRuns(base, target)
			if asJSON {
				data, marshalErr := json.MarshalIndent(diff, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), secops.RenderDiffMarkdown(diff))
			return err
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the diff as JSON")
	return command
}

func newSecurityKBCommand() *cobra.Command {
	var asJSON bool
	var listLimit, searchLimit int
	command := &cobra.Command{
		Use:   "kb",
		Short: "Search Atlas's built-in OWASP and payload review reference",
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List reference topics",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			topics := secops.Topics()
			if listLimit > 0 && listLimit < len(topics) {
				topics = topics[:listLimit]
			}
			return printTopics(cmd, topics, asJSON)
		},
	}
	search := &cobra.Command{
		Use:   "search <query>",
		Short: "Search reference topics by keyword",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			topics := secops.SearchTopics(strings.Join(args, " "), searchLimit)
			return printTopics(cmd, topics, asJSON)
		},
	}
	show := &cobra.Command{
		Use:   "show <topic>",
		Short: "Show one reference topic",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			topic, ok := secops.FindTopic(args[0])
			if !ok {
				return fmt.Errorf("no reference topic with id %q; run `atlas security kb list`", args[0])
			}
			if asJSON {
				data, err := json.MarshalIndent(topic, "", "  ")
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s (%s)\n%s\n", topic.Title, topic.ID, topic.Summary)
			if len(topic.Checks) > 0 {
				fmt.Fprintln(out, "\nChecks:")
				for _, check := range topic.Checks {
					fmt.Fprintf(out, "  - %s\n", check)
				}
			}
			if len(topic.Validation) > 0 {
				fmt.Fprintln(out, "\nValidation:")
				for _, step := range topic.Validation {
					fmt.Fprintf(out, "  - %s\n", step)
				}
			}
			if len(topic.Probes) > 0 {
				fmt.Fprintln(out, "\nProbes (harmless detection markers for authorized tests):")
				for _, probe := range topic.Probes {
					fmt.Fprintf(out, "  - %s\n", probe)
				}
			}
			if topic.OWASP != "" {
				fmt.Fprintf(out, "\nOWASP: %s\n", topic.OWASP)
			}
			if topic.Payloads != "" {
				fmt.Fprintf(out, "Payloads All The Things: %s\n", topic.Payloads)
			}
			return nil
		},
	}
	list.Flags().BoolVar(&asJSON, "json", false, "Print topics as JSON")
	list.Flags().IntVar(&listLimit, "limit", 0, "Maximum number of topics")
	search.Flags().BoolVar(&asJSON, "json", false, "Print topics as JSON")
	search.Flags().IntVar(&searchLimit, "limit", 5, "Maximum number of results")
	show.Flags().BoolVar(&asJSON, "json", false, "Print the topic as JSON")
	command.AddCommand(list, search, show)
	return command
}

func printTopics(cmd *cobra.Command, topics []secops.Topic, asJSON bool) error {
	if asJSON {
		data, err := json.MarshalIndent(topics, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	out := cmd.OutOrStdout()
	if len(topics) == 0 {
		fmt.Fprintln(out, "No matching reference topics.")
		return nil
	}
	for _, topic := range topics {
		fmt.Fprintf(out, "%-24s %-22s %s\n", topic.ID, topic.Category, topic.Title)
		fmt.Fprintf(out, "  %s\n", topic.Summary)
	}
	return nil
}
