package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelcatalog"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/antigravity"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/claude"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/codex"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/copilot"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/grok"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/muse"
)

// A subscription account may call only part of its provider's catalog: it
// depends on the plan. The functions here ask the account and narrow the
// catalog to the answer, so unusable models are not offered or selected.
// Every failure leaves the catalog as it was.

const (
	accountModelsTTL     = time.Hour
	accountModelsRetry   = 2 * time.Minute
	accountModelsTimeout = 8 * time.Second
)

// accountModels is what one account may use.
type accountModels struct {
	// Models are the usable model or route IDs; empty means unknown.
	Models []string `json:"models,omitempty"`
	// AutoOnly marks a Copilot plan without a model picker.
	AutoOnly bool `json:"auto_only,omitempty"`
	// Tier is the Antigravity plan tier.
	Tier      string    `json:"tier,omitempty"`
	FetchedAt time.Time `json:"fetched_at"`
}

type accountModelsFetcher func(ctx context.Context, providerID, baseURL string, token oauth.Token, project string) (accountModels, error)

type accountModelsCache struct {
	mu     sync.Mutex
	known  map[string]accountModels
	failed map[string]time.Time
}

func fetchAccountModels(ctx context.Context, providerID, baseURL string, token oauth.Token, project string) (accountModels, error) {
	access := token.AccessToken
	if token.IsExpired() {
		// Copilot and Antigravity do not rotate the refresh token, so a
		// temporary access token for this lookup does not disturb the stored
		// credential. Other providers may rotate, so their refresh stays on
		// the normal request path and the catalog keeps its current list.
		switch providerID {
		case string(catwalk.InferenceProviderCopilot):
			fresh, err := copilot.RefreshToken(ctx, token.RefreshToken)
			if err != nil {
				return accountModels{}, err
			}
			access = fresh.AccessToken
		case string(catwalk.InferenceProviderAntigravity):
			fresh, err := antigravity.RefreshToken(ctx, token.RefreshToken)
			if err != nil {
				return accountModels{}, err
			}
			access = fresh.AccessToken
		default:
			return accountModels{}, errors.New("OAuth token is expired")
		}
	}
	switch providerID {
	case string(catwalk.InferenceProviderCopilot):
		models, err := copilot.ListModels(ctx, nil, baseURL, access)
		if err != nil {
			return accountModels{}, err
		}
		entitled, ok := copilot.Entitled(models)
		if !ok {
			return accountModels{}, nil
		}
		if len(entitled.Models) == 0 && !entitled.AutoOnly {
			return accountModels{}, errors.New("copilot: account listed no models")
		}
		return accountModels{Models: entitled.Models, AutoOnly: entitled.AutoOnly}, nil
	case string(catwalk.InferenceProviderAntigravity):
		account, err := antigravity.ListAccountModels(ctx, access, project)
		if err != nil {
			// The tier recorded at sign-in still narrows a free account.
			slog.Warn("Could not list the account's models", "provider", providerID, "error", err)
			if isAntigravityFreeTier(token.PlanType) {
				return accountModels{Tier: token.PlanType}, nil
			}
			return accountModels{}, err
		}
		if account.Tier == "" {
			account.Tier = token.PlanType
		}
		if len(account.IDs) == 0 && account.Tier == "" {
			return accountModels{}, errors.New("antigravity: account listed no models")
		}
		return accountModels{Models: account.IDs, Tier: account.Tier}, nil
	case string(catwalk.InferenceProviderClaude):
		ids, err := claude.ListModels(ctx, baseURL, access)
		if err != nil {
			return accountModels{}, err
		}
		if len(ids) == 0 {
			return accountModels{}, errors.New("claude: account listed no models")
		}
		return accountModels{Models: ids}, nil
	case string(catwalk.InferenceProviderChatGPT):
		ids, err := codex.ListModels(ctx, baseURL, access, token.AccountID)
		if err != nil {
			return accountModels{}, err
		}
		if len(ids) == 0 {
			return accountModels{}, errors.New("chatgpt: account listed no models")
		}
		return accountModels{Models: ids}, nil
	case string(catwalk.InferenceProviderGrokWeb):
		ids, err := grok.ListModels(ctx, baseURL, access)
		if err != nil {
			return accountModels{}, err
		}
		if len(ids) == 0 {
			return accountModels{}, errors.New("grok-web: account listed no models")
		}
		return accountModels{Models: ids}, nil
	case string(catwalk.InferenceProviderMuse):
		ids, err := muse.ListModels(ctx, baseURL, access)
		if err != nil {
			return accountModels{}, err
		}
		if len(ids) == 0 {
			return accountModels{}, errors.New("muse: account listed no models")
		}
		return accountModels{Models: ids}, nil
	default:
		return accountModels{}, fmt.Errorf("provider %s has no account model listing", providerID)
	}
}

