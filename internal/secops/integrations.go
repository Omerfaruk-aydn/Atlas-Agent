package secops

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Notification events delivered to configured integration targets.
const (
	EventRunCompleted  = "run.completed"
	EventRunFailed     = "run.failed"
	EventPlanCompleted = "plan.completed"
	EventPlanPartial   = "plan.partial"
	EventPlanFailed    = "plan.failed"
	EventPlanCanceled  = "plan.canceled"
)

// Notification kinds.
const (
	NotificationWebhook = "webhook"
	NotificationSlack   = "slack"
	NotificationDiscord = "discord"
)

const (
	maxNotificationTargets = 20
	notificationTimeout    = 8 * time.Second
	notificationMaxBody    = 4 << 10
)

var (
	notificationIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	notificationEvents    = []string{
		EventRunCompleted, EventRunFailed,
		EventPlanCompleted, EventPlanPartial, EventPlanFailed, EventPlanCanceled,
	}
)

// NotificationTarget is an outbound webhook destination for run and plan
// events. URLs and secrets are credentials themselves: they are stored only
// in .atlas/security/integrations.json (mode 0600) and masked in every API,
// CLI and tool listing.
type NotificationTarget struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	URL         string   `json:"url"`
	Events      []string `json:"events,omitempty"`
	MinSeverity string   `json:"min_severity,omitempty"`
	Secret      string   `json:"secret,omitempty"`
	Disabled    bool     `json:"disabled,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// Validate normalizes and checks one notification target.
func (n *NotificationTarget) Validate() error {
	n.ID = strings.ToLower(strings.TrimSpace(n.ID))
	if !notificationIDPattern.MatchString(n.ID) {
		return fmt.Errorf("invalid notification id %q (use lowercase letters, digits, dots, dashes or underscores)", n.ID)
	}
	n.Kind = strings.ToLower(strings.TrimSpace(n.Kind))
	if n.Kind == "" {
		n.Kind = NotificationWebhook
	}
	switch n.Kind {
	case NotificationWebhook, NotificationSlack, NotificationDiscord:
	default:
		return fmt.Errorf("unsupported notification kind %q (use webhook, slack or discord)", n.Kind)
	}
	raw := strings.TrimSpace(n.URL)
	if raw == "" || len(raw) > 2048 {
		return fmt.Errorf("notification %q needs a valid URL", n.ID)
	}
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		return fmt.Errorf("notification %q URL contains whitespace or control characters", n.ID)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("notification %q URL must be an http or https URL", n.ID)
	}
	if u.User != nil {
		return fmt.Errorf("notification %q URL must not contain credentials", n.ID)
	}
	if u.Fragment != "" {
		return fmt.Errorf("notification %q URL must not contain a fragment", n.ID)
	}
	n.URL = u.String()
	cleaned := make([]string, 0, len(n.Events))
	seen := map[string]bool{}
	for _, value := range n.Events {
		for _, part := range strings.Split(value, ",") {
			event := strings.ToLower(strings.TrimSpace(part))
			if event == "" {
				continue
			}
			if !validNotificationEvent(event) {
				return fmt.Errorf("notification %q has unknown event %q (use %s)", n.ID, part, strings.Join(notificationEvents, ", "))
			}
			if !seen[event] {
				seen[event] = true
				cleaned = append(cleaned, event)
			}
		}
	}
	n.Events = cleaned
	if strings.TrimSpace(n.MinSeverity) != "" {
		sev, sevErr := ParseSeverity(n.MinSeverity)
		if sevErr != nil {
			return fmt.Errorf("notification %q: %w", n.ID, sevErr)
		}
		n.MinSeverity = string(sev)
	}
	if len(n.Secret) > 256 || strings.ContainsAny(n.Secret, "\x00\r\n") {
		return fmt.Errorf("notification %q secret is invalid", n.ID)
	}
	n.Note = strings.TrimSpace(n.Note)
	if len(n.Note) > 500 {
		return fmt.Errorf("notification %q note is too long", n.ID)
	}
	return nil
}

func validNotificationEvent(event string) bool {
	for _, known := range notificationEvents {
		if event == known {
			return true
		}
	}
	return false
}

// MaskWebhookURL hides the credential-bearing path and query of a webhook URL
// while keeping the scheme and host visible for identification.
func MaskWebhookURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "[redacted]"
	}
	masked := u.Scheme + "://" + u.Host
	if u.Path != "" && u.Path != "/" {
		masked += "/[redacted]"
	}
	if u.RawQuery != "" {
		masked += "?[redacted]"
	}
	return masked
}

// Sanitized returns a copy safe to show in listings, API responses and logs.
func (n NotificationTarget) Sanitized() NotificationTarget {
	out := n
	out.URL = MaskWebhookURL(n.URL)
	if n.Secret != "" {
		out.Secret = "[redacted]"
	}
	return out
}

func (n NotificationTarget) wantsEvent(event string) bool {
	if n.Disabled {
		return false
	}
	if len(n.Events) == 0 {
		return true
	}
	for _, candidate := range n.Events {
		if candidate == event {
			return true
		}
	}
	return false
}

func (n NotificationTarget) severityAllows(findings []Finding) bool {
	if n.MinSeverity == "" {
		return true
	}
	min, err := ParseSeverity(n.MinSeverity)
	if err != nil {
		return true
	}
	for _, finding := range findings {
		if finding.Severity.Rank() >= min.Rank() {
			return true
		}
	}
	return false
}

// OOBConfig configures the out-of-band callback listener used by native
// templates that reference {{CallbackURL}} or {{CallbackHost}}.
type OOBConfig struct {
	// Listen is the TCP address the callback HTTP listener binds to.
	// Empty defaults to 127.0.0.1:0 (an ephemeral loopback port).
	Listen string `json:"listen,omitempty"`
	// PublicBase is the externally reachable base URL handed to targets. It
	// must forward to Listen. When empty, the listener address is advertised
	// (useful for targets on the same machine, e.g. localhost smoke tests).
	PublicBase string `json:"public_base,omitempty"`
	// WaitMS is how long a template waits for a callback after sending its
	// requests. 0 defaults to 1500 ms, the maximum is 5000 ms.
	WaitMS int `json:"wait_ms,omitempty"`
}

// Normalized returns the effective OOB settings with defaults applied.
func (o OOBConfig) Normalized() OOBConfig {
	o.Listen = strings.TrimSpace(o.Listen)
	if o.Listen == "" {
		o.Listen = "127.0.0.1:0"
	}
	o.PublicBase = strings.TrimRight(strings.TrimSpace(o.PublicBase), "/")
	if o.WaitMS == 0 {
		o.WaitMS = 1500
	}
	return o
}

// Validate checks the OOB listener configuration.
func (o OOBConfig) Validate() error {
	norm := o.Normalized()
	host, port, err := splitOOBListen(norm.Listen)
	if err != nil {
		return err
	}
	if host == "" || port == "" {
		return fmt.Errorf("oob listen must be host:port (for example 127.0.0.1:8888)")
	}
	if norm.PublicBase != "" {
		u, parseErr := url.Parse(norm.PublicBase)
		if parseErr != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("oob public_base must be an http or https URL")
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("oob public_base must not contain credentials, a query or a fragment")
		}
		if len(norm.PublicBase) > 512 {
			return fmt.Errorf("oob public_base is too long")
		}
	}
	if norm.WaitMS < 100 || norm.WaitMS > 5000 {
		return fmt.Errorf("oob wait_ms must be between 100 and 5000")
	}
	return nil
}

// IntegrationConfig is the workspace's persisted outbound integration state.
type IntegrationConfig struct {
	Notifications []NotificationTarget `json:"notifications"`
	OOB           OOBConfig            `json:"oob,omitempty"`
	UpdatedAt     time.Time            `json:"updated_at,omitempty"`
}

// Sanitized returns a copy with webhook URLs and signing secrets masked.
func (c IntegrationConfig) Sanitized() IntegrationConfig {
	out := IntegrationConfig{
		Notifications: make([]NotificationTarget, 0, len(c.Notifications)),
		OOB:           c.OOB.Normalized(),
		UpdatedAt:     c.UpdatedAt,
	}
	for _, target := range c.Notifications {
		out.Notifications = append(out.Notifications, target.Sanitized())
	}
	return out
}

// Validate normalizes every notification and the OOB settings.
func (c *IntegrationConfig) Validate() error {
	if len(c.Notifications) > maxNotificationTargets {
		return fmt.Errorf("at most %d notification targets are allowed", maxNotificationTargets)
	}
	seen := map[string]bool{}
	for i := range c.Notifications {
		if err := c.Notifications[i].Validate(); err != nil {
			return err
		}
		if seen[c.Notifications[i].ID] {
			return fmt.Errorf("duplicate notification id %q", c.Notifications[i].ID)
		}
		seen[c.Notifications[i].ID] = true
	}
	if err := c.OOB.Validate(); err != nil {
		return err
	}
	return nil
}

// IntegrationsPath returns the file holding notification and OOB settings.
func (s *Store) IntegrationsPath() string {
	return filepath.Join(s.Dir(), "integrations.json")
}

// LoadIntegrations reads integrations.json. A missing file is an empty,
// valid configuration.
func (s *Store) LoadIntegrations() (IntegrationConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadIntegrationsLocked()
}

func (s *Store) loadIntegrationsLocked() (IntegrationConfig, error) {
	cfg := IntegrationConfig{Notifications: []NotificationTarget{}}
	data, err := os.ReadFile(s.IntegrationsPath())
	if errors.Is(err, os.ErrNotExist) {
		cfg.OOB = cfg.OOB.Normalized()
		return cfg, nil
	}
	if err != nil {
		return IntegrationConfig{}, fmt.Errorf("reading security integrations: %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return IntegrationConfig{}, fmt.Errorf("parsing security integrations: %w", err)
	}
	if cfg.Notifications == nil {
		cfg.Notifications = []NotificationTarget{}
	}
	if err := cfg.Validate(); err != nil {
		return IntegrationConfig{}, fmt.Errorf("invalid security integrations: %w", err)
	}
	return cfg, nil
}

// SaveIntegrations validates and atomically writes integrations.json.
func (s *Store) SaveIntegrations(cfg IntegrationConfig) error {
	if cfg.Notifications == nil {
		cfg.Notifications = []NotificationTarget{}
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg.OOB.Listen == "" {
		cfg.OOB = cfg.OOB.Normalized()
	}
	cfg.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	return writeFileAtomic(s.IntegrationsPath(), append(data, '\n'))
}

// UpsertNotification adds or replaces a notification target by id.
func (s *Store) UpsertNotification(target NotificationTarget) (IntegrationConfig, error) {
	if err := target.Validate(); err != nil {
		return IntegrationConfig{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.loadIntegrationsLocked()
	if err != nil {
		return IntegrationConfig{}, err
	}
	replaced := false
	for i := range cfg.Notifications {
		if cfg.Notifications[i].ID == target.ID {
			cfg.Notifications[i] = target
			replaced = true
			break
		}
	}
	if !replaced {
		if len(cfg.Notifications) >= maxNotificationTargets {
			return IntegrationConfig{}, fmt.Errorf("at most %d notification targets are allowed", maxNotificationTargets)
		}
		cfg.Notifications = append(cfg.Notifications, target)
	}
	if err := s.saveIntegrationsLocked(cfg); err != nil {
		return IntegrationConfig{}, err
	}
	return cfg, nil
}

// RemoveNotification deletes a notification target by id.
func (s *Store) RemoveNotification(id string) (IntegrationConfig, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.loadIntegrationsLocked()
	if err != nil {
		return IntegrationConfig{}, err
	}
	out := make([]NotificationTarget, 0, len(cfg.Notifications))
	found := false
	for _, target := range cfg.Notifications {
		if target.ID == id {
			found = true
			continue
		}
		out = append(out, target)
	}
	if !found {
		return IntegrationConfig{}, fmt.Errorf("notification %q not found", id)
	}
	cfg.Notifications = out
	if err := s.saveIntegrationsLocked(cfg); err != nil {
		return IntegrationConfig{}, err
	}
	return cfg, nil
}

// UpdateNotification applies change to the notification with the given id.
func (s *Store) UpdateNotification(id string, change func(*NotificationTarget) error) (IntegrationConfig, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.loadIntegrationsLocked()
	if err != nil {
		return IntegrationConfig{}, err
	}
	found := false
	for i := range cfg.Notifications {
		if cfg.Notifications[i].ID != id {
			continue
		}
		if err := change(&cfg.Notifications[i]); err != nil {
			return IntegrationConfig{}, err
		}
		if err := cfg.Notifications[i].Validate(); err != nil {
			return IntegrationConfig{}, err
		}
		found = true
		break
	}
	if !found {
		return IntegrationConfig{}, fmt.Errorf("notification %q not found", id)
	}
	if err := s.saveIntegrationsLocked(cfg); err != nil {
		return IntegrationConfig{}, err
	}
	return cfg, nil
}

// SetOOB replaces the OOB callback configuration.
func (s *Store) SetOOB(oob OOBConfig) (IntegrationConfig, error) {
	if err := oob.Validate(); err != nil {
		return IntegrationConfig{}, err
	}
	oob = oob.Normalized()
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.loadIntegrationsLocked()
	if err != nil {
		return IntegrationConfig{}, err
	}
	cfg.OOB = oob
	if err := s.saveIntegrationsLocked(cfg); err != nil {
		return IntegrationConfig{}, err
	}
	return cfg, nil
}

func (s *Store) saveIntegrationsLocked(cfg IntegrationConfig) error {
	if cfg.Notifications == nil {
		cfg.Notifications = []NotificationTarget{}
	}
	cfg.OOB = cfg.OOB.Normalized()
	if err := cfg.Validate(); err != nil {
		return err
	}
	cfg.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	return writeFileAtomic(s.IntegrationsPath(), append(data, '\n'))
}

// DeliveryResult reports the outcome of one notification delivery attempt.
type DeliveryResult struct {
	TargetID   string `json:"target_id"`
	Event      string `json:"event"`
	Status     string `json:"status"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Error      string `json:"error,omitempty"`
}

