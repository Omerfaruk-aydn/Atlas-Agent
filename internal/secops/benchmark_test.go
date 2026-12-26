package secops

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlaybookSelectionBenchmarkBeatsRandomAndConverges(t *testing.T) {
	t.Parallel()
	cfg := PlaybookBenchmarkConfig{
		Arms: []PlaybookBenchmarkArm{
			{PlaybookID: "pb-best", HitProbability: 0.9},
			{PlaybookID: "pb-mid", HitProbability: 0.4},
			{PlaybookID: "pb-poor", HitProbability: 0.1},
			{PlaybookID: "pb-noise", HitProbability: 0.02},
		},
		Rounds: 600,
		Seed:   42,
	}
	result, err := RunPlaybookBenchmark(cfg)
	require.NoError(t, err)
	require.Equal(t, 600, result.Rounds)
	require.Equal(t, 540, result.OracleReward)
	require.Greater(t, result.UCBTotalReward, result.RandomReward, "UCB should beat uniform random on a skewed scenario: %+v", result)
	require.Less(t, result.Regret, result.RandomRegret)
	require.NotEmpty(t, result.Arms)
	top := result.Arms[0]
	require.Equal(t, "pb-best", top.PlaybookID, "the best arm should receive the most pulls")
	require.Greater(t, top.Pulls, result.Rounds/4)
	require.Greater(t, top.EmpiricalRate, 0.7)

	// Deterministic for the same config.
	again, err := RunPlaybookBenchmark(cfg)
	require.NoError(t, err)
	require.Equal(t, result, again)

	rendered := RenderPlaybookBenchmark(result)
	require.Contains(t, rendered, "Playbook selection benchmark")
	require.Contains(t, rendered, "pb-best")

	// Config validation.
	_, err = RunPlaybookBenchmark(PlaybookBenchmarkConfig{Arms: cfg.Arms[:1], Rounds: 100})
	require.ErrorContains(t, err, "arms")
	_, err = RunPlaybookBenchmark(PlaybookBenchmarkConfig{Arms: cfg.Arms, Rounds: 2})
	require.ErrorContains(t, err, "rounds")
	_, err = RunPlaybookBenchmark(PlaybookBenchmarkConfig{Arms: []PlaybookBenchmarkArm{
		{PlaybookID: "a", HitProbability: 0.5}, {PlaybookID: "a", HitProbability: 0.2},
	}, Rounds: 100})
	require.ErrorContains(t, err, "duplicate")
	_, err = RunPlaybookBenchmark(PlaybookBenchmarkConfig{Arms: []PlaybookBenchmarkArm{
		{PlaybookID: "a", HitProbability: 1.5}, {PlaybookID: "b", HitProbability: 0.2},
	}, Rounds: 100})
	require.ErrorContains(t, err, "hit_probability")
}

func TestDefaultPlaybookBenchmarkIsValidAndImproves(t *testing.T) {
	t.Parallel()
	cfg := DefaultPlaybookBenchmarkConfig()
	result, err := RunPlaybookBenchmark(cfg)
	require.NoError(t, err)
	require.Greater(t, result.UCBTotalReward, result.RandomReward, strings.TrimSpace(result.Arms[0].PlaybookID))
	require.Equal(t, "pb-strong-a", result.Arms[0].PlaybookID)
}
