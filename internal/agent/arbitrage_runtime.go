package agent

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelrouter"
)

// arbitrageResolveTimeout bounds building the model of a route the arbiter
// picked.
const arbitrageResolveTimeout = 30 * time.Second

// arbitrageRuntime is the resolved state of model arbitrage for one session
// agent: the arbiter and what it needs to turn a picked route into a model.
// It is nil while options.arbitrage is off.
type arbitrageRuntime struct {
	arbiter *arbitrage.Arbiter
	arbCfg  *config.Arbitrage
	dataDir string
	config  func() *config.Config
	// resolve builds the model of one route; fast marks the cheap tier.
	resolve func(provider, model string, fast bool) (Model, error)

	mu     sync.Mutex
	models map[string]Model
}

// model returns the built model of a route, building it once.
func (r *arbitrageRuntime) model(provider, model string, fast bool) (Model, error) {
	key := provider + "/" + model
	r.mu.Lock()
	cached, ok := r.models[key]
	r.mu.Unlock()
	if ok {
		return cached, nil
	}
	built, err := r.resolve(provider, model, fast)
	if err != nil {
		return Model{}, err
	}
	r.mu.Lock()
	if r.models == nil {
		r.models = make(map[string]Model)
	}
	r.models[key] = built
	r.mu.Unlock()
	return built, nil
}

// SetArbitrage installs, replaces or (with nil) removes model arbitrage. It
// is safe to call while turns are running.
func (a *sessionAgent) SetArbitrage(rt *arbitrageRuntime) {
	a.arbitrage.Store(rt)
}

// arbitrageSetter is implemented by session agents that can arbitrate. The
// SessionAgent interface stays unchanged so test doubles need no new method.
type arbitrageSetter interface {
	SetArbitrage(*arbitrageRuntime)
}

// buildArbitrage resolves options.arbitrage into a runtime, or nil when it
// is off.
func (c *coordinator) buildArbitrage() *arbitrageRuntime {
	cfg := c.cfg.Config()
	if cfg == nil || cfg.Options == nil || !cfg.Options.Arbitrage.IsEnabled() {
		return nil
	}
	arb := buildArbiter(cfg.Options.DataDirectory, cfg.Options.Arbitrage)
	if arb == nil {
		return nil
	}
	return &arbitrageRuntime{
		arbiter: arb,
		arbCfg:  cfg.Options.Arbitrage,
		dataDir: cfg.Options.DataDirectory,
		config:  c.cfg.Config,
		resolve: func(provider, model string, fast bool) (Model, error) {
			ctx, cancel := context.WithTimeout(context.Background(), arbitrageResolveTimeout)
			defer cancel()
			return c.resolveModel(ctx, config.SelectedModel{Provider: provider, Model: model}, fast)
		},
	}
}

// applyArbitrage installs arbitrage on agent when it supports it.
func (c *coordinator) applyArbitrage(agent SessionAgent) {
	if setter, ok := agent.(arbitrageSetter); ok {
		setter.SetArbitrage(c.buildArbitrage())
	}
}

// arbitrateStep lets the arbiter replace the model the router chose for a
// step with an equivalent, cheaper or warmer route of the same tier. It
// returns chosen unchanged when arbitrage is off, has no candidates for the
// tier, keeps the current route, or the picked route cannot be built.
func (a *sessionAgent) arbitrateStep(sessionID string, tier modelrouter.Tier, chosen Model, chain *modelChain, messages []fantasy.Message, contextTokens int64) Model {
	rt := a.arbitrage.Load()
	if rt == nil {
		return chosen
	}
	cfg := rt.config()
	cands := buildArbitrageCandidates(cfg, rt.arbCfg, accountTrackerFor(rt.dataDir), string(tier))
	if len(cands) == 0 {
		return chosen
	}
	cur := chain.Current()
	curKey := arbitrage.CandidateKey{
		Provider: cur.ModelCfg.Provider,
		Account:  config.PrimaryAccountSlot,
		Model:    cur.ModelCfg.Model,
	}
	dec := rt.arbiter.Decide(arbitrage.StepRequest{
		SessionID:             sessionID,
		Tier:                  string(tier),
		Current:               curKey,
		Candidates:            cands,
		EstimatedInputTokens:  contextTokens,
		EstimatedOutputTokens: 1024,
		ContextTokens:         contextTokens,
		NeedsImages:           hasImageParts(messages),
		Now:                   time.Now(),
	})
	recordArbitrageDecision(a.harness, sessionID, string(tier), curKey, dec)
	if !dec.Found || !dec.Switched {
		return chosen
	}
	if dec.Selected.Provider == chosen.ModelCfg.Provider && dec.Selected.Model == chosen.ModelCfg.Model {
		return chosen
	}
	picked, err := rt.model(dec.Selected.Provider, dec.Selected.Model, tier == modelrouter.TierFast)
	if err != nil || picked.Model == nil || a.signatureBound(picked) {
		return chosen
	}
	return picked
}

// noteArbitrageStep records what a finished step left in the provider's
// prompt cache, so the arbiter can prefer the warm route next time.
func (a *sessionAgent) noteArbitrageStep(sessionID string, chain *modelChain, usage fantasy.Usage, estimated bool) {
	rt := a.arbitrage.Load()
	if rt == nil || estimated {
		return
	}
	cur := chain.Current()
	rt.arbiter.Store().RecordCacheWarmth(
		sessionID,
		arbitrage.CandidateKey{Provider: cur.ModelCfg.Provider, Account: config.PrimaryAccountSlot, Model: cur.ModelCfg.Model},
		usage.InputTokens+usage.CacheReadTokens+usage.CacheCreationTokens,
		usage.CacheCreationLongTokens,
		time.Now(),
	)
}

// arbitrageSwarmRef picks the route of a swarm worker of the given role from
// its configured equivalence class. It returns a "provider/model" reference
// that resolves as a model role, or "" when arbitrage is off or has no
// candidate for the role.
func (c *coordinator) arbitrageSwarmRef(sessionID, role string) string {
	cfg := c.cfg.Config()
	if cfg == nil || cfg.Options == nil || !cfg.Options.Arbitrage.IsEnabled() {
		return ""
	}
	opts := cfg.Options
	cands := buildArbitrageCandidates(cfg, opts.Arbitrage, accountTrackerFor(opts.DataDirectory), role)
	if len(cands) == 0 {
		return ""
	}
	arb := buildArbiter(opts.DataDirectory, opts.Arbitrage)
	if arb == nil {
		return ""
	}
	dec := arb.PickForRole(sessionID, role, cands, 8000, 1024, time.Now())
	recordArbitrageDecision(harnessmetrics.New(harnessDataDir(c.cfg, c.cfg.WorkingDir())), sessionID, role, arbitrage.CandidateKey{}, dec)
	if !dec.Found {
		return ""
	}
	ref := fmt.Sprintf("%s/%s", dec.Selected.Provider, dec.Selected.Model)
	if _, ok := cfg.ResolveRole(ref); !ok {
		return ""
	}
	return ref
}
