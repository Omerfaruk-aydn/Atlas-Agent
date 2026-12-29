package config

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/antigravity"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// fetchAccountEmail asks the provider for a signed-in account's email
// where its token does not carry one.
func fetchAccountEmail(ctx context.Context, providerID, accessToken string) (string, error) {
	if providerID != string(catwalk.InferenceProviderAntigravity) {
		return "", fmt.Errorf("provider %s has no email lookup", providerID)
	}
	return antigravity.FetchEmail(ctx, accessToken)
}

// PrimaryAccountSlot names the account held in a provider's top-level
// api_key/oauth fields.
const PrimaryAccountSlot = "primary"

// Account strategies for ProviderConfig.AccountStrategy.
const (
	AccountStrategySticky     = "sticky"
	AccountStrategyRoundRobin = "round_robin"
)

// ProviderAccount is one further account of a provider: an OAuth sign-in
// or an API/plan key for a separate subscription.
type ProviderAccount struct {
	// Label is what the account is shown as, usually its email.
	Label string `json:"label,omitempty" jsonschema:"description=Display name of the account\\, usually its email"`
	// APIKey is the account's key, or its OAuth access token.
	APIKey string `json:"api_key,omitempty" jsonschema:"description=API key of the account"`
	// OAuthToken is the account's OAuth token when it signed in.
	OAuthToken *oauth.Token `json:"oauth,omitempty" jsonschema:"description=OAuth2 token of the account"`
	// Disable leaves the account out without deleting it.
	Disable bool `json:"disable,omitempty" jsonschema:"description=Leave this account out,default=false"`
}

// Credential is one usable account of a provider, in the order requests
// should try them.
type Credential struct {
	// Slot is PrimaryAccountSlot or the key in ProviderConfig.Accounts;
	// API keys from the legacy api_keys list are "key-<n>".
	Slot  string
	Label string
	// Plan is the account's plan tag ("Free", "Pro", ...), when known.
	Plan string
	// APIKey is the unresolved key template or access token.
	APIKey     string
	OAuthToken *oauth.Token
}

// Credentials lists the provider's usable accounts: the top-level one
// first, then legacy api_keys, then Accounts in slot order. Disabled and
// empty accounts are left out.
func (c ProviderConfig) Credentials() []Credential {
	var out []Credential
	if c.APIKey != "" || c.OAuthToken != nil {
		out = append(out, Credential{Slot: PrimaryAccountSlot, Label: tokenLabel(c.OAuthToken), Plan: tokenPlan(c.OAuthToken), APIKey: c.APIKey, OAuthToken: c.OAuthToken})
	}
	for i, key := range c.APIKeys {
		if key != "" {
			out = append(out, Credential{Slot: "key-" + strconv.Itoa(i+2), APIKey: key})
		}
	}
	for _, slot := range AccountSlots(c.Accounts) {
		a := c.Accounts[slot]
		if a.Disable || (a.APIKey == "" && a.OAuthToken == nil) {
			continue
		}
		key := a.APIKey
		if key == "" && a.OAuthToken != nil {
			key = a.OAuthToken.AccessToken
		}
		label := a.Label
		if label == "" {
			label = tokenLabel(a.OAuthToken)
		}
		out = append(out, Credential{Slot: slot, Label: label, Plan: tokenPlan(a.OAuthToken), APIKey: key, OAuthToken: a.OAuthToken})
	}
	return out
}

// ForCredential returns a copy of c that authenticates as cred, with the
// provider's per-account setup (project ids, account headers) redone for
// it. Maps are copied so the copy never writes into c.
func (c ProviderConfig) ForCredential(cred Credential) ProviderConfig {
	out := c
	out.ExtraHeaders = maps.Clone(c.ExtraHeaders)
	out.ExtraParams = maps.Clone(c.ExtraParams)
	out.APIKey = cred.APIKey
	out.APIKeys = nil
	out.Accounts = nil
	out.OAuthToken = cred.OAuthToken
	if cred.OAuthToken != nil {
		out.SetupOAuth()
	}
	return out
}

