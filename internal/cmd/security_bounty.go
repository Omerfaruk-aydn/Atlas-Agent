package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/spf13/cobra"
)

func printSecurityJSON(w io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func newSecurityProgramCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "program",
		Short: "Manage the bug bounty / engagement profile and sync it into the authorized scope",
	}
	command.AddCommand(
		newSecurityProgramShowCommand(),
		newSecurityProgramSetCommand(),
		newSecurityProgramAddCommand(),
		newSecurityProgramRemoveCommand(),
		newSecurityProgramExcludeCommand(false),
		newSecurityProgramExcludeCommand(true),
		newSecurityProgramImportCommand(),
		newSecurityProgramSyncCommand(),
	)
	return command
}

func printProgram(cmd *cobra.Command, program secops.Program, scope *secops.Scope, store *secops.Store) error {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Program: %s\n", fallbackText(program.Name, "(unnamed)"))
	if program.Platform != "" {
		fmt.Fprintf(out, "Platform: %s\n", program.Platform)
	}
	if program.Handle != "" {
		fmt.Fprintf(out, "Handle: %s\n", program.Handle)
	}
	if program.URL != "" {
		fmt.Fprintf(out, "URL: %s\n", program.URL)
	}
	if program.Policy != "" {
		fmt.Fprintf(out, "Policy: %s\n", program.Policy)
	}
	if program.RateLimit > 0 {
		fmt.Fprintf(out, "Rate limit: %d req/s\n", program.RateLimit)
	}
	if program.Notes != "" {
		fmt.Fprintf(out, "Notes: %s\n", program.Notes)
	}
	fmt.Fprintf(out, "In-scope assets (%d):\n", len(program.InScope))
	for _, asset := range program.InScope {
		line := fmt.Sprintf("  - %s [%s]", asset.Target, fallbackText(asset.Type, "web"))
		if asset.Note != "" {
			line += " â€” " + asset.Note
		}
		fmt.Fprintln(out, line)
	}
	if len(program.OutOfScope) > 0 {
		fmt.Fprintf(out, "Out-of-scope (%d):\n", len(program.OutOfScope))
		for _, target := range program.OutOfScope {
			fmt.Fprintf(out, "  - %s\n", target)
		}
	}
	fmt.Fprintf(out, "Profile file: %s\n", store.ProgramPath())
	if scope != nil {
		fmt.Fprintf(out, "Workspace scope targets: %d, exclusions: %d\n", len(scope.Targets), len(scope.Exclude))
	}
	return nil
}

