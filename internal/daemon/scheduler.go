package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SchedulerOptions configures a Scheduler.
type SchedulerOptions struct {
	Store         *Store
	Executor      Executor
	MaxConcurrent int
	LeaseDuration time.Duration
	PollInterval  time.Duration
	// RetryDelay computes the delay before an automatic retry after attempt n
	// (1-based). Nil uses 5s * 2^(n-1), capped at 5 minutes.
	RetryDelay func(attempt int) time.Duration
	WorkerID   string
	Logger     *slog.Logger
	Now        func() time.Time
	PID        int
	StartedAt  int64
}

type runningJob struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	reason string
	detail string
}

func (r *runningJob) setReason(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reason == "" {
		r.reason = reason
	}
}

func (r *runningJob) setReasonDetail(detail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.detail == "" {
		r.detail = detail
	}
}

func (r *runningJob) getReason() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reason
}

func (r *runningJob) getReasonDetail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.detail
}

// Scheduler claims queued jobs, runs them through the executor, enforces
// concurrency, per-workspace single-writer leases, timeouts and budgets, and
// records every outcome.
type Scheduler struct {
	store *Store
	exec  Executor
	opts  SchedulerOptions

	mu      sync.Mutex
	running map[string]*runningJob
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	trigger chan struct{}
	started bool
	stopped bool
	closing atomic.Bool
}

// NewScheduler builds a scheduler.
func NewScheduler(opts SchedulerOptions) (*Scheduler, error) {
	if opts.Store == nil {
		return nil, errors.New("scheduler requires a store")
	}
	if opts.Executor == nil {
		return nil, errors.New("scheduler requires an executor")
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = 2
	}
	if opts.MaxConcurrent > 64 {
		opts.MaxConcurrent = 64
	}
	if opts.LeaseDuration <= 0 {
		opts.LeaseDuration = 60 * time.Second
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 200 * time.Millisecond
	}
	if opts.RetryDelay == nil {
		opts.RetryDelay = func(attempt int) time.Duration {
			if attempt < 1 {
				attempt = 1
			}
			d := 5 * time.Second
			for i := 1; i < attempt; i++ {
				d *= 2
				if d >= 5*time.Minute {
					return 5 * time.Minute
				}
			}
			return d
		}
	}
	if opts.WorkerID == "" {
		opts.WorkerID = NewWorkerID()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.PID == 0 {
		opts.PID = os.Getpid()
	}
	if opts.StartedAt == 0 {
		opts.StartedAt = opts.Now().UnixMilli()
	}
	return &Scheduler{
		store:   opts.Store,
		exec:    opts.Executor,
		opts:    opts,
		running: map[string]*runningJob{},
		trigger: make(chan struct{}, 1),
	}, nil
}

// Start recovers interrupted jobs and begins dispatching.
func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("scheduler already started")
	}
	if s.stopped {
		return errors.New("scheduler is stopped")
	}
	now := s.opts.Now().UnixMilli()
	recovered, err := s.store.Recover(now, s.opts.RetryDelay(1))
	if err != nil {
		return fmt.Errorf("recover interrupted jobs: %w", err)
	}
	if recovered > 0 {
		s.opts.Logger.Info("Recovered interrupted daemon jobs", "count", recovered)
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.started = true
	s.wg.Add(1)
	go s.loop()
	s.signal()
	return nil
}

func (s *Scheduler) signal() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

func (s *Scheduler) loop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.opts.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		case <-s.trigger:
		}
		s.dispatch()
	}
}

func (s *Scheduler) dispatch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.ctx.Err() != nil {
		return
	}
	for len(s.running) < s.opts.MaxConcurrent {
		now := s.opts.Now().UnixMilli()
		job, err := s.store.ClaimNext(now, s.opts.WorkerID, s.opts.LeaseDuration.Milliseconds())
		if err != nil {
			s.opts.Logger.Error("Failed to claim daemon job", "error", err)
			return
		}
		if job == nil {
			return
		}
		jobCtx, cancel := context.WithCancel(s.ctx)
		if job.TimeoutSeconds > 0 {
			jobCtx, cancel = context.WithTimeout(s.ctx, time.Duration(job.TimeoutSeconds)*time.Second)
		}
		rj := &runningJob{cancel: cancel, done: make(chan struct{})}
		s.running[job.ID] = rj
		s.wg.Add(1)
		go s.runJob(jobCtx, cancel, *job, rj)
	}
}

