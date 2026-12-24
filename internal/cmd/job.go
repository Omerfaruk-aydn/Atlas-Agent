package cmd

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/daemon"
	"github.com/spf13/cobra"
)

func newJobCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "job",
		Short: "Submit and control background jobs on the Atlas daemon",
		Long: "The job client talks to the local Atlas daemon (start it with `atlas daemon`). " +
			"Jobs are durable headless Atlas runs with priorities, timeouts, token/cost budgets " +
			"and idempotency keys.",
	}
	command.PersistentFlags().Bool("json", false, "Print machine-readable JSON")
	command.PersistentFlags().String("daemon-dir", "", "Daemon state directory (defaults to the per-user daemon directory)")
	command.AddCommand(
		newJobSubmitCommand(),
		newJobListCommand(),
		newJobShowCommand(),
		newJobLogsCommand(),
		newJobWaitCommand(),
		newJobCancelCommand(),
		newJobPauseCommand(),
		newJobResumeCommand(),
		newJobRetryCommand(),
		newJobDeleteCommand(),
		newJobStatsCommand(),
	)
	return command
}

func init() { rootCmd.AddCommand(newJobCommand()) }

func jobClient(cmd *cobra.Command) (*daemon.Client, error) {
	return daemon.ClientForDir(daemonDirFlag(cmd))
}

func newJobSubmitCommand() *cobra.Command {
	var (
		agent          string
		model          string
		permissions    string
		priority       int
		maxAttempts    int
		timeoutSeconds int
		tokenBudget    int64
		costBudget     float64
		idempotency    string
		wait           bool
		waitTimeout    time.Duration
	)
	command := &cobra.Command{
		Use:   "submit [prompt...]",
		Short: "Enqueue a headless Atlas prompt",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspace, err := workflowRoot(cmd)
			if err != nil {
				return err
			}
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			job, _, err := client.Submit(cmd.Context(), daemon.SubmitRequest{
				Workspace: workspace, Prompt: strings.Join(args, " "),
				Agent: agent, Model: model, Permissions: permissions,
				Priority: priority, MaxAttempts: maxAttempts, TimeoutSeconds: timeoutSeconds,
				TokenBudget: tokenBudget, CostBudgetUSD: costBudget, IdempotencyKey: idempotency,
			})
			if err != nil {
				return err
			}
			if daemonWantsJSON(cmd) && !wait {
				return daemonWriteJSON(cmd, map[string]any{"job": job})
			}
			if !daemonWantsJSON(cmd) {
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s [%s]\n", job.ID, job.Workspace, job.Status)
			}
			if !wait {
				return nil
			}
			final, err := waitForDaemonJob(cmd.Context(), client, job.ID, waitTimeout)
			if err != nil {
				return err
			}
			return reportDaemonJob(cmd, final)
		},
	}
	command.Flags().StringVar(&agent, "agent", "", "Configured subagent name to hand the prompt to")
	command.Flags().StringVar(&model, "model", "", "Model override (model or provider/model)")
	command.Flags().StringVar(&permissions, "permissions", daemon.PermissionsConfigured, "Unattended permission policy: configured, readonly, edits or auto")
	command.Flags().IntVar(&priority, "priority", 0, "Queue priority (-100 to 100, higher runs first)")
	command.Flags().IntVar(&maxAttempts, "max-attempts", 0, "Maximum attempts on failure (default 1, up to 10)")
	command.Flags().IntVar(&timeoutSeconds, "timeout", 0, "Timeout in seconds (0 means no timeout)")
	command.Flags().Int64Var(&tokenBudget, "token-budget", 0, "Fail the job when token usage exceeds this budget")
	command.Flags().Float64Var(&costBudget, "cost-budget", 0, "Fail the job when cost in USD exceeds this budget")
	command.Flags().StringVar(&idempotency, "idempotency-key", "", "Return the existing job instead of creating a duplicate")
	command.Flags().BoolVar(&wait, "wait", false, "Wait for the job to finish and report its outcome")
	command.Flags().DurationVar(&waitTimeout, "wait-timeout", 30*time.Minute, "Maximum time to wait with --wait")
	return command
}

func waitForDaemonJob(ctx context.Context, client *daemon.Client, id string, timeout time.Duration) (daemon.Job, error) {
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		job, err := client.GetJob(ctx, id)
		if err != nil {
			return daemon.Job{}, err
		}
		if job.Status.Terminal() {
			return job, nil
		}
		if time.Now().After(deadline) {
			return job, fmt.Errorf("timed out waiting for job %s (status %s)", id, job.Status)
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-ticker.C:
		}
	}
}

