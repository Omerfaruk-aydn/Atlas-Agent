package modelrouter

import (
	"fmt"
	"math"
	"strings"
	"sync"
)

// Phase is the stage of work a model step is performing. Each phase may be
// mapped to its own model and reasoning effort through model roles, and the
// phase router decides when moving to that model is worth the prompt cache
// and latency it costs.
type Phase string

// The five work phases. They match the model role names resolved by the
// coordinator, so configuring model_roles.planning or model_roles.verification
// is enough to opt a phase into routing.
const (
	PhaseExploration    Phase = "exploration"
	PhasePlanning       Phase = "planning"
	PhaseImplementation Phase = "implementation"
	PhaseVerification   Phase = "verification"
	PhaseReview         Phase = "review"
)

// AllPhases lists every phase in lifecycle order.
var AllPhases = []Phase{
	PhaseExploration, PhasePlanning, PhaseImplementation, PhaseVerification, PhaseReview,
}

// Valid reports whether p is a known phase.
func (p Phase) Valid() bool {
	for _, known := range AllPhases {
		if p == known {
			return true
		}
	}
	return false
}

// Defaults for PhaseConfig fields left at zero.
const (
	DefaultPhaseMinDwell           = 2
	DefaultPhaseMaxSwitches        = 6
	DefaultPhaseHorizon            = 3
	DefaultPhaseOutputTokens       = 800
	DefaultLatencyUSDPerMS         = 0.000002
	DefaultCrossProviderLatencyMS  = 1500
	DefaultCrossProviderCacheScale = 1.25
	DefaultPhaseOscillationWindow  = 6
	DefaultPhaseOscillationLimit   = 3
	DefaultPhaseLatencyMS          = 2000
	DefaultPhaseLatencySmoothing   = 0.3
)

// DefaultPhaseValues is the USD-equivalent value per step of running a phase
// on its configured role model rather than keeping the current model. A phase
// with a cheap role needs no bonus to win on token cost; a phase with a
// stronger, more expensive role uses this value to justify the switch when
// the expected number of steps in the phase earns it back. Configure
// PhaseValueUSD to tune it per project.
func defaultPhaseValue(p Phase) float64 {
	switch p {
	case PhasePlanning:
		return 0.02
	case PhaseImplementation:
		return 0.03
	case PhaseVerification:
		return 0.04
	case PhaseReview:
		return 0.04
	default:
		return 0
	}
}

// PhaseModelInfo describes one candidate model for a step.
type PhaseModelInfo struct {
	Provider string
	Model    string
	Effort   string
	Prices   Prices
	Window   int64
	// LatencyMS is the configured or measured step latency. Zero uses the
	// router's learned latency for this model, or DefaultPhaseLatencyMS.
	LatencyMS int64
}

// ModelKey identifies the provider model, which is the unit prompt caches
// and prices belong to. Changing only reasoning effort does not change it.
func (m PhaseModelInfo) ModelKey() string {
	return m.Provider + "/" + m.Model
}

// ConfigKey identifies the exact model configuration including reasoning
// effort. Two configs with the same key need no switch.
func (m PhaseModelInfo) ConfigKey() string {
	key := m.ModelKey()
	if strings.TrimSpace(m.Effort) != "" {
		key += "#" + m.Effort
	}
	return key
}

// Empty reports whether the candidate names no model.
func (m PhaseModelInfo) Empty() bool {
	return strings.TrimSpace(m.Provider) == "" && strings.TrimSpace(m.Model) == ""
}

// PhaseConfig tunes the phase transition policy. Zero values select defaults.
type PhaseConfig struct {
	// MinDwell is the minimum number of model steps between two phase model
	// switches. It keeps a short phase from bouncing the prompt cache.
	MinDwell int
	// MaxSwitches bounds how many phase model switches one turn may make.
	MaxSwitches int
	// DefaultHorizon is the assumed number of remaining steps in a phase
	// when the caller does not provide a better estimate.
	DefaultHorizon int
	// Horizon maps a phase to its own expected remaining steps. A value at
	// or below zero falls back to DefaultHorizon.
	Horizon map[Phase]int
	// DefaultOutputTokens is the expected output size used to price one step
	// when the caller does not estimate it.
	DefaultOutputTokens int64
	// LatencyUSDPerMS converts latency into dollars so a slower model costs
	// more than a faster one at the same token price. Zero selects
	// DefaultLatencyUSDPerMS.
	LatencyUSDPerMS float64
	// CrossProviderLatencyMS is the one-off first-step latency penalty of
	// switching providers, whose prompt formats are re-encoded.
	CrossProviderLatencyMS int64
	// CrossProviderCacheScale multiplies the cache priming penalty when the
	// switch crosses providers.
	CrossProviderCacheScale float64
	// PhaseValueUSD is the USD-equivalent quality value per step of using a
	// phase's configured role model. Missing phases use the built-in
	// defaults; a zero value disables the bonus for that phase.
	PhaseValueUSD map[Phase]float64
	// HysteresisUSD is the minimum net benefit a switch must show. A zero
	// value means any positive net benefit is enough.
	HysteresisUSD float64
	// OscillationWindow is how many recent model steps count when detecting
	// a model pair being switched back and forth.
	OscillationWindow int
	// OscillationLimit is how often the same model pair may switch inside
	// the window before switches require a larger net benefit.
	OscillationLimit int
	// DefaultLatencyMS is the latency assumed for a model with no configured
	// or learned latency.
	DefaultLatencyMS int64
}

func positiveOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func (c PhaseConfig) minDwell() int { return positiveOr(c.MinDwell, DefaultPhaseMinDwell) }

func (c PhaseConfig) maxSwitches() int { return positiveOr(c.MaxSwitches, DefaultPhaseMaxSwitches) }

func (c PhaseConfig) defaultHorizon() int {
	return positiveOr(c.DefaultHorizon, DefaultPhaseHorizon)
}

func (c PhaseConfig) horizonFor(p Phase) int {
	if h := c.Horizon[p]; h > 0 {
		return h
	}
	return c.defaultHorizon()
}

func (c PhaseConfig) outputTokens() int64 {
	if c.DefaultOutputTokens > 0 {
		return c.DefaultOutputTokens
	}
	return DefaultPhaseOutputTokens
}

func (c PhaseConfig) latencyUSDPerMS() float64 {
	if c.LatencyUSDPerMS > 0 {
		return c.LatencyUSDPerMS
	}
	return DefaultLatencyUSDPerMS
}

func (c PhaseConfig) crossProviderLatencyMS() int64 {
	if c.CrossProviderLatencyMS > 0 {
		return c.CrossProviderLatencyMS
	}
	return DefaultCrossProviderLatencyMS
}

func (c PhaseConfig) crossProviderCacheScale() float64 {
	if c.CrossProviderCacheScale >= 1 {
		return c.CrossProviderCacheScale
	}
	return DefaultCrossProviderCacheScale
}

func (c PhaseConfig) phaseValue(p Phase) float64 {
	if v, ok := c.PhaseValueUSD[p]; ok {
		return math.Max(0, v)
	}
	return defaultPhaseValue(p)
}

func (c PhaseConfig) oscillationWindow() int {
	return positiveOr(c.OscillationWindow, DefaultPhaseOscillationWindow)
}

func (c PhaseConfig) oscillationLimit() int {
	return positiveOr(c.OscillationLimit, DefaultPhaseOscillationLimit)
}

func (c PhaseConfig) defaultLatencyMS() int64 {
	if c.DefaultLatencyMS > 0 {
		return c.DefaultLatencyMS
	}
	return DefaultPhaseLatencyMS
}

// PhaseInput is everything one phase transition decision reads.
type PhaseInput struct {
	SessionID string
	// StepNumber is the zero-based step inside the current turn.
	StepNumber int
	// NewTurn marks the first decision of a turn so per-turn counters reset.
	NewTurn bool
	// Phase is the phase inferred from the conversation and tool evidence.
	Phase Phase
	// Current is the model currently serving the step.
	Current PhaseModelInfo
	// Candidate is the model configured for Phase. Empty keeps Current.
	Candidate PhaseModelInfo
	// ContextTokens is the latest request size.
	ContextTokens int64
	// ExpectedOutputTokens is the expected reply size; zero uses the config.
	ExpectedOutputTokens int64
	// CandidateCachedTokens is how much of the context the candidate model
	// still holds in its prompt cache from earlier steps.
	CandidateCachedTokens int64
	// HorizonSteps overrides the configured expected steps in this phase.
	HorizonSteps int
	// Urgent marks a failing check or other hard signal: dwell and
	// oscillation guards are waived, cost accounting still applies.
	Urgent bool
}

// PhaseDecision is the outcome of one phase transition decision and its
// cost accounting, suitable for trace metrics.
type PhaseDecision struct {
	Phase                Phase
	Switch               bool
	Reason               string
	From                 string
	To                   string
	FromModel            string
	ToModel              string
	HorizonSteps         int
	EstimatedSavingUSD   float64
	CachePenaltyUSD      float64
	LatencyPenaltyUSD    float64
	QualityValueUSD      float64
	NetBenefitUSD        float64
	StepsSinceSwitch     int
	SwitchesThisTurn     int
	CrossProvider        bool
	CandidateCachedToken int64
}

type phaseSwitch struct {
	step int
	from string
	to   string
}

type phaseState struct {
	initialized      bool
	lastStepNumber   int
	stepsSinceSwitch int
	switchesThisTurn int
	call             int
	history          []phaseSwitch
}

