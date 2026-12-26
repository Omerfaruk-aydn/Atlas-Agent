package secops

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	activeRunsMu sync.Mutex
	activeRuns   = map[string]context.CancelFunc{}
)

func activeRunKey(root, id string) string { return root + "\x00" + id }

// Service coordinates adapters, scope validation, execution and storage for
// one workspace.
type Service struct {
	root     string
	store    *Store
	runner   *Runner
	adapters map[string]Adapter
	order    []string
}

// NewService builds the workspace security service.
func NewService(root string) *Service {
	adapters, order := builtinAdapters(root)
	return &Service{
		root:     root,
		store:    NewStore(root),
		runner:   defaultRunner(),
		adapters: adapters,
		order:    order,
	}
}

// Store returns the backing store.
func (s *Service) Store() *Store { return s.store }

// Root returns the workspace directory.
func (s *Service) Root() string { return s.root }

// Tools lists the built-in adapters with live binary discovery.
func (s *Service) Tools() []ToolInfo {
	out := make([]ToolInfo, 0, len(s.order))
	for _, id := range s.order {
		info := s.adapters[id].Info()
		if _, native := s.adapters[id].(NativeAdapter); native {
			info.Native = true
			info.Installed = true
			info.Path = "built-in"
		} else if path, err := s.runner.LookPath(info.Binary); err == nil {
			info.Installed = true
			info.Path = path
		}
		out = append(out, info)
	}
	return out
}

type preparedRun struct {
	adapter Adapter
	native  NativeAdapter
	info    ToolInfo
	request Request
	scope   Scope
	timeout time.Duration
	binary  string
}

