package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/spf13/cobra"
)

func newDebugCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "debug",
		Short: "Evidence-backed debug workbench: bug cases, diagnostics, git bisect and reports",
		Long: "Debug cases, hypotheses, hashed evidence, diagnostic runs, automated git bisect, " +
			"source bug-pattern scan, environment snapshots and verification live under " +
			".atlas/debug. Agent tools (debug_case, debug_run, debug_results), the REST API, web UI " +
			"and MCP use the same store. The model can work as a debugging expert: analyze " +
			"traces/logs, reproduce failures, rank suspect commits, bisect, record proven root " +
			"causes and verify fixes.",
	}
	command.AddCommand(
		newDebugCaseCommand(),
		newDebugAnalyzeCommand(),
		newDebugLogsCommand(),
		newDebugReproCommand(),
		newDebugVerifyCommand(),
		newDebugGitCommand(),
		newDebugBisectCommand(),
		newDebugScanCommand(),
		newDebugEnvironmentCommand(),
		newDebugSymbolizeCommand(),
		newDebugMinidumpCommand(),
		newDebugEvidenceCommand(),
		newDebugHypothesisCommand(),
		newDebugRootCauseCommand(),
		newDebugFixCommand(),
		newDebugDapCommand(),
		newDebugReportCommand(),
		newDebugReferenceCommand(),
		newDebugSimilarCommand(),
		newDebugMCPCommand(),
	)
	return command
}

func init() { rootCmd.AddCommand(newDebugCommand()) }

func printDebugJSON(cmd *cobra.Command, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func debugRoot(cmd *cobra.Command) (string, *debugops.Service, error) {
	root, err := workflowRoot(cmd)
	if err != nil {
		return "", nil, err
	}
	return root, debugops.NewService(root), nil
}

func splitDebugList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func readMaybeStdin(cmd *cobra.Command, path string, limit int) (string, error) {
	if path == "" || path == "-" {
		data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), int64(limit)+1))
		if err != nil {
			return "", err
		}
		if len(data) > limit {
			data = data[:limit]
		}
		return string(data), nil
	}
	root, err := workflowRoot(cmd)
	if err != nil {
		return "", err
	}
	raw := filepath.FromSlash(path)
	abs := raw
	if !filepath.IsAbs(raw) {
		abs = filepath.Join(root, raw)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	if len(data) > limit {
		data = data[:limit]
	}
	return string(data), nil
}

// --- case ---

func newDebugCaseCommand() *cobra.Command {
	command := &cobra.Command{Use: "case", Short: "Create, update, inspect or delete debug cases"}
	command.AddCommand(
		newDebugCaseListCommand(),
		newDebugCaseShowCommand(),
		newDebugCaseNewCommand(),
		newDebugCaseUpdateCommand(),
		newDebugCaseNoteCommand(),
		newDebugCaseDeleteCommand(),
	)
	return command
}

func newDebugCaseListCommand() *cobra.Command {
	var status, severity, component, query, format string
	var limit int
	command := &cobra.Command{
		Use:   "list",
		Short: "List debug cases",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			cases, err := svc.Store().ListCases(debugops.MaxCasesList)
			if err != nil {
				return err
			}
			cases = debugops.FilterCases(cases, status, severity, component, query)
			if strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, cases)
			}
			if len(cases) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No debug cases yet. Create one with `atlas debug case new <title>` or `atlas debug analyze <file>`.")
				return nil
			}
			out := cmd.OutOrStdout()
			if limit > 0 && len(cases) > limit {
				cases = cases[:limit]
			}
			fmt.Fprintf(out, "Debug cases (%d):\n", len(cases))
			for _, c := range cases {
				extra := ""
				if c.RootCauseState != "" {
					extra += " root_cause=" + c.RootCauseState
				}
				if c.Verified {
					extra += " verified"
				}
				if c.Component != "" {
					extra += " component=" + c.Component
				}
				fmt.Fprintf(out, "- %s | %s | %s [%s] | evidence=%d open_hypotheses=%d runs=%d | %s | sig=%s%s\n",
					c.ID, c.Severity, c.Status, c.Language, c.Evidence, c.OpenHypotheses, c.Runs, c.Title, c.Signature, extra)
			}
			return nil
		},
	}
	command.Flags().StringVar(&status, "status", "", "Filter by status")
	command.Flags().StringVar(&severity, "severity", "", "Filter by severity")
	command.Flags().StringVar(&component, "component", "", "Filter by component substring")
	command.Flags().StringVar(&query, "query", "", "Search title/id/signature/category")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().IntVar(&limit, "limit", 0, "Limit number of cases shown (0 = all)")
	return command
}

func newDebugCaseShowCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "show <case-id>",
		Short: "Show one debug case",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			c, err := svc.Store().LoadCase(args[0])
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, c)
			}
			rendered, err := svc.Report(c.ID, "md")
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), rendered)
			return err
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the case as JSON")
	return command
}

func newDebugCaseNewCommand() *cobra.Command {
	var input debugops.CaseInput
	var tags, errorFile string
	var asJSON bool
	command := &cobra.Command{
		Use:   "new <title>",
		Short: "Create a debug case",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			input.Title = strings.Join(args, " ")
			if errorFile != "" {
				text, readErr := readMaybeStdin(cmd, errorFile, debugops.MaxAnalysisInput)
				if readErr != nil {
					return readErr
				}
				input.Error = text
			}
			if tags != "" {
				input.Tags = splitDebugList(tags)
			}
			c, err := svc.CreateCase(input)
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, c)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Created debug case %s\nSignature: %s\nSeverity: %s\nStatus: %s\n", c.ID, c.Signature, c.Severity, c.Status)
			if c.Component != "" {
				fmt.Fprintf(out, "Component: %s\n", c.Component)
			}
			fmt.Fprintf(out, "Title: %s\n", c.Title)
			return nil
		},
	}
	command.Flags().StringVar(&input.Summary, "summary", "", "Context and what is known")
	command.Flags().StringVar(&input.Severity, "severity", "", "critical|high|medium|low|info")
	command.Flags().StringVar(&input.Language, "language", "", "go|javascript|typescript|python|java|kotlin|dotnet|rust|c|cpp|ruby|php|auto")
	command.Flags().StringVar(&input.Component, "component", "", "Affected component or service")
	command.Flags().StringVar(&input.Environment, "environment", "", "Runtime/OS/browser/deployment details")
	command.Flags().StringVar(&input.Revision, "revision", "", "Git commit or version")
	command.Flags().StringVar(&input.ReproCommand, "repro", "", "Reproduction command or request")
	command.Flags().StringVar(&input.Trigger, "trigger", "", "Triggering input or sequence")
	command.Flags().StringVar(&input.Expected, "expected", "", "Expected behavior")
	command.Flags().StringVar(&input.Actual, "actual", "", "Observed behavior")
	command.Flags().StringVar(&input.Error, "error", "", "Exact error text or stack trace")
	command.Flags().StringVar(&errorFile, "error-file", "", "Read error text/stack trace from a file ('-' for stdin)")
	command.Flags().StringVar(&tags, "tags", "", "Comma-separated tags")
	command.Flags().StringVar(&input.DuplicateOf, "duplicate-of", "", "Case id this case duplicates")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the created case as JSON")
	return command
}