type notificationEnvelope struct {
	Event     string `json:"event"`
	Source    string `json:"source"`
	Timestamp string `json:"timestamp"`
	Text      string `json:"text"`
	Data      any    `json:"data,omitempty"`
}

func notificationClient() *http.Client {
	return &http.Client{
		Timeout: notificationTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			// Never follow redirects: they could forward the payload to an
			// unexpected host.
			return http.ErrUseLastResponse
		},
	}
}

func deliverNotification(ctx context.Context, target NotificationTarget, event, text string, data any) DeliveryResult {
	result := DeliveryResult{TargetID: target.ID, Event: event}
	var (
		body        []byte
		contentType = "application/json"
	)
	envelope := notificationEnvelope{
		Event: event, Source: "atlas-agent", Timestamp: time.Now().UTC().Format(time.RFC3339), Text: text, Data: data,
	}
	switch target.Kind {
	case NotificationSlack:
		body, _ = json.Marshal(map[string]string{"text": text})
	case NotificationDiscord:
		if len(text) > 1800 {
			text = truncateText(text, 1800)
		}
		body, _ = json.Marshal(map[string]string{"content": text})
	default:
		body, _ = json.Marshal(envelope)
	}
	reqCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notificationTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, target.URL, bytes.NewReader(body))
	if err != nil {
		result.Status = "failed"
		result.Error = "invalid notification request"
		return result
	}
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("User-Agent", "Atlas-SecOps-Notify/1.0")
	httpReq.Header.Set("X-Atlas-Event", event)
	if target.Kind == NotificationWebhook && target.Secret != "" {
		mac := hmac.New(sha256.New, []byte(target.Secret))
		_, _ = mac.Write(body)
		httpReq.Header.Set("X-Atlas-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := notificationClient().Do(httpReq)
	if err != nil {
		result.Status = "failed"
		result.Error = truncateText(RedactSecrets(err.Error()), 300)
		return result
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, notificationMaxBody))
	result.HTTPStatus = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		result.Status = "failed"
		result.Error = fmt.Sprintf("endpoint returned HTTP %d", resp.StatusCode)
		return result
	}
	result.Status = "sent"
	return result
}

