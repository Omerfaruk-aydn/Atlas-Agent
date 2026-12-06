package harnessmetrics

import (
	"fmt"
	"strconv"
)

// Events written by the spot-market model arbiter (options.arbitrage).
const (
	// ArbitrageDecision is recorded for each step the arbiter evaluated.
	// Attrs: selected, tier, saved (estimated dollars saved vs baseline),
	// reason.
	ArbitrageDecision Kind = "arbitrage_decision"
	// ArbitrageSwitch is recorded when the arbiter switches route (provider,
	// account, or model). Attrs: from, to, tier, saved, reason.
	ArbitrageSwitch Kind = "arbitrage_switch"
)

// ArbitrageTotals aggregates arbitrage events over a set of harness events.
type ArbitrageTotals struct {
	Decisions int
	Switches  int
	SavedUSD  float64
}

// ArbitrageSavings totals the arbitrage events of one session, or of every
// session when sessionID is empty.
func ArbitrageSavings(events []Event, sessionID string) ArbitrageTotals {
	var t ArbitrageTotals
	for _, e := range events {
		if sessionID != "" && e.Session != sessionID {
			continue
		}
		switch e.Kind {
		case ArbitrageDecision:
			t.Decisions++
			if saved, err := strconv.ParseFloat(e.Attrs["saved"], 64); err == nil && saved > 0 {
				t.SavedUSD += saved
			}
		case ArbitrageSwitch:
			t.Switches++
		}
	}
	return t
}

// FormatArbitrageSavings renders totals as a compact one-line summary, or ""
// when no arbitrage events were recorded.
func FormatArbitrageSavings(t ArbitrageTotals) string {
	if t.Decisions == 0 && t.Switches == 0 {
		return ""
	}
	return fmt.Sprintf("arbitrage saved ~$%.4f (%d decisions, %d switches)", t.SavedUSD, t.Decisions, t.Switches)
}
