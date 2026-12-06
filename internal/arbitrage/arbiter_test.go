package arbitrage

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestArbiterScoringTable(t *testing.T) {
	t.Parallel()

	baseTime := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	expensive := Candidate{
		Key:            CandidateKey{Provider: "anthropic", Account: "primary", Model: "claude-sonnet-4"},
		Tier:           "strong",
		Prices:         Prices{Input: 3.0, Output: 15.0, CacheRead: 0.30, CacheWrite: 3.75},
		ContextWindow:  200_000,
		SupportsImages: true,
	}
	slightlyCheaper := Candidate{
		Key:            CandidateKey{Provider: "openai", Account: "primary", Model: "gpt-5"},
		Tier:           "strong",
		Prices:         Prices{Input: 2.5, Output: 10.0, CacheRead: 0.25, CacheWrite: 2.5},
		ContextWindow:  200_000,
		SupportsImages: true,
	}
	muchCheaper := Candidate{
		Key:            CandidateKey{Provider: "deepseek", Account: "primary", Model: "deepseek-r1"},
		Tier:           "strong",
		Prices:         Prices{Input: 0.30, Output: 1.20, CacheRead: 0.03, CacheWrite: 0.30},
		ContextWindow:  128_000,
		SupportsImages: false,
	}
	unknownPrice := Candidate{
		Key:            CandidateKey{Provider: "custom", Account: "primary", Model: "mystery-model"},
		Tier:           "strong",
		Prices:         Prices{}, // All zero -> unknown price.
		ContextWindow:  200_000,
		SupportsImages: true,
	}
	fastTierCheap := Candidate{
		Key:            CandidateKey{Provider: "anthropic", Account: "primary", Model: "claude-haiku"},
		Tier:           "fast",
		Prices:         Prices{Input: 0.25, Output: 1.25, CacheRead: 0.025, CacheWrite: 0.30},
		ContextWindow:  200_000,
		SupportsImages: true,
	}

	tests := []struct {
		name              string
		setup             func(store *MarketStore)
		cfg               Config
		req               StepRequest
		wantFound         bool
		wantKey           CandidateKey
		wantSwitched      bool
		wantFallbackPrice bool
		wantReasonContain string
	}{
		{
			name: "cache-warm keeps current provider when saving is marginal",
			setup: func(store *MarketStore) {
				// Current anthropic route has 80k tokens warm in cache 30s ago.
				store.RecordCacheWarmth("sess-1", expensive.Key, 80_000, 20_000, baseTime.Add(-30*time.Second))
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-1",
				Tier:                  "strong",
				Current:               expensive.Key,
				Candidates:            []Candidate{expensive, slightlyCheaper},
				EstimatedInputTokens:  80_000,
				EstimatedOutputTokens: 1_000,
				Now:                   baseTime,
			},
			wantFound:         true,
			wantKey:           expensive.Key,
			wantSwitched:      false,
			wantReasonContain: "warm cache",
		},
		{
			name: "cold cache switches to cheaper eligible candidate",
			setup: func(store *MarketStore) {
				// Cache expired 10 minutes ago (past 5m TTL, no long prefix).
				store.RecordCacheWarmth("sess-2", expensive.Key, 80_000, 0, baseTime.Add(-10*time.Minute))
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-2",
				Tier:                  "strong",
				Current:               expensive.Key,
				Candidates:            []Candidate{expensive, slightlyCheaper},
				EstimatedInputTokens:  80_000,
				EstimatedOutputTokens: 1_000,
				Now:                   baseTime,
			},
			wantFound:         true,
			wantKey:           slightlyCheaper.Key,
			wantSwitched:      true,
			wantReasonContain: "cold cache",
		},
		{
			name: "warm cache switches when alternative savings overwhelm cache re-warm and hysteresis",
			setup: func(store *MarketStore) {
				store.RecordCacheWarmth("sess-3", expensive.Key, 20_000, 0, baseTime.Add(-10*time.Second))
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-3",
				Tier:                  "strong",
				Current:               expensive.Key,
				Candidates:            []Candidate{expensive, muchCheaper},
				EstimatedInputTokens:  20_000,
				EstimatedOutputTokens: 4_000,
				Now:                   baseTime,
			},
			wantFound:         true,
			wantKey:           muchCheaper.Key,
			wantSwitched:      true,
			wantReasonContain: "savings outweigh warm cache",
		},
		{
			name: "quota-exhausted candidate is excluded",
			setup: func(store *MarketStore) {
				store.Observe(RequestObservation{
					Key:       muchCheaper.Key,
					Succeeded: false,
					Err:       errors.New("HTTP 429: insufficient_quota"),
					Now:       baseTime.Add(-1 * time.Minute),
				})
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-4",
				Tier:                  "strong",
				Current:               muchCheaper.Key,
				Candidates:            []Candidate{expensive, slightlyCheaper, muchCheaper},
				EstimatedInputTokens:  10_000,
				EstimatedOutputTokens: 1_000,
				Now:                   baseTime,
			},
			wantFound:         true,
			wantKey:           slightlyCheaper.Key,
			wantSwitched:      true,
			wantReasonContain: "switched from",
		},
		{
			name: "unknown price never wins on price against priced candidate",
			setup: func(_ *MarketStore) {
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-5",
				Tier:                  "strong",
				Candidates:            []Candidate{unknownPrice, expensive},
				EstimatedInputTokens:  50_000,
				EstimatedOutputTokens: 2_000,
				Now:                   baseTime,
			},
			wantFound:         true,
			wantKey:           expensive.Key,
			wantFallbackPrice: false,
		},
		{
			name: "unknown price is used as fallback when no priced candidate is eligible",
			setup: func(store *MarketStore) {
				store.Observe(RequestObservation{
					Key:       expensive.Key,
					Succeeded: false,
					Err:       errors.New("429 rate limit exceeded"),
					Now:       baseTime.Add(-5 * time.Second),
				})
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-6",
				Tier:                  "strong",
				Candidates:            []Candidate{expensive, unknownPrice},
				EstimatedInputTokens:  50_000,
				EstimatedOutputTokens: 2_000,
				Now:                   baseTime,
			},
			wantFound:         true,
			wantKey:           unknownPrice.Key,
			wantFallbackPrice: true,
			wantReasonContain: "unknown-price",
		},
		{
			name: "tier equivalence respected: fast model never picked for strong tier",
			setup: func(_ *MarketStore) {
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-7",
				Tier:                  "strong",
				Candidates:            []Candidate{fastTierCheap, expensive},
				EstimatedInputTokens:  10_000,
				EstimatedOutputTokens: 1_000,
				Now:                   baseTime,
			},
			wantFound: true,
			wantKey:   expensive.Key,
		},
		{
			name: "image capability constraint excludes non-vision cheaper model",
			setup: func(_ *MarketStore) {
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-8",
				Tier:                  "strong",
				Candidates:            []Candidate{muchCheaper, slightlyCheaper},
				EstimatedInputTokens:  10_000,
				EstimatedOutputTokens: 1_000,
				NeedsImages:           true,
				Now:                   baseTime,
			},
			wantFound: true,
			wantKey:   slightlyCheaper.Key,
		},
		{
			name: "context window constraint excludes smaller window model",
			setup: func(_ *MarketStore) {
			},
			cfg: DefaultConfig(),
			req: StepRequest{
				SessionID:             "sess-9",
				Tier:                  "strong",
				Candidates:            []Candidate{muchCheaper, slightlyCheaper},
				EstimatedInputTokens:  150_000,
				EstimatedOutputTokens: 1_000,
				ContextTokens:         150_000,
				Now:                   baseTime,
			},
			wantFound: true,
			wantKey:   slightlyCheaper.Key,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMarketStore()
			if tc.setup != nil {
				tc.setup(store)
			}
			arb := NewArbiter(tc.cfg, store)
			dec := arb.Decide(tc.req)

			require.Equal(t, tc.wantFound, dec.Found)
			require.Equal(t, tc.wantKey, dec.Selected)
			require.Equal(t, tc.wantSwitched, dec.Switched)
			require.Equal(t, tc.wantFallbackPrice, dec.UsedFallbackPricing)
			require.NotEmpty(t, dec.Reason)
			if tc.wantReasonContain != "" {
				require.Contains(t, dec.Reason, tc.wantReasonContain)
			}
		})
	}
}

