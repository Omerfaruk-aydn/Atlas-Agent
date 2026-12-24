package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newTestScheduler(t *testing.T, exec Executor, tweak func(*SchedulerOptions)) (*Scheduler, *Store) {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	opts := SchedulerOptions{
		Store: store, Executor: exec, MaxConcurrent: 2, PollInterval: 15 * time.Millisecond,
		RetryDelay: func(int) time.Duration { return 0 },
	}
	if tweak != nil {
		tweak(&opts)
	}
	sched, err := NewScheduler(opts)
	require.NoError(t, err)
	require.NoError(t, sched.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sched.Stop(ctx)
	})
	return sched, store
}

func testWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	return dir
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition not met before timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSchedulerPriorityWorkspaceSerializationAndConcurrency(t *testing.T) {
	t.Parallel()
	var (
		mu             sync.Mutex
		startedOrder   []string
		activeByWS     = map[string]int{}
		maxByWS        = map[string]int{}
		activeTotal    atomic.Int32
		maxTotal       atomic.Int32
		workspaceLabel = map[string]string{}
	)
	exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
		mu.Lock()
		label := job.Metadata["label"]
		workspaceLabel[job.ID] = label
		startedOrder = append(startedOrder, label)
		activeByWS[job.Workspace]++
		if activeByWS[job.Workspace] > maxByWS[job.Workspace] {
			maxByWS[job.Workspace] = activeByWS[job.Workspace]
		}
		mu.Unlock()
		cur := activeTotal.Add(1)
		for {
			prev := maxTotal.Load()
			if cur <= prev || maxTotal.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		activeTotal.Add(-1)
		mu.Lock()
		activeByWS[job.Workspace]--
		mu.Unlock()
		return Result{ExitCode: 0, Response: "done " + label, SessionID: "sess-" + job.ID, Tokens: 10, CostUSD: 0.01}, nil
	})
	sched, store := newTestScheduler(t, exec, func(o *SchedulerOptions) { o.MaxConcurrent = 2 })
	wsA, wsB := testWorkspace(t), testWorkspace(t)
	var ids []string
	submit := func(ws, label string, priority int) {
		job, created, err := sched.Submit(SubmitRequest{
			Workspace: ws, Prompt: "do " + label, Permissions: PermissionsReadOnly,
			Priority: priority, Metadata: map[string]string{"label": label},
		})
		require.NoError(t, err)
		require.True(t, created)
		ids = append(ids, job.ID)
	}
	// Pause scheduling long enough to queue three jobs on wsA and one on wsB.
	sched.mu.Lock()
	submit(wsA, "low-1", 0)
	submit(wsA, "high", 10)
	submit(wsA, "low-2", 0)
	submit(wsB, "b-1", 0)
	sched.mu.Unlock()
	sched.signal()

	for _, id := range ids {
		job, err := DrainWait(context.Background(), store, id, 5*time.Second)
		require.NoError(t, err)
		require.Equal(t, StatusSucceeded, job.Status)
		require.Equal(t, "done "+workspaceLabel[id], job.Result)
		require.Equal(t, int64(10), job.UsedTokens)
		require.InDelta(t, 0.01, job.UsedCostUSD, 0.0001)
		require.NotEmpty(t, job.SessionID)
		require.NotNil(t, job.ExitCode)
		require.Equal(t, 0, *job.ExitCode)
	}
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, maxByWS[wsA], "a workspace must never run two jobs at once")
	require.Equal(t, 1, maxByWS[wsB])
	require.LessOrEqual(t, int(maxTotal.Load()), 2)
	require.GreaterOrEqual(t, int(maxTotal.Load()), 2, "independent workspaces should run in parallel up to MaxConcurrent")
	// wsA jobs run by priority; both low jobs finish after high.
	pos := map[string]int{}
	for i, label := range startedOrder {
		pos[label] = i
	}
	require.Less(t, pos["high"], pos["low-1"])
	require.Less(t, pos["high"], pos["low-2"])
}

