package agent

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openrouter"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

// autoSmallCandidateLimit caps how many auto-discovered free/cheap chat
// models are kept as the small-model fallback ladder.
const autoSmallCandidateLimit = 5

// nonChatModelMarkers are ID fragments of models that cannot answer a
// chat prompt at all (OCR, embeddings, speech, image generation). Such
// a model must never be picked for the small role, not even when the
// user selected it by mistake: the small role only runs chat calls
// (titles, permission classification, cheap read-only steps).
var nonChatModelMarkers = []string{
	"ocr",
	"embedding",
	"embed-",
	"rerank",
	"whisper",
	"asr",
	"tts",
	"text-to-speech",
	"speech",
	"guard",
	"image-generation",
	"imagegen",
}

func isNonChatModelID(id string) bool {
	lower := strings.ToLower(id)
	for _, marker := range nonChatModelMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	// Image-generation routes advertise "image" as the product, unlike
	// vision-capable chat models whose IDs only mention it in passing.
	return strings.Contains(lower, "-image") || strings.Contains(lower, "image-")
}

func sameSelectedModel(a, b config.SelectedModel) bool {
	return a.Provider == b.Provider && a.Model == b.Model
}

// explicitSmallUsable reports whether the user's configured small model
// can actually serve chat calls. A model that is missing from its
// provider, on a provider that is not configured, or not a chat model
// at all is treated as unset so resolution can fall through to the
// automatic free/cheap pick (and finally to the large model).
func explicitSmallUsable(cfg *config.Config, sel config.SelectedModel) bool {
	if cfg == nil || sel.Provider == "" || sel.Model == "" {
		return false
	}
	if isNonChatModelID(sel.Model) {
		return false
	}
	provider, ok := cfg.Providers.Get(sel.Provider)
	if !ok || provider.Disable {
		return false
	}
	return slices.ContainsFunc(provider.Models, func(m catwalk.Model) bool { return m.ID == sel.Model })
}

// autoSmallCandidates ranks every chat model on every credentialed
// provider in a single bulk pass over the catalogs. No model is probed
// with a live request: ranking is metadata only (free first, then
// cheapest, preferring the large model's own provider), and a pick
// that fails at runtime is covered by the fallback ladder built from
// the rest of the list.
func autoSmallCandidates(cfg *config.Config, large config.SelectedModel) []config.SelectedModel {
	if cfg == nil || cfg.Providers == nil {
		return nil
	}
	type candidate struct {
		sel     config.SelectedModel
		free    bool
		cost    float64
		same    bool
		context int64
	}
	var candidates []candidate
	now := time.Now()
	for providerID, provider := range cfg.Providers.Seq2() {
		if provider.Disable || len(provider.Credentials()) == 0 {
			continue
		}
		for _, m := range provider.Models {
			if m.ID == "" || isNonChatModelID(m.ID) || m.RetiredAt(now) {
				continue
			}
			if !cfg.IsModelAvailable(providerID, m.ID) {
				continue
			}
			candidates = append(candidates, candidate{
				sel:     config.SelectedModel{Provider: providerID, Model: m.ID},
				free:    m.Free || (m.CostPer1MIn == 0 && m.CostPer1MOut == 0),
				cost:    m.CostPer1MIn + m.CostPer1MOut,
				same:    providerID == large.Provider,
				context: m.ContextWindow,
			})
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.free != b.free {
			if a.free {
				return -1
			}
			return 1
		}
		if a.same != b.same {
			if a.same {
				return -1
			}
			return 1
		}
		if a.cost != b.cost {
			if a.cost < b.cost {
				return -1
			}
			return 1
		}
		if a.context != b.context {
			if a.context > b.context {
				return -1
			}
			return 1
		}
		if a.sel.Provider != b.sel.Provider {
			return strings.Compare(a.sel.Provider, b.sel.Provider)
		}
		return strings.Compare(a.sel.Model, b.sel.Model)
	})

	out := make([]config.SelectedModel, 0, min(len(candidates), autoSmallCandidateLimit))
	seen := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		key := c.sel.Provider + "\x00" + c.sel.Model
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c.sel)
		if len(out) >= autoSmallCandidateLimit {
			break
		}
	}
	return out
}

