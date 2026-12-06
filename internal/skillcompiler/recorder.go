package skillcompiler

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/browser"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
)

//go:embed browser_recorder.js
var browserRecorderScript string

// StartOptions configures a new recording session.
type StartOptions struct {
	ID             string
	Name           string
	Source         SourceKind
	SessionID      string
	BrowserSession browser.Session
	DesktopBackend computer.AutomationBackend
	WindowID       string
	Application    string
	Messages       message.Service
}

// RecorderStatus summarizes the currently active recording, if any.
type RecorderStatus struct {
	Active      bool       `json:"active"`
	RecordingID string     `json:"recording_id,omitempty"`
	Name        string     `json:"name,omitempty"`
	Source      SourceKind `json:"source,omitempty"`
	StartedAt   time.Time  `json:"started_at,omitempty"`
	EventCount  int        `json:"event_count"`
}

type activeRecording struct {
	rec            Recording
	browserSession browser.Session
	cdpScriptID    string
	desktopBackend computer.AutomationBackend
	windowID       string
	application    string
	messages       message.Service
}

// RecorderManager manages starting, capturing, inspecting, and stopping
// browser, desktop, and terminal flow recordings.
type RecorderManager struct {
	store *Store
	now   func() time.Time

	mu     sync.Mutex
	active *activeRecording
}

// NewRecorderManager creates a RecorderManager backed by store.
func NewRecorderManager(store *Store, now func() time.Time) *RecorderManager {
	if now == nil {
		now = time.Now
	}
	return &RecorderManager{
		store: store,
		now:   now,
	}
}

// Start begins a new recording session. Only one recording may be active at a
// time per RecorderManager.
func (m *RecorderManager) Start(ctx context.Context, opts StartOptions) (RecorderStatus, error) {
	if err := ctx.Err(); err != nil {
		return RecorderStatus{}, err
	}
	source := opts.Source
	if source == "" {
		source = SourceBrowser
	}
	switch source {
	case SourceBrowser, SourceDesktop, SourceTerminal, SourceMixed:
	default:
		return RecorderStatus{}, fmt.Errorf("unsupported recording source %q", source)
	}

	id := strings.TrimSpace(opts.ID)
	if id == "" {
		id = fmt.Sprintf("rec-%s", m.now().UTC().Format("20060102-150405"))
	}
	if err := ValidateID(id); err != nil {
		return RecorderStatus{}, err
	}

	m.mu.Lock()
	if m.active != nil {
		existingID := m.active.rec.ID
		m.mu.Unlock()
		return RecorderStatus{}, fmt.Errorf("recording %q is already active; stop it first", existingID)
	}
	if m.store != nil {
		if persisted, err := m.store.LoadActiveRecording(); err == nil && persisted != nil {
			m.mu.Unlock()
			return RecorderStatus{}, fmt.Errorf("recording %q is already active; stop it first", persisted.Recording.ID)
		}
	}
	m.mu.Unlock()

	rec := Recording{
		ID:        id,
		Name:      strings.TrimSpace(opts.Name),
		Source:    source,
		SessionID: strings.TrimSpace(opts.SessionID),
		StartedAt: m.now().UTC(),
		Events:    []RecordedEvent{},
	}

	var cdpScriptID string
	if (source == SourceBrowser || source == SourceMixed) && opts.BrowserSession != nil {
		if currentURL, err := opts.BrowserSession.URL(); err == nil {
			rec.StartURL = currentURL
		}
		if res, err := opts.BrowserSession.RawCDP("Page.addScriptToEvaluateOnNewDocument", map[string]any{
			"source": browserRecorderScript,
		}); err == nil {
			if sid, ok := res["identifier"].(string); ok {
				cdpScriptID = sid
			}
		}
		if _, err := opts.BrowserSession.Eval(browserRecorderScript); err != nil {
			return RecorderStatus{}, fmt.Errorf("inject browser recorder: %w", err)
		}
	}

	ar := &activeRecording{
		rec:            rec,
		browserSession: opts.BrowserSession,
		cdpScriptID:    cdpScriptID,
		desktopBackend: opts.DesktopBackend,
		windowID:       strings.TrimSpace(opts.WindowID),
		application:    strings.TrimSpace(opts.Application),
		messages:       opts.Messages,
	}

	if (source == SourceDesktop || source == SourceMixed) && opts.DesktopBackend != nil && ar.windowID != "" {
		if ev, ok, err := inspectDesktopFocusedEvent(ctx, opts.DesktopBackend, ar.windowID, ar.application, m.now().UTC()); err == nil && ok {
			ev.Seq = 1
			ar.rec.Events = append(ar.rec.Events, ev)
		}
	}

	m.mu.Lock()
	m.active = ar
	m.persistActiveLocked()
	status := m.statusLocked()
	m.mu.Unlock()
	return status, nil
}

