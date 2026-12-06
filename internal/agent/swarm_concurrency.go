package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// Adaptive swarm worker limit (Options.Swarm.MaxWorkers). Too many parallel
// workers hit provider rate limits; too few waste wall-clock time. The limit
// starts at swarmStartWorkers, drops when a worker fails with a rate-limit
// style error and grows after a streak of successes.

const (
	swarmStartWorkers = 4
	swarmMinWorkers   = 2
	swarmMaxWorkers   = 8
	swarmGrowthStreak = 3
	swarmFixedMinimum = 1
	swarmLoweredNote  = " Lowered after a rate limit."
)

// swarmPressureMarkers are the lower-case fragments that mark a failure as
// rate limiting, quota or overload.
var swarmPressureMarkers = []string{
	"429",
	"rate limit",
	"too many requests",
	"quota",
	"overloaded",
	"resource exhausted",
	"insufficient_credits",
	"capacity",
}

// swarmLimitState is the adaptive state of one swarm session.
type swarmLimitState struct {
	startedAt time.Time
	limit     int
	streak    int
	counted   map[string]bool
	// lowered is true when the last change was a decrease.
	lowered bool
}

var (
	swarmLimitMu     sync.Mutex
	swarmLimitStates = map[string]*swarmLimitState{}
)

// resetSwarmConcurrency forgets the adaptive state of a session.
func resetSwarmConcurrency(sessionID string) {
	swarmLimitMu.Lock()
	defer swarmLimitMu.Unlock()
	delete(swarmLimitStates, sessionID)
}

// fixedSwarmWorkers returns the configured fixed limit, clamped to [1, 8],
// and whether one is set.
func fixedSwarmWorkers(opts config.SwarmOptions) (int, bool) {
	if opts.MaxWorkers <= 0 {
		return 0, false
	}
	return min(max(opts.MaxWorkers, swarmFixedMinimum), swarmMaxWorkers), true
}

