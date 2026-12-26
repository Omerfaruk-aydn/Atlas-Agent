package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/spf13/cobra"
)

func newSecurityPlaybookCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "playbook",
		Short: "List, select, score and evolve adaptive security playbooks",
		Long: "Security playbooks are reusable review skills with checks, validation steps, " +
			"suggested adapters and harmless detection probes. Selection ranks them with UCB1 " +
			"over recorded outcomes; outcomes are recorded as feedback or automatically when a " +
			"triage record attributed to a playbook is confirmed or rejected. Custom playbooks " +
			"live in .atlas/security/playbooks/custom and outcome state in .atlas/security/playbooks/state.json.",
	}
	command.AddCommand(
		newSecurityPlaybookListCommand(),
		newSecurityPlaybookShowCommand(),
		newSecurityPlaybookSelectCommand(),
		newSecurityPlaybookFeedbackCommand(),
		newSecurityPlaybookEvolveCommand(),
		newSecurityPlaybookSaveCommand(),
		newSecurityPlaybookCandidatesCommand(),
		newSecurityPlaybookPromoteCommand(),
		newSecurityPlaybookRejectCommand(),
		newSecurityPlaybookRollbackCommand(),
		newSecurityPlaybookBenchmarkCommand(),
	)
	return command
}

func writeSecurityPlaybookJSON(cmd *cobra.Command, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func newSecurityPlaybookListCommand() *cobra.Command {
	var phase, category string
	var asJSON bool
	command := &cobra.Command{
		Use:   "list",
		Short: "List built-in and custom security playbooks with outcome stats",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			normalizedPhase, err := secops.NormalizePlaybookPhase(phase, true)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			library, err := store.LoadPlaybookLibrary()
			if err != nil {
				return err
			}
			state, err := store.LoadPlaybookState()
			if err != nil {
				return err
			}
			category = strings.ToLower(strings.TrimSpace(category))
			filtered := make([]secops.Playbook, 0, len(library))
			for _, pb := range library {
				if normalizedPhase != "" && pb.Phase != normalizedPhase {
					continue
				}
				if category != "" && strings.ToLower(pb.Category) != category {
					continue
				}
				filtered = append(filtered, pb)
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, map[string]any{"playbooks": filtered, "stats": state.Stats})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Playbooks: %d shown of %d (state %s)\n", len(filtered), len(library), store.PlaybookStatePath())
			for _, pb := range filtered {
				stat := state.Stats[pb.ID]
				fmt.Fprintf(out, "- %s | %s | %s | phase=%s | source=%s | v%d | trials=%d wins=%d failures=%d\n",
					pb.ID, pb.Title, pb.Category, pb.Phase, pb.Source, pb.Version, stat.Trials, stat.Wins, stat.Failures())
			}
			return nil
		},
	}
	command.Flags().StringVar(&phase, "phase", "", "Filter by engagement phase (recon|mapping|testing|validation|reporting)")
	command.Flags().StringVar(&category, "category", "", "Filter by category (case-insensitive)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print library and stats as JSON")
	return command
}

func newSecurityPlaybookShowCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "show <id>",
		Short: "Show one playbook with its guidance and outcome stats",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			pb, ok, err := store.FindPlaybook(args[0])
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("unknown playbook %q", args[0])
			}
			state, err := store.LoadPlaybookState()
			if err != nil {
				return err
			}
			stat := state.Stats[pb.ID]
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, map[string]any{"playbook": pb, "stats": stat})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "id: %s\ntitle: %s\ncategory: %s\nphase: %s\nsource: %s\nversion: %d\n",
				pb.ID, pb.Title, pb.Category, pb.Phase, pb.Source, pb.Version)
			if pb.BasedOn != "" {
				fmt.Fprintf(out, "based_on: %s\n", pb.BasedOn)
			}
			if pb.Rationale != "" {
				fmt.Fprintf(out, "rationale: %s\n", pb.Rationale)
			}
			fmt.Fprintf(out, "description: %s\n", pb.Description)
			writeSecurityPlaybookList(out, "adapters", pb.Adapters)
			writeSecurityPlaybookList(out, "cwes", pb.CWEs)
			writeSecurityPlaybookList(out, "tags", pb.Tags)
			writeSecurityPlaybookList(out, "checks", pb.Checks)
			writeSecurityPlaybookList(out, "validation", pb.Validation)
			writeSecurityPlaybookList(out, "probes", pb.Probes)
			fmt.Fprintf(out, "stats: trials=%d wins=%d failures=%d (no_finding=%d refuted=%d false_positive=%d) mean_reward=%.2f\n",
				stat.Trials, stat.Wins, stat.Failures(), stat.NoFindings, stat.Refuted, stat.FalsePositives, stat.MeanReward())
			for _, outcome := range stat.History {
				fmt.Fprintf(out, "- %s %s target=%s severity=%s note=%s\n",
					outcome.At.UTC().Format("2006-01-02T15:04:05Z"), outcome.Result, outcome.Target, outcome.Severity, outcome.Note)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print playbook and stats as JSON")
	return command
}

func writeSecurityPlaybookList(out interface{ Write([]byte) (int, error) }, label string, items []string) {
	if len(items) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out, "%s:\n", label)
	for _, item := range items {
		_, _ = fmt.Fprintf(out, "  - %s\n", item)
	}
}

func newSecurityPlaybookSelectCommand() *cobra.Command {
	var target, assetType, phase string
	var tags []string
	var limit int
	var asJSON bool
	command := &cobra.Command{
		Use:   "select",
		Short: "Rank playbooks for an engagement context with UCB1",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			selections, err := store.SelectPlaybooks(secops.PlaybookSelectOptions{
				Target: target, AssetType: assetType, Phase: phase, Tags: tags, Limit: limit,
			})
			if err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, selections)
			}
			out := cmd.OutOrStdout()
			for i, sel := range selections {
				pb := sel.Playbook
				fmt.Fprintf(out, "%d. %s — %s [%s | phase=%s | %s v%d]\n", i+1, pb.ID, pb.Title, pb.Category, pb.Phase, pb.Source, pb.Version)
				fmt.Fprintf(out, "   score=%.3f (mean=%.2f exploration=%.2f context=%.2f trials=%d wins=%d) — %s\n",
					sel.Score, sel.MeanReward, sel.Exploration, sel.ContextBoost, sel.Trials, sel.Wins, sel.Reason)
				writeSecurityPlaybookList(out, "   checks", pb.Checks)
				writeSecurityPlaybookList(out, "   validation", pb.Validation)
				writeSecurityPlaybookList(out, "   probes", pb.Probes)
			}
			return nil
		},
	}
	command.Flags().StringVar(&target, "target", "", "Engagement target for context matching")
	command.Flags().StringVar(&assetType, "asset-type", "", "Asset type context: web, api, mobile, source, network, cloud or other")
	command.Flags().StringVar(&phase, "phase", "", "Filter to one engagement phase")
	command.Flags().StringArrayVar(&tags, "tag", nil, "Context tag (repeatable)")
	command.Flags().IntVar(&limit, "limit", 3, "Number of playbooks to select (1-10)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print selections as JSON")
	return command
}

func newSecurityPlaybookFeedbackCommand() *cobra.Command {
	var result, target, phase, severity, findingKey, note string
	var asJSON bool
	command := &cobra.Command{
		Use:   "feedback <id>",
		Short: "Record a playbook outcome (confirmed, no_finding, refuted, false_positive)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			stat, err := store.RecordPlaybookOutcome(secops.PlaybookOutcome{
				PlaybookID: args[0], Target: target, Phase: phase, Result: result,
				Severity: severity, FindingKey: findingKey, Note: note,
			})
			if err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, stat)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Recorded %s for %s: trials=%d wins=%d failures=%d mean_reward=%.2f\n",
				result, stat.PlaybookID, stat.Trials, stat.Wins, stat.Failures(), stat.MeanReward())
			return nil
		},
	}
	command.Flags().StringVar(&result, "result", "", "Outcome: confirmed, no_finding, refuted or false_positive")
	command.Flags().StringVar(&target, "target", "", "Target the playbook was applied to")
	command.Flags().StringVar(&phase, "phase", "", "Phase the playbook was applied in")
	command.Flags().StringVar(&severity, "severity", "", "Severity of a confirmed finding")
	command.Flags().StringVar(&findingKey, "finding-key", "", "Triage finding key (K-...) for attribution")
	command.Flags().StringVar(&note, "note", "", "Short context for the outcome")
	command.Flags().BoolVar(&asJSON, "json", false, "Print updated stats as JSON")
	_ = command.MarkFlagRequired("result")
	return command
}

