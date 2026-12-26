package secops

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
)

const (
	benchmarkMinRounds = 10
	benchmarkMaxRounds = 100000
	benchmarkMinArms   = 2
	benchmarkMaxArms   = 100
)

// PlaybookBenchmarkArm is one simulated playbook with a known probability of
// confirming a finding when selected.
type PlaybookBenchmarkArm struct {
	PlaybookID     string  `json:"playbook_id"`
	HitProbability float64 `json:"hit_probability"`
}

// PlaybookBenchmarkConfig configures the deterministic UCB selection
// benchmark. The same config always produces the same result.
type PlaybookBenchmarkConfig struct {
	Arms   []PlaybookBenchmarkArm `json:"arms"`
	Rounds int                    `json:"rounds"`
	Seed   int64                  `json:"seed"`
}

// PlaybookBenchmarkArmResult summarizes one arm's simulated performance.
type PlaybookBenchmarkArmResult struct {
	PlaybookID     string  `json:"playbook_id"`
	HitProbability float64 `json:"hit_probability"`
	Pulls          int     `json:"pulls"`
	Hits           int     `json:"hits"`
	EmpiricalRate  float64 `json:"empirical_rate"`
}

// PlaybookBenchmarkResult compares UCB1 selection against a uniform random
// baseline and the oracle (always picking the best arm).
type PlaybookBenchmarkResult struct {
	Rounds         int                          `json:"rounds"`
	Seed           int64                        `json:"seed"`
	UCBTotalReward int                          `json:"ucb_total_reward"`
	RandomReward   int                          `json:"random_total_reward"`
	OracleReward   int                          `json:"oracle_total_reward"`
	Regret         float64                      `json:"regret"`
	RandomRegret   float64                      `json:"random_regret"`
	Improvement    float64                      `json:"improvement_over_random"`
	Arms           []PlaybookBenchmarkArmResult `json:"arms"`
}

// DefaultPlaybookBenchmarkConfig returns a fixed skewed-arm scenario used by
// the CLI benchmark action.
func DefaultPlaybookBenchmarkConfig() PlaybookBenchmarkConfig {
	return PlaybookBenchmarkConfig{
		Arms: []PlaybookBenchmarkArm{
			{PlaybookID: "pb-strong-a", HitProbability: 0.85},
			{PlaybookID: "pb-strong-b", HitProbability: 0.65},
			{PlaybookID: "pb-medium-a", HitProbability: 0.35},
			{PlaybookID: "pb-medium-b", HitProbability: 0.20},
			{PlaybookID: "pb-weak-a", HitProbability: 0.10},
			{PlaybookID: "pb-weak-b", HitProbability: 0.05},
			{PlaybookID: "pb-weak-c", HitProbability: 0.02},
			{PlaybookID: "pb-weak-d", HitProbability: 0.01},
		},
		Rounds: 500,
		Seed:   1,
	}
}

// Validate checks the benchmark configuration bounds.
func (c PlaybookBenchmarkConfig) Validate() error {
	if len(c.Arms) < benchmarkMinArms || len(c.Arms) > benchmarkMaxArms {
		return fmt.Errorf("benchmark needs between %d and %d arms", benchmarkMinArms, benchmarkMaxArms)
	}
	if c.Rounds < benchmarkMinRounds || c.Rounds > benchmarkMaxRounds {
		return fmt.Errorf("benchmark rounds must be between %d and %d", benchmarkMinRounds, benchmarkMaxRounds)
	}
	seen := map[string]bool{}
	for _, arm := range c.Arms {
		id := strings.TrimSpace(arm.PlaybookID)
		if id == "" {
			return fmt.Errorf("benchmark arm id is required")
		}
		if seen[id] {
			return fmt.Errorf("duplicate benchmark arm id %q", id)
		}
		seen[id] = true
		if math.IsNaN(arm.HitProbability) || arm.HitProbability < 0 || arm.HitProbability > 1 {
			return fmt.Errorf("arm %q hit_probability must be between 0 and 1", id)
		}
	}
	return nil
}