func fallbackText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func newSecurityProgramShowCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "show",
		Short: "Show the program profile and the workspace scope",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			program, err := store.LoadProgram()
			if err != nil {
				return err
			}
			scope, err := store.LoadScope()
			if err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), map[string]any{"program": program, "scope": scope, "program_file": store.ProgramPath()})
			}
			return printProgram(cmd, program, &scope, store)
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityProgramSetCommand() *cobra.Command {
	var (
		name, platform, handle, url, policy, notes string
		rateLimit                                  int
		syncScope                                  bool
		asJSON                                     bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "Update program metadata (name, platform, handle, url, policy, notes, rate limit)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			program, err := store.LoadProgram()
			if err != nil {
				return err
			}
			flags := cmd.Flags()
			if flags.Changed("name") {
				program.Name = name
			}
			if flags.Changed("platform") {
				program.Platform = platform
			}
			if flags.Changed("handle") {
				program.Handle = handle
			}
			if flags.Changed("url") {
				program.URL = url
			}
			if flags.Changed("policy") {
				program.Policy = policy
			}
			if flags.Changed("notes") {
				program.Notes = notes
			}
			if flags.Changed("rate-limit") {
				program.RateLimit = rateLimit
			}
			if syncScope {
				scope, scopeErr := store.LoadScope()
				if scopeErr != nil {
					return scopeErr
				}
				scope = secops.ApplyProgramToScope(scope, program)
				if saveErr := store.SaveScope(scope); saveErr != nil {
					return saveErr
				}
			}
			if err := store.SaveProgram(program); err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), program)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Program profile saved.")
			return printProgram(cmd, program, nil, store)
		},
	}
	command.Flags().StringVar(&name, "name", "", "Program name")
	command.Flags().StringVar(&platform, "platform", "", "Platform (hackerone, bugcrowd, intigriti, yeswehack, private, other)")
	command.Flags().StringVar(&handle, "handle", "", "Program handle or reference")
	command.Flags().StringVar(&url, "url", "", "Program page URL")
	command.Flags().StringVar(&policy, "policy", "", "Policy/rules URL or short text")
	command.Flags().StringVar(&notes, "notes", "", "Engagement notes and testing rules")
	command.Flags().IntVar(&rateLimit, "rate-limit", 0, "Requests-per-second cap (0-1000)")
	command.Flags().BoolVar(&syncScope, "sync", false, "Also apply the program scope to the workspace scope")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityProgramAddCommand() *cobra.Command {
	var assetType, note string
	var asJSON bool
	command := &cobra.Command{
		Use:   "add <target>",
		Short: "Add an in-scope asset to the program profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			program, err := store.LoadProgram()
			if err != nil {
				return err
			}
			if err := program.AddAsset(secops.ProgramAsset{Target: args[0], Type: assetType, Note: note}); err != nil {
				return err
			}
			if err := store.SaveProgram(program); err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), program)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added in-scope asset %s.\n", args[0])
			return printProgram(cmd, program, nil, store)
		},
	}
	command.Flags().StringVar(&assetType, "type", "web", "Asset type: web, api, mobile, source, network, cloud or other")
	command.Flags().StringVar(&note, "note", "", "Optional note about the asset")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityProgramRemoveCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "remove <target>",
		Short: "Remove an in-scope asset from the program profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			program, err := store.LoadProgram()
			if err != nil {
				return err
			}
			removed, err := program.RemoveAsset(args[0])
			if err != nil {
				return err
			}
			if !removed {
				return fmt.Errorf("asset %q is not in the program", args[0])
			}
			if err := store.SaveProgram(program); err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), program)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed in-scope asset %s.\n", args[0])
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityProgramExcludeCommand(unexclude bool) *cobra.Command {
	var asJSON bool
	use := "exclude"
	short := "Add out-of-scope targets that stay excluded even when a wildcard covers them"
	if unexclude {
		use = "unexclude"
		short = "Remove out-of-scope targets from the program profile"
	}
	command := &cobra.Command{
		Use:   use + " <target>...",
		Short: short,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			program, err := store.LoadProgram()
			if err != nil {
				return err
			}
			if unexclude {
				remove := map[string]bool{}
				for _, target := range args {
					canonical, parseErr := secops.ParseScopeTarget(target)
					if parseErr != nil {
						return parseErr
					}
					remove[strings.ToLower(canonical)] = true
				}
				kept := make([]string, 0, len(program.OutOfScope))
				for _, existing := range program.OutOfScope {
					if !remove[strings.ToLower(existing)] {
						kept = append(kept, existing)
					}
				}
				program.OutOfScope = kept
			} else {
				program.OutOfScope = append(program.OutOfScope, args...)
			}
			if err := store.SaveProgram(program); err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), program)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Program out-of-scope entries: %d.\n", len(program.OutOfScope))
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityProgramImportCommand() *cobra.Command {
	var (
		syncScope                                  bool
		name, platform, handle, url, policy, notes string
		asJSON                                     bool
	)
	command := &cobra.Command{
		Use:   "import <file>",
		Short: "Import a JSON/YAML program document or a plain target list (!target = out of scope)",
		Long: "Import a program scope file. JSON/YAML documents may set name, platform, handle, url, policy, " +
			"rate_limit, notes, in_scope (targets or objects with target/type/note), out_of_scope and targets. " +
			"Plain text files contain one target per line as target[,type[,note]]; prefix !target for out-of-scope " +
			"entries and # for comments. Use --sync to copy the imported scope into the workspace scope.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return fmt.Errorf("reading program file: %w", err)
			}
			imported, err := secops.ParseProgramImport(data, args[0])
			if err != nil {
				return err
			}
			program := imported.Program
			flags := cmd.Flags()
			if flags.Changed("name") {
				program.Name = name
			}
			if flags.Changed("platform") {
				program.Platform = platform
			}
			if flags.Changed("handle") {
				program.Handle = handle
			}
			if flags.Changed("url") {
				program.URL = url
			}
			if flags.Changed("policy") {
				program.Policy = policy
			}
			if flags.Changed("notes") {
				program.Notes = notes
			}
			store := secops.NewStore(root)
			if err := store.SaveProgram(program); err != nil {
				return err
			}
			var scope *secops.Scope
			if syncScope {
				loaded, scopeErr := store.LoadScope()
				if scopeErr != nil {
					return scopeErr
				}
				loaded = secops.ApplyProgramToScope(loaded, program)
				if saveErr := store.SaveScope(loaded); saveErr != nil {
					return saveErr
				}
				scope = &loaded
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), map[string]any{"format": imported.Format, "program": program, "scope": scope})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Imported program (%s format): %d in-scope asset(s), %d out-of-scope.\n", imported.Format, len(program.InScope), len(program.OutOfScope))
			if scope != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "Workspace scope synced: %d target(s), %d exclusion(s).\n", len(scope.Targets), len(scope.Exclude))
			}
			return printProgram(cmd, program, scope, store)
		},
	}
	command.Flags().BoolVar(&syncScope, "sync", false, "Apply the imported in-scope and out-of-scope assets to the workspace scope")
	command.Flags().StringVar(&name, "name", "", "Override program name")
	command.Flags().StringVar(&platform, "platform", "", "Override platform")
	command.Flags().StringVar(&handle, "handle", "", "Override handle")
	command.Flags().StringVar(&url, "url", "", "Override program URL")
	command.Flags().StringVar(&policy, "policy", "", "Override policy")
	command.Flags().StringVar(&notes, "notes", "", "Override notes")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityProgramSyncCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "sync",
		Short: "Copy in-scope/out-of-scope program assets into the workspace authorized scope",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			program, err := store.LoadProgram()
			if err != nil {
				return err
			}
			if len(program.InScope) == 0 {
				return fmt.Errorf("program has no in-scope assets; add assets before syncing")
			}
			scope, err := store.LoadScope()
			if err != nil {
				return err
			}
			scope = secops.ApplyProgramToScope(scope, program)
			if err := store.SaveScope(scope); err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), map[string]any{"program": program, "scope": scope})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Synced workspace scope: %d target(s), %d exclusion(s). allow_active=%t.\n", len(scope.Targets), len(scope.Exclude), scope.AllowActive)
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityTriageCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "triage",
		Short: "List, show or update finding triage (status, CVSS, CWE, impact, steps, PoC, notes)",
	}
	command.AddCommand(newSecurityTriageListCommand(), newSecurityTriageShowCommand(), newSecurityTriageSetCommand())
	return command
}

