package arbitrage

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Arbiter evaluates candidates against live market state and selects the
// optimal (provider, account, model) while honoring quality tiers, prompt-cache
// warmth, hysteresis, quota windows, latency, and error rates.
type Arbiter struct {
	cfg   Config
	store *MarketStore
}

var (
	_ Scorer        = (*Arbiter)(nil)
	_ Observer      = (*Arbiter)(nil)
	_ AccountRanker = (*Arbiter)(nil)
	_ SwarmPicker   = (*Arbiter)(nil)
)

// NewArbiter constructs an Arbiter backed by store. If store is nil, a fresh
// in-memory MarketStore is created.
func NewArbiter(cfg Config, store *MarketStore) *Arbiter {
	if store == nil {
		store = NewMarketStore()
	}
	return &Arbiter{
		cfg:   cfg.withDefaults(),
		store: store,
	}
}

// Store returns the underlying MarketStore.
func (a *Arbiter) Store() *MarketStore { return a.store }

// Config returns the effective Config.
func (a *Arbiter) Config() Config { return a.cfg }

// Observe forwards a request observation into the MarketStore.
func (a *Arbiter) Observe(obs RequestObservation) {
	if a == nil || a.store == nil {
		return
	}
	a.store.Observe(obs)
}

// Decide scores every candidate in req and returns a deterministic,
// explainable Decision.
func (a *Arbiter) Decide(req StepRequest) Decision {
	if a == nil || len(req.Candidates) == 0 {
		return Decision{Found: false, Reason: "no candidates configured"}
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}
	contextTokens := req.ContextTokens
	if contextTokens <= 0 {
		contextTokens = req.EstimatedInputTokens
	}

	scores := make([]CandidateScore, len(req.Candidates))
	var pricedEligible []int
	var unknownEligible []int
	var degradedPriced []int
	var degradedUnknown []int
	currentIdx := -1
	currentExcludeReason := ""

	for i, cand := range req.Candidates {
		sc := a.scoreCandidate(req, cand, contextTokens, now)
		scores[i] = sc
		isCurrent := req.Current.Provider != "" && cand.Key == req.Current
		if isCurrent {
			currentIdx = i
			currentExcludeReason = sc.ExcludeReason
		}
		if sc.Eligible {
			if sc.PriceKnown {
				pricedEligible = append(pricedEligible, i)
			} else {
				unknownEligible = append(unknownEligible, i)
			}
		} else if strings.HasPrefix(sc.ExcludeReason, "error rate") {
			// Remember circuit-broken routes in case every candidate is
			// degraded and we need a last-resort choice.
			if sc.PriceKnown {
				degradedPriced = append(degradedPriced, i)
			} else {
				degradedUnknown = append(degradedUnknown, i)
			}
		}
	}

	// Pick the pool to rank from:
	// 1. Eligible priced candidates (unknown-price candidates NEVER compete
	//    on price against priced candidates).
	// 2. Fallback to eligible unknown-price candidates if no priced candidate
	//    is eligible.
	// 3. Last-resort fallback to degraded (high error rate) candidates if
	//    every healthy candidate is unavailable.
	var pool []int
	usedFallbackPricing := false
	usedDegraded := false
	switch {
	case len(pricedEligible) > 0:
		pool = pricedEligible
	case len(unknownEligible) > 0:
		pool = unknownEligible
		usedFallbackPricing = true
	case len(degradedPriced) > 0:
		pool = degradedPriced
		usedDegraded = true
	case len(degradedUnknown) > 0:
		pool = degradedUnknown
		usedFallbackPricing = true
		usedDegraded = true
	default:
		return Decision{
			Found:      false,
			Reason:     noEligibleReason(scores, req.Tier),
			Candidates: scores,
		}
	}

	sortCandidateIndices(pool, scores)
	bestIdx := pool[0]
	best := scores[bestIdx]

	// Determine whether hysteresis keeps the current warm route.
	if currentIdx >= 0 && scores[currentIdx].Eligible && bestIdx != currentIdx {
		cur := scores[currentIdx]
		// Only apply warm-cache hysteresis when current is in the same
		// eligibility pool (priced vs unknown fallback) and actually has a
		// warm cache.
		inSamePool := (cur.PriceKnown && !usedFallbackPricing) || (!cur.PriceKnown && usedFallbackPricing)
		if inSamePool && cur.WarmCachedTokens > 0 {
			if keep, reason := a.shouldKeepWarm(cur, best); keep {
				return Decision{
					Selected:            cur.Key,
					Found:               true,
					Switched:            false,
					UsedFallbackPricing: usedFallbackPricing,
					Reason:              reason,
					ExpectedCostUSD:     cur.ExpectedCostUSD,
					BaselineCostUSD:     cur.ExpectedCostUSD,
					EstimatedSavingsUSD: 0,
					Candidates:          scores,
				}
			}
		}
	}

	switched := req.Current.Provider != "" && best.Key != req.Current
	baselineCost := best.ExpectedCostUSD
	if currentIdx >= 0 && scores[currentIdx].PriceKnown {
		baselineCost = scores[currentIdx].ExpectedCostUSD
	}
	savings := 0.0
	if best.PriceKnown && baselineCost > best.ExpectedCostUSD {
		savings = baselineCost - best.ExpectedCostUSD
	}

	reason := buildDecisionReason(req, best, currentIdx, currentExcludeReason, scores, switched, usedFallbackPricing, usedDegraded)

	return Decision{
		Selected:            best.Key,
		Found:               true,
		Switched:            switched,
		UsedFallbackPricing: usedFallbackPricing,
		Reason:              reason,
		ExpectedCostUSD:     best.ExpectedCostUSD,
		BaselineCostUSD:     baselineCost,
		EstimatedSavingsUSD: savings,
		Candidates:          scores,
	}
}

