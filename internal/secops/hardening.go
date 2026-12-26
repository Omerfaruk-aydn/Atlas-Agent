package secops

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// KillSwitchEnv enables the emergency stop when set to a truthy value.
	KillSwitchEnv = "ATLAS_SECURITY_KILL_SWITCH"
	// KillSwitchFile is the workspace file that enables the same stop.
	KillSwitchFile = "KILL"

	auditLogFile    = "audit.log"
	auditLogRotate  = 4 << 20
	maxAuditDetail  = 500
	maxAuditEvents  = 500
	auditLineFormat = "2006-01-02T15:04:05.000Z"
)

// ErrKillSwitchActive blocks every new security action while the workspace
// or process kill switch is engaged.
var ErrKillSwitchActive = errors.New("security kill switch is active")

var auditEventPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{2,48}$`)

// AuditEvent is one persisted security action record. Secrets are redacted
// and text is bounded before it is written as one JSON line.
type AuditEvent struct {
	Time       time.Time `json:"time"`
	Event      string    `json:"event"`
	Target     string    `json:"target,omitempty"`
	Adapter    string    `json:"adapter,omitempty"`
	RunID      string    `json:"run_id,omitempty"`
	FindingKey string    `json:"finding_key,omitempty"`
	Status     string    `json:"status,omitempty"`
	Detail     string    `json:"detail,omitempty"`
}

// KillSwitchPath returns the workspace kill-switch file path.
func (s *Store) KillSwitchPath() string {
	return filepath.Join(s.Dir(), KillSwitchFile)
}

// KillSwitchActive reports whether the environment or workspace kill switch
// is engaged. Any unrecognized non-empty environment value is treated as on,
// so a typo fails closed.
func (s *Store) KillSwitchActive() bool {
	if raw := strings.TrimSpace(os.Getenv(KillSwitchEnv)); raw != "" {
		switch strings.ToLower(raw) {
		case "0", "false", "off", "no":
		default:
			return true
		}
	}
	if s == nil {
		return false
	}
	if _, err := os.Stat(s.KillSwitchPath()); err == nil {
		return true
	}
	return false
}

// SetKillSwitch writes or removes the workspace kill-switch file and records
// the change in the audit log.
func (s *Store) SetKillSwitch(active bool) error {
	if s == nil {
		return fmt.Errorf("store is required")
	}
	path := s.KillSwitchPath()
	if active {
		if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
			return fmt.Errorf("creating security directory: %w", err)
		}
		if err := writeFileAtomic(path, []byte(time.Now().UTC().Format(time.RFC3339)+"\n")); err != nil {
			return err
		}
	} else if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing kill switch: %w", err)
	}
	return s.AppendAudit(AuditEvent{Event: "kill_switch_updated", Detail: fmt.Sprintf("active=%t", active)})
}

// AuditPath returns the audit log path.
func (s *Store) AuditPath() string {
	return filepath.Join(s.Dir(), auditLogFile)
}

// AppendAudit appends one redacted, bounded event to the workspace audit log.
func (s *Store) AppendAudit(event AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendAuditLocked(event)
}

func sanitizeAuditEvent(event AuditEvent) (AuditEvent, error) {
	event.Event = strings.ToLower(strings.TrimSpace(event.Event))
	if !auditEventPattern.MatchString(event.Event) {
		return AuditEvent{}, fmt.Errorf("invalid audit event name %q", event.Event)
	}
	if event.Time.IsZero() {
		event.Time = time.Now().UTC()
	} else {
		event.Time = event.Time.UTC()
	}
	clean := func(value string, max int) string {
		value = truncateText(RedactSecrets(strings.TrimSpace(value)), max)
		return strings.ReplaceAll(value, "\x00", "")
	}
	event.Target = clean(event.Target, 300)
	event.Adapter = clean(event.Adapter, 60)
	event.RunID = clean(event.RunID, 80)
	event.FindingKey = clean(event.FindingKey, 128)
	event.Status = clean(event.Status, 120)
	event.Detail = clean(event.Detail, maxAuditDetail)
	return event, nil
}

func (s *Store) appendAuditLocked(event AuditEvent) error {
	event, err := sanitizeAuditEvent(event)
	if err != nil {
		return err
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	path := s.AuditPath()
	if info, statErr := os.Stat(path); statErr == nil && info.Size()+int64(len(data)) > auditLogRotate {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("opening security audit log: %w", err)
	}
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("writing security audit log: %w", err)
	}
	return nil
}

// ListAudit returns the newest limit audit events, newest first. A missing
// log is empty; malformed lines are skipped rather than failing the read.
func (s *Store) ListAudit(limit int) ([]AuditEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > maxAuditEvents {
		limit = maxAuditEvents
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := os.Open(s.AuditPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading security audit log: %w", err)
	}
	defer file.Close()
	var events []AuditEvent
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event AuditEvent
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scanning security audit log: %w", err)
	}
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	return events, nil
}

// RenderAuditLog formats audit events for tool and terminal output.
func RenderAuditLog(events []AuditEvent) string {
	if len(events) == 0 {
		return "No security audit events recorded yet.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Security audit log (%d newest first):\n", len(events))
	for _, event := range events {
		line := fmt.Sprintf("- %s | %s", event.Time.UTC().Format(auditLineFormat), event.Event)
		for _, part := range []struct{ label, value string }{
			{"status", event.Status},
			{"adapter", event.Adapter},
			{"run", event.RunID},
			{"finding", event.FindingKey},
			{"target", event.Target},
		} {
			if part.value != "" {
				line += " " + part.label + "=" + part.value
			}
		}
		if event.Detail != "" {
			line += " — " + event.Detail
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func formatTimeOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