// supportsAccountModels reports whether the provider can ask the signed-in
// account which models it may use.
func supportsAccountModels(providerID string) bool {
	switch providerID {
	case string(catwalk.InferenceProviderCopilot),
		string(catwalk.InferenceProviderAntigravity),
		string(catwalk.InferenceProviderClaude),
		string(catwalk.InferenceProviderChatGPT),
		string(catwalk.InferenceProviderGrokWeb),
		string(catwalk.InferenceProviderMuse):
		return true
	default:
		return false
	}
}

// lookupAccountModels returns the cached answer for this account, asking
// again once it is older than accountModelsTTL.
func (s *ConfigStore) lookupAccountModels(ctx context.Context, providerID, baseURL string, token oauth.Token, project string) (accountModels, bool) {
	sum := sha256.Sum256([]byte(providerID + "\x00" + baseURL + "\x00" + token.RefreshToken))
	key := hex.EncodeToString(sum[:])
	path := ""
	if s.globalDataPath != "" {
		path = filepath.Join(filepath.Dir(s.globalDataPath), "account-models.json")
	}

	cache := &s.accountCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.known == nil {
		cache.known, cache.failed = map[string]accountModels{}, map[string]time.Time{}
		if data, err := os.ReadFile(path); err == nil {
			if err := json.Unmarshal(data, &cache.known); err != nil {
				cache.known = map[string]accountModels{}
			}
		}
	}
	entry, found := cache.known[key]
	if found && time.Since(entry.FetchedAt) < accountModelsTTL {
		return entry, true
	}
	if time.Since(cache.failed[key]) < accountModelsRetry {
		return entry, found
	}

	ctx, cancel := context.WithTimeout(ctx, accountModelsTimeout)
	defer cancel()
	fresh, err := s.accountModels(ctx, providerID, baseURL, token, project)
	if err != nil {
		slog.Warn("Could not check which models the account can use", "provider", providerID, "error", err)
		cache.failed[key] = time.Now()
		return entry, found
	}
	fresh.FetchedAt = time.Now()
	cache.known[key] = fresh
	if path != "" {
		data, err := json.Marshal(cache.known)
		if err == nil {
			err = atomicWriteFile(path, data, 0o600)
		}
		if err != nil {
			slog.Debug("Could not save the account model list", "error", err)
		}
	}
	return fresh, true
}

