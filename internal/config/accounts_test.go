package config

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

func TestCredentialsListAccountsInUseOrder(t *testing.T) {
	t.Parallel()
	pc := ProviderConfig{
		ID:      "openai",
		APIKey:  "$KEY_1",
		APIKeys: []string{"$KEY_2", ""},
		Accounts: map[string]ProviderAccount{
			"account-10": {APIKey: "k10"},
			"account-3":  {APIKey: "k3", Label: "third"},
			"off":        {APIKey: "off", Disable: true},
			"empty":      {},
			"named":      {OAuthToken: &oauth.Token{AccessToken: "tok", Email: "a@example.test"}},
		},
	}
	var slots []string
	for _, c := range pc.Credentials() {
		slots = append(slots, c.Slot)
	}
	require.Equal(t, []string{PrimaryAccountSlot, "key-2", "account-3", "account-10", "named"}, slots)
	named := pc.Credentials()[4]
	require.Equal(t, "tok", named.APIKey, "an OAuth account authenticates with its access token")
	require.Equal(t, "a@example.test", named.Label)
}

func TestForCredentialRedoesAccountSetupWithoutSharingMaps(t *testing.T) {
	t.Parallel()
	pc := ProviderConfig{
		ID:           "antigravity",
		ExtraHeaders: map[string]string{"x": "1"},
		ExtraParams:  map[string]string{"project": "first-project"},
		OAuthToken:   &oauth.Token{AccessToken: "first", AccountID: "first-project"},
		Accounts:     map[string]ProviderAccount{"account-2": {OAuthToken: &oauth.Token{AccessToken: "second", AccountID: "second-project"}}},
	}
	second := pc.Credentials()[1]
	out := pc.ForCredential(second)
	require.Equal(t, "second", out.APIKey)
	require.Equal(t, "second-project", out.ExtraParams["project"], "each Antigravity account sends its own Cloud project")
	require.Equal(t, "first-project", pc.ExtraParams["project"], "the provider's own maps are not written")
	require.Nil(t, out.Accounts)
	require.Len(t, out.Credentials(), 1)
}

func TestAccountSlotForReusesTheSameIdentity(t *testing.T) {
	t.Parallel()
	pc := ProviderConfig{
		OAuthToken: &oauth.Token{AccessToken: "a", Email: "one@example.test"},
		Accounts: map[string]ProviderAccount{
			"account-2": {OAuthToken: &oauth.Token{AccessToken: "b", Email: "two@example.test"}},
			"account-4": {OAuthToken: &oauth.Token{AccessToken: "c", AccountID: "project-c"}},
		},
	}
	slot, primary := AccountSlotFor(pc, &oauth.Token{Email: "ONE@example.test"}, "")
	require.True(t, primary)
	require.Equal(t, PrimaryAccountSlot, slot)

	slot, primary = AccountSlotFor(pc, &oauth.Token{Email: "two@example.test"}, "")
	require.False(t, primary)
	require.Equal(t, "account-2", slot)

	slot, _ = AccountSlotFor(pc, &oauth.Token{AccountID: "project-c", RefreshToken: "other"}, "")
	require.Equal(t, "account-5", slot, "a shared account id does not make two sign-ins one account")

	slot, _ = AccountSlotFor(pc, &oauth.Token{Email: "new@example.test"}, "")
	require.Equal(t, "account-5", slot, "a new account goes after the highest slot")

	keys := ProviderConfig{APIKey: "k1", Accounts: map[string]ProviderAccount{"account-2": {APIKey: "k2"}}}
	slot, _ = AccountSlotFor(keys, nil, "k2")
	require.Equal(t, "account-2", slot)
	slot, _ = AccountSlotFor(keys, nil, "k3")
	require.Equal(t, "account-3", slot)
}

