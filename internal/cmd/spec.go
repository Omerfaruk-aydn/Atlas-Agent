package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
	"github.com/spf13/cobra"
)

func newSpecCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "spec",
		Short: "Living specifications: lint, review, approve, trace, drift, verify and supersede",
		Long: "Living specifications live under .atlas/specs/<id>/spec.json and outlive per-task plans. " +
			"A specification is drafted, linted, independently reviewed, approved (bound to a definition digest), " +
			"implemented and verified with passing evidence. Verification fingerprints linked files so later " +
			"changes surface as drift; trace follows every requirement into the active plan.",
	}
	command.PersistentFlags().Bool("json", false, "Print machine-readable JSON")
	command.AddCommand(
		newSpecListCommand(),
		newSpecShowCommand(),
		newSpecLintCommand(),
		newSpecCreateCommand(),
		newSpecUpdateCommand(),
		newSpecReviseCommand(),
		newSpecApproveCommand(),
		newSpecImplementCommand(),
		newSpecVerifyCommand(),
		newSpecSupersedeCommand(),
		newSpecDeprecateCommand(),
		newSpecDriftCommand(),
		newSpecTraceCommand(),
		newSpecSeedPlanCommand(),
		newSpecHistoryCommand(),
	)
	return command
}

func init() { rootCmd.AddCommand(newSpecCommand()) }

func specRoot(cmd *cobra.Command) (string, error) { return workflowRoot(cmd) }

func specWantsJSON(cmd *cobra.Command) bool {
	value, _ := cmd.Flags().GetBool("json")
	return value
}

func specWriteJSON(cmd *cobra.Command, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func specWriteResult(cmd *cobra.Command, spec *speccore.Spec) error {
	if spec == nil {
		return nil
	}
	if specWantsJSON(cmd) {
		return specWriteJSON(cmd, map[string]any{
			"summary": speccore.Summary(spec), "problems": speccore.Lint(spec),
		})
	}
	out := cmd.OutOrStdout()
	summary := speccore.Summary(spec)
	fmt.Fprintf(out, "spec %s v%d [%s] digest=%s\n", spec.ID, spec.Version, spec.Status, speccore.ShortDigest(spec.Digest))
	fmt.Fprintf(out, "requirements: %d (must %d, should %d, may %d); decisions: %d; linked paths: %d\n",
		summary.Requirements, summary.Must, summary.Should, summary.May, summary.Decisions, summary.LinkedPaths)
	errs, warns := speccore.SplitProblems(speccore.Lint(spec))
	fmt.Fprintf(out, "lint: %d error(s), %d warning(s)\n", len(errs), len(warns))
	if summary.Approved {
		fmt.Fprintf(out, "approved: by %s (%s), digest %s\n", summary.ApprovedBy, summary.ApprovedMode, speccore.ShortDigest(spec.Digest))
	}
	if summary.ReviewVerdict != "" {
		fmt.Fprintf(out, "review: %s\n", summary.ReviewVerdict)
	}
	if summary.Verified {
		fmt.Fprintf(out, "verified: by %s\n", summary.VerifiedBy)
	}
	if spec.SupersededBy != "" {
		fmt.Fprintf(out, "superseded by: %s\n", spec.SupersededBy)
	}
	return nil
}

func specLoadOrExplain(cmd *cobra.Command, id string) (*speccore.Spec, error) {
	root, err := specRoot(cmd)
	if err != nil {
		return nil, err
	}
	spec, err := speccore.Load(root, id)
	if err != nil {
		return nil, err
	}
	if spec == nil {
		fmt.Fprintf(cmd.OutOrStdout(), "Specification %q does not exist. Create one with `spec create --file <spec.json>` or the agent's spec tool.\n", id)
	}
	return spec, nil
}

func specReadFile(path string, limit int64) ([]byte, error) {
	return planReadFile(path, limit)
}

func newSpecListCommand() *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List specifications in the project",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			specs, err := speccore.List(root)
			if err != nil {
				return err
			}
			if specWantsJSON(cmd) {
				summaries := make([]speccore.StatusSummary, 0, len(specs))
				for _, s := range specs {
					summaries = append(summaries, speccore.Summary(s))
				}
				return specWriteJSON(cmd, map[string]any{"specs": summaries, "count": len(summaries)})
			}
			out := cmd.OutOrStdout()
			if len(specs) == 0 {
				fmt.Fprintln(out, "No specifications exist for this project. Create one with `spec create --file <spec.json>` or the agent's spec tool.")
				return nil
			}
			for _, s := range specs {
				sum := speccore.Summary(s)
				fmt.Fprintf(out, "%s v%d [%s] %s - %d requirements (must %d, verified %t, drift-checkable paths %d)\n",
					s.ID, s.Version, s.Status, s.Title, sum.Requirements, sum.Must, sum.Verified, sum.LinkedPaths)
			}
			return nil
		},
	}
}