func TestSchedulerIdempotency(t *testing.T) {
	t.Parallel()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	require.NoError(t, err)
	defer store.Close()
	ws := testWorkspace(t)
	job := Job{Workspace: ws, Prompt: "once", Permissions: PermissionsReadOnly, IdempotencyKey: "key-1"}
	first, created, err := store.InsertJob(job)
	require.NoError(t, err)
	require.True(t, created)
	second, created, err := store.InsertJob(job)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, first.ID, second.ID)
	jobs, err := store.ListJobs(ListFilter{Workspace: ws})
	require.NoError(t, err)
	require.Len(t, jobs, 1)
}

func TestSchedulerPauseResumeCancelQueued(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
		return Result{ExitCode: 0, Response: "ok"}, nil
	})
	sched, store := newTestScheduler(t, exec, func(o *SchedulerOptions) { o.MaxConcurrent = 1 })
	ws := testWorkspace(t)
	blocker, _, err := sched.Submit(SubmitRequest{Workspace: ws, Prompt: "block", Permissions: PermissionsReadOnly})
	require.NoError(t, err)
	waitFor(t, 2*time.Second, func() bool {
		job, _ := store.GetJob(blocker.ID)
		return job != nil && job.Status == StatusRunning
	})
	queued, _, err := sched.Submit(SubmitRequest{Workspace: ws, Prompt: "queued", Permissions: PermissionsReadOnly})
	require.NoError(t, err)
	paused, err := sched.Pause(queued.ID)
	require.NoError(t, err)
	require.Equal(t, StatusPaused, paused.Status)
	resumed, err := sched.Resume(queued.ID)
	require.NoError(t, err)
	require.Equal(t, StatusQueued, resumed.Status)
	cancelled, err := sched.Cancel(context.Background(), queued.ID, "no longer needed")
	require.NoError(t, err)
	require.Equal(t, StatusCancelled, cancelled.Status)
	require.Contains(t, cancelled.Error, "no longer needed")
	close(release)
	finished, err := DrainWait(context.Background(), store, blocker.ID, 3*time.Second)
	require.NoError(t, err)
	require.Equal(t, StatusSucceeded, finished.Status)
}

func TestSchedulerCancelRunning(t *testing.T) {
	t.Parallel()
	exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
		<-ctx.Done()
		return Result{ExitCode: -1}, ctx.Err()
	})
	sched, store := newTestScheduler(t, exec, nil)
	ws := testWorkspace(t)
	job, _, err := sched.Submit(SubmitRequest{Workspace: ws, Prompt: "wait", Permissions: PermissionsReadOnly})
	require.NoError(t, err)
	waitFor(t, 2*time.Second, func() bool {
		cur, _ := store.GetJob(job.ID)
		return cur != nil && cur.Status == StatusRunning
	})
	cancelled, err := sched.Cancel(context.Background(), job.ID, "stop now")
	require.NoError(t, err)
	require.Equal(t, StatusCancelled, cancelled.Status)
	require.Contains(t, cancelled.Error, "stop now")
	require.Nil(t, cancelled.ExitCode)
	events, err := store.Events(job.ID, 20)
	require.NoError(t, err)
	kinds := map[string]bool{}
	for _, ev := range events {
		kinds[ev.Kind] = true
	}
	require.True(t, kinds["submitted"])
	require.True(t, kinds["started"])
	require.True(t, kinds["cancelled"])
}

