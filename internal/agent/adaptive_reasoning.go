package agent

import (
	"reflect"
	"slices"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/anthropic"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/antigravity"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/bedrock"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/google"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelrouter"
)

// Adaptive reasoning spends the configured effort where it matters. While
// the model is only reading (a run of successful read-only tool steps since
// the last instruction) one level less is enough to pick the next file; the
// step after an edit, a failure or a new instruction gets the full effort
// again. The decision is a pure function of the request, so a retry or a
// fallback attempt makes the same choice.

// adaptiveLightSteps is the run of read-only steps that lowers the effort.
const adaptiveLightSteps = 2

// noEffortLevels are levels a downshift never lands on: they switch
// reasoning off rather than making it cheaper.
var noEffortLevels = []string{"", "none", "minimal", "off", "disabled"}

// cacheBoundEffort lists adapters whose prompt cache is invalidated when the
// thinking configuration changes between requests; there a lower effort
// would cost more in cache writes than it saves.
func cacheBoundEffort(adapter string) bool {
	switch adapter {
	case anthropic.Name, bedrock.Name, "claude", "muse":
		return true
	}
	return false
}

// lowerEffort returns the next level below effort in levels, or "" when
// there is none worth using.
func lowerEffort(levels []string, effort string) string {
	i := slices.Index(levels, effort)
	if i <= 0 {
		return ""
	}
	lower := levels[i-1]
	if slices.Contains(noEffortLevels, lower) {
		return ""
	}
	return lower
}

// readOnlyRun counts the trailing assistant steps of prompt that called only
// read-only tools, all of which succeeded, since the last user message.
func readOnlyRun(prompt fantasy.Prompt) int {
	failed := map[string]bool{}
	run := 0
	for i := len(prompt) - 1; i >= 0; i-- {
		msg := prompt[i]
		switch msg.Role {
		case fantasy.MessageRoleUser:
			return run
		case fantasy.MessageRoleTool:
			for _, part := range msg.Content {
				if result, ok := toolResultPart(part); ok {
					if _, isErr := result.Output.(fantasy.ToolResultOutputContentError); isErr {
						failed[result.ToolCallID] = true
					}
				}
			}
		case fantasy.MessageRoleAssistant:
			calls := 0
			for _, part := range msg.Content {
				call, ok := toolCallPart(part)
				if !ok {
					continue
				}
				calls++
				if failed[call.ToolCallID] || !modelrouter.ReadOnlyTool(call.ToolName) {
					return run
				}
			}
			if calls == 0 {
				return run
			}
			run++
		}
	}
	return run
}

// adaptReasoning lowers the effort of one request by a level during a run
// of read-only steps. It changes only requests whose options are exactly
// the ones Atlas built for the model, so caller-supplied options and
// explicit per-request settings are never rewritten.
func (a *sessionAgent) adaptReasoning(call fantasy.Call, model Model) fantasy.Call {
	if a.taskContextConfig == nil || !a.harnessOptions().AdaptiveReasoningEnabled() {
		return call
	}
	if readOnlyRun(call.Prompt) < adaptiveLightSteps {
		return call
	}
	provider, ok := a.taskContextConfig.Config().Providers.Get(model.ModelCfg.Provider)
	adapter := string(adapterType(model, provider))
	// Anthropic-style adapters lose their prompt cache when the thinking
	// setting changes; Gemini and Antigravity bind thought signatures to
	// the exact thinking configuration of the turn.
	if !ok || cacheBoundEffort(adapter) || signatureBoundAdapter(adapter) {
		return call
	}
	lower := lowerEffort(model.CatwalkCfg.ReasoningLevels, effectiveReasoningEffort(model))
	if lower == "" {
		return call
	}
	base, _ := resolveProviderOptions(model, provider)
	if len(call.ProviderOptions) > 0 && !reflect.DeepEqual(call.ProviderOptions, base) {
		return call
	}
	lighter := model
	lighter.ModelCfg.ReasoningEffort = lower
	options, _ := resolveProviderOptions(lighter, provider)
	if reflect.DeepEqual(options, base) {
		return call
	}
	call.ProviderOptions = options
	return call
}

// signatureBoundAdapter reports adapters whose function calls carry opaque
// thought signatures that only the producing model and thinking setting can
// continue.
func signatureBoundAdapter(adapter string) bool {
	return adapter == google.Name || adapter == antigravity.Name
}

// signatureBound reports whether model answers through such an adapter.
func (a *sessionAgent) signatureBound(model Model) bool {
	if a.taskContextConfig == nil {
		return false
	}
	provider, ok := a.taskContextConfig.Config().Providers.Get(model.ModelCfg.Provider)
	return ok && signatureBoundAdapter(string(adapterType(model, provider)))
}

// lightThinkingSteps is how many steps of a resumed request think one level
// less after a reply whose thinking filled the output limit.
const lightThinkingSteps = 3

// lighterThinking lowers the effort of one request by a level, also on
// adapters whose prompt cache depends on the thinking setting: a reply that
// spent the whole output limit thinking wasted far more than a cache write.
// Signature-bound adapters keep their effort, since a changed thinking
// setting makes the provider reject the turn's own signatures.
func (a *sessionAgent) lighterThinking(call fantasy.Call, model Model) fantasy.Call {
	if a.taskContextConfig == nil {
		return call
	}
	provider, ok := a.taskContextConfig.Config().Providers.Get(model.ModelCfg.Provider)
	if !ok || signatureBoundAdapter(string(adapterType(model, provider))) {
		return call
	}
	lower := lowerEffort(model.CatwalkCfg.ReasoningLevels, effectiveReasoningEffort(model))
	if lower == "" {
		return call
	}
	base, _ := resolveProviderOptions(model, provider)
	if len(call.ProviderOptions) > 0 && !reflect.DeepEqual(call.ProviderOptions, base) {
		return call
	}
	lighter := model
	lighter.ModelCfg.ReasoningEffort = lower
	if options, _ := resolveProviderOptions(lighter, provider); !reflect.DeepEqual(options, base) {
		call.ProviderOptions = options
	}
	return call
}