func (s *Service) deliverEvent(ctx context.Context, event, text string, data any, findings []Finding) []DeliveryResult {
	cfg, err := s.store.LoadIntegrations()
	if err != nil || len(cfg.Notifications) == 0 {
		return nil
	}
	results := make([]DeliveryResult, 0, len(cfg.Notifications))
	for _, target := range cfg.Notifications {
		if !target.wantsEvent(event) {
			continue
		}
		if target.MinSeverity != "" && findings != nil && !target.severityAllows(findings) {
			results = append(results, DeliveryResult{TargetID: target.ID, Event: event, Status: "skipped"})
			continue
		}
		results = append(results, deliverNotification(ctx, target, event, text, data))
	}
	return results
}

// SendTestNotification sends a test message to one configured target.
func (s *Service) SendTestNotification(ctx context.Context, id string) (DeliveryResult, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	cfg, err := s.store.LoadIntegrations()
	if err != nil {
		return DeliveryResult{}, err
	}
	for _, target := range cfg.Notifications {
		if target.ID != id {
			continue
		}
		text := fmt.Sprintf("Atlas security test notification for target %q. If you see this, delivery works.", target.ID)
		return deliverNotification(ctx, target, "test", text, map[string]any{"test": true}), nil
	}
	return DeliveryResult{}, fmt.Errorf("notification %q not found", id)
}

