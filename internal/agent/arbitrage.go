package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
)

//go:embed templates/arbitrage_status_tool.md
var arbitrageStatusToolDescription string

// ArbitrageStatusToolName is the tool name for inspecting spot-market
// arbitrage telemetry and savings.
const ArbitrageStatusToolName = "arbitrage_status"

// arbitrageStores holds one MarketStore per data directory so every
// coordinator, account pool, and swarm worker shares live market state.
var arbitrageStores sync.Map // data dir -> *arbitrage.MarketStore

// arbitrageStoreFor returns the process-wide MarketStore persisted under
// dataDir, or an in-memory store when dataDir is empty or persist is false.
func arbitrageStoreFor(dataDir string, persist bool) *arbitrage.MarketStore {
	if dataDir == "" || !persist {
		return arbitrage.NewMarketStore()
	}
	if s, ok := arbitrageStores.Load(dataDir); ok {
		return s.(*arbitrage.MarketStore)
	}
	path := filepath.Join(dataDir, arbitrage.MarketStateFileName)
	s, _ := arbitrageStores.LoadOrStore(dataDir, arbitrage.LoadMarketStore(path))
	return s.(*arbitrage.MarketStore)
}

// buildArbiter constructs an *arbitrage.Arbiter when arbCfg is enabled, or
// returns nil when arbitrage is disabled (default).
func buildArbiter(dataDir string, arbCfg *config.Arbitrage) *arbitrage.Arbiter {
	if !arbCfg.IsEnabled() {
		return nil
	}
	store := arbitrageStoreFor(dataDir, arbCfg.ShouldPersist())
	return arbitrage.NewArbiter(arbCfg.ToArbiterConfig(), store)
}

// buildArbitrageCandidates expands the configured equivalence class for tier
// into concrete (provider, account, model) candidates populated strictly from
// catwalk/provider metadata and active account cooldowns. Unknown prices stay
// zero and are never invented.
func buildArbitrageCandidates(
	cfg *config.Config,
	arbCfg *config.Arbitrage,
	tracker *credentials.Accounts,
	tier string,
) []arbitrage.Candidate {
	if cfg == nil || !arbCfg.IsEnabled() || tier == "" {
		return nil
	}
	specs := arbCfg.EquivalenceClasses[tier]
	if len(specs) == 0 {
		return nil
	}

	var out []arbitrage.Candidate
	for _, spec := range specs {
		pc, ok := cfg.Providers.Get(spec.Provider)
		if !ok || pc.Disable {
			continue
		}
		catModel := cfg.GetModel(spec.Provider, spec.Model)
		var prices arbitrage.Prices
		var ctxWindow int64
		var supportsImages bool
		if catModel != nil {
			prices = arbitrage.Prices{
				Input:      catModel.CostPer1MIn,
				Output:     catModel.CostPer1MOut,
				CacheRead:  catModel.CostPer1MOutCached,
				CacheWrite: catModel.CostPer1MInCached,
				FlatRate:   spec.FlatRate,
			}
			ctxWindow = catModel.ContextWindow
			supportsImages = catModel.SupportsImages
		} else if spec.FlatRate {
			prices.FlatRate = true
		}

		creds := pc.Credentials()
		if len(creds) == 0 {
			out = append(out, arbitrage.Candidate{
				Key:            arbitrage.CandidateKey{Provider: spec.Provider, Account: config.PrimaryAccountSlot, Model: spec.Model},
				Tier:           tier,
				Prices:         prices,
				ContextWindow:  ctxWindow,
				SupportsImages: supportsImages,
			})
			continue
		}

		for _, cred := range creds {
			if len(spec.Accounts) > 0 && !slices.Contains(spec.Accounts, cred.Slot) {
				continue
			}
			if !pc.AccountAllows(cred.Slot, spec.Model) {
				continue
			}
			cand := arbitrage.Candidate{
				Key:            arbitrage.CandidateKey{Provider: spec.Provider, Account: cred.Slot, Model: spec.Model},
				Tier:           tier,
				Prices:         prices,
				ContextWindow:  ctxWindow,
				SupportsImages: supportsImages,
			}
			if tracker != nil {
				if cd, blocked := tracker.Blocked(spec.Provider, cred.Slot, spec.Model); blocked {
					cand.CooldownUntil = cd.Until
					cand.CooldownReason = cd.Reason
				}
			}
			out = append(out, cand)
		}
	}
	return out
}