// RankAccounts orders account slots for one (provider, model) inside an
// account pool, placing warm, healthy, high-headroom accounts first while
// preserving original order on ties.
func (a *Arbiter) RankAccounts(sessionID, provider, model string, accounts []string, now time.Time) []string {
	if a == nil || len(accounts) <= 1 {
		return accounts
	}
	if now.IsZero() {
		now = time.Now()
	}
	type ranked struct {
		slot      string
		origIdx   int
		exhausted bool
		warm      bool
		score     float64
	}
	items := make([]ranked, len(accounts))
	for i, slot := range accounts {
		key := CandidateKey{Provider: provider, Account: slot, Model: model}
		rs, _ := a.store.Route(key, now)
		exhausted, _ := rs.Quota.IsExhausted(now, 0)
		sc, _ := a.store.SessionCache(sessionID, key)
		warm := sc.WarmTokens(now, a.cfg.DefaultCacheTTL, a.cfg.LongCacheTTL) > 0
		_, p95 := rs.LatencyPercentiles()
		errRate, _ := rs.ErrorRate()
		pressure := rs.Quota.Pressure(now)
		// Lower score is better.
		score := (p95/1000.0)*a.cfg.LatencyWeight + errRate*a.cfg.ErrorRateWeight + pressure*a.cfg.QuotaPressureWeight
		items[i] = ranked{
			slot:      slot,
			origIdx:   i,
			exhausted: exhausted,
			warm:      warm,
			score:     score,
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].exhausted != items[j].exhausted {
			return !items[i].exhausted
		}
		if items[i].warm != items[j].warm {
			return items[i].warm
		}
		if math.Abs(items[i].score-items[j].score) > 1e-9 {
			return items[i].score < items[j].score
		}
		return items[i].origIdx < items[j].origIdx
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.slot
	}
	return out
}

// PickForRole selects the optimal candidate for a swarm worker role/tier.
func (a *Arbiter) PickForRole(sessionID, role string, candidates []Candidate, estInput, estOutput int64, now time.Time) Decision {
	return a.Decide(StepRequest{
		SessionID:             sessionID,
		Tier:                  role,
		Candidates:            candidates,
		EstimatedInputTokens:  estInput,
		EstimatedOutputTokens: estOutput,
		Now:                   now,
	})
}

