package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/antigravity"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/copilot"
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
		// Neither provider rotates the refresh token, so a temporary access
		// token for this lookup does not disturb the stored credential.
		refresh := antigravity.RefreshToken
		if providerID == string(catwalk.InferenceProviderCopilot) {
			refresh = copilot.RefreshToken
		}
		fresh, err := refresh(ctx, token.RefreshToken)
		if err != nil {
			return accountModels{}, err
		}
		access = fresh.AccessToken
	}
	if providerID == string(catwalk.InferenceProviderCopilot) {
		models, err := copilot.ListModels(ctx, nil, baseURL, access)
		if err != nil {
			return accountModels{}, err
		}
		entitled, ok := copilot.Entitled(models)
		if !ok {
			return accountModels{}, nil
		}
		return accountModels{Models: entitled.Models, AutoOnly: entitled.AutoOnly}, nil
	}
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
	return accountModels{Models: account.IDs, Tier: account.Tier}, nil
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

// restrictToAccount narrows a signed-in provider's models to what the
// account may use. Models the user declared themselves are always kept.
func (s *ConfigStore) restrictToAccount(ctx context.Context, provider *ProviderConfig, declared []catwalk.Model) {
	id := provider.ID
	if s == nil || s.accountModels == nil || provider.OAuthToken == nil ||
		(id != string(catwalk.InferenceProviderCopilot) && id != string(catwalk.InferenceProviderAntigravity)) {
		return
	}
	account, ok := s.lookupAccountModels(ctx, id, provider.BaseURL, *provider.OAuthToken, provider.ExtraParams["project"])
	if !ok {
		return
	}

	var allowed []catwalk.Model
	switch {
	case account.AutoOnly:
		allowed = []catwalk.Model{copilotAutoModel()}
	case id == string(catwalk.InferenceProviderCopilot):
		if len(account.Models) == 0 {
			return
		}
		allowed = filterModels(provider.Models, func(m catwalk.Model) bool { return slices.Contains(account.Models, m.ID) })
	default:
		allowed = antigravityModels(provider.Models, account)
	}
	if len(allowed) == 0 {
		slog.Warn("The account's model list matched nothing in the catalog, keeping all models", "provider", id)
		return
	}
	for _, m := range provider.Models {
		isDeclared := slices.ContainsFunc(declared, func(d catwalk.Model) bool { return d.ID == m.ID })
		if isDeclared && !slices.ContainsFunc(allowed, func(a catwalk.Model) bool { return a.ID == m.ID }) {
			allowed = append(allowed, m)
		}
	}
	provider.Models = allowed
	provider.AccountModels = true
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

// antigravityFreeModels are the catalog models Google's published table
// offers without a paid plan (antigravity.google/docs/models, checked
// 2026-11-29).
var antigravityFreeModels = []string{"gemini-4-hydrogen", "gemini-3.8-flash", "gpt-oss-120b"}

// antigravityModels applies both the account's listed routes and, for a
// free account, the published plan table.
func antigravityModels(models []catwalk.Model, account accountModels) []catwalk.Model {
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
	if len(account.Models) > 0 {
		if matched := filterModels(out, listed); len(matched) > 0 {
			out = matched
		}
	}
	if isAntigravityFreeTier(account.Tier) {
		out = filterModels(out, func(m catwalk.Model) bool { return slices.Contains(antigravityFreeModels, m.ID) })
	}
	return out
}
