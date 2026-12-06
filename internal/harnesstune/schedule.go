package harnesstune

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
)

// failureRetry is how soon a run that did not complete is tried again, so a
// broken setup does not wait a whole period but also does not loop.
const failureRetry = 24 * time.Hour

// Scheduler decides when the weekly tuning run is due and starts it in the
// background. Its Tick is cheap and meant to be called from an existing
// periodic loop, such as the coordinator's automation loop.
type Scheduler struct {
	Paths Paths
	// Config returns the current auto-tuner configuration; it is read on every
	// tick so a changed configuration takes effect without a restart.
	Config func() *config.HarnessAutotune
	// Busy reports whether the user is working; scheduled runs wait.
	Busy func() bool
	// Run performs one scheduled run. It is called in its own goroutine.
	Run func(ctx context.Context) error
	Now func() time.Time

	active atomic.Bool
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Due reports whether a scheduled run should start now.
func (s *Scheduler) Due() bool {
	cfg := s.Config()
	if !cfg.IsEnabled() {
		return false
	}
	state := s.Paths.LoadState()
	if state.LastAttempt.IsZero() {
		return true
	}
	wait := cfg.Interval()
	if state.LastStatus != "completed" {
		wait = min(wait, failureRetry)
	}
	return s.now().Sub(state.LastAttempt) >= wait
}

// Running reports whether a scheduled run is in progress.
func (s *Scheduler) Running() bool { return s.active.Load() }

// Tick starts a run in the background when one is due, the user is idle and
// none is in progress. It returns whether a run was started.
func (s *Scheduler) Tick(ctx context.Context) bool {
	if s.Run == nil || s.Config == nil || s.active.Load() || (s.Busy != nil && s.Busy()) || !s.Due() {
		return false
	}
	if !s.active.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer s.active.Store(false)
		if err := s.Run(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Harness tuning run failed", "error", err)
		}
	}()
	return true
}