func (s *Service) prepare(req Request) (preparedRun, error) {
	if s.store.KillSwitchActive() {
		_ = s.store.AppendAudit(AuditEvent{Event: "kill_switch_blocked", Target: req.Target, Adapter: req.Adapter, Detail: "run refused"})
		return preparedRun{}, ErrKillSwitchActive
	}
	adapterID := strings.ToLower(strings.TrimSpace(req.Adapter))
	adapter, ok := s.adapters[adapterID]
	if !ok {
		return preparedRun{}, fmt.Errorf("%w: unknown adapter %q (available: %s)", ErrInvalidRun, req.Adapter, strings.Join(s.order, ", "))
	}
	info := adapter.Info()
	req.Adapter = adapterID
	req = normalizeRequestHeaders(req)
	req.Target = strings.TrimSpace(req.Target)
	if req.Target == "" {
		return preparedRun{}, fmt.Errorf("%w: target is required", ErrInvalidRun)
	}
	if len(req.Headers) > 0 || req.Cookies != "" {
		capable, ok := adapter.(headerCapableAdapter)
		if !ok || !capable.SupportsRequestHeaders() {
			return preparedRun{}, fmt.Errorf("%w: custom headers and cookies are supported by the native web, templates, crawl and browser adapters only", ErrInvalidRun)
		}
		if err := validateRequestHeaders(req); err != nil {
			return preparedRun{}, err
		}
	}
	if err := validateAdapterOptions(s.root, adapterID, &req); err != nil {
		return preparedRun{}, err
	}
	if _, err := ParseTarget(req.Target); err != nil {
		return preparedRun{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	scope, err := s.store.LoadScope()
	if err != nil {
		return preparedRun{}, err
	}
	if err := scope.Check(req.Target); err != nil {
		return preparedRun{}, err
	}
	if info.Active && !req.Active {
		return preparedRun{}, fmt.Errorf("%w: %s performs active requests; set active=true after reviewing authorization", ErrInvalidRun, info.Name)
	}
	if err := scope.CanRun(req.Active); err != nil {
		return preparedRun{}, err
	}
	if req.Active && !scope.AllowActive {
		return preparedRun{}, fmt.Errorf("%w: enable allow_active in the workspace security scope", ErrInvalidRun)
	}
	if req.RateLimit < 0 || req.RateLimit > 1000 {
		return preparedRun{}, fmt.Errorf("%w: rate_limit must be between 0 and 1000", ErrInvalidRun)
	}
	if req.RateLimit == 0 {
		req.RateLimit = scope.RateLimit
	}
	if len(req.Note) > 2000 {
		return preparedRun{}, fmt.Errorf("%w: note is too long", ErrInvalidRun)
	}
	timeoutSeconds := req.MaxDurationSeconds
	if timeoutSeconds == 0 {
		timeoutSeconds = scope.TimeoutSeconds
	}
	if timeoutSeconds == 0 {
		timeoutSeconds = DefaultTimeoutSeconds
	}
	if timeoutSeconds < 5 || timeoutSeconds > MaxTimeoutSeconds {
		return preparedRun{}, fmt.Errorf("%w: max_duration_seconds must be between 5 and %d", ErrInvalidRun, MaxTimeoutSeconds)
	}
	req.MaxDurationSeconds = timeoutSeconds
	severities, err := ValidateSeverities(req.Severity)
	if err != nil {
		return preparedRun{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	cleanedSeverities := make([]string, 0, len(severities))
	for _, sev := range severities {
		cleanedSeverities = append(cleanedSeverities, string(sev))
	}
	req.Severity = cleanedSeverities
	tags, err := ValidateTags(req.Tags)
	if err != nil {
		return preparedRun{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	req.Tags = tags
	if len(req.Templates) > 16 {
		return preparedRun{}, fmt.Errorf("%w: at most 16 template paths are allowed", ErrInvalidRun)
	}
	for _, template := range req.Templates {
		if len(template) > 512 || strings.ContainsAny(template, "\x00\r\n") {
			return preparedRun{}, fmt.Errorf("%w: invalid template path", ErrInvalidRun)
		}
	}
	if err := ValidatePorts(req.Ports); err != nil {
		return preparedRun{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	native, isNative := adapter.(NativeAdapter)
	binary := ""
	if isNative {
		info.Native = true
	} else {
		var lookErr error
		binary, lookErr = s.runner.LookPath(info.Binary)
		if lookErr != nil {
			return preparedRun{}, fmt.Errorf("%w: %s (%s). %s", ErrToolMissing, info.Name, info.Binary, info.InstallHint)
		}
	}
	return preparedRun{
		adapter: adapter,
		native:  native,
		info:    info,
		request: req,
		scope:   scope,
		timeout: time.Duration(timeoutSeconds) * time.Second,
		binary:  binary,
	}, nil
}

func newRunID(now time.Time) string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("run-%s-%06d", now.Format("20060102-150405"), now.Nanosecond()%1_000_000)
	}
	return fmt.Sprintf("run-%s-%s", now.Format("20060102-150405"), hex.EncodeToString(buf[:]))
}

// Run validates and executes one adapter synchronously. The run record is
// written before execution and updated on completion or failure.
func (s *Service) Run(ctx context.Context, req Request) (Run, error) {
	prepared, err := s.prepare(req)
	if err != nil {
		return Run{}, err
	}
	now := s.runner.Now().UTC()
	id := newRunID(now)
	run := Run{
		ID:        id,
		Adapter:   prepared.request.Adapter,
		Target:    prepared.request.Target,
		Active:    prepared.request.Active,
		Status:    RunQueued,
		StartedAt: now,
		Findings:  []Finding{},
		Options:   sanitizeRequest(prepared.request),
	}
	if err := s.store.SaveRun(run); err != nil {
		return Run{}, err
	}
	return s.execute(ctx, prepared, id)
}

// Start validates a request and executes it asynchronously. The returned
// run is already persisted as queued; callers poll or reload it by ID.
func (s *Service) Start(req Request) (Run, error) {
	prepared, err := s.prepare(req)
	if err != nil {
		return Run{}, err
	}
	now := s.runner.Now().UTC()
	run := Run{
		ID:        newRunID(now),
		Adapter:   prepared.request.Adapter,
		Target:    prepared.request.Target,
		Active:    prepared.request.Active,
		Status:    RunQueued,
		StartedAt: now,
		Findings:  []Finding{},
		Options:   sanitizeRequest(prepared.request),
	}
	if err := s.store.SaveRun(run); err != nil {
		return Run{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), prepared.timeout)
	key := activeRunKey(s.root, run.ID)
	activeRunsMu.Lock()
	activeRuns[key] = cancel
	activeRunsMu.Unlock()
	go func() {
		defer func() {
			cancel()
			activeRunsMu.Lock()
			delete(activeRuns, key)
			activeRunsMu.Unlock()
		}()
		_, _ = s.execute(ctx, prepared, run.ID)
	}()
	return run, nil
}

// Cancel stops an asynchronous run belonging to this workspace if it is
// still executing in this process. The run record is moved to failed with a
// "run canceled" error by the runner.
func (s *Service) Cancel(id string) error {
	key := activeRunKey(s.root, id)
	activeRunsMu.Lock()
	cancel, ok := activeRuns[key]
	activeRunsMu.Unlock()
	if !ok {
		return fmt.Errorf("security run %q is not running in this process", id)
	}
	cancel()
	return nil
}

func (s *Service) execute(ctx context.Context, prepared preparedRun, runID string) (Run, error) {
	start := s.runner.Now().UTC()
	workDir, err := os.MkdirTemp(s.store.Dir(), "work-*")
	if err == nil {
		defer os.RemoveAll(workDir)
	} else {
		// Fall back to a directory under the workspace if the state dir
		// cannot be created yet.
		workDir, err = os.MkdirTemp("", "atlas-secops-*")
		if err != nil {
			return s.failRun(ctx, runID, start, fmt.Errorf("creating run work directory: %w", err))
		}
		defer os.RemoveAll(workDir)
	}
	req := prepared.request
	execCtx, cancel := context.WithTimeout(ctx, prepared.timeout)
	defer cancel()
	var (
		res     ExecResult
		parsed  Result
		command []string
		execErr error
	)
	if prepared.native != nil {
		command = []string{"atlas-native", req.Adapter, req.Target}
		if _, err := s.store.UpdateRun(runID, func(run *Run) {
			run.Status = RunRunning
			run.Command = command
			run.Options = sanitizeRequest(req)
		}); err != nil {
			return Run{}, err
		}
		parsed, execErr = prepared.native.Execute(execCtx, req, prepared.scope.Check)
		if execErr != nil {
			if errors.Is(execErr, context.DeadlineExceeded) || errors.Is(execCtx.Err(), context.DeadlineExceeded) {
				execErr = fmt.Errorf("timed out after %s", prepared.timeout)
			}
			if errors.Is(execErr, context.Canceled) {
				execErr = fmt.Errorf("run canceled")
			}
			return s.failRun(ctx, runID, start, execErr)
		}
	} else {
		if adapterUsesWordlist(req.Adapter) {
			wordlist, wlErr := resolveWordlist(s.root, req.Wordlist, workDir)
			if wlErr != nil {
				return s.failRun(ctx, runID, start, wlErr)
			}
			req.Wordlist = wordlist
		}
		args, err := prepared.adapter.BuildArgs(req, workDir)
		if err != nil {
			return s.failRun(ctx, runID, start, err)
		}
		command = append([]string{prepared.info.Binary}, args...)
		if _, err := s.store.UpdateRun(runID, func(run *Run) {
			run.Status = RunRunning
			run.Command = command
			run.Options = sanitizeRequest(req)
		}); err != nil {
			return Run{}, err
		}

		res, execErr = s.runner.Exec(execCtx, prepared.binary, args, s.root)
		if execErr != nil {
			if errors.Is(execErr, context.DeadlineExceeded) || errors.Is(execCtx.Err(), context.DeadlineExceeded) {
				execErr = fmt.Errorf("timed out after %s", prepared.timeout)
			}
			if errors.Is(execErr, context.Canceled) {
				execErr = fmt.Errorf("run canceled")
			}
			return s.failRun(ctx, runID, start, execErr)
		}

		parsed, err = prepared.adapter.Parse(execCtx, req, workDir, res.Stdout, res.Stderr)
		if err != nil {
			stderrText := strings.TrimSpace(string(res.Stderr))
			if res.ExitCode != 0 && stderrText != "" {
				err = fmt.Errorf("%s exited with code %d: %s", prepared.info.Name, res.ExitCode, truncateText(stderrText, 500))
			}
			return s.failRun(ctx, runID, start, err)
		}
		if len(parsed.Findings) == 0 && res.ExitCode != 0 {
			stderrText := strings.TrimSpace(string(res.Stderr))
			if stderrText != "" {
				msg := fmt.Sprintf("%s exited with code %d: %s", prepared.info.Name, res.ExitCode, truncateText(stderrText, 500))
				return s.failRun(ctx, runID, start, errors.New(msg))
			}
		}
	}
	now := s.runner.Now().UTC()
	cleanFindings, cleanEvidence := normalizeFindings(req.Adapter, req.Target, now, parsed.Findings, parsed.Evidence)
	artifacts := make([]Artifact, 0, len(parsed.Artifacts))
	for i, data := range parsed.Artifacts {
		if i >= maxArtifactsPerRun {
			break
		}
		artifact, artifactErr := s.store.SaveArtifact(runID, data)
		if artifactErr != nil {
			continue
		}
		artifact.CreatedAt = now
		artifacts = append(artifacts, artifact)
	}
	if len(artifacts) == 0 {
		artifacts = nil
	}
	duration := now.Sub(start)
	if duration < 0 {
		duration = 0
	}
	summary := fmt.Sprintf("%s against %s completed: %d finding(s) across %d evidence item(s).", prepared.info.Name, req.Target, len(cleanFindings), len(cleanEvidence))
	finalRun, err := s.store.UpdateRun(runID, func(run *Run) {
		run.Status = RunCompleted
		run.Error = ""
		run.Summary = summary
		run.ExitCode = res.ExitCode
		run.OutputBytes = len(res.Stdout) + len(res.Stderr)
		run.Truncated = res.Truncated
		run.FinishedAt = now
		run.DurationMS = duration.Milliseconds()
		run.Findings = cleanFindings
		run.Evidence = cleanEvidence
		run.Artifacts = artifacts
		run.Command = command
	})
	if err != nil {
		return Run{}, err
	}
	// Best-effort graph update; if it fails the graph can be rebuilt from the
	// persisted runs later without affecting the run result.
	_ = s.store.applyRunToGraph(finalRun)
	_ = s.store.AppendAudit(AuditEvent{
		Event: "run_completed", Target: finalRun.Target, Adapter: finalRun.Adapter, RunID: finalRun.ID,
		Status: string(finalRun.Status), Detail: fmt.Sprintf("findings=%d evidence=%d duration_ms=%d", len(finalRun.Findings), len(finalRun.Evidence), finalRun.DurationMS),
	})
	_ = s.notifyRun(ctx, finalRun)
	return finalRun, nil
}

func (s *Service) failRun(ctx context.Context, runID string, start time.Time, cause error) (Run, error) {
	now := s.runner.Now().UTC()
	duration := now.Sub(start)
	if duration < 0 {
		duration = 0
	}
	run, saveErr := s.store.UpdateRun(runID, func(run *Run) {
		run.Status = RunFailed
		run.Error = truncateText(RedactSecrets(cause.Error()), 2000)
		run.FinishedAt = now
		run.DurationMS = duration.Milliseconds()
	})
	if saveErr != nil {
		return Run{}, saveErr
	}
	_ = s.store.AppendAudit(AuditEvent{
		Event: "run_failed", Target: run.Target, Adapter: run.Adapter, RunID: run.ID,
		Status: string(run.Status), Detail: run.Error,
	})
	_ = s.notifyRun(ctx, run)
	return run, cause
}

// Validate checks a request without running it. It is used by the server to
// return a clear 4xx before queueing asynchronous work.
func (s *Service) Validate(req Request) error {
	_, err := s.prepare(req)
	return err
}

// PrepareWordlistPath returns the workspace-relative validation error for a
// user-supplied wordlist, used by API callers that want early feedback.
func (s *Service) PrepareWordlistPath(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	workDir, err := os.MkdirTemp("", "atlas-secops-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	_, err = resolveWordlist(s.root, value, workDir)
	return err
}

// StateDirFor returns the state directory for a workspace root.
func StateDirFor(root string) string {
	return filepath.Join(root, filepath.FromSlash(StateDir))
}
