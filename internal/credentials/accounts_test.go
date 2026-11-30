package credentials

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAccountsBlockAndRecover(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	a := NewAccounts()
	a.now = func() time.Time { return now }

	a.Block("antigravity", "primary", Cooldown{Until: now.Add(time.Hour), Reason: ReasonQuota})
	cd, blocked := a.Blocked("antigravity", "primary", "gemini")
	require.True(t, blocked)
	require.Equal(t, ReasonQuota, cd.Reason)
	_, blocked = a.Blocked("antigravity", "account-2", "gemini")
	require.False(t, blocked)

	now = now.Add(61 * time.Minute)
	_, blocked = a.Blocked("antigravity", "primary", "gemini")
	require.False(t, blocked, "a cooldown ends when its reset time passes")
}

func TestAccountsModelScopedCooldown(t *testing.T) {
	t.Parallel()
	a := NewAccounts()
	a.Block("antigravity", "primary", Cooldown{Until: time.Now().Add(time.Hour), Reason: ReasonUnsupported, Model: "gemini-4-carbon"})
	_, blocked := a.Blocked("antigravity", "primary", "gemini-4-carbon")
	require.True(t, blocked)
	_, blocked = a.Blocked("antigravity", "primary", "gemini-4-hydrogen")
	require.False(t, blocked, "a model the plan lacks does not block the account for other models")

	a.Succeeded("antigravity", "primary")
	_, blocked = a.Blocked("antigravity", "primary", "gemini-4-carbon")
	require.True(t, blocked, "answering another model does not mean the plan gained this one")
}

func TestAccountsSuccessClearsRateLimitAndMarksActive(t *testing.T) {
	t.Parallel()
	a := NewAccounts()
	a.Block("openai", "account-2", Cooldown{Until: time.Now().Add(time.Minute), Reason: ReasonRateLimit})
	a.Succeeded("openai", "account-2")
	_, blocked := a.Blocked("openai", "account-2", "")
	require.False(t, blocked)
	require.Equal(t, "account-2", a.Active("openai"))

	a.Block("openai", "account-2", Cooldown{Until: time.Now().Add(time.Hour), Reason: ReasonQuota})
	require.Empty(t, a.Active("openai"), "an exhausted account is no longer where new sessions start")
}

func TestAccountsPersistAcrossProcesses(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), AccountStateFileName)
	first := LoadAccounts(path)
	first.Block("antigravity", "primary", Cooldown{Until: time.Now().Add(time.Hour), Reason: ReasonQuota})
	first.Succeeded("antigravity", "account-2")

	second := LoadAccounts(path)
	_, blocked := second.Blocked("antigravity", "primary", "m")
	require.True(t, blocked)
	require.Equal(t, "account-2", second.Active("antigravity"))

	// A process that already loaded the file sees what another one writes.
	time.Sleep(20 * time.Millisecond)
	second.Block("antigravity", "account-2", Cooldown{Until: time.Now().Add(time.Hour), Reason: ReasonQuota})
	_, blocked = first.Blocked("antigravity", "account-2", "m")
	require.True(t, blocked)

	ResetAccountState(path, "antigravity")
	third := LoadAccounts(path)
	_, blocked = third.Blocked("antigravity", "primary", "m")
	require.False(t, blocked)
}