func newSecurityPlaybookEvolveCommand() *cobra.Command {
	var limit int
	var asJSON bool
	command := &cobra.Command{
		Use:   "evolve",
		Short: "Suggest playbook refinements and new playbooks from recorded outcomes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			suggestions, err := store.EvolutionSuggestions(limit)
			if err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, suggestions)
			}
			out := cmd.OutOrStdout()
			if len(suggestions) == 0 {
				fmt.Fprintln(out, "No evolution suggestions yet; record outcomes or confirm attributed findings first.")
				return nil
			}
			for i, s := range suggestions {
				target := s.PlaybookID
				if s.Kind == secops.SuggestionKindCreate {
					target = s.SuggestedID
				}
				fmt.Fprintf(out, "%d. [%s] %s | category=%s | cwes=%s\n   %s\n",
					i+1, s.Kind, target, s.Category, strings.Join(s.CWEs, ", "), s.Reason)
				for _, line := range s.Evidence {
					fmt.Fprintf(out, "   evidence: %s\n", line)
				}
			}
			return nil
		},
	}
	command.Flags().IntVar(&limit, "limit", 10, "Maximum suggestions (1-50)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print suggestions as JSON")
	return command
}

func newSecurityPlaybookSaveCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "save <file.json>",
		Short: "Save or update a custom playbook from a validated JSON file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			if len(data) > 256<<10 {
				return fmt.Errorf("playbook file exceeds 256 KiB")
			}
			var pb secops.Playbook
			if err := json.Unmarshal(data, &pb); err != nil {
				return fmt.Errorf("parse playbook: %w", err)
			}
			saved, err := secops.NewStore(root).SaveCustomPlaybook(pb)
			if err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, saved)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Saved custom playbook %s (v%d): %s [%s | phase=%s]\n", saved.ID, saved.Version, saved.Title, saved.Category, saved.Phase)
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the saved playbook as JSON")
	return command
}

func newSecurityPlaybookCandidatesCommand() *cobra.Command {
	var status string
	var asJSON bool
	command := &cobra.Command{
		Use:   "candidates",
		Short: "List generated playbook candidates and their evaluation results",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			candidates, err := secops.NewStore(root).LoadPlaybookCandidates()
			if err != nil {
				return err
			}
			status = strings.ToLower(strings.TrimSpace(status))
			filtered := make([]secops.PlaybookCandidate, 0, len(candidates))
			for _, candidate := range candidates {
				if status == "" || candidate.Status == status {
					filtered = append(filtered, candidate)
				}
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, filtered)
			}
			out := cmd.OutOrStdout()
			if len(filtered) == 0 {
				fmt.Fprintln(out, "No playbook candidates recorded.")
				return nil
			}
			for _, candidate := range filtered {
				fmt.Fprintf(out, "- %s | %s | %s | passed=%t score=%.2f\n",
					candidate.ID, candidate.Status, candidate.Playbook.Title, candidate.Evaluation.Passed, candidate.Evaluation.Score)
				for _, check := range candidate.Evaluation.Checks {
					if !check.Passed {
						fmt.Fprintf(out, "  failed %s: %s\n", check.Name, check.Detail)
					}
				}
				if candidate.PromotedVersion > 0 {
					fmt.Fprintf(out, "  promoted version: v%d\n", candidate.PromotedVersion)
				}
				if candidate.RejectionReason != "" {
					fmt.Fprintf(out, "  rejection reason: %s\n", candidate.RejectionReason)
				}
			}
			return nil
		},
	}
	command.Flags().StringVar(&status, "status", "", "Filter by status: candidate, promoted or rejected")
	command.Flags().BoolVar(&asJSON, "json", false, "Print candidates as JSON")
	return command
}

func newSecurityPlaybookPromoteCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "promote <id>",
		Short: "Promote a passing candidate into the custom playbook library",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			saved, err := secops.NewStore(root).PromotePlaybookCandidate(args[0])
			if err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, saved)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Promoted %s as custom playbook v%d: %s\n", saved.ID, saved.Version, saved.Title)
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the promoted playbook as JSON")
	return command
}

func newSecurityPlaybookRejectCommand() *cobra.Command {
	var reason string
	var asJSON bool
	command := &cobra.Command{
		Use:   "reject <id>",
		Short: "Reject a playbook candidate with an optional reason",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			if err := store.RejectPlaybookCandidate(args[0], reason); err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, map[string]any{"id": strings.ToLower(strings.TrimSpace(args[0])), "status": secops.CandidateStatusRejected})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Rejected candidate %s.\n", args[0])
			return nil
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "Short rejection reason")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the result as JSON")
	return command
}

func newSecurityPlaybookRollbackCommand() *cobra.Command {
	var version int
	var asJSON bool
	command := &cobra.Command{
		Use:   "rollback <id>",
		Short: "Restore an archived custom playbook version as a new version",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			restored, err := secops.NewStore(root).RollbackCustomPlaybook(args[0], version)
			if err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, restored)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Rolled back %s to archived v%d as new version v%d.\n", restored.ID, version, restored.Version)
			return nil
		},
	}
	command.Flags().IntVar(&version, "version", 0, "Archived version number to restore")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the restored playbook as JSON")
	_ = command.MarkFlagRequired("version")
	return command
}

func newSecurityPlaybookBenchmarkCommand() *cobra.Command {
	var rounds int
	var seed int64
	var armsSpec string
	var asJSON bool
	command := &cobra.Command{
		Use:   "benchmark",
		Short: "Benchmark UCB1 playbook selection against uniform random on a deterministic scenario",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := secops.DefaultPlaybookBenchmarkConfig()
			if cmd.Flags().Changed("rounds") {
				cfg.Rounds = rounds
			}
			if cmd.Flags().Changed("seed") {
				cfg.Seed = seed
			}
			if strings.TrimSpace(armsSpec) != "" {
				arms, err := parseBenchmarkArms(armsSpec)
				if err != nil {
					return err
				}
				cfg.Arms = arms
			}
			result, err := secops.RunPlaybookBenchmark(cfg)
			if err != nil {
				return err
			}
			if asJSON {
				return writeSecurityPlaybookJSON(cmd, result)
			}
			fmt.Fprint(cmd.OutOrStdout(), secops.RenderPlaybookBenchmark(result))
			return nil
		},
	}
	command.Flags().IntVar(&rounds, "rounds", 500, "Number of selection rounds (10-100000)")
	command.Flags().Int64Var(&seed, "seed", 1, "Random seed for deterministic replay")
	command.Flags().StringVar(&armsSpec, "arms", "", "Comma-separated id=hitProbability arms (for example pb-a=0.8,pb-b=0.2)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the benchmark result as JSON")
	return command
}

func parseBenchmarkArms(spec string) ([]secops.PlaybookBenchmarkArm, error) {
	parts := strings.Split(spec, ",")
	arms := make([]secops.PlaybookBenchmarkArm, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, probRaw, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("arm %q must be id=probability", part)
		}
		var probability float64
		if _, err := fmt.Sscanf(strings.TrimSpace(probRaw), "%f", &probability); err != nil {
			return nil, fmt.Errorf("arm %q has an invalid probability", part)
		}
		arms = append(arms, secops.PlaybookBenchmarkArm{PlaybookID: strings.TrimSpace(id), HitProbability: probability})
	}
	return arms, nil
}