// SetupOAuth runs the provider-specific setup a signed-in account needs.
func (c *ProviderConfig) SetupOAuth() {
	if c.ExtraHeaders == nil {
		c.ExtraHeaders = map[string]string{}
	}
	switch c.ID {
	case string(catwalk.InferenceProviderCopilot):
		c.SetupGitHubCopilot()
	case string(catwalk.InferenceProviderChatGPT):
		c.SetupChatGPT()
	case string(catwalk.InferenceProviderKimiCode):
		c.SetupKimiCode()
	case string(catwalk.InferenceProviderAntigravity):
		c.SetupAntigravity()
	case string(catwalk.InferenceProviderClaude):
		c.SetupClaude()
	case string(catwalk.InferenceProviderWindsurf):
		c.SetupWindsurf()
	case string(catwalk.InferenceProviderJetBrains):
		c.SetupJetBrains()
	case string(catwalk.InferenceProviderAugment):
		c.SetupAugment()
	case string(catwalk.InferenceProviderFactory):
		c.SetupFactory()
	case string(catwalk.InferenceProviderCodeRabbit):
		c.SetupCodeRabbit()
	case string(catwalk.InferenceProviderZed):
		c.SetupZed()
	}
}

// AccountSlots returns the slots of accounts in their use order:
// "account-2", "account-3", ... by number, then any other names.
func AccountSlots(accounts map[string]ProviderAccount) []string {
	slots := slices.Collect(maps.Keys(accounts))
	slices.SortFunc(slots, func(a, b string) int {
		na, oka := slotNumber(a)
		nb, okb := slotNumber(b)
		switch {
		case oka && okb:
			return cmp.Compare(na, nb)
		case oka:
			return -1
		case okb:
			return 1
		}
		return strings.Compare(a, b)
	})
	return slots
}

func slotNumber(slot string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(slot, "account-"))
	return n, err == nil && strings.HasPrefix(slot, "account-")
}

// AccountSlotFor picks where a new sign-in or key for c goes. An account
// already holding the same identity (email, account id or key) is reused,
// so signing in twice with one account never adds a duplicate; primary
// reports that the identity is the top-level account.
func AccountSlotFor(c ProviderConfig, token *oauth.Token, key string) (slot string, primary bool) {
	if sameIdentity(c.OAuthToken, c.APIKey, token, key) {
		return PrimaryAccountSlot, true
	}
	for _, s := range AccountSlots(c.Accounts) {
		a := c.Accounts[s]
		if sameIdentity(a.OAuthToken, a.APIKey, token, key) {
			return s, false
		}
	}
	next := 2
	for s := range c.Accounts {
		if n, ok := slotNumber(s); ok && n >= next {
			next = n + 1
		}
	}
	return "account-" + strconv.Itoa(next), false
}

func sameIdentity(haveToken *oauth.Token, haveKey string, token *oauth.Token, key string) bool {
	if token != nil && haveToken != nil {
		// Only an email or the very same grant proves one account. Account
		// and project ids do not: Antigravity's free accounts share one
		// managed project, and a team's members share one workspace id.
		if token.Email != "" && haveToken.Email != "" {
			return strings.EqualFold(token.Email, haveToken.Email)
		}
		return token.RefreshToken != "" && token.RefreshToken == haveToken.RefreshToken
	}
	return token == nil && haveToken == nil && key != "" && key == haveKey
}

// AccountConfigKey is the config path of one account's field, for
// SetConfigField: the top-level field for the primary account.
func AccountConfigKey(providerID, slot, field string) string {
	if slot == PrimaryAccountSlot || slot == "" {
		return fmt.Sprintf("providers.%s.%s", providerID, field)
	}
	return fmt.Sprintf("providers.%s.accounts.%s.%s", providerID, slot, field)
}

func tokenLabel(t *oauth.Token) string {
	if t == nil {
		return ""
	}
	return t.Email
}

func tokenPlan(t *oauth.Token) string {
	if t == nil {
		return ""
	}
	return PlanTag(t.PlanType)
}

// PlanAccountWrite decides where a new sign-in or key for c is saved: the
// slot, whether it is the top-level account (saved with
// SetProviderAPIKey), and the account entry to write otherwise. apiKey is
// a key string or an *oauth.Token.
func PlanAccountWrite(c ProviderConfig, apiKey any) (slot string, primary bool, account ProviderAccount) {
	token, _ := apiKey.(*oauth.Token)
	key, _ := apiKey.(string)
	if c.APIKey == "" && c.OAuthToken == nil {
		return PrimaryAccountSlot, true, ProviderAccount{}
	}
	slot, primary = AccountSlotFor(c, token, key)
	if primary {
		return slot, true, ProviderAccount{}
	}
	account = ProviderAccount{APIKey: key}
	if token != nil {
		account.APIKey = token.AccessToken
		account.OAuthToken = token
		account.Label = token.Email
	}
	if old, ok := c.Accounts[slot]; ok {
		if account.Label == "" {
			account.Label = old.Label
		}
		account.Disable = old.Disable
	}
	return slot, false, account
}

