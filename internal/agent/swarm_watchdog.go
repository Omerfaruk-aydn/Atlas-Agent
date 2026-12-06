package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	// defaultSwarmWatchdogInterval is how often the watchdog checks running
	// swarm workers for stalled progress.
	defaultSwarmWatchdogInterval = 30 * time.Second
	// defaultSwarmStallMinutes is used when Options.Swarm.StallMinutes is 0.
	defaultSwarmStallMinutes = 10
	// swarmToolStallFactor multiplies the stall limit while a worker is
	// inside a tool call.
	swarmToolStallFactor = 3
	// maxStallNoteShows bounds how many coordinator steps see each stall note.
	maxStallNoteShows = 3
	// swarmWatchdogSenderID is the synthetic team-board sender for stall
	// notices. It is 8 characters so teams.Registry preserves it verbatim as
	// the display name without registering a roster member, and because it
	// differs from the lead's session ID, @lead mentions wake the lead's
	// doorbell.
	swarmWatchdogSenderID = "watchdog"
)

var (
	// swarmWatchdogInterval and swarmWatchdogNow are injectable for tests.
	swarmWatchdogInterval = defaultSwarmWatchdogInterval
	swarmWatchdogNow      = time.Now
)

// watchdogKey scopes watchdog state to one coordinator and session.
type watchdogKey struct {
	coord     *coordinator
	sessionID string
}

// swarmWatchdog tracks one session's running watchdog goroutine.
type swarmWatchdog struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// stalledWorker records a worker cancelled by the watchdog until its note
// has been shown to the coordinator enough times or the swarm stops.
type stalledWorker struct {
	id      string
	label   string
	minutes int
	shown   int
}

// swarmWatchdogManager coordinates active watchdogs and pending stall notes.
type swarmWatchdogManager struct {
	mu      sync.Mutex
	entries map[watchdogKey]*swarmWatchdog
	stalls  map[watchdogKey][]*stalledWorker
}

var swarmWatchdogs = &swarmWatchdogManager{
	entries: make(map[watchdogKey]*swarmWatchdog),
	stalls:  make(map[watchdogKey][]*stalledWorker),
}

// runningBackgroundRun is a read-only snapshot of a still-running background
// worker used by the stall watchdog.
type runningBackgroundRun struct {
	id           string
	label        string
	kind         string
	started      time.Time
	lastProgress time.Time
	inTool       bool
}

// runningForSession returns snapshots of sessionID's still-running,
// non-cancelled background runs, oldest first.
func (b *backgroundRuns) runningForSession(sessionID string) []runningBackgroundRun {
	if b == nil || sessionID == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	runs := b.sessionRuns(sessionID)
	var out []runningBackgroundRun
	for _, run := range runs {
		if finished(run) || run.cancelled {
			continue
		}
		out = append(out, runningBackgroundRun{
			id:           run.id,
			label:        run.label,
			kind:         run.kind,
			started:      run.started,
			lastProgress: run.progressAt(),
			inTool:       run.activeTools.Load() > 0,
		})
	}
	return out
}

// swarmStallLimit returns the configured stall threshold, or 0 when the
// watchdog is disabled (StallMinutes < 0).
func (c *coordinator) swarmStallLimit() time.Duration {
	if c == nil {
		return 0
	}
	mins := c.swarmOptions().StallMinutes
	if mins < 0 {
		return 0
	}
	if mins == 0 {
		mins = defaultSwarmStallMinutes
	}
	return time.Duration(mins) * time.Minute
}

// startSwarmWatchdog starts watching sessionID's workers. Calling it again
// for the same active session is a no-op.
func (c *coordinator) startSwarmWatchdog(sessionID string) {
	if c == nil || sessionID == "" || !c.isSwarmSession(sessionID) {
		return
	}
	if c.swarmStallLimit() <= 0 {
		return
	}

	key := watchdogKey{coord: c, sessionID: sessionID}
	interval := swarmWatchdogInterval
	if interval <= 0 {
		interval = defaultSwarmWatchdogInterval
	}

	parent := c.lifetime
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	entry := &swarmWatchdog{
		cancel: cancel,
		done:   make(chan struct{}),
	}

	swarmWatchdogs.mu.Lock()
	if _, exists := swarmWatchdogs.entries[key]; exists {
		swarmWatchdogs.mu.Unlock()
		cancel()
		return
	}
	swarmWatchdogs.entries[key] = entry
	swarmWatchdogs.mu.Unlock()

	go func() {
		defer close(entry.done)
		defer cancel()
		defer swarmWatchdogs.removeIfCurrent(key, entry)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !c.watchdogTick(sessionID) {
					return
				}
			}
		}
	}()
}