// Status returns the current recording state, including live browser event
// count when attached to a browser session.
func (m *RecorderManager) Status() RecorderStatus {
	m.mu.Lock()
	ar := m.active
	if ar == nil {
		m.mu.Unlock()
		if m.store != nil {
			if persisted, err := m.store.LoadActiveRecording(); err == nil && persisted != nil {
				return RecorderStatus{
					Active:      true,
					RecordingID: persisted.Recording.ID,
					Name:        persisted.Recording.Name,
					Source:      persisted.Recording.Source,
					StartedAt:   persisted.Recording.StartedAt,
					EventCount:  len(persisted.Recording.Events),
				}
			}
		}
		return RecorderStatus{Active: false}
	}
	status := m.statusLocked()
	sess := ar.browserSession
	m.mu.Unlock()

	if sess != nil {
		if raw, err := sess.Eval(`(window.__atlasSkillRecorder && window.__atlasSkillRecorder.count) ? window.__atlasSkillRecorder.count() : 0`); err == nil {
			var n int
			if json.Unmarshal([]byte(raw), &n) == nil && n > 0 {
				status.EventCount += n
			}
		}
	}
	return status
}

// RecordEvent appends an observed event to the active recording, stripping any
// raw secret values before they are stored in memory or on disk.
func (m *RecorderManager) RecordEvent(ev RecordedEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return errors.New("no active recording")
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = m.now().UTC()
	}
	if ev.Source == "" {
		ev.Source = m.active.rec.Source
	}
	ev = sanitizeRecordedEvent(ev)
	ev.Seq = len(m.active.rec.Events) + 1
	m.active.rec.Events = append(m.active.rec.Events, ev)
	m.persistActiveLocked()
	return nil
}

// SnapshotDesktop inspects the configured Windows UIA window via the existing
// computer.AutomationBackend and records the currently focused element path.
func (m *RecorderManager) SnapshotDesktop(ctx context.Context) error {
	m.mu.Lock()
	ar := m.active
	m.mu.Unlock()
	if ar == nil {
		return errors.New("no active recording")
	}
	if ar.desktopBackend == nil || ar.windowID == "" {
		return errors.New("desktop recorder backend or window_id is not configured")
	}
	ev, ok, err := inspectDesktopFocusedEvent(ctx, ar.desktopBackend, ar.windowID, ar.application, m.now().UTC())
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return m.RecordEvent(ev)
}

// StopOptions supplies optional runtime dependencies when stopping a recording
// that was hydrated from disk after a tool rebuild or process restart.
type StopOptions struct {
	RecordingID    string
	BrowserSession browser.Session
	Messages       message.Service
}

// Stop finishes the active recording, drains browser/terminal events, persists
// the event log under .atlas/skill-compiler/recordings/, and returns it.
func (m *RecorderManager) Stop(ctx context.Context, recordingID string) (Recording, string, error) {
	return m.StopWithOptions(ctx, StopOptions{RecordingID: recordingID})
}

