package harnesstune

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

func schedulerFor(t *testing.T, cfg *config.HarnessAutotune, now time.Time) (*Scheduler, Paths, *atomic.Int32, chan struct{}) {
	t.Helper()
	paths := Paths{WorkDir: t.TempDir(), DataDir: filepath.Join(t.TempDir(), ".atlas")}
	var runs atomic.Int32
	done := make(chan struct{}, 4)
	return &Scheduler{
		Paths:  paths,
		Config: func() *config.HarnessAutotune { return cfg },
		Run:    func(context.Context) error { runs.Add(1); done <- struct{}{}; return nil },
		Now:    func() time.Time { return now },
	}, paths, &runs, done
}

func TestSchedulerIsOffByDefault(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	for _, cfg := range []*config.HarnessAutotune{nil, {}, {Enabled: new(bool)}} {
		s, _, runs, _ := schedulerFor(t, cfg, now)
		require.False(t, s.Due())
		require.False(t, s.Tick(t.Context()))
		require.Zero(t, runs.Load())
	}
}

func TestSchedulerRunsWeeklyAndWaitsForIdle(t *testing.T) {
	t.Parallel()
	on := true
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	cfg := &config.HarnessAutotune{Enabled: &on}
	s, paths, runs, done := schedulerFor(t, cfg, now)

	busy := true
	s.Busy = func() bool { return busy }
	require.True(t, s.Due(), "never run: due as soon as it is enabled")
	require.False(t, s.Tick(t.Context()), "the user is working")
	busy = false
	require.True(t, s.Tick(t.Context()))
	<-done
	require.Eventually(t, func() bool { return !s.Running() }, time.Second, time.Millisecond)
	require.EqualValues(t, 1, runs.Load())

	// A completed run is next due after the interval.
	require.NoError(t, paths.saveState(State{LastAttempt: now, LastStatus: "completed"}))
	require.False(t, s.Due())
	s.Now = func() time.Time { return now.Add(6*24*time.Hour + 23*time.Hour) }
	require.False(t, s.Due())
	s.Now = func() time.Time { return now.Add(7 * 24 * time.Hour) }
	require.True(t, s.Due())
}

func TestSchedulerRetriesFailuresSoonerThanAWeek(t *testing.T) {
	t.Parallel()
	on := true
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s, paths, _, _ := schedulerFor(t, &config.HarnessAutotune{Enabled: &on, IntervalDays: 30}, now)
	require.NoError(t, paths.saveState(State{LastAttempt: now, LastStatus: "not started"}))
	require.False(t, s.Due())
	s.Now = func() time.Time { return now.Add(25 * time.Hour) }
	require.True(t, s.Due())
}

func TestSchedulerNeverStartsTwoRuns(t *testing.T) {
	t.Parallel()
	on := true
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s, _, runs, _ := schedulerFor(t, &config.HarnessAutotune{Enabled: &on}, now)
	release := make(chan struct{})
	s.Run = func(context.Context) error { runs.Add(1); <-release; return nil }
	require.True(t, s.Tick(t.Context()))
	require.False(t, s.Tick(t.Context()))
	close(release)
	require.Eventually(t, func() bool { return !s.Running() }, time.Second, time.Millisecond)
	require.EqualValues(t, 1, runs.Load())
}

func TestPinnedByProjectReadsExplicitJSONSettings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.Empty(t, PinnedByProject(dir))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atlas.json"), []byte(`{"options":{"harness":{"red_green":false},"router":{"enabled":true}}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".atlas.json"), []byte(`{"options":{"harness":{"disabled_gates":["goal_judge"]}}}`), 0o644))
	pinned := PinnedByProject(dir)
	require.Contains(t, pinned, "harness.red_green")
	require.Contains(t, pinned, "router.enabled")
	require.Contains(t, pinned, "gate.evaluator", "an explicit gate list pins every gate")
	require.NotContains(t, pinned, "harness.victory_audit")
	require.NotContains(t, pinned, "router.min_dwell_steps")
}