func reportDaemonJob(cmd *cobra.Command, job daemon.Job) error {
	if daemonWantsJSON(cmd) {
		if err := daemonWriteJSON(cmd, map[string]any{"job": job}); err != nil {
			return err
		}
	} else {
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "%s [%s]", job.ID, job.Status)
		if job.ExitCode != nil {
			fmt.Fprintf(out, " exit=%d", *job.ExitCode)
		}
		fmt.Fprintf(out, " tokens=%d cost=$%.4f\n", job.UsedTokens, job.UsedCostUSD)
		if job.Error != "" {
			fmt.Fprintf(out, "error: %s\n", job.Error)
		}
		if strings.TrimSpace(job.Result) != "" {
			fmt.Fprintf(out, "%s\n", job.Result)
		}
	}
	switch job.Status {
	case daemon.StatusSucceeded:
		return nil
	case daemon.StatusFailed:
		return fmt.Errorf("job %s failed: %s", job.ID, job.Error)
	case daemon.StatusCancelled:
		return fmt.Errorf("job %s was cancelled: %s", job.ID, job.Error)
	case daemon.StatusInterrupted:
		return fmt.Errorf("job %s was interrupted: %s", job.ID, job.Error)
	}
	return nil
}

func newJobListCommand() *cobra.Command {
	var status, workspace string
	var limit int
	command := &cobra.Command{
		Use: "list", Short: "List jobs",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			filter := daemon.ListFilter{Limit: limit, Workspace: workspace}
			if status != "" {
				filter.Status = daemon.Status(strings.ToLower(status))
				if !filter.Status.Valid() {
					return fmt.Errorf("unknown status %q", status)
				}
			}
			jobs, err := client.ListJobs(cmd.Context(), filter)
			if err != nil {
				return err
			}
			if daemonWantsJSON(cmd) {
				return daemonWriteJSON(cmd, map[string]any{"jobs": jobs, "count": len(jobs)})
			}
			out := cmd.OutOrStdout()
			if len(jobs) == 0 {
				fmt.Fprintln(out, "No jobs.")
				return nil
			}
			for _, job := range jobs {
				fmt.Fprintf(out, "%s %-11s prio=%d attempts=%d/%d tokens=%d cost=$%.4f %s\n",
					job.ID, job.Status, job.Priority, job.Attempts, job.MaxAttempts, job.UsedTokens, job.UsedCostUSD, job.Workspace)
			}
			return nil
		},
	}
	command.Flags().StringVar(&status, "status", "", "Filter by status")
	command.Flags().StringVar(&workspace, "workspace", "", "Filter by workspace path")
	command.Flags().IntVar(&limit, "limit", 100, "Maximum jobs to list")
	return command
}

func newJobShowCommand() *cobra.Command {
	command := &cobra.Command{
		Use: "show <id>", Short: "Show one job with its state transitions",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			job, err := client.GetJob(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			events, err := client.Events(cmd.Context(), args[0], 100)
			if err != nil {
				return err
			}
			if daemonWantsJSON(cmd) {
				return daemonWriteJSON(cmd, map[string]any{"job": job, "events": events})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "job %s [%s] %s\n", job.ID, job.Status, job.Kind)
			fmt.Fprintf(out, "workspace: %s\n", job.Workspace)
			fmt.Fprintf(out, "permissions: %s; priority: %d; attempts: %d/%d\n", job.Permissions, job.Priority, job.Attempts, job.MaxAttempts)
			if job.Agent != "" {
				fmt.Fprintf(out, "agent: %s\n", job.Agent)
			}
			if job.Model != "" {
				fmt.Fprintf(out, "model: %s\n", job.Model)
			}
			if job.TimeoutSeconds > 0 {
				fmt.Fprintf(out, "timeout: %ds\n", job.TimeoutSeconds)
			}
			if job.TokenBudget > 0 || job.CostBudgetUSD > 0 {
				fmt.Fprintf(out, "budget: tokens %d, cost $%.4f\n", job.TokenBudget, job.CostBudgetUSD)
			}
			fmt.Fprintf(out, "usage: tokens %d, cost $%.4f\n", job.UsedTokens, job.UsedCostUSD)
			if job.SessionID != "" {
				fmt.Fprintf(out, "session: %s\n", job.SessionID)
			}
			if job.Error != "" {
				fmt.Fprintf(out, "error: %s\n", job.Error)
			}
			if strings.TrimSpace(job.Result) != "" {
				fmt.Fprintf(out, "result:\n%s\n", job.Result)
			}
			fmt.Fprintln(out, "events:")
			for _, ev := range events {
				fmt.Fprintf(out, "  %s %s", formatDaemonTime(ev.At), ev.Kind)
				if ev.Message != "" {
					fmt.Fprintf(out, ": %s", ev.Message)
				}
				fmt.Fprintln(out)
			}
			return nil
		},
	}
	return command
}