// StopWithOptions finishes the active recording using any fallback runtime
// dependencies needed when hydrating a persisted recording from disk.
func (m *RecorderManager) StopWithOptions(ctx context.Context, opts StopOptions) (Recording, string, error) {
	recordingID := strings.TrimSpace(opts.RecordingID)
	m.mu.Lock()
	ar := m.active
	if ar == nil && m.store != nil {
		if persisted, err := m.store.LoadActiveRecording(); err == nil && persisted != nil {
			ar = &activeRecording{
				rec:            persisted.Recording,
				browserSession: opts.BrowserSession,
				cdpScriptID:    persisted.CDPScriptID,
				windowID:       persisted.WindowID,
				application:    persisted.Application,
				messages:       opts.Messages,
			}
		}
	}
	if ar == nil {
		m.mu.Unlock()
		return Recording{}, "", errors.New("no active recording")
	}
	if recordingID != "" && recordingID != ar.rec.ID {
		activeID := ar.rec.ID
		m.mu.Unlock()
		return Recording{}, "", fmt.Errorf("active recording is %q, not %q", activeID, recordingID)
	}
	if ar.browserSession == nil && opts.BrowserSession != nil {
		ar.browserSession = opts.BrowserSession
	}
	if ar.messages == nil && opts.Messages != nil {
		ar.messages = opts.Messages
	}
	m.active = nil
	if m.store != nil {
		_ = m.store.ClearActiveRecording()
	}
	m.mu.Unlock()

	ar.rec.StoppedAt = m.now().UTC()

	if ar.browserSession != nil {
		if ar.cdpScriptID != "" {
			_, _ = ar.browserSession.RawCDP("Page.removeScriptToEvaluateOnNewDocument", map[string]any{
				"identifier": ar.cdpScriptID,
			})
		}
		if raw, err := ar.browserSession.Eval(`(window.__atlasSkillRecorder && window.__atlasSkillRecorder.stop) ? window.__atlasSkillRecorder.stop() : "[]"`); err == nil {
			events := decodeBrowserEvents(raw)
			for _, ev := range events {
				ev.Source = SourceBrowser
				ev = sanitizeRecordedEvent(ev)
				ev.Seq = len(ar.rec.Events) + 1
				ar.rec.Events = append(ar.rec.Events, ev)
			}
		}
	}

	if (ar.rec.Source == SourceTerminal || ar.rec.Source == SourceMixed) && ar.messages != nil && ar.rec.SessionID != "" {
		termEvents, err := collectTerminalEvents(ctx, ar.messages, ar.rec.SessionID, ar.rec.StartedAt, ar.rec.StoppedAt)
		if err == nil {
			for _, ev := range termEvents {
				ev = sanitizeRecordedEvent(ev)
				ev.Seq = len(ar.rec.Events) + 1
				ar.rec.Events = append(ar.rec.Events, ev)
			}
		}
	}

	path, err := m.store.SaveRecording(ar.rec)
	if err != nil {
		return Recording{}, "", err
	}
	return ar.rec, path, nil
}

// CleanupSession discards any active recording belonging to sessionID (or any
// active recording when sessionID is empty) and removes its persisted state.
func (m *RecorderManager) CleanupSession(_ context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	m.mu.Lock()
	var ar *activeRecording
	if m.active != nil && (sessionID == "" || m.active.rec.SessionID == sessionID) {
		ar = m.active
		m.active = nil
	}
	var clearDisk bool
	if m.store != nil {
		if ar != nil {
			clearDisk = true
		} else if persisted, err := m.store.LoadActiveRecording(); err == nil && persisted != nil {
			if sessionID == "" || persisted.Recording.SessionID == sessionID {
				clearDisk = true
			}
		}
	}
	m.mu.Unlock()

	if ar != nil && ar.browserSession != nil {
		if ar.cdpScriptID != "" {
			_, _ = ar.browserSession.RawCDP("Page.removeScriptToEvaluateOnNewDocument", map[string]any{
				"identifier": ar.cdpScriptID,
			})
		}
		_, _ = ar.browserSession.Eval(`(window.__atlasSkillRecorder && window.__atlasSkillRecorder.stop) ? window.__atlasSkillRecorder.stop() : "[]"`)
	}
	if clearDisk && m.store != nil {
		return m.store.ClearActiveRecording()
	}
	return nil
}

func (m *RecorderManager) persistActiveLocked() {
	if m.store == nil || m.active == nil {
		return
	}
	_ = m.store.SaveActiveRecording(ActiveRecordingState{
		Recording:   m.active.rec,
		CDPScriptID: m.active.cdpScriptID,
		WindowID:    m.active.windowID,
		Application: m.active.application,
	})
}

