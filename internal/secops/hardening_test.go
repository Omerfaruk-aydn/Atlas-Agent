package secops

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestScopeAuthorizationMetadataAndExpiry(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	_, err := scope.Add("app.example")
	require.NoError(t, err)
	scope.AllowActive = true
	scope.AuthorizedBy = "security@example"
	scope.AuthorizedAt = time.Now().UTC().Add(-time.Hour)
	scope.ExpiresAt = time.Now().UTC().Add(time.Hour)
	require.NoError(t, store.SaveScope(scope))

	loaded, err := store.LoadScope()
	require.NoError(t, err)
	require.Equal(t, "security@example", loaded.AuthorizedBy)
	require.False(t, loaded.AuthorizedAt.IsZero())
	require.True(t, loaded.AuthorizationValid(time.Now().UTC()))
	require.NoError(t, loaded.Check("https://app.example/path"))

	// An expired window blocks every scope check and active run.
	expired := loaded
	expired.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	require.False(t, expired.AuthorizationValid(time.Now().UTC()))
	err = expired.Check("https://app.example/path")
	require.ErrorIs(t, err, ErrOutOfScope)
	require.ErrorContains(t, err, "authorization window expired")
	require.ErrorContains(t, expired.CanRun(false), "authorization window expired")

	// Invalid metadata is rejected by validation.
	bad := loaded
	bad.AuthorizedBy = "line1\nline2"
	require.ErrorContains(t, bad.Validate(), "authorized_by")
	bad = loaded
	bad.AuthorizedAt = time.Now().UTC()
	bad.ExpiresAt = bad.AuthorizedAt.Add(-time.Minute)
	require.ErrorContains(t, bad.Validate(), "expires_at must be after authorized_at")
}

func TestKillSwitchBlocksRunsValidationAndProxy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	_, err := scope.Add("app.example")
	require.NoError(t, err)
	scope.AllowActive = true
	scope.Note = "authorized"
	require.NoError(t, store.SaveScope(scope))

	service := NewService(root)
	require.NoError(t, service.Validate(Request{Adapter: "web", Target: "app.example", Active: true}))

	require.False(t, store.KillSwitchActive())
	require.NoError(t, store.SetKillSwitch(true))
	require.True(t, store.KillSwitchActive())

	err = service.Validate(Request{Adapter: "web", Target: "app.example", Active: true})
	require.ErrorIs(t, err, ErrKillSwitchActive)
	_, err = service.Run(t.Context(), Request{Adapter: "web", Target: "app.example", Active: true})
	require.ErrorIs(t, err, ErrKillSwitchActive)
	_, err = service.ValidateFinding(t.Context(), ValidateRequest{Kind: "request", RunID: "missing"})
	require.ErrorIs(t, err, ErrKillSwitchActive)

	// The kill switch is persisted and released explicitly.
	require.FileExists(t, store.KillSwitchPath())
	require.NoError(t, store.SetKillSwitch(false))
	require.False(t, store.KillSwitchActive())
	require.NoError(t, service.Validate(Request{Adapter: "web", Target: "app.example", Active: true}))

	events, err := store.ListAudit(20)
	require.NoError(t, err)
	var sawBlocked, sawSwitch bool
	for _, event := range events {
		if event.Event == "kill_switch_blocked" {
			sawBlocked = true
		}
		if event.Event == "kill_switch_updated" {
			sawSwitch = true
		}
	}
	require.True(t, sawBlocked, "blocked attempts must be audited")
	require.True(t, sawSwitch)
}

func TestKillSwitchEnvFailsClosed(t *testing.T) {
	// Not parallel: t.Setenv changes process state.
	root := t.TempDir()
	store := NewStore(root)
	t.Setenv(KillSwitchEnv, "maybe")
	require.True(t, store.KillSwitchActive(), "an unrecognized non-empty value fails closed")
	t.Setenv(KillSwitchEnv, "0")
	require.False(t, store.KillSwitchActive())
	t.Setenv(KillSwitchEnv, "on")
	require.True(t, store.KillSwitchActive())
}