func (s *Scheduler) runJob(ctx context.Context, cancel context.CancelFunc, job Job, rj *runningJob) {
	defer func() {
		cancel()
		close(rj.done)
		s.mu.Lock()
		delete(s.running, job.ID)
		s.mu.Unlock()
		s.wg.Done()
		s.signal()
	}()

	heartbeatDone := make(chan struct{})
	go func() {
		interval := s.opts.LeaseDuration / 3
		if interval < 250*time.Millisecond {
			interval = 250 * time.Millisecond
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				lease := s.opts.Now().Add(s.opts.LeaseDuration).UnixMilli()
				if err := s.store.Heartbeat(job.ID, s.opts.WorkerID, lease); err != nil {
					s.opts.Logger.Warn("Failed to extend daemon job lease", "job", job.ID, "error", err)
				}
			}
		}
	}()

	progress := func(u ProgressUpdate) {
		if u.PID == 0 && u.Tokens == 0 && u.CostUSD == 0 && u.SessionID == "" && u.Result == "" {
			return
		}
		if err := s.store.UpdateProgress(job.ID, u.Tokens, u.CostUSD, u.SessionID, u.PID); err != nil {
			s.opts.Logger.Warn("Failed to record daemon job progress", "job", job.ID, "error", err)
		}
		if msg := budgetExceeded(job, u.Tokens, u.CostUSD); msg != "" {
			rj.setReason("budget")
			rj.setReasonDetail(msg)
			cancel()
		}
	}

	result, runErr := s.exec.Run(ctx, job, progress)
	close(heartbeatDone)

	reason := rj.getReason()
	detail := rj.getReasonDetail()
	status := StatusSucceeded
	errMsg := ""
	exitCode := result.ExitCode
	budgetMsg := budgetExceeded(job, result.Tokens, result.CostUSD)
	switch {
	case reason == "budget":
		status = StatusFailed
		errMsg = firstNonEmpty(detail, budgetMsg, "budget exceeded")
	case reason != "":
		status = StatusCancelled
		errMsg = firstNonEmpty(detail, reason)
	case s.closing.Load():
		status = StatusInterrupted
		errMsg = "daemon stopped while job was running"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		status = StatusFailed
		errMsg = fmt.Sprintf("job timed out after %d seconds", job.TimeoutSeconds)
	case ctx.Err() != nil:
		status = StatusCancelled
		errMsg = "cancelled"
	case runErr != nil:
		status = StatusFailed
		errMsg = runErr.Error()
	case result.ExitCode != 0:
		status = StatusFailed
		errMsg = fmt.Sprintf("atlas run exited with code %d", result.ExitCode)
	case budgetMsg != "":
		status = StatusFailed
		errMsg = budgetMsg
	}
	if status == StatusCancelled || status == StatusInterrupted {
		exitCode = 0
	}
	result.ExitCode = exitCode
	updated, err := s.store.FinishJob(job.ID, result, status, errMsg, s.opts.RetryDelay(job.Attempts))
	if err != nil {
		s.opts.Logger.Error("Failed to finish daemon job", "job", job.ID, "error", err)
		return
	}
	level := slog.LevelInfo
	if status == StatusFailed {
		level = slog.LevelWarn
	}
	s.opts.Logger.Log(context.Background(), level, "Daemon job finished",
		"job", updated.ID, "status", updated.Status, "exit_code", exitCode, "tokens", updated.UsedTokens)
}

func budgetExceeded(job Job, tokens int64, cost float64) string {
	if job.TokenBudget > 0 && tokens > job.TokenBudget {
		return fmt.Sprintf("token budget exceeded: used %d tokens, budget %d", tokens, job.TokenBudget)
	}
	if job.CostBudgetUSD > 0 && cost > job.CostBudgetUSD {
		return fmt.Sprintf("cost budget exceeded: used $%.4f, budget $%.4f", cost, job.CostBudgetUSD)
	}
	return ""
}