func (m *RecorderManager) statusLocked() RecorderStatus {
	if m.active == nil {
		return RecorderStatus{Active: false}
	}
	return RecorderStatus{
		Active:      true,
		RecordingID: m.active.rec.ID,
		Name:        m.active.rec.Name,
		Source:      m.active.rec.Source,
		StartedAt:   m.active.rec.StartedAt,
		EventCount:  len(m.active.rec.Events),
	}
}

func decodeBrowserEvents(raw string) []RecordedEvent {
	var encoded string
	if err := json.Unmarshal([]byte(raw), &encoded); err != nil {
		encoded = raw
	}
	var events []RecordedEvent
	if err := json.Unmarshal([]byte(encoded), &events); err != nil {
		return nil
	}
	return events
}

func sanitizeRecordedEvent(ev RecordedEvent) RecordedEvent {
	if ev.Sensitive || isSensitiveEvent(ev) {
		ev.Sensitive = true
		ev.Value = "[REDACTED_SECRET]"
	}
	return ev
}

type desktopInspectPayload struct {
	WindowID string `json:"window_id"`
	Focused  *struct {
		ID           string `json:"element_id"`
		Name         string `json:"name"`
		Role         string `json:"role"`
		AutomationID string `json:"automation_id"`
		Password     bool   `json:"password"`
		Value        string `json:"value"`
	} `json:"focused_element,omitempty"`
}

func inspectDesktopFocusedEvent(
	ctx context.Context,
	backend computer.AutomationBackend,
	windowID, appName string,
	ts time.Time,
) (RecordedEvent, bool, error) {
	req := computer.AutomationRequest{
		Action:      "inspect",
		WindowID:    windowID,
		MaxElements: 100,
	}
	data, err := backend.Automation(ctx, req)
	if err != nil {
		return RecordedEvent{}, false, fmt.Errorf("inspect desktop window: %w", err)
	}
	var payload desktopInspectPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return RecordedEvent{}, false, fmt.Errorf("decode desktop inspect response: %w", err)
	}
	if payload.Focused == nil {
		return RecordedEvent{}, false, nil
	}
	f := payload.Focused
	target := &DesktopTarget{
		Application:  appName,
		AutomationID: f.AutomationID,
		Role:         f.Role,
		Name:         f.Name,
		ElementPath:  buildDesktopElementPath(appName, f.Role, f.AutomationID, f.Name),
	}
	ev := RecordedEvent{
		Timestamp: ts,
		Source:    SourceDesktop,
		Kind:      EventDesktopInvoke,
		Desktop:   target,
		Sensitive: f.Password,
	}
	if f.Value != "" {
		ev.Kind = EventDesktopSetValue
		if f.Password {
			ev.Value = "[REDACTED_SECRET]"
		} else {
			ev.Value = f.Value
		}
	}
	return sanitizeRecordedEvent(ev), true, nil
}

func buildDesktopElementPath(app, role, automationID, name string) string {
	var parts []string
	if app != "" {
		parts = append(parts, "app:"+app)
	}
	if role != "" {
		parts = append(parts, "role:"+role)
	}
	if automationID != "" {
		parts = append(parts, "aid:"+automationID)
	}
	if name != "" {
		parts = append(parts, "name:"+name)
	}
	return strings.Join(parts, " > ")
}

func collectTerminalEvents(
	ctx context.Context,
	messages message.Service,
	sessionID string,
	startedAt, stoppedAt time.Time,
) ([]RecordedEvent, error) {
	msgs, err := messages.List(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var out []RecordedEvent
	for _, msg := range msgs {
		msgTime := time.Unix(msg.CreatedAt, 0).UTC()
		if !startedAt.IsZero() && msgTime.Before(startedAt.Add(-time.Second)) {
			continue
		}
		if !stoppedAt.IsZero() && msgTime.After(stoppedAt.Add(time.Second)) {
			continue
		}
		for _, part := range msg.Parts {
			sc, ok := part.(message.ShellCommand)
			if !ok {
				continue
			}
			cmd := strings.TrimSpace(sc.Command)
			if cmd == "" {
				continue
			}
			out = append(out, RecordedEvent{
				Timestamp: msgTime,
				Source:    SourceTerminal,
				Kind:      EventTerminalCommand,
				Command:   cmd,
				ExitCode:  sc.ExitCode,
			})
		}
	}
	return out, nil
}
