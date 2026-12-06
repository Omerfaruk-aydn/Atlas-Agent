package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
)

// ArbitrageCandidate names one (provider, model) entry inside a quality-tier
// equivalence class. When Accounts is empty, all enabled accounts of Provider
// that are entitled to Model are eligible.
type ArbitrageCandidate struct {
	Provider string   `json:"provider" jsonschema:"description=Configured provider ID (e.g. anthropic\\, openai\\, copilot\\, openrouter)"`
	Model    string   `json:"model" jsonschema:"description=Model ID within the provider catalog"`
	Accounts []string `json:"accounts,omitempty" jsonschema:"description=Optional subset of account slots for this provider. Empty uses all enabled entitled accounts."`
	FlatRate bool     `json:"flat_rate,omitempty" jsonschema:"description=Mark this route as a flat-rate subscription (zero marginal token cost\\, ranked by quota headroom and latency)."`
}

// Arbitrage configures cache- and quota-aware "spot market" model arbitrage.
// Arbitrage is strictly opt-in (Enabled defaults to false) so existing router
// and account-pool behavior is unchanged until turned on.
type Arbitrage struct {
	// Enabled turns model arbitrage on. Default is false (opt-in).
	Enabled bool `json:"enabled,omitempty" jsonschema:"description=Enable cache- and quota-aware spot-market model arbitrage across equivalent models and accounts.,default=false"`
	// EquivalenceClasses maps a quality tier or role name (e.g. "strong",
	// "fast", "worker", "verifier") to models the user considers
	// interchangeable for that tier. The arbiter never substitutes a model
	// outside the requested equivalence class.
	EquivalenceClasses map[string][]ArbitrageCandidate `json:"equivalence_classes,omitempty" jsonschema:"description=Map of tier or role name to interchangeable (provider\\, model) candidates. Only models listed together are treated as equivalent."`
	// HysteresisFraction is the minimum relative score improvement (0..1)
	// needed to switch away from a warm prompt cache. Default 0.15 (15%).
	HysteresisFraction float64 `json:"hysteresis_fraction,omitempty" jsonschema:"description=Minimum relative score improvement (0..1) required to leave a warm prompt cache.,default=0.15"`
	// MinSavingsUSD is the minimum per-step USD saving required to switch
	// away from a warm prompt cache. Default 0.0005.
	MinSavingsUSD float64 `json:"min_savings_usd,omitempty" jsonschema:"description=Minimum per-step USD saving required to break a warm prompt cache.,default=0.0005"`
	// AmortizeSteps is how many steps cache re-warming is amortized across
	// when weighing a switch. Default 3.
	AmortizeSteps int `json:"amortize_steps,omitempty" jsonschema:"description=Number of steps over which to amortize cache re-warming when scoring a switch.,default=3"`
	// LatencyWeight converts seconds of p95 latency into USD-equivalent score
	// penalty. Default 0.0002.
	LatencyWeight float64 `json:"latency_weight,omitempty" jsonschema:"description=USD-equivalent penalty per second of observed p95 latency.,default=0.0002"`
	// ErrorRateWeight converts rolling error rate (0..1) into USD-equivalent
	// score penalty. Default 0.05.
	ErrorRateWeight float64 `json:"error_rate_weight,omitempty" jsonschema:"description=USD-equivalent penalty applied per unit of rolling error rate (0..1).,default=0.05"`
	// QuotaPressureWeight converts quota window pressure (0..1) into
	// USD-equivalent penalty. Default 0.002.
	QuotaPressureWeight float64 `json:"quota_pressure_weight,omitempty" jsonschema:"description=USD-equivalent penalty applied as a route approaches its quota window limit.,default=0.002"`
	// MaxErrorRate is the circuit-breaker threshold (0..1). Routes at or
	// above this rolling error rate are excluded unless all routes are
	// degraded. Default 0.50.
	MaxErrorRate float64 `json:"max_error_rate,omitempty" jsonschema:"description=Rolling error rate threshold (0..1) above which a route is circuit-broken.,default=0.5"`
	// DefaultCacheTTLSeconds is the standard prompt-cache lifetime in
	// seconds. Default 300 (5 minutes).
	DefaultCacheTTLSeconds int `json:"default_cache_ttl_seconds,omitempty" jsonschema:"description=Default prompt cache TTL in seconds.,default=300"`
	// LongCacheTTLSeconds is the long breakpoint cache lifetime in seconds.
	// Default 3600 (1 hour).
	LongCacheTTLSeconds int `json:"long_cache_ttl_seconds,omitempty" jsonschema:"description=Long prompt cache breakpoint TTL in seconds.,default=3600"`
	// PersistState persists bounded market observations under the data
	// directory across restarts. Defaults to true when Arbitrage is enabled.
	PersistState *bool `json:"persist_state,omitempty" jsonschema:"description=Persist bounded market observations across restarts under the data directory.,default=true"`
}

