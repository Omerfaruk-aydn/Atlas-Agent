package sage

import (
	"slices"
	"strings"
	"sync"
)

// Result is the outcome of selecting personas for a turn.
type Result struct {
	// Enabled reports whether Sage is effectively on for the session.
	Enabled bool
	// Personas are the active personas in prompt order.
	Personas []*Persona
	// Matches carries the score and reasons for each active persona.
	Matches []Match
	// Changed reports whether the active persona set changed on this call.
	Changed bool
	// Reason names what drove the selection (a persona, "pinned", "fallback", "off").
	Reason string
}

// State is the externally visible status of Sage for a session.
type State struct {
	Enabled  bool     `json:"enabled"`
	Active   []string `json:"active"`
	Pinned   []string `json:"pinned,omitempty"`
	Override *bool    `json:"override,omitempty"`
	Revision uint64   `json:"revision"`
	Reason   string   `json:"reason,omitempty"`
}

type sessionState struct {
	// override is a per-session on/off set by the agent tool. Nil follows
	// the configured settings.
	override *bool
	// pinned carries session-only persona pins set by the agent tool.
	pinned   []string
	active   []string
	reason   string
	revision uint64
}

// Router keeps per-session Sage selection state. It is safe for concurrent use.
type Router struct {
	mu       sync.Mutex
	sessions map[string]*sessionState
	last     string
}

// NewRouter creates an empty router.
func NewRouter() *Router {
	return &Router{sessions: make(map[string]*sessionState)}
}

func (r *Router) ensureLocked(sessionID string) *sessionState {
	if r.sessions == nil {
		r.sessions = make(map[string]*sessionState)
	}
	st := r.sessions[sessionID]
	if st == nil {
		st = &sessionState{}
		r.sessions[sessionID] = st
	}
	if sessionID != "" {
		r.last = sessionID
	}
	return st
}

// Select resolves the session's effective Sage state and active personas for
// input. The active set is stored for status reporting and mid-turn updates.
func (r *Router) Select(sessionID string, personas []*Persona, in Input, settings Settings) Result {
	settings = settings.Normalized()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.ensureLocked(sessionID)

	enabled := settings.Enabled
	if st.override != nil {
		enabled = *st.override
	}
	if !enabled {
		changed := len(st.active) > 0
		if changed {
			st.active = nil
			st.revision++
		}
		st.reason = "off"
		return Result{Enabled: false, Changed: changed, Reason: "off"}
	}

	effective := settings
	effective.PinnedPersonas = normalizeNames(append(slices.Clone(settings.PinnedPersonas), st.pinned...))
	matches := Detect(personas, in, effective)
	names := make([]string, 0, len(matches))
	selected := make([]*Persona, 0, len(matches))
	reason := "matched"
	for _, m := range matches {
		names = append(names, m.Persona.Name)
		selected = append(selected, m.Persona)
		if len(m.Reasons) > 0 {
			if slices.Contains(m.Reasons, "pinned") {
				reason = "pinned"
			} else if slices.Contains(m.Reasons, "fallback") {
				if reason == "matched" {
					reason = "fallback"
				}
			} else if reason == "matched" {
				reason = m.Persona.Name
			}
		}
	}
	changed := !slices.Equal(st.active, names)
	if changed {
		st.active = names
		st.revision++
	}
	st.reason = reason
	return Result{
		Enabled:  true,
		Personas: selected,
		Matches:  matches,
		Changed:  changed,
		Reason:   reason,
	}
}

// SetOverride turns Sage on or off for sessionID only. Nil removes the
// override so the configured default applies again. Reports whether the
// override changed.
func (r *Router) SetOverride(sessionID string, enabled *bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.ensureLocked(sessionID)
	before := st.override
	same := (before == nil && enabled == nil) || (before != nil && enabled != nil && *before == *enabled)
	st.override = enabled
	if !same {
		st.revision++
	}
	return !same
}

// Override returns the session's on/off override, or nil.
func (r *Router) Override(sessionID string) *bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.sessions[sessionID]; st != nil && st.override != nil {
		v := *st.override
		return &v
	}
	return nil
}

// SetPinned replaces the session-only persona pins.
func (r *Router) SetPinned(sessionID string, names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.ensureLocked(sessionID)
	clean := normalizeNames(names)
	if slices.Equal(st.pinned, clean) {
		return
	}
	st.pinned = clean
	st.revision++
}

// Pinned returns the session-only persona pins.
func (r *Router) Pinned(sessionID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.sessions[sessionID]; st != nil {
		return slices.Clone(st.pinned)
	}
	return nil
}

// Active returns the last selected persona names for sessionID.
func (r *Router) Active(sessionID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sessionID == "" {
		sessionID = r.last
	}
	if st := r.sessions[sessionID]; st != nil {
		return slices.Clone(st.active)
	}
	return nil
}

// Revision returns a counter that advances when the session's effective
// persona set, override or pins change.
func (r *Router) Revision(sessionID string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.sessions[sessionID]; st != nil {
		return st.revision
	}
	return 0
}

// State reports the session's current Sage status.
func (r *Router) State(sessionID string, settings Settings) State {
	settings = settings.Normalized()
	r.mu.Lock()
	defer r.mu.Unlock()
	if sessionID == "" {
		sessionID = r.last
	}
	st := r.sessions[sessionID]
	if st == nil {
		st = &sessionState{}
	}
	enabled := settings.Enabled
	if st.override != nil {
		enabled = *st.override
	}
	pinned := normalizeNames(append(slices.Clone(settings.PinnedPersonas), st.pinned...))
	var override *bool
	if st.override != nil {
		v := *st.override
		override = &v
	}
	reason := st.reason
	if reason == "" {
		if enabled {
			reason = "ready"
		} else {
			reason = "off"
		}
	}
	return State{
		Enabled:  enabled,
		Active:   slices.Clone(st.active),
		Pinned:   pinned,
		Override: override,
		Revision: st.revision,
		Reason:   reason,
	}
}

// Clear forgets all runtime state for sessionID.
func (r *Router) Clear(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, sessionID)
	if r.last == sessionID {
		r.last = ""
	}
}

// Describe renders a compact human summary such as "design, security" or "off".
func Describe(state State) string {
	if !state.Enabled {
		return "off"
	}
	if len(state.Active) == 0 {
		return "on"
	}
	return strings.Join(state.Active, ", ")
}
