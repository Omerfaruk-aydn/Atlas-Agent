package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// reviewerModelCandidates returns the models that can serve an independent
// reviewer call, in order of preference: the configured evaluator (the
// "evaluator" role or an equivalent), the session's large model, and the
// configured fallback chain. Duplicate provider/model pairs are dropped and
// entries without a usable model client are skipped, so callers can try the
// next candidate when a model is missing or rejected by its provider.
func (a *sessionAgent) reviewerModelCandidates() []Model {
	var out []Model
	seen := map[string]bool{}
	add := func(m *Model) {
		if m == nil || m.Model == nil {
			return
		}
		key := reviewerModelKey(*m)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, *m)
	}
	add(a.evaluatorModel.Get().v)
	large := a.largeModel.Get()
	add(&large)
	for _, fallback := range a.largeModelFallbacks.Copy() {
		f := fallback
		add(&f)
	}
	return out
}

// reviewerModelKey identifies a model for deduplication and error messages.
func reviewerModelKey(m Model) string {
	provider, name := strings.TrimSpace(m.ModelCfg.Provider), strings.TrimSpace(m.ModelCfg.Model)
	if m.Model != nil {
		if provider == "" {
			provider = m.Model.Provider()
		}
		if name == "" {
			name = m.Model.Model()
		}
	}
	return provider + "/" + name
}

func reviewerModelLabel(m Model) string {
	key := reviewerModelKey(m)
	if key == "/" {
		return "unconfigured model"
	}
	return key
}

// runReviewerWithFallback tries each candidate model until one returns a
// reply. A configured reviewer model that its provider rejects (for example a
// role naming a model the account cannot use) falls through to the session
// model and then the fallback chain, so an independent review or playbook
// generation still works without extra configuration. The used model and
// whether a fallback was needed are returned for callers that persist it.
func (a *sessionAgent) runReviewerWithFallback(ctx context.Context, sessionID string, candidates []Model, system, prompt string, files []fantasy.FilePart, reviewTools []fantasy.AgentTool, maxSteps int) (string, Model, bool, error) {
	if len(candidates) == 0 {
		return "", Model{}, false, errors.New("no usable reviewer model is configured; set a model or the evaluator role")
	}
	var failures []string
	current := a.evaluatorModel.Get().v
	for i, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return "", Model{}, false, err
		}
		reply, err := a.runReviewer(ctx, sessionID, candidate, system, prompt, files, reviewTools, maxSteps)
		if err == nil {
			needAdopt := current == nil || reviewerModelKey(*current) != reviewerModelKey(candidate)
			return reply, candidate, needAdopt, nil
		}
		if ctx.Err() != nil {
			return "", Model{}, false, ctx.Err()
		}
		failures = append(failures, fmt.Sprintf("%s: %v", reviewerModelLabel(candidate), err))
		if i+1 < len(candidates) {
			slog.Warn("Reviewer model failed; trying the next configured model", "session_id", sessionID, "model", reviewerModelLabel(candidate), "error", err)
		}
	}
	return "", Model{}, false, fmt.Errorf("all reviewer models failed: %s", strings.Join(failures, "; "))
}

// adoptReviewerModel remembers a working fallback as the session's evaluator
// model so later audits and reviews reuse it instead of failing on the same
// rejected model again.
func (a *sessionAgent) adoptReviewerModel(model Model) {
	if model.Model == nil {
		return
	}
	if current := a.evaluatorModel.Get().v; current != nil && reviewerModelKey(*current) == reviewerModelKey(model) {
		return
	}
	m := model
	a.evaluatorModel.Set(ptrBox[Model]{v: &m})
}