func newSecurityTriageListCommand() *cobra.Command {
	var status string
	var asJSON bool
	var limit int
	command := &cobra.Command{
		Use:   "list",
		Short: "List triage records with status, CVSS and validation history",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			records, err := secops.NewStore(root).ListTriage()
			if err != nil {
				return err
			}
			if status != "" {
				if _, err := secops.ParseTriageStatus(status); err != nil {
					return err
				}
				filtered := records[:0]
				for _, record := range records {
					if string(record.Status) == strings.ToLower(status) {
						filtered = append(filtered, record)
					}
				}
				records = filtered
			}
			if limit > 0 && len(records) > limit {
				records = records[:limit]
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), records)
			}
			out := cmd.OutOrStdout()
			if len(records) == 0 {
				fmt.Fprintln(out, "No triage records.")
				return nil
			}
			for _, record := range records {
				cvss := ""
				if record.CVSS != "" {
					cvss = fmt.Sprintf(" cvss=%.1f(%s)", record.CVSSScore, record.CVSSRating)
				}
				fmt.Fprintf(out, "%s [%s] %s | %s | target=%s | run=%s | validations=%d%s\n", record.Key, strings.ToUpper(string(record.Severity)), record.Status, record.Title, record.Target, record.RunID, len(record.Validations), cvss)
				if record.Template != "" {
					fmt.Fprintf(out, "  template: %s\n", record.Template)
				}
				if len(record.CWE) > 0 {
					fmt.Fprintf(out, "  cwe: %s\n", strings.Join(record.CWE, ", "))
				}
				if len(record.Validations) > 0 {
					last := record.Validations[len(record.Validations)-1]
					fmt.Fprintf(out, "  last validation: %s (%s) â€” %s (evidence %s, sha256 %s)\n", last.Status, last.Kind, last.Summary, last.EvidenceID, last.SHA256)
				}
			}
			return nil
		},
	}
	command.Flags().StringVar(&status, "status", "", "Filter by triage status: unconfirmed, confirmed, rejected, duplicate or fixed")
	command.Flags().IntVar(&limit, "limit", 0, "Maximum records to show")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityTriageShowCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "show <key>",
		Short: "Show one triage record by finding key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			records, err := secops.NewStore(root).LoadTriage()
			if err != nil {
				return err
			}
			record, ok := records[args[0]]
			if !ok {
				return fmt.Errorf("no triage record with key %q", args[0])
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), record)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Key: %s\nStatus: %s\nSeverity: %s\nTitle: %s\nTarget: %s\nRun: %s\n", record.Key, record.Status, record.Severity, record.Title, record.Target, record.RunID)
			if record.CVSS != "" {
				fmt.Fprintf(out, "CVSS: %s (%.1f %s)\n", record.CVSS, record.CVSSScore, record.CVSSRating)
			}
			if len(record.CWE) > 0 {
				fmt.Fprintf(out, "CWE: %s\n", strings.Join(record.CWE, ", "))
			}
			if record.Impact != "" {
				fmt.Fprintf(out, "Impact: %s\n", record.Impact)
			}
			if record.Steps != "" {
				fmt.Fprintf(out, "Steps:\n%s\n", record.Steps)
			}
			if record.ProofOfConcept != "" {
				fmt.Fprintf(out, "PoC:\n%s\n", record.ProofOfConcept)
			}
			if record.Notes != "" {
				fmt.Fprintf(out, "Notes: %s\n", record.Notes)
			}
			if record.DuplicateOf != "" {
				fmt.Fprintf(out, "Duplicate of: %s\n", record.DuplicateOf)
			}
			for _, validation := range record.Validations {
				fmt.Fprintf(out, "\nValidation %s [%s/%s] %s\n  evidence: %s sha256=%s\n  request: %s\n", validation.ID, validation.Kind, validation.Status, validation.Summary, validation.EvidenceID, validation.SHA256, strings.ReplaceAll(validation.Request, "\n", "\n    "))
				if validation.Response != "" {
					fmt.Fprintf(out, "  response:\n    %s\n", strings.ReplaceAll(validation.Response, "\n", "\n    "))
				}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityTriageSetCommand() *cobra.Command {
	var (
		runID, findingID, key            string
		status, severity, cvss           string
		clearCVSS                        bool
		cwe                              []string
		impact, steps, notes, poc, dupOf string
		asJSON                           bool
	)
	command := &cobra.Command{
		Use:   "set [key]",
		Short: "Update triage metadata for a finding",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			update := secops.TriageUpdate{RunID: runID, FindingID: findingID, Key: key}
			if len(args) == 1 {
				update.Key = args[0]
			}
			flags := cmd.Flags()
			if flags.Changed("status") {
				update.Status = status
			}
			if flags.Changed("severity") {
				update.Severity = severity
			}
			if flags.Changed("cvss") {
				update.CVSS = cvss
			}
			update.ClearCVSS = clearCVSS
			if flags.Changed("cwe") {
				update.CWE = cwe
			}
			if flags.Changed("impact") {
				update.Impact = &impact
			}
			if flags.Changed("steps") {
				update.Steps = &steps
			}
			if flags.Changed("notes") {
				update.Notes = &notes
			}
			if flags.Changed("poc") {
				update.ProofOfConcept = &poc
			}
			if flags.Changed("duplicate-of") {
				update.DuplicateOf = &dupOf
			}
			if update.Key == "" && update.FindingID == "" {
				return fmt.Errorf("a finding key argument or --finding is required")
			}
			record, err := secops.NewService(root).UpdateTriage(cmd.Context(), update)
			if err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), record)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Triage %s updated: status=%s severity=%s", record.Key, record.Status, record.Severity)
			if record.CVSS != "" {
				fmt.Fprintf(cmd.OutOrStdout(), " cvss=%.1f(%s)", record.CVSSScore, record.CVSSRating)
			}
			fmt.Fprintln(cmd.OutOrStdout())
			return nil
		},
	}
	command.Flags().StringVar(&runID, "run", "", "Run id (default latest)")
	command.Flags().StringVar(&findingID, "finding", "", "Finding id inside the run")
	command.Flags().StringVar(&key, "key", "", "Finding triage key (K-...)")
	command.Flags().StringVar(&status, "status", "", "Triage status: unconfirmed, confirmed, rejected, duplicate or fixed")
	command.Flags().StringVar(&severity, "severity", "", "Severity override: critical, high, medium, low or info")
	command.Flags().StringVar(&cvss, "cvss", "", "CVSS 3.1 base vector, e.g. CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H")
	command.Flags().BoolVar(&clearCVSS, "clear-cvss", false, "Remove stored CVSS vector and score")
	command.Flags().StringSliceVar(&cwe, "cwe", nil, "CWE identifiers (replaces the list)")
	command.Flags().StringVar(&impact, "impact", "", "Impact statement for the report")
	command.Flags().StringVar(&steps, "steps", "", "Steps to reproduce for the report")
	command.Flags().StringVar(&notes, "notes", "", "Internal notes")
	command.Flags().StringVar(&poc, "poc", "", "Proof-of-concept description or commands")
	command.Flags().StringVar(&dupOf, "duplicate-of", "", "Reference of the duplicate finding")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityValidateCommand() *cobra.Command {
	var (
		runID, findingID, key           string
		kind, method, url, cookie, body string
		headers, contains, notContains  []string
		regex, note                     string
		expectStatus                    []int
		oob                             bool
		waitMS                          int
		asJSON                          bool
	)
	command := &cobra.Command{
		Use:   "validate [key]",
		Short: "Validate a finding with a scope-gated controlled proof request",
		Long: "Send a controlled proof request for a finding and record the outcome on the run and triage record. " +
			"kind=auto replays the matched location and evaluates native template matchers when available; " +
			"kind=request sends the given URL/method/body and judges expect-status/contains/not-contains/regex; " +
			"kind=oob expands {{CallbackURL}}/{{CallbackHost}} and confirms when a callback arrives. " +
			"Active requests require allow_active in the workspace scope.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				if key == "" && findingID == "" {
					key = args[0]
				} else if runID == "" {
					runID = args[0]
				}
			}
			if findingID == "" && key == "" {
				return fmt.Errorf("a finding key argument, --finding or --key is required")
			}
			parsedHeaders, err := parseSecurityHeaderFlags(headers)
			if err != nil {
				return err
			}
			req := secops.ValidateRequest{
				RunID: runID, FindingID: findingID, Key: key, Kind: kind, Method: method, URL: url,
				Headers: parsedHeaders, Cookies: cookie, Body: body, BodyContains: contains, BodyNotContains: notContains,
				Regex: regex, ExpectStatus: expectStatus, OOB: oob, WaitMS: waitMS, Note: note,
			}
			outcome, err := secops.NewService(root).ValidateFinding(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), outcome)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Validation %s: %s\n", outcome.Validation.ID, strings.ToUpper(outcome.Validation.Status))
			fmt.Fprintf(out, "Kind: %s\nSummary: %s\n", outcome.Validation.Kind, outcome.Validation.Summary)
			fmt.Fprintf(out, "Finding: %s (%s) -> %s\n", outcome.FindingID, outcome.Key, outcome.FindingStatus)
			fmt.Fprintf(out, "Triage status: %s\n", outcome.Triage.Status)
			fmt.Fprintf(out, "Evidence: %s sha256=%s\n", outcome.Validation.EvidenceID, outcome.Validation.SHA256)
			if outcome.Validation.Request != "" {
				fmt.Fprintf(out, "\nRequest:\n%s\n", outcome.Validation.Request)
			}
			if outcome.Validation.Response != "" {
				fmt.Fprintf(out, "\nResponse:\n%s\n", outcome.Validation.Response)
			}
			if outcome.Validation.Status == secops.ValidationInconclusive {
				fmt.Fprintln(out, "\nInconclusive is not confirmation: refine --url/--contains/--regex/--expect-status, use --oob with {{CallbackURL}}, or validate manually.")
			}
			return nil
		},
	}
	command.Flags().StringVar(&runID, "run", "", "Run id (default latest)")
	command.Flags().StringVar(&findingID, "finding", "", "Finding id inside the run")
	command.Flags().StringVar(&key, "key", "", "Finding triage key (K-...)")
	command.Flags().StringVar(&kind, "kind", "auto", "Validation kind: auto, replay, request or oob")
	command.Flags().StringVar(&method, "method", "", "HTTP method for the proof request (default GET)")
	command.Flags().StringVar(&url, "url", "", "In-scope URL to request (default finding matched location; {{CallbackURL}}/{{CallbackHost}} expand with --oob)")
	command.Flags().StringArrayVar(&headers, "header", nil, "Extra request header Name: Value (repeatable, redacted)")
	command.Flags().StringVar(&cookie, "cookie", "", "Cookie header for the proof request (redacted)")
	command.Flags().StringVar(&body, "body", "", "Request body (POST/PUT/PATCH/DELETE, max 16 KiB)")
	command.Flags().StringArrayVar(&contains, "contains", nil, "Response body must contain this string (repeatable)")
	command.Flags().StringArrayVar(&notContains, "not-contains", nil, "Response body must not contain this string (repeatable)")
	command.Flags().StringVar(&regex, "regex", "", "Response body must match this regex")
	command.Flags().IntSliceVar(&expectStatus, "expect-status", nil, "Acceptable response status codes (comma-separated)")
	command.Flags().BoolVar(&oob, "oob", false, "Expand callback placeholders and confirm on an out-of-band callback")
	command.Flags().IntVar(&waitMS, "wait-ms", 0, "OOB wait window in milliseconds (100-10000)")
	command.Flags().StringVar(&note, "note", "", "What this validation proves")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityRetestCommand() *cobra.Command {
	var (
		runID        string
		headers      []string
		cookie, note string
		asJSON       bool
	)
	command := &cobra.Command{
		Use:   "retest [run-id]",
		Short: "Re-run a previous run's adapter and compare findings; confirmed resolved findings become fixed",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if runID == "" && len(args) == 1 {
				runID = args[0]
			}
			if runID == "" {
				runID = "latest"
			}
			parsedHeaders, err := parseSecurityHeaderFlags(headers)
			if err != nil {
				return err
			}
			result, err := secops.NewService(root).Retest(cmd.Context(), secops.RetestRequest{RunID: runID, Headers: parsedHeaders, Cookies: cookie, Note: note})
			if err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), result)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), secops.RenderRetestMarkdown(result))
			return err
		},
	}
	command.Flags().StringVar(&runID, "run", "", "Baseline run id (default latest)")
	command.Flags().StringArrayVar(&headers, "header", nil, "Extra request header Name: Value overriding stored options (repeatable; credentials are not stored in runs)")
	command.Flags().StringVar(&cookie, "cookie", "", "Cookie header overriding stored options")
	command.Flags().StringVar(&note, "note", "", "Note for the retest run")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityScriptCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "script",
		Short: "Manage workspace security scripts for the native script adapter (.atlas/security/scripts)",
	}
	command.AddCommand(newSecurityScriptListCommand(), newSecurityScriptShowCommand(), newSecurityScriptSetCommand(), newSecurityScriptRemoveCommand())
	return command
}

func newSecurityScriptListCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "list",
		Short: "List workspace security scripts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			scripts, err := store.ListScripts()
			if err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), map[string]any{"directory": store.ScriptsDir(), "scripts": scripts})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Scripts in %s (%d):\n", store.ScriptsDir(), len(scripts))
			for _, script := range scripts {
				fmt.Fprintf(out, "- %s | %d bytes | %s | sha256=%s\n", script.Name, script.Size, script.Interpreter, script.SHA256)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityScriptShowCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "show <name>",
		Short: "Print one workspace security script",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			data, err := secops.NewStore(root).LoadScript(args[0])
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	return command
}

func newSecurityScriptSetCommand() *cobra.Command {
	var file string
	command := &cobra.Command{
		Use:   "set <name>",
		Short: "Save a workspace security script from a file or stdin (--file -)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			var data []byte
			if file == "-" || file == "" {
				data, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 129<<10))
			} else {
				data, err = os.ReadFile(file)
			}
			if err != nil {
				return err
			}
			info, err := secops.NewStore(root).SaveScript(args[0], data)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Saved script %s (%d bytes, %s, sha256 %s).\n", info.Name, info.Size, info.Interpreter, info.SHA256)
			return nil
		},
	}
	command.Flags().StringVar(&file, "file", "-", "Script source file, or - to read stdin")
	return command
}

func newSecurityScriptRemoveCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "remove <name>",
		Short: "Delete a workspace security script",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if err := secops.NewStore(root).DeleteScript(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed script %s.\n", args[0])
			return nil
		},
	}
	return command
}

func newSecurityProxyCommand() *cobra.Command {
	var (
		listen       string
		duration     time.Duration
		captureBody  bool
		maxRecords   int
		maxBodyBytes int
		noSave       bool
	)
	command := &cobra.Command{
		Use:   "proxy",
		Short: "Start the local scope-enforcing recording proxy (HTTP/HTTPS MITM) and save a traffic log",
		Long: "Start an in-process HTTP/HTTPS intercepting proxy on a loopback address. Every request and CONNECT " +
			"is checked against the workspace scope before forwarding; out-of-scope requests are blocked and recorded. " +
			"The workspace CA (.atlas/security/ca/atlas-ca.crt) signs leaf certificates for authorized hosts; point " +
			"clients' HTTP_PROXY/HTTPS_PROXY at the printed URL and trust the CA file. Headers and bodies are redacted " +
			"before recording. The proxy stops on Ctrl+C or --duration and saves .atlas/security/traffic/<id>.json " +
			"unless --no-save is set. Browser and script adapters use the same engine automatically.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if duration < time.Second || duration > 2*time.Hour {
				return fmt.Errorf("--duration must be between 1s and 2h")
			}
			store := secops.NewStore(root)
			scope, err := store.LoadScope()
			if err != nil {
				return err
			}
			if len(scope.Targets) == 0 {
				return secops.ErrScopeEmpty
			}
			signalCtx, stopSignals := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stopSignals()
			proxy, err := secops.StartRecordingProxy(signalCtx, root, scope.Check, secops.ProxyOptions{
				Listen: listen, CaptureBodies: captureBody, MaxRecords: maxRecords, MaxBodyBytes: maxBodyBytes,
			})
			if err != nil {
				return err
			}
			errOut := cmd.ErrOrStderr()
			fmt.Fprintf(errOut, "Recording proxy listening on %s\n", proxy.URL())
			fmt.Fprintf(errOut, "CA certificate: %s\n", proxy.CAFile())
			fmt.Fprintf(errOut, "Authorized targets: %s\n", strings.Join(scope.Targets, ", "))
			if len(scope.Exclude) > 0 {
				fmt.Fprintf(errOut, "Excluded targets: %s\n", strings.Join(scope.Exclude, ", "))
			}
			fmt.Fprintf(errOut, "Set HTTP_PROXY=%s and HTTPS_PROXY=%s, trust the CA, then press Ctrl+C or wait %s.\n", proxy.URL(), proxy.URL(), duration)
			ctx, cancel := context.WithTimeout(signalCtx, duration)
			defer cancel()
			<-ctx.Done()
			if closeErr := proxy.Close(); closeErr != nil {
				return closeErr
			}
			log := proxy.Log()
			log.FinishedAt = time.Now().UTC()
			out := cmd.OutOrStdout()
			summary := log.Summarize()
			fmt.Fprintf(out, "Traffic log %s: %d request(s), %d blocked, %d dropped.\n", log.ID, summary.Requests, summary.Blocked, summary.Dropped)
			if !noSave {
				if saveErr := store.SaveTrafficLog(log); saveErr != nil {
					return saveErr
				}
				fmt.Fprintf(out, "Saved to .atlas/security/traffic/%s.json (inspect with `atlas security traffic show %s`).\n", log.ID, log.ID)
			}
			return nil
		},
	}
	command.Flags().StringVar(&listen, "listen", "127.0.0.1:0", "Loopback listen address host:port (default ephemeral 127.0.0.1:0)")
	command.Flags().DurationVar(&duration, "duration", 10*time.Minute, "Stop after this duration (1s-2h) or on Ctrl+C")
	command.Flags().BoolVar(&captureBody, "capture-body", true, "Record redacted request/response bodies")
	command.Flags().IntVar(&maxRecords, "max-records", 250, "Maximum recorded requests (1-1000)")
	command.Flags().IntVar(&maxBodyBytes, "max-body", 64<<10, "Maximum captured body bytes per request/response")
	command.Flags().BoolVar(&noSave, "no-save", false, "Do not persist the traffic log under .atlas/security/traffic")
	return command
}

func newSecurityTrafficCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "traffic",
		Short: "Inspect traffic logs recorded by the local MITM recording proxy",
	}
	command.AddCommand(newSecurityTrafficListCommand(), newSecurityTrafficShowCommand(), newSecurityTrafficRemoveCommand())
	return command
}

func newSecurityTrafficListCommand() *cobra.Command {
	var asJSON bool
	var limit int
	command := &cobra.Command{
		Use:   "list",
		Short: "List persisted traffic logs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			logs, err := secops.NewStore(root).ListTrafficLogs(limit)
			if err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), logs)
			}
			out := cmd.OutOrStdout()
			if len(logs) == 0 {
				fmt.Fprintln(out, "No traffic logs recorded.")
				return nil
			}
			for _, log := range logs {
				fmt.Fprintf(out, "%s | listen=%s | requests=%d | blocked=%d | dropped=%d | started=%s\n", log.ID, log.Listen, log.Requests, log.Blocked, log.Dropped, log.StartedAt.UTC().Format(time.RFC3339))
			}
			return nil
		},
	}
	command.Flags().IntVar(&limit, "limit", 20, "Maximum logs to list")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityTrafficShowCommand() *cobra.Command {
	var asJSON bool
	var limit int
	command := &cobra.Command{
		Use:   "show <id>",
		Short: "Show one traffic log (records are already redacted)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			log, err := secops.NewStore(root).LoadTrafficLog(args[0])
			if err != nil {
				return err
			}
			if asJSON {
				return printSecurityJSON(cmd.OutOrStdout(), log)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), secops.RenderTrafficLogMarkdown(log, limit))
			return err
		},
	}
	command.Flags().IntVar(&limit, "limit", 60, "Maximum records to show")
	command.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	return command
}

func newSecurityTrafficRemoveCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "remove <id>",
		Short: "Delete one persisted traffic log",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if err := secops.NewStore(root).DeleteTrafficLog(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed traffic log %s.\n", args[0])
			return nil
		},
	}
	return command
}
