package agent

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelrouter"
)

// Phase routing is opt-in through exploration, planning, implementation,
// verification and review model roles. The phase is inferred from completed
// tool work; a role change happens only before a new model step, never while a
// request or tool call is in flight. The transition policy in modelrouter
// weighs prompt cache priming, learned latency and the expected steps left in
// the phase before moving to the configured role model.
func workPhase(messages fantasy.Prompt) string {
	if len(messages) == 0 {
		return string(modelrouter.ClassifyPhase(modelrouter.PhaseSignal{}))
	}
	var steps []modelrouter.Step
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != fantasy.MessageRoleAssistant {
			continue
		}
		var calls []modelrouter.ToolCall
		for _, part := range messages[i].Content {
			call, ok := part.(fantasy.ToolCallPart)
			if !ok {
				continue
			}
			calls = append(calls, modelrouter.ToolCall{Name: call.ToolName})
		}
		if len(calls) > 0 {
			steps = append(steps, modelrouter.Step{Calls: calls})
		}
		break
	}
	return string(modelrouter.ClassifyPhase(modelrouter.PhaseSignal{Steps: steps}))
}

// phaseSignalFromSteps turns completed provider steps into the deterministic
// phase signal: tool names, failure flags and clipped output.
func phaseSignalFromSteps(prompt string, steps []fantasy.StepResult) modelrouter.PhaseSignal {
	signal := modelrouter.PhaseSignal{Prompt: prompt}
	for _, step := range steps {
		results := make(map[string]fantasy.ToolResultContent)
		for _, result := range step.Content.ToolResults() {
			results[result.ToolCallID] = result
		}
		converted := modelrouter.Step{}
		for _, call := range step.Content.ToolCalls() {
			entry := modelrouter.ToolCall{Name: call.ToolName}
			if result, ok := results[call.ToolCallID]; ok {
				_, failed := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentError](result.Result)
				entry.Failed = failed
				output := toolResultOutputString(result.Result)
				if len(output) > routerOutputClip {
					output = output[:routerOutputClip]
				}
				entry.Output = output
			}
			converted.Calls = append(converted.Calls, entry)
		}
		signal.Steps = append(signal.Steps, converted)
	}
	return signal
}

// phaseModelInfo projects a resolved model onto the router's cost and
// latency view.
func phaseModelInfo(model Model) modelrouter.PhaseModelInfo {
	c := model.CatwalkCfg
	return modelrouter.PhaseModelInfo{
		Provider: model.ModelCfg.Provider,
		Model:    model.ModelCfg.Model,
		Effort:   model.ModelCfg.ReasoningEffort,
		Prices: modelrouter.Prices{
			In:         c.CostPer1MIn,
			Out:        c.CostPer1MOut,
			CacheRead:  c.CostPer1MOutCached,
			CacheWrite: c.CostPer1MInCached,
		},
		Window: c.ContextWindow,
	}
}

func sameModel(a, b Model) bool {
	return a.ModelCfg.Provider == b.ModelCfg.Provider && a.ModelCfg.Model == b.ModelCfg.Model && a.ModelCfg.ReasoningEffort == b.ModelCfg.ReasoningEffort
}

// ensurePhaseRouter returns the shared router, lazily creating a default one
// for tests or callers that injected stage models without a coordinator.
func (a *sessionAgent) ensurePhaseRouter() *modelrouter.PhaseRouter {
	a.phaseRouterMu.Lock()
	defer a.phaseRouterMu.Unlock()
	if a.phaseRouter == nil {
		a.phaseRouter = modelrouter.NewPhaseRouter(modelrouter.PhaseConfig{})
	}
	return a.phaseRouter
}

func (a *sessionAgent) phaseCachedTokens(sessionID, modelKey string) int64 {
	a.phaseTokenMu.Lock()
	defer a.phaseTokenMu.Unlock()
	if a.phaseTokens == nil {
		return 0
	}
	return a.phaseTokens[sessionID+"\x00"+modelKey]
}

// observePhaseUsage remembers the prompt size the model just held (and so
// can still serve from cache on a return visit) and feeds the observed step
// latency into the router.
func (a *sessionAgent) observePhaseUsage(sessionID string, model Model, promptTokens int64, elapsed time.Duration) {
	if model.ModelCfg.Provider == "" && model.ModelCfg.Model == "" {
		return
	}
	key := phaseModelInfo(model).ModelKey()
	if router := a.phaseRouter; router != nil {
		if elapsed > 0 {
			router.ObserveLatency(key, elapsed.Milliseconds())
		}
	}
	if promptTokens <= 0 {
		return
	}
	a.phaseTokenMu.Lock()
	if a.phaseTokens == nil {
		a.phaseTokens = map[string]int64{}
	}
	a.phaseTokens[sessionID+"\x00"+key] = promptTokens
	a.phaseTokenMu.Unlock()
}

// phaseStepContext is the input of one phase routing decision.
type phaseStepContext struct {
	SessionID     string
	Prompt        string
	Steps         []fantasy.StepResult
	StepNumber    int
	ContextTokens int64
}