// restrictToAccount narrows a signed-in provider's models to what its
// accounts may use. With several signed-in accounts the provider keeps
// every model at least one account may use, and AccountModelIDs records
// each account's own list, so a request for a model goes only to the
// accounts whose plan has it. Models the user declared themselves are
// always kept.
func (s *ConfigStore) restrictToAccount(ctx context.Context, provider *ProviderConfig, declared []catwalk.Model) {
	id := provider.ID
	if s == nil || s.accountModels == nil || !supportsAccountModels(id) {
		return
	}
	catalog := provider.Models
	discover := s.accountDiscovery && (provider.AutoDiscoverModels == nil || *provider.AutoDiscoverModels)
	perAccount := map[string][]catwalk.Model{}
	for _, cred := range provider.Credentials() {
		if cred.OAuthToken == nil {
			continue
		}
		project := provider.ExtraParams["project"]
		if cred.Slot != PrimaryAccountSlot {
			project = provider.ForCredential(cred).ExtraParams["project"]
		}
		account, ok := s.lookupAccountModels(ctx, id, provider.BaseURL, *cred.OAuthToken, project)
		if !ok {
			continue
		}
		allowed := allowedForAccountWithDiscovery(id, catalog, account, discover)
		if len(allowed) == 0 {
			slog.Warn("The account's model list matched nothing in the catalog, keeping all models", "provider", id, "account", cred.Slot)
			continue
		}
		perAccount[cred.Slot] = allowed
	}
	if len(perAccount) == 0 {
		return
	}

	// An account whose list is unknown may use the whole catalog.
	var union []catwalk.Model
	for _, cred := range provider.Credentials() {
		allowed, known := perAccount[cred.Slot]
		if !known {
			allowed = catalog
		}
		for _, m := range allowed {
			if !slices.ContainsFunc(union, func(u catwalk.Model) bool { return u.ID == m.ID }) {
				union = append(union, m)
			}
		}
	}
	union = catalogOrder(union, catalog)
	for _, m := range catalog {
		isDeclared := slices.ContainsFunc(declared, func(d catwalk.Model) bool { return d.ID == m.ID })
		if isDeclared && !slices.ContainsFunc(union, func(a catwalk.Model) bool { return a.ID == m.ID }) {
			union = append(union, m)
		}
	}
	ids := make(map[string][]string, len(perAccount))
	for slot, allowed := range perAccount {
		ids[slot] = modelIDList(allowed)
	}
	provider.Models = union
	provider.AccountModels = true
	provider.AccountModelIDs = ids
}

// allowedForAccount is the part of catalog one account may use.
func allowedForAccount(providerID string, catalog []catwalk.Model, account accountModels) []catwalk.Model {
	return allowedForAccountWithDiscovery(providerID, catalog, account, false)
}

// allowedForAccountWithDiscovery narrows the catalog to the account's plans.
// With discovery on, model IDs the account may call that the catalog does not
// know yet are synthesized with conservative metadata so a newly launched
// model becomes usable before the curated catalog catches up.
func allowedForAccountWithDiscovery(providerID string, catalog []catwalk.Model, account accountModels, discover bool) []catwalk.Model {
	switch {
	case account.AutoOnly:
		return []catwalk.Model{copilotAutoModel()}
	case providerID == string(catwalk.InferenceProviderAntigravity):
		return antigravityModelsWithDiscovery(providerID, catalog, account, discover)
	default:
		return catalogModelsForAccount(providerID, catalog, account, discover)
	}
}

// catalogModelsForAccount narrows the catalog to the model IDs an account
// listed. With discovery on, listed models the catalog does not know yet
// are synthesized with conservative metadata so a newly launched model is
// usable before the curated catalog catches up.
func catalogModelsForAccount(providerID string, catalog []catwalk.Model, account accountModels, discover bool) []catwalk.Model {
	if len(account.Models) == 0 {
		return nil
	}
	allowed := filterModels(catalog, func(m catwalk.Model) bool { return slices.Contains(account.Models, m.ID) })
	if !discover {
		return allowed
	}
	seen := make(map[string]bool, len(allowed))
	for _, m := range allowed {
		seen[m.ID] = true
	}
	for _, id := range account.Models {
		if seen[id] || !modelcatalog.LooksLikeChatModel(id) {
			continue
		}
		seen[id] = true
		allowed = append(allowed, modelcatalog.DiscoveredModel(providerID, id))
	}
	return allowed
}

