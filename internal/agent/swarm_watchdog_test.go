package agent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

func newWatchdogTestCoordinator(t *testing.T, stallMinutes int) *coordinator {
	t.Helper()
	cfg := &config.Config{
		Options: &config.Options{
			Swarm: config.SwarmOptions{
				StallMinutes: stallMinutes,
			},
		},
	}
	return &coordinator{
		cfg:    config.NewTestStore(cfg),
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
}

func startBlockingBackgroundRun(t *testing.T, sessionID, label string) (string, <-chan struct{}) {
	t.Helper()
	canceled := make(chan struct{})
	id, err := sharedBackgroundRuns.startNamed(t.Context(), sessionID, label, func(ctx context.Context) (fantasy.ToolResponse, error) {
		<-ctx.Done()
		close(canceled)
		return fantasy.ToolResponse{}, ctx.Err()
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		sharedBackgroundRuns.cancelSession(sessionID)
	})
	return id, canceled
}

func setRunLastProgress(t *testing.T, id string, ts time.Time) {
	t.Helper()
	sharedBackgroundRuns.mu.Lock()
	defer sharedBackgroundRuns.mu.Unlock()
	run, ok := sharedBackgroundRuns.runs[id]
	require.True(t, ok, "expected background run %s to exist", id)
	run.markProgress(ts)
}

func TestSwarmWatchdogCancelsStalledAndCapsBlock(t *testing.T) {
	sessionID := "watchdog-stalled-" + t.Name()
	c := newWatchdogTestCoordinator(t, 0) // 0 -> default 10 minutes.
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "build feature"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), sessionID) })

	stalledID, stalledCanceled := startBlockingBackgroundRun(t, sessionID, "backend: api")
	freshID, freshCanceled := startBlockingBackgroundRun(t, sessionID, "frontend: ui")

	now := time.Now()
	setRunLastProgress(t, stalledID, now.Add(-12*time.Minute))
	setRunLastProgress(t, freshID, now.Add(-2*time.Minute))

	require.True(t, c.watchdogTick(sessionID))

	// Stalled worker must be cancelled.
	select {
	case <-stalledCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("expected stalled worker to be cancelled")
	}

	// Fresh worker must remain untouched.
	select {
	case <-freshCanceled:
		t.Fatal("expected fresh worker to stay running")
	default:
	}

	// Board message was posted by watchdog, addressed to @lead (doorbell),
	// without adding a phantom member to the roster.
	teamID := c.teams.TeamFor(sessionID)
	read, err := c.teams.ReadFor(t.Context(), teamID, sessionID, 0, true, 0)
	require.NoError(t, err)
	require.Len(t, read.Messages, 1)
	require.Equal(t, swarmWatchdogSenderID, read.Messages[0].Name)
	require.Contains(t, read.Messages[0].Text, fmt.Sprintf("@lead [stall] worker backend: api (%s)", stalledID))
	require.Contains(t, read.Messages[0].Text, "12 min")
	require.Len(t, c.teams.Members(teamID), 1)

	// Block text is shown at most 3 times.
	expectedSubstr := fmt.Sprintf("Stalled and cancelled: backend: api (%s) after 12 min without progress.", stalledID)
	for i := range maxStallNoteShows {
		block := c.swarmStallBlock(sessionID)
		require.Contains(t, block, expectedSubstr, "render #%d", i+1)
	}
	require.Empty(t, c.swarmStallBlock(sessionID), "4th render should be empty")

	// Subsequent tick must not re-record the already-cancelled run.
	require.True(t, c.watchdogTick(sessionID))
	require.Empty(t, c.swarmStallBlock(sessionID))
}

func TestSwarmWatchdogFreshRunUntouched(t *testing.T) {
	sessionID := "watchdog-fresh-" + t.Name()
	c := newWatchdogTestCoordinator(t, 5)
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "ship fix"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), sessionID) })

	id, canceled := startBlockingBackgroundRun(t, sessionID, "worker: tests")
	setRunLastProgress(t, id, time.Now().Add(-4*time.Minute))

	require.True(t, c.watchdogTick(sessionID))

	select {
	case <-canceled:
		t.Fatal("expected fresh worker to remain running")
	default:
	}
	require.Empty(t, c.swarmStallBlock(sessionID))
}

func TestSwarmWatchdogNegativeStallMinutesDisables(t *testing.T) {
	sessionID := "watchdog-disabled-" + t.Name()
	c := newWatchdogTestCoordinator(t, -1)
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "long task"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), sessionID) })

	key := watchdogKey{coord: c, sessionID: sessionID}
	require.False(t, swarmWatchdogs.isRunning(key), "negative StallMinutes must not start watchdog goroutine")

	id, canceled := startBlockingBackgroundRun(t, sessionID, "worker: slow")
	setRunLastProgress(t, id, time.Now().Add(-60*time.Minute))

	require.False(t, c.watchdogTick(sessionID))
	select {
	case <-canceled:
		t.Fatal("disabled watchdog must not cancel worker")
	default:
	}
	require.Empty(t, c.swarmStallBlock(sessionID))
}

