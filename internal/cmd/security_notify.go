package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/spf13/cobra"
)

func newSecurityNotifyCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "notify",
		Short: "Manage outbound webhook notifications for completed runs and plans",
		Long: "Configure webhook, Slack or Discord notifications in .atlas/security/integrations.json. " +
			"Target URLs are credentials and are masked in listings. Notifications are sent after a run or " +
			"plan completes, fails or is canceled; plan steps do not send per-run messages.",
	}
	command.AddCommand(
		newSecurityNotifyListCommand(),
		newSecurityNotifyAddCommand(),
		newSecurityNotifyRemoveCommand(),
		newSecurityNotifyToggleCommand(false),
		newSecurityNotifyToggleCommand(true),
		newSecurityNotifyTestCommand(),
	)
	return command
}

func newSecurityNotifyListCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "list",
		Short: "List configured notification targets (URLs and secrets masked)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			cfg, err := secops.NewStore(root).LoadIntegrations()
			if err != nil {
				return err
			}
			if asJSON {
				data, marshalErr := json.MarshalIndent(cfg.Sanitized(), "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			if len(cfg.Notifications) == 0 {
				fmt.Fprintln(out, "No notification targets configured. Add one with `atlas security notify add`.")
				return nil
			}
			for _, target := range cfg.Notifications {
				state := "enabled"
				if target.Disabled {
					state = "disabled"
				}
				events := "all events"
				if len(target.Events) > 0 {
					events = strings.Join(target.Events, ", ")
				}
				fmt.Fprintf(out, "%s (%s) — %s — %s\n", target.ID, target.Kind, state, secops.MaskWebhookURL(target.URL))
				fmt.Fprintf(out, "  events: %s", events)
				if target.MinSeverity != "" {
					fmt.Fprintf(out, " | min severity: %s", target.MinSeverity)
				}
				if target.Secret != "" {
					fmt.Fprint(out, " | signed: yes")
				}
				if target.Note != "" {
					fmt.Fprintf(out, " | note: %s", target.Note)
				}
				fmt.Fprintln(out)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the sanitized integration configuration as JSON")
	return command
}

func newSecurityNotifyAddCommand() *cobra.Command {
	var (
		url, kind, minSeverity, secret, note string
		events                               []string
		disabled                             bool
	)
	command := &cobra.Command{
		Use:   "add <id>",
		Short: "Add or replace a notification target (webhook, slack or discord)",
		Long: "Adds a target to .atlas/security/integrations.json. The URL is stored only in that file " +
			"and is masked everywhere else. For generic webhooks, --secret enables an " +
			"X-Atlas-Signature: sha256=<hmac> header over the JSON body.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			target := secops.NotificationTarget{
				ID: args[0], Kind: kind, URL: strings.TrimSpace(url), Events: events,
				MinSeverity: minSeverity, Secret: secret, Note: note, Disabled: disabled,
			}
			if err := target.Validate(); err != nil {
				return err
			}
			cfg, err := secops.NewStore(root).UpsertNotification(target)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Saved notification %q (events: %s).\n", target.ID, eventSummary(target.Events))
			if err != nil {
				return err
			}
			_ = cfg
			return nil
		},
	}
	command.Flags().StringVar(&url, "url", "", "Webhook URL (required)")
	command.Flags().StringVar(&kind, "kind", secops.NotificationWebhook, "Target kind: webhook, slack or discord")
	command.Flags().StringSliceVar(&events, "events", nil, "Events to send (run.completed,run.failed,plan.completed,plan.partial,plan.failed,plan.canceled); empty means all")
	command.Flags().StringVar(&minSeverity, "min-severity", "", "Only notify for completed runs/plans with at least this finding severity")
	command.Flags().StringVar(&secret, "secret", "", "Optional HMAC-SHA256 signing secret for generic webhook targets")
	command.Flags().StringVar(&note, "note", "", "Optional note")
	command.Flags().BoolVar(&disabled, "disabled", false, "Create the target disabled")
	_ = command.MarkFlagRequired("url")
	return command
}

func eventSummary(events []string) string {
	if len(events) == 0 {
		return "all events"
	}
	return strings.Join(events, ", ")
}

func newSecurityNotifyRemoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <id>",
		Short: "Remove a notification target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if _, err := secops.NewStore(root).RemoveNotification(args[0]); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed notification %q.\n", strings.ToLower(strings.TrimSpace(args[0])))
			return err
		},
	}
}

func newSecurityNotifyToggleCommand(enable bool) *cobra.Command {
	use, short := "disable <id>", "Disable a notification target without deleting it"
	if enable {
		use, short = "enable <id>", "Re-enable a disabled notification target"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			if _, err := secops.NewStore(root).UpdateNotification(args[0], func(target *secops.NotificationTarget) error {
				target.Disabled = !enable
				return nil
			}); err != nil {
				return err
			}
			state := "disabled"
			if enable {
				state = "enabled"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Notification %q %s.\n", strings.ToLower(strings.TrimSpace(args[0])), state)
			return err
		},
	}
}

func newSecurityNotifyTestCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "test <id>",
		Short: "Send a test message to one notification target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			result, err := secops.NewService(root).SendTestNotification(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if result.Status != "sent" {
				return fmt.Errorf("notification %q test failed: %s", result.TargetID, result.Error)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Test notification sent to %q (HTTP %d).\n", result.TargetID, result.HTTPStatus)
			return err
		},
	}
}

func newSecurityOOBCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "oob",
		Short: "Show or configure the out-of-band callback listener for native templates",
		Long: "Native templates can reference {{CallbackURL}} or {{CallbackHost}} and match with a `type: oob` " +
			"matcher. The listener binds to 127.0.0.1:0 by default; set --public-base when the target must reach " +
			"a forwarded address. Only callbacks for the per-run random token are recorded.",
	}
	command.AddCommand(newSecurityOOBShowCommand(), newSecurityOOBSetCommand())
	return command
}

func newSecurityOOBShowCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "show",
		Short: "Show the OOB callback configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			cfg, err := secops.NewStore(root).LoadIntegrations()
			if err != nil {
				return err
			}
			oob := cfg.OOB.Normalized()
			if asJSON {
				data, marshalErr := json.MarshalIndent(oob, "", "  ")
				if marshalErr != nil {
					return marshalErr
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Listen: %s\n", oob.Listen)
			publicBase := "(listener address)"
			if oob.PublicBase != "" {
				publicBase = oob.PublicBase
			}
			fmt.Fprintf(out, "Public base: %s\n", publicBase)
			fmt.Fprintf(out, "Wait: %dms\n", oob.WaitMS)
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "Print the OOB configuration as JSON")
	return command
}

func newSecurityOOBSetCommand() *cobra.Command {
	var (
		listen, publicBase string
		waitMS             int
		reset              bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "Update the OOB callback listener settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			store := secops.NewStore(root)
			var oob secops.OOBConfig
			if !reset {
				cfg, loadErr := store.LoadIntegrations()
				if loadErr != nil {
					return loadErr
				}
				oob = cfg.OOB
			}
			if cmd.Flags().Changed("listen") {
				oob.Listen = listen
			}
			if cmd.Flags().Changed("public-base") {
				oob.PublicBase = publicBase
			}
			if cmd.Flags().Changed("wait-ms") {
				oob.WaitMS = waitMS
			}
			if reset {
				oob = secops.OOBConfig{}
			}
			cfg, err := store.SetOOB(oob)
			if err != nil {
				return err
			}
			norm := cfg.OOB.Normalized()
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "OOB listener: %s, public base: %s, wait: %dms\n",
				norm.Listen, defaultString(norm.PublicBase, "(listener address)"), norm.WaitMS)
			return err
		},
	}
	command.Flags().StringVar(&listen, "listen", "", "Listen address host:port (default 127.0.0.1:0)")
	command.Flags().StringVar(&publicBase, "public-base", "", "Public base URL that forwards to the listener")
	command.Flags().IntVar(&waitMS, "wait-ms", 0, "Callback wait window in milliseconds (100-5000, default 1500)")
	command.Flags().BoolVar(&reset, "reset", false, "Reset OOB settings to defaults")
	return command
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