// routePhaseStep selects the model for the coming step from the configured
// phase roles. It returns true when the phase policy owns this step's model,
// so the fast/strong router must not override it.
func (a *sessionAgent) routePhaseStep(chain *modelChain, primary Model, sc phaseStepContext) bool {
	if a.stageModels == nil {
		return false
	}
	signal := phaseSignalFromSteps(sc.Prompt, sc.Steps)
	phase := modelrouter.ClassifyPhase(signal)
	selected := a.stageModels(string(phase))
	candidate := primary
	if selected != nil {
		candidate = *selected
	}
	current := chain.Current()
	if selected == nil && sameModel(current, primary) {
		// No role for this phase and the session is already on its primary
		// model: nothing for the phase policy to decide.
		return false
	}
	if sc.StepNumber > 0 && (a.signatureBound(current) || a.signatureBound(candidate)) {
		reason := "signature-bound model cannot switch mid-turn"
		a.recordPhaseDecision(sc.SessionID, modelrouter.PhaseDecision{
			Phase: phase, Switch: false, Reason: reason,
			From: phaseModelInfo(current).ConfigKey(), To: phaseModelInfo(current).ConfigKey(),
			FromModel: phaseModelInfo(current).ModelKey(), ToModel: phaseModelInfo(current).ModelKey(),
		})
		return !sameModel(current, primary)
	}
	router := a.ensurePhaseRouter()
	contextTokens := max(sc.ContextTokens, 0)
	candidateInfo := phaseModelInfo(candidate)
	decision := router.Decide(sc.SessionID, modelrouter.PhaseInput{
		SessionID:             sc.SessionID,
		StepNumber:            sc.StepNumber,
		NewTurn:               sc.StepNumber == 0,
		Phase:                 phase,
		Current:               phaseModelInfo(current),
		Candidate:             candidateInfo,
		ContextTokens:         contextTokens,
		CandidateCachedTokens: a.phaseCachedTokens(sc.SessionID, candidateInfo.ModelKey()),
		Urgent:                modelrouter.HasFailureSignal(signal),
	})
	a.recordPhaseDecision(sc.SessionID, decision)
	if decision.Switch {
		chain.RoutePhase(candidate)
	}
	return decision.Switch || !sameModel(chain.Current(), primary)
}

func (a *sessionAgent) recordPhaseDecision(sessionID string, d modelrouter.PhaseDecision) {
	a.sessionTrace(sessionID).setPhase(string(d.Phase))
	meta := map[string]string{
		"from":                d.From,
		"to":                  d.To,
		"model_from":          d.FromModel,
		"model_to":            d.ToModel,
		"horizon_steps":       strconv.Itoa(d.HorizonSteps),
		"saving_usd":          fmt.Sprintf("%.6f", d.EstimatedSavingUSD),
		"cache_penalty_usd":   fmt.Sprintf("%.6f", d.CachePenaltyUSD),
		"latency_penalty_usd": fmt.Sprintf("%.6f", d.LatencyPenaltyUSD),
		"quality_value_usd":   fmt.Sprintf("%.6f", d.QualityValueUSD),
		"net_benefit_usd":     fmt.Sprintf("%.6f", d.NetBenefitUSD),
		"switches_this_turn":  strconv.Itoa(d.SwitchesThisTurn),
		"cross_provider":      strconv.FormatBool(d.CrossProvider),
	}
	outcome := "keep"
	if d.Switch {
		outcome = "switch"
	}
	a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
		Kind: string(harnessmetrics.PhaseRoute), Name: string(d.Phase), Outcome: outcome, Reason: d.Reason, Meta: meta,
	})
	if d.Switch {
		attrs := map[string]string{
			"phase": string(d.Phase), "provider": strings.SplitN(d.ToModel, "/", 2)[0],
			"model": strings.SplitN(d.To, "#", 2)[0], "from": d.From, "to": d.To,
			"reason": d.Reason, "net_benefit_usd": meta["net_benefit_usd"],
			"cache_penalty_usd": meta["cache_penalty_usd"], "latency_penalty_usd": meta["latency_penalty_usd"],
		}
		a.recordHarness(harnessmetrics.ModelStage, sessionID, attrs)
	}
}

// selectWorkPhase is the prompt-only compatibility entry point used by tests.
// The live step path calls routePhaseStep with the completed provider steps.
func (a *sessionAgent) selectWorkPhase(chain *modelChain, primary Model, messages fantasy.Prompt, sessionID string) {
	phase := workPhase(messages)
	if a.stageModels == nil {
		return
	}
	selected := a.stageModels(phase)
	candidate := primary
	if selected != nil {
		candidate = *selected
	}
	current := chain.Current()
	if selected == nil && sameModel(current, primary) {
		return
	}
	decision := a.ensurePhaseRouter().Decide(sessionID, modelrouter.PhaseInput{
		SessionID: sessionID,
		Phase:     modelrouter.Phase(phase),
		Current:   phaseModelInfo(current),
		Candidate: phaseModelInfo(candidate),
	})
	// Phase switches on the compatibility path bypass the cost policy when
	// prices are unknown; the live path is the one with full context.
	if !decision.Switch && selected != nil {
		slog.Debug("Phase router kept the current model", "phase", phase, "reason", decision.Reason)
	}
	a.recordPhaseDecision(sessionID, decision)
	if decision.Switch {
		chain.RoutePhase(candidate)
	}
}
