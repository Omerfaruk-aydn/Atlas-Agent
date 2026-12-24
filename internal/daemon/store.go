package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a job ID does not exist.
var ErrNotFound = errors.New("job not found")

const schema = `
CREATE TABLE IF NOT EXISTS jobs (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	workspace TEXT NOT NULL,
	prompt TEXT NOT NULL,
	agent TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	permissions TEXT NOT NULL DEFAULT 'configured',
	status TEXT NOT NULL,
	priority INTEGER NOT NULL DEFAULT 0,
	max_attempts INTEGER NOT NULL DEFAULT 1,
	attempts INTEGER NOT NULL DEFAULT 0,
	timeout_seconds INTEGER NOT NULL DEFAULT 0,
	token_budget INTEGER NOT NULL DEFAULT 0,
	cost_budget_usd REAL NOT NULL DEFAULT 0,
	used_tokens INTEGER NOT NULL DEFAULT 0,
	used_cost_usd REAL NOT NULL DEFAULT 0,
	idempotency_key TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	queued_at INTEGER NOT NULL,
	not_before INTEGER NOT NULL DEFAULT 0,
	started_at INTEGER NOT NULL DEFAULT 0,
	finished_at INTEGER NOT NULL DEFAULT 0,
	lease_until INTEGER NOT NULL DEFAULT 0,
	worker_id TEXT NOT NULL DEFAULT '',
	exit_code INTEGER,
	error TEXT NOT NULL DEFAULT '',
	result TEXT NOT NULL DEFAULT '',
	output_path TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	pid INTEGER NOT NULL DEFAULT 0,
	metadata TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS jobs_status_queue ON jobs(status, priority DESC, queued_at ASC, created_at ASC);
CREATE INDEX IF NOT EXISTS jobs_workspace_status ON jobs(workspace, status);
CREATE INDEX IF NOT EXISTS jobs_created ON jobs(created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS jobs_idempotency ON jobs(idempotency_key) WHERE idempotency_key <> '';
CREATE TABLE IF NOT EXISTS job_events (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	message TEXT NOT NULL DEFAULT '',
	data TEXT NOT NULL DEFAULT '',
	at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS job_events_job ON job_events(job_id, seq);
CREATE TABLE IF NOT EXISTS daemon_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// Store is the durable SQLite job ledger of one daemon state directory.
type Store struct {
	mu     sync.Mutex
	db     *sql.DB
	dir    string
	path   string
	closed bool
}

// Open opens or creates the job ledger under dir.
func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("daemon state directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(abs, "logs"), 0o700); err != nil {
		return nil, fmt.Errorf("create daemon state directory: %w", err)
	}
	dbPath := filepath.Join(abs, "jobs.db")
	params := url.Values{}
	for _, pragma := range []string{
		"busy_timeout(30000)", "journal_mode(WAL)", "foreign_keys(ON)",
		"synchronous(NORMAL)", "temp_store(MEMORY)",
	} {
		params.Add("_pragma", pragma)
	}
	params.Set("_txlock", "immediate")
	dsn := fmt.Sprintf("file:%s?%s", filepath.ToSlash(dbPath), params.Encode())
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open daemon database: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := sqlDB.PingContext(context.Background()); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("connect daemon database: %w", err)
	}
	if _, err := sqlDB.Exec(schema); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("initialize daemon schema: %w", err)
	}
	if _, err := sqlDB.Exec(`INSERT OR IGNORE INTO daemon_meta(key, value) VALUES ('schema_version', '1')`); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("record daemon schema version: %w", err)
	}
	return &Store{db: sqlDB, dir: abs, path: dbPath}, nil
}

// Close closes the database connection.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.db == nil {
		return nil
	}
	s.closed = true
	return s.db.Close()
}

// Dir returns the state directory.
func (s *Store) Dir() string { return s.dir }

// LogFile returns the JSONL output file path for a job.
func (s *Store) LogFile(id string) string { return filepath.Join(s.dir, "logs", id+".jsonl") }

func nowMs(t time.Time) int64 { return t.UnixMilli() }

// InsertJob persists a new queued job. When the job carries an idempotency key
// that already exists, the existing job is returned with created=false.
func (s *Store) InsertJob(job Job) (Job, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Job{}, false, errors.New("daemon store is closed")
	}
	if job.IdempotencyKey != "" {
		existing, err := s.getByIdempotencyLocked(job.IdempotencyKey)
		if err != nil {
			return Job{}, false, err
		}
		if existing != nil {
			return *existing, false, nil
		}
	}
	now := time.Now()
	if job.ID == "" {
		job.ID = NewJobID(now)
	}
	if job.Kind == "" {
		job.Kind = KindRun
	}
	if job.Status == "" {
		job.Status = StatusQueued
	}
	if job.Permissions == "" {
		job.Permissions = PermissionsConfigured
	}
	if job.MaxAttempts == 0 {
		job.MaxAttempts = 1
	}
	if job.CreatedAt == 0 {
		job.CreatedAt = nowMs(now)
	}
	if job.QueuedAt == 0 {
		job.QueuedAt = nowMs(now)
	}
	if job.OutputPath == "" {
		job.OutputPath = filepath.ToSlash(filepath.Join("logs", job.ID+".jsonl"))
	}
	meta := "{}"
	if len(job.Metadata) > 0 {
		data, err := json.Marshal(job.Metadata)
		if err != nil {
			return Job{}, false, err
		}
		meta = string(data)
	}
	_, err := s.db.Exec(`INSERT INTO jobs (
		id, kind, workspace, prompt, agent, model, permissions, status, priority,
		max_attempts, attempts, timeout_seconds, token_budget, cost_budget_usd,
		used_tokens, used_cost_usd, idempotency_key, created_at, queued_at, not_before,
		started_at, finished_at, lease_until, worker_id, exit_code, error, result,
		output_path, session_id, pid, metadata
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		job.ID, string(job.Kind), job.Workspace, job.Prompt, job.Agent, job.Model, job.Permissions,
		string(job.Status), job.Priority, job.MaxAttempts, job.Attempts, job.TimeoutSeconds,
		job.TokenBudget, job.CostBudgetUSD, job.UsedTokens, job.UsedCostUSD, job.IdempotencyKey,
		job.CreatedAt, job.QueuedAt, job.NotBefore, job.StartedAt, job.FinishedAt, job.LeaseUntil,
		job.WorkerID, nullExit(job.ExitCode), job.Error, job.Result, job.OutputPath, job.SessionID,
		job.PID, meta)
	if err != nil {
		return Job{}, false, fmt.Errorf("insert job: %w", err)
	}
	if err := s.insertEventLocked(job.ID, "submitted", "", map[string]any{
		"workspace": job.Workspace, "priority": job.Priority, "permissions": job.Permissions,
	}); err != nil {
		return Job{}, false, err
	}
	stored, err := s.getLocked(job.ID)
	if err != nil {
		return Job{}, false, err
	}
	return *stored, true, nil
}