func TestSchedulerTimeoutBudgetAndAutomaticRetry(t *testing.T) {
	t.Parallel()
	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
			<-ctx.Done()
			return Result{ExitCode: -1}, ctx.Err()
		})
		sched, store := newTestScheduler(t, exec, nil)
		job, _, err := sched.Submit(SubmitRequest{Workspace: testWorkspace(t), Prompt: "slow", Permissions: PermissionsReadOnly, TimeoutSeconds: 1})
		require.NoError(t, err)
		finished, err := DrainWait(context.Background(), store, job.ID, 4*time.Second)
		require.NoError(t, err)
		require.Equal(t, StatusFailed, finished.Status)
		require.Contains(t, finished.Error, "timed out")
	})
	t.Run("token budget and cost budget", func(t *testing.T) {
		t.Parallel()
		exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
			return Result{ExitCode: 0, Response: "done", Tokens: 100, CostUSD: 2.5}, nil
		})
		sched, store := newTestScheduler(t, exec, nil)
		tokenJob, _, err := sched.Submit(SubmitRequest{Workspace: testWorkspace(t), Prompt: "tokens", Permissions: PermissionsReadOnly, TokenBudget: 50})
		require.NoError(t, err)
		finished, err := DrainWait(context.Background(), store, tokenJob.ID, 3*time.Second)
		require.NoError(t, err)
		require.Equal(t, StatusFailed, finished.Status)
		require.Contains(t, finished.Error, "token budget exceeded")
		costJob, _, err := sched.Submit(SubmitRequest{Workspace: testWorkspace(t), Prompt: "cost", Permissions: PermissionsReadOnly, CostBudgetUSD: 1.0})
		require.NoError(t, err)
		finished, err = DrainWait(context.Background(), store, costJob.ID, 3*time.Second)
		require.NoError(t, err)
		require.Equal(t, StatusFailed, finished.Status)
		require.Contains(t, finished.Error, "cost budget exceeded")
	})
	t.Run("automatic retry then success", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
			if attempts.Add(1) == 1 {
				return Result{ExitCode: 1}, errors.New("transient boom")
			}
			return Result{ExitCode: 0, Response: "recovered"}, nil
		})
		sched, store := newTestScheduler(t, exec, nil)
		job, _, err := sched.Submit(SubmitRequest{Workspace: testWorkspace(t), Prompt: "retry", Permissions: PermissionsReadOnly, MaxAttempts: 3})
		require.NoError(t, err)
		finished, err := DrainWait(context.Background(), store, job.ID, 4*time.Second)
		require.NoError(t, err)
		require.Equal(t, StatusSucceeded, finished.Status)
		require.Equal(t, 2, finished.Attempts)
		require.Equal(t, "recovered", finished.Result)
		events, err := store.Events(job.ID, 20)
		require.NoError(t, err)
		retrying := false
		for _, ev := range events {
			if ev.Kind == "retrying" {
				retrying = true
			}
		}
		require.True(t, retrying)
	})
	t.Run("exhausted attempts fail", func(t *testing.T) {
		t.Parallel()
		exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
			return Result{ExitCode: 2}, errors.New("unverified")
		})
		sched, store := newTestScheduler(t, exec, nil)
		job, _, err := sched.Submit(SubmitRequest{Workspace: testWorkspace(t), Prompt: "fail", Permissions: PermissionsReadOnly, MaxAttempts: 2})
		require.NoError(t, err)
		finished, err := DrainWait(context.Background(), store, job.ID, 4*time.Second)
		require.NoError(t, err)
		require.Equal(t, StatusFailed, finished.Status)
		require.Equal(t, 2, finished.Attempts)
		require.Contains(t, finished.Error, "unverified")
	})
}