// Account changes for ChangeProviderAccount.
const (
	AccountActionPrimary = "primary"
	AccountActionRemove  = "remove"
	AccountActionDisable = "disable"
	AccountActionEnable  = "enable"
)

// ChangeProviderAccount makes the account in slot the first one, removes
// it, or leaves it out or in again. Removing or disabling the first account
// promotes the next available account when one exists; removing the sole
// remaining account clears the provider's credentials (and deletes the
// provider entry when it carries no custom base_url or models).
func (s *ConfigStore) ChangeProviderAccount(scope Scope, providerID, slot, action string) error {
	if action == AccountActionPrimary {
		return s.MakePrimaryAccount(scope, providerID, slot)
	}
	pc, ok := s.Config().Providers.Get(providerID)
	if !ok {
		return fmt.Errorf("provider %s is not configured", providerID)
	}
	if slot == PrimaryAccountSlot {
		return s.changePrimaryAccount(scope, providerID, pc, action)
	}
	if _, ok := pc.Accounts[slot]; !ok {
		return fmt.Errorf("provider %s has no account %s", providerID, slot)
	}
	switch action {
	case AccountActionRemove:
		return s.withRefreshLock(providerID+"."+slot, func() error {
			return s.RemoveConfigField(scope, fmt.Sprintf("providers.%s.accounts.%s", providerID, slot))
		})
	case AccountActionDisable, AccountActionEnable:
		return s.SetConfigField(scope, AccountConfigKey(providerID, slot, "disable"), action == AccountActionDisable)
	}
	return fmt.Errorf("unknown account action %q", action)
}

func nextAccountSlot(accounts map[string]ProviderAccount, requireEnabled bool) string {
	firstAny := ""
	for _, s := range AccountSlots(accounts) {
		acc := accounts[s]
		if acc.APIKey == "" && acc.OAuthToken == nil {
			continue
		}
		if !acc.Disable {
			return s
		}
		if firstAny == "" {
			firstAny = s
		}
	}
	if requireEnabled {
		return ""
	}
	return firstAny
}

func (s *ConfigStore) changePrimaryAccount(scope Scope, providerID string, pc ProviderConfig, action string) error {
	switch action {
	case AccountActionRemove:
		if nextSlot := nextAccountSlot(pc.Accounts, false); nextSlot != "" {
			if err := s.MakePrimaryAccount(scope, providerID, nextSlot); err != nil {
				return err
			}
			return s.withRefreshLock(providerID+"."+nextSlot, func() error {
				return s.RemoveConfigField(scope, fmt.Sprintf("providers.%s.accounts.%s", providerID, nextSlot))
			})
		}
		base := "providers." + providerID
		clearPrimary := func(data []byte) ([]byte, error) {
			out := string(data)
			var err error
			p := gjson.Get(out, base)
			if !p.Exists() {
				return data, nil
			}
			hasCustom := p.Get("base_url").Exists() || (p.Get("models").IsArray() && len(p.Get("models").Array()) > 0)
			if !hasCustom {
				out, err = sjson.Delete(out, base)
				if err != nil {
					return nil, err
				}
				return []byte(out), nil
			}
			for _, field := range []string{"api_key", "oauth", "accounts", "api_keys", "disable"} {
				if p.Get(field).Exists() {
					out, err = sjson.Delete(out, base+"."+field)
					if err != nil {
						return nil, err
					}
				}
			}
			return []byte(out), nil
		}
		err := s.withRefreshLock(providerID, func() error {
			return s.atomicWrite(scope, clearPrimary)
		})
		if err != nil {
			return err
		}
		if err := s.autoReload(context.Background()); err != nil {
			slog.Warn("Config file updated but failed to reload in-memory state", "error", err)
		}
		return nil
	case AccountActionDisable:
		if nextSlot := nextAccountSlot(pc.Accounts, true); nextSlot != "" {
			if err := s.MakePrimaryAccount(scope, providerID, nextSlot); err != nil {
				return err
			}
			return s.SetConfigField(scope, AccountConfigKey(providerID, nextSlot, "disable"), true)
		}
		return s.SetConfigField(scope, fmt.Sprintf("providers.%s.disable", providerID), true)
	case AccountActionEnable:
		return s.RemoveConfigField(scope, fmt.Sprintf("providers.%s.disable", providerID))
	}
	return fmt.Errorf("unknown account action %q", action)
}

