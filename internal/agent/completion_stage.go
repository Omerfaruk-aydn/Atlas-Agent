package agent

import (
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
)

// completionStage is one ordered step of the unified completion pipeline.
// A stage can be skipped with a reason; StopOnSkip ends the pipeline without
// running, which is how a turn that changed nothing exits. Run returns the
// evaluator decision and whether the pipeline must stop.
type completionStage struct {
	Name       string
	Skip       func() string
	StopOnSkip bool
	Run        func() (evaluatorDecision, bool)
}

// runCompletionStages executes stages in order, records a uniform report for
// every stage (name, outcome, reason, duration) and stops at the first stop
// signal. It is pure orchestration so the order, short-circuiting and reporting
// can be tested without a model or a ledger.
func runCompletionStages(stages []completionStage) (evaluatorDecision, []engineering.CompletionStage, bool) {
	reports := make([]engineering.CompletionStage, 0, len(stages))
	for _, stage := range stages {
		if stage.Skip != nil {
			if reason := stage.Skip(); reason != "" {
				reports = append(reports, engineering.CompletionStage{Name: stage.Name, Outcome: "skipped", Reason: reason})
				if stage.StopOnSkip {
					return evaluatorDecision{}, reports, true
				}
				continue
			}
		}
		if stage.Run == nil {
			reports = append(reports, engineering.CompletionStage{Name: stage.Name, Outcome: "skipped", Reason: "no_stage_handler"})
			continue
		}
		started := time.Now()
		decision, stop := stage.Run()
		outcome, reason := completionStageOutcome(decision, stop)
		reports = append(reports, engineering.CompletionStage{
			Name: stage.Name, Outcome: outcome, Reason: reason, DurationMS: time.Since(started).Milliseconds(),
		})
		if stop {
			return decision, reports, true
		}
	}
	return evaluatorDecision{}, reports, false
}

// completionStageOutcome maps a stage decision onto the uniform outcome
// vocabulary used by completion reports and metrics.
func completionStageOutcome(decision evaluatorDecision, stop bool) (string, string) {
	if !stop {
		return "pass", ""
	}
	switch {
	case decision.Continue != "":
		return "send_back", "required_work_remaining"
	case decision.Unresolved != "":
		return "unresolved", "repair_budget_exhausted"
	case decision.Unverified != "":
		return "unverified", string(decision.Review)
	case decision.Review == reviewWaived:
		return "skipped", "review_waived"
	case decision.Review == reviewPassed:
		return "pass", "review_passed"
	case decision.Review == reviewFailed:
		return "send_back", "review_failed"
	default:
		return "failed", ""
	}
}
