package harnesstune

import (
	"fmt"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/evaluation"
)

// Outcome is the adoption decision for one evaluated variant.
type Outcome string

// The possible outcomes. Only OutcomeAdopt and OutcomeAdoptCheaper make a
// variant eligible for the profile, and even then only after confirmation.
const (
	// OutcomeAdopt: significantly better with no loss in success rate.
	OutcomeAdopt Outcome = "adopt"
	// OutcomeAdoptCheaper: success statistically tied, clearly cheaper, not
	// worse in any measured way beyond the margin.
	OutcomeAdoptCheaper Outcome = "adopt_cheaper"
	// OutcomeRejectLoss: significantly worse.
	OutcomeRejectLoss Outcome = "reject_loss"
	// OutcomeRejectRegression: a lower success rate, whatever else improved.
	OutcomeRejectRegression Outcome = "reject_regression"
	// OutcomeRejectNoGain: no evidence of a win and no worthwhile saving.
	OutcomeRejectNoGain Outcome = "reject_no_gain"
	// OutcomeInsufficient: too little data to decide either way.
	OutcomeInsufficient Outcome = "insufficient"
)

// Eligible reports whether the outcome allows adoption.
func (o Outcome) Eligible() bool { return o == OutcomeAdopt || o == OutcomeAdoptCheaper }

// Policy holds the thresholds of the decision. Significance itself is not
// configurable here: it is the sign test plus bootstrap interval of
// evaluation.CompareVariants.
type Policy struct {
	// MinPairedTasks is the fewest tasks with valid runs under both variants.
	MinPairedTasks int
	// MinRepeats is the fewest valid runs per paired task.
	MinRepeats int
	// MinSavingsPct is the saving a tie needs to be adopted.
	MinSavingsPct float64
	// MaxLatencyIncreasePct bounds how much slower a cheaper tie may be.
	MaxLatencyIncreasePct float64
	// NoninferiorityMargin is the score points the lower bound of the paired
	// score interval may sit below zero for a cheaper tie.
	NoninferiorityMargin float64
}

// DefaultPolicy returns the thresholds used unless configuration changes
// them.
func DefaultPolicy() Policy {
	return Policy{MinPairedTasks: 6, MinRepeats: 3, MinSavingsPct: 10, MaxLatencyIncreasePct: 50, NoninferiorityMargin: 10}
}

// Evidence is what one A/B evaluation produced.
type Evidence struct {
	Comparison evaluation.ABComparison `json:"comparison"`
	// Mean wall time of one run per variant, in milliseconds.
	BaselineLatencyMS  float64 `json:"baseline_latency_ms"`
	CandidateLatencyMS float64 `json:"candidate_latency_ms"`
}

// LatencyDeltaPct is the candidate's change in mean run time, in percent.
func (e Evidence) LatencyDeltaPct() float64 {
	if e.BaselineLatencyMS <= 0 {
		return 0
	}
	return (e.CandidateLatencyMS - e.BaselineLatencyMS) / e.BaselineLatencyMS * 100
}

// SavingsPct is how much cheaper a candidate run is, in percent, from money
// when the baseline reports a cost and from tokens otherwise (subscription
// logins report no cost).
func (e Evidence) SavingsPct() float64 {
	c := e.Comparison
	if c.Baseline.MeanCost > 0 {
		return -c.CostDelta
	}
	return -c.TokensDelta
}

// Decision is the outcome with its stated reason.
type Decision struct {
	Outcome Outcome `json:"outcome"`
	Reason  string  `json:"reason"`
}

// Decide applies the adoption rules. A variant wins only when the existing
// paired comparison calls it improved and its success rate is not lower; a
// statistical tie is adopted only for a clear, safe saving. Anything with too
// little data is insufficient, never adopted.
func Decide(e Evidence, p Policy) Decision {
	c := e.Comparison
	paired := c.PairedTasks
	switch {
	case c.Verdict == evaluation.VerdictNoData || paired == 0 || c.Baseline.Valid == 0 || c.Candidate.Valid == 0:
		return Decision{OutcomeInsufficient, "no task has valid runs under both variants"}
	case paired < p.MinPairedTasks:
		return Decision{OutcomeInsufficient, fmt.Sprintf("only %d paired tasks; at least %d are required", paired, p.MinPairedTasks)}
	case min(c.Baseline.Valid, c.Candidate.Valid) < paired*p.MinRepeats:
		return Decision{OutcomeInsufficient, fmt.Sprintf("fewer than %d valid runs per task", p.MinRepeats)}
	}
	if c.Verdict == evaluation.VerdictRegressed {
		return Decision{OutcomeRejectLoss, fmt.Sprintf("significantly worse: %d tasks worse against %d better (sign test p=%.3f)", c.Losses, c.Wins, c.SignTestP)}
	}
	if c.Candidate.PassRate < c.Baseline.PassRate {
		return Decision{OutcomeRejectRegression, fmt.Sprintf("success rate fell from %.0f%% to %.0f%%", c.Baseline.PassRate*100, c.Candidate.PassRate*100)}
	}
	if c.Verdict == evaluation.VerdictImproved {
		reason := fmt.Sprintf("significantly better: %d tasks better against %d worse (sign test p=%.3f, score %+.1f)", c.Wins, c.Losses, c.SignTestP, c.ScoreDelta)
		if lat := e.LatencyDeltaPct(); lat > p.MaxLatencyIncreasePct {
			reason += fmt.Sprintf("; note: %.0f%% slower per run", lat)
		}
		return Decision{OutcomeAdopt, reason}
	}
	saving := e.SavingsPct()
	switch {
	case saving < p.MinSavingsPct:
		return Decision{OutcomeRejectNoGain, fmt.Sprintf("no significant difference and savings of %.0f%% are below the required %.0f%%", saving, p.MinSavingsPct)}
	case c.Losses > c.Wins:
		return Decision{OutcomeRejectNoGain, fmt.Sprintf("cheaper by %.0f%% but worse on %d tasks against %d better", saving, c.Losses, c.Wins)}
	case c.DeltaLow < -p.NoninferiorityMargin:
		return Decision{OutcomeRejectNoGain, fmt.Sprintf("cheaper by %.0f%% but the score could be up to %.1f points lower", saving, -c.DeltaLow)}
	case e.LatencyDeltaPct() > p.MaxLatencyIncreasePct:
		return Decision{OutcomeRejectNoGain, fmt.Sprintf("cheaper by %.0f%% but %.0f%% slower per run", saving, e.LatencyDeltaPct())}
	}
	return Decision{OutcomeAdoptCheaper, fmt.Sprintf("success tied (%d better, %d worse, %d tied) and %.0f%% cheaper per run", c.Wins, c.Losses, c.Ties, saving)}
}

// MeanLatencyMS returns the mean run time of the valid records of a variant.
func MeanLatencyMS(records []evaluation.BenchRecord, variant string) float64 {
	var sum float64
	n := 0
	for _, r := range records {
		if r.Variant != variant || r.ErrorKind == evaluation.ErrorProvider || r.ErrorKind == "unreached" {
			continue
		}
		sum += float64(r.DurationMS)
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}