// MakePrimaryAccount makes the account in slot the provider's first
// account: the one its model list follows and new sessions start on. The
// first account moves into slot, so both stay connected and failover
// keeps working.
func (s *ConfigStore) MakePrimaryAccount(scope Scope, providerID, slot string) error {
	if slot == PrimaryAccountSlot || slot == "" {
		return nil
	}
	base := "providers." + providerID
	swap := func(data []byte) ([]byte, error) {
		p := gjson.GetBytes(data, base)
		acc := p.Get("accounts." + slot)
		if !acc.Exists() {
			return nil, fmt.Errorf("provider %s has no account %s", providerID, slot)
		}
		key, token := acc.Get("api_key"), acc.Get("oauth")
		if !key.Exists() && token.Exists() {
			key = token.Get("access_token")
		}
		if !key.Exists() && !token.Exists() {
			return nil, fmt.Errorf("account %s of %s has no key or sign-in", slot, providerID)
		}

		previous := "{}"
		var err error
		if v := p.Get("api_key"); v.Exists() {
			previous, err = sjson.SetRaw(previous, "api_key", v.Raw)
		}
		if v := p.Get("oauth"); v.Exists() && err == nil {
			previous, err = sjson.SetRaw(previous, "oauth", v.Raw)
			if email := v.Get("email").String(); email != "" && err == nil {
				previous, err = sjson.Set(previous, "label", email)
			}
		}
		if err != nil {
			return nil, err
		}

		out := string(data)
		set := func(path string, v gjson.Result) {
			if err != nil {
				return
			}
			if v.Exists() {
				out, err = sjson.SetRaw(out, path, v.Raw)
			} else {
				out, err = sjson.Delete(out, path)
			}
		}
		set(base+".api_key", key)
		set(base+".oauth", token)
		if previous == "{}" {
			set(base+".accounts."+slot, gjson.Result{})
		} else if err == nil {
			out, err = sjson.SetRaw(out, base+".accounts."+slot, previous)
		}
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	}
	err := s.withRefreshLock(providerID, func() error {
		return s.withRefreshLock(providerID+"."+slot, func() error {
			return s.atomicWrite(scope, swap)
		})
	})
	if err != nil {
		return err
	}
	if opts := s.Config().Options; opts != nil && opts.DataDirectory != "" {
		credentials.SwapAccountState(filepath.Join(opts.DataDirectory, credentials.AccountStateFileName), providerID, PrimaryAccountSlot, slot)
	}
	if err := s.autoReload(context.Background()); err != nil {
		slog.Warn("Config file updated but failed to reload in-memory state", "error", err)
	}
	return nil
}

// PlanTag shortens a provider's plan id to the tag shown next to an
// account: "free-tier" is "Free", "g1-ultra-tier" is "Ultra", "plus" is
// "Plus". Unknown ids are shown as they are; empty stays empty.
func PlanTag(plan string) string {
	p := strings.ToLower(strings.TrimSpace(plan))
	if p == "" {
		return ""
	}
	for _, tag := range []struct{ match, name string }{
		{"ultra", "Ultra"},
		{"enterprise", "Enterprise"},
		{"business", "Business"},
		{"team", "Team"},
		{"max", "Max"},
		{"plus", "Plus"},
		{"pro", "Pro"},
		{"edu", "Edu"},
		{"student", "Student"},
		{"standard", "Standard"},
		{"free", "Free"},
		{"legacy", "Free"},
	} {
		if strings.Contains(p, tag.match) {
			return tag.name
		}
	}
	return plan
}

// AddProviderAccount saves a sign-in or key as a further account of the
// provider, keeping the accounts already signed in. Signing in again with
// an account that is already saved updates it in place. It returns the
// slot the account was saved to.
func (s *ConfigStore) AddProviderAccount(scope Scope, providerID string, apiKey any) (string, error) {
	pc, _ := s.Config().Providers.Get(providerID)
	slot, primary, account := PlanAccountWrite(pc, apiKey)
	if primary {
		return slot, s.SetProviderAPIKey(scope, providerID, apiKey)
	}
	err := s.withRefreshLock(providerID+"."+slot, func() error {
		return s.SetConfigField(scope, fmt.Sprintf("providers.%s.accounts.%s", providerID, slot), account)
	})
	return slot, err
}