// IsEnabled reports whether model arbitrage is enabled. Nil means off.
func (a *Arbitrage) IsEnabled() bool {
	return a != nil && a.Enabled
}

// ShouldPersist reports whether market state should be persisted to disk.
func (a *Arbitrage) ShouldPersist() bool {
	if a == nil {
		return false
	}
	if a.PersistState == nil {
		return true
	}
	return *a.PersistState
}

// ToArbiterConfig converts the user-facing config into an arbitrage.Config
// with defaults applied.
func (a *Arbitrage) ToArbiterConfig() arbitrage.Config {
	cfg := arbitrage.DefaultConfig()
	if a == nil {
		return cfg
	}
	if a.HysteresisFraction > 0 {
		cfg.HysteresisFraction = a.HysteresisFraction
	}
	if a.MinSavingsUSD > 0 {
		cfg.MinSavingsUSD = a.MinSavingsUSD
	}
	if a.AmortizeSteps > 0 {
		cfg.AmortizeSteps = a.AmortizeSteps
	}
	if a.LatencyWeight > 0 {
		cfg.LatencyWeight = a.LatencyWeight
	}
	if a.ErrorRateWeight > 0 {
		cfg.ErrorRateWeight = a.ErrorRateWeight
	}
	if a.QuotaPressureWeight > 0 {
		cfg.QuotaPressureWeight = a.QuotaPressureWeight
	}
	if a.MaxErrorRate > 0 {
		cfg.MaxErrorRate = a.MaxErrorRate
	}
	if a.DefaultCacheTTLSeconds > 0 {
		cfg.DefaultCacheTTL = time.Duration(a.DefaultCacheTTLSeconds) * time.Second
	}
	if a.LongCacheTTLSeconds > 0 {
		cfg.LongCacheTTL = time.Duration(a.LongCacheTTLSeconds) * time.Second
	}
	return cfg
}

// Validate checks Arbitrage configuration values for obvious errors.
func (a *Arbitrage) Validate() error {
	if a == nil {
		return nil
	}
	if a.HysteresisFraction < 0 || a.HysteresisFraction > 1 {
		return fmt.Errorf("arbitrage.hysteresis_fraction must be between 0 and 1, got %v", a.HysteresisFraction)
	}
	if a.MinSavingsUSD < 0 {
		return fmt.Errorf("arbitrage.min_savings_usd must be non-negative, got %v", a.MinSavingsUSD)
	}
	if a.AmortizeSteps < 0 {
		return fmt.Errorf("arbitrage.amortize_steps must be non-negative, got %d", a.AmortizeSteps)
	}
	if a.LatencyWeight < 0 {
		return fmt.Errorf("arbitrage.latency_weight must be non-negative, got %v", a.LatencyWeight)
	}
	if a.ErrorRateWeight < 0 {
		return fmt.Errorf("arbitrage.error_rate_weight must be non-negative, got %v", a.ErrorRateWeight)
	}
	if a.QuotaPressureWeight < 0 {
		return fmt.Errorf("arbitrage.quota_pressure_weight must be non-negative, got %v", a.QuotaPressureWeight)
	}
	if a.MaxErrorRate < 0 || a.MaxErrorRate > 1 {
		return fmt.Errorf("arbitrage.max_error_rate must be between 0 and 1, got %v", a.MaxErrorRate)
	}
	if a.DefaultCacheTTLSeconds < 0 {
		return fmt.Errorf("arbitrage.default_cache_ttl_seconds must be non-negative, got %d", a.DefaultCacheTTLSeconds)
	}
	if a.LongCacheTTLSeconds < 0 {
		return fmt.Errorf("arbitrage.long_cache_ttl_seconds must be non-negative, got %d", a.LongCacheTTLSeconds)
	}
	for tier, cands := range a.EquivalenceClasses {
		if strings.TrimSpace(tier) == "" {
			return fmt.Errorf("arbitrage.equivalence_classes contains an empty tier name")
		}
		for i, c := range cands {
			if strings.TrimSpace(c.Provider) == "" || strings.TrimSpace(c.Model) == "" {
				return fmt.Errorf("arbitrage.equivalence_classes[%q][%d] must set both provider and model", tier, i)
			}
		}
	}
	return nil
}