// looksLikeRateLimit reports whether text reads like a rate-limit, quota or
// overload failure.
func looksLikeRateLimit(text string) bool {
	text = strings.ToLower(text)
	for _, marker := range swarmPressureMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// swarmFallbackNote returns the "Retried on ... after ..." note of a worker
// answer, from its metadata or the first line of its text, or "".
func swarmFallbackNote(resp fantasy.ToolResponse) string {
	if resp.Metadata != "" {
		var meta AgentResponseMetadata
		if json.Unmarshal([]byte(resp.Metadata), &meta) == nil && meta.Fallback != "" {
			return meta.Fallback
		}
	}
	if first, _, _ := strings.Cut(resp.Content, "\n"); strings.HasPrefix(first, "Retried on ") {
		return first
	}
	return ""
}

// swarmRunOutcome classifies a finished run for the adaptive limit.
type swarmRunOutcome int

const (
	outcomeIgnored swarmRunOutcome = iota
	outcomeSuccess
	outcomePressure
	outcomeOtherFailure
)

// classifyRun must be called with the registry lock held.
func classifyRun(run *backgroundRun) swarmRunOutcome {
	if run.cancelled || errors.Is(run.err, context.Canceled) {
		return outcomeIgnored
	}
	if run.err == nil && !run.response.IsError {
		// A worker rescued by the automatic model fallback still tells of
		// provider pressure when the first model was rate limited.
		if looksLikeRateLimit(swarmFallbackNote(run.response)) {
			return outcomePressure
		}
		return outcomeSuccess
	}
	var text string
	if run.err != nil {
		text = run.err.Error()
	}
	if run.response.IsError {
		text += " " + run.response.Content
	}
	if looksLikeRateLimit(text) {
		return outcomePressure
	}
	return outcomeOtherFailure
}

// swarmLimitStart returns the swarm start time that scopes the adaptive
// state, so a new swarm on the same session starts fresh.
func (c *coordinator) swarmLimitStart(sessionID string) time.Time {
	run, ok := c.swarmRunFor(sessionID)
	if !ok {
		return time.Time{}
	}
	_, startedAt, _ := run.snapshot()
	return startedAt
}

// updateSwarmLimit folds newly finished runs into the session's adaptive
// state and counts its running runs. The caller holds swarmLimitMu.
func (c *coordinator) updateSwarmLimit(sessionID string) (st *swarmLimitState, running, total int) {
	startedAt := c.swarmLimitStart(sessionID)
	st = swarmLimitStates[sessionID]
	if st == nil || !st.startedAt.Equal(startedAt) {
		st = &swarmLimitState{
			startedAt: startedAt,
			limit:     swarmStartWorkers,
			counted:   map[string]bool{},
		}
		swarmLimitStates[sessionID] = st
	}

	b := sharedBackgroundRuns
	b.mu.Lock()
	var fresh []*backgroundRun
	live := map[string]bool{}
	for _, run := range b.sessionRuns(sessionID) {
		total++
		live[run.id] = true
		if !finished(run) {
			running++
			continue
		}
		// Runs of an earlier swarm on this session say nothing about the
		// current one.
		if run.started.Before(startedAt) {
			continue
		}
		if !st.counted[run.id] {
			fresh = append(fresh, run)
		}
	}
	slices.SortStableFunc(fresh, func(x, y *backgroundRun) int {
		if c := x.finished.Compare(y.finished); c != 0 {
			return c
		}
		return cmp.Compare(x.seq, y.seq)
	})
	outcomes := make([]swarmRunOutcome, len(fresh))
	ids := make([]string, len(fresh))
	for i, run := range fresh {
		outcomes[i] = classifyRun(run)
		ids[i] = run.id
	}
	b.mu.Unlock()

	// Forget runs that left the registry so the set cannot grow unbounded.
	for id := range st.counted {
		if !live[id] {
			delete(st.counted, id)
		}
	}
	for i, outcome := range outcomes {
		st.counted[ids[i]] = true
		switch outcome {
		case outcomePressure:
			st.limit = max(st.limit-1, swarmMinWorkers)
			st.streak = 0
			st.lowered = true
		case outcomeSuccess:
			st.streak++
			if st.streak >= swarmGrowthStreak {
				st.streak = 0
				if st.limit < swarmMaxWorkers {
					st.limit++
					st.lowered = false
				}
			}
		case outcomeOtherFailure:
			st.streak = 0
		}
	}
	return st, running, total
}

// swarmLimitAndRunning evaluates the limit and counts running workers.
func (c *coordinator) swarmLimitAndRunning(sessionID string) (limit, running int) {
	fixed, isFixed := fixedSwarmWorkers(c.swarmOptions())
	swarmLimitMu.Lock()
	defer swarmLimitMu.Unlock()
	st, running, _ := c.updateSwarmLimit(sessionID)
	if isFixed {
		return fixed, running
	}
	return st.limit, running
}

// swarmConcurrencyRefusal returns why no new background worker may start now, or "".
func (c *coordinator) swarmConcurrencyRefusal(ctx context.Context, sessionID string) string {
	if c == nil || !c.isSwarmSession(sessionID) {
		return ""
	}
	limit, running := c.swarmLimitAndRunning(sessionID)
	if limit <= 0 || running < limit {
		return ""
	}
	return fmt.Sprintf("%d workers are running and the swarm's worker limit is %d right now (adapts to rate limits). Collect one with agent_result wait=true, then start the next assignment.", running, limit)
}

// swarmWorkerLimit is how many workers may run at once right now (0 = none).
func (c *coordinator) swarmWorkerLimit(sessionID string) int {
	if c == nil || !c.isSwarmSession(sessionID) {
		return 0
	}
	limit, _ := c.swarmLimitAndRunning(sessionID)
	return limit
}

// swarmConcurrencyBlock is the coordinator's per-step worker-limit line, or "".
func (c *coordinator) swarmConcurrencyBlock(sessionID string) string {
	if c == nil || !c.isSwarmSession(sessionID) {
		return ""
	}
	fixed, isFixed := fixedSwarmWorkers(c.swarmOptions())
	swarmLimitMu.Lock()
	st, running, total := c.updateSwarmLimit(sessionID)
	limit, lowered := st.limit, st.lowered
	swarmLimitMu.Unlock()

	if isFixed {
		return fmt.Sprintf("Workers: %d running, limit %d (fixed).", running, fixed)
	}
	if total == 0 && limit == swarmStartWorkers {
		return ""
	}
	line := fmt.Sprintf("Workers: %d running, limit %d (adaptive).", running, limit)
	if lowered {
		line += swarmLoweredNote
	}
	return line
}