func newDebugCaseUpdateCommand() *cobra.Command {
	var title, summary, status, severity, language, component, environment, revision, repro, trigger, expected, actual, errorText, errorFile, tags, duplicateOf, related, files, commits, urls, investigations string
	var asJSON bool
	command := &cobra.Command{
		Use:   "update <case-id>",
		Short: "Update fields on a debug case",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			flags := cmd.Flags()
			update := debugops.CaseUpdate{}
			if flags.Changed("title") {
				update.Title = &title
			}
			if flags.Changed("summary") {
				update.Summary = &summary
			}
			if flags.Changed("status") {
				update.Status = &status
			}
			if flags.Changed("severity") {
				update.Severity = &severity
			}
			if flags.Changed("language") {
				update.Language = &language
			}
			if flags.Changed("component") {
				update.Component = &component
			}
			if flags.Changed("environment") {
				update.Environment = &environment
			}
			if flags.Changed("revision") {
				update.Revision = &revision
			}
			if flags.Changed("repro") {
				update.ReproCommand = &repro
			}
			if flags.Changed("trigger") {
				update.Trigger = &trigger
			}
			if flags.Changed("expected") {
				update.Expected = &expected
			}
			if flags.Changed("actual") {
				update.Actual = &actual
			}
			if errorFile != "" {
				text, readErr := readMaybeStdin(cmd, errorFile, debugops.MaxAnalysisInput)
				if readErr != nil {
					return readErr
				}
				errorText = text
				update.Error = &errorText
			} else if flags.Changed("error") {
				update.Error = &errorText
			}
			if flags.Changed("tags") {
				list := splitDebugList(tags)
				update.Tags = &list
			}
			if flags.Changed("duplicate-of") {
				update.DuplicateOf = &duplicateOf
			}
			if flags.Changed("related") {
				list := splitDebugList(related)
				update.RelatedCases = &list
			}
			if flags.Changed("files") {
				list := splitDebugList(files)
				update.Files = &list
			}
			if flags.Changed("commits") {
				list := splitDebugList(commits)
				update.Commits = &list
			}
			if flags.Changed("urls") {
				list := splitDebugList(urls)
				update.URLs = &list
			}
			if flags.Changed("investigations") {
				list := splitDebugList(investigations)
				update.InvestigationIDs = &list
			}
			c, err := svc.UpdateCase(args[0], update)
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, c)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated debug case %s\nStatus: %s\nSeverity: %s\nSignature: %s\n", c.ID, c.Status, c.Severity, c.Signature)
			return nil
		},
	}
	command.Flags().StringVar(&title, "title", "", "New title")
	command.Flags().StringVar(&summary, "summary", "", "New summary")
	command.Flags().StringVar(&status, "status", "", "open|investigating|root_cause_found|fix_proposed|fixed|verified|wontfix|duplicate")
	command.Flags().StringVar(&severity, "severity", "", "critical|high|medium|low|info")
	command.Flags().StringVar(&language, "language", "", "Language")
	command.Flags().StringVar(&component, "component", "", "Component")
	command.Flags().StringVar(&environment, "environment", "", "Environment")
	command.Flags().StringVar(&revision, "revision", "", "Git commit or version")
	command.Flags().StringVar(&repro, "repro", "", "Reproduction command or request")
	command.Flags().StringVar(&trigger, "trigger", "", "Triggering input")
	command.Flags().StringVar(&expected, "expected", "", "Expected behavior")
	command.Flags().StringVar(&actual, "actual", "", "Observed behavior")
	command.Flags().StringVar(&errorText, "error", "", "Error text or stack trace")
	command.Flags().StringVar(&errorFile, "error-file", "", "Read error text/stack trace from a file")
	command.Flags().StringVar(&tags, "tags", "", "Comma-separated tags")
	command.Flags().StringVar(&duplicateOf, "duplicate-of", "", "Duplicate of case id")
	command.Flags().StringVar(&related, "related", "", "Comma-separated related case ids")
	command.Flags().StringVar(&files, "files", "", "Comma-separated linked files")
	command.Flags().StringVar(&commits, "commits", "", "Comma-separated linked commits")
	command.Flags().StringVar(&urls, "urls", "", "Comma-separated linked URLs")
	command.Flags().StringVar(&investigations, "investigations", "", "Comma-separated DAP investigation ids")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the case as JSON")
	return command
}

func newDebugCaseNoteCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "note <case-id> <text...>",
		Short: "Append a redacted note to a case",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			c, err := svc.AddNote(args[0], strings.Join(args[1:], " "))
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Note added to %s (%d note(s), redacted).\n", c.ID, len(c.Notes))
			return nil
		},
	}
	return command
}

func newDebugCaseDeleteCommand() *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <case-id>",
		Short: "Delete a debug case and its runs/artifacts",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return fmt.Errorf("pass --yes to confirm deleting case %s", args[0])
			}
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			if err := svc.DeleteCase(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted debug case %s.\n", args[0])
			return nil
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "Confirm deletion")
	return command
}

// --- analyze / logs ---

