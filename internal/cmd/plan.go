package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/spf13/cobra"
)

func newPlanCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "plan",
		Short: "Versioned, evidence-backed plan ledger: lint, review, approve, execute and finish",
		Long: "The plan ledger lives under .atlas/plan/plan.json and is shared with the agent's plan " +
			"tool and harness gates. A plan is drafted, linted, independently reviewed, approved " +
			"(bound to a definition digest), executed item by item with passing evidence, and finished " +
			"only when every requirement and contract check is proven. Scope changes become a new " +
			"version through replan; progress survives only for unchanged items.",
	}
	command.PersistentFlags().Bool("json", false, "Print machine-readable JSON")
	command.AddCommand(
		newPlanShowCommand(),
		newPlanStatusCommand(),
		newPlanLintCommand(),
		newPlanNextCommand(),
		newPlanCreateCommand(),
		newPlanApproveCommand(),
		newPlanStartCommand(),
		newPlanCompleteCommand(),
		newPlanBlockCommand(),
		newPlanSkipCommand(),
		newPlanAssumptionCommand(),
		newPlanFinishCommand(),
		newPlanReplanCommand(),
		newPlanDismissTriggerCommand(),
		newPlanHistoryCommand(),
		newPlanDiffCommand(),
		newPlanApplyCommand(),
		newPlanAbandonCommand(),
	)
	return command
}

func init() { rootCmd.AddCommand(newPlanCommand()) }

func planRoot(cmd *cobra.Command) (string, error) {
	root, err := workflowRoot(cmd)
	if err != nil {
		return "", err
	}
	return root, nil
}

func planWantsJSON(cmd *cobra.Command) bool {
	value, _ := cmd.Flags().GetBool("json")
	return value
}

func planWriteJSON(cmd *cobra.Command, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func planLoadOrExplain(cmd *cobra.Command) (*plancore.Plan, error) {
	root, err := planRoot(cmd)
	if err != nil {
		return nil, err
	}
	plan, err := plancore.Load(root)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		fmt.Fprintln(cmd.OutOrStdout(), "No plan exists for this project. Create one with `plan create --file <plan.json>` or the agent's plan tool.")
	}
	return plan, nil
}

func planWriteResult(cmd *cobra.Command, plan *plancore.Plan) error {
	if plan == nil {
		return nil
	}
	if planWantsJSON(cmd) {
		return planWriteJSON(cmd, map[string]any{
			"summary": plancore.Summary(plan), "problems": plancore.Lint(plan),
		})
	}
	pr := plancore.ProgressOf(plan)
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "plan %s v%d [%s] digest=%s\n", plan.ID, plan.Version, plan.Status, plancore.ShortDigest(plan.Digest))
	fmt.Fprintf(out, "progress: %d/%d done, %d in progress, %d blocked, %d pending, %d skipped; requirements %d/%d satisfied\n",
		pr.Done, pr.Total, pr.InProgress, pr.Blocked, pr.Pending, pr.Skipped, pr.RequirementsDone, pr.RequirementsTotal)
	errs, warns := plancore.SplitProblems(plancore.Lint(plan))
	fmt.Fprintf(out, "lint: %d error(s), %d warning(s)\n", len(errs), len(warns))
	if len(plan.Approvals) > 0 {
		if a, ok := plan.Approved(plan.Digest); ok {
			fmt.Fprintf(out, "approved: by %s (%s), digest %s\n", a.By, a.Mode, plancore.ShortDigest(a.Digest))
		}
	}
	if len(plan.Reviews) > 0 {
		if r, ok := plan.LatestReview(plan.Digest); ok {
			fmt.Fprintf(out, "review: %s by %s\n", r.Verdict, r.Reviewer)
		}
	}
	for _, f := range plancore.FiringTriggers(plan) {
		fmt.Fprintf(out, "FIRING TRIGGER %s: %s\n", f.Trigger.ID, f.Reason)
	}
	return nil
}