func TestPlanAccountWrite(t *testing.T) {
	t.Parallel()
	slot, primary, _ := PlanAccountWrite(ProviderConfig{}, "k1")
	require.True(t, primary, "the first sign-in fills the top-level account")
	require.Equal(t, PrimaryAccountSlot, slot)

	pc := ProviderConfig{APIKey: "k1", Accounts: map[string]ProviderAccount{"account-2": {Label: "kept", Disable: true, OAuthToken: &oauth.Token{Email: "two@example.test"}}}}
	tok := &oauth.Token{AccessToken: "fresh", Email: "two@example.test"}
	slot, primary, account := PlanAccountWrite(pc, tok)
	require.False(t, primary)
	require.Equal(t, "account-2", slot)
	require.Equal(t, "fresh", account.APIKey)
	require.Equal(t, "two@example.test", account.Label)
	require.True(t, account.Disable, "signing in again keeps a disabled account disabled")
}

// TestAddingAFreeAntigravityAccountKeepsThePro reproduces a report: two
// Google accounts without an email on their tokens both carried the
// shared free-tier project id, and the second sign-in replaced the first.
func TestAddingAFreeAntigravityAccountKeepsThePro(t *testing.T) {
	t.Parallel()
	pro := ProviderConfig{ID: "antigravity", APIKey: "pro", OAuthToken: &oauth.Token{AccessToken: "pro", RefreshToken: "pro-refresh", AccountID: "aicode-consumers", PlanType: "g1-pro-tier"}}
	free := &oauth.Token{AccessToken: "free", RefreshToken: "free-refresh", AccountID: "aicode-consumers", PlanType: "free-tier"}
	slot, primary, account := PlanAccountWrite(pro, free)
	require.False(t, primary, "the Pro account must not be overwritten")
	require.Equal(t, "account-2", slot)
	require.Equal(t, "free", account.OAuthToken.AccessToken)

	// Signing in again with the same grant still updates in place.
	slot, primary, _ = PlanAccountWrite(pro, &oauth.Token{AccessToken: "new", RefreshToken: "pro-refresh"})
	require.True(t, primary)
	require.Equal(t, PrimaryAccountSlot, slot)
}

func TestPlanTag(t *testing.T) {
	t.Parallel()
	for plan, want := range map[string]string{
		"":              "",
		"free-tier":     "Free",
		"free":          "Free",
		"legacy-tier":   "Free",
		"g1-pro-tier":   "Pro",
		"g1-ultra-tier": "Ultra",
		"standard-tier": "Standard",
		"plus":          "Plus",
		"pro":           "Pro",
		"max":           "Max",
		"claude_max":    "Max",
		"team":          "Team",
		"enterprise":    "Enterprise",
		"something":     "something",
	} {
		require.Equal(t, want, PlanTag(plan), plan)
	}
	pc := ProviderConfig{OAuthToken: &oauth.Token{AccessToken: "a", PlanType: "g1-pro-tier"}}
	require.Equal(t, "Pro", pc.Credentials()[0].Plan)
}

func TestMakePrimaryAccountSwapsTheAccounts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "atlas.json")
	raw := `{
  "providers": {
    "antigravity": {
      "name": "Antigravity",
      "api_key": "free-access",
      "oauth": {"access_token": "free-access", "refresh_token": "free-refresh", "email": "free@example.test", "plan_type": "free-tier"},
      "accounts": {
        "account-2": {"label": "pro@example.test", "api_key": "pro-access", "oauth": {"access_token": "pro-access", "refresh_token": "pro-refresh", "email": "pro@example.test", "plan_type": "g1-pro-tier"}},
        "account-3": {"api_key": "$OTHER"}
      }
    }
  }
}`
	require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))
	var cfg Config
	require.NoError(t, json.Unmarshal([]byte(raw), &cfg))
	cfg.Options = &Options{DataDirectory: dir}
	statePath := filepath.Join(dir, credentials.AccountStateFileName)
	state := credentials.LoadAccounts(statePath)
	state.Block("antigravity", "account-2", credentials.Cooldown{Until: time.Now().Add(time.Hour), Reason: credentials.ReasonQuota})
	state.Succeeded("antigravity", "account-3")

	store := &ConfigStore{config: &cfg, globalDataPath: path}
	require.NoError(t, store.MakePrimaryAccount(ScopeGlobal, "antigravity", "account-2"))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var saved Config
	require.NoError(t, json.Unmarshal(data, &saved))
	pc, _ := saved.Providers.Get("antigravity")
	require.Equal(t, "Antigravity", pc.Name, "other settings are kept")
	require.Equal(t, "pro-access", pc.APIKey)
	require.Equal(t, "pro@example.test", pc.OAuthToken.Email)
	require.Equal(t, "free@example.test", pc.Accounts["account-2"].Label)
	require.Equal(t, "free-refresh", pc.Accounts["account-2"].OAuthToken.RefreshToken)
	require.Equal(t, "$OTHER", pc.Accounts["account-3"].APIKey, "other accounts are untouched")

	after := credentials.ReadAccountState(statePath)
	require.Contains(t, after.Cooldowns["antigravity"], PrimaryAccountSlot, "the quota wait follows the account")
	require.NotContains(t, after.Cooldowns["antigravity"], "account-2")
	require.Empty(t, after.Active["antigravity"], "new sessions start on the new first account")

	require.Error(t, store.MakePrimaryAccount(ScopeGlobal, "antigravity", "account-9"))
	require.NoError(t, store.MakePrimaryAccount(ScopeGlobal, "antigravity", PrimaryAccountSlot))
}

