package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/spf13/cobra"
)

var arbitrageCmd = &cobra.Command{
	Use:   "arbitrage",
	Short: "Inspect and manage spot-market model arbitrage state",
	Long: "Inspect observed per-(provider, account, model) latency, error rates, " +
		"quota windows, and estimated savings from spot-market model arbitrage. " +
		"Does not contact any provider; API keys and tokens are never printed.",
}

var arbitrageStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show observed model arbitrage market state and savings",
	Example: `  atlas-agent arbitrage status
  atlas-agent arbitrage status --json
  atlas-agent arbitrage status --provider anthropic --days 30`,
	Args: cobra.NoArgs,
	RunE: runArbitrageStatus,
}

var arbitrageResetCmd = &cobra.Command{
	Use:   "reset",
	Short: "Clear persisted market observations for model arbitrage",
	Example: `  atlas-agent arbitrage reset
  atlas-agent arbitrage reset --provider openai`,
	Args: cobra.NoArgs,
	RunE: runArbitrageReset,
}

func init() {
	arbitrageStatusCmd.Flags().Bool("json", false, "output in JSON format")
	arbitrageStatusCmd.Flags().Int("days", 14, "how many days of harnessmetrics savings to summarize")
	arbitrageStatusCmd.Flags().String("provider", "", "filter routes to a single provider ID")

	arbitrageResetCmd.Flags().String("provider", "", "reset observations only for this provider ID (default: all)")

	arbitrageCmd.AddCommand(arbitrageStatusCmd)
	arbitrageCmd.AddCommand(arbitrageResetCmd)
	rootCmd.AddCommand(arbitrageCmd)
}

type jsonArbitrageRoute struct {
	Provider      string                `json:"provider"`
	Account       string                `json:"account"`
	Model         string                `json:"model"`
	TotalRequests int64                 `json:"total_requests"`
	TotalErrors   int64                 `json:"total_errors"`
	ErrorRate     float64               `json:"error_rate"`
	LatencyP50Ms  float64               `json:"latency_p50_ms"`
	LatencyP95Ms  float64               `json:"latency_p95_ms"`
	Exhausted     bool                  `json:"exhausted"`
	ExhaustReason string                `json:"exhaust_reason,omitempty"`
	QuotaPressure float64               `json:"quota_pressure"`
	Quota         arbitrage.QuotaWindow `json:"quota,omitzero"`
	UpdatedAt     time.Time             `json:"updated_at,omitzero"`
}

type jsonArbitrageStatus struct {
	DataDir string                         `json:"data_dir"`
	Days    int                            `json:"days"`
	Savings harnessmetrics.ArbitrageTotals `json:"savings"`
	Routes  []jsonArbitrageRoute           `json:"routes"`
}

func resolveArbitrageDataDir(cmd *cobra.Command) (string, error) {
	dataDir, _ := cmd.Flags().GetString("data-dir")
	if dataDir != "" {
		return dataDir, nil
	}
	debug, _ := cmd.Flags().GetBool("debug")
	cfg, err := config.Init("", dataDir, debug)
	if err != nil {
		return "", fmt.Errorf("failed to initialize config: %w", err)
	}
	return cfg.Config().Options.DataDirectory, nil
}

func runArbitrageStatus(cmd *cobra.Command, _ []string) error {
	days, _ := cmd.Flags().GetInt("days")
	if days <= 0 {
		return fmt.Errorf("--days must be positive")
	}
	asJSON, _ := cmd.Flags().GetBool("json")
	providerFilter, _ := cmd.Flags().GetString("provider")

	dataDir, err := resolveArbitrageDataDir(cmd)
	if err != nil {
		return err
	}
	return renderArbitrageStatus(cmd.OutOrStdout(), dataDir, providerFilter, days, asJSON, time.Now())
}

func renderArbitrageStatus(w io.Writer, dataDir, providerFilter string, days int, asJSON bool, now time.Time) error {
	statePath := filepath.Join(dataDir, arbitrage.MarketStateFileName)
	persisted := arbitrage.ReadMarketState(statePath)

	var totals harnessmetrics.ArbitrageTotals
	if events, err := harnessmetrics.Load(dataDir, now.AddDate(0, 0, -days)); err == nil {
		totals = harnessmetrics.ArbitrageSavings(events, "")
	}

	routes := make([]jsonArbitrageRoute, 0, len(persisted.Routes))
	for _, rs := range persisted.Routes {
		if providerFilter != "" && !strings.EqualFold(rs.Key.Provider, providerFilter) {
			continue
		}
		p50, p95 := rs.LatencyPercentiles()
		errRate, _ := rs.ErrorRate()
		exhausted, why := rs.Quota.IsExhausted(now, 0)
		routes = append(routes, jsonArbitrageRoute{
			Provider:      rs.Key.Provider,
			Account:       rs.Key.Account,
			Model:         rs.Key.Model,
			TotalRequests: rs.TotalRequests,
			TotalErrors:   rs.TotalErrors,
			ErrorRate:     errRate,
			LatencyP50Ms:  p50,
			LatencyP95Ms:  p95,
			Exhausted:     exhausted,
			ExhaustReason: why,
			QuotaPressure: rs.Quota.Pressure(now),
			Quota:         rs.Quota,
			UpdatedAt:     rs.UpdatedAt,
		})
	}

	if asJSON {
		payload := jsonArbitrageStatus{
			DataDir: dataDir,
			Days:    days,
			Savings: totals,
			Routes:  routes,
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	}

	if line := harnessmetrics.FormatArbitrageSavings(totals); line != "" {
		fmt.Fprintf(w, "Arbitrage (%dd): %s\n", days, line)
	} else {
		fmt.Fprintf(w, "Arbitrage (%dd): no arbitrage decisions recorded yet\n", days)
	}
	if len(routes) == 0 {
		fmt.Fprintln(w, "No persisted market observations found.")
		return nil
	}
	fmt.Fprintln(w, "\nObserved routes:")
	for _, r := range routes {
		status := "ready"
		if r.Exhausted {
			status = "blocked: " + r.ExhaustReason
		} else if r.QuotaPressure > 0 {
			status = fmt.Sprintf("ready (quota %.0f%% used)", r.QuotaPressure*100)
		}
		fmt.Fprintf(w, "  %s/%s/%s  reqs=%d  err=%.0f%%  p50=%.0fms  p95=%.0fms  %s\n",
			r.Provider, r.Account, r.Model, r.TotalRequests, r.ErrorRate*100, r.LatencyP50Ms, r.LatencyP95Ms, status)
	}
	return nil
}

func runArbitrageReset(cmd *cobra.Command, _ []string) error {
	provider, _ := cmd.Flags().GetString("provider")
	dataDir, err := resolveArbitrageDataDir(cmd)
	if err != nil {
		return err
	}
	store := arbitrage.LoadMarketStore(filepath.Join(dataDir, arbitrage.MarketStateFileName))
	store.Reset(provider)
	if provider == "" {
		fmt.Fprintln(cmd.OutOrStdout(), "Cleared all persisted model arbitrage observations.")
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "Cleared persisted model arbitrage observations for %s.\n", provider)
	}
	return nil
}