func TestAuditLogIsBoundedRedactedAndNewestFirst(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)

	// Missing log is empty, not an error.
	events, err := store.ListAudit(10)
	require.NoError(t, err)
	require.Empty(t, events)

	require.ErrorContains(t, store.AppendAudit(AuditEvent{Event: "BAD EVENT"}), "invalid audit event")
	require.NoError(t, store.AppendAudit(AuditEvent{Event: "scope_saved", Detail: "first"}))
	require.NoError(t, store.AppendAudit(AuditEvent{
		Event: "validation", Target: "https://app.example", FindingKey: "K-1", Status: ValidationConfirmed,
		Detail: "Authorization: Bearer sk_live_9f8a7b6c5d4e3f2a1b0c should be redacted",
	}))
	require.NoError(t, store.AppendAudit(AuditEvent{Event: "triage", Detail: "third"}))

	raw, err := os.ReadFile(store.AuditPath())
	require.NoError(t, err)
	require.NotContains(t, string(raw), "sk_live_9f8a7b6c5d4e3f2a1b0c")

	events, err = store.ListAudit(2)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, "triage", events[0].Event, "newest first")
	require.Equal(t, "validation", events[1].Event)

	// Malformed lines from an interrupted write are skipped.
	file, err := os.OpenFile(store.AuditPath(), os.O_APPEND|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	_, err = file.WriteString("{broken\n")
	require.NoError(t, err)
	require.NoError(t, file.Close())
	events, err = store.ListAudit(50)
	require.NoError(t, err)
	require.Len(t, events, 3)

	rendered := RenderAuditLog(events)
	require.Contains(t, rendered, "Security audit log")
	require.Contains(t, rendered, "validation")
	require.Contains(t, rendered, "finding=K-1")

	// High-impact mutations write audit events automatically.
	service := NewService(root)
	scope := DefaultScope()
	_, err = scope.Add("app.example")
	require.NoError(t, err)
	scope.Note = "ticket #7"
	require.NoError(t, store.SaveScope(scope))
	_, err = store.SaveCustomPlaybook(Playbook{
		ID: "pb-audit-test", Title: "Audit test", Description: "d", Category: "Custom",
		Phase: PlaybookPhaseTesting, Checks: []string{"c"}, Validation: []string{"v"},
	})
	require.NoError(t, err)
	events, err = service.Store().ListAudit(50)
	require.NoError(t, err)
	var sawScope, sawPlaybook bool
	for _, event := range events {
		if event.Event == "scope_saved" {
			sawScope = true
		}
		if event.Event == "playbook_saved" && strings.Contains(event.Detail, "pb-audit-test") {
			sawPlaybook = true
		}
	}
	require.True(t, sawScope)
	require.True(t, sawPlaybook)
}

func TestScopeRateLimitInheritedAndEnforced(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	service := NewService(root)
	scope := DefaultScope()
	_, err := scope.Add("app.example")
	require.NoError(t, err)
	scope.AllowActive = true
	scope.RateLimit = 7
	require.NoError(t, service.Store().SaveScope(scope))

	prepared, err := service.prepare(Request{Adapter: "web", Target: "app.example", Active: true})
	require.NoError(t, err)
	require.Equal(t, 7, prepared.request.RateLimit, "scope rate limit applies when the request omits one")

	prepared, err = service.prepare(Request{Adapter: "web", Target: "app.example", Active: true, RateLimit: 3})
	require.NoError(t, err)
	require.Equal(t, 3, prepared.request.RateLimit, "an explicit request rate limit overrides the scope")

	// Lower value cannot exceed the configured scope cap.
	_, err = service.prepare(Request{Adapter: "web", Target: "app.example", Active: true, RateLimit: 2000})
	require.ErrorContains(t, err, "rate_limit must be between 0 and 1000")
}
