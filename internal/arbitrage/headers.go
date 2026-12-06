package arbitrage

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ParseRateLimitHeaders extracts quota and rate-limit observations from HTTP
// response headers returned by common LLM providers:
//   - Anthropic: anthropic-ratelimit-{requests,tokens,input-tokens,output-tokens}-{limit,remaining,reset}
//   - OpenAI / Groq / Together / Fireworks: x-ratelimit-{limit,remaining,reset}-{requests,tokens}
//   - Generic / IETF draft: ratelimit-{limit,remaining,reset}, x-ratelimit-{limit,remaining,reset}
//   - Retry backoff: retry-after, retry-after-ms
//   - Credits / billing: x-ratelimit-remaining-credits, x-credits-remaining
//   - Subscription windows (Codex / Copilot / 5h / daily): x-codex-primary-used-percent,
//     x-codex-primary-reset-at, x-ratelimit-used-percent, x-ratelimit-reset-5h, x-ratelimit-reset-daily
//
// Returns the parsed QuotaWindow and true if any rate-limit header was found.
func ParseRateLimitHeaders(headers map[string]string, now time.Time) (QuotaWindow, bool) {
	if len(headers) == 0 {
		return QuotaWindow{}, false
	}
	if now.IsZero() {
		now = time.Now()
	}

	// Normalize keys to lowercase once for case-insensitive matching.
	norm := make(map[string]string, len(headers))
	for k, v := range headers {
		lk := strings.ToLower(strings.TrimSpace(k))
		tv := strings.TrimSpace(v)
		if lk != "" && tv != "" {
			norm[lk] = tv
		}
	}

	var qw QuotaWindow
	found := false

	// Requests remaining & limit.
	if v, ok := firstInt64(norm,
		"anthropic-ratelimit-requests-remaining",
		"x-ratelimit-remaining-requests",
		"x-ratelimit-remaining",
		"ratelimit-remaining",
	); ok {
		qw.RemainingRequests = &v
		found = true
	}
	if v, ok := firstInt64(norm,
		"anthropic-ratelimit-requests-limit",
		"x-ratelimit-limit-requests",
		"x-ratelimit-limit",
		"ratelimit-limit",
	); ok {
		qw.LimitRequests = &v
		found = true
	}
	if t, ok := firstResetTime(norm, now,
		"anthropic-ratelimit-requests-reset",
		"x-ratelimit-reset-requests",
		"x-ratelimit-reset",
		"ratelimit-reset",
	); ok {
		qw.RequestsResetAt = t
		found = true
	}

	// Tokens remaining & limit. Anthropic splits input/output token limits;
	// take the minimum remaining if both are present so we never overestimate.
	if v, ok := firstInt64(norm,
		"anthropic-ratelimit-tokens-remaining",
		"x-ratelimit-remaining-tokens",
	); ok {
		qw.RemainingTokens = &v
		found = true
	} else if inRem, okIn := firstInt64(norm, "anthropic-ratelimit-input-tokens-remaining"); okIn {
		rem := inRem
		if outRem, okOut := firstInt64(norm, "anthropic-ratelimit-output-tokens-remaining"); okOut && outRem < rem {
			rem = outRem
		}
		qw.RemainingTokens = &rem
		found = true
	}

	if v, ok := firstInt64(norm,
		"anthropic-ratelimit-tokens-limit",
		"x-ratelimit-limit-tokens",
		"anthropic-ratelimit-input-tokens-limit",
	); ok {
		qw.LimitTokens = &v
		found = true
	}
	if t, ok := firstResetTime(norm, now,
		"anthropic-ratelimit-tokens-reset",
		"anthropic-ratelimit-input-tokens-reset",
		"x-ratelimit-reset-tokens",
	); ok {
		qw.TokensResetAt = t
		found = true
	}

	// Remaining credits (e.g. OpenRouter / prepaid APIs).
	if v, ok := firstFloat64(norm,
		"x-ratelimit-remaining-credits",
		"x-credits-remaining",
		"x-openrouter-credits-remaining",
	); ok {
		qw.RemainingCredits = &v
		found = true
	}

	// Subscription window usage percent (5h / daily / Codex / Copilot).
	if v, ok := firstFloat64(norm,
		"x-codex-primary-used-percent",
		"x-ratelimit-used-percent",
		"x-quota-used-percent",
	); ok {
		pct := v
		if sec, okSec := firstFloat64(norm, "x-codex-secondary-used-percent"); okSec && sec > pct {
			pct = sec
		}
		qw.WindowUsedPercent = &pct
		found = true
	}
	if t, ok := firstResetTime(norm, now,
		"x-codex-primary-reset-at",
		"x-ratelimit-reset-5h",
		"x-ratelimit-reset-daily",
		"x-quota-reset-at",
	); ok {
		qw.WindowResetAt = t
		found = true
	}

	// Explicit retry backoff headers.
	if raw, ok := norm["retry-after-ms"]; ok {
		if ms, err := strconv.ParseFloat(raw, 64); err == nil && ms > 0 {
			qw.CooldownUntil = now.Add(time.Duration(ms * float64(time.Millisecond)))
			qw.CooldownReason = "rate_limit"
			found = true
		}
	} else if raw, ok := norm["retry-after"]; ok {
		if t, ok := parseResetValue(raw, now); ok && t.After(now) {
			qw.CooldownUntil = t
			qw.CooldownReason = "rate_limit"
			found = true
		}
	}

	if found {
		qw.ObservedAt = now
	}
	return qw, found
}