func newDebugAnalyzeCommand() *cobra.Command {
	var caseID, language, text, format string
	var asJSON bool
	command := &cobra.Command{
		Use:   "analyze [file]",
		Short: "Analyze an error or stack trace (auto-creates a case unless --case is set)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			req := debugops.RunRequest{Kind: debugops.RunAnalyze, CaseID: caseID, Language: language}
			if text != "" && len(args) > 0 {
				return fmt.Errorf("provide either a file argument or --text, not both")
			}
			if text != "" {
				req.Text = text
			} else {
				path := "-"
				if len(args) > 0 {
					path = args[0]
				}
				content, readErr := readMaybeStdin(cmd, path, 4<<20)
				if readErr != nil {
					return readErr
				}
				if path == "-" {
					req.Text = content
				} else {
					req.File = path
					if language == "" {
						req.Language = debugops.LanguageFromFile(path)
					}
				}
			}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&caseID, "case", "", "Attach to an existing case id")
	command.Flags().StringVar(&language, "language", "", "Language hint")
	command.Flags().StringVar(&text, "text", "", "Inline error/stack text (instead of a file/stdin)")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

func newDebugLogsCommand() *cobra.Command {
	var caseID, language, text, format string
	var asJSON bool
	command := &cobra.Command{
		Use:   "logs [file]",
		Short: "Analyze a log file or stdin for error groups, signals and correlations",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			req := debugops.RunRequest{Kind: debugops.RunLogs, CaseID: caseID, Language: language}
			if text != "" && len(args) > 0 {
				return fmt.Errorf("provide either a file argument or --text, not both")
			}
			if text != "" {
				req.Text = text
			} else {
				path := "-"
				if len(args) > 0 {
					path = args[0]
				}
				content, readErr := readMaybeStdin(cmd, path, 4<<20)
				if readErr != nil {
					return readErr
				}
				if path == "-" {
					req.Text = content
				} else {
					req.File = path
				}
			}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&caseID, "case", "", "Attach to an existing case id")
	command.Flags().StringVar(&language, "language", "", "Language hint")
	command.Flags().StringVar(&text, "text", "", "Inline log text (instead of a file/stdin)")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

// --- repro / verify ---

func parseDebugEnvFlags(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for _, entry := range values {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("invalid --env %q: use KEY=VALUE", entry)
		}
		out[strings.TrimSpace(key)] = value
	}
	return out, nil
}

func newDebugReproCommand() *cobra.Command {
	var shell, stdin, failureMarker, format string
	var timeout, expectedExit int
	var envFlags []string
	var asJSON bool
	command := &cobra.Command{
		Use:   "repro <case-id> [-- command args...]",
		Short: "Run a bounded reproduction command and record whether the failure reproduces",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			argv := args[1:]
			if shell != "" && len(argv) > 0 {
				return fmt.Errorf("provide either a shell command (--shell) or argv after --, not both")
			}
			if shell == "" && len(argv) == 0 {
				return fmt.Errorf("provide argv after -- (e.g. atlas debug repro %s -- go test ./...) or --shell \"...\"", args[0])
			}
			env, err := parseDebugEnvFlags(envFlags)
			if err != nil {
				return err
			}
			req := debugops.RunRequest{
				Kind: debugops.RunRepro, CaseID: args[0], Argv: argv, Shell: shell,
				Stdin: stdin, Env: env, TimeoutSeconds: timeout, FailureMarker: failureMarker,
			}
			if cmd.Flags().Changed("expected-exit") {
				v := expectedExit
				req.ExpectedExit = &v
			}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&shell, "shell", "", "Shell command string (alternative to argv after --)")
	command.Flags().StringVar(&stdin, "stdin", "", "Text to send on stdin")
	command.Flags().StringArrayVar(&envFlags, "env", nil, "Extra environment variable KEY=VALUE (repeatable)")
	command.Flags().IntVar(&timeout, "timeout", 60, "Timeout in seconds (1-300)")
	command.Flags().IntVar(&expectedExit, "expected-exit", 0, "Expected failure exit code (default: any nonzero)")
	command.Flags().StringVar(&failureMarker, "failure-marker", "", "Literal output substring that must be present to count as reproduced")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

func newDebugVerifyCommand() *cobra.Command {
	var shell, stdin, failureMarker, format string
	var timeout, expectedExit int
	var envFlags []string
	var asJSON bool
	command := &cobra.Command{
		Use:   "verify <case-id> [-- command args...]",
		Short: "Run the post-fix check and record verification on a case",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			argv := args[1:]
			if shell != "" && len(argv) > 0 {
				return fmt.Errorf("provide either --shell or argv after --, not both")
			}
			if shell == "" && len(argv) == 0 {
				return fmt.Errorf("provide argv after -- or --shell \"...\"")
			}
			env, err := parseDebugEnvFlags(envFlags)
			if err != nil {
				return err
			}
			req := debugops.RunRequest{
				Kind: debugops.RunVerify, CaseID: args[0], Argv: argv, Shell: shell,
				Stdin: stdin, Env: env, TimeoutSeconds: timeout, FailureMarker: failureMarker,
			}
			if cmd.Flags().Changed("expected-exit") {
				v := expectedExit
				req.ExpectedExit = &v
			}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&shell, "shell", "", "Shell command string")
	command.Flags().StringVar(&stdin, "stdin", "", "Text to send on stdin")
	command.Flags().StringArrayVar(&envFlags, "env", nil, "Extra environment variable KEY=VALUE (repeatable)")
	command.Flags().IntVar(&timeout, "timeout", 60, "Timeout in seconds (1-300)")
	command.Flags().IntVar(&expectedExit, "expected-exit", 0, "Expected exit code (default: 0)")
	command.Flags().StringVar(&failureMarker, "failure-marker", "", "Literal output substring that must be absent to pass")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

// --- git / bisect ---

func newDebugGitCommand() *cobra.Command {
	var paths, since, format string
	var asJSON bool
	command := &cobra.Command{
		Use:   "git <case-id>",
		Short: "Rank suspect commits touching case stack files and blame failing lines",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			req := debugops.RunRequest{Kind: debugops.RunGit, CaseID: args[0], Paths: splitDebugList(paths), Since: since}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&paths, "paths", "", "Comma-separated files to inspect (defaults to stack/root-cause files)")
	command.Flags().StringVar(&since, "since", "", "Optional git --since value")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

func newDebugBisectCommand() *cobra.Command {
	var good, bad, shell, stdin, format string
	var maxSteps, timeout int
	var envFlags []string
	var asJSON bool
	command := &cobra.Command{
		Use:   "bisect <case-id> --good <rev> --bad <rev> [-- command args...]",
		Short: "Automated git bisect with a bounded failure-predicate command (always resets afterward)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			if good == "" || bad == "" {
				return fmt.Errorf("--good and --bad revisions are required")
			}
			argv := args[1:]
			if shell != "" && len(argv) > 0 {
				return fmt.Errorf("provide either --shell or argv after --, not both")
			}
			if shell == "" && len(argv) == 0 {
				return fmt.Errorf("provide the failure-predicate command after -- or via --shell")
			}
			env, err := parseDebugEnvFlags(envFlags)
			if err != nil {
				return err
			}
			req := debugops.RunRequest{
				Kind: debugops.RunBisect, CaseID: args[0], Good: good, Bad: bad,
				Argv: argv, Shell: shell, Stdin: stdin, Env: env, MaxSteps: maxSteps, TimeoutSeconds: timeout,
			}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&good, "good", "", "Known-good revision")
	command.Flags().StringVar(&bad, "bad", "", "Known-bad revision")
	command.Flags().StringVar(&shell, "shell", "", "Shell predicate command (exit 0 = good, nonzero = bad)")
	command.Flags().StringVar(&stdin, "stdin", "", "Text to send on stdin to the predicate")
	command.Flags().StringArrayVar(&envFlags, "env", nil, "Extra environment variable KEY=VALUE (repeatable)")
	command.Flags().IntVar(&maxSteps, "max-steps", 20, "Maximum bisect test steps (1-32)")
	command.Flags().IntVar(&timeout, "timeout", 60, "Timeout per test command in seconds")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

// --- scan / environment ---

func newDebugScanCommand() *cobra.Command {
	var caseID, categories, language, format string
	var asJSON bool
	command := &cobra.Command{
		Use:   "scan",
		Short: "Scan the workspace for high-signal bug-pattern leads (advisory)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			req := debugops.RunRequest{Kind: debugops.RunScan, CaseID: caseID, Categories: splitDebugList(categories), Language: language}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&caseID, "case", "", "Attach leads to an existing case")
	command.Flags().StringVar(&categories, "categories", "", "Comma-separated category/rule filter")
	command.Flags().StringVar(&language, "language", "", "Restrict to one language")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

func newDebugEnvironmentCommand() *cobra.Command {
	var caseID, format string
	var asJSON bool
	command := &cobra.Command{
		Use:     "environment",
		Aliases: []string{"env"},
		Short:   "Collect an environment/toolchain/git snapshot for a case",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			outcome, err := svc.Run(cmd.Context(), debugops.RunRequest{Kind: debugops.RunEnvironment, CaseID: caseID})
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringVar(&caseID, "case", "", "Attach to an existing case")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

// --- native symbolization / minidump ---

func newDebugSymbolizeCommand() *cobra.Command {
	var caseID, text, baseRaw, format string
	var addresses []string
	var asJSON bool
	command := &cobra.Command{
		Use:   "symbolize <binary> [address...]",
		Short: "Resolve addresses to functions/files natively using DWARF or Go pclntab",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			all := append([]string{}, addresses...)
			all = append(all, args[1:]...)
			req := debugops.RunRequest{Kind: debugops.RunSymbolize, CaseID: caseID, File: args[0], Text: text, Addresses: all}
			if strings.TrimSpace(baseRaw) != "" {
				base, perr := parseDebugUint(baseRaw)
				if perr != nil {
					return fmt.Errorf("invalid --base %q: %w", baseRaw, perr)
				}
				req.Base = base
			}
			outcome, err := svc.Run(cmd.Context(), req)
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringArrayVar(&addresses, "address", nil, "Address to resolve (hex 0x..., module+0x..., or decimal; repeatable)")
	command.Flags().StringVar(&text, "text", "", "Trace text containing 0x addresses to resolve")
	command.Flags().StringVar(&baseRaw, "base", "", "Load base of a relocated module (hex/dec); addresses are then treated as runtime addresses")
	command.Flags().StringVar(&caseID, "case", "", "Attach to an existing case")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

func newDebugMinidumpCommand() *cobra.Command {
	var caseID, format string
	var paths []string
	var asJSON bool
	command := &cobra.Command{
		Use:   "minidump <file.dmp>",
		Short: "Parse and symbolize a minidump crash report natively",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			outcome, err := svc.Run(cmd.Context(), debugops.RunRequest{
				Kind: debugops.RunMinidump, CaseID: caseID, File: args[0], Paths: paths,
			})
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	command.Flags().StringArrayVar(&paths, "path", nil, "Extra workspace-relative directory to search for module binaries (repeatable)")
	command.Flags().StringVar(&caseID, "case", "", "Attach to an existing case")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	return command
}

func parseDebugUint(raw string) (uint64, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return strconv.ParseUint(s[2:], 16, 64)
	}
	if v, err := strconv.ParseUint(s, 10, 64); err == nil {
		return v, nil
	}
	return strconv.ParseUint(s, 16, 64)
}

// --- evidence / hypothesis / root cause / fix ---

func newDebugEvidenceCommand() *cobra.Command {
	command := &cobra.Command{Use: "evidence", Short: "Add hashed evidence to a debug case"}
	var kind, source, summary, excerpt, excerptFile, artifact, hypotheses string
	var asJSON bool
	add := &cobra.Command{
		Use:   "add <case-id>",
		Short: "Attach a hashed, redacted evidence record",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			if excerptFile != "" {
				text, readErr := readMaybeStdin(cmd, excerptFile, debugops.MaxEvidenceExcerpt)
				if readErr != nil {
					return readErr
				}
				excerpt = text
			}
			_, ev, err := svc.AddEvidence(args[0], debugops.EvidenceInput{
				Kind: kind, Source: source, Summary: summary, Excerpt: excerpt,
				Artifact: artifact, HypothesisIDs: splitDebugList(hypotheses),
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, ev)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Evidence %s\nKind: %s\nSHA-256: %s\nSummary: %s\n", ev.ID, ev.Kind, ev.SHA256, ev.Summary)
			if ev.Artifact != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "Artifact: %s\n", ev.Artifact)
			}
			return nil
		},
	}
	add.Flags().StringVar(&kind, "kind", "note", "stacktrace|log|command|source|git|bisect|dap|scan|environment|symbols|minidump|test|artifact|note")
	add.Flags().StringVar(&source, "source", "", "Where the evidence came from")
	add.Flags().StringVar(&summary, "summary", "", "Short summary")
	add.Flags().StringVar(&excerpt, "excerpt", "", "Excerpt text (redacted before storage)")
	add.Flags().StringVar(&excerptFile, "excerpt-file", "", "Read excerpt from a file ('-' for stdin)")
	add.Flags().StringVar(&artifact, "artifact", "", "Workspace-relative artifact path")
	add.Flags().StringVar(&hypotheses, "hypotheses", "", "Comma-separated hypothesis ids to link")
	add.Flags().BoolVar(&asJSON, "json", false, "Print evidence as JSON")
	command.AddCommand(add)
	return command
}

func newDebugHypothesisCommand() *cobra.Command {
	command := &cobra.Command{Use: "hypothesis", Short: "Add and decide falsifiable hypotheses"}
	var prediction, testPlan, status, summary, evidence string
	var confidence int
	var asJSON bool
	add := &cobra.Command{
		Use:   "add <case-id> <statement...>",
		Short: "Add an open hypothesis",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			_, h, err := svc.AddHypothesis(args[0], debugops.HypothesisInput{
				Statement: strings.Join(args[1:], " "), Prediction: prediction, TestPlan: testPlan,
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, h)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added hypothesis %s: %s\n", h.ID, h.Statement)
			return nil
		},
	}
	add.Flags().StringVar(&prediction, "prediction", "", "What should be observed if the hypothesis is true")
	add.Flags().StringVar(&testPlan, "test-plan", "", "Experiment that distinguishes it")
	add.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")

	decide := &cobra.Command{
		Use:   "decide <case-id> <hypothesis-id>",
		Short: "Record a verdict on a hypothesis (supported/refuted require evidence ids)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			decision := debugops.HypothesisDecision{
				Status: status, Summary: summary, EvidenceIDs: splitDebugList(evidence),
			}
			if cmd.Flags().Changed("confidence") {
				v := confidence
				decision.Confidence = &v
			}
			_, h, err := svc.DecideHypothesis(args[0], args[1], decision)
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, h)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Hypothesis %s: %s (confidence %d)\n", h.ID, h.Status, h.Confidence)
			if h.Summary != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "Summary: %s\n", h.Summary)
			}
			if len(h.EvidenceIDs) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Evidence: %s\n", strings.Join(h.EvidenceIDs, ", "))
			}
			return nil
		},
	}
	decide.Flags().StringVar(&status, "status", "", "supported|refuted|inconclusive|open")
	decide.Flags().IntVar(&confidence, "confidence", 0, "Confidence 0-100")
	decide.Flags().StringVar(&summary, "summary", "", "Verdict reasoning")
	decide.Flags().StringVar(&evidence, "evidence", "", "Comma-separated evidence ids")
	decide.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")

	command.AddCommand(add, decide)
	return command
}

func newDebugRootCauseCommand() *cobra.Command {
	command := &cobra.Command{Use: "rootcause", Short: "Record the root cause on a debug case"}
	var summary, mechanism, category, file, function, commit, chain, evidence string
	var line int
	var confirmed, asJSON bool
	set := &cobra.Command{
		Use:   "set <case-id>",
		Short: "Set root cause metadata (--confirmed requires evidence)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			_, rc, err := svc.SetRootCause(args[0], debugops.RootCauseInput{
				Summary: summary, Mechanism: mechanism, Category: category, File: file, Line: line,
				Function: function, Commit: commit, CausalChain: splitDebugList(chain),
				Confirmed: confirmed, EvidenceIDs: splitDebugList(evidence),
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, rc)
			}
			state := "unconfirmed"
			if rc.Confirmed {
				state = "confirmed"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Root cause recorded (%s): %s\n", state, rc.Summary)
			if len(rc.EvidenceIDs) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Evidence: %s\n", strings.Join(rc.EvidenceIDs, ", "))
			}
			return nil
		},
	}
	set.Flags().StringVar(&summary, "summary", "", "Root cause summary (required)")
	set.Flags().StringVar(&mechanism, "mechanism", "", "Detailed causal mechanism")
	set.Flags().StringVar(&category, "category", "", "Category (nil-deref, concurrency, ...)")
	set.Flags().StringVar(&file, "file", "", "Owning source file")
	set.Flags().IntVar(&line, "line", 0, "Line number")
	set.Flags().StringVar(&function, "function", "", "Function or symbol")
	set.Flags().StringVar(&commit, "commit", "", "Introducing/touching commit")
	set.Flags().StringVar(&chain, "chain", "", "Comma-separated causal chain steps")
	set.Flags().StringVar(&evidence, "evidence", "", "Comma-separated evidence ids (all case evidence when omitted)")
	set.Flags().BoolVar(&confirmed, "confirmed", false, "Mark root cause confirmed (requires evidence)")
	set.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	_ = set.MarkFlagRequired("summary")
	command.AddCommand(set)
	return command
}

