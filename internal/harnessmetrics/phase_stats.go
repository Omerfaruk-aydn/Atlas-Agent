package harnessmetrics

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PhaseStats summarizes the phase routing decisions recorded in traces: how
// often each phase was served, how many model switches happened, and what
// their estimated cache and latency cost versus token saving was. It turns
// the transition policy into evidence that the harness stats and the
// improvement loop can read.
type PhaseStats struct {
	Decisions          int            `json:"decisions"`
	Switches           int            `json:"switches"`
	Kept               int            `json:"kept"`
	CachePenaltyUSD    float64        `json:"cache_penalty_usd"`
	LatencyPenaltyUSD  float64        `json:"latency_penalty_usd"`
	EstimatedSavingUSD float64        `json:"estimated_saving_usd"`
	QualityValueUSD    float64        `json:"quality_value_usd"`
	NetBenefitUSD      float64        `json:"net_benefit_usd"`
	ByPhase            map[string]int `json:"by_phase,omitempty"`
	ByModel            map[string]int `json:"by_model,omitempty"`
	Reasons            map[string]int `json:"reasons,omitempty"`
}

// SummarizePhases aggregates phase_route trace events.
func SummarizePhases(events []TraceEvent) PhaseStats {
	stats := PhaseStats{ByPhase: map[string]int{}, ByModel: map[string]int{}, Reasons: map[string]int{}}
	for _, event := range events {
		if event.Kind != string(PhaseRoute) {
			continue
		}
		stats.Decisions++
		if event.Outcome == "switch" {
			stats.Switches++
		} else {
			stats.Kept++
		}
		if event.Name != "" {
			stats.ByPhase[event.Name]++
		}
		model := event.Meta["model_to"]
		if model == "" {
			model = event.Meta["to"]
		}
		if model != "" {
			stats.ByModel[model]++
		}
		reason := event.Reason
		if reason == "" {
			reason = event.Outcome
		}
		stats.Reasons[reason]++
		stats.CachePenaltyUSD += metaFloat(event.Meta, "cache_penalty_usd")
		stats.LatencyPenaltyUSD += metaFloat(event.Meta, "latency_penalty_usd")
		stats.EstimatedSavingUSD += metaFloat(event.Meta, "saving_usd")
		stats.QualityValueUSD += metaFloat(event.Meta, "quality_value_usd")
		stats.NetBenefitUSD += metaFloat(event.Meta, "net_benefit_usd")
	}
	return stats
}

// SwitchRate is the share of phase decisions that changed the model.
func (s PhaseStats) SwitchRate() float64 {
	if s.Decisions == 0 {
		return 0
	}
	return float64(s.Switches) / float64(s.Decisions)
}

func metaFloat(meta map[string]string, key string) float64 {
	value, err := strconv.ParseFloat(meta[key], 64)
	if err != nil {
		return 0
	}
	return value
}

// FormatPhases renders phase routing totals, or "" when none were recorded.
func FormatPhases(s PhaseStats) string {
	if s.Decisions == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nPhase model routing (bounded trace history):\n")
	fmt.Fprintf(&b, "  decisions=%d switches=%d kept=%d switch_rate=%.0f%% saving=$%.4f cache=$%.4f latency=$%.4f quality=$%.4f net=$%.4f\n",
		s.Decisions, s.Switches, s.Kept, s.SwitchRate()*100, s.EstimatedSavingUSD, s.CachePenaltyUSD, s.LatencyPenaltyUSD, s.QualityValueUSD, s.NetBenefitUSD)
	phases := sortedKeys(s.ByPhase)
	for _, phase := range phases {
		fmt.Fprintf(&b, "  phase %-15s decisions=%d\n", phase, s.ByPhase[phase])
	}
	models := sortedKeys(s.ByModel)
	for _, model := range models {
		fmt.Fprintf(&b, "  model %-30s decisions=%d\n", model, s.ByModel[model])
	}
	return b.String()
}

