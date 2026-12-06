package harnesstune

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/evaluation"
)

// Budget is the hard spending cap of one tuning run. A zero field means that
// dimension is unlimited, but the configuration always supplies defaults.
type Budget struct {
	MaxTokens   int64         `json:"max_tokens"`
	MaxCostUSD  float64       `json:"max_cost_usd"`
	MaxDuration time.Duration `json:"max_duration_ns"`
}

// Spent is what a run has used so far.
type Spent struct {
	Tokens   int64         `json:"tokens"`
	CostUSD  float64       `json:"cost_usd"`
	Duration time.Duration `json:"duration_ns"`
	Runs     int           `json:"runs"`
}

// Meter counts spending against a Budget and stops the run the moment a limit
// is crossed. It is safe for concurrent use.
type Meter struct {
	mu       sync.Mutex
	budget   Budget
	spent    Spent
	started  time.Time
	now      func() time.Time
	cancel   context.CancelFunc
	exceeded string
}

// NewMeter starts a meter. cancel, when set, is called as soon as a limit is
// exceeded so an in-flight evaluation stops spending.
func NewMeter(b Budget, cancel context.CancelFunc) *Meter {
	return &Meter{budget: b, started: time.Now(), now: time.Now, cancel: cancel}
}

// Add records spending and returns the exceeded limit, or "".
func (m *Meter) Add(tokens int64, cost float64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.spent.Tokens += tokens
	m.spent.CostUSD += cost
	m.spent.Runs++
	return m.checkLocked()
}

// Check returns the exceeded limit, or "".
func (m *Meter) Check() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checkLocked()
}

func (m *Meter) checkLocked() string {
	if m.exceeded != "" {
		return m.exceeded
	}
	m.spent.Duration = m.now().Sub(m.started)
	switch {
	case m.budget.MaxTokens > 0 && m.spent.Tokens >= m.budget.MaxTokens:
		m.exceeded = fmt.Sprintf("token budget of %d reached", m.budget.MaxTokens)
	case m.budget.MaxCostUSD > 0 && m.spent.CostUSD >= m.budget.MaxCostUSD:
		m.exceeded = fmt.Sprintf("cost budget of $%.2f reached", m.budget.MaxCostUSD)
	case m.budget.MaxDuration > 0 && m.spent.Duration >= m.budget.MaxDuration:
		m.exceeded = fmt.Sprintf("time budget of %s reached", m.budget.MaxDuration.Round(time.Second))
	}
	if m.exceeded != "" && m.cancel != nil {
		m.cancel()
	}
	return m.exceeded
}

// Spent returns the totals so far.
func (m *Meter) Spent() Spent {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.spent.Duration = m.now().Sub(m.started)
	return m.spent
}

// Exceeded returns the limit that stopped the run, or "".
func (m *Meter) Exceeded() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.exceeded
}

// Affordable reports whether another evaluation of the given number of runs
// fits, projecting from the mean cost of the runs seen so far. With no runs
// seen it cannot project and allows the evaluation; the running check still
// stops it mid-way if it overspends.
func (m *Meter) Affordable(runs int) (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if reason := m.checkLocked(); reason != "" {
		return false, reason
	}
	if m.spent.Runs == 0 {
		return true, ""
	}
	n := float64(m.spent.Runs)
	if m.budget.MaxTokens > 0 {
		if proj := float64(m.spent.Tokens) / n * float64(runs); float64(m.spent.Tokens)+proj > float64(m.budget.MaxTokens) {
			return false, fmt.Sprintf("the next evaluation would need about %.0f tokens, over the remaining token budget", proj)
		}
	}
	if m.budget.MaxCostUSD > 0 {
		if proj := m.spent.CostUSD / n * float64(runs); m.spent.CostUSD+proj > m.budget.MaxCostUSD {
			return false, fmt.Sprintf("the next evaluation would cost about $%.2f, over the remaining budget", proj)
		}
	}
	if m.budget.MaxDuration > 0 && m.spent.Runs > 0 {
		perRun := m.now().Sub(m.started) / time.Duration(m.spent.Runs)
		if m.now().Sub(m.started)+perRun*time.Duration(runs) > m.budget.MaxDuration {
			return false, "the next evaluation would run past the time budget"
		}
	}
	return true, ""
}

// Runner wraps an evaluation command runner so every agent run is counted as
// it finishes. Output of the agent's --json summary carries tokens and cost;
// other commands (the task checks) are passed through uncounted.
func (m *Meter) Runner(inner evaluation.CommandRunner) evaluation.CommandRunner {
	if inner == nil {
		inner = evaluation.RunCommand
	}
	return func(ctx context.Context, dir, program string, args []string) ([]byte, error) {
		out, err := inner(ctx, dir, program, args)
		var summary struct {
			PromptTokens     int64   `json:"prompt_tokens"`
			CompletionTokens int64   `json:"completion_tokens"`
			Cost             float64 `json:"cost"`
		}
		if len(args) > 0 && isAgentRun(args) && json.Unmarshal(out, &summary) == nil {
			m.Add(summary.PromptTokens+summary.CompletionTokens, summary.Cost)
		}
		return out, err
	}
}

// isAgentRun tells the bench's agent invocation ("... run --model ...") from
// a check command.
func isAgentRun(args []string) bool {
	for i, a := range args {
		if a == "run" && i+1 < len(args) && args[i+1] == "--model" {
			return true
		}
	}
	return false
}
