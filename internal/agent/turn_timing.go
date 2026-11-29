package agent

import (
	"log/slog"
	"time"
)

// slowStep is how long a step around the model call may take before it is
// logged.
const slowStep = 250 * time.Millisecond

// stepTimer names the slow work a turn does before and after the model
// answers, which the response time shown to the user does not break down.
type stepTimer struct {
	sessionID string
	last      time.Time
}

func newStepTimer(sessionID string) *stepTimer {
	return &stepTimer{sessionID: sessionID, last: time.Now()}
}

// reset starts a new measurement without logging the time since the last one.
func (t *stepTimer) reset() { t.last = time.Now() }

// mark logs the time since the previous mark when it was slow.
func (t *stepTimer) mark(step string) {
	elapsed := time.Since(t.last)
	t.last = time.Now()
	if elapsed >= slowStep {
		slog.Info("Slow turn step", "session_id", t.sessionID, "step", step, "duration_ms", elapsed.Milliseconds())
	}
}
