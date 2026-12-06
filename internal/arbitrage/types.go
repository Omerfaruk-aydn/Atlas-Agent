// Package arbitrage implements cache- and quota-aware "spot market" model
// arbitrage across configured providers, accounts, and models.
//
// For each request step (or swarm worker spawn), the arbiter scores eligible
// (provider, account, model) candidates within the requested quality tier or
// equivalence class. It balances expected token cost (including prompt-cache
// hit/miss effects), observed rolling latency (p50/p95), rolling error rate,
// and quota/rate-limit headroom. Hysteresis protects warm prompt caches from
// being discarded for marginal savings, and candidates with unknown pricing
// never win on price (they are only used as fallback when no priced candidate
// is eligible).
package arbitrage

import (
	"fmt"
	"time"
)

// CandidateKey uniquely identifies one (provider, account, model) route.
type CandidateKey struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Model    string `json:"model"`
}

// String renders the key as "provider/account/model" (or "provider/model"
// when Account is empty).
func (k CandidateKey) String() string {
	if k.Account == "" {
		return k.Provider + "/" + k.Model
	}
	return k.Provider + "/" + k.Account + "/" + k.Model
}

// StorageKey returns a collision-free map key for persistence and lookups.
func (k CandidateKey) StorageKey() string {
	return k.Provider + "\x00" + k.Account + "\x00" + k.Model
}

// Prices are per-million-token USD rates from catwalk/provider metadata.
// All zero with FlatRate false means the price is unknown. Unknown prices
// are never guessed or invented.
type Prices struct {
	Input      float64 `json:"input,omitempty"`
	Output     float64 `json:"output,omitempty"`
	CacheRead  float64 `json:"cache_read,omitempty"`
	CacheWrite float64 `json:"cache_write,omitempty"`
	// FlatRate marks subscription/flat-rate plans whose marginal per-token
	// cost is zero, distinct from unknown pricing.
	FlatRate bool `json:"flat_rate,omitempty"`
}

// Known reports whether this candidate has known pricing (explicit token
// rates or an explicit flat-rate subscription).
func (p Prices) Known() bool {
	return p.FlatRate || p.Input > 0 || p.Output > 0 || p.CacheRead > 0 || p.CacheWrite > 0
}

// EffectiveCacheRead returns the per-1M read price for warm cached tokens.
func (p Prices) EffectiveCacheRead() float64 {
	if p.FlatRate {
		return 0
	}
	if p.CacheRead > 0 {
		return p.CacheRead
	}
	return p.Input
}

// EffectiveCacheWrite returns the per-1M write price for uncached prefix tokens.
func (p Prices) EffectiveCacheWrite() float64 {
	if p.FlatRate {
		return 0
	}
	if p.CacheWrite > 0 {
		return p.CacheWrite
	}
	return p.Input
}

// Candidate describes one eligible-in-principle (provider, account, model)
// supplied by the caller for a decision.
type Candidate struct {
	Key CandidateKey
	// Tier is the quality tier / equivalence class this candidate belongs to
	// (e.g. "strong", "fast", "worker", "verifier").
	Tier string
	// Prices comes from catwalk/provider metadata. Leave zero if unknown.
	Prices Prices
	// ContextWindow is the model's max context in tokens (0 if unknown).
	ContextWindow int64
	// SupportsImages reports whether the model can process image inputs.
	SupportsImages bool
	// CacheTTL is how long this provider keeps a standard prompt cache warm.
	// Zero falls back to Config.DefaultCacheTTL.
	CacheTTL time.Duration
	// LongCacheTTL is how long a long-lived cache breakpoint stays warm.
	// Zero falls back to Config.LongCacheTTL.
	LongCacheTTL time.Duration
	// CooldownUntil, when non-zero and in the future, marks an external
	// cooldown (e.g. from credentials.Accounts).
	CooldownUntil time.Time
	// CooldownReason describes an external cooldown.
	CooldownReason string
}