func (a *Arbiter) scoreCandidate(req StepRequest, cand Candidate, contextTokens int64, now time.Time) CandidateScore {
	sc := CandidateScore{
		Key:        cand.Key,
		Tier:       cand.Tier,
		PriceKnown: cand.Prices.Known(),
		FlatRate:   cand.Prices.FlatRate,
	}

	// 1. Quality tier / equivalence class constraint.
	if req.Tier != "" && cand.Tier != "" && !strings.EqualFold(req.Tier, cand.Tier) {
		sc.ExcludeReason = fmt.Sprintf("tier mismatch (want %s, got %s)", req.Tier, cand.Tier)
		return sc
	}

	// 2. Hard capability constraints.
	if req.NeedsImages && !cand.SupportsImages {
		sc.ExcludeReason = "model does not support images"
		return sc
	}
	if cand.ContextWindow > 0 && contextTokens > cand.ContextWindow {
		sc.ExcludeReason = fmt.Sprintf("context %d exceeds window %d", contextTokens, cand.ContextWindow)
		return sc
	}

	// 3. External cooldown (e.g. credentials.Accounts).
	if !cand.CooldownUntil.IsZero() && cand.CooldownUntil.After(now) {
		reason := cand.CooldownReason
		if reason == "" {
			reason = "cooldown"
		}
		sc.ExcludeReason = fmt.Sprintf("%s until %s", reason, cand.CooldownUntil.UTC().Format(time.RFC3339))
		return sc
	}

	// 4. Market store observations (quota, latency, error rate, cache warmth).
	rs, hasStats := a.store.Route(cand.Key, now)
	if hasStats {
		if exhausted, why := rs.Quota.IsExhausted(now, req.EstimatedInputTokens); exhausted {
			sc.ExcludeReason = why
			return sc
		}
		sc.LatencyP50Ms, sc.LatencyP95Ms = rs.LatencyPercentiles()
		errRate, samples := rs.ErrorRate()
		sc.ErrorRate = errRate
		sc.QuotaPressure = rs.Quota.Pressure(now)
		if samples >= a.cfg.MinErrorSamples && errRate >= a.cfg.MaxErrorRate {
			sc.ExcludeReason = fmt.Sprintf("error rate %.0f%% >= %.0f%%", errRate*100, a.cfg.MaxErrorRate*100)
			return sc
		}
	}

	// 5. Prompt-cache warmth for this session & candidate.
	cacheTTL := cand.CacheTTL
	if cacheTTL <= 0 {
		cacheTTL = a.cfg.DefaultCacheTTL
	}
	longTTL := cand.LongCacheTTL
	if longTTL <= 0 {
		longTTL = a.cfg.LongCacheTTL
	}
	if cacheEntry, ok := a.store.SessionCache(req.SessionID, cand.Key); ok {
		sc.WarmCachedTokens = cacheEntry.WarmTokens(now, cacheTTL, longTTL)
	}

	// 6. Expected cost of THIS step (with cache hit/miss) and amortized cost.
	if sc.PriceKnown {
		sc.ExpectedCostUSD = stepExpectedCost(cand.Prices, req.EstimatedInputTokens, req.EstimatedOutputTokens, sc.WarmCachedTokens)
		sc.AmortizedCostUSD = stepAmortizedCost(cand.Prices, req.EstimatedInputTokens, req.EstimatedOutputTokens, sc.WarmCachedTokens, a.cfg.AmortizeSteps)
	}

	// 7. Composite score: amortized cost + latency penalty + error risk + quota pressure.
	latencyPenalty := (sc.LatencyP95Ms / 1000.0) * a.cfg.LatencyWeight
	errorPenalty := sc.ErrorRate * a.cfg.ErrorRateWeight
	quotaPenalty := sc.QuotaPressure * a.cfg.QuotaPressureWeight
	sc.TotalScore = sc.AmortizedCostUSD + latencyPenalty + errorPenalty + quotaPenalty
	sc.Eligible = true
	return sc
}

// stepExpectedCost computes the exact expected USD cost of THIS step given
// warm cached prefix tokens.
func stepExpectedCost(p Prices, inputTokens, outputTokens, warmCached int64) float64 {
	if p.FlatRate || !p.Known() {
		return 0
	}
	inTok := max(inputTokens, 0)
	outTok := max(outputTokens, 0)
	cached := min(max(warmCached, 0), inTok)
	uncached := inTok - cached
	return (float64(cached)*p.EffectiveCacheRead() +
		float64(uncached)*p.EffectiveCacheWrite() +
		float64(outTok)*p.Output) / 1e6
}

// stepAmortizedCost blends the immediate cache-write cost of switching with
// steady-state cached steps over amortizeSteps, so a cold alternative that is
// dramatically cheaper per step can still win when the savings pay back the
// one-time cache re-warm.
func stepAmortizedCost(p Prices, inputTokens, outputTokens, warmCached int64, amortizeSteps int) float64 {
	immediate := stepExpectedCost(p, inputTokens, outputTokens, warmCached)
	if amortizeSteps <= 1 || p.FlatRate || !p.Known() || inputTokens <= 0 {
		return immediate
	}
	// Subsequent steps after warming will read the full input from cache.
	steady := stepExpectedCost(p, inputTokens, outputTokens, inputTokens)
	return (immediate + float64(amortizeSteps-1)*steady) / float64(amortizeSteps)
}

