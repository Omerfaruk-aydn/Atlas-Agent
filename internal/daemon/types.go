// Package daemon is Atlas's persistent multi-project agent supervisor: a
// durable job queue with priorities, per-workspace single-writer leases,
// token/cost/time budgets, crash recovery and a loopback control API. It turns
// Atlas from an interactive session into a delegated background worker that
// can run headless agents for many projects, many of them at once.
package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
)

// Job statuses.
type Status string

const (
	StatusQueued      Status = "queued"
	StatusRunning     Status = "running"
	StatusPaused      Status = "paused"
	StatusSucceeded   Status = "succeeded"
	StatusFailed      Status = "failed"
	StatusCancelled   Status = "cancelled"
	StatusInterrupted Status = "interrupted"
)

// AllStatuses lists every job status.
var AllStatuses = []Status{
	StatusQueued, StatusRunning, StatusPaused, StatusSucceeded,
	StatusFailed, StatusCancelled, StatusInterrupted,
}

// Valid reports whether s is a known job status.
func (s Status) Valid() bool {
	for _, v := range AllStatuses {
		if v == s {
			return true
		}
	}
	return false
}

// Terminal reports whether s is a final job state.
func (s Status) Terminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled || s == StatusInterrupted
}

// Active reports whether s still expects work.
func (s Status) Active() bool {
	return s == StatusQueued || s == StatusRunning || s == StatusPaused
}

// Kind is the job execution kind. Only "run" exists today.
type Kind string

const KindRun Kind = "run"

// Permissions values mirror `atlas run --permissions`.
const (
	PermissionsConfigured = "configured"
	PermissionsReadOnly   = "readonly"
	PermissionsEdits      = "edits"
	PermissionsAuto       = "auto"
)

// AllPermissions lists the accepted unattended permission policies.
var AllPermissions = []string{PermissionsConfigured, PermissionsReadOnly, PermissionsEdits, PermissionsAuto}

// Job is one queued or executed headless Atlas turn.
type Job struct {
	ID             string            `json:"id"`
	Kind           Kind              `json:"kind"`
	Workspace      string            `json:"workspace"`
	Prompt         string            `json:"prompt"`
	Agent          string            `json:"agent,omitempty"`
	Model          string            `json:"model,omitempty"`
	Permissions    string            `json:"permissions"`
	Status         Status            `json:"status"`
	Priority       int               `json:"priority"`
	MaxAttempts    int               `json:"max_attempts"`
	Attempts       int               `json:"attempts"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
	TokenBudget    int64             `json:"token_budget,omitempty"`
	CostBudgetUSD  float64           `json:"cost_budget_usd,omitempty"`
	UsedTokens     int64             `json:"used_tokens"`
	UsedCostUSD    float64           `json:"used_cost_usd"`
	IdempotencyKey string            `json:"idempotency_key,omitempty"`
	CreatedAt      int64             `json:"created_at"`
	QueuedAt       int64             `json:"queued_at"`
	NotBefore      int64             `json:"not_before,omitempty"`
	StartedAt      int64             `json:"started_at,omitempty"`
	FinishedAt     int64             `json:"finished_at,omitempty"`
	LeaseUntil     int64             `json:"lease_until,omitempty"`
	WorkerID       string            `json:"worker_id,omitempty"`
	ExitCode       *int              `json:"exit_code,omitempty"`
	Error          string            `json:"error,omitempty"`
	Result         string            `json:"result,omitempty"`
	OutputPath     string            `json:"output_path,omitempty"`
	SessionID      string            `json:"session_id,omitempty"`
	PID            int               `json:"pid,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`
}

// SubmitRequest is validated input for creating a job.
type SubmitRequest struct {
	Workspace      string            `json:"workspace"`
	Prompt         string            `json:"prompt"`
	Agent          string            `json:"agent,omitempty"`
	Model          string            `json:"model,omitempty"`
	Permissions    string            `json:"permissions,omitempty"`
	Priority       int               `json:"priority,omitempty"`
	MaxAttempts    int               `json:"max_attempts,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
	TokenBudget    int64             `json:"token_budget,omitempty"`
	CostBudgetUSD  float64           `json:"cost_budget_usd,omitempty"`
	IdempotencyKey string            `json:"idempotency_key,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`
}

const (
	maxPromptChars     = 1 << 20
	maxAttemptsLimit   = 10
	maxTimeoutSeconds  = 24 * 60 * 60
	maxPriority        = 100
	minPriority        = -100
	maxMetadataEntries = 20
	maxMetadataLen     = 200
	maxIdempotencyLen  = 200
)