func TestArbiterHysteresisBoundary(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	cur := Candidate{
		Key:    CandidateKey{Provider: "p1", Account: "a1", Model: "m1"},
		Tier:   "strong",
		Prices: Prices{Input: 1.0, Output: 5.0, CacheRead: 0.50, CacheWrite: 1.0},
	}
	alt := Candidate{
		Key:    CandidateKey{Provider: "p2", Account: "a1", Model: "m2"},
		Tier:   "strong",
		Prices: Prices{Input: 0.85, Output: 4.5, CacheRead: 0.45, CacheWrite: 0.85},
	}

	store := NewMarketStore()
	store.RecordCacheWarmth("s1", cur.Key, 40_000, 0, now.Add(-1*time.Minute))

	// With strict 25% hysteresis, warm route stays pinned.
	strictCfg := DefaultConfig()
	strictCfg.HysteresisFraction = 0.25
	strictArb := NewArbiter(strictCfg, store)
	decStrict := strictArb.Decide(StepRequest{
		SessionID:             "s1",
		Tier:                  "strong",
		Current:               cur.Key,
		Candidates:            []Candidate{cur, alt},
		EstimatedInputTokens:  40_000,
		EstimatedOutputTokens: 2_000,
		Now:                   now,
	})
	require.True(t, decStrict.Found)
	require.Equal(t, cur.Key, decStrict.Selected)
	require.False(t, decStrict.Switched)

	// Once cache expires (6m > 5m TTL), cold cache switches immediately.
	decCold := strictArb.Decide(StepRequest{
		SessionID:             "s1",
		Tier:                  "strong",
		Current:               cur.Key,
		Candidates:            []Candidate{cur, alt},
		EstimatedInputTokens:  40_000,
		EstimatedOutputTokens: 2_000,
		Now:                   now.Add(6 * time.Minute),
	})
	require.True(t, decCold.Found)
	require.Equal(t, alt.Key, decCold.Selected)
	require.True(t, decCold.Switched)
}

