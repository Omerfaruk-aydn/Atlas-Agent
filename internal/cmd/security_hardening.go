package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/spf13/cobra"
)

func newSecurityAuditLogCommand() *cobra.Command {
	var limit int
	var asJSON bool
	command := &cobra.Command{
		Use:   "audit-log",
		Short: "Show the persisted security audit log (scope, runs, validation, triage, playbooks)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			events, err := secops.NewStore(root).ListAudit(limit)
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(events, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), secops.RenderAuditLog(events))
			return nil
		},
	}
	command.Flags().IntVar(&limit, "limit", 50, "Maximum events to show (1-500)")
	command.Flags().BoolVar(&asJSON, "json", false, "Print audit events as JSON")
	return command
}

func newSecurityKillSwitchCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "kill-switch <on|off|status>",
		Short: "Engage or release the workspace security kill switch",
		Long: "The kill switch blocks every security run, validation and proxied request in this workspace " +
			"(.atlas/security/KILL). Setting " + secops.KillSwitchEnv + " to a truthy value does the same for the process.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			switch strings.ToLower(strings.TrimSpace(args[0])) {
			case "status":
				active := store.KillSwitchActive()
				fmt.Fprintf(cmd.OutOrStdout(), "Kill switch: %s (file %s)\n", killSwitchLabel(active), store.KillSwitchPath())
				return nil
			case "on", "off":
				if err := store.SetKillSwitch(args[0] == "on"); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Kill switch: %s (file %s)\n", killSwitchLabel(args[0] == "on"), store.KillSwitchPath())
				return nil
			default:
				return fmt.Errorf("use on, off or status")
			}
		},
	}
	return command
}

func killSwitchLabel(active bool) string {
	if active {
		return "ENGAGED (all security actions blocked)"
	}
	return "released"
}