// PhaseRouter holds per-session phase transition state and learned model
// latencies. It is safe for concurrent use. It has no model or provider
// dependencies so its policy can be tested exhaustively.
type PhaseRouter struct {
	cfg       PhaseConfig
	mu        sync.Mutex
	sessions  map[string]*phaseState
	latencies map[string]float64
}

// NewPhaseRouter returns a router with cfg; zero fields take defaults.
func NewPhaseRouter(cfg PhaseConfig) *PhaseRouter {
	return &PhaseRouter{cfg: cfg, sessions: map[string]*phaseState{}, latencies: map[string]float64{}}
}

// Config returns the effective configuration.
func (r *PhaseRouter) Config() PhaseConfig {
	if r == nil {
		return PhaseConfig{}
	}
	return r.cfg
}

// ObserveLatency records one completed step duration for modelKey and folds
// it into an exponential moving average used by later transition decisions.
func (r *PhaseRouter) ObserveLatency(modelKey string, ms int64) {
	if r == nil || modelKey == "" || ms <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	prev, ok := r.latencies[modelKey]
	if !ok {
		r.latencies[modelKey] = float64(ms)
		return
	}
	r.latencies[modelKey] = prev + DefaultPhaseLatencySmoothing*(float64(ms)-prev)
}

// LearnedLatency returns the learned latency in milliseconds and whether one
// was observed for modelKey.
func (r *PhaseRouter) LearnedLatency(modelKey string) (int64, bool) {
	if r == nil {
		return 0, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ms, ok := r.latencies[modelKey]
	if !ok {
		return 0, false
	}
	return int64(math.Round(ms)), true
}

// Forget drops one session's phase state.
func (r *PhaseRouter) Forget(sessionID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, sessionID)
}

