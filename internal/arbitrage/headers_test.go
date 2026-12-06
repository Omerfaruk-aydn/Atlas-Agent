package arbitrage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseRateLimitHeaders(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)

	tests := []struct {
		name              string
		headers           map[string]string
		wantFound         bool
		wantRemReq        *int64
		wantLimReq        *int64
		wantRemTok        *int64
		wantLimTok        *int64
		wantCredits       *float64
		wantUsedPct       *float64
		wantExhausted     bool
		wantCooldownAfter bool
	}{
		{
			name:      "empty headers",
			headers:   nil,
			wantFound: false,
		},
		{
			name: "anthropic rate limit headers",
			headers: map[string]string{
				"Anthropic-Ratelimit-Requests-Limit":          "1000",
				"Anthropic-Ratelimit-Requests-Remaining":      "250",
				"Anthropic-Ratelimit-Requests-Reset":          "2026-12-04T15:01:00Z",
				"Anthropic-Ratelimit-Input-Tokens-Limit":      "400000",
				"Anthropic-Ratelimit-Input-Tokens-Remaining":  "120000",
				"Anthropic-Ratelimit-Output-Tokens-Remaining": "40000",
				"Anthropic-Ratelimit-Input-Tokens-Reset":      "2026-12-04T15:01:00Z",
			},
			wantFound:  true,
			wantRemReq: ptrInt64(250),
			wantLimReq: ptrInt64(1000),
			// Picks minimum of input/output remaining so we never overestimate.
			wantRemTok: ptrInt64(40_000),
			wantLimTok: ptrInt64(400_000),
		},
		{
			name: "openai duration reset headers exhausted",
			headers: map[string]string{
				"x-ratelimit-limit-requests":     "500",
				"x-ratelimit-remaining-requests": "0",
				"x-ratelimit-reset-requests":     "30s",
				"x-ratelimit-limit-tokens":       "100000",
				"x-ratelimit-remaining-tokens":   "5000",
				"x-ratelimit-reset-tokens":       "1m10s",
			},
			wantFound:     true,
			wantRemReq:    ptrInt64(0),
			wantLimReq:    ptrInt64(500),
			wantRemTok:    ptrInt64(5000),
			wantLimTok:    ptrInt64(100_000),
			wantExhausted: true,
		},
		{
			name: "retry-after-ms header",
			headers: map[string]string{
				"Retry-After-Ms": "2500",
			},
			wantFound:         true,
			wantExhausted:     true,
			wantCooldownAfter: true,
		},
		{
			name: "retry-after HTTP date",
			headers: map[string]string{
				"Retry-After": "Fri, 04 Dec 2026 15:05:00 GMT",
			},
			wantFound:         true,
			wantExhausted:     true,
			wantCooldownAfter: true,
		},
		{
			name: "openrouter remaining credits zero",
			headers: map[string]string{
				"X-OpenRouter-Credits-Remaining": "0",
			},
			wantFound:     true,
			wantCredits:   ptrFloat64(0),
			wantExhausted: true,
		},
		{
			name: "codex primary and secondary window percent",
			headers: map[string]string{
				"x-codex-primary-used-percent":   "42.5",
				"x-codex-secondary-used-percent": "88.0",
				"x-codex-primary-reset-at":       "2026-12-04T20:00:00Z",
			},
			wantFound:   true,
			wantUsedPct: ptrFloat64(88.0),
		},
		{
			name: "generic IETF ratelimit headers with unix epoch reset",
			headers: map[string]string{
				"RateLimit-Limit":     "60",
				"RateLimit-Remaining": "12",
				"RateLimit-Reset":     "1796396520",
			},
			wantFound:  true,
			wantRemReq: ptrInt64(12),
			wantLimReq: ptrInt64(60),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			qw, ok := ParseRateLimitHeaders(tc.headers, now)
			require.Equal(t, tc.wantFound, ok)
			if !tc.wantFound {
				return
			}
			require.Equal(t, tc.wantRemReq, qw.RemainingRequests)
			require.Equal(t, tc.wantLimReq, qw.LimitRequests)
			require.Equal(t, tc.wantRemTok, qw.RemainingTokens)
			require.Equal(t, tc.wantLimTok, qw.LimitTokens)
			require.Equal(t, tc.wantCredits, qw.RemainingCredits)
			require.Equal(t, tc.wantUsedPct, qw.WindowUsedPercent)

			exhausted, _ := qw.IsExhausted(now, 1000)
			require.Equal(t, tc.wantExhausted, exhausted)
			if tc.wantCooldownAfter {
				require.True(t, qw.CooldownUntil.After(now))
			}
		})
	}
}

func TestParseErrorQuota(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)

	qw, ok := ParseErrorQuota(`HTTP 429: {"error": {"message": "RESOURCE_EXHAUSTED", "quotaResetDelay": "2m30s"}}`, nil, now)
	require.True(t, ok)
	require.Equal(t, "quota", qw.CooldownReason)
	require.Equal(t, now.Add(2*time.Minute+30*time.Second), qw.CooldownUntil)

	qw2, ok := ParseErrorQuota(`Rate limit reached, try again in 15 seconds`, nil, now)
	require.True(t, ok)
	require.Equal(t, "rate_limit", qw2.CooldownReason)
	require.Equal(t, now.Add(15*time.Second), qw2.CooldownUntil)

	_, ok = ParseErrorQuota(`invalid json syntax`, nil, now)
	require.False(t, ok)
}

func ptrInt64(v int64) *int64       { return &v }
func ptrFloat64(v float64) *float64 { return &v }