// stopSwarmWatchdog stops watching sessionID's workers and clears any
// recorded stall notes for the session.
func (c *coordinator) stopSwarmWatchdog(sessionID string) {
	if c == nil || sessionID == "" {
		return
	}
	key := watchdogKey{coord: c, sessionID: sessionID}

	swarmWatchdogs.mu.Lock()
	entry := swarmWatchdogs.entries[key]
	delete(swarmWatchdogs.entries, key)
	delete(swarmWatchdogs.stalls, key)
	swarmWatchdogs.mu.Unlock()

	if entry != nil {
		entry.cancel()
		<-entry.done
	}
}

// watchdogTick checks sessionID's running workers once, cancelling any that
// exceeded the stall threshold. It returns false when the watchdog should
// stop running (swarm ended or watchdog disabled).
func (c *coordinator) watchdogTick(sessionID string) bool {
	if c == nil || sessionID == "" || !c.isSwarmSession(sessionID) {
		return false
	}
	limit := c.swarmStallLimit()
	if limit <= 0 {
		return false
	}

	now := swarmWatchdogNow()
	running := sharedBackgroundRuns.runningForSession(sessionID)
	for _, r := range running {
		last := r.lastProgress
		if last.IsZero() {
			last = r.started
		}
		if last.IsZero() {
			continue
		}
		stalledFor := now.Sub(last)
		allowed := limit
		if r.inTool {
			// A single tool call (a long build or test run, a board wait)
			// shows no progress while it runs; give it more room.
			allowed = limit * swarmToolStallFactor
		}
		if stalledFor <= allowed {
			continue
		}

		run, ok := sharedBackgroundRuns.get(r.id, sessionID)
		if !ok || finished(run) {
			continue
		}
		sharedBackgroundRuns.markCancelled(run)
		run.cancel()

		minutes := int(stalledFor / time.Minute)
		note := &stalledWorker{
			id:      r.id,
			label:   r.label,
			minutes: minutes,
		}
		swarmWatchdogs.recordStall(watchdogKey{coord: c, sessionID: sessionID}, note)

		slog.Warn(
			"Cancelled stalled swarm worker",
			"session_id", sessionID,
			"run_id", r.id,
			"label", r.label,
			"stalled_minutes", minutes,
		)

		if c.teams != nil {
			if teamID := c.teams.TeamFor(sessionID); teamID != "" {
				msg := fmt.Sprintf(
					"@lead [stall] worker %s made no progress for %d min and was cancelled. Reassign a narrower slice or drop it.",
					formatStalledWorker(r.label, r.id),
					minutes,
				)
				c.teams.Send(teamID, swarmWatchdogSenderID, msg)
			}
		}
	}
	return true
}

// swarmStallBlock is the coordinator's per-step stalled-workers note, or "".
// Each stall is shown at most maxStallNoteShows times so the prompt block
// does not grow unboundedly.
func (c *coordinator) swarmStallBlock(sessionID string) string {
	if c == nil || sessionID == "" || !c.isSwarmSession(sessionID) {
		return ""
	}
	key := watchdogKey{coord: c, sessionID: sessionID}

	swarmWatchdogs.mu.Lock()
	defer swarmWatchdogs.mu.Unlock()

	notes := swarmWatchdogs.stalls[key]
	if len(notes) == 0 {
		return ""
	}

	var lines []string
	var remaining []*stalledWorker
	for _, n := range notes {
		if n.shown >= maxStallNoteShows {
			continue
		}
		lines = append(lines, fmt.Sprintf(
			"Stalled and cancelled: %s after %d min without progress. Reassign a narrower slice, retry on another specialist, or drop it.",
			formatStalledWorker(n.label, n.id),
			n.minutes,
		))
		n.shown++
		if n.shown < maxStallNoteShows {
			remaining = append(remaining, n)
		}
	}

	if len(remaining) == 0 {
		delete(swarmWatchdogs.stalls, key)
	} else {
		swarmWatchdogs.stalls[key] = remaining
	}
	return strings.Join(lines, "\n")
}

func (m *swarmWatchdogManager) removeIfCurrent(key watchdogKey, entry *swarmWatchdog) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[key] == entry {
		delete(m.entries, key)
	}
}

func (m *swarmWatchdogManager) recordStall(key watchdogKey, note *stalledWorker) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stalls[key] = append(m.stalls[key], note)
}

func (m *swarmWatchdogManager) isRunning(key watchdogKey) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.entries[key]
	return ok
}

func formatStalledWorker(label, id string) string {
	if label == "" {
		return id
	}
	return fmt.Sprintf("%s (%s)", label, id)
}