func newSpecShowCommand() *cobra.Command {
	var withDrift bool
	command := &cobra.Command{
		Use: "show <id>", Short: "Show a specification, its lint state, drift and rendered Markdown",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, err := specLoadOrExplain(cmd, args[0])
			if err != nil || spec == nil {
				return err
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			drift, err := speccore.Drift(root, spec)
			if err != nil {
				return err
			}
			if specWantsJSON(cmd) {
				return specWriteJSON(cmd, map[string]any{
					"summary": speccore.Summary(spec), "problems": speccore.Lint(spec),
					"markdown": speccore.RenderMarkdown(spec), "drift": drift,
				})
			}
			out := cmd.OutOrStdout()
			if withDrift || drift.Unverified || drift.Stale {
				fmt.Fprint(out, speccore.RenderDrift(drift))
				fmt.Fprintln(out)
			}
			_, err = fmt.Fprintln(out, speccore.RenderMarkdown(spec))
			return err
		},
	}
	command.Flags().BoolVar(&withDrift, "drift", false, "Print the drift report before the specification")
	return command
}

func newSpecLintCommand() *cobra.Command {
	return &cobra.Command{
		Use: "lint [id]", Short: "Run deterministic quality checks on one specification or all of them",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			var specs []*speccore.Spec
			if len(args) == 1 {
				spec, err := specLoadOrExplain(cmd, args[0])
				if err != nil || spec == nil {
					return err
				}
				specs = []*speccore.Spec{spec}
			} else {
				specs, err = speccore.List(root)
				if err != nil {
					return err
				}
				if len(specs) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "No specifications to lint.")
					return nil
				}
			}
			type result struct {
				ID       string             `json:"id"`
				Version  int                `json:"version"`
				Status   speccore.Status    `json:"status"`
				Errors   int                `json:"errors"`
				Warnings int                `json:"warnings"`
				Problems []speccore.Problem `json:"problems"`
				Clean    bool               `json:"clean"`
			}
			results := make([]result, 0, len(specs))
			totalErrors := 0
			for _, spec := range specs {
				problems := speccore.Lint(spec)
				errs, warns := speccore.SplitProblems(problems)
				totalErrors += len(errs)
				results = append(results, result{
					ID: spec.ID, Version: spec.Version, Status: spec.Status,
					Errors: len(errs), Warnings: len(warns), Problems: problems, Clean: len(errs) == 0,
				})
			}
			if specWantsJSON(cmd) {
				if err := specWriteJSON(cmd, map[string]any{"results": results, "clean": totalErrors == 0}); err != nil {
					return err
				}
			} else {
				out := cmd.OutOrStdout()
				for i, spec := range specs {
					r := results[i]
					if r.Clean && r.Warnings == 0 {
						fmt.Fprintf(out, "%s v%d [%s]: lint clean.\n", spec.ID, spec.Version, spec.Status)
						continue
					}
					fmt.Fprintf(out, "%s v%d [%s]: %d error(s), %d warning(s)\n", spec.ID, spec.Version, spec.Status, r.Errors, r.Warnings)
					if len(r.Problems) > 0 {
						fmt.Fprint(out, speccore.FormatProblems(r.Problems))
					}
				}
			}
			if totalErrors > 0 {
				return fmt.Errorf("%d specification lint error(s)", totalErrors)
			}
			return nil
		},
	}
}