func nullExit(exit *int) any {
	if exit == nil {
		return nil
	}
	return *exit
}

func (s *Store) getByIdempotencyLocked(key string) (*Job, error) {
	row := s.db.QueryRow(jobColumns+` WHERE idempotency_key = ? LIMIT 1`, key)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return job, nil
}

const jobColumns = `SELECT id, kind, workspace, prompt, agent, model, permissions, status,
	priority, max_attempts, attempts, timeout_seconds, token_budget, cost_budget_usd,
	used_tokens, used_cost_usd, idempotency_key, created_at, queued_at, not_before,
	started_at, finished_at, lease_until, worker_id, exit_code, error, result,
	output_path, session_id, pid, metadata FROM jobs`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanJob(row rowScanner) (*Job, error) {
	var (
		job    Job
		kind   string
		status string
		exit   sql.NullInt64
		meta   string
	)
	err := row.Scan(
		&job.ID, &kind, &job.Workspace, &job.Prompt, &job.Agent, &job.Model, &job.Permissions, &status,
		&job.Priority, &job.MaxAttempts, &job.Attempts, &job.TimeoutSeconds, &job.TokenBudget,
		&job.CostBudgetUSD, &job.UsedTokens, &job.UsedCostUSD, &job.IdempotencyKey,
		&job.CreatedAt, &job.QueuedAt, &job.NotBefore, &job.StartedAt, &job.FinishedAt,
		&job.LeaseUntil, &job.WorkerID, &exit, &job.Error, &job.Result, &job.OutputPath,
		&job.SessionID, &job.PID, &meta,
	)
	if err != nil {
		return nil, err
	}
	job.Kind = Kind(kind)
	job.Status = Status(status)
	if exit.Valid {
		v := int(exit.Int64)
		job.ExitCode = &v
	}
	if meta != "" && meta != "{}" {
		_ = json.Unmarshal([]byte(meta), &job.Metadata)
	}
	return &job, nil
}

