package agent

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// accountTrackers holds one cooldown tracker per data directory, so every
// coordinator of the process (sub-agents, scoped workflow coordinators)
// sees the same exhausted accounts.
var accountTrackers sync.Map // data dir -> *credentials.Accounts

func accountTrackerFor(dataDir string) *credentials.Accounts {
	if dataDir == "" {
		return credentials.NewAccounts()
	}
	if t, ok := accountTrackers.Load(dataDir); ok {
		return t.(*credentials.Accounts)
	}
	t, _ := accountTrackers.LoadOrStore(dataDir, credentials.LoadAccounts(filepath.Join(dataDir, credentials.AccountStateFileName)))
	return t.(*credentials.Accounts)
}

// pooledProvider is a fantasy.Provider whose models are served by every
// account of a provider; see accountPool.
type pooledProvider struct {
	c           *coordinator
	providerCfg config.ProviderConfig
	model       config.SelectedModel
	isSubAgent  bool
	creds       []config.Credential
	first       fantasy.Provider
}

func (p *pooledProvider) Name() string { return p.first.Name() }

func (p *pooledProvider) LanguageModel(ctx context.Context, modelID string) (fantasy.LanguageModel, error) {
	build := func(ctx context.Context, cred config.Credential) (fantasy.LanguageModel, error) {
		provider, err := p.c.buildSingleProvider(p.providerCfg.ForCredential(cred), p.model, p.isSubAgent)
		if err != nil {
			return nil, err
		}
		return provider.LanguageModel(ctx, modelID)
	}
	// Accounts whose plan lacks the model are left out, so a request for a
	// Pro-only model never waits on a free account's refusal. When no
	// account is known to have it, every account is tried as before.
	creds := p.creds
	if allowed := accountsFor(p.providerCfg, creds, modelID); len(allowed) > 0 {
		creds = allowed
	}
	var members []*poolMember
	var firstErr error
	for _, cred := range creds {
		var model fantasy.LanguageModel
		var err error
		if cred.Slot == p.creds[0].Slot {
			model, err = p.first.LanguageModel(ctx, modelID)
		} else {
			model, err = build(ctx, cred)
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			slog.Warn("Skipping provider account: could not build model", "provider", p.providerCfg.ID, "account", cred.Slot, "error", err)
			continue
		}
		members = append(members, &poolMember{slot: cred.Slot, label: cred.Label, cred: cred, model: model})
	}
	if len(members) == 0 {
		return nil, firstErr
	}
	// A pool is kept even for one account: its cooldowns are what tell
	// the turn to move to a plan fallback when that account runs out.
	slots := make([]string, len(members))
	for i, m := range members {
		slots[i] = m.slot
	}
	deps := accountPoolDeps{
		providerID: p.providerCfg.ID,
		modelID:    modelID,
		tracker:    accountTrackerFor(p.c.cfg.Config().Options.DataDirectory),
		build:      build,
		refresh:    p.c.refreshAccount(p.providerCfg.ID),
		start:      p.c.accountStart(p.providerCfg, slots),
	}
	if opts := p.c.cfg.Config().Options; opts != nil && opts.Arbitrage.IsEnabled() {
		if arb := buildArbiter(opts.DataDirectory, opts.Arbitrage); arb != nil {
			deps.ranker = arb
			deps.observer = arb
		}
	}
	return newAccountPool(deps, members), nil
}

// accountsFor returns the credentials whose plan may use modelID.
func accountsFor(providerCfg config.ProviderConfig, creds []config.Credential, modelID string) []config.Credential {
	var out []config.Credential
	for _, cred := range creds {
		if providerCfg.AccountAllows(cred.Slot, modelID) {
			out = append(out, cred)
		}
	}
	return out
}

// buildProvider builds the provider for providerCfg. A provider with more
// than one account gets a pooledProvider, whose models move to the next
// account when one runs out of quota.
func (c *coordinator) buildProvider(providerCfg config.ProviderConfig, model config.SelectedModel, isSubAgent bool) (fantasy.Provider, error) {
	creds := providerCfg.Credentials()
	if len(creds) < 2 {
		return c.buildSingleProvider(providerCfg, model, isSubAgent)
	}
	var first fantasy.Provider
	var firstErr error
	kept := creds[:0:0]
	for _, cred := range creds {
		if first == nil {
			p, err := c.buildSingleProvider(providerCfg.ForCredential(cred), model, isSubAgent)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			first = p
		}
		kept = append(kept, cred)
	}
	if first == nil {
		return nil, firstErr
	}
	if len(kept) == 1 {
		return first, nil
	}
	return &pooledProvider{c: c, providerCfg: providerCfg, model: model, isSubAgent: isSubAgent, creds: kept, first: first}, nil
}

// accountStart is the member a new pool starts on when no working account
// is recorded: the first one for the sticky strategy, the next in a
// persisted rotation for round_robin. A provider configured only with the
// legacy api_keys list keeps its old round-robin behaviour.
func (c *coordinator) accountStart(providerCfg config.ProviderConfig, slots []string) int {
	strategy := providerCfg.AccountStrategy
	if strategy == "" && len(providerCfg.Accounts) == 0 && len(providerCfg.APIKeys) > 0 {
		strategy = config.AccountStrategyRoundRobin
	}
	if strategy != config.AccountStrategyRoundRobin || c.credentials == nil {
		return 0
	}
	picked := c.credentials.Pick(providerCfg.ID, slots)
	for i, s := range slots {
		if s == picked {
			return i
		}
	}
	return 0
}

// refreshAccount returns the pool's token refresh for providerID: it
// renews one account's token in the config store and returns the account
// as stored afterwards.
func (c *coordinator) refreshAccount(providerID string) func(context.Context, string) (config.Credential, error) {
	return func(ctx context.Context, slot string) (config.Credential, error) {
		if err := c.cfg.RefreshAccountToken(ctx, config.ScopeGlobal, providerID, slot); err != nil {
			return config.Credential{}, err
		}
		pc, ok := c.cfg.Config().Providers.Get(providerID)
		if !ok {
			return config.Credential{}, fmt.Errorf("provider %s is no longer configured", providerID)
		}
		for _, cred := range pc.Credentials() {
			if cred.Slot == slot {
				return cred, nil
			}
		}
		return config.Credential{}, fmt.Errorf("account %s of provider %s is no longer configured", slot, providerID)
	}
}
