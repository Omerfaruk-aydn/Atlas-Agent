package agent

import (
	"context"
	"strings"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
)

// modeSwitchConfirmTurns is how many consecutive turns must point to a
// different mode on a non-strong (or agent-pinned) signal before the router
// switches away from the active mode.
const modeSwitchConfirmTurns = 2

type sessionModeState struct {
	activeMode     string
	pinnedByAgent  bool
	pendingMode    string
	pendingCount   int
	overlayPending bool
	revision       uint64
}

// autoModeRouter tracks the active specialty mode per session with hysteresis
// so follow-up turns stay sticky and do not thrash the provider prompt cache
// on weak or ambiguous prompts. It is safe for concurrent use.
type autoModeRouter struct {
	mu          sync.Mutex
	sessions    map[string]*sessionModeState
	lastSession string
}

func newAutoModeRouter() *autoModeRouter {
	return &autoModeRouter{
		sessions: make(map[string]*sessionModeState),
	}
}

// Select evaluates prompt against catalog for sessionID and returns the active
// mode name, whether the mode changed on this turn, a short reason, and the
// routing score (0 when no candidate matched).
func (r *autoModeRouter) Select(sessionID, prompt string, catalog []*subagents.Subagent, available []string) (string, bool, string, int) {
	res, ok := subagents.AutoRoute(catalog, prompt, available)

	r.mu.Lock()
	defer r.mu.Unlock()

	st := r.ensureLocked(sessionID)
	st.overlayPending = false
	if sessionID != "" {
		r.lastSession = sessionID
	}

	if !ok {
		st.pendingMode = ""
		st.pendingCount = 0
		if st.activeMode == "" {
			return "", false, "no clear mode match", 0
		}
		return st.activeMode, false, "low confidence; keeping " + st.activeMode, 0
	}

	cand := res.Name
	strong := res.Score >= subagents.AutoStrongScore

	if strings.EqualFold(st.activeMode, cand) {
		st.pendingMode = ""
		st.pendingCount = 0
		return st.activeMode, false, "staying in " + st.activeMode, res.Score
	}

	if st.activeMode == "" {
		st.activeMode = cand
		st.pinnedByAgent = false
		st.pendingMode = ""
		st.pendingCount = 0
		st.revision++
		return cand, true, res.Reason, res.Score
	}

	// Hysteresis: a strong task-type shift switches immediately unless the
	// agent explicitly pinned the current mode; keyword-only or pinned shifts
	// require consecutive confirmation turns.
	if strong && !st.pinnedByAgent {
		st.activeMode = cand
		st.pendingMode = ""
		st.pendingCount = 0
		st.revision++
		return cand, true, res.Reason, res.Score
	}

	if strings.EqualFold(st.pendingMode, cand) {
		st.pendingCount++
	} else {
		st.pendingMode = cand
		st.pendingCount = 1
	}

	if st.pendingCount >= modeSwitchConfirmTurns {
		st.activeMode = cand
		st.pinnedByAgent = false
		st.pendingMode = ""
		st.pendingCount = 0
		st.revision++
		return cand, true, "confirmed switch: " + res.Reason, res.Score
	}

	return st.activeMode, false, "hysteresis: keeping " + st.activeMode + " (pending " + cand + ")", res.Score
}

// Use explicitly pins sessionID to mode (for example via mode_switch).
func (r *autoModeRouter) Use(sessionID, mode string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	st := r.ensureLocked(sessionID)
	if sessionID != "" {
		r.lastSession = sessionID
	}
	changed := !strings.EqualFold(st.activeMode, mode)
	st.activeMode = mode
	st.pinnedByAgent = true
	st.pendingMode = ""
	st.pendingCount = 0
	st.overlayPending = mode != ""
	if changed {
		st.revision++
	}
	return changed
}

// Clear removes the active mode for sessionID, returning to the ordinary coder
// prompt.
func (r *autoModeRouter) Clear(sessionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	st := r.sessions[sessionID]
	if st == nil {
		return false
	}
	changed := st.activeMode != ""
	st.activeMode = ""
	st.pinnedByAgent = false
	st.pendingMode = ""
	st.pendingCount = 0
	st.overlayPending = false
	if changed {
		st.revision++
	}
	return changed
}

// Revision returns a monotonically increasing counter for sessionID that
// advances only when the session's active mode actually changes.
func (r *autoModeRouter) Revision(sessionID string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := sessionID
	if key == "" {
		key = r.lastSession
	}
	if st := r.sessions[key]; st != nil {
		return st.revision
	}
	return 0
}

// Active returns the currently active mode name for sessionID, or the most
// recently updated session when sessionID is empty.
func (r *autoModeRouter) Active(sessionID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := sessionID
	if key == "" {
		key = r.lastSession
	}
	if st := r.sessions[key]; st != nil {
		return st.activeMode
	}
	return ""
}

// OverlayMode returns the mode name when it was switched mid-turn and has not
// yet been folded into the next turn's static system prompt.
func (r *autoModeRouter) OverlayMode(sessionID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()

	if st := r.sessions[sessionID]; st != nil && st.overlayPending {
		return st.activeMode
	}
	return ""
}

// Forget drops all mode state for sessionID.
func (r *autoModeRouter) Forget(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, sessionID)
	if r.lastSession == sessionID {
		r.lastSession = ""
	}
}

func (r *autoModeRouter) ensureLocked(sessionID string) *sessionModeState {
	st := r.sessions[sessionID]
	if st == nil {
		st = &sessionModeState{}
		r.sessions[sessionID] = st
	}
	return st
}

type modeSessionKey struct{}

// withModeSessionID attaches sessionID to ctx so sessionModeFromContext can
// resolve the active auto-selected mode for that specific session.
func withModeSessionID(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, modeSessionKey{}, sessionID)
}

func modeSessionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(modeSessionKey{}).(string); ok {
		return id
	}
	return ""
}