func newSpecCreateCommand() *cobra.Command {
	var file string
	var replace bool
	command := &cobra.Command{
		Use: "create", Short: "Create a draft specification from a JSON document",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--file is required (use - for stdin)")
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			data, err := specReadFile(file, speccore.MaxSpecBytes)
			if err != nil {
				return err
			}
			var input speccore.Spec
			if err := json.Unmarshal(data, &input); err != nil {
				return fmt.Errorf("specification file is not valid JSON: %w", err)
			}
			spec, err := speccore.Create(root, input, replace)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Specification created as a draft. Next: lint, review (agent tool or review verdict), approve.")
			return specWriteResult(cmd, spec)
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "JSON specification document path (or - for stdin)")
	command.Flags().BoolVar(&replace, "replace", false, "Archive an existing specification with the same ID before creating this one")
	return command
}

func newSpecUpdateCommand() *cobra.Command {
	var file string
	command := &cobra.Command{
		Use: "update <id>", Short: "Replace a draft or in-review specification from a JSON document",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file == "" {
				return fmt.Errorf("--file is required (use - for stdin)")
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			data, err := specReadFile(file, speccore.MaxSpecBytes)
			if err != nil {
				return err
			}
			var input speccore.Spec
			if err := json.Unmarshal(data, &input); err != nil {
				return fmt.Errorf("specification file is not valid JSON: %w", err)
			}
			spec, err := speccore.Update(root, args[0], input)
			if err != nil {
				return err
			}
			return specWriteResult(cmd, spec)
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "JSON specification document path (or - for stdin)")
	return command
}

func newSpecReviseCommand() *cobra.Command {
	var file, reason string
	command := &cobra.Command{
		Use: "revise <id>", Short: "Create the next version of an approved/implementing/verified specification",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file == "" {
				return fmt.Errorf("--file is required (use - for stdin)")
			}
			if reason == "" {
				return fmt.Errorf("--reason is required: explain why the definition changed")
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			data, err := specReadFile(file, speccore.MaxSpecBytes)
			if err != nil {
				return err
			}
			var input speccore.Spec
			if err := json.Unmarshal(data, &input); err != nil {
				return fmt.Errorf("specification file is not valid JSON: %w", err)
			}
			spec, err := speccore.Revise(root, args[0], input, reason)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Specification revised as a new draft version. The previous version is archived; lint, review and approve again.")
			return specWriteResult(cmd, spec)
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "JSON specification document path (or - for stdin)")
	command.Flags().StringVar(&reason, "reason", "", "Why the definition changed")
	return command
}

func newSpecApproveCommand() *cobra.Command {
	var digest, by, mode, note string
	command := &cobra.Command{
		Use: "approve <id>", Short: "Approve the current definition digest (requires a passing review unless mode is turbo)",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			spec, err := speccore.Approve(root, args[0], digest, by, mode, note)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Specification approved.")
			return specWriteResult(cmd, spec)
		},
	}
	command.Flags().StringVar(&digest, "digest", "", "Expected definition digest; rejects a stale specification")
	command.Flags().StringVar(&by, "by", "user", "Approver identity recorded with the approval")
	command.Flags().StringVar(&mode, "mode", speccore.ApprovalAlways, "Approval mode: always, auto or turbo")
	command.Flags().StringVar(&note, "note", "", "Optional approval note")
	return command
}

func newSpecImplementCommand() *cobra.Command {
	return &cobra.Command{
		Use: "implement <id>", Short: "Move an approved or verified specification into implementation",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			spec, err := speccore.Implement(root, args[0])
			if err != nil {
				return err
			}
			return specWriteResult(cmd, spec)
		},
	}
}