func newDebugFixCommand() *cobra.Command {
	command := &cobra.Command{Use: "fix", Short: "Record a proposed or applied fix"}
	var summary, description, files, commit, regression string
	var applied, asJSON bool
	set := &cobra.Command{
		Use:   "set <case-id>",
		Short: "Set fix metadata",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			_, fix, err := svc.SetFix(args[0], debugops.FixInput{
				Summary: summary, Description: description, Files: splitDebugList(files),
				Commit: commit, RegressionTest: regression, Applied: applied,
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, fix)
			}
			state := "proposed"
			if fix.Applied {
				state = "applied"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Fix recorded (%s): %s\n", state, fix.Summary)
			return nil
		},
	}
	set.Flags().StringVar(&summary, "summary", "", "Fix summary (required)")
	set.Flags().StringVar(&description, "description", "", "Detailed fix description")
	set.Flags().StringVar(&files, "files", "", "Comma-separated changed files")
	set.Flags().StringVar(&commit, "commit", "", "Fix commit")
	set.Flags().StringVar(&regression, "regression-test", "", "Regression test name/command")
	set.Flags().BoolVar(&applied, "applied", false, "Mark fix as applied")
	set.Flags().BoolVar(&asJSON, "json", false, "Print as JSON")
	_ = set.MarkFlagRequired("summary")
	command.AddCommand(set)
	return command
}

