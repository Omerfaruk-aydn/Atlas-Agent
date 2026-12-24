package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/event"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/runledger"
	"github.com/spf13/cobra"
)

var (
	sessionLedgerTurn int
	sessionLedgerJSON bool
)

var sessionLedgerCmd = &cobra.Command{
	Use:   "ledger <id>",
	Short: "Replay the durable run ledger of a session (steps, models, tools, cost, verdicts)",
	Long: "Read the hash-chained run ledger recorded for a session: each turn's prompt, every model step with its " +
		"model, effort, phase, token usage, cost and duration, the tool calls and results, and the final completion " +
		"verdict with its requirement traceability rows. The chain is verified before display; --turn limits the " +
		"replay to one turn and --json prints the structured timeline. ID can be a UUID, full hash, or hash prefix.",
	Args: cobra.ExactArgs(1),
	RunE: runSessionLedger,
}

func init() {
	sessionLedgerCmd.Flags().IntVar(&sessionLedgerTurn, "turn", 0, "Only replay this turn number")
	sessionLedgerCmd.Flags().BoolVar(&sessionLedgerJSON, "json", false, "Print the replay timeline as JSON")
	sessionCmd.AddCommand(sessionLedgerCmd)
}

func runSessionLedger(cmd *cobra.Command, args []string) error {
	event.SetNonInteractive(true)
	ctx, svc, cleanup, err := sessionSetup(cmd)
	if err != nil {
		return err
	}
	defer cleanup()
	sess, err := resolveSessionID(ctx, svc.sessions, args[0])
	if err != nil {
		return err
	}
	dataDir := svc.cfg.Config().Options.DataDirectory
	events, err := runledger.Load(dataDir, sess.ID, 0)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		if sessionLedgerJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(runledger.ReplayView{Session: sess.ID})
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No ledger events recorded for this session.")
		return err
	}
	if err := runledger.Verify(events); err != nil {
		return fmt.Errorf("run ledger integrity check failed: %w", err)
	}
	if sessionLedgerTurn > 0 {
		filtered := make([]runledger.Event, 0, len(events))
		for _, ev := range events {
			if ev.Turn == sessionLedgerTurn {
				filtered = append(filtered, ev)
			}
		}
		if len(filtered) == 0 {
			return fmt.Errorf("turn %d is not recorded in the ledger", sessionLedgerTurn)
		}
		events = filtered
	}
	view := runledger.BuildReplay(events)
	if sessionLedgerJSON {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(view)
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), runledger.FormatReplay(view))
	return err
}
