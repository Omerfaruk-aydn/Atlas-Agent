package proto

import "github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"

// SageStatus reports Sage mode's effective state for one session.
type SageStatus struct {
	Enabled        bool     `json:"enabled"`
	Active         []string `json:"active,omitempty"`
	Pinned         []string `json:"pinned,omitempty"`
	Override       *bool    `json:"override,omitempty"`
	Revision       uint64   `json:"revision,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	ConfigEnabled  bool     `json:"config_enabled"`
	EvidenceGates  bool     `json:"evidence_gates"`
	DecisionRecord bool     `json:"decision_record"`
	ReasoningBoost bool     `json:"reasoning_boost"`
}

// SagePersonaView is one persona as the settings UI shows it.
type SagePersonaView struct {
	Name     string   `json:"name"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Triggers []string `json:"triggers,omitempty"`
	Globs    []string `json:"globs,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	Order    int      `json:"order,omitempty"`
	Priority int      `json:"priority,omitempty"`
	Builtin  bool     `json:"builtin,omitempty"`
	Path     string   `json:"path,omitempty"`
	Playbook string   `json:"playbook,omitempty"`
}

// SageOverview is the full Sage page payload: effective settings, per-session
// status and the persona catalog.
type SageOverview struct {
	SessionID string            `json:"session_id,omitempty"`
	Settings  sage.Settings     `json:"settings"`
	Status    SageStatus        `json:"status"`
	Personas  []SagePersonaView `json:"personas"`
}

// SagePersonaInput is the create/update payload for a custom persona.
type SagePersonaInput struct {
	Name     string   `json:"name"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Triggers []string `json:"triggers,omitempty"`
	Globs    []string `json:"globs,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	Order    int      `json:"order,omitempty"`
	Priority int      `json:"priority,omitempty"`
	Playbook string   `json:"playbook"`
	// Scope is "project" (default, .atlas/sage) or "user" (~/.config/atlas/sage).
	Scope string `json:"scope,omitempty"`
}

// SageSettingsPatch is a partial update of the global Sage settings. Nil
// fields are left untouched.
type SageSettingsPatch struct {
	Enabled          *bool     `json:"enabled,omitempty"`
	EvidenceGates    *bool     `json:"evidence_gates,omitempty"`
	DecisionRecord   *bool     `json:"decision_record,omitempty"`
	ReasoningBoost   *bool     `json:"reasoning_boost,omitempty"`
	DisabledPersonas *[]string `json:"disabled_personas,omitempty"`
	PinnedPersonas   *[]string `json:"pinned_personas,omitempty"`
}
