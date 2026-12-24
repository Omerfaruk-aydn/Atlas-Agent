package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/daemon"
	"github.com/stretchr/testify/require"
)

func runDaemonCLI(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	command := newDaemonCommand()
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&bytes.Buffer{})
	command.SetArgs(append([]string{"--daemon-dir", dir}, args...))
	err := command.ExecuteContext(t.Context())
	return out.String(), err
}

func runJobCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	command := newJobCommand()
	command.PersistentFlags().String("cwd", "", "")
	command.PersistentFlags().String("data-dir", "", "")
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&bytes.Buffer{})
	command.SetArgs(args)
	err := command.ExecuteContext(t.Context())
	return out.String(), err
}

func TestDaemonCLIRunStatusStop(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "daemon")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		command := newDaemonCommand()
		command.SetOut(&bytes.Buffer{})
		command.SetErr(&bytes.Buffer{})
		command.SetArgs([]string{
			"run", "--daemon-dir", dir, "--addr", "127.0.0.1:0",
			"--concurrency", "2", "--poll", "20ms",
		})
		errCh <- command.ExecuteContext(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := daemon.LoadState(dir); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not publish its state file")
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, err := runDaemonCLI(t, dir, "status", "--json")
	require.NoError(t, err, out)
	var status struct {
		Running bool         `json:"running"`
		Addr    string       `json:"addr"`
		Stats   daemon.Stats `json:"stats"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &status))
	require.True(t, status.Running)
	require.NotEmpty(t, status.Addr)
	require.Equal(t, 2, status.Stats.MaxConcurrent)

	out, err = runDaemonCLI(t, dir, "stop")
	require.NoError(t, err, out)
	require.Contains(t, out, "stopped")
	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("daemon run command did not return after stop")
	}
	_, err = daemon.LoadState(dir)
	require.Error(t, err)
}

func TestJobCLIWorkflow(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "daemon")
	exec := daemon.ExecutorFunc(func(ctx context.Context, job daemon.Job, progress func(daemon.ProgressUpdate)) (daemon.Result, error) {
		if strings.Contains(job.Prompt, "fail") {
			return daemon.Result{ExitCode: 1}, context.DeadlineExceeded
		}
		progress(daemon.ProgressUpdate{Tokens: 5, CostUSD: 0.01, SessionID: "sess-cli", Result: "partial"})
		logPath := filepath.Join(dir, "logs", job.ID+".jsonl")
		_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
		_ = os.WriteFile(logPath, []byte(`{"type":"message_delta","delta":"hi"}`+"\n"), 0o600)
		return daemon.Result{ExitCode: 0, Response: "job done", SessionID: "sess-cli", Tokens: 12, CostUSD: 0.05}, nil
	})
	d, err := daemon.New(daemon.Config{
		Dir: dir, Addr: "127.0.0.1:0", MaxConcurrent: 2, PollInterval: 15 * time.Millisecond,
		Executor: exec, RetryDelay: func(int) time.Duration { return 0 },
	})
	require.NoError(t, err)
	require.NoError(t, d.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.Stop(ctx)
	})
	ws := t.TempDir()

	out, err := runJobCLI(t, "--daemon-dir", dir, "--json", "submit", "--cwd", ws,
		"--permissions", "readonly", "--wait", "add a health check")
	require.NoError(t, err, out)
	var submitted struct {
		Job daemon.Job `json:"job"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &submitted))
	require.Equal(t, daemon.StatusSucceeded, submitted.Job.Status)
	require.Equal(t, "job done", submitted.Job.Result)
	require.Equal(t, "sess-cli", submitted.Job.SessionID)
	id := submitted.Job.ID

	out, err = runJobCLI(t, "--daemon-dir", dir, "--json", "submit", "--cwd", ws,
		"--permissions", "readonly", "please fail")
	require.NoError(t, err, out)
	var failedJob struct {
		Job daemon.Job `json:"job"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &failedJob))
	_, err = runJobCLI(t, "--daemon-dir", dir, "wait", "--timeout", "5s", failedJob.Job.ID)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed")

	out, err = runJobCLI(t, "--daemon-dir", dir, "--json", "list")
	require.NoError(t, err, out)
	var listed struct {
		Jobs  []daemon.Job `json:"jobs"`
		Count int          `json:"count"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &listed))
	require.Equal(t, 2, listed.Count)
	require.Len(t, listed.Jobs, 2)

	out, err = runJobCLI(t, "--daemon-dir", dir, "show", id)
	require.NoError(t, err, out)
	require.Contains(t, out, "job "+id+" [succeeded]")
	require.Contains(t, out, "events:")
	require.Contains(t, out, "succeeded")

	out, err = runJobCLI(t, "--daemon-dir", dir, "logs", id)
	require.NoError(t, err, out)
	require.Contains(t, out, "message_delta")

	out, err = runJobCLI(t, "--daemon-dir", dir, "--json", "stats")
	require.NoError(t, err, out)
	var stats daemon.Stats
	require.NoError(t, json.Unmarshal([]byte(out), &stats))
	require.Equal(t, 2, stats.Total)
	require.Equal(t, 1, stats.Succeeded)
	require.Equal(t, 1, stats.Failed)

	out, err = runJobCLI(t, "--daemon-dir", dir, "delete", id)
	require.NoError(t, err, out)
	require.Contains(t, out, "Deleted job")

	_, err = runJobCLI(t, "--daemon-dir", dir, "show", "missing-job")
	require.Error(t, err)
}