// QuotaWindow captures rate-limit or credit window observations parsed from
// provider HTTP headers or error payloads.
type QuotaWindow struct {
	// RemainingRequests is the remaining request count in the current window.
	// Nil means unobserved.
	RemainingRequests *int64 `json:"remaining_requests,omitempty"`
	// LimitRequests is the total request limit for the current window.
	LimitRequests *int64 `json:"limit_requests,omitempty"`
	// RequestsResetAt is when the request window resets.
	RequestsResetAt time.Time `json:"requests_reset_at,omitzero"`

	// RemainingTokens is the remaining token allowance in the current window.
	// Nil means unobserved.
	RemainingTokens *int64 `json:"remaining_tokens,omitempty"`
	// LimitTokens is the total token limit for the current window.
	LimitTokens *int64 `json:"limit_tokens,omitempty"`
	// TokensResetAt is when the token window resets.
	TokensResetAt time.Time `json:"tokens_reset_at,omitzero"`

	// RemainingCredits is remaining currency/credit balance if reported.
	RemainingCredits *float64 `json:"remaining_credits,omitempty"`

	// WindowUsedPercent captures subscription usage windows (e.g. 5h or daily
	// percent used, 0..100). Nil means unobserved.
	WindowUsedPercent *float64  `json:"window_used_percent,omitempty"`
	WindowResetAt     time.Time `json:"window_reset_at,omitzero"`

	// CooldownUntil is an explicit backoff deadline (e.g. 429 Retry-After or
	// quota exhausted reset time).
	CooldownUntil  time.Time `json:"cooldown_until,omitzero"`
	CooldownReason string    `json:"cooldown_reason,omitempty"`

	// ObservedAt is when this quota observation was recorded.
	ObservedAt time.Time `json:"observed_at,omitzero"`
}

// IsExhausted reports whether this quota window blocks new requests at now,
// returning a human-readable reason when exhausted.
func (q QuotaWindow) IsExhausted(now time.Time, neededTokens int64) (bool, string) {
	if !q.CooldownUntil.IsZero() && q.CooldownUntil.After(now) {
		reason := q.CooldownReason
		if reason == "" {
			reason = "cooldown"
		}
		return true, fmt.Sprintf("%s until %s", reason, q.CooldownUntil.UTC().Format(time.RFC3339))
	}
	if q.RemainingRequests != nil && *q.RemainingRequests <= 0 {
		if q.RequestsResetAt.IsZero() || q.RequestsResetAt.After(now) {
			return true, "request rate limit exhausted"
		}
	}
	if q.RemainingTokens != nil {
		if q.TokensResetAt.IsZero() || q.TokensResetAt.After(now) {
			if *q.RemainingTokens <= 0 || (neededTokens > 0 && *q.RemainingTokens < neededTokens) {
				return true, "token rate limit exhausted"
			}
		}
	}
	if q.RemainingCredits != nil && *q.RemainingCredits <= 0 {
		return true, "credits exhausted"
	}
	if q.WindowUsedPercent != nil && *q.WindowUsedPercent >= 100 {
		if q.WindowResetAt.IsZero() || q.WindowResetAt.After(now) {
			return true, "quota window exhausted"
		}
	}
	return false, ""
}

// Pressure returns a 0..1 signal indicating how close this route is to
// exhausting its quota window (0 = plenty of headroom, 1 = nearly empty).
func (q QuotaWindow) Pressure(now time.Time) float64 {
	var maxPressure float64
	if q.RemainingRequests != nil && q.LimitRequests != nil && *q.LimitRequests > 0 {
		if q.RequestsResetAt.IsZero() || q.RequestsResetAt.After(now) {
			used := 1.0 - float64(*q.RemainingRequests)/float64(*q.LimitRequests)
			maxPressure = max(maxPressure, clamp01(used))
		}
	}
	if q.RemainingTokens != nil && q.LimitTokens != nil && *q.LimitTokens > 0 {
		if q.TokensResetAt.IsZero() || q.TokensResetAt.After(now) {
			used := 1.0 - float64(*q.RemainingTokens)/float64(*q.LimitTokens)
			maxPressure = max(maxPressure, clamp01(used))
		}
	}
	if q.WindowUsedPercent != nil {
		if q.WindowResetAt.IsZero() || q.WindowResetAt.After(now) {
			maxPressure = max(maxPressure, clamp01(*q.WindowUsedPercent/100.0))
		}
	}
	return maxPressure
}