func TestArbiterErrorCircuitBreakerAndLatency(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c1 := Candidate{
		Key:    CandidateKey{Provider: "openai", Account: "acct-1", Model: "gpt-5"},
		Tier:   "strong",
		Prices: Prices{Input: 2.0, Output: 8.0},
	}
	c2 := Candidate{
		Key:    CandidateKey{Provider: "openai", Account: "acct-2", Model: "gpt-5"},
		Tier:   "strong",
		Prices: Prices{Input: 2.0, Output: 8.0},
	}

	store := NewMarketStore()
	// acct-1 has 5 consecutive errors -> error rate 100% >= 50% circuit breaker.
	for i := range 5 {
		store.Observe(RequestObservation{
			Key:       c1.Key,
			Latency:   500 * time.Millisecond,
			Succeeded: false,
			Now:       now.Add(-time.Duration(5-i) * time.Second),
		})
	}
	store.Observe(RequestObservation{
		Key:       c2.Key,
		Latency:   300 * time.Millisecond,
		Succeeded: true,
		Now:       now.Add(-1 * time.Second),
	})

	arb := NewArbiter(DefaultConfig(), store)
	dec := arb.Decide(StepRequest{
		SessionID:             "sess-err",
		Tier:                  "strong",
		Candidates:            []Candidate{c1, c2},
		EstimatedInputTokens:  5_000,
		EstimatedOutputTokens: 500,
		Now:                   now,
	})
	require.True(t, dec.Found)
	require.Equal(t, c2.Key, dec.Selected)

	// Verify RankAccounts puts healthy acct-2 ahead of degraded acct-1.
	ranked := arb.RankAccounts("sess-err", "openai", "gpt-5", []string{"acct-1", "acct-2"}, now)
	require.Equal(t, []string{"acct-2", "acct-1"}, ranked)
}

func TestArbiterFlatRateQuotaPressure(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	acct1 := Candidate{
		Key:    CandidateKey{Provider: "copilot", Account: "primary", Model: "claude-sonnet-4"},
		Tier:   "strong",
		Prices: Prices{FlatRate: true},
	}
	acct2 := Candidate{
		Key:    CandidateKey{Provider: "copilot", Account: "account-2", Model: "claude-sonnet-4"},
		Tier:   "strong",
		Prices: Prices{FlatRate: true},
	}

	store := NewMarketStore()
	// primary is at 95% of its 5h window, account-2 is at 10%.
	store.Observe(RequestObservation{
		Key:       acct1.Key,
		Succeeded: true,
		ResponseHeaders: map[string]string{
			"x-codex-primary-used-percent": "95",
			"x-codex-primary-reset-at":     now.Add(2 * time.Hour).Format(time.RFC3339),
		},
		Now: now.Add(-10 * time.Second),
	})
	store.Observe(RequestObservation{
		Key:       acct2.Key,
		Succeeded: true,
		ResponseHeaders: map[string]string{
			"x-codex-primary-used-percent": "10",
			"x-codex-primary-reset-at":     now.Add(2 * time.Hour).Format(time.RFC3339),
		},
		Now: now.Add(-10 * time.Second),
	})

	arb := NewArbiter(DefaultConfig(), store)
	dec := arb.Decide(StepRequest{
		SessionID:             "sess-flat",
		Tier:                  "strong",
		Candidates:            []Candidate{acct1, acct2},
		EstimatedInputTokens:  10_000,
		EstimatedOutputTokens: 1_000,
		Now:                   now,
	})
	require.True(t, dec.Found)
	require.Equal(t, acct2.Key, dec.Selected)
	require.False(t, dec.UsedFallbackPricing)
}