func TestAccountSlotsOrder(t *testing.T) {
	t.Parallel()
	got := AccountSlots(map[string]ProviderAccount{"b": {}, "account-11": {}, "account-2": {}, "a": {}})
	require.Equal(t, []string{"account-2", "account-11", "a", "b"}, got)
}

func TestRefreshAccountTokenRenewsOnlyThatAccount(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "atlas.json")
	primary := &oauth.Token{AccessToken: "primary", RefreshToken: "primary-refresh", ExpiresAt: time.Now().Add(time.Hour).Unix(), ExpiresIn: 3600}
	second := &oauth.Token{AccessToken: "old", RefreshToken: "second-refresh", AccountID: "project-2", ExpiresAt: time.Now().Add(-time.Hour).Unix(), ExpiresIn: 3600}
	providers := csync.NewMap[string, ProviderConfig]()
	providers.Set("antigravity", ProviderConfig{
		ID: "antigravity", APIKey: primary.AccessToken, OAuthToken: primary,
		Accounts: map[string]ProviderAccount{"account-2": {APIKey: second.AccessToken, OAuthToken: second, Label: "second"}},
	})
	cfg := &Config{Providers: providers}
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))

	var used []string
	exchange := func(_ context.Context, provider, refresh string) (*oauth.Token, error) {
		used = append(used, refresh)
		return &oauth.Token{AccessToken: fmt.Sprintf("new-%d", len(used)), ExpiresIn: 3600, ExpiresAt: time.Now().Add(time.Hour).Unix()}, nil
	}
	store := &ConfigStore{config: cfg, globalDataPath: path, exchangeToken: exchange}
	require.NoError(t, store.RefreshAccountToken(t.Context(), ScopeGlobal, "antigravity", "account-2"))
	require.Equal(t, []string{"second-refresh"}, used)

	data, err = os.ReadFile(path)
	require.NoError(t, err)
	var saved Config
	require.NoError(t, json.Unmarshal(data, &saved))
	pc, ok := saved.Providers.Get("antigravity")
	require.True(t, ok)
	require.Equal(t, "primary", pc.OAuthToken.AccessToken, "the first account is untouched")
	acct := pc.Accounts["account-2"]
	require.Equal(t, "new-1", acct.OAuthToken.AccessToken)
	require.Equal(t, "new-1", acct.APIKey)
	require.Equal(t, "second-refresh", acct.OAuthToken.RefreshToken, "a refresh without a new refresh token keeps the old one")
	require.Equal(t, "project-2", acct.OAuthToken.AccountID)
	require.Equal(t, "second", acct.Label)

	mem, _ := store.Config().Providers.Get("antigravity")
	require.Equal(t, "new-1", mem.Accounts["account-2"].OAuthToken.AccessToken)

	require.Error(t, store.RefreshAccountToken(t.Context(), ScopeGlobal, "antigravity", "account-9"))
}

