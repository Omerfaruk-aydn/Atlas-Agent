package arbitrage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMarketStorePersistenceRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, MarketStateFileName)
	now := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)

	store := LoadMarketStore(path)
	store.now = func() time.Time { return now }

	key := CandidateKey{Provider: "anthropic", Account: "primary", Model: "claude-sonnet-4"}
	for _, ms := range []int{200, 300, 400, 500, 1200} {
		store.Observe(RequestObservation{
			Key:       key,
			SessionID: "sess-1",
			Latency:   time.Duration(ms) * time.Millisecond,
			Succeeded: true,
			ResponseHeaders: map[string]string{
				"anthropic-ratelimit-requests-limit":     "100",
				"anthropic-ratelimit-requests-remaining": "80",
				"anthropic-ratelimit-requests-reset":     now.Add(10 * time.Minute).Format(time.RFC3339),
			},
			PromptTokens: 25_000,
			Now:          now,
		})
	}
	store.Observe(RequestObservation{
		Key:       CandidateKey{Provider: "openai", Account: "acct-2", Model: "gpt-5"},
		Latency:   900 * time.Millisecond,
		Succeeded: false,
		Err:       errors.New("429 too many requests, try again in 45s"),
		Now:       now,
	})

	// Reload from disk in a fresh MarketStore instance.
	reloaded := LoadMarketStore(path)
	reloaded.now = func() time.Time { return now }

	rs, ok := reloaded.Route(key, now)
	require.True(t, ok)
	require.Equal(t, int64(5), rs.TotalRequests)
	require.Equal(t, int64(0), rs.TotalErrors)
	p50, p95 := rs.LatencyPercentiles()
	require.InDelta(t, 400.0, p50, 0.01)
	require.InDelta(t, 1200.0, p95, 0.01)
	require.NotNil(t, rs.Quota.RemainingRequests)
	require.Equal(t, int64(80), *rs.Quota.RemainingRequests)

	rs2, ok := reloaded.Route(CandidateKey{Provider: "openai", Account: "acct-2", Model: "gpt-5"}, now)
	require.True(t, ok)
	require.Equal(t, int64(1), rs2.TotalErrors)
	exhausted, _ := rs2.Quota.IsExhausted(now, 0)
	require.True(t, exhausted)

	// Expired cooldowns are pruned after deadline passes.
	rs2After, ok := reloaded.Route(CandidateKey{Provider: "openai", Account: "acct-2", Model: "gpt-5"}, now.Add(time.Minute))
	require.True(t, ok)
	exhaustedAfter, _ := rs2After.Quota.IsExhausted(now.Add(time.Minute), 0)
	require.False(t, exhaustedAfter)
}

func TestMarketStoreBoundedEvictionAndCorruptFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, MarketStateFileName)

	// Corrupt file on disk should not fail LoadMarketStore.
	require.NoError(t, os.WriteFile(path, []byte("{not valid json"), 0o600))
	store := LoadMarketStore(path)
	store.maxEntries = 3
	now := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)

	for i := range 5 {
		store.Observe(RequestObservation{
			Key:       CandidateKey{Provider: "p", Account: "a", Model: "m" + string(rune('0'+i))},
			Latency:   100 * time.Millisecond,
			Succeeded: true,
			Now:       now.Add(time.Duration(i) * time.Second),
		})
	}

	snap := store.Snapshot(now.Add(10 * time.Second))
	require.Len(t, snap, 3)
	// Oldest two (m0, m1) should be evicted; newest three (m2, m3, m4) kept.
	require.Equal(t, "m2", snap[0].Key.Model)
	require.Equal(t, "m3", snap[1].Key.Model)
	require.Equal(t, "m4", snap[2].Key.Model)

	// Latency ring buffer stays capped at MaxLatencySamples.
	key := CandidateKey{Provider: "p", Account: "a", Model: "m4"}
	for i := range MaxLatencySamples + 20 {
		store.Observe(RequestObservation{
			Key:       key,
			Latency:   time.Duration(i+1) * time.Millisecond,
			Succeeded: true,
			Now:       now.Add(time.Duration(i) * time.Millisecond),
		})
	}
	rs, ok := store.Route(key, now.Add(time.Minute))
	require.True(t, ok)
	require.Len(t, rs.LatencyMs, MaxLatencySamples)
	require.Len(t, rs.Outcomes, MaxOutcomeSamples)
}