func (s *Store) getLocked(id string) (*Job, error) {
	row := s.db.QueryRow(jobColumns+` WHERE id = ?`, id)
	return scanJob(row)
}

// GetJob reads one job.
func (s *Store) GetJob(id string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, err := s.getLocked(strings.TrimSpace(id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return job, err
}

// ListJobs returns jobs ordered newest first.
func (s *Store) ListJobs(filter ListFilter) ([]Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	query := jobColumns + ` WHERE 1=1`
	var args []any
	if filter.Status != "" {
		query += ` AND status = ?`
		args = append(args, string(filter.Status))
	}
	if filter.Workspace != "" {
		query += ` AND workspace = ?`
		args = append(args, filter.Workspace)
	}
	query += ` ORDER BY created_at DESC, id DESC`
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query += ` LIMIT ? OFFSET ?`
	args = append(args, limit, max(filter.Offset, 0))
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *job)
	}
	return jobs, rows.Err()
}

// ClaimNext atomically moves the highest-priority runnable job to running. A
// job is runnable when it is queued, eligible by not_before, and its workspace
// has no running job (single writer per workspace).
func (s *Store) ClaimNext(now int64, workerID string, leaseMs int64) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("daemon store is closed")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRow(jobColumns+`
		WHERE status = 'queued' AND (not_before = 0 OR not_before <= ?)
		  AND workspace NOT IN (SELECT workspace FROM jobs WHERE status = 'running')
		ORDER BY priority DESC, queued_at ASC, created_at ASC, id ASC
		LIMIT 1`, now)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	leaseUntil := now + leaseMs
	res, err := tx.Exec(`UPDATE jobs SET status = 'running', worker_id = ?, started_at = ?, lease_until = ?,
		attempts = attempts + 1, finished_at = 0, exit_code = NULL, error = '', pid = 0
		WHERE id = ? AND status = 'queued'`, workerID, now, leaseUntil, job.ID)
	if err != nil {
		return nil, err
	}
	if affected, _ := res.RowsAffected(); affected != 1 {
		return nil, nil
	}
	if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, at) VALUES (?, 'started', '', ?)`, job.ID, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	job.Status = StatusRunning
	job.WorkerID = workerID
	job.StartedAt = now
	job.LeaseUntil = leaseUntil
	job.Attempts++
	job.FinishedAt = 0
	job.ExitCode = nil
	job.Error = ""
	job.PID = 0
	return job, nil
}

// Heartbeat extends the lease of a running job owned by workerID.
func (s *Store) Heartbeat(id, workerID string, leaseUntil int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE jobs SET lease_until = ? WHERE id = ? AND status = 'running' AND worker_id = ?`,
		leaseUntil, id, workerID)
	return err
}

// UpdateProgress records live usage and identifiers for a running job.
func (s *Store) UpdateProgress(id string, tokens int64, cost float64, sessionID string, pid int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	query := `UPDATE jobs SET used_tokens = MAX(used_tokens, ?), used_cost_usd = MAX(used_cost_usd, ?)`
	args := []any{tokens, cost}
	if sessionID != "" {
		query += `, session_id = ?`
		args = append(args, sessionID)
	}
	if pid > 0 {
		query += `, pid = ?`
		args = append(args, pid)
	}
	query += ` WHERE id = ? AND status = 'running'`
	args = append(args, id)
	_, err := s.db.Exec(query, args...)
	return err
}