// catalogOrder sorts models into the order of catalog, which lists a
// provider's strongest models first; models not in catalog go last.
func catalogOrder(models, catalog []catwalk.Model) []catwalk.Model {
	rank := func(m catwalk.Model) int {
		if i := slices.IndexFunc(catalog, func(c catwalk.Model) bool { return c.ID == m.ID }); i >= 0 {
			return i
		}
		return len(catalog)
	}
	out := slices.Clone(models)
	slices.SortStableFunc(out, func(a, b catwalk.Model) int { return rank(a) - rank(b) })
	return out
}

func modelIDList(models []catwalk.Model) []string {
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	return ids
}

func filterModels(models []catwalk.Model, keep func(catwalk.Model) bool) []catwalk.Model {
	return slices.DeleteFunc(slices.Clone(models), func(m catwalk.Model) bool { return !keep(m) })
}

// copilotAutoModel describes Copilot's Auto selection. The model behind it
// varies, so the limits are ones every candidate can take.
func copilotAutoModel() catwalk.Model {
	return catwalk.Model{
		ID:               copilot.AutoModelID,
		Name:             "Auto (Copilot picks the model)",
		ContextWindow:    128000,
		DefaultMaxTokens: 16384,
	}
}

func isAntigravityFreeTier(tier string) bool {
	return tier == "free" || tier == "free-tier"
}

// freeModelsOnly keeps just the models a provider gives away, as the
// catalog marks them. OpenCode Zen's keyless free tier uses it so a
// keyless Zen provider offers only its free models.
func freeModelsOnly(models []catwalk.Model) []catwalk.Model {
	return filterModels(models, func(m catwalk.Model) bool { return m.Free })
}

// antigravityFreeModels are the catalog models Google's published table
// offers without a paid plan (antigravity.google/docs/models, checked
// 2026-11-29).
var antigravityFreeModels = []string{"gemini-4-hydrogen", "gemini-3.8-flash", "gpt-oss-120b"}

// antigravityModels applies both the account's listed routes and, for a
// free account, the published plan table.
func antigravityModels(models []catwalk.Model, account accountModels) []catwalk.Model {
	return antigravityModelsWithDiscovery(string(catwalk.InferenceProviderAntigravity), models, account, false)
}

func antigravityModelsWithDiscovery(providerID string, models []catwalk.Model, account accountModels, discover bool) []catwalk.Model {
	listed := func(m catwalk.Model) bool {
		return slices.ContainsFunc(account.Models, func(route string) bool {
			if route == m.ID {
				return true
			}
			level, found := strings.CutPrefix(route, m.ID+"-")
			return found && slices.Contains([]string{"low", "medium", "high"}, level)
		})
	}
	out := models
	var unknown []catwalk.Model
	if discover && len(account.Models) > 0 {
		catalogIDs := make(map[string]bool, len(models))
		for _, m := range models {
			catalogIDs[m.ID] = true
		}
		seen := map[string]bool{}
		for _, route := range account.Models {
			base := antigravityBaseRoute(route)
			if base == "" || catalogIDs[base] || seen[base] || !modelcatalog.LooksLikeChatModel(base) {
				continue
			}
			seen[base] = true
			unknown = append(unknown, modelcatalog.DiscoveredModel(providerID, base))
		}
	}
	if len(account.Models) > 0 {
		if matched := filterModels(out, listed); len(matched) > 0 {
			out = matched
		} else if len(unknown) > 0 {
			out = nil
		}
	}
	if discover {
		have := make(map[string]bool, len(out))
		for _, m := range out {
			have[m.ID] = true
		}
		for _, m := range unknown {
			if have[m.ID] {
				continue
			}
			have[m.ID] = true
			out = append(out, m)
		}
	}
	if isAntigravityFreeTier(account.Tier) {
		out = filterModels(out, func(m catwalk.Model) bool { return slices.Contains(antigravityFreeModels, m.ID) })
	}
	return out
}

// antigravityBaseRoute strips the effort suffix the Antigravity backend
// appends to Gemini 4 routes.
func antigravityBaseRoute(route string) string {
	for _, level := range []string{"-low", "-medium", "-high"} {
		if base, ok := strings.CutSuffix(route, level); ok {
			return base
		}
	}
	return route
}
