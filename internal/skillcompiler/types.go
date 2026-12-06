// Package skillcompiler records user browser, desktop, and terminal flows,
// compiles them into parametric deterministic workflows plus SKILL.md files,
// replays them without LLM tokens, and self-heals drifted selectors.
package skillcompiler

import (
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workflows"
)

// SourceKind identifies which surface produced a recorded event or workflow.
type SourceKind string

const (
	SourceBrowser  SourceKind = "browser"
	SourceDesktop  SourceKind = "desktop"
	SourceTerminal SourceKind = "terminal"
	SourceMixed    SourceKind = "mixed"
)

// EventKind identifies a raw interaction captured during a recording session.
type EventKind string

const (
	EventNavigate        EventKind = "navigate"
	EventClick           EventKind = "click"
	EventInput           EventKind = "input"
	EventKeydown         EventKind = "keydown"
	EventSelect          EventKind = "select"
	EventSubmit          EventKind = "submit"
	EventHover           EventKind = "hover"
	EventMouseMove       EventKind = "mousemove"
	EventMouseOver       EventKind = "mouseover"
	EventScroll          EventKind = "scroll"
	EventFocus           EventKind = "focus"
	EventBlur            EventKind = "blur"
	EventDesktopClick    EventKind = "desktop_click"
	EventDesktopInvoke   EventKind = "desktop_invoke"
	EventDesktopSetValue EventKind = "desktop_set_value"
	EventDesktopKey      EventKind = "desktop_key"
	EventTerminalCommand EventKind = "terminal_command"
)

// SelectorChain stores an ordered fallback chain of DOM selectors for a single
// browser element. Resolution tries the most resilient identifiers first.
type SelectorChain struct {
	TestID         string `json:"test_id,omitempty"`
	Role           string `json:"role,omitempty"`
	AccessibleName string `json:"accessible_name,omitempty"`
	AriaLabel      string `json:"aria_label,omitempty"`
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	Text           string `json:"text,omitempty"`
	CSS            string `json:"css,omitempty"`
	Tag            string `json:"tag,omitempty"`
	InputType      string `json:"input_type,omitempty"`
	Placeholder    string `json:"placeholder,omitempty"`
}

// IsEmpty reports whether the selector chain has no usable locator fields.
func (s SelectorChain) IsEmpty() bool {
	return s.TestID == "" &&
		s.Role == "" &&
		s.AccessibleName == "" &&
		s.AriaLabel == "" &&
		s.ID == "" &&
		s.Name == "" &&
		s.Text == "" &&
		s.CSS == ""
}

// PrimaryLabel returns the best human-readable label for naming parameters
// and step intents.
func (s SelectorChain) PrimaryLabel() string {
	for _, candidate := range []string{
		s.AccessibleName,
		s.AriaLabel,
		s.Placeholder,
		s.Name,
		s.TestID,
		s.ID,
		s.Text,
		s.CSS,
	} {
		if candidate != "" {
			return candidate
		}
	}
	return s.Tag
}

// DesktopTarget identifies a Windows UI Automation element using stable
// window and element attributes rather than raw screen coordinates.
type DesktopTarget struct {
	Application  string `json:"application,omitempty"`
	WindowTitle  string `json:"window_title,omitempty"`
	AutomationID string `json:"automation_id,omitempty"`
	Role         string `json:"role,omitempty"`
	Name         string `json:"name,omitempty"`
	ElementPath  string `json:"element_path,omitempty"`
}

// IsEmpty reports whether the desktop target has no usable locator fields.
func (d *DesktopTarget) IsEmpty() bool {
	if d == nil {
		return true
	}
	return d.AutomationID == "" && d.Name == "" && d.ElementPath == "" && d.Role == ""
}