func newSpecVerifyCommand() *cobra.Command {
	var inline []string
	var file, note, by string
	command := &cobra.Command{
		Use: "verify <id>", Short: "Record passing evidence for every requirement and contract check",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			evidence, err := parseSpecEvidenceFlags(inline, file)
			if err != nil {
				return err
			}
			spec, err := speccore.Verify(root, args[0], evidence, note, by)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Specification verified. Linked files are fingerprinted; later changes surface as drift.")
			return specWriteResult(cmd, spec)
		},
	}
	command.Flags().StringArrayVar(&inline, "evidence", nil, "Evidence JSON object (repeatable), e.g. '{\"kind\":\"test\",\"command\":\"go test ./...\",\"result\":\"pass\"}'")
	command.Flags().StringVar(&file, "evidence-file", "", "JSON file containing one evidence object or an array")
	command.Flags().StringVar(&note, "note", "", "Optional verification note")
	command.Flags().StringVar(&by, "by", "user", "Who or what recorded the verification")
	return command
}

func parseSpecEvidenceFlags(inline []string, file string) ([]speccore.Evidence, error) {
	var out []speccore.Evidence
	for i, raw := range inline {
		var ev speccore.Evidence
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			return nil, fmt.Errorf("--evidence[%d] is not valid evidence JSON: %w", i, err)
		}
		out = append(out, ev)
	}
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var list []speccore.Evidence
		if err := json.Unmarshal(data, &list); err != nil {
			var single speccore.Evidence
			if err2 := json.Unmarshal(data, &single); err2 != nil {
				return nil, fmt.Errorf("--evidence-file must be a JSON array or object of evidence: %w", err)
			}
			out = append(out, single)
		} else {
			out = append(out, list...)
		}
	}
	return out, nil
}

func newSpecSupersedeCommand() *cobra.Command {
	var byID, note string
	command := &cobra.Command{
		Use: "supersede <id>", Short: "Close a specification because another one replaces it",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if byID == "" {
				return fmt.Errorf("--by is required: name the replacement specification ID")
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			spec, err := speccore.Supersede(root, args[0], byID, note)
			if err != nil {
				return err
			}
			return specWriteResult(cmd, spec)
		},
	}
	command.Flags().StringVar(&byID, "by", "", "Replacement specification ID")
	command.Flags().StringVar(&note, "note", "", "Optional note recorded with the closure")
	return command
}

func newSpecDeprecateCommand() *cobra.Command {
	var reason string
	command := &cobra.Command{
		Use: "deprecate <id>", Short: "Close a specification without a replacement",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if reason == "" {
				return fmt.Errorf("--reason is required")
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			spec, err := speccore.Deprecate(root, args[0], reason)
			if err != nil {
				return err
			}
			return specWriteResult(cmd, spec)
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "Why the specification is deprecated")
	return command
}

func newSpecDriftCommand() *cobra.Command {
	return &cobra.Command{
		Use: "drift <id>", Short: "Compare the latest verification fingerprints with the current linked files",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, err := specLoadOrExplain(cmd, args[0])
			if err != nil || spec == nil {
				return err
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			report, err := speccore.Drift(root, spec)
			if err != nil {
				return err
			}
			if specWantsJSON(cmd) {
				return specWriteJSON(cmd, report)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), speccore.RenderDrift(report))
			return err
		},
	}
}

