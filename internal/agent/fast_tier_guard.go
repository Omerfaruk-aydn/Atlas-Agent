package agent

import (
	"context"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelrouter"
)

// The router sends cheap steps to a fast model to save cost. To keep that
// from lowering quality, the fast model only reads: a call that could change
// the workspace or anything outside it is not run on a fast step. It returns
// a handoff notice instead and the router moves the next step to the strong
// model, which makes the change itself. The handoff costs one short fast
// step; every edit, command and external action stays with the strong model.

// fastTierHandoff opens the result of a call the fast model handed over.
const fastTierHandoff = "[handoff to strong model]"

type fastTierKey struct{}

// withFastTier marks the context of a step that runs on the router's fast
// model.
func withFastTier(ctx context.Context) context.Context {
	return context.WithValue(ctx, fastTierKey{}, true)
}

func onFastTier(ctx context.Context) bool {
	v, _ := ctx.Value(fastTierKey{}).(bool)
	return v
}

// fastTierTool refuses non read-only calls on fast steps.
type fastTierTool struct {
	fantasy.AgentTool
}

func (t fastTierTool) Run(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	if onFastTier(ctx) && !modelrouter.ReadOnlyTool(t.Info().Name) {
		return fantasy.NewTextErrorResponse(fastTierHandoff + " This step ran on the fast reading model, which does not make changes, so " + t.Info().Name + " was not run and nothing changed. The next step runs on the strong model: make this call again there if it is still the right move."), nil
	}
	return t.AgentTool.Run(ctx, call)
}

// fastTierTools wraps every tool of a step with the fast-step guard. The
// wrapper is inert on steps that run on the strong model.
func fastTierTools(ts []fantasy.AgentTool) []fantasy.AgentTool {
	out := make([]fantasy.AgentTool, len(ts))
	for i, t := range ts {
		out[i] = fastTierTool{AgentTool: t}
	}
	return out
}

// handedOff reports whether the last finished step contains a handoff from
// the fast model.
func handedOff(steps []fantasy.StepResult) bool {
	if len(steps) == 0 {
		return false
	}
	for _, r := range steps[len(steps)-1].Content.ToolResults() {
		if strings.HasPrefix(toolResultOutputString(r.Result), fastTierHandoff) {
			return true
		}
	}
	return false
}

// routedFast reports whether the chain's current step runs on the router's
// fast model.
func (a *sessionAgent) routedFast(chain *modelChain) bool {
	rt := a.router.Load()
	return rt != nil && chain.routed != nil && chain.active == 0 && sameModel(*chain.routed, rt.fast)
}