// SessionCache records prompt-cache warmth for one (session, candidate).
type SessionCache struct {
	LastRequestAt time.Time `json:"last_request_at"`
	// PromptTokens is the full cached prompt size from the last request.
	PromptTokens int64 `json:"prompt_tokens"`
	// PrefixTokens is the stable prefix size held under a long cache TTL.
	PrefixTokens int64 `json:"prefix_tokens,omitempty"`
}

// WarmTokens returns how many prompt tokens are still likely cached at now.
func (c SessionCache) WarmTokens(now time.Time, cacheTTL, longTTL time.Duration) int64 {
	if c.LastRequestAt.IsZero() || now.Before(c.LastRequestAt) {
		return 0
	}
	idle := now.Sub(c.LastRequestAt)
	if cacheTTL > 0 && idle < cacheTTL {
		return c.PromptTokens
	}
	if longTTL > 0 && c.PrefixTokens > 0 && idle < longTTL {
		return c.PrefixTokens
	}
	return 0
}

// StepRequest is everything the arbiter evaluates for a single routing step.
type StepRequest struct {
	SessionID string
	// Tier is the required quality tier / equivalence class. Candidates whose
	// Tier does not match (when Tier is non-empty) are excluded.
	Tier string
	// Current is the route currently serving this session (zero value if none).
	Current CandidateKey
	// Candidates are the available routes to choose from.
	Candidates []Candidate
	// EstimatedInputTokens is the expected input size for this step.
	EstimatedInputTokens int64
	// EstimatedOutputTokens is the expected output size for this step.
	EstimatedOutputTokens int64
	// ContextTokens is the current context size for window checks. If 0,
	// EstimatedInputTokens is used.
	ContextTokens int64
	// NeedsImages requires Candidates with SupportsImages == true.
	NeedsImages bool
	// Now overrides time.Now() for deterministic evaluation and tests.
	Now time.Time
}

// CandidateScore is the detailed scoring breakdown for one candidate.
type CandidateScore struct {
	Key              CandidateKey `json:"key"`
	Tier             string       `json:"tier,omitempty"`
	Eligible         bool         `json:"eligible"`
	ExcludeReason    string       `json:"exclude_reason,omitempty"`
	PriceKnown       bool         `json:"price_known"`
	FlatRate         bool         `json:"flat_rate,omitempty"`
	WarmCachedTokens int64        `json:"warm_cached_tokens,omitempty"`
	ExpectedCostUSD  float64      `json:"expected_cost_usd"`
	AmortizedCostUSD float64      `json:"amortized_cost_usd"`
	LatencyP50Ms     float64      `json:"latency_p50_ms,omitempty"`
	LatencyP95Ms     float64      `json:"latency_p95_ms,omitempty"`
	ErrorRate        float64      `json:"error_rate,omitempty"`
	QuotaPressure    float64      `json:"quota_pressure,omitempty"`
	TotalScore       float64      `json:"total_score"`
}

// Decision is the deterministic, explainable outcome of one arbitrage step.
type Decision struct {
	Selected            CandidateKey     `json:"selected"`
	Found               bool             `json:"found"`
	Switched            bool             `json:"switched"`
	UsedFallbackPricing bool             `json:"used_fallback_pricing,omitempty"`
	Reason              string           `json:"reason"`
	ExpectedCostUSD     float64          `json:"expected_cost_usd"`
	BaselineCostUSD     float64          `json:"baseline_cost_usd"`
	EstimatedSavingsUSD float64          `json:"estimated_savings_usd"`
	Candidates          []CandidateScore `json:"candidates,omitempty"`
}

// RequestObservation is fed back to the market store after a request completes
// or fails.
type RequestObservation struct {
	Key             CandidateKey
	SessionID       string
	Latency         time.Duration
	Succeeded       bool
	Err             error
	ResponseHeaders map[string]string
	PromptTokens    int64
	PrefixTokens    int64
	Now             time.Time
}