func newPlanShowCommand() *cobra.Command {
	return &cobra.Command{
		Use: "show", Short: "Show the current plan and rendered Markdown view",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plan, err := planLoadOrExplain(cmd)
			if err != nil || plan == nil {
				return err
			}
			if planWantsJSON(cmd) {
				return planWriteJSON(cmd, map[string]any{
					"summary": plancore.Summary(plan), "problems": plancore.Lint(plan),
					"markdown": plancore.RenderMarkdown(plan),
				})
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), plancore.RenderMarkdown(plan))
			return err
		},
	}
}

func newPlanStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Print compact status: progress, ready work, triggers, coverage and critical path",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plan, err := planLoadOrExplain(cmd)
			if err != nil || plan == nil {
				return err
			}
			return planWriteJSON(cmd, plancore.Summary(plan))
		},
	}
}

func newPlanLintCommand() *cobra.Command {
	return &cobra.Command{
		Use: "lint", Short: "Run the deterministic planning quality gate",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plan, err := planLoadOrExplain(cmd)
			if err != nil || plan == nil {
				return err
			}
			problems := plancore.Lint(plan)
			errs, warns := plancore.SplitProblems(problems)
			if planWantsJSON(cmd) {
				if err := planWriteJSON(cmd, map[string]any{
					"errors": len(errs), "warnings": len(warns), "problems": problems,
				}); err != nil {
					return err
				}
			} else {
				out := cmd.OutOrStdout()
				if len(problems) == 0 {
					fmt.Fprintln(out, "Plan lint clean.")
				} else {
					fmt.Fprint(out, plancore.FormatProblems(problems))
				}
			}
			if len(errs) > 0 {
				return fmt.Errorf("%d lint error(s) must be fixed before review, approval or finishing", len(errs))
			}
			return nil
		},
	}
}

func newPlanNextCommand() *cobra.Command {
	return &cobra.Command{
		Use: "next", Short: "Show ready items grouped by dependency and ownership",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plan, err := planLoadOrExplain(cmd)
			if err != nil || plan == nil {
				return err
			}
			waves := plancore.NextWaves(plan, 0)
			var waveItems [][]plancore.Item
			for _, wave := range waves {
				var items []plancore.Item
				for _, id := range wave {
					if it, _, err := plan.Item(id); err == nil {
						items = append(items, it)
					}
				}
				if len(items) > 0 {
					waveItems = append(waveItems, items)
				}
			}
			if planWantsJSON(cmd) {
				return planWriteJSON(cmd, map[string]any{
					"status": plancore.Summary(plan), "ready_waves": waveItems,
				})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "plan v%d [%s]: %s\n", plan.Version, plan.Status, plancore.Summary(plan).ApplyHint)
			if len(waveItems) == 0 {
				fmt.Fprintln(out, "No ready items.")
			}
			for i, wave := range waveItems {
				fmt.Fprintf(out, "wave %d:\n", i+1)
				for _, it := range wave {
					fmt.Fprintf(out, "  %s — %s (owner: %s, owns: %s)\n", it.ID, it.Title, it.OwnerRole, strings.Join(it.OwnedPaths, ", "))
					for _, a := range it.Acceptance {
						fmt.Fprintf(out, "    accept: %s\n", a)
					}
					for _, c := range it.Verify {
						fmt.Fprintf(out, "    verify: %s\n", c)
					}
					for _, c := range it.Inspect {
						fmt.Fprintf(out, "    inspect: %s\n", c)
					}
				}
			}
			for _, it := range plan.Items {
				if it.Status == plancore.ItemBlocked {
					fmt.Fprintf(out, "blocked: %s — %s\n", it.ID, it.BlockedBy)
				}
			}
			return nil
		},
	}
}

func planReadFile(path string, limit int64) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(io.LimitReader(os.Stdin, limit+1))
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", path, limit>>10)
	}
	return os.ReadFile(path)
}

func newPlanCreateCommand() *cobra.Command {
	var file string
	var replace bool
	command := &cobra.Command{
		Use: "create", Short: "Create a draft plan from a JSON plan document",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--file is required (use - for stdin)")
			}
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			data, err := planReadFile(file, plancore.MaxPlanBytes)
			if err != nil {
				return err
			}
			var input plancore.Plan
			if err := json.Unmarshal(data, &input); err != nil {
				return fmt.Errorf("plan file is not valid JSON: %w", err)
			}
			plan, err := plancore.Create(root, input, replace)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Plan created as a draft. Next: lint, review (agent tool), approve.")
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "JSON plan document path (or - for stdin)")
	command.Flags().BoolVar(&replace, "replace", false, "Archive an existing plan before creating this one")
	return command
}