// MergeQuota merges a newer QuotaWindow observation into an existing one,
// preserving fields not present in the newer observation while dropping
// expired deadlines.
func MergeQuota(prev, next QuotaWindow, now time.Time) QuotaWindow {
	out := prev
	if next.RemainingRequests != nil {
		v := *next.RemainingRequests
		out.RemainingRequests = &v
	}
	if next.LimitRequests != nil {
		v := *next.LimitRequests
		out.LimitRequests = &v
	}
	if !next.RequestsResetAt.IsZero() {
		out.RequestsResetAt = next.RequestsResetAt
	}
	if next.RemainingTokens != nil {
		v := *next.RemainingTokens
		out.RemainingTokens = &v
	}
	if next.LimitTokens != nil {
		v := *next.LimitTokens
		out.LimitTokens = &v
	}
	if !next.TokensResetAt.IsZero() {
		out.TokensResetAt = next.TokensResetAt
	}
	if next.RemainingCredits != nil {
		v := *next.RemainingCredits
		out.RemainingCredits = &v
	}
	if next.WindowUsedPercent != nil {
		v := *next.WindowUsedPercent
		out.WindowUsedPercent = &v
	}
	if !next.WindowResetAt.IsZero() {
		out.WindowResetAt = next.WindowResetAt
	}
	if !next.CooldownUntil.IsZero() && next.CooldownUntil.After(out.CooldownUntil) {
		out.CooldownUntil = next.CooldownUntil
		out.CooldownReason = next.CooldownReason
	}
	if !next.ObservedAt.IsZero() {
		out.ObservedAt = next.ObservedAt
	}
	return pruneExpiredQuota(out, now)
}

// pruneExpiredQuota clears reset windows and cooldowns whose deadline has
// already passed.
func pruneExpiredQuota(q QuotaWindow, now time.Time) QuotaWindow {
	if !q.CooldownUntil.IsZero() && !q.CooldownUntil.After(now) {
		q.CooldownUntil = time.Time{}
		q.CooldownReason = ""
	}
	if !q.RequestsResetAt.IsZero() && !q.RequestsResetAt.After(now) {
		q.RemainingRequests = nil
		q.RequestsResetAt = time.Time{}
	}
	if !q.TokensResetAt.IsZero() && !q.TokensResetAt.After(now) {
		q.RemainingTokens = nil
		q.TokensResetAt = time.Time{}
	}
	if !q.WindowResetAt.IsZero() && !q.WindowResetAt.After(now) {
		q.WindowUsedPercent = nil
		q.WindowResetAt = time.Time{}
	}
	return q
}