// recordArbitrageDecision emits harnessmetrics events for an arbitrage
// decision and (when applicable) route switch.
func recordArbitrageDecision(
	rec *harnessmetrics.Recorder,
	sessionID, tier string,
	previous arbitrage.CandidateKey,
	dec arbitrage.Decision,
) {
	if rec == nil || !dec.Found {
		return
	}
	savedStr := strconv.FormatFloat(dec.EstimatedSavingsUSD, 'f', 6, 64)
	rec.Record(harnessmetrics.ArbitrageDecision, sessionID, map[string]string{
		"selected": dec.Selected.String(),
		"tier":     tier,
		"saved":    savedStr,
		"reason":   dec.Reason,
	})
	if dec.Switched {
		rec.Record(harnessmetrics.ArbitrageSwitch, sessionID, map[string]string{
			"from":   previous.String(),
			"to":     dec.Selected.String(),
			"tier":   tier,
			"saved":  savedStr,
			"reason": dec.Reason,
		})
	}
}

// ArbitrageStatusParams is the input schema for the arbitrage_status tool.
type ArbitrageStatusParams struct {
	Provider string `json:"provider,omitempty" description:"Optional provider ID filter."`
	Days     int    `json:"days,omitempty" description:"Number of days of harnessmetrics savings to summarize (default 14)."`
}

// ArbitrageStatusSnapshot is the structured payload returned by
// arbitrage_status.
type ArbitrageStatusSnapshot struct {
	Enabled   bool                           `json:"enabled"`
	Routes    []arbitrage.RouteStats         `json:"routes"`
	Savings   harnessmetrics.ArbitrageTotals `json:"savings"`
	UpdatedAt time.Time                      `json:"updated_at"`
}

// newArbitrageTools constructs the arbitrage_status AgentTool for wiring in
// coordinator.go.
func newArbitrageTools(dataDir string, arbCfg *config.Arbitrage) []fantasy.AgentTool {
	return []fantasy.AgentTool{
		fantasy.NewAgentTool(
			ArbitrageStatusToolName,
			arbitrageStatusToolDescription,
			func(_ context.Context, params ArbitrageStatusParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
				days := params.Days
				if days <= 0 {
					days = 14
				}
				now := time.Now()
				var routes []arbitrage.RouteStats
				if dataDir != "" {
					store := arbitrageStoreFor(dataDir, true)
					for _, r := range store.Snapshot(now) {
						if params.Provider != "" && !strings.EqualFold(r.Key.Provider, params.Provider) {
							continue
						}
						routes = append(routes, r)
					}
				}
				var totals harnessmetrics.ArbitrageTotals
				if dataDir != "" {
					if events, err := harnessmetrics.Load(dataDir, now.AddDate(0, 0, -days)); err == nil {
						totals = harnessmetrics.ArbitrageSavings(events, "")
					}
				}
				snap := ArbitrageStatusSnapshot{
					Enabled:   arbCfg.IsEnabled(),
					Routes:    routes,
					Savings:   totals,
					UpdatedAt: now.UTC(),
				}
				text := formatArbitrageStatusText(snap, days)
				meta, _ := json.Marshal(snap)
				return fantasy.WithResponseMetadata(fantasy.NewTextResponse(text), string(meta)), nil
			},
		),
	}
}

func formatArbitrageStatusText(snap ArbitrageStatusSnapshot, days int) string {
	var b strings.Builder
	state := "disabled (opt-in)"
	if snap.Enabled {
		state = "enabled"
	}
	fmt.Fprintf(&b, "Model arbitrage: %s\n", state)
	if line := harnessmetrics.FormatArbitrageSavings(snap.Savings); line != "" {
		fmt.Fprintf(&b, "Last %d days: %s\n", days, line)
	} else {
		fmt.Fprintf(&b, "Last %d days: no arbitrage decisions recorded\n", days)
	}
	if len(snap.Routes) == 0 {
		b.WriteString("No market observations recorded yet.\n")
		return b.String()
	}
	b.WriteString("\nObserved routes:\n")
	for _, r := range snap.Routes {
		p50, p95 := r.LatencyPercentiles()
		errRate, _ := r.ErrorRate()
		exhausted, why := r.Quota.IsExhausted(snap.UpdatedAt, 0)
		status := "ready"
		if exhausted {
			status = "blocked (" + why + ")"
		}
		fmt.Fprintf(&b, "  - %s: reqs=%d err=%.0f%% p50=%.0fms p95=%.0fms status=%s\n",
			r.Key, r.TotalRequests, errRate*100, p50, p95, status)
	}
	return b.String()
}