type runNotifyPayload struct {
	Run RunSummary `json:"run"`
}

type planNotifyPayload struct {
	Plan Plan `json:"plan"`
}

func runNotificationText(run Run) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Atlas security] %s: %s against %s — %d finding(s)", run.Status, run.Adapter, run.Target, len(run.Findings))
	if run.Error != "" {
		fmt.Fprintf(&b, " — %s", truncateText(run.Error, 200))
	}
	top := 0
	for _, finding := range run.Findings {
		if top >= 5 {
			break
		}
		fmt.Fprintf(&b, "\n- [%s] %s", strings.ToUpper(string(finding.Severity)), finding.Title)
		top++
	}
	return truncateText(b.String(), 1800)
}

func planNotificationText(plan Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Atlas security] Plan %s (%s) against %s: %s", plan.ID, plan.Preset, plan.Target, plan.Status)
	for _, step := range plan.Steps {
		fmt.Fprintf(&b, "\n- %s: %s", step.Adapter, step.Status)
		if step.RunID != "" {
			fmt.Fprintf(&b, " (%s)", step.RunID)
		}
	}
	return truncateText(b.String(), 1800)
}

func (s *Service) notifyRun(ctx context.Context, run Run) []DeliveryResult {
	if suppress, _ := ctx.Value(suppressRunNotifyKey{}).(bool); suppress {
		return nil
	}
	event := EventRunCompleted
	if run.Status == RunFailed {
		event = EventRunFailed
	}
	text := runNotificationText(run)
	data := runNotifyPayload{Run: run.Summarize()}
	if run.Status == RunFailed {
		// Failures bypass the minimum severity filter.
		return s.deliverEvent(ctx, event, text, data, nil)
	}
	return s.deliverEvent(ctx, event, text, data, run.Findings)
}

func (s *Service) notifyPlan(ctx context.Context, plan Plan) []DeliveryResult {
	event := ""
	switch plan.Status {
	case PlanCompleted:
		event = EventPlanCompleted
	case PlanPartial:
		event = EventPlanPartial
	case PlanFailed:
		event = EventPlanFailed
	case PlanCanceled:
		event = EventPlanCanceled
	default:
		return nil
	}
	var findings []Finding
	for _, step := range plan.Steps {
		if step.RunID == "" {
			continue
		}
		run, err := s.store.LoadRun(step.RunID)
		if err != nil {
			continue
		}
		findings = append(findings, run.Findings...)
	}
	return s.deliverEvent(ctx, event, planNotificationText(plan), planNotifyPayload{Plan: plan}, findings)
}

type suppressRunNotifyKey struct{}
