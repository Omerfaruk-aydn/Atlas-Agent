package agent

import (
	"context"
	"log/slog"
	"slices"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

// maxPlanFallbacks bounds how many models of the same provider back up a
// model its other accounts' plans lack.
const maxPlanFallbacks = 3

// withPlanFallbacks appends a model's plan fallbacks to fallbacks. A
// provider with several accounts may have some whose plan lacks the
// selected model, such as free accounts next to a Pro one. Those accounts
// still serve other models, so when every account able to serve the
// selected model is out, the turn goes on with the strongest model the
// other accounts have instead of stopping. The selected model stays the
// session's model: each new turn starts on it again, and its accounts are
// used as soon as their quota resets.
func (c *coordinator) withPlanFallbacks(ctx context.Context, primary Model, fallbacks []Model, isSubAgent bool) []Model {
	pool, ok := primary.Model.(*accountPool)
	if !ok {
		return fallbacks
	}
	providerCfg, ok := c.cfg.Config().Providers.Get(primary.ModelCfg.Provider)
	if !ok {
		return fallbacks
	}
	var added []Model
	for _, candidate := range planFallbackModels(providerCfg, primary.ModelCfg.Model) {
		if len(added) == maxPlanFallbacks {
			break
		}
		modelCfg := planFallbackConfig(primary.ModelCfg, candidate)
		provider, err := c.buildProvider(providerCfg, modelCfg, isSubAgent)
		if err != nil {
			slog.Warn("Skipping plan fallback: could not build provider", "provider", providerCfg.ID, "model", candidate.ID, "error", err)
			continue
		}
		model, err := provider.LanguageModel(ctx, candidate.ID)
		if err != nil {
			slog.Warn("Skipping plan fallback: could not build model", "provider", providerCfg.ID, "model", candidate.ID, "error", err)
			continue
		}
		added = append(added, Model{
			Model:        model,
			CatwalkCfg:   candidate,
			ModelCfg:     modelCfg,
			FlatRate:     providerCfg.FlatRate,
			planFallback: true,
		})
	}
	if len(added) == 0 {
		return fallbacks
	}
	// Each model but the last has a further plan fallback to move to.
	pool.planFallback.Store(true)
	for _, m := range added[:len(added)-1] {
		if p, ok := m.Model.(*accountPool); ok {
			p.planFallback.Store(true)
		}
	}
	return slices.Concat(fallbacks, added)
}

// planFallbackModels lists, strongest first, the models that accounts
// whose plan lacks selected may use. It is empty when every account may
// use selected, or when no account's model list is known.
func planFallbackModels(providerCfg config.ProviderConfig, selected string) []catwalk.Model {
	var lacking []string
	for _, cred := range providerCfg.Credentials() {
		if !providerCfg.AccountAllows(cred.Slot, selected) {
			lacking = append(lacking, cred.Slot)
		}
	}
	if len(lacking) == 0 {
		return nil
	}
	var out []catwalk.Model
	for _, m := range providerCfg.Models {
		if m.ID == selected {
			continue
		}
		if slices.ContainsFunc(lacking, func(slot string) bool { return providerCfg.AccountAllows(slot, m.ID) }) {
			out = append(out, m)
		}
	}
	return out
}

// planFallbackConfig is the selection for a plan fallback: the session's
// settings that the fallback model supports, without the per-model
// overrides that were tuned for the selected model.
func planFallbackConfig(selected config.SelectedModel, fallback catwalk.Model) config.SelectedModel {
	cfg := config.SelectedModel{Provider: selected.Provider, Model: fallback.ID}
	if fallback.CanReason {
		cfg.Think = selected.Think
		if (selected.ReasoningEffort == config.ReasoningEffortAuto && len(fallback.ReasoningLevels) > 0) || slices.Contains(fallback.ReasoningLevels, selected.ReasoningEffort) {
			cfg.ReasoningEffort = selected.ReasoningEffort
		}
	}
	return cfg
}
