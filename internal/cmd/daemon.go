package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/daemon"
	"github.com/spf13/cobra"
)

func newDaemonCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "daemon",
		Short: "Always-on supervisor for headless jobs across projects",
		Long: "Run the Atlas daemon: a durable, loopback-only job supervisor that executes headless " +
			"`atlas run` jobs across projects with priorities, per-workspace single-writer leases, " +
			"timeouts, token/cost budgets, crash recovery and a Mission Control API.\n\n" +
			"Start it in the foreground with `atlas daemon run` (or just `atlas daemon`), then submit " +
			"work with `atlas job submit`. The endpoint and token live in <state-dir>/daemon.json; " +
			"clients find them automatically.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemon(cmd)
		},
	}
	command.PersistentFlags().Bool("json", false, "Print machine-readable JSON")
	command.PersistentFlags().String("daemon-dir", "", "Daemon state directory (defaults to the per-user daemon directory)")
	command.AddCommand(
		newDaemonRunCommand(),
		newDaemonStatusCommand(),
		newDaemonStopCommand(),
	)
	return command
}

func init() { rootCmd.AddCommand(newDaemonCommand()) }

func daemonDirFlag(cmd *cobra.Command) string {
	value, _ := cmd.Flags().GetString("daemon-dir")
	if value != "" {
		return value
	}
	return daemon.DefaultDir()
}

func daemonWantsJSON(cmd *cobra.Command) bool {
	value, _ := cmd.Flags().GetBool("json")
	return value
}

func daemonWriteJSON(cmd *cobra.Command, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func newDaemonRunCommand() *cobra.Command {
	var (
		addr        string
		concurrency int
		lease       time.Duration
		poll        time.Duration
	)
	command := &cobra.Command{
		Use:   "run",
		Short: "Run the daemon in the foreground until interrupted",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDaemonWithOptions(cmd, daemon.Config{
				Dir:           daemonDirFlag(cmd),
				Addr:          addr,
				MaxConcurrent: concurrency,
				LeaseDuration: lease,
				PollInterval:  poll,
			})
		},
	}
	command.Flags().StringVar(&addr, "addr", "127.0.0.1:0", "Loopback listen address for the control API")
	command.Flags().IntVar(&concurrency, "concurrency", 2, "Maximum simultaneous jobs across all workspaces")
	command.Flags().DurationVar(&lease, "lease", 60*time.Second, "Job lease duration before recovery treats it as lost")
	command.Flags().DurationVar(&poll, "poll", 200*time.Millisecond, "Queue polling interval")
	return command
}

func runDaemon(cmd *cobra.Command) error {
	return runDaemonWithOptions(cmd, daemon.Config{
		Dir:           daemonDirFlag(cmd),
		Addr:          "127.0.0.1:0",
		MaxConcurrent: 2,
	})
}

func runDaemonWithOptions(cmd *cobra.Command, cfg daemon.Config) error {
	d, err := daemon.New(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, os.Kill)
	defer stop()
	if err := d.Start(context.Background()); err != nil {
		_ = d.Stop(context.Background())
		return err
	}
	state := d.State()
	if daemonWantsJSON(cmd) {
		_ = daemonWriteJSON(cmd, map[string]any{"addr": state.Addr, "pid": state.PID, "dir": d.Dir(), "started_at": state.StartedAt})
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "Atlas daemon running at %s (pid %d, state %s)\n", state.Addr, state.PID, d.Dir())
	}
	select {
	case <-ctx.Done():
	case <-d.Done():
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := d.Stop(stopCtx); err != nil {
		return fmt.Errorf("stop daemon: %w", err)
	}
	return nil
}

func newDaemonStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Show daemon health, endpoint and queue totals",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir := daemonDirFlag(cmd)
			client, err := daemon.ClientForDir(dir)
			if err != nil {
				return err
			}
			if err := client.Health(cmd.Context()); err != nil {
				return fmt.Errorf("daemon is not reachable: %w", err)
			}
			stats, err := client.Stats(cmd.Context())
			if err != nil {
				return err
			}
			state, _ := daemon.LoadState(dir)
			addr, pid := client.Addr, stats.PID
			if state != nil {
				addr, pid = state.Addr, state.PID
			}
			if daemonWantsJSON(cmd) {
				return daemonWriteJSON(cmd, map[string]any{
					"running": true, "addr": addr, "pid": pid, "state_dir": dir, "stats": stats,
				})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "daemon running at %s (pid %d, state %s)\n", addr, pid, dir)
			fmt.Fprintf(out, "jobs: total %d, queued %d, running %d, paused %d, succeeded %d, failed %d, cancelled %d, interrupted %d\n",
				stats.Total, stats.Queued, stats.Running, stats.Paused, stats.Succeeded, stats.Failed, stats.Cancelled, stats.Interrupted)
			fmt.Fprintf(out, "workers: %d active of %d concurrent; workspace slots: %d\n", stats.ActiveWorkers, stats.MaxConcurrent, stats.MaxWorkspaceSlots)
			fmt.Fprintf(out, "usage: %d tokens, $%.4f\n", stats.UsedTokens, stats.UsedCostUSD)
			return nil
		},
	}
}

func newDaemonStopCommand() *cobra.Command {
	return &cobra.Command{
		Use: "stop", Short: "Ask the running daemon to shut down and wait for it to exit",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir := daemonDirFlag(cmd)
			client, err := daemon.ClientForDir(dir)
			if err != nil {
				return err
			}
			if err := client.Stop(cmd.Context()); err != nil {
				return fmt.Errorf("stop daemon: %w", err)
			}
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := daemon.LoadState(dir); err != nil {
					if daemonWantsJSON(cmd) {
						return daemonWriteJSON(cmd, map[string]any{"stopped": true})
					}
					fmt.Fprintln(cmd.OutOrStdout(), "Atlas daemon stopped.")
					return nil
				}
				time.Sleep(100 * time.Millisecond)
			}
			return fmt.Errorf("daemon did not stop within 15 seconds")
		},
	}
}
