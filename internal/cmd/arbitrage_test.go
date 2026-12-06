package cmd

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/stretchr/testify/require"
)

func TestRenderArbitrageStatusTextAndJSON(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)

	store := arbitrage.LoadMarketStore(filepath.Join(dir, arbitrage.MarketStateFileName))
	store.Observe(arbitrage.RequestObservation{
		Key:       arbitrage.CandidateKey{Provider: "anthropic", Account: "primary", Model: "claude-sonnet-4"},
		Latency:   420 * time.Millisecond,
		Succeeded: true,
		ResponseHeaders: map[string]string{
			"anthropic-ratelimit-requests-limit":     "100",
			"anthropic-ratelimit-requests-remaining": "60",
			"anthropic-ratelimit-requests-reset":     now.Add(5 * time.Minute).Format(time.RFC3339),
		},
		Now: now,
	})

	rec := harnessmetrics.New(func() string { return dir })
	rec.Record(harnessmetrics.ArbitrageDecision, "s1", map[string]string{
		"selected": "anthropic/primary/claude-sonnet-4",
		"saved":    "0.002500",
	})

	var textBuf bytes.Buffer
	require.NoError(t, renderArbitrageStatus(&textBuf, dir, "", 14, false, now))
	require.Contains(t, textBuf.String(), "anthropic/primary/claude-sonnet-4")
	require.Contains(t, textBuf.String(), "p50=420ms")
	require.Contains(t, textBuf.String(), "quota 40% used")

	var jsonBuf bytes.Buffer
	require.NoError(t, renderArbitrageStatus(&jsonBuf, dir, "anthropic", 14, true, now))
	var parsed jsonArbitrageStatus
	require.NoError(t, json.Unmarshal(jsonBuf.Bytes(), &parsed))
	require.Len(t, parsed.Routes, 1)
	require.Equal(t, "anthropic", parsed.Routes[0].Provider)
	require.InDelta(t, 420.0, parsed.Routes[0].LatencyP50Ms, 0.1)
}