// Decide returns the phase transition for one model step.
func (r *PhaseRouter) Decide(sessionID string, in PhaseInput) PhaseDecision {
	if r == nil {
		return PhaseDecision{Phase: in.Phase, Reason: "no phase router"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.sessions[sessionID]
	if st == nil {
		st = &phaseState{lastStepNumber: in.StepNumber - 1, stepsSinceSwitch: r.cfg.minDwell()}
		r.sessions[sessionID] = st
	}
	if in.NewTurn || (st.initialized && in.StepNumber < st.lastStepNumber) {
		st.switchesThisTurn = 0
		st.history = nil
		// A new turn may enter its phase model immediately; the provider's
		// cache from the previous turn is not assumed to survive anyway.
		st.stepsSinceSwitch = r.cfg.minDwell()
	}
	if st.initialized && !in.NewTurn {
		st.stepsSinceSwitch++
	}
	st.call++
	st.lastStepNumber = in.StepNumber
	st.initialized = true

	d := r.choose(st, in)
	d.Phase = in.Phase
	d.From = in.Current.ConfigKey()
	d.FromModel = in.Current.ModelKey()
	d.To = in.Candidate.ConfigKey()
	d.ToModel = in.Candidate.ModelKey()
	d.StepsSinceSwitch = st.stepsSinceSwitch
	d.SwitchesThisTurn = st.switchesThisTurn
	if d.Switch {
		st.stepsSinceSwitch = 0
		st.switchesThisTurn++
		st.history = append(st.history, phaseSwitch{step: st.call, from: in.Current.ModelKey(), to: in.Candidate.ModelKey()})
		window := r.cfg.oscillationWindow()
		if len(st.history) > window {
			st.history = st.history[len(st.history)-window:]
		}
	} else {
		// The caller keeps the current model, so its model-key cache view
		// remains valid for subsequent decisions.
		d.To = in.Current.ConfigKey()
		d.ToModel = in.Current.ModelKey()
	}
	d.SwitchesThisTurn = st.switchesThisTurn
	return d
}

func (r *PhaseRouter) effectiveLatency(m PhaseModelInfo) int64 {
	if m.LatencyMS > 0 {
		return m.LatencyMS
	}
	if ms, ok := r.latencies[m.ModelKey()]; ok && ms > 0 {
		return int64(math.Round(ms))
	}
	return r.cfg.defaultLatencyMS()
}

func cacheReadPrice(p Prices) float64 {
	if p.CacheRead > 0 {
		return p.CacheRead
	}
	return p.In
}

func stepTokenCost(p Prices, contextTokens, outputTokens int64) float64 {
	return cacheReadPrice(p)*float64(contextTokens)/1e6 + p.Out*float64(outputTokens)/1e6
}

func (r *PhaseRouter) choose(st *phaseState, in PhaseInput) PhaseDecision {
	d := PhaseDecision{}
	if in.Phase == "" {
		d.Reason = "no phase inferred"
		return d
	}
	if in.Candidate.Empty() {
		d.Reason = "no phase role model configured"
		return d
	}
	if in.Current.ConfigKey() == in.Candidate.ConfigKey() {
		d.Reason = "already on the phase model"
		return d
	}
	if in.Candidate.Window > 0 && in.ContextTokens > 0 && in.ContextTokens*10 > in.Candidate.Window*9 {
		d.Reason = "context exceeds the phase model window"
		return d
	}
	if !in.Urgent && st.stepsSinceSwitch < r.cfg.minDwell() {
		d.Reason = fmt.Sprintf("dwell keeps the prompt cache warm (%d of %d steps)", st.stepsSinceSwitch, r.cfg.minDwell())
		return d
	}
	if !in.Urgent && st.switchesThisTurn >= r.cfg.maxSwitches() {
		d.Reason = "phase switch budget for this turn is exhausted"
		return d
	}

	horizon := in.HorizonSteps
	if horizon <= 0 {
		horizon = r.cfg.horizonFor(in.Phase)
	}
	d.HorizonSteps = horizon
	d.CrossProvider = in.Current.Provider != in.Candidate.Provider
	d.CandidateCachedToken = clampInt64(in.CandidateCachedTokens, 0, maxInt64(in.ContextTokens, 0))
	d.QualityValueUSD = r.cfg.phaseValue(in.Phase)

	if !in.Current.Prices.Known() || !in.Candidate.Prices.Known() || in.ContextTokens <= 0 {
		// Without prices the policy cannot prove a switch is wasteful; an
		// explicitly configured phase role is trusted.
		d.Switch = true
		d.Reason = "phase role configured; token cost model unavailable"
		return d
	}

	outputTokens := in.ExpectedOutputTokens
	if outputTokens <= 0 {
		outputTokens = r.cfg.outputTokens()
	}
	staying := float64(horizon) * stepTokenCost(in.Current.Prices, in.ContextTokens, outputTokens)
	switching := float64(horizon) * stepTokenCost(in.Candidate.Prices, in.ContextTokens, outputTokens)
	d.EstimatedSavingUSD = staying - switching

	cachePenalty := 0.0
	if in.Current.ModelKey() != in.Candidate.ModelKey() {
		uncached := float64(maxInt64(0, in.ContextTokens-d.CandidateCachedToken))
		writePrice := math.Max(in.Candidate.Prices.CacheWrite, in.Candidate.Prices.In)
		unit := math.Max(0, writePrice-cacheReadPrice(in.Candidate.Prices))
		cachePenalty = uncached / 1e6 * unit
		if d.CrossProvider {
			cachePenalty *= r.cfg.crossProviderCacheScale()
		}
	}
	d.CachePenaltyUSD = cachePenalty

	overheadLatency := int64(0)
	if d.CrossProvider {
		overheadLatency = r.cfg.crossProviderLatencyMS()
	}
	stayLatency := float64(horizon) * float64(r.effectiveLatency(in.Current))
	switchLatency := float64(horizon)*float64(r.effectiveLatency(in.Candidate)) + float64(overheadLatency)
	d.LatencyPenaltyUSD = (switchLatency - stayLatency) * r.cfg.latencyUSDPerMS()

	d.NetBenefitUSD = d.EstimatedSavingUSD + d.QualityValueUSD - d.CachePenaltyUSD - d.LatencyPenaltyUSD
	threshold := r.cfg.HysteresisUSD
	if !in.Urgent {
		if r.reversalCount(st, in) >= r.cfg.oscillationLimit() {
			threshold = maxFloat(threshold, math.Abs(d.CachePenaltyUSD)+r.cfg.HysteresisUSD)
			if d.NetBenefitUSD <= threshold {
				d.Reason = "oscillation guard: switching this model pair back and forth does not pay off"
				return d
			}
		}
	}
	if d.NetBenefitUSD > threshold {
		d.Switch = true
		d.Reason = fmt.Sprintf("phase %s: net benefit $%.4f over %d step(s) after $%.4f cache and $%.4f latency cost",
			in.Phase, d.NetBenefitUSD, horizon, d.CachePenaltyUSD, d.LatencyPenaltyUSD)
		return d
	}
	d.Reason = fmt.Sprintf("keeping the current model: phase switch net benefit $%.4f does not clear $%.4f (cache $%.4f, latency $%.4f)",
		d.NetBenefitUSD, threshold, d.CachePenaltyUSD, d.LatencyPenaltyUSD)
	return d
}

// reversalCount counts recent switches between the current and candidate
// model keys inside the oscillation window.
func (r *PhaseRouter) reversalCount(st *phaseState, in PhaseInput) int {
	count := 0
	pair := map[string]bool{in.Current.ModelKey(): true, in.Candidate.ModelKey(): true}
	for _, sw := range st.history {
		if pair[sw.from] && pair[sw.to] {
			count++
		}
	}
	return count
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func clampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
