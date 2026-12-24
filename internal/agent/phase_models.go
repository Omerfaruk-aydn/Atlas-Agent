package agent

import (
	"context"
	"log/slog"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelrouter"
)

// phaseRoleNames are the model_roles entries that opt a work phase into
// phase routing. They match modelrouter.Phase values.
var phaseRoleNames = []string{"exploration", "planning", "implementation", "verification", "review"}

// buildStageModels resolves only explicitly configured phase roles. Returning
// nil preserves the historical single-model session and avoids resolving
// providers that are not needed. An explicit phase_routing.enabled=false
// disables the policy while leaving the roles in config untouched.
func (c *coordinator) buildStageModels(ctx context.Context, isSubAgent bool) func(string) *Model {
	if isSubAgent || c.cfg.Config().Options == nil {
		return nil
	}
	opts := c.cfg.Config().Options
	if opts.PhaseRouting != nil && !opts.PhaseRouting.IsEnabled() {
		return nil
	}
	models := map[string]Model{}
	for _, phase := range phaseRoleNames {
		role, ok := c.cfg.Config().ResolveRole(phase)
		if !ok {
			continue
		}
		resolved, err := c.resolveModel(ctx, role, true)
		if err != nil {
			slog.Warn("Phase model role failed to build; using the session model", "phase", phase, "error", err)
			continue
		}
		models[phase] = resolved
	}
	if len(models) == 0 {
		return nil
	}
	return func(phase string) *Model {
		if model, ok := models[phase]; ok {
			copy := model
			return &copy
		}
		return nil
	}
}

// buildPhaseRouter constructs the cache- and latency-aware transition policy
// from options.phase_routing. A disabled policy yields nil, matching
// buildStageModels, so phase routing is never partially active.
func (c *coordinator) buildPhaseRouter(isSubAgent bool) *modelrouter.PhaseRouter {
	if isSubAgent || c.cfg.Config().Options == nil {
		return nil
	}
	policy := c.cfg.Config().Options.PhaseRouting
	if policy != nil && !policy.IsEnabled() {
		return nil
	}
	return modelrouter.NewPhaseRouter(phaseRouterConfig(policy))
}

// phaseRouterConfig maps the configuration block onto the pure router policy.
func phaseRouterConfig(p *config.PhaseRouting) modelrouter.PhaseConfig {
	if p == nil {
		return modelrouter.PhaseConfig{}
	}
	cfg := modelrouter.PhaseConfig{
		MinDwell:                p.MinDwellSteps,
		MaxSwitches:             p.MaxSwitchesPerTurn,
		DefaultHorizon:          p.DefaultHorizonSteps,
		DefaultOutputTokens:     p.ExpectedOutputTokens,
		LatencyUSDPerMS:         p.LatencyUSDPerMS,
		CrossProviderLatencyMS:  p.CrossProviderLatencyMS,
		CrossProviderCacheScale: p.CrossProviderCacheScale,
		HysteresisUSD:           p.HysteresisUSD,
		OscillationWindow:       p.OscillationWindow,
		OscillationLimit:        p.OscillationLimit,
	}
	if len(p.HorizonSteps) > 0 {
		cfg.Horizon = make(map[modelrouter.Phase]int, len(p.HorizonSteps))
		for key, value := range p.HorizonSteps {
			phase := modelrouter.Phase(strings.ToLower(strings.TrimSpace(key)))
			if phase.Valid() {
				cfg.Horizon[phase] = value
			}
		}
	}
	if len(p.PhaseValueUSD) > 0 {
		cfg.PhaseValueUSD = make(map[modelrouter.Phase]float64, len(p.PhaseValueUSD))
		for key, value := range p.PhaseValueUSD {
			phase := modelrouter.Phase(strings.ToLower(strings.TrimSpace(key)))
			if phase.Valid() {
				cfg.PhaseValueUSD[phase] = value
			}
		}
	}
	return cfg
}
