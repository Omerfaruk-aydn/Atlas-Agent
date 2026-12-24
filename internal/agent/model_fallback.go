package agent

import (
	"errors"
	"net/http"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// modelChain tracks, for the lifetime of one Run, which model in a
// configured fallback list is currently serving a role. It exists because
// the retry middleware only ever retries the same model: a provider that
// answers 429 (rate limit or quota exhausted) keeps answering 429 on every
// retry, so without something to hand the next attempt to a different
// provider, a quota outage on the primary is a dead turn even when a
// perfectly usable fallback is configured.
//
// A chain is scoped to a single Run call, not shared across turns: quota
// limits are frequently transient (a burst limit, not an outage), so each
// new turn is worth one attempt against the primary before falling back
// again.
type modelChain struct {
	models []Model // models[0] is the primary; the rest are the configured fallbacks, in order.
	active int     // index into models of the model currently in use.
	// routed, when set, is the model the automatic router picked for the
	// current step. It applies only while the chain is on its primary
	// (active == 0): a 429 failover always wins over routing.
	routed *Model
	// routeFailed is set once the routed model failed a request: the
	// rest of the Run stays on the chain's own models, because a fast
	// model that is out of credits or down fails the same way next step.
	routeFailed   bool
	policy        *config.FallbackPolicy
	transientUsed int
}

// newModelChain builds a chain of primary followed by fallbacks, starting
// at startIndex -- 0 for the primary, or a sticky fallback's remembered
// index when its cooldown has not yet expired. An out-of-range startIndex
// (stale state from a fallback list that has since shrunk) is treated as 0
// rather than panicking or silently clamping to the last model.
func newModelChain(primary Model, fallbacks []Model, startIndex int) *modelChain {
	return newModelChainWithPolicy(primary, fallbacks, startIndex, nil)
}

func newModelChainWithPolicy(primary Model, fallbacks []Model, startIndex int, policy *config.FallbackPolicy) *modelChain {
	models := append([]Model{primary}, fallbacks...)
	if startIndex < 0 || startIndex >= len(models) {
		startIndex = 0
	}
	return &modelChain{models: models, active: startIndex, policy: policy}
}

// stickyFallback remembers which model a chain last failed over to, and
// until when that choice should stick, so a rate-limit cooldown can survive
// across separate Run calls instead of always retrying the primary model on
// the very next turn.
type stickyFallback struct {
	index int
	until time.Time
}

// activeIndex is the chain index a new Run should start at: index while the
// cooldown has not yet expired, otherwise back to the primary (0).
func (s stickyFallback) activeIndex(now time.Time) int {
	if s.until.IsZero() || !now.Before(s.until) {
		return 0
	}
	return s.index
}

// Current is the model presently in use.
func (c *modelChain) Current() Model {
	if c.routed != nil && c.active == 0 {
		return *c.routed
	}
	return c.models[c.active]
}

// Route sets the model the router chose for the coming step, or clears it
// when m is nil. It has no effect once the chain has failed over, and is
// ignored for the rest of the Run once a routed model failed.
func (c *modelChain) Route(m *Model) {
	if c.routeFailed {
		m = nil
	}
	c.routed = m
}

// RoutePhase selects a phase-specific model before a new model step.
// Configured rate-limit fallbacks remain available, but the phase model
// becomes primary.
func (c *modelChain) RoutePhase(model Model) {
	// A step routed by the fast/strong router must not shadow the phase
	// model once the phase router has selected one.
	c.routed = nil
	c.models[0] = model
	c.active = 0
}

// RefreshModels replaces clients rebuilt after credential renewal without
// changing this turn's selected model, fallback order, or active index.
func (c *modelChain) RefreshModels(primary Model, fallbacks []Model) {
	candidates := append([]Model{primary}, fallbacks...)
	if c.routed != nil && primary.Model != nil && c.routed.ModelCfg.Provider == primary.ModelCfg.Provider && c.routed.ModelCfg.Model == primary.ModelCfg.Model {
		routed := *c.routed
		routed.Model = primary.Model
		c.routed = &routed
	}
	for i, current := range c.models {
		for _, candidate := range candidates {
			if candidate.Model != nil && current.ModelCfg.Provider == candidate.ModelCfg.Provider && current.ModelCfg.Model == candidate.ModelCfg.Model {
				c.models[i].Model = candidate.Model
				break
			}
		}
	}
}

// Provider adapts Current for fantasy's ModelProvider hook, which is called
// fresh on every retry attempt -- including the first -- so a chain that has
// advanced by the time of a later attempt hands that attempt the new model
// without anything else needing to know.
func (c *modelChain) Provider() fantasy.LanguageModel {
	return c.Current().Model
}

// HandleRetry inspects a failure that fantasy is about to retry and, if it
// is a 429 (rate limit or quota) and a further model is configured, moves
// the chain to it. It reports whether it moved, so the caller can log the
// change; once moved, the chain does not move back to an earlier model
// within this Run even if that model would also fail -- it simply continues
// down the list on repeated 429s.
func (c *modelChain) HandleRetry(err *fantasy.ProviderError) bool {
	return c.HandleRetrySafely(err, false)
}

// HandleRetrySafely additionally requires a quiet stream for opt-in transient
// fallback. HTTP 429 retains the historical behavior for compatibility.
func (c *modelChain) HandleRetrySafely(err *fantasy.ProviderError, streamStarted bool) bool {
	// A failing routed model gives the attempt back to the primary first:
	// the router only chose it to save cost, and the session's own model
	// is the one the user configured to work.
	if err != nil && c.routed != nil && c.active == 0 && (!streamStarted || err.StatusCode == http.StatusTooManyRequests) {
		c.routed = nil
		c.routeFailed = true
		return true
	}
	// Every account able to serve the model is out: move to the
	// provider's plan fallback, the strongest model its other accounts
	// still have.
	var exhausted *accountsExhaustedError
	if err != nil && errors.As(err, &exhausted) {
		for i := c.active + 1; i < len(c.models); i++ {
			if c.models[i].planFallback && c.models[i].ModelCfg.Provider == exhausted.provider {
				c.active = i
				return true
			}
		}
	}
	if err != nil && err.StatusCode == http.StatusTooManyRequests {
		for i := c.active + 1; i < len(c.models); i++ {
			// An ordinary rate limit lasts seconds; it is no reason to
			// drop to a weaker model for the rest of the turn.
			if c.models[i].planFallback {
				continue
			}
			c.active = i
			return true
		}
		return false
	}
	if streamStarted || !c.transientFallbackEligible(err) {
		return false
	}
	for i := c.active + 1; i < len(c.models); i++ {
		if c.models[i].planFallback || c.models[i].ModelCfg.Provider == c.models[c.active].ModelCfg.Provider || !fallbackCompatible(c.models[0], c.models[i]) {
			continue
		}
		c.active = i
		c.transientUsed++
		return true
	}
	return false
}

// Fellback reports whether the chain has moved off the primary model.
func (c *modelChain) Fellback() bool {
	return c.active > 0
}

// isRateLimited reports whether err is the 429 (rate limit / quota) status
// HandleRetry acts on. Exported to agent.go so it does not need its own
// net/http import just to check a status code.
func isRateLimited(err *fantasy.ProviderError) bool {
	return err != nil && err.StatusCode == http.StatusTooManyRequests
}