func TestSchedulerRetryTerminalJobAndDelete(t *testing.T) {
	t.Parallel()
	var fail atomic.Bool
	fail.Store(true)
	exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
		if fail.Load() {
			return Result{ExitCode: 1}, errors.New("failed once")
		}
		return Result{ExitCode: 0, Response: "ok"}, nil
	})
	sched, store := newTestScheduler(t, exec, nil)
	job, _, err := sched.Submit(SubmitRequest{Workspace: testWorkspace(t), Prompt: "run", Permissions: PermissionsReadOnly})
	require.NoError(t, err)
	finished, err := DrainWait(context.Background(), store, job.ID, 4*time.Second)
	require.NoError(t, err)
	require.Equal(t, StatusFailed, finished.Status)
	fail.Store(false)
	retried, err := sched.Retry(job.ID)
	require.NoError(t, err)
	require.Equal(t, StatusQueued, retried.Status)
	require.Equal(t, 0, retried.Attempts)
	finished, err = DrainWait(context.Background(), store, job.ID, 4*time.Second)
	require.NoError(t, err)
	require.Equal(t, StatusSucceeded, finished.Status)
	require.NoError(t, store.DeleteJob(job.ID))
	_, err = store.GetJob(job.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestStoreRecoverAndTransitions(t *testing.T) {
	t.Parallel()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	require.NoError(t, err)
	defer store.Close()
	ws := testWorkspace(t)
	now := time.Now().UnixMilli()
	claimAt := now + 60_000
	one, _, err := store.InsertJob(Job{Workspace: ws, Prompt: "one", Permissions: PermissionsReadOnly, MaxAttempts: 3, CreatedAt: now, QueuedAt: now})
	require.NoError(t, err)
	claimed, err := store.ClaimNext(claimAt, "w1", 1000)
	require.NoError(t, err)
	require.Equal(t, one.ID, claimed.ID)
	require.Equal(t, StatusRunning, claimed.Status)
	require.Equal(t, 1, claimed.Attempts)
	// A second job in the same workspace stays queued while one is running.
	two, _, err := store.InsertJob(Job{Workspace: ws, Prompt: "two", Permissions: PermissionsReadOnly, MaxAttempts: 1})
	require.NoError(t, err)
	blocked, err := store.ClaimNext(claimAt, "w1", 1000)
	require.NoError(t, err)
	require.Nil(t, blocked)
	// Finish failed with retryDelay 0 -> requeued automatically.
	finished, err := store.FinishJob(one.ID, Result{ExitCode: 1, Tokens: 4}, StatusFailed, "boom", 0)
	require.NoError(t, err)
	require.Equal(t, StatusQueued, finished.Status)
	require.Equal(t, 1, finished.Attempts)
	require.Equal(t, int64(4), finished.UsedTokens)
	// The older queued job runs next; finish it so only one is left.
	claimed, err = store.ClaimNext(claimAt, "w1", 1000)
	require.NoError(t, err)
	require.Equal(t, two.ID, claimed.ID)
	_, err = store.FinishJob(two.ID, Result{ExitCode: 0}, StatusSucceeded, "", 0)
	require.NoError(t, err)
	// Claim one and simulate a daemon crash; Recover requeues because attempts < max.
	claimed, err = store.ClaimNext(claimAt, "w1", 1000)
	require.NoError(t, err)
	require.Equal(t, one.ID, claimed.ID)
	require.Equal(t, 2, claimed.Attempts)
	recovered, err := store.Recover(claimAt, 0)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
	after, err := store.GetJob(one.ID)
	require.NoError(t, err)
	require.Equal(t, StatusQueued, after.Status)
	require.Contains(t, after.Error, "daemon stopped")
	// Exhausted attempts are interrupted.
	claimed, err = store.ClaimNext(claimAt, "w1", 1000)
	require.NoError(t, err)
	require.Equal(t, one.ID, claimed.ID)
	require.Equal(t, 3, claimed.Attempts)
	recovered, err = store.Recover(claimAt, 0)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
	after, err = store.GetJob(one.ID)
	require.NoError(t, err)
	require.Equal(t, StatusInterrupted, after.Status)
	require.Nil(t, after.ExitCode)
	stats, err := store.Stats()
	require.NoError(t, err)
	require.Equal(t, 2, stats.Total)
	require.Equal(t, 1, stats.Interrupted)
	require.Equal(t, 1, stats.Succeeded)
}

func TestDaemonHTTPAPIAndClient(t *testing.T) {
	t.Parallel()
	exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
		return Result{ExitCode: 0, Response: "api ok", SessionID: "sess-api", Tokens: 42, CostUSD: 0.05}, nil
	})
	dir := filepath.Join(t.TempDir(), "daemon")
	d, err := New(Config{Dir: dir, Addr: "127.0.0.1:0", MaxConcurrent: 2, PollInterval: 15 * time.Millisecond, Executor: exec, RetryDelay: func(int) time.Duration { return 0 }})
	require.NoError(t, err)
	require.NoError(t, d.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.Stop(ctx)
	})

	state, err := LoadState(dir)
	require.NoError(t, err)
	require.NotEmpty(t, state.Addr)
	require.NotEmpty(t, state.Token)
	require.Equal(t, os.Getpid(), state.PID)

	client := NewClient(state.Addr, state.Token)
	require.NoError(t, client.Health(t.Context()))
	ws := testWorkspace(t)
	job, created, err := client.Submit(t.Context(), SubmitRequest{
		Workspace: ws, Prompt: "say hi", Permissions: PermissionsReadOnly, IdempotencyKey: "api-key",
	})
	require.NoError(t, err)
	require.True(t, created)
	again, created, err := client.Submit(t.Context(), SubmitRequest{
		Workspace: ws, Prompt: "say hi", Permissions: PermissionsReadOnly, IdempotencyKey: "api-key",
	})
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, job.ID, again.ID)

	finished, err := DrainWait(t.Context(), d.Store(), job.ID, 4*time.Second)
	require.NoError(t, err)
	require.Equal(t, StatusSucceeded, finished.Status)
	require.Equal(t, "api ok", finished.Result)

	got, err := client.GetJob(t.Context(), job.ID)
	require.NoError(t, err)
	require.Equal(t, StatusSucceeded, got.Status)
	jobs, err := client.ListJobs(t.Context(), ListFilter{Status: StatusSucceeded})
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	events, err := client.Events(t.Context(), job.ID, 20)
	require.NoError(t, err)
	require.NotEmpty(t, events)
	stats, err := client.Stats(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, stats.Total)
	require.Equal(t, int64(42), stats.UsedTokens)
	require.Equal(t, 2, stats.MaxConcurrent)
	logs, err := client.Logs(t.Context(), job.ID, 4096)
	require.NoError(t, err)
	require.Equal(t, "", logs) // fake executor writes no log

	// Unauthorized token fails.
	bad := NewClient(state.Addr, "wrong-token")
	err = bad.Health(t.Context())
	require.NoError(t, err, "health is unauthenticated")
	_, err = bad.Stats(t.Context())
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, 401, apiErr.Status)

	// Unknown job is 404.
	_, err = client.GetJob(t.Context(), "missing")
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, 404, apiErr.Status)

	// Invalid submit is a 400.
	_, _, err = client.Submit(t.Context(), SubmitRequest{Workspace: ws, Prompt: "x", Permissions: "nope"})
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, 400, apiErr.Status)

	// Terminal job can be deleted; running/queued cannot.
	require.NoError(t, client.Delete(t.Context(), job.ID))

	// A second daemon against the same directory is refused.
	second, err := New(Config{Dir: dir, Addr: "127.0.0.1:0", Executor: exec})
	require.NoError(t, err)
	err = second.Start(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "already running")
	_ = second.Stop(context.Background())

	// Stop removes the state file and stops the server.
	require.NoError(t, d.Stop(t.Context()))
	require.Error(t, client.Health(t.Context()))
	_, err = LoadState(dir)
	require.Error(t, err)
}