// --- dap ---

func newDebugDapCommand() *cobra.Command {
	command := &cobra.Command{Use: "dap", Short: "List and import debug_investigate DAP investigations"}
	list := &cobra.Command{
		Use:   "list",
		Short: "List stored DAP investigations",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			items := debugops.DAPInvestigations(root)
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No DAP investigations found under .atlas/debug.")
				return nil
			}
			for _, inv := range items {
				fmt.Fprintf(cmd.OutOrStdout(), "%s | %s | %s | outcome=%s | %s\n", inv.ID, inv.Status, inv.Title, inv.Outcome, inv.UpdatedAt)
			}
			return nil
		},
	}
	var caseID, format string
	var asJSON bool
	imp := &cobra.Command{
		Use:   "import <investigation-id>",
		Short: "Import a DAP investigation into a debug case",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			outcome, err := svc.Run(cmd.Context(), debugops.RunRequest{Kind: debugops.RunDAP, CaseID: caseID, InvestigationID: args[0]})
			if err != nil {
				return err
			}
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, outcome)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), debugops.RenderRunMarkdown(outcome.Run, outcome.Case))
			return err
		},
	}
	imp.Flags().StringVar(&caseID, "case", "", "Import into an existing case")
	imp.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	imp.Flags().BoolVar(&asJSON, "json", false, "Print JSON outcome")
	command.AddCommand(list, imp)
	return command
}