// resolveSmallSelection decides which model fills the small role. The
// user's explicit choice wins unchanged; anything unusable (unset,
// unconfigured or a non-chat model) falls through to the automatic
// free/cheap ladder and finally to the large model itself, so the
// small role is optional and never blocks a session.
func resolveSmallSelection(cfg *config.Config, large config.SelectedModel) (primary config.SelectedModel, backups []config.SelectedModel) {
	candidates := autoSmallCandidates(cfg, large)
	if explicit, ok := cfg.Models[config.SelectedModelTypeSmall]; ok && explicitSmallUsable(cfg, explicit) {
		backups = slices.DeleteFunc(slices.Clone(candidates), func(c config.SelectedModel) bool {
			return sameSelectedModel(c, explicit)
		})
		return explicit, backups
	} else if ok && explicit.Provider != "" && explicit.Model != "" {
		slog.Warn("Small model is unusable, falling back to automatic selection",
			"provider", explicit.Provider, "model", explicit.Model)
	}
	if len(candidates) > 0 {
		return candidates[0], candidates[1:]
	}
	return large, nil
}

// buildSmallCandidate builds one small-role candidate, mirroring
// buildFallbackChain's single-entry behavior.
func (c *coordinator) buildSmallCandidate(ctx context.Context, modelCfg config.SelectedModel, isSubAgent bool) (Model, error) {
	providerCfg, ok := c.cfg.Config().Providers.Get(modelCfg.Provider)
	if !ok {
		return Model{}, errSmallModelProviderNotConfigured
	}
	var catwalkModel *catwalk.Model
	for _, m := range providerCfg.Models {
		if m.ID == modelCfg.Model {
			catwalkModel = &m
			break
		}
	}
	if catwalkModel == nil {
		return Model{}, errSmallModelNotFound
	}
	provider, err := c.buildProvider(providerCfg, modelCfg, isSubAgent)
	if err != nil {
		return Model{}, err
	}
	modelID := modelCfg.Model
	if modelCfg.Provider == openrouter.Name && isExactoSupported(modelID) {
		modelID += ":exacto"
	}
	languageModel, err := provider.LanguageModel(ctx, modelID)
	if err != nil {
		return Model{}, err
	}
	return Model{
		Model:      languageModel,
		CatwalkCfg: *catwalkModel,
		ModelCfg:   modelCfg,
		FlatRate:   providerCfg.FlatRate,
	}, nil
}

// buildSmallModel builds the small role from the resolved selection:
// the primary first, then each backup, then the large model itself,
// skipping any candidate that fails to build. The configured small
// fallback chain is appended after the automatic ladder.
func (c *coordinator) buildSmallModel(ctx context.Context, primary config.SelectedModel, backups []config.SelectedModel, large config.SelectedModel, isSubAgent bool) (Model, []Model, error) {
	attempts := make([]config.SelectedModel, 0, len(backups)+2)
	attempts = append(attempts, primary)
	for _, b := range backups {
		if !slices.ContainsFunc(attempts, func(s config.SelectedModel) bool { return sameSelectedModel(s, b) }) {
			attempts = append(attempts, b)
		}
	}
	if large.Model != "" && !slices.ContainsFunc(attempts, func(s config.SelectedModel) bool { return sameSelectedModel(s, large) }) {
		attempts = append(attempts, large)
	}

	var built []Model
	var firstErr error
	for _, sel := range attempts {
		if len(built) >= autoSmallCandidateLimit {
			break
		}
		m, err := c.buildSmallCandidate(ctx, sel, isSubAgent)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			slog.Warn("Skipping small model candidate", "provider", sel.Provider, "model", sel.Model, "error", err)
			continue
		}
		built = append(built, m)
	}
	if len(built) == 0 {
		if firstErr == nil {
			firstErr = errSmallModelNotFound
		}
		return Model{}, nil, firstErr
	}

	fallbacks := built[1:]
	for _, m := range c.buildFallbackChain(ctx, config.SelectedModelTypeSmall, isSubAgent) {
		if sameSelectedModel(m.ModelCfg, built[0].ModelCfg) {
			continue
		}
		if slices.ContainsFunc(fallbacks, func(f Model) bool { return sameSelectedModel(f.ModelCfg, m.ModelCfg) }) {
			continue
		}
		fallbacks = append(fallbacks, m)
	}
	return built[0], fallbacks, nil
}