func TestDaemonStopEndpointAndStateCleanup(t *testing.T) {
	t.Parallel()
	exec := ExecutorFunc(func(ctx context.Context, job Job, _ func(ProgressUpdate)) (Result, error) {
		return Result{ExitCode: 0, Response: "ok"}, nil
	})
	dir := filepath.Join(t.TempDir(), "daemon")
	d, err := New(Config{Dir: dir, Addr: "127.0.0.1:0", Executor: exec, ShutdownGrace: 2 * time.Second})
	require.NoError(t, err)
	require.NoError(t, d.Start(context.Background()))
	state, err := LoadState(dir)
	require.NoError(t, err)
	client := NewClient(state.Addr, state.Token)
	require.NoError(t, client.Stop(t.Context()))
	waitFor(t, 3*time.Second, func() bool {
		_, err := os.Stat(statePath(dir))
		return os.IsNotExist(err)
	})
}

func TestConfigValidation(t *testing.T) {
	t.Parallel()
	ws := testWorkspace(t)
	cases := []struct {
		name string
		req  SubmitRequest
		want string
	}{
		{"missing workspace", SubmitRequest{Prompt: "x"}, "workspace is required"},
		{"missing prompt", SubmitRequest{Workspace: ws}, "prompt is required"},
		{"bad permissions", SubmitRequest{Workspace: ws, Prompt: "x", Permissions: "root"}, "unknown permissions"},
		{"bad priority", SubmitRequest{Workspace: ws, Prompt: "x", Priority: 500}, "priority"},
		{"bad attempts", SubmitRequest{Workspace: ws, Prompt: "x", MaxAttempts: 99}, "max_attempts"},
		{"negative budget", SubmitRequest{Workspace: ws, Prompt: "x", TokenBudget: -1}, "token_budget"},
		{"bad timeout", SubmitRequest{Workspace: ws, Prompt: "x", TimeoutSeconds: 1 << 30}, "timeout_seconds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.want)
		})
	}
	ok := SubmitRequest{Workspace: ws, Prompt: "x"}
	require.NoError(t, ok.Validate())
	require.Equal(t, PermissionsConfigured, ok.Permissions)
	require.Equal(t, 1, ok.MaxAttempts)
}