func TestAddProviderAccountKeepsTheSignedInOne(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "atlas.json")
	providers := csync.NewMap[string, ProviderConfig]()
	providers.Set("openai", ProviderConfig{ID: "openai", APIKey: "k1"})
	cfg := &Config{Providers: providers}
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	store := &ConfigStore{config: cfg, globalDataPath: path}

	slot, err := store.AddProviderAccount(ScopeGlobal, "openai", "k2")
	require.NoError(t, err)
	require.Equal(t, "account-2", slot)

	data, err = os.ReadFile(path)
	require.NoError(t, err)
	var saved Config
	require.NoError(t, json.Unmarshal(data, &saved))
	pc, _ := saved.Providers.Get("openai")
	require.Equal(t, "k1", pc.APIKey)
	require.Equal(t, "k2", pc.Accounts["account-2"].APIKey)
}

func TestChangeProviderAccountPrimaryRemoveAndDisable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "atlas.json")
	raw := `{
  "providers": {
    "copilot": {
      "api_key": "first",
      "oauth": {"access_token": "first", "email": "first@example.test"},
      "accounts": {
        "account-2": {"label": "second@example.test", "api_key": "second", "oauth": {"access_token": "second", "email": "second@example.test"}}
      }
    }
  }
}`
	require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))
	var cfg Config
	require.NoError(t, json.Unmarshal([]byte(raw), &cfg))
	cfg.Options = &Options{DataDirectory: dir}
	store := &ConfigStore{config: &cfg, globalDataPath: path}

	// Disable primary when an enabled secondary exists: secondary is promoted
	// and the old primary moves to account-2 disabled.
	require.NoError(t, store.ChangeProviderAccount(ScopeGlobal, "copilot", PrimaryAccountSlot, AccountActionDisable))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var saved Config
	require.NoError(t, json.Unmarshal(data, &saved))
	pc, ok := saved.Providers.Get("copilot")
	require.True(t, ok)
	require.Equal(t, "second", pc.APIKey)
	require.Equal(t, "first", pc.Accounts["account-2"].APIKey)
	require.True(t, pc.Accounts["account-2"].Disable)
	store.config = &saved

	// Remove primary when a secondary exists: secondary is promoted and old
	// slot is deleted.
	require.NoError(t, store.ChangeProviderAccount(ScopeGlobal, "copilot", PrimaryAccountSlot, AccountActionRemove))
	data, err = os.ReadFile(path)
	require.NoError(t, err)
	saved = Config{}
	require.NoError(t, json.Unmarshal(data, &saved))
	pc, ok = saved.Providers.Get("copilot")
	require.True(t, ok)
	require.Equal(t, "first", pc.APIKey)
	require.Empty(t, pc.Accounts)
	store.config = &saved

	// Disable and re-enable sole primary account.
	require.NoError(t, store.ChangeProviderAccount(ScopeGlobal, "copilot", PrimaryAccountSlot, AccountActionDisable))
	data, err = os.ReadFile(path)
	require.NoError(t, err)
	saved = Config{}
	require.NoError(t, json.Unmarshal(data, &saved))
	pc, _ = saved.Providers.Get("copilot")
	require.True(t, pc.Disable)
	store.config = &saved

	require.NoError(t, store.ChangeProviderAccount(ScopeGlobal, "copilot", PrimaryAccountSlot, AccountActionEnable))
	data, err = os.ReadFile(path)
	require.NoError(t, err)
	saved = Config{}
	require.NoError(t, json.Unmarshal(data, &saved))
	pc, _ = saved.Providers.Get("copilot")
	require.False(t, pc.Disable)
	store.config = &saved

	// Remove sole primary account: provider entry is deleted when it has no
	// custom base_url or models.
	require.NoError(t, store.ChangeProviderAccount(ScopeGlobal, "copilot", PrimaryAccountSlot, AccountActionRemove))
	data, err = os.ReadFile(path)
	require.NoError(t, err)
	saved = Config{}
	require.NoError(t, json.Unmarshal(data, &saved))
	_, ok = saved.Providers.Get("copilot")
	require.False(t, ok)
}