// --- report / reference / similar ---

func newDebugReportCommand() *cobra.Command {
	var format, output string
	command := &cobra.Command{
		Use:   "report [case-id]",
		Short: "Render a case report as Markdown, HTML or JSON",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			id := "latest"
			if len(args) == 1 {
				id = args[0]
			}
			rendered, err := svc.Report(id, format)
			if err != nil {
				return err
			}
			if output != "" {
				if writeErr := os.WriteFile(output, []byte(rendered), 0o644); writeErr != nil {
					return writeErr
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Wrote report to %s\n", output)
				return nil
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), rendered)
			return err
		},
	}
	command.Flags().StringVar(&format, "format", "md", "md|html|json")
	command.Flags().StringVar(&output, "output", "", "Write report to a file")
	return command
}

func newDebugReferenceCommand() *cobra.Command {
	var query, format string
	var limit int
	var asJSON bool
	command := &cobra.Command{
		Use:   "reference [topic]",
		Short: "Read built-in debugging expert playbooks (symptoms, checks, experiments, pitfalls)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				topic, ok := debugops.FindTopic(args[0])
				if !ok {
					return fmt.Errorf("unknown debug reference topic %q", args[0])
				}
				if asJSON || strings.EqualFold(format, "json") {
					return printDebugJSON(cmd, topic)
				}
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "# %s (%s)\n\n%s\n\n", topic.Title, topic.ID, topic.Summary)
				if len(topic.Symptoms) > 0 {
					fmt.Fprintln(out, "Symptoms:")
					for _, s := range topic.Symptoms {
						fmt.Fprintf(out, "  - %s\n", s)
					}
					fmt.Fprintln(out)
				}
				if len(topic.Checks) > 0 {
					fmt.Fprintln(out, "Checks:")
					for _, s := range topic.Checks {
						fmt.Fprintf(out, "  - %s\n", s)
					}
					fmt.Fprintln(out)
				}
				if len(topic.Experiments) > 0 {
					fmt.Fprintln(out, "Discriminating experiments:")
					for _, s := range topic.Experiments {
						fmt.Fprintf(out, "  - %s\n", s)
					}
					fmt.Fprintln(out)
				}
				if len(topic.Pitfalls) > 0 {
					fmt.Fprintln(out, "Pitfalls:")
					for _, s := range topic.Pitfalls {
						fmt.Fprintf(out, "  - %s\n", s)
					}
					fmt.Fprintln(out)
				}
				return nil
			}
			topics := debugops.SearchTopics(query, limit)
			if asJSON || strings.EqualFold(format, "json") {
				return printDebugJSON(cmd, topics)
			}
			out := cmd.OutOrStdout()
			for _, topic := range topics {
				fmt.Fprintf(out, "- %s | %s [%s]: %s\n", topic.ID, topic.Title, topic.Category, topic.Summary)
			}
			return nil
		},
	}
	command.Flags().StringVar(&query, "query", "", "Search topics")
	command.Flags().IntVar(&limit, "limit", 20, "Max topics")
	command.Flags().StringVar(&format, "format", "", "Output format: md (default) or json")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return command
}

func newDebugSimilarCommand() *cobra.Command {
	var asJSON bool
	var limit int
	command := &cobra.Command{
		Use:   "similar <case-id>",
		Short: "Find cases sharing the same bug signature",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, svc, err := debugRoot(cmd)
			if err != nil {
				return err
			}
			cases, err := svc.SimilarCases(args[0], limit)
			if err != nil {
				return err
			}
			if asJSON {
				return printDebugJSON(cmd, cases)
			}
			if len(cases) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No other cases share this signature.")
				return nil
			}
			for _, c := range cases {
				fmt.Fprintf(cmd.OutOrStdout(), "%s | %s [%s] | %s | %s\n", c.ID, c.Severity, c.Status, c.Title, c.UpdatedAt)
			}
			return nil
		},
	}
	command.Flags().IntVar(&limit, "limit", 20, "Max cases")
	command.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return command
}