// Submit validates and enqueues a job. When the idempotency key matches an
// existing job, that job is returned with created=false.
func (s *Scheduler) Submit(req SubmitRequest) (Job, bool, error) {
	if err := req.Validate(); err != nil {
		return Job{}, false, err
	}
	job := Job{
		Kind:           KindRun,
		Workspace:      req.Workspace,
		Prompt:         req.Prompt,
		Agent:          req.Agent,
		Model:          req.Model,
		Permissions:    req.Permissions,
		Priority:       req.Priority,
		MaxAttempts:    req.MaxAttempts,
		TimeoutSeconds: req.TimeoutSeconds,
		TokenBudget:    req.TokenBudget,
		CostBudgetUSD:  req.CostBudgetUSD,
		IdempotencyKey: req.IdempotencyKey,
		Metadata:       req.Metadata,
	}
	stored, created, err := s.store.InsertJob(job)
	if err != nil {
		return Job{}, false, err
	}
	if created {
		s.signal()
	}
	return stored, created, nil
}

// SubmitJob inserts a pre-built job (used by tests and internal callers).
func (s *Scheduler) SubmitJob(job Job) (Job, bool, error) {
	stored, created, err := s.store.InsertJob(job)
	if err != nil {
		return Job{}, false, err
	}
	if created {
		s.signal()
	}
	return stored, created, nil
}

// Cancel stops a queued, paused or running job and waits for a running job to
// reach a terminal state or ctx to end.
func (s *Scheduler) Cancel(ctx context.Context, id, reason string) (Job, error) {
	id = strings.TrimSpace(id)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "cancelled by user"
	}
	s.mu.Lock()
	if rj, ok := s.running[id]; ok {
		rj.setReason("cancel")
		rj.setReasonDetail(reason)
		rj.cancel()
		s.mu.Unlock()
		select {
		case <-rj.done:
		case <-ctx.Done():
		}
		job, err := s.store.GetJob(id)
		if err != nil {
			return Job{}, err
		}
		return *job, nil
	}
	job, err := s.store.GetJob(id)
	if err != nil {
		s.mu.Unlock()
		return Job{}, err
	}
	switch job.Status {
	case StatusCancelled:
		s.mu.Unlock()
		return *job, nil
	case StatusQueued, StatusPaused:
		updated, err := s.store.CancelQueued(id, reason)
		s.mu.Unlock()
		if err != nil {
			return Job{}, err
		}
		return *updated, nil
	}
	s.mu.Unlock()
	return Job{}, fmt.Errorf("job %s is %s and cannot be cancelled", id, job.Status)
}

// Pause moves a queued job to paused.
func (s *Scheduler) Pause(id string) (*Job, error) {
	job, err := s.store.PauseJob(strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	return job, nil
}

// Resume moves a paused job back to the queue.
func (s *Scheduler) Resume(id string) (*Job, error) {
	job, err := s.store.ResumeJob(strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	s.signal()
	return job, nil
}

// Retry resets a terminal job for another run.
func (s *Scheduler) Retry(id string) (*Job, error) {
	job, err := s.store.RetryJob(strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	s.signal()
	return job, nil
}

// Logs returns up to maxBytes from the tail of a job's output log.
func (s *Scheduler) Logs(id string, maxBytes int) (string, error) {
	if _, err := s.store.GetJob(id); err != nil {
		return "", err
	}
	if maxBytes <= 0 {
		maxBytes = 64 << 10
	}
	if maxBytes > 4<<20 {
		maxBytes = 4 << 20
	}
	file, err := os.Open(s.store.LogFile(id))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()
	offset := int64(0)
	if size > int64(maxBytes) {
		offset = size - int64(maxBytes)
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// Stats returns queue state enriched with scheduler concurrency.
func (s *Scheduler) Stats() (Stats, error) {
	stats, err := s.store.Stats()
	if err != nil {
		return stats, err
	}
	s.mu.Lock()
	stats.ActiveWorkers = len(s.running)
	stats.MaxConcurrent = s.opts.MaxConcurrent
	stats.MaxWorkspaceSlots = 1
	stats.PID = s.opts.PID
	stats.StartedAt = s.opts.StartedAt
	s.mu.Unlock()
	return stats, nil
}

// Active reports how many jobs this scheduler is currently running.
func (s *Scheduler) Active() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.running)
}

// Stop cancels the scheduler and running jobs and waits for them to finish
// (marked interrupted and requeued when attempts remain). If ctx ends first,
// Stop returns ctx.Err() while the jobs continue to wind down in the background.
func (s *Scheduler) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.started {
		s.stopped = true
		s.mu.Unlock()
		return nil
	}
	s.closing.Store(true)
	cancel := s.cancel
	s.mu.Unlock()
	cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
