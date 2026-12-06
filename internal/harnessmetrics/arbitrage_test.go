package harnessmetrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArbitrageSavings(t *testing.T) {
	t.Parallel()

	events := []Event{
		{Kind: ArbitrageDecision, Session: "s1", Attrs: map[string]string{"selected": "openai/p/gpt-5", "saved": "0.0042"}},
		{Kind: ArbitrageSwitch, Session: "s1", Attrs: map[string]string{"from": "anthropic/p/claude", "to": "openai/p/gpt-5"}},
		{Kind: ArbitrageDecision, Session: "s2", Attrs: map[string]string{"selected": "deepseek/p/r1", "saved": "0.0100"}},
	}

	all := ArbitrageSavings(events, "")
	require.Equal(t, 2, all.Decisions)
	require.Equal(t, 1, all.Switches)
	require.InDelta(t, 0.0142, all.SavedUSD, 1e-9)
	require.Contains(t, FormatArbitrageSavings(all), "$0.0142")

	s1 := ArbitrageSavings(events, "s1")
	require.Equal(t, 1, s1.Decisions)
	require.Equal(t, 1, s1.Switches)
	require.InDelta(t, 0.0042, s1.SavedUSD, 1e-9)

	require.Empty(t, FormatArbitrageSavings(ArbitrageTotals{}))
}