// Config tunes scoring weights, hysteresis, and circuit-breaker limits.
type Config struct {
	// HysteresisFraction is the minimum relative improvement (0..1) required
	// to switch away from a warm, eligible current candidate. Default 0.15.
	HysteresisFraction float64
	// MinSavingsUSD is the minimum absolute per-step USD saving required to
	// break a warm cache. Default 0.0005.
	MinSavingsUSD float64
	// AmortizeSteps is how many steps cache re-warming is amortized across
	// when comparing a cold alternative against a warm current route. Default 3.
	AmortizeSteps int
	// LatencyWeight converts seconds of p95 latency into USD-equivalent score
	// penalty. Default 0.0002 ($0.0002 per second of p95 latency).
	LatencyWeight float64
	// ErrorRateWeight converts error rate (0..1) into USD-equivalent penalty.
	// Default 0.05.
	ErrorRateWeight float64
	// QuotaPressureWeight converts quota pressure (0..1) into USD-equivalent
	// penalty, spreading load away from nearly-exhausted windows. Default 0.002.
	QuotaPressureWeight float64
	// MaxErrorRate is the circuit-breaker threshold (0..1). Routes whose
	// rolling error rate meets or exceeds this (with at least MinErrorSamples)
	// are excluded unless every candidate is degraded. Default 0.5.
	MaxErrorRate float64
	// MinErrorSamples is the minimum observations before circuit-breaking a
	// route for high error rate. Default 4.
	MinErrorSamples int
	// DefaultCacheTTL is the standard prompt cache TTL. Default 5 minutes.
	DefaultCacheTTL time.Duration
	// LongCacheTTL is the long breakpoint cache TTL. Default 1 hour.
	LongCacheTTL time.Duration
}

// DefaultConfig returns sensible production defaults.
func DefaultConfig() Config {
	return Config{
		HysteresisFraction:  0.15,
		MinSavingsUSD:       0.0005,
		AmortizeSteps:       3,
		LatencyWeight:       0.0002,
		ErrorRateWeight:     0.05,
		QuotaPressureWeight: 0.002,
		MaxErrorRate:        0.50,
		MinErrorSamples:     4,
		DefaultCacheTTL:     5 * time.Minute,
		LongCacheTTL:        time.Hour,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.HysteresisFraction <= 0 {
		c.HysteresisFraction = d.HysteresisFraction
	}
	if c.MinSavingsUSD < 0 {
		c.MinSavingsUSD = d.MinSavingsUSD
	}
	if c.AmortizeSteps <= 0 {
		c.AmortizeSteps = d.AmortizeSteps
	}
	if c.LatencyWeight < 0 {
		c.LatencyWeight = d.LatencyWeight
	}
	if c.ErrorRateWeight < 0 {
		c.ErrorRateWeight = d.ErrorRateWeight
	}
	if c.QuotaPressureWeight < 0 {
		c.QuotaPressureWeight = d.QuotaPressureWeight
	}
	if c.MaxErrorRate <= 0 || c.MaxErrorRate > 1 {
		c.MaxErrorRate = d.MaxErrorRate
	}
	if c.MinErrorSamples <= 0 {
		c.MinErrorSamples = d.MinErrorSamples
	}
	if c.DefaultCacheTTL <= 0 {
		c.DefaultCacheTTL = d.DefaultCacheTTL
	}
	if c.LongCacheTTL <= 0 {
		c.LongCacheTTL = d.LongCacheTTL
	}
	return c
}

// Scorer selects the optimal (provider, account, model) for a step.
// Existing routers consult this interface when arbitrage is enabled.
type Scorer interface {
	Decide(req StepRequest) Decision
}

// Observer records live request outcomes, latency, cache warmth, and
// rate-limit headers into the market state.
type Observer interface {
	Observe(obs RequestObservation)
}

// AccountRanker orders candidate account slots for a single (provider, model)
// inside accountPool, preferring warm/healthy/high-headroom accounts.
type AccountRanker interface {
	RankAccounts(sessionID, provider, model string, accounts []string, now time.Time) []string
}

// SwarmPicker selects the best candidate for a swarm worker role/tier.
type SwarmPicker interface {
	PickForRole(sessionID, role string, candidates []Candidate, estInput, estOutput int64, now time.Time) Decision
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