// RunPlaybookBenchmark simulates UCB1 selection over arms with known hit
// probabilities and compares cumulative reward and regret with a uniform
// random baseline and the oracle. It uses the same exploration constant as
// SelectPlaybooks so the benchmark reflects the real selection policy.
func RunPlaybookBenchmark(cfg PlaybookBenchmarkConfig) (PlaybookBenchmarkResult, error) {
	if err := cfg.Validate(); err != nil {
		return PlaybookBenchmarkResult{}, err
	}
	arms := append([]PlaybookBenchmarkArm(nil), cfg.Arms...)
	for i := range arms {
		arms[i].PlaybookID = strings.TrimSpace(arms[i].PlaybookID)
	}
	ucbRand := rand.New(rand.NewSource(cfg.Seed))
	randomRand := rand.New(rand.NewSource(cfg.Seed + 7919))
	trials := make([]int, len(arms))
	reward := make([]float64, len(arms))
	pulls := make([]int, len(arms))
	hits := make([]int, len(arms))

	bestP := 0.0
	for _, arm := range arms {
		if arm.HitProbability > bestP {
			bestP = arm.HitProbability
		}
	}
	ucbTotal, randomTotal := 0, 0
	for round := 0; round < cfg.Rounds; round++ {
		// UCB1: try unseen arms first, then maximize mean + exploration.
		total := round
		choice := 0
		bestScore := math.Inf(-1)
		for i, arm := range arms {
			if trials[i] == 0 {
				choice = i
				break
			}
			mean := reward[i] / float64(trials[i])
			exploration := playbookUCBExploration * math.Sqrt(math.Log(float64(total)+1)/float64(trials[i]))
			score := mean + exploration
			if score > bestScore {
				bestScore = score
				choice = i
			}
			_ = arm
		}
		trials[choice]++
		pulls[choice]++
		if ucbRand.Float64() < arms[choice].HitProbability {
			reward[choice]++
			hits[choice]++
			ucbTotal++
		}

		randomChoice := randomRand.Intn(len(arms))
		if randomRand.Float64() < arms[randomChoice].HitProbability {
			randomTotal++
		}
	}
	oracleReward := int(math.Round(float64(cfg.Rounds) * bestP))
	regret := float64(oracleReward - ucbTotal)
	randomRegret := float64(oracleReward - randomTotal)
	improvement := 0.0
	if randomTotal > 0 {
		improvement = roundTo3(float64(ucbTotal-randomTotal) / float64(randomTotal))
	} else if ucbTotal > 0 {
		improvement = roundTo3(float64(ucbTotal))
	}
	armResults := make([]PlaybookBenchmarkArmResult, 0, len(arms))
	for i, arm := range arms {
		rate := 0.0
		if pulls[i] > 0 {
			rate = roundTo3(float64(hits[i]) / float64(pulls[i]))
		}
		armResults = append(armResults, PlaybookBenchmarkArmResult{
			PlaybookID: arm.PlaybookID, HitProbability: arm.HitProbability,
			Pulls: pulls[i], Hits: hits[i], EmpiricalRate: rate,
		})
	}
	sort.SliceStable(armResults, func(i, j int) bool {
		if armResults[i].Pulls != armResults[j].Pulls {
			return armResults[i].Pulls > armResults[j].Pulls
		}
		return armResults[i].PlaybookID < armResults[j].PlaybookID
	})
	return PlaybookBenchmarkResult{
		Rounds: cfg.Rounds, Seed: cfg.Seed,
		UCBTotalReward: ucbTotal, RandomReward: randomTotal, OracleReward: oracleReward,
		Regret: roundTo3(regret), RandomRegret: roundTo3(randomRegret),
		Improvement: improvement, Arms: armResults,
	}, nil
}

func roundTo3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

// RenderPlaybookBenchmark formats a benchmark result for terminals.
func RenderPlaybookBenchmark(result PlaybookBenchmarkResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Playbook selection benchmark (UCB1 vs uniform random, %d rounds, seed %d)\n", result.Rounds, result.Seed)
	fmt.Fprintf(&b, "- UCB1 reward: %d | random reward: %d | oracle reward: %d\n", result.UCBTotalReward, result.RandomReward, result.OracleReward)
	fmt.Fprintf(&b, "- UCB1 regret: %.2f | random regret: %.2f | improvement over random: %.1f%%\n", result.Regret, result.RandomRegret, result.Improvement*100)
	b.WriteString("- arms (by pulls):\n")
	for _, arm := range result.Arms {
		fmt.Fprintf(&b, "  - %s | p=%.2f | pulls=%d hits=%d empirical=%.2f\n",
			arm.PlaybookID, arm.HitProbability, arm.Pulls, arm.Hits, arm.EmpiricalRate)
	}
	return b.String()
}
