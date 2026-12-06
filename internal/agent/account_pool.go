package agent

import (
	"cmp"
	"context"
	"errors"
	"iter"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// Default cooldowns when a provider does not say when an account may try
// again.
const (
	defaultQuotaCooldown       = time.Hour
	defaultRateLimitCooldown   = 45 * time.Second
	defaultAuthCooldown        = 10 * time.Minute
	defaultUnsupportedCooldown = 6 * time.Hour
	// maxCooldown caps a provider-reported reset time, so a wrong value
	// never parks an account for days.
	maxCooldown = 7 * 24 * time.Hour
	// maxPeekParts bounds how many stream parts are held back while
	// looking for an error that arrives before any content.
	maxPeekParts = 4
)

// accountFailure is how an account failed a request.
type accountFailure int

const (
	failureOther accountFailure = iota
	failureQuota
	failureRateLimit
	failureAuth
	failureUnsupported
)

// poolMember is one account of an accountPool.
type poolMember struct {
	slot  string
	label string

	mu    sync.Mutex
	cred  config.Credential
	model fantasy.LanguageModel
}

func (m *poolMember) current() (config.Credential, fantasy.LanguageModel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cred, m.model
}

func (m *poolMember) set(cred config.Credential, model fantasy.LanguageModel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cred, m.model = cred, model
}

func (m *poolMember) name() string {
	if m.label != "" {
		return m.label
	}
	return m.slot
}

// accountPoolDeps is what an accountPool needs from the coordinator.
type accountPoolDeps struct {
	providerID string
	modelID    string
	tracker    *credentials.Accounts
	// build makes the model for one account.
	build func(ctx context.Context, cred config.Credential) (fantasy.LanguageModel, error)
	// refresh renews one account's OAuth token and returns it updated.
	refresh func(ctx context.Context, slot string) (config.Credential, error)
	// start is the member index a new session starts on when the
	// tracker has no working account recorded (round-robin spreading).
	start int
	// ranker and observer are the optional spot-market arbitrage hooks (nil
	// when arbitrage is off).
	ranker   arbitrage.AccountRanker
	observer arbitrage.Observer
}

// accountPool is a LanguageModel that serves one model from several
// accounts of a provider. A request goes to the account in use; when that
// account is out of quota, rate-limited, signed out or lacks the model,
// the same request is sent to the next account at once, so the turn goes
// on without an error or a retry delay. Cooldowns are shared through the
// tracker, so every session and later process skips an exhausted account
// until its quota resets.
type accountPool struct {
	deps    accountPoolDeps
	members []*poolMember

	mu     sync.Mutex
	active int

	// planFallback is set when the session has a plan fallback for this
	// model (see withPlanFallbacks): once every account is out, the pool
	// says so at once with an accountsExhaustedError instead of probing
	// an exhausted account again, and the turn moves to that model.
	planFallback atomic.Bool
}

// accountsExhaustedError says that every account able to serve a model
// is out of quota, rate-limited, signed out or lacks the model. It travels
// as the Cause of a 429 ProviderError, so the retry loop hands the next
// attempt to the model chain at once.
type accountsExhaustedError struct {
	provider string
	model    string
	// until is when the first account is expected back; zero if unknown.
	until time.Time
	cause error
}

func (e *accountsExhaustedError) Error() string {
	msg := "every account of " + e.provider + " that can use " + e.model + " is unavailable"
	if e.cause != nil {
		msg += ": " + e.cause.Error()
	}
	return msg
}

func (e *accountsExhaustedError) Unwrap() error { return e.cause }

// exhausted builds the error run returns once no account is left.
func (p *accountPool) exhausted(cause error) error {
	var until time.Time
	for _, m := range p.members {
		cd, blocked := p.deps.tracker.Blocked(p.deps.providerID, m.slot, p.deps.modelID)
		if !blocked {
			continue
		}
		if until.IsZero() || cd.Until.Before(until) {
			until = cd.Until
		}
	}
	e := &accountsExhaustedError{provider: p.deps.providerID, model: p.deps.modelID, until: until, cause: cause}
	pe := &fantasy.ProviderError{
		Title:      "every account is out of quota",
		Message:    e.Error(),
		StatusCode: http.StatusTooManyRequests,
		// The chain moves to another model, so there is nothing to wait for.
		ResponseHeaders: map[string]string{"retry-after-ms": "1"},
		Cause:           e,
	}
	var cpe *fantasy.ProviderError
	if errors.As(cause, &cpe) {
		pe.Title = cmp.Or(cpe.Title, pe.Title)
		pe.Message = cmp.Or(cpe.Message, pe.Message)
	}
	return pe
}

var _ fantasy.LanguageModel = (*accountPool)(nil)

func newAccountPool(deps accountPoolDeps, members []*poolMember) *accountPool {
	p := &accountPool{deps: deps, members: members}
	p.active = deps.start % len(members)
	if slot := deps.tracker.Active(deps.providerID); slot != "" {
		for i, m := range members {
			if m.slot == slot {
				p.active = i
				break
			}
		}
	}
	return p
}

func (p *accountPool) Provider() string {
	_, m := p.members[0].current()
	return m.Provider()
}

func (p *accountPool) Model() string { return p.deps.modelID }

// order returns the members to try: the one in use, then the rest in
// order, with cooling-down members left out. When every member is cooling
// down, the one whose cooldown ends first is still tried once, because a
// quota can reset earlier than estimated, and allBlocked is true.
func (p *accountPool) order() (ready []int, allBlocked bool) {
	p.mu.Lock()
	start := p.active
	p.mu.Unlock()
	soonest, soonestAt := -1, time.Time{}
	for k := range p.members {
		i := (start + k) % len(p.members)
		cd, blocked := p.deps.tracker.Blocked(p.deps.providerID, p.members[i].slot, p.deps.modelID)
		if !blocked {
			ready = append(ready, i)
			continue
		}
		if soonest < 0 || cd.Until.Before(soonestAt) {
			soonest, soonestAt = i, cd.Until
		}
	}
	if len(ready) == 0 && soonest >= 0 {
		return []int{soonest}, true
	}
	if p.deps.ranker != nil && len(ready) > 1 {
		ready = p.rankReady(ready)
	}
	return ready, false
}

// rankReady lets the arbitrage ranker reorder the ready members. A ranking
// that does not name exactly the ready slots is ignored.
func (p *accountPool) rankReady(ready []int) []int {
	slots := make([]string, len(ready))
	idxBySlot := make(map[string]int, len(ready))
	for k, idx := range ready {
		slot := p.members[idx].slot
		slots[k] = slot
		idxBySlot[slot] = idx
	}
	ranked := p.deps.ranker.RankAccounts("", p.deps.providerID, p.deps.modelID, slots, time.Now())
	if len(ranked) != len(ready) {
		return ready
	}
	out := make([]int, 0, len(ready))
	seen := make(map[int]bool, len(ready))
	for _, slot := range ranked {
		idx, ok := idxBySlot[slot]
		if !ok || seen[idx] {
			return ready
		}
		seen[idx] = true
		out = append(out, idx)
	}
	return out
}

// observed runs call on model and reports the latency and outcome to the
// arbitrage observer, if one is set.
func (p *accountPool) observed(m *poolMember, model fantasy.LanguageModel, call func(fantasy.LanguageModel) error) error {
	started := time.Now()
	err := call(model)
	if p.deps.observer != nil {
		var headers map[string]string
		var pe *fantasy.ProviderError
		if errors.As(err, &pe) {
			headers = pe.ResponseHeaders
		}
		p.deps.observer.Observe(arbitrage.RequestObservation{
			Key:             arbitrage.CandidateKey{Provider: p.deps.providerID, Account: m.slot, Model: p.deps.modelID},
			Latency:         time.Since(started),
			Succeeded:       err == nil,
			Err:             err,
			ResponseHeaders: headers,
			Now:             time.Now(),
		})
	}
	return err
}

func (p *accountPool) setActive(i int) {
	p.mu.Lock()
	p.active = i
	p.mu.Unlock()
	p.deps.tracker.Succeeded(p.deps.providerID, p.members[i].slot)
}

// prepare renews an expired OAuth token before the request, so a signed-in
// account that sat unused for an hour does not fail its first call.
func (p *accountPool) prepare(ctx context.Context, m *poolMember) fantasy.LanguageModel {
	cred, model := m.current()
	if cred.OAuthToken == nil || !cred.OAuthToken.IsExpired() || p.deps.refresh == nil {
		return model
	}
	if fresh, err := p.renew(ctx, m); err == nil {
		return fresh
	}
	return model
}

// renew refreshes m's token and rebuilds its model.
func (p *accountPool) renew(ctx context.Context, m *poolMember) (fantasy.LanguageModel, error) {
	if p.deps.refresh == nil {
		return nil, errors.New("no token refresh configured")
	}
	cred, err := p.deps.refresh(ctx, m.slot)
	if err != nil {
		slog.Warn("Failed to refresh account token", "provider", p.deps.providerID, "account", m.name(), "error", err)
		return nil, err
	}
	model, err := p.deps.build(ctx, cred)
	if err != nil {
		return nil, err
	}
	m.set(cred, model)
	return model, nil
}

// run sends one request through the pool. call performs the request on a
// model and returns its error; a nil error ends the loop.
func (p *accountPool) run(ctx context.Context, call func(fantasy.LanguageModel) error) error {
	var lastErr error
	tried := 0
	order, allBlocked := p.order()
	if allBlocked && p.planFallback.Load() {
		// Probing an exhausted account would only delay the plan
		// fallback; the cooldown ends when the quota resets, and the
		// next turn starts on this model again.
		return p.exhausted(nil)
	}
	for _, i := range order {
		m := p.members[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		model := p.prepare(ctx, m)
		err := p.observed(m, model, call)
		if err == nil {
			p.setActive(i)
			return nil
		}
		kind := classifyAccountFailure(err)
		if kind == failureAuth {
			if fresh, rerr := p.renew(ctx, m); rerr == nil {
				if err = p.observed(m, fresh, call); err == nil {
					p.setActive(i)
					return nil
				}
				kind = classifyAccountFailure(err)
			}
		}
		if kind == failureOther || ctx.Err() != nil {
			return err
		}
		tried++
		lastErr = err
		cd := accountCooldown(kind, err, time.Now())
		cd.Model = ""
		if kind == failureUnsupported || kind == failureQuota && quotaIsPerModel(err) {
			cd.Model = p.deps.modelID
		}
		p.deps.tracker.Block(p.deps.providerID, m.slot, cd)
		slog.Info("Account unavailable, switching to the next account",
			"provider", p.deps.providerID, "model", p.deps.modelID,
			"account", m.name(), "reason", cd.Reason, "until", cd.Until.Format(time.RFC3339))
	}
	if lastErr == nil {
		lastErr = errors.New("no account of " + p.deps.providerID + " is available")
	}
	if tried > 1 {
		slog.Warn("Every account of the provider is unavailable", "provider", p.deps.providerID, "accounts", tried)
	}
	if tried > 0 && p.planFallback.Load() {
		return p.exhausted(lastErr)
	}
	return lastErr
}

func (p *accountPool) Generate(ctx context.Context, call fantasy.Call) (*fantasy.Response, error) {
	var resp *fantasy.Response
	err := p.run(ctx, func(m fantasy.LanguageModel) error {
		r, err := m.Generate(ctx, call)
		resp = r
		return err
	})
	return resp, err
}

func (p *accountPool) GenerateObject(ctx context.Context, call fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	var resp *fantasy.ObjectResponse
	err := p.run(ctx, func(m fantasy.LanguageModel) error {
		r, err := m.GenerateObject(ctx, call)
		resp = r
		return err
	})
	return resp, err
}

func (p *accountPool) StreamObject(ctx context.Context, call fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	var resp fantasy.ObjectStreamResponse
	err := p.run(ctx, func(m fantasy.LanguageModel) error {
		r, err := m.StreamObject(ctx, call)
		resp = r
		return err
	})
	return resp, err
}

// Stream opens the stream on the account in use. Quota errors often
// arrive as the first event of an accepted stream rather than as an HTTP
// status, so the first parts are held back until real content shows up;
// an early error moves the request to the next account before the caller
// sees anything.
func (p *accountPool) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	var resp fantasy.StreamResponse
	err := p.run(ctx, func(m fantasy.LanguageModel) error {
		stream, err := m.Stream(ctx, call)
		if err != nil {
			return err
		}
		next, stop := iter.Pull(iter.Seq[fantasy.StreamPart](stream))
		var held []fantasy.StreamPart
		done := false
		for len(held) < maxPeekParts {
			part, ok := next()
			if !ok {
				done = true
				break
			}
			if part.Type == fantasy.StreamPartTypeError && part.Error != nil && classifyAccountFailure(part.Error) != failureOther {
				stop()
				return part.Error
			}
			held = append(held, part)
			if part.Type != fantasy.StreamPartTypeWarnings {
				break
			}
		}
		resp = func(yield func(fantasy.StreamPart) bool) {
			defer stop()
			for _, part := range held {
				if !yield(part) {
					return
				}
			}
			if done {
				return
			}
			for {
				part, ok := next()
				if !ok || !yield(part) {
					return
				}
			}
		}
		return nil
	})
	return resp, err
}

// classifyAccountFailure says whether err is the account's own problem,
// which another account of the same provider may not have.
func classifyAccountFailure(err error) accountFailure {
	var pe *fantasy.ProviderError
	if !errors.As(err, &pe) {
		return failureOther
	}
	text := strings.ToLower(pe.Message + " " + pe.Title + " " + string(pe.ResponseBody))
	switch {
	case pe.IsContextTooLarge():
		return failureOther
	case pe.StatusCode == http.StatusUnauthorized || pe.AuthError:
		return failureAuth
	case pe.StatusCode == http.StatusPaymentRequired:
		return failureQuota
	case pe.StatusCode == http.StatusTooManyRequests:
		if mentionsQuota(text) {
			return failureQuota
		}
		return failureRateLimit
	case pe.StatusCode == http.StatusForbidden:
		if mentionsQuota(text) {
			return failureQuota
		}
		if mentionsUnsupported(text) {
			return failureUnsupported
		}
		return failureAuth
	case pe.StatusCode == http.StatusNotFound:
		if mentionsUnsupported(text) || strings.Contains(text, "model") {
			return failureUnsupported
		}
	case pe.StatusCode == http.StatusBadRequest:
		if mentionsQuota(text) {
			return failureQuota
		}
		if strings.Contains(text, "model_not_supported") {
			return failureUnsupported
		}
	case pe.StatusCode == 0 || pe.StatusCode == http.StatusOK:
		// A mid-stream error event carries no status of its own.
		if mentionsQuota(text) {
			return failureQuota
		}
	}
	return failureOther
}

var quotaWords = []string{
	"quota", "resource_exhausted", "insufficient_quota", "usage limit", "usage_limit",
	"limit reached", "limit exceeded", "exceeded your", "credits", "out of credit",
	"billing", "rate_limit_exceeded", "monthly limit", "daily limit", "weekly limit",
}

func mentionsQuota(text string) bool {
	for _, w := range quotaWords {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func mentionsUnsupported(text string) bool {
	for _, w := range []string{"model_not_supported", "not supported", "not available", "does not have access", "plan may not include", "not_found", "no access"} {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// quotaIsPerModel reports whether a quota error names one model's quota,
// as Antigravity's per-model limits do, so the account stays usable for
// other models.
func quotaIsPerModel(err error) bool {
	var pe *fantasy.ProviderError
	if !errors.As(err, &pe) {
		return false
	}
	text := strings.ToLower(pe.Message + string(pe.ResponseBody))
	return strings.Contains(text, "\"model\"") || strings.Contains(text, "per model") || strings.Contains(text, "for model")
}

var (
	// retryDelayPattern finds Google RetryInfo's "retryDelay": "123s" and
	// Antigravity's "quotaResetDelay": "1h2m3s".
	retryDelayPattern = regexp.MustCompile(`"(?:retryDelay|quotaResetDelay|retry_after)"\s*:\s*"?([0-9.]+(?:ms|[hms])?(?:[0-9.]+[hms])*)"?`)
	// resetTimePattern finds an absolute reset time.
	resetTimePattern = regexp.MustCompile(`"(?:quotaResetTimeStamp|resetTime|reset_at|resets_at)"\s*:\s*"([^"]+)"`)
	// resetSecondsPattern finds "try again in 20s" / "in 3 minutes".
	resetSecondsPattern = regexp.MustCompile(`(?:try again|retry|resets?) in ([0-9.]+)\s*(ms|s|sec|seconds?|m|min|minutes?|h|hours?)\b`)
)

// accountCooldown works out how long an account should be left out.
func accountCooldown(kind accountFailure, err error, now time.Time) credentials.Cooldown {
	cd := credentials.Cooldown{}
	var fallback time.Duration
	switch kind {
	case failureQuota:
		cd.Reason, fallback = credentials.ReasonQuota, defaultQuotaCooldown
	case failureRateLimit:
		cd.Reason, fallback = credentials.ReasonRateLimit, defaultRateLimitCooldown
	case failureAuth:
		cd.Reason, fallback = credentials.ReasonAuth, defaultAuthCooldown
	case failureUnsupported:
		cd.Reason, fallback = credentials.ReasonUnsupported, defaultUnsupportedCooldown
	}
	wait := fallback
	if kind == failureQuota || kind == failureRateLimit {
		if d, ok := reportedReset(err, now); ok {
			wait = d
		}
	}
	wait = min(max(wait, time.Second), maxCooldown)
	cd.Until = now.Add(wait)
	return cd
}

// reportedReset reads when the provider says the limit resets.
func reportedReset(err error, now time.Time) (time.Duration, bool) {
	var pe *fantasy.ProviderError
	if !errors.As(err, &pe) {
		return 0, false
	}
	for k, v := range pe.ResponseHeaders {
		switch strings.ToLower(k) {
		case "retry-after-ms":
			if ms, err := strconv.ParseFloat(v, 64); err == nil && ms > 0 {
				return time.Duration(ms) * time.Millisecond, true
			}
		case "retry-after":
			if s, err := strconv.ParseFloat(v, 64); err == nil && s > 0 {
				return time.Duration(s * float64(time.Second)), true
			}
			if t, err := http.ParseTime(v); err == nil && t.After(now) {
				return t.Sub(now), true
			}
		case "x-ratelimit-reset-requests", "x-ratelimit-reset-tokens", "x-ratelimit-reset":
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				return d, true
			}
		}
	}
	text := pe.Message + " " + string(pe.ResponseBody)
	if m := retryDelayPattern.FindStringSubmatch(text); m != nil {
		v := m[1]
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			v += "s"
		}
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d, true
		}
	}
	if m := resetTimePattern.FindStringSubmatch(text); m != nil {
		if t, err := time.Parse(time.RFC3339, m[1]); err == nil && t.After(now) {
			return t.Sub(now), true
		}
	}
	if m := resetSecondsPattern.FindStringSubmatch(strings.ToLower(text)); m != nil {
		n, err := strconv.ParseFloat(m[1], 64)
		if err == nil && n > 0 {
			unit := time.Second
			switch {
			case m[2] == "ms":
				unit = time.Millisecond
			case strings.HasPrefix(m[2], "m"):
				unit = time.Minute
			case strings.HasPrefix(m[2], "h"):
				unit = time.Hour
			}
			return time.Duration(n * float64(unit)), true
		}
	}
	return 0, false
}