func newSpecTraceCommand() *cobra.Command {
	return &cobra.Command{
		Use: "trace <id>", Short: "Trace specification requirements into the active plan",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, err := specLoadOrExplain(cmd, args[0])
			if err != nil || spec == nil {
				return err
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.Load(root)
			if err != nil {
				return err
			}
			trace := speccore.Trace(spec, plan)
			spine, err := speccore.Spine(root, spec, plan, nil)
			if err != nil {
				return err
			}
			trace.Spine = spine.Rows
			trace.Drift = &spine.Drift
			for _, gap := range spine.Gaps {
				known := false
				for _, existing := range trace.Gaps {
					if existing == gap {
						known = true
						break
					}
				}
				if !known {
					trace.Gaps = append(trace.Gaps, gap)
				}
			}
			if specWantsJSON(cmd) {
				return specWriteJSON(cmd, trace)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "spec %s v%d [%s] -> plan", spec.ID, spec.Version, spec.Status)
			if trace.PlanID != "" {
				fmt.Fprintf(out, " %s v%d [%s]", trace.PlanID, trace.PlanVersion, trace.PlanStatus)
			} else {
				fmt.Fprint(out, " (none)")
			}
			fmt.Fprintf(out, ": %d/%d covered, %d/%d satisfied\n", trace.Covered, trace.Requirements, trace.Satisfied, trace.Requirements)
			for _, row := range trace.Rows {
				state := "missing"
				switch {
				case row.Satisfied:
					state = "satisfied"
				case row.Covered:
					state = "open"
				case row.Planned:
					state = "uncovered"
				}
				fmt.Fprintf(out, "- %s [%s] %s: %s (items: %v, done: %v)\n", row.RequirementID, row.Priority, state, row.Title, row.Items, row.DoneItems)
			}
			for _, row := range spine.Rows {
				detail := fmt.Sprintf("  %s status=%s verdict=%s", row.RequirementID, row.Status, row.Verdict)
				if len(row.Tests) > 0 {
					detail += " tests=[" + strings.Join(row.Tests, "; ") + "]"
				}
				if len(row.Evidence) > 0 {
					detail += " evidence=" + fmt.Sprint(len(row.Evidence))
				}
				if len(row.ChangedFiles) > 0 {
					detail += " changed=[" + strings.Join(row.ChangedFiles, ", ") + "]"
				}
				if len(row.Gaps) > 0 {
					detail += " gaps=[" + strings.Join(row.Gaps, "; ") + "]"
				}
				fmt.Fprintln(out, detail)
			}
			for _, gap := range trace.Gaps {
				fmt.Fprintf(out, "GAP: %s\n", gap)
			}
			return nil
		},
	}
}

func newSpecSeedPlanCommand() *cobra.Command {
	var outFile string
	command := &cobra.Command{
		Use: "seed-plan <id>", Short: "Print a draft plan skeleton derived from a specification",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, err := specLoadOrExplain(cmd, args[0])
			if err != nil || spec == nil {
				return err
			}
			plan := speccore.SeedPlan(spec)
			data, err := json.MarshalIndent(plan, "", "  ")
			if err != nil {
				return err
			}
			if outFile != "" {
				if err := os.WriteFile(outFile, append(data, '\n'), 0o644); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Wrote plan skeleton for %s to %s (%d items, %d requirements).\n", spec.ID, outFile, len(plan.Items), len(plan.Requirements))
				return nil
			}
			if specWantsJSON(cmd) {
				return specWriteJSON(cmd, map[string]any{"spec_id": spec.ID, "plan": plan})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\n", data)
			return nil
		},
	}
	command.Flags().StringVarP(&outFile, "out", "o", "", "Write the plan skeleton JSON to this file")
	return command
}

func newSpecHistoryCommand() *cobra.Command {
	var version int
	command := &cobra.Command{
		Use: "history <id>", Short: "List archived versions, or show one archived version",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, err := specLoadOrExplain(cmd, args[0])
			if err != nil || spec == nil {
				return err
			}
			root, err := specRoot(cmd)
			if err != nil {
				return err
			}
			versions, err := speccore.History(root, spec.ID)
			if err != nil {
				return err
			}
			if version > 0 {
				old, err := speccore.LoadVersion(root, spec.ID, version)
				if err != nil {
					return err
				}
				if specWantsJSON(cmd) {
					return specWriteJSON(cmd, map[string]any{
						"version": old.Version, "summary": speccore.Summary(old), "markdown": speccore.RenderMarkdown(old),
					})
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), speccore.RenderMarkdown(old))
				return err
			}
			if specWantsJSON(cmd) {
				return specWriteJSON(cmd, map[string]any{"current_version": spec.Version, "archived_versions": versions})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "current version %d; archived versions: %v\n", spec.Version, versions)
			return nil
		},
	}
	command.Flags().IntVar(&version, "version", 0, "Show this archived version")
	return command
}