// FinishJob records the outcome of a running job. Failed or interrupted jobs
// with attempts remaining are requeued after retryDelay instead of finishing.
func (s *Store) FinishJob(id string, result Result, status Status, errMsg string, retryDelay time.Duration) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("daemon store is closed")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(jobColumns+` WHERE id = ?`, id)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	resultText := truncateResult(result.Response)
	errText := truncateErr(firstNonEmpty(errMsg, result.Error))
	retry := (status == StatusFailed || status == StatusInterrupted) && job.Attempts < job.MaxAttempts
	if retry {
		delay := retryDelay
		if delay < 0 {
			delay = 0
		}
		notBefore := now + delay.Milliseconds()
		var exit any
		if status == StatusFailed {
			exit = result.ExitCode
		}
		_, err = tx.Exec(`UPDATE jobs SET status = 'queued', queued_at = ?, not_before = ?, finished_at = 0,
			lease_until = 0, worker_id = '', exit_code = ?, error = ?, result = ?,
			used_tokens = MAX(used_tokens, ?), used_cost_usd = MAX(used_cost_usd, ?),
			session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END, pid = 0
			WHERE id = ?`,
			now, notBefore, exit, errText, resultText, result.Tokens, result.CostUSD,
			result.SessionID, result.SessionID, id)
		if err != nil {
			return nil, err
		}
		payload, _ := json.Marshal(map[string]any{"attempt": job.Attempts, "max_attempts": job.MaxAttempts, "not_before": notBefore, "error": errText})
		if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, data, at) VALUES (?, 'retrying', ?, ?, ?)`,
			id, errText, string(payload), now); err != nil {
			return nil, err
		}
	} else {
		var exit any
		if status == StatusSucceeded || status == StatusFailed {
			exit = result.ExitCode
		}
		_, err = tx.Exec(`UPDATE jobs SET status = ?, finished_at = ?, lease_until = 0, worker_id = '',
			exit_code = ?, error = ?, result = ?, used_tokens = MAX(used_tokens, ?),
			used_cost_usd = MAX(used_cost_usd, ?),
			session_id = CASE WHEN ? <> '' THEN ? ELSE session_id END, pid = 0
			WHERE id = ?`,
			string(status), now, exit, errText, resultText, result.Tokens, result.CostUSD,
			result.SessionID, result.SessionID, id)
		if err != nil {
			return nil, err
		}
		payload, _ := json.Marshal(map[string]any{"status": string(status), "exit_code": exit, "error": errText})
		if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, data, at) VALUES (?, ?, ?, ?, ?)`,
			id, string(status), errText, string(payload), now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getLocked(id)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncateResult(s string) string {
	const limit = 16 << 10
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "\n... (truncated)"
}

func truncateErr(s string) string {
	const limit = 4 << 10
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}

// PauseJob moves a queued job to paused. Pausing a paused job is a no-op.
func (s *Store) PauseJob(id string) (*Job, error) {
	return s.transition(id, []Status{StatusQueued, StatusPaused}, StatusPaused, "paused", "")
}

// ResumeJob moves a paused job back to the queue.
func (s *Store) ResumeJob(id string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(jobColumns+` WHERE id = ?`, id)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if job.Status == StatusQueued {
		_ = tx.Rollback()
		return job, nil
	}
	if job.Status != StatusPaused {
		return nil, fmt.Errorf("job %s is %s; only paused jobs can be resumed", id, job.Status)
	}
	now := time.Now().UnixMilli()
	if _, err := tx.Exec(`UPDATE jobs SET status = 'queued', queued_at = ?, not_before = 0 WHERE id = ?`, now, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, at) VALUES (?, 'resumed', '', ?)`, id, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getLocked(id)
}

func (s *Store) transition(id string, from []Status, to Status, eventKind, message string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(jobColumns+` WHERE id = ?`, id)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if job.Status == to {
		_ = tx.Rollback()
		return job, nil
	}
	allowed := false
	for _, st := range from {
		if job.Status == st {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, fmt.Errorf("job %s is %s and cannot become %s", id, job.Status, to)
	}
	now := time.Now().UnixMilli()
	query := `UPDATE jobs SET status = ?`
	args := []any{string(to)}
	if to.Terminal() {
		query += `, finished_at = ?, lease_until = 0, worker_id = ''`
		args = append(args, now)
	}
	query += ` WHERE id = ?`
	args = append(args, id)
	if _, err := tx.Exec(query, args...); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, at) VALUES (?, ?, ?, ?)`, id, eventKind, message, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getLocked(id)
}

// CancelQueued cancels a queued or paused job directly.
func (s *Store) CancelQueued(id, reason string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(jobColumns+` WHERE id = ?`, id)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if job.Status == StatusCancelled {
		_ = tx.Rollback()
		return job, nil
	}
	if job.Status != StatusQueued && job.Status != StatusPaused {
		return nil, fmt.Errorf("job %s is %s; cancel running jobs through the scheduler", id, job.Status)
	}
	now := time.Now().UnixMilli()
	if _, err := tx.Exec(`UPDATE jobs SET status = 'cancelled', finished_at = ?, error = ?, lease_until = 0 WHERE id = ?`,
		now, truncateErr(reason), id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, at) VALUES (?, 'cancelled', ?, ?)`,
		id, reason, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getLocked(id)
}

// RetryJob resets a terminal job for another run. Attempts and usage restart.
func (s *Store) RetryJob(id string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(jobColumns+` WHERE id = ?`, id)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	switch job.Status {
	case StatusFailed, StatusCancelled, StatusInterrupted:
	default:
		return nil, fmt.Errorf("job %s is %s; only failed, cancelled or interrupted jobs can be retried", id, job.Status)
	}
	now := time.Now().UnixMilli()
	if _, err := tx.Exec(`UPDATE jobs SET status = 'queued', queued_at = ?, not_before = 0, attempts = 0,
		started_at = 0, finished_at = 0, lease_until = 0, worker_id = '', exit_code = NULL,
		error = '', result = '', used_tokens = 0, used_cost_usd = 0, session_id = '', pid = 0
		WHERE id = ?`, now, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, at) VALUES (?, 'retried', '', ?)`, id, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getLocked(id)
}