// RecordedEvent is a single timestamped event persisted during a recording.
type RecordedEvent struct {
	Seq        int            `json:"seq"`
	Timestamp  time.Time      `json:"timestamp"`
	Source     SourceKind     `json:"source"`
	Kind       EventKind      `json:"kind"`
	URL        string         `json:"url,omitempty"`
	Title      string         `json:"title,omitempty"`
	Selector   SelectorChain  `json:"selector,omitempty"`
	Desktop    *DesktopTarget `json:"desktop,omitempty"`
	Value      string         `json:"value,omitempty"`
	Key        string         `json:"key,omitempty"`
	Command    string         `json:"command,omitempty"`
	WorkingDir string         `json:"working_dir,omitempty"`
	ExitCode   int            `json:"exit_code,omitempty"`
	Sensitive  bool           `json:"sensitive,omitempty"`
}

// Recording is a persisted raw event log captured under .atlas/skill-compiler.
type Recording struct {
	ID        string          `json:"id"`
	Name      string          `json:"name,omitempty"`
	Source    SourceKind      `json:"source"`
	SessionID string          `json:"session_id,omitempty"`
	StartURL  string          `json:"start_url,omitempty"`
	StartedAt time.Time       `json:"started_at"`
	StoppedAt time.Time       `json:"stopped_at,omitempty"`
	Events    []RecordedEvent `json:"events"`
}

// VaultRef binds a sensitive step to an Atlas vault credential instead of
// storing any raw password or secret value on disk.
type VaultRef struct {
	Reference    string `json:"reference"`
	CredentialID string `json:"credential_id"`
	Origin       string `json:"origin,omitempty"`
	FieldHint    string `json:"field_hint,omitempty"`
	ParamName    string `json:"param_name,omitempty"`
}

// Assertion verifies deterministic page or desktop state during replay.
type Assertion struct {
	Kind      string         `json:"kind"`
	Expected  string         `json:"expected,omitempty"`
	Selector  SelectorChain  `json:"selector,omitempty"`
	Desktop   *DesktopTarget `json:"desktop,omitempty"`
	TimeoutMS int            `json:"timeout_ms,omitempty"`
}

// WorkflowStep is one deterministic replay step in a compiled workflow.
type WorkflowStep struct {
	ID        string         `json:"id"`
	Source    SourceKind     `json:"source"`
	Action    string         `json:"action"`
	Intent    string         `json:"intent"`
	URL       string         `json:"url,omitempty"`
	Selector  SelectorChain  `json:"selector,omitempty"`
	Desktop   *DesktopTarget `json:"desktop,omitempty"`
	Value     string         `json:"value,omitempty"`
	Key       string         `json:"key,omitempty"`
	Command   string         `json:"command,omitempty"`
	VaultRef  *VaultRef      `json:"vault_ref,omitempty"`
	Assert    *Assertion     `json:"assert,omitempty"`
	TimeoutMS int            `json:"timeout_ms,omitempty"`
}

// StepChange describes one self-healing mutation made to a step.
type StepChange struct {
	StepID string `json:"step_id"`
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
	Reason string `json:"reason,omitempty"`
}

// VersionDiff records the exact diff produced when a drifted step is repaired.
type VersionDiff struct {
	WorkflowID  string       `json:"workflow_id"`
	FromVersion int          `json:"from_version"`
	ToVersion   int          `json:"to_version"`
	RepairedAt  time.Time    `json:"repaired_at"`
	Changes     []StepChange `json:"changes"`
}

// CompiledWorkflow is a parametric, deterministic workflow compiled from a
// recorded user flow. Its parameter schema reuses internal/workflows.Parameter
// and pairs with a valid workflows.Recipe plus a generated SKILL.md.
type CompiledWorkflow struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Version     int                   `json:"version"`
	Source      SourceKind            `json:"source"`
	RecordingID string                `json:"recording_id,omitempty"`
	CreatedAt   time.Time             `json:"created_at"`
	UpdatedAt   time.Time             `json:"updated_at"`
	Parameters  []workflows.Parameter `json:"parameters,omitempty"`
	VaultRefs   []VaultRef            `json:"vault_refs,omitempty"`
	Steps       []WorkflowStep        `json:"steps"`
	RecipePath  string                `json:"recipe_path,omitempty"`
	SkillPath   string                `json:"skill_path,omitempty"`
}