func newPlanApproveCommand() *cobra.Command {
	var digest, by, mode, note string
	command := &cobra.Command{
		Use: "approve", Short: "Approve the current definition digest (requires a passing review unless mode is turbo)",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.Approve(root, digest, by, mode, note)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Plan approved.")
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVar(&digest, "digest", "", "Expected definition digest; rejects a stale plan")
	command.Flags().StringVar(&by, "by", "user", "Approver identity recorded with the approval")
	command.Flags().StringVar(&mode, "mode", plancore.ApprovalAlways, "Approval mode: always, auto or turbo")
	command.Flags().StringVar(&note, "note", "", "Optional approval note")
	return command
}

func newPlanStartCommand() *cobra.Command {
	return &cobra.Command{
		Use: "start <item-id>", Short: "Move an item to in_progress after approval, dependency and ownership checks",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.StartItem(root, args[0])
			if err != nil {
				return err
			}
			return planWriteResult(cmd, plan)
		},
	}
}

func parsePlanEvidenceFlags(cmd *cobra.Command, inline []string, file string) ([]plancore.Evidence, error) {
	var out []plancore.Evidence
	for i, raw := range inline {
		var ev plancore.Evidence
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
		var list []plancore.Evidence
		if err := json.Unmarshal(data, &list); err != nil {
			var single plancore.Evidence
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

func newPlanCompleteCommand() *cobra.Command {
	var inline []string
	var file, note string
	command := &cobra.Command{
		Use: "complete <item-id>", Short: "Record passing evidence and mark an in-progress item done",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			evidence, err := parsePlanEvidenceFlags(cmd, inline, file)
			if err != nil {
				return err
			}
			plan, err := plancore.CompleteItem(root, args[0], evidence, note)
			if err != nil {
				return err
			}
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringArrayVar(&inline, "evidence", nil, "Evidence JSON object, repeatable")
	command.Flags().StringVar(&file, "evidence-file", "", "JSON file with evidence object or array")
	command.Flags().StringVar(&note, "note", "", "Completion note")
	return command
}

func newPlanBlockCommand() *cobra.Command {
	var reason string
	command := &cobra.Command{
		Use: "block <item-id>", Short: "Mark an item blocked with a reason",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.BlockItem(root, args[0], reason)
			if err != nil {
				return err
			}
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "What blocks the item")
	return command
}

func newPlanSkipCommand() *cobra.Command {
	var reason string
	command := &cobra.Command{
		Use: "skip <item-id>", Short: "Deliberately skip an item with a reason",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.SkipItem(root, args[0], reason)
			if err != nil {
				return err
			}
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "Why the item is skipped")
	return command
}

func newPlanAssumptionCommand() *cobra.Command {
	var status, evidence string
	command := &cobra.Command{
		Use: "assumption <assumption-id>", Short: "Record whether an assumption was confirmed or refuted",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.SetAssumption(root, args[0], status, evidence)
			if err != nil {
				return err
			}
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVar(&status, "status", "", "confirmed or refuted")
	command.Flags().StringVar(&evidence, "evidence", "", "Observed evidence from the validation check")
	return command
}

func newPlanFinishCommand() *cobra.Command {
	var inline []string
	var file, note string
	command := &cobra.Command{
		Use: "finish", Short: "Finish an active plan after every item and contract check is proven",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			evidence, err := parsePlanEvidenceFlags(cmd, inline, file)
			if err != nil {
				return err
			}
			plan, err := plancore.Finish(root, evidence, note)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Plan finished.")
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringArrayVar(&inline, "evidence", nil, "Contract evidence JSON object, repeatable")
	command.Flags().StringVar(&file, "evidence-file", "", "JSON file with evidence object or array")
	command.Flags().StringVar(&note, "note", "", "Closing summary")
	return command
}

func newPlanReplanCommand() *cobra.Command {
	var file, reason, trigger string
	command := &cobra.Command{
		Use: "replan", Short: "Archive the current version and save a revised plan as a new draft",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--file is required (use - for stdin)")
			}
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			data, err := planReadFile(file, plancore.MaxPlanBytes)
			if err != nil {
				return err
			}
			var input plancore.Plan
			if err := json.Unmarshal(data, &input); err != nil {
				return fmt.Errorf("plan file is not valid JSON: %w", err)
			}
			plan, diff, err := plancore.Replan(root, input, reason, trigger)
			if err != nil {
				return err
			}
			if planWantsJSON(cmd) {
				return planWriteJSON(cmd, map[string]any{
					"summary": plancore.Summary(plan), "diff": diff, "diff_text": diff.Render(),
				})
			}
			fmt.Fprint(cmd.OutOrStdout(), diff.Render())
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "Revised JSON plan document path (or - for stdin)")
	command.Flags().StringVar(&reason, "reason", "", "Why the plan changed (required)")
	command.Flags().StringVar(&trigger, "trigger", "", "Trigger ID that fired")
	return command
}

func newPlanDismissTriggerCommand() *cobra.Command {
	var reason string
	command := &cobra.Command{
		Use: "dismiss-trigger <trigger-id>", Short: "Dismiss an armed re-plan trigger with a reason",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.DismissTrigger(root, args[0], reason)
			if err != nil {
				return err
			}
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "Why the trigger no longer applies")
	return command
}

func newPlanHistoryCommand() *cobra.Command {
	return &cobra.Command{
		Use: "history", Short: "List archived plan versions",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := planLoadOrExplain(cmd)
			if err != nil || plan == nil {
				return err
			}
			versions, err := plancore.History(root)
			if err != nil {
				return err
			}
			if planWantsJSON(cmd) {
				return planWriteJSON(cmd, map[string]any{"current_version": plan.Version, "archived_versions": versions})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "current version: %d\n", plan.Version)
			if len(versions) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no archived versions")
			}
			for _, v := range versions {
				fmt.Fprintf(cmd.OutOrStdout(), "v%d: archived\n", v)
			}
			return nil
		},
	}
}

func newPlanDiffCommand() *cobra.Command {
	return &cobra.Command{
		Use: "diff [version]", Short: "Show definition changes from an archived version (default: previous)",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := planLoadOrExplain(cmd)
			if err != nil || plan == nil {
				return err
			}
			base := plan.Version - 1
			if len(args) == 1 {
				if _, err := fmt.Sscanf(args[0], "%d", &base); err != nil {
					return fmt.Errorf("version must be an integer")
				}
			}
			if base < 1 {
				return fmt.Errorf("no earlier plan version to diff against")
			}
			old, err := plancore.LoadVersion(root, base)
			if err != nil {
				return err
			}
			diff := plancore.ComputeDiff(old, plan)
			if planWantsJSON(cmd) {
				return planWriteJSON(cmd, map[string]any{"from_version": old.Version, "to_version": plan.Version, "diff": diff, "text": diff.Render()})
			}
			fmt.Fprint(cmd.OutOrStdout(), diff.Render())
			return nil
		},
	}
}

func newPlanApplyCommand() *cobra.Command {
	return &cobra.Command{
		Use: "apply", Short: "Project the approved plan into .atlas/work.json for harness verification",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := planLoadOrExplain(cmd)
			if err != nil || plan == nil {
				return err
			}
			if errs, _ := plancore.SplitProblems(plancore.Lint(plan)); len(errs) > 0 {
				return fmt.Errorf("plan has %d lint error(s); run `plan lint` first", len(errs))
			}
			if plan.Status == plancore.StatusDraft || plan.Status == plancore.StatusReviewed {
				return fmt.Errorf("approve the plan before applying its verification contract")
			}
			if err := plancore.ApplyWorkplan(root, plan); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Applied to .atlas/work.json.")
			return nil
		},
	}
}

func newPlanAbandonCommand() *cobra.Command {
	var reason string
	command := &cobra.Command{
		Use: "abandon", Short: "Close the plan without completing it",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := planRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := plancore.Abandon(root, reason)
			if err != nil {
				return err
			}
			return planWriteResult(cmd, plan)
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "Why the plan is abandoned")
	return command
}