var (
	errRetryDelayPattern   = regexp.MustCompile(`"(?:retryDelay|quotaResetDelay|retry_after)"\s*:\s*"?([0-9.]+(?:ms|[hms])?(?:[0-9.]+[hms])*)"?`)
	errResetTimePattern    = regexp.MustCompile(`"(?:quotaResetTimeStamp|resetTime|reset_at|resets_at)"\s*:\s*"([^"]+)"`)
	errResetSecondsPattern = regexp.MustCompile(`(?:try again|retry|resets?) in ([0-9.]+)\s*(ms|s|sec|seconds?|m|min|minutes?|h|hours?)\b`)
)

// ParseErrorQuota inspects an error string and optional response headers for
// rate-limit or quota exhaustion signals.
func ParseErrorQuota(errMsg string, headers map[string]string, now time.Time) (QuotaWindow, bool) {
	if now.IsZero() {
		now = time.Now()
	}
	qw, found := ParseRateLimitHeaders(headers, now)

	low := strings.ToLower(errMsg)
	isRateLimit := strings.Contains(low, "429") ||
		strings.Contains(low, "too many requests") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "rate_limit")
	isQuota := containsAny(low,
		"insufficient_quota", "resource_exhausted", "quota", "usage limit",
		"usage_limit", "credits", "out of credit", "billing", "daily limit",
		"monthly limit", "weekly limit",
	) || (!isRateLimit && containsAny(low, "limit exceeded", "limit reached"))

	if !isQuota && !isRateLimit {
		return qw, found
	}

	reason := "rate_limit"
	defaultWait := 45 * time.Second
	if isQuota {
		reason = "quota"
		defaultWait = time.Hour
	}

	if qw.CooldownUntil.IsZero() || !qw.CooldownUntil.After(now) {
		if d, ok := parseErrorResetDelay(errMsg, now); ok {
			qw.CooldownUntil = now.Add(d)
		} else {
			qw.CooldownUntil = now.Add(defaultWait)
		}
	}
	qw.CooldownReason = reason
	qw.ObservedAt = now
	return qw, true
}

func parseErrorResetDelay(text string, now time.Time) (time.Duration, bool) {
	if m := errRetryDelayPattern.FindStringSubmatch(text); m != nil {
		v := m[1]
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			v += "s"
		}
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d, true
		}
	}
	if m := errResetTimePattern.FindStringSubmatch(text); m != nil {
		if t, err := time.Parse(time.RFC3339, m[1]); err == nil && t.After(now) {
			return t.Sub(now), true
		}
	}
	if m := errResetSecondsPattern.FindStringSubmatch(strings.ToLower(text)); m != nil {
		if n, err := strconv.ParseFloat(m[1], 64); err == nil && n > 0 {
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

func firstInt64(norm map[string]string, keys ...string) (int64, bool) {
	for _, k := range keys {
		if raw, ok := norm[k]; ok {
			if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
				return v, true
			}
			if f, err := strconv.ParseFloat(raw, 64); err == nil {
				return int64(f), true
			}
		}
	}
	return 0, false
}

func firstFloat64(norm map[string]string, keys ...string) (float64, bool) {
	for _, k := range keys {
		if raw, ok := norm[k]; ok {
			cleaned := strings.TrimSuffix(raw, "%")
			if v, err := strconv.ParseFloat(strings.TrimSpace(cleaned), 64); err == nil {
				return v, true
			}
		}
	}
	return 0, false
}

func firstResetTime(norm map[string]string, now time.Time, keys ...string) (time.Time, bool) {
	for _, k := range keys {
		if raw, ok := norm[k]; ok {
			if t, ok := parseResetValue(raw, now); ok {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

// parseResetValue handles RFC3339 timestamps, HTTP dates, Go duration strings
// (e.g. "12s", "1m30s", "6ms"), unix epoch seconds, and relative seconds.
func parseResetValue(raw string, now time.Time) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	if t, err := http.ParseTime(raw); err == nil {
		return t, true
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return now.Add(d), true
	}
	// Bare numeric: values >= 1e9 are treated as Unix timestamps (seconds or
	// milliseconds), smaller positive numbers as relative seconds.
	if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 {
		switch {
		case f >= 1e12:
			return time.UnixMilli(int64(f)), true
		case f >= 1e9:
			return time.Unix(int64(f), 0), true
		default:
			return now.Add(time.Duration(f * float64(time.Second))), true
		}
	}
	return time.Time{}, false
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