// Recover requeues or interrupts jobs left running by a stopped daemon.
func (s *Store) Recover(now int64, retryDelay time.Duration) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(jobColumns + ` WHERE status = 'running'`)
	if err != nil {
		return 0, err
	}
	var running []Job
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		running = append(running, *job)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(running) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	recovered := 0
	for _, job := range running {
		recovered++
		if job.Attempts < job.MaxAttempts {
			delay := retryDelay
			if delay < 0 {
				delay = 0
			}
			notBefore := now + delay.Milliseconds()
			if _, err := tx.Exec(`UPDATE jobs SET status = 'queued', queued_at = ?, not_before = ?, lease_until = 0,
				worker_id = '', pid = 0, error = 'daemon stopped while job was running; retrying' WHERE id = ?`,
				now, notBefore, job.ID); err != nil {
				return 0, err
			}
			if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, at) VALUES (?, 'recovered', 'daemon stopped while job was running; requeued', ?)`,
				job.ID, now); err != nil {
				return 0, err
			}
			continue
		}
		msg := "daemon stopped while job was running"
		if _, err := tx.Exec(`UPDATE jobs SET status = 'interrupted', finished_at = ?, lease_until = 0,
			worker_id = '', pid = 0, error = ? WHERE id = ?`, now, msg, job.ID); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`INSERT INTO job_events(job_id, kind, message, at) VALUES (?, 'interrupted', ?, ?)`,
			job.ID, msg, now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return recovered, nil
}

// Events returns state transitions for a job in sequence order.
func (s *Store) Events(jobID string, limit int) ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT seq, job_id, kind, message, data, at FROM job_events
		WHERE job_id = ? ORDER BY seq DESC LIMIT ?`, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var ev Event
		if err := rows.Scan(&ev.Seq, &ev.JobID, &ev.Kind, &ev.Message, &ev.Data, &ev.At); err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	return events, nil
}

func (s *Store) insertEventLocked(jobID, kind, message string, data map[string]any) error {
	encoded := ""
	if len(data) > 0 {
		if b, err := json.Marshal(data); err == nil {
			encoded = string(b)
		}
	}
	_, err := s.db.Exec(`INSERT INTO job_events(job_id, kind, message, data, at) VALUES (?, ?, ?, ?, ?)`,
		jobID, kind, message, encoded, time.Now().UnixMilli())
	return err
}

// Stats computes queue and usage totals.
func (s *Store) Stats() (Stats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var stats Stats
	rows, err := s.db.Query(`SELECT status, COUNT(*), COALESCE(SUM(used_tokens), 0), COALESCE(SUM(used_cost_usd), 0) FROM jobs GROUP BY status`)
	if err != nil {
		return stats, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		var tokens int64
		var cost float64
		if err := rows.Scan(&status, &count, &tokens, &cost); err != nil {
			return stats, err
		}
		stats.Total += count
		stats.UsedTokens += tokens
		stats.UsedCostUSD += cost
		switch Status(status) {
		case StatusQueued:
			stats.Queued = count
		case StatusRunning:
			stats.Running = count
		case StatusPaused:
			stats.Paused = count
		case StatusSucceeded:
			stats.Succeeded = count
		case StatusFailed:
			stats.Failed = count
		case StatusCancelled:
			stats.Cancelled = count
		case StatusInterrupted:
			stats.Interrupted = count
		}
	}
	return stats, rows.Err()
}

// DeleteJob removes a terminal job and its output log.
func (s *Store) DeleteJob(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRow(jobColumns+` WHERE id = ?`, id)
	job, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !job.Status.Terminal() {
		return fmt.Errorf("job %s is %s; only terminal jobs can be removed", id, job.Status)
	}
	if _, err := s.db.Exec(`DELETE FROM jobs WHERE id = ?`, id); err != nil {
		return err
	}
	_ = os.Remove(s.LogFile(id))
	return nil
}