func TestSwarmWatchdogIdempotentStartAndStopClears(t *testing.T) {
	sessionID := "watchdog-idempotent-" + t.Name()
	c := newWatchdogTestCoordinator(t, 5)
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "verify lifecycle"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), sessionID) })

	key := watchdogKey{coord: c, sessionID: sessionID}
	swarmWatchdogs.mu.Lock()
	firstEntry := swarmWatchdogs.entries[key]
	swarmWatchdogs.mu.Unlock()
	require.NotNil(t, firstEntry)

	// Second start is a no-op and keeps the exact same entry/goroutine.
	c.startSwarmWatchdog(sessionID)
	swarmWatchdogs.mu.Lock()
	secondEntry := swarmWatchdogs.entries[key]
	swarmWatchdogs.mu.Unlock()
	require.Same(t, firstEntry, secondEntry)

	// Record a stall note, then stopSwarmWatchdog must stop the goroutine and
	// clear the stall notes.
	id, canceled := startBlockingBackgroundRun(t, sessionID, "worker: stuck")
	setRunLastProgress(t, id, time.Now().Add(-10*time.Minute))
	require.True(t, c.watchdogTick(sessionID))
	<-canceled

	c.stopSwarmWatchdog(sessionID)

	// Goroutine exited (done channel closed) and entry removed.
	select {
	case <-firstEntry.done:
	default:
		t.Fatal("expected watchdog goroutine to have exited after stop")
	}
	require.False(t, swarmWatchdogs.isRunning(key))
	require.Empty(t, c.swarmStallBlock(sessionID))
}

func TestSwarmWatchdogStopsOnLifetimeCancel(t *testing.T) {
	sessionID := "watchdog-lifetime-" + t.Name()
	lifetimeCtx, lifetimeCancel := context.WithCancel(t.Context())
	defer lifetimeCancel()

	c := newWatchdogTestCoordinator(t, 5)
	c.lifetime = lifetimeCtx
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "lifetime test"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), sessionID) })

	key := watchdogKey{coord: c, sessionID: sessionID}
	swarmWatchdogs.mu.Lock()
	entry := swarmWatchdogs.entries[key]
	swarmWatchdogs.mu.Unlock()
	require.NotNil(t, entry)

	lifetimeCancel()

	select {
	case <-entry.done:
	case <-time.After(5 * time.Second):
		t.Fatal("expected watchdog goroutine to stop when lifetime context cancels")
	}
	require.False(t, swarmWatchdogs.isRunning(key))
}

func TestSwarmWatchdogNonSwarmAndNilSafe(t *testing.T) {
	sessionID := "watchdog-nonswarm-" + t.Name()
	c := newWatchdogTestCoordinator(t, 1)

	id, canceled := startBlockingBackgroundRun(t, sessionID, "plain: worker")
	setRunLastProgress(t, id, time.Now().Add(-30*time.Minute))

	c.startSwarmWatchdog(sessionID)
	require.False(t, swarmWatchdogs.isRunning(watchdogKey{coord: c, sessionID: sessionID}))
	require.False(t, c.watchdogTick(sessionID))
	require.Empty(t, c.swarmStallBlock(sessionID))
	c.stopSwarmWatchdog(sessionID)

	select {
	case <-canceled:
		t.Fatal("non-swarm worker must never be cancelled by watchdog")
	default:
	}

	// Nil coordinator must never panic.
	var nilCoord *coordinator
	nilCoord.startSwarmWatchdog(sessionID)
	require.False(t, nilCoord.watchdogTick(sessionID))
	require.Empty(t, nilCoord.swarmStallBlock(sessionID))
	nilCoord.stopSwarmWatchdog(sessionID)
}

func TestSwarmWatchdogGivesToolCallsMoreRoom(t *testing.T) {
	sessionID := "watchdog-intool-" + t.Name()
	c := newWatchdogTestCoordinator(t, 1)
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "build feature"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), sessionID) })

	id, canceled := startBlockingBackgroundRun(t, sessionID, "backend: build")
	run, ok := sharedBackgroundRuns.get(id, sessionID)
	require.True(t, ok)
	ctx := context.WithValue(t.Context(), backgroundRunKey{}, run)

	// Inside a tool call, 2 minutes without progress is within 3x the limit.
	backgroundToolStarted(ctx)
	setRunLastProgress(t, id, time.Now().Add(-2*time.Minute))
	require.True(t, c.watchdogTick(sessionID))
	require.False(t, run.cancelled, "a worker inside a tool call keeps running")

	// Once the step finishes, the plain limit applies again.
	backgroundStepFinished(ctx)
	require.Zero(t, run.activeTools.Load())
	setRunLastProgress(t, id, time.Now().Add(-2*time.Minute))
	require.True(t, c.watchdogTick(sessionID))
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("expected the stalled worker to be cancelled")
	}
}

func TestBackgroundProgressHelpersAreSafeOutsideRuns(t *testing.T) {
	t.Parallel()

	touchBackgroundRun(t.Context())
	backgroundToolStarted(t.Context())
	backgroundToolFinished(t.Context())
	backgroundStepFinished(t.Context())
	require.Nil(t, backgroundRunFrom(t.Context()))

	run := &backgroundRun{}
	ctx := context.WithValue(t.Context(), backgroundRunKey{}, run)
	backgroundToolFinished(ctx)
	require.Zero(t, run.activeTools.Load(), "an unmatched finish never goes negative")
	require.False(t, run.progressAt().IsZero())
}
