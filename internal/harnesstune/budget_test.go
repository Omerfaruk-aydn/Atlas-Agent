package harnesstune

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMeterStopsAtEachLimit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		budget Budget
		tokens int64
		cost   float64
		want   string
	}{
		{"tokens", Budget{MaxTokens: 1000}, 1000, 0, "token budget"},
		{"cost", Budget{MaxCostUSD: 1}, 10, 1.5, "cost budget"},
		{"within", Budget{MaxTokens: 1000, MaxCostUSD: 5}, 10, 0.1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m := NewMeter(tt.budget, cancel)
			got := m.Add(tt.tokens, tt.cost)
			if tt.want == "" {
				require.Empty(t, got)
				require.NoError(t, ctx.Err())
				return
			}
			require.Contains(t, got, tt.want)
			require.Error(t, ctx.Err(), "the run is cancelled the moment a limit is crossed")
			require.Equal(t, got, m.Exceeded())
		})
	}
}

func TestMeterTimeLimit(t *testing.T) {
	t.Parallel()
	clock := time.Unix(0, 0)
	m := NewMeter(Budget{MaxDuration: time.Hour}, nil)
	m.now = func() time.Time { return clock }
	m.started = clock
	require.Empty(t, m.Check())
	clock = clock.Add(61 * time.Minute)
	require.Contains(t, m.Check(), "time budget")
}

func TestMeterAffordableProjectsFromObservedRuns(t *testing.T) {
	t.Parallel()
	m := NewMeter(Budget{MaxTokens: 10_000, MaxCostUSD: 10}, nil)
	ok, _ := m.Affordable(100)
	require.True(t, ok, "nothing observed yet: allowed, the running check still applies")
	m.Add(100, 0.1)
	m.Add(100, 0.1)
	ok, _ = m.Affordable(20) // 200 + 20*100 = 2200 tokens, $2.2.
	require.True(t, ok)
	ok, why := m.Affordable(200) // 200 + 20000 tokens.
	require.False(t, ok)
	require.Contains(t, why, "token budget")
	m2 := NewMeter(Budget{MaxCostUSD: 1}, nil)
	m2.Add(1, 0.4)
	ok, why = m2.Affordable(10)
	require.False(t, ok)
	require.Contains(t, why, "budget")
}

func TestMeterRunnerCountsAgentRunsOnly(t *testing.T) {
	t.Parallel()
	inner := func(_ context.Context, _, _ string, args []string) ([]byte, error) {
		if isAgentRun(args) {
			return []byte(`{"prompt_tokens":600,"completion_tokens":400,"cost":0.25}`), nil
		}
		return []byte(`{"prompt_tokens":99999,"cost":99}`), errors.New("check output that merely looks like JSON")
	}
	ctx, cancel := context.WithCancel(t.Context())
	m := NewMeter(Budget{MaxTokens: 1500}, cancel)
	run := m.Runner(inner)
	_, err := run(ctx, "d", "atlas", []string{"--cwd", "d", "run", "--model", "x", "task"})
	require.NoError(t, err)
	_, _ = run(ctx, "d", "bash", []string{"-c", "make test"})
	require.Equal(t, Spent{Tokens: 1000, CostUSD: 0.25, Runs: 1}, func() Spent { s := m.Spent(); s.Duration = 0; return s }())
	require.NoError(t, ctx.Err())
	_, _ = run(ctx, "d", "atlas", []string{"run", "--model", "x"})
	require.Error(t, ctx.Err(), "the second agent run crosses the token budget")
}