func formatDaemonTime(ms int64) string {
	if ms <= 0 {
		return "-"
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}

func newJobLogsCommand() *cobra.Command {
	var tail int
	command := &cobra.Command{
		Use: "logs <id>", Short: "Print the tail of a job's JSONL output log",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			logs, err := client.Logs(cmd.Context(), args[0], tail)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), logs)
			return err
		},
	}
	command.Flags().IntVar(&tail, "tail", 64<<10, "Number of trailing bytes to return")
	return command
}

func newJobWaitCommand() *cobra.Command {
	var timeout time.Duration
	command := &cobra.Command{
		Use: "wait <id>", Short: "Wait for a job to reach a terminal state and report its outcome",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			job, err := waitForDaemonJob(cmd.Context(), client, args[0], timeout)
			if err != nil {
				return err
			}
			return reportDaemonJob(cmd, job)
		},
	}
	command.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "Maximum time to wait")
	return command
}

func jobActionCommand(use, short string, action func(context.Context, *daemon.Client, string, string) (daemon.Job, error)) *cobra.Command {
	var reason string
	command := &cobra.Command{
		Use: use, Short: short,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			job, err := action(cmd.Context(), client, args[0], reason)
			if err != nil {
				return err
			}
			if daemonWantsJSON(cmd) {
				return daemonWriteJSON(cmd, map[string]any{"job": job})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s [%s]\n", job.ID, job.Status)
			return nil
		},
	}
	if use == "cancel <id>" {
		command.Flags().StringVar(&reason, "reason", "", "Reason recorded with the cancellation")
	}
	return command
}

func newJobCancelCommand() *cobra.Command {
	return jobActionCommand("cancel <id>", "Cancel a queued, paused or running job", func(ctx context.Context, c *daemon.Client, id, reason string) (daemon.Job, error) {
		return c.Cancel(ctx, id, reason)
	})
}

func newJobPauseCommand() *cobra.Command {
	return jobActionCommand("pause <id>", "Pause a queued job", func(ctx context.Context, c *daemon.Client, id, _ string) (daemon.Job, error) {
		return c.Pause(ctx, id)
	})
}

func newJobResumeCommand() *cobra.Command {
	return jobActionCommand("resume <id>", "Resume a paused job", func(ctx context.Context, c *daemon.Client, id, _ string) (daemon.Job, error) {
		return c.Resume(ctx, id)
	})
}

func newJobRetryCommand() *cobra.Command {
	return jobActionCommand("retry <id>", "Retry a failed, cancelled or interrupted job", func(ctx context.Context, c *daemon.Client, id, _ string) (daemon.Job, error) {
		return c.Retry(ctx, id)
	})
}

func newJobDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use: "delete <id>", Short: "Delete a terminal job and its log",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			if err := client.Delete(cmd.Context(), args[0]); err != nil {
				return err
			}
			if daemonWantsJSON(cmd) {
				return daemonWriteJSON(cmd, map[string]any{"deleted": args[0]})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted job %s.\n", args[0])
			return nil
		},
	}
}

func newJobStatsCommand() *cobra.Command {
	return &cobra.Command{
		Use: "stats", Short: "Show queue totals and usage",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := jobClient(cmd)
			if err != nil {
				return err
			}
			stats, err := client.Stats(cmd.Context())
			if err != nil {
				return err
			}
			if daemonWantsJSON(cmd) {
				return daemonWriteJSON(cmd, stats)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "total %d, queued %d, running %d, paused %d, succeeded %d, failed %d, cancelled %d, interrupted %d\n",
				stats.Total, stats.Queued, stats.Running, stats.Paused, stats.Succeeded, stats.Failed, stats.Cancelled, stats.Interrupted)
			fmt.Fprintf(out, "workers: %d/%d; tokens %s; cost $%.4f\n", stats.ActiveWorkers, stats.MaxConcurrent, strconv.FormatInt(stats.UsedTokens, 10), stats.UsedCostUSD)
			return nil
		},
	}
}
