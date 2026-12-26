package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/spf13/cobra"
)

func newSecurityOpplanCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "opplan",
		Short: "Show, refresh or update the persistent engagement plan (OPPLAN)",
		Long: "The engagement plan turns the authorized scope, program, runs, triage, playbook outcomes and " +
			"coverage into phase-ordered objectives with prerequisites, RoE status, progress and next actions. " +
			"It is stored in .atlas/security/opplan.json.",
	}
	command.AddCommand(
		newSecurityOpplanShowCommand(),
		newSecurityOpplanBuildCommand(),
		newSecurityOpplanUpdateCommand(),
	)
	return command
}

func newSecurityOpplanShowCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "show",
		Short: "Ensure, refresh and print the engagement plan",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			if _, err := store.EnsureOpplan(""); err != nil {
				return err
			}
			plan, err := store.RefreshOpplan()
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(plan, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), secops.RenderOpplanMarkdown(plan))
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the engagement plan as JSON")
	return command
}

func newSecurityOpplanBuildCommand() *cobra.Command {
	var goal string
	var asJSON bool
	command := &cobra.Command{
		Use:   "build",
		Short: "Rebuild the engagement plan from the current workspace state",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := secops.NewStore(root).BuildOpplan(goal)
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(plan, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), secops.RenderOpplanMarkdown(plan))
			return nil
		},
	}
	command.Flags().StringVar(&goal, "goal", "", "Engagement goal for the plan")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the engagement plan as JSON")
	return command
}

func newSecurityOpplanUpdateCommand() *cobra.Command {
	var status, evidence string
	var asJSON bool
	command := &cobra.Command{
		Use:   "update <objective-id>",
		Short: "Set an objective's status manually (done, blocked, skipped, active, pending)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			plan, err := secops.NewStore(root).UpdateOpplanObjective(args[0], strings.TrimSpace(status), evidence)
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(plan, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), secops.RenderOpplanMarkdown(plan))
			return nil
		},
	}
	command.Flags().StringVar(&status, "status", "", "Objective status: pending, active, done, blocked or skipped")
	command.Flags().StringVar(&evidence, "evidence", "", "Evidence or reference recorded on the objective (for example report path)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print the engagement plan as JSON")
	return command
}

func newSecurityChainsCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "chains",
		Short: "Build and print the attack-chain graph from confirmed findings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			graph, err := secops.NewStore(root).BuildChainGraph()
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(graph, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), secops.RenderChainGraphMarkdown(graph))
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the attack-chain graph as JSON")
	return command
}