// Validate checks and canonicalizes a submit request.
func (r *SubmitRequest) Validate() error {
	workspace := strings.TrimSpace(r.Workspace)
	if workspace == "" {
		return errors.New("workspace is required")
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return fmt.Errorf("resolve workspace: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("workspace %s: %w", workspace, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("workspace %s is not a directory", workspace)
	}
	r.Workspace = abs
	r.Prompt = strings.TrimSpace(r.Prompt)
	if r.Prompt == "" {
		return errors.New("prompt is required")
	}
	if len(r.Prompt) > maxPromptChars {
		return fmt.Errorf("prompt is larger than %d bytes", maxPromptChars)
	}
	r.Agent = strings.TrimSpace(r.Agent)
	r.Model = strings.TrimSpace(r.Model)
	r.Permissions = strings.ToLower(strings.TrimSpace(r.Permissions))
	if r.Permissions == "" {
		r.Permissions = PermissionsConfigured
	}
	if !validPermission(r.Permissions) {
		return fmt.Errorf("unknown permissions %q (use configured, readonly, edits or auto)", r.Permissions)
	}
	if r.Priority < minPriority || r.Priority > maxPriority {
		return fmt.Errorf("priority must be between %d and %d", minPriority, maxPriority)
	}
	if r.MaxAttempts == 0 {
		r.MaxAttempts = 1
	}
	if r.MaxAttempts < 1 || r.MaxAttempts > maxAttemptsLimit {
		return fmt.Errorf("max_attempts must be between 1 and %d", maxAttemptsLimit)
	}
	if r.TimeoutSeconds < 0 || r.TimeoutSeconds > maxTimeoutSeconds {
		return fmt.Errorf("timeout_seconds must be between 0 and %d", maxTimeoutSeconds)
	}
	if r.TokenBudget < 0 {
		return errors.New("token_budget cannot be negative")
	}
	if r.CostBudgetUSD < 0 {
		return errors.New("cost_budget_usd cannot be negative")
	}
	r.IdempotencyKey = strings.TrimSpace(r.IdempotencyKey)
	if len(r.IdempotencyKey) > maxIdempotencyLen {
		return fmt.Errorf("idempotency_key is longer than %d characters", maxIdempotencyLen)
	}
	if len(r.Metadata) > maxMetadataEntries {
		return fmt.Errorf("at most %d metadata entries are allowed", maxMetadataEntries)
	}
	for k, v := range r.Metadata {
		if strings.TrimSpace(k) == "" || len(k) > 64 || len(v) > maxMetadataLen {
			return errors.New("metadata keys must be non-empty and at most 64 bytes; values at most 200 bytes")
		}
	}
	return nil
}

func validPermission(p string) bool {
	for _, v := range AllPermissions {
		if v == p {
			return true
		}
	}
	return false
}

// Event is one state transition recorded for a job.
type Event struct {
	Seq     int64  `json:"seq"`
	JobID   string `json:"job_id"`
	Kind    string `json:"kind"`
	Message string `json:"message,omitempty"`
	Data    string `json:"data,omitempty"`
	At      int64  `json:"at"`
}

// Stats summarizes the queue for the control plane.
type Stats struct {
	Total             int     `json:"total"`
	Queued            int     `json:"queued"`
	Running           int     `json:"running"`
	Paused            int     `json:"paused"`
	Succeeded         int     `json:"succeeded"`
	Failed            int     `json:"failed"`
	Cancelled         int     `json:"cancelled"`
	Interrupted       int     `json:"interrupted"`
	UsedTokens        int64   `json:"used_tokens"`
	UsedCostUSD       float64 `json:"used_cost_usd"`
	ActiveWorkers     int     `json:"active_workers"`
	MaxConcurrent     int     `json:"max_concurrent"`
	MaxWorkspaceSlots int     `json:"max_workspace_slots"`
	PID               int     `json:"pid,omitempty"`
	StartedAt         int64   `json:"started_at,omitempty"`
}

// ProgressUpdate is reported by an executor while a job runs.
type ProgressUpdate struct {
	Tokens        int64
	CostUSD       float64
	SessionID     string
	Result        string
	PID           int
	WorkspaceUsed bool
}

// Result is what an executor reports when a job ends.
type Result struct {
	ExitCode  int
	Response  string
	SessionID string
	Tokens    int64
	CostUSD   float64
	Error     string
}

// ListFilter narrows job listings.
type ListFilter struct {
	Status    Status
	Workspace string
	Limit     int
	Offset    int
}

// DefaultDir returns the per-user daemon state directory. It can be overridden
// with ATLAS_AGENT_DAEMON_DIR (used by tests and isolated launches).
func DefaultDir() string {
	if v := strings.TrimSpace(os.Getenv("ATLAS_AGENT_DAEMON_DIR")); v != "" {
		return v
	}
	return filepath.Join(filepath.Dir(config.GlobalConfigData()), "daemon")
}

// NewJobID creates a sortable, collision-resistant job ID.
func NewJobID(now time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("job-%s-%s", now.UTC().Format("20060102-150405"), hex.EncodeToString(b[:]))
}

// NewWorkerID creates a daemon worker identity.
func NewWorkerID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("worker-%d-%s", os.Getpid(), hex.EncodeToString(b[:]))
}