func TestStreamParser(t *testing.T) {
	t.Parallel()
	parser := newStreamParser()
	stream := strings.Join([]string{
		`{"type":"message_delta","delta":"hel"}`,
		`{"type":"message_delta","delta":"lo"}`,
		`{"session_id":"s1","response":"hello world","prompt_tokens":10,"completion_tokens":5,"cost":0.02}`,
	}, "\n") + "\n"
	_, err := parser.Write([]byte(stream[:40]))
	require.NoError(t, err)
	_, err = parser.Write([]byte(stream[40:]))
	require.NoError(t, err)
	res := parser.Result()
	require.Equal(t, "hello world", res.Response)
	require.Equal(t, "s1", res.SessionID)
	require.Equal(t, int64(15), res.Tokens)
	require.InDelta(t, 0.02, res.CostUSD, 0.0001)

	// Delta-only stream falls back to accumulated text.
	onlyDeltas := newStreamParser()
	_, err = onlyDeltas.Write([]byte("{\"type\":\"message_delta\",\"delta\":\"partial\"}\n"))
	require.NoError(t, err)
	require.Equal(t, "partial", onlyDeltas.Result().Response)
}

func TestDaemonHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_ATLAS_DAEMON_HELPER") != "1" {
		return
	}
	mode := os.Getenv("ATLAS_DAEMON_HELPER_MODE")
	switch mode {
	case "sleep":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "helper exploded")
		os.Exit(3)
	}
	fmt.Println(`{"type":"message_delta","delta":"hel"}`)
	fmt.Println(`{"type":"message_delta","delta":"lo"}`)
	fmt.Println(`{"session_id":"sess-helper","response":"hello from helper","prompt_tokens":10,"completion_tokens":5,"cost":0.02}`)
	os.Exit(0)
}

func TestCommandExecutorCapturesStreamAndLogs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	helper := func(mode string) *CommandExecutor {
		return &CommandExecutor{
			LogDir: dir,
			Env:    append(os.Environ(), "GO_WANT_ATLAS_DAEMON_HELPER=1", "ATLAS_DAEMON_HELPER_MODE="+mode),
			BuildArgv: func(binary string, _ Job) []string {
				return []string{binary, "-test.run=^TestDaemonHelperProcess$"}
			},
		}
	}
	job := Job{ID: "job-helper", Workspace: dir, Prompt: "hi", Permissions: PermissionsReadOnly}
	var last ProgressUpdate
	res, err := helper("ok").Run(t.Context(), job, func(u ProgressUpdate) { last = u })
	require.NoError(t, err)
	require.Equal(t, 0, res.ExitCode)
	require.Equal(t, "hello from helper", res.Response)
	require.Equal(t, "sess-helper", res.SessionID)
	require.Equal(t, int64(15), res.Tokens)
	require.InDelta(t, 0.02, res.CostUSD, 0.0001)
	require.Equal(t, int64(15), last.Tokens)
	logData, err := os.ReadFile(filepath.Join(dir, "job-helper.jsonl"))
	require.NoError(t, err)
	require.Contains(t, string(logData), "message_delta")
	require.Contains(t, string(logData), "sess-helper")

	failing := Job{ID: "job-fail", Workspace: dir, Prompt: "hi", Permissions: PermissionsReadOnly}
	res, err = helper("fail").Run(t.Context(), failing, nil)
	require.Error(t, err)
	require.Equal(t, 3, res.ExitCode)
	require.Contains(t, err.Error(), "exited with code 3")
	require.Contains(t, err.Error(), "helper exploded")

	slowCtx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	slow := Job{ID: "job-slow", Workspace: dir, Prompt: "hi", Permissions: PermissionsReadOnly}
	_, err = helper("sleep").Run(slowCtx, slow, nil)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