// TraceSummary aggregates turn lifecycle and gate activity from trace events.
type TraceSummary struct {
	TurnsStarted   int     `json:"turns_started"`
	TurnsFinished  int     `json:"turns_finished"`
	TurnsErrored   int     `json:"turns_errored"`
	TurnsCanceled  int     `json:"turns_canceled"`
	GateEvents     int     `json:"gate_events"`
	Retries        int     `json:"retries"`
	Compactions    int     `json:"compactions"`
	PhaseSwitches  int     `json:"phase_switches"`
	Tokens         int64   `json:"tokens"`
	CacheRead      int64   `json:"cache_read_tokens"`
	CacheWrite     int64   `json:"cache_write_tokens"`
	CostUSD        float64 `json:"cost_usd"`
	TurnDurationMS int64   `json:"turn_duration_ms"`
}

// SummarizeTrace aggregates the metadata retained in turn traces.
func SummarizeTrace(events []TraceEvent) TraceSummary {
	var s TraceSummary
	for _, event := range events {
		switch event.Kind {
		case "turn_start":
			s.TurnsStarted++
		case "turn_end":
			s.TurnsFinished++
			s.TurnDurationMS += event.DurationMS
			switch event.Outcome {
			case "error":
				s.TurnsErrored++
			case "canceled":
				s.TurnsCanceled++
			}
		case "retry":
			s.Retries++
		case "gate":
			s.GateEvents++
		case "continuity":
			if event.Name == string(Compaction) {
				s.Compactions++
			}
		case string(PhaseRoute):
			if event.Outcome == "switch" {
				s.PhaseSwitches++
			}
		}
		s.Tokens += event.Tokens()
		s.CacheRead += event.CacheReadTokens
		s.CacheWrite += event.CacheWriteTokens
		s.CostUSD += event.Cost
	}
	return s
}

// FormatTraceSummary renders trace totals, or "" when there are no events.
func FormatTraceSummary(s TraceSummary) string {
	if s.TurnsStarted == 0 && s.GateEvents == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nTurn traces (bounded history):\n")
	fmt.Fprintf(&b, "  turns started=%d finished=%d errored=%d canceled=%d duration_ms=%d\n",
		s.TurnsStarted, s.TurnsFinished, s.TurnsErrored, s.TurnsCanceled, s.TurnDurationMS)
	fmt.Fprintf(&b, "  gates=%d retries=%d compactions=%d phase_switches=%d tokens=%d cache_read=%d cache_write=%d cost=$%.4f\n",
		s.GateEvents, s.Retries, s.Compactions, s.PhaseSwitches, s.Tokens, s.CacheRead, s.CacheWrite, s.CostUSD)
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// LoadTraceEvents reads every retained trace event recorded at or after
// since across sessions under root, bounded to protect local stats from a
// huge history. Missing directories yield an empty slice.
func LoadTraceEvents(ctx context.Context, root string, since time.Time) ([]TraceEvent, error) {
	dir := filepath.Join(root, Dir, "traces")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(entries) > 4096 {
		return nil, fmt.Errorf("trace stats exceed 4096 retained files; archive old sessions")
	}
	out := []TraceEvent{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.IsDir() || (!strings.HasSuffix(entry.Name(), ".jsonl") && !strings.HasSuffix(entry.Name(), ".jsonl.1")) {
			continue
		}
		file, err := os.Open(filepath.Join(dir, entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), 64<<10)
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				_ = file.Close()
				return nil, err
			}
			var event TraceEvent
			if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
				_ = file.Close()
				return nil, fmt.Errorf("invalid retained trace: %w", err)
			}
			if event.Time >= since.UnixMilli() {
				out = append(out, event)
			}
			if len(out) > 200000 {
				_ = file.Close()
				return nil, fmt.Errorf("trace stats exceed 200000 events; narrow --days")
			}
		}
		err = errors.Join(scanner.Err(), file.Close())
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