func (a *Arbiter) shouldKeepWarm(cur, best CandidateScore) (bool, string) {
	// For unknown-price fallback pool, keep warm route unless latency/error
	// score improved by more than HysteresisFraction.
	scoreDiff := cur.TotalScore - best.TotalScore
	if scoreDiff <= 0 {
		return true, fmt.Sprintf("kept warm cache on %s (score %.6f <= %s %.6f)", cur.Key, cur.TotalScore, best.Key, best.TotalScore)
	}

	relImprovement := 1.0
	if cur.TotalScore > 0 {
		relImprovement = scoreDiff / cur.TotalScore
	}

	if relImprovement < a.cfg.HysteresisFraction {
		return true, fmt.Sprintf("kept warm cache on %s (%d cached tokens; %.1f%% improvement from %s below %.1f%% hysteresis)",
			cur.Key, cur.WarmCachedTokens, relImprovement*100, best.Key, a.cfg.HysteresisFraction*100)
	}

	if cur.PriceKnown && best.PriceKnown {
		costDiff := cur.AmortizedCostUSD - best.AmortizedCostUSD
		// If the saving is purely cost-driven and below MinSavingsUSD (and
		// current has no meaningful error/quota penalty), keep warm cache.
		if costDiff < a.cfg.MinSavingsUSD && cur.ErrorRate < 0.10 && cur.QuotaPressure < 0.85 {
			return true, fmt.Sprintf("kept warm cache on %s (%d cached tokens; saving $%.5f/step below $%.5f threshold)",
				cur.Key, cur.WarmCachedTokens, max(0, costDiff), a.cfg.MinSavingsUSD)
		}
	}

	return false, ""
}

func sortCandidateIndices(indices []int, scores []CandidateScore) {
	sort.Slice(indices, func(i, j int) bool {
		a := scores[indices[i]]
		b := scores[indices[j]]
		if math.Abs(a.TotalScore-b.TotalScore) > 1e-12 {
			return a.TotalScore < b.TotalScore
		}
		if math.Abs(a.ExpectedCostUSD-b.ExpectedCostUSD) > 1e-12 {
			return a.ExpectedCostUSD < b.ExpectedCostUSD
		}
		if math.Abs(a.LatencyP50Ms-b.LatencyP50Ms) > 1e-6 {
			return a.LatencyP50Ms < b.LatencyP50Ms
		}
		return a.Key.String() < b.Key.String()
	})
}

func buildDecisionReason(
	req StepRequest,
	best CandidateScore,
	currentIdx int,
	currentExcludeReason string,
	scores []CandidateScore,
	switched, usedFallbackPricing, usedDegraded bool,
) string {
	var prefix string
	switch {
	case usedFallbackPricing && usedDegraded:
		prefix = fmt.Sprintf("fallback to degraded unknown-price candidate %s (no healthy priced candidates)", best.Key)
	case usedFallbackPricing:
		prefix = fmt.Sprintf("fallback to unknown-price candidate %s (no eligible priced candidates)", best.Key)
	case usedDegraded:
		prefix = fmt.Sprintf("selected least-degraded candidate %s (all candidates above error threshold)", best.Key)
	case switched && currentIdx >= 0 && currentExcludeReason != "":
		prefix = fmt.Sprintf("switched from %s (%s) to %s", req.Current, currentExcludeReason, best.Key)
	case switched && currentIdx >= 0 && scores[currentIdx].WarmCachedTokens == 0:
		prefix = fmt.Sprintf("switched to %s (cold cache; $%.5f vs $%.5f)", best.Key, best.ExpectedCostUSD, scores[currentIdx].ExpectedCostUSD)
	case switched && currentIdx >= 0:
		prefix = fmt.Sprintf("switched to %s (savings outweigh warm cache on %s; amortized $%.5f vs $%.5f)",
			best.Key, req.Current, best.AmortizedCostUSD, scores[currentIdx].AmortizedCostUSD)
	case req.Current.Provider != "" && best.WarmCachedTokens > 0:
		prefix = fmt.Sprintf("kept warm cache on %s (%d cached tokens; expected $%.5f)", best.Key, best.WarmCachedTokens, best.ExpectedCostUSD)
	default:
		if best.FlatRate {
			prefix = fmt.Sprintf("selected flat-rate %s (quota pressure %.0f%%)", best.Key, best.QuotaPressure*100)
		} else {
			prefix = fmt.Sprintf("selected %s (expected $%.5f, score %.5f)", best.Key, best.ExpectedCostUSD, best.TotalScore)
		}
	}
	return prefix
}

func noEligibleReason(scores []CandidateScore, tier string) string {
	if len(scores) == 0 {
		return "no candidates available"
	}
	reasons := make([]string, 0, min(len(scores), 3))
	for _, sc := range scores {
		if sc.ExcludeReason != "" {
			reasons = append(reasons, fmt.Sprintf("%s: %s", sc.Key, sc.ExcludeReason))
		}
		if len(reasons) == 3 {
			break
		}
	}
	if tier != "" {
		return fmt.Sprintf("no eligible candidates for tier %q (%s)", tier, strings.Join(reasons, "; "))
	}
	return fmt.Sprintf("no eligible candidates (%s)", strings.Join(reasons, "; "))
}
