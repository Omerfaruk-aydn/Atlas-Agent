package agent

import "fmt"

// countsAsGateContinuation reports whether a Continue opens a new automatic
// completion-gate round. Stop-hook and truncation resumes have their own
// bounds and do not spend the gate budget.
func countsAsGateContinuation(evaluation evaluatorDecision) bool {
	if evaluation.Continue == "" || evaluation.stopHook || evaluation.truncated {
		return false
	}
	switch evaluation.ContinueKind {
	case "truncation", "stop_hook":
		return false
	}
	return true
}

// enforceGateContinuationBudget turns a gate send-back into reported
// findings once the request has spent its total automatic continuation
// budget. Individual stages keep their own round limits; this cap stops one
// request from chaining several of them into an endless loop.
func (a *sessionAgent) enforceGateContinuationBudget(call SessionAgentCall, evaluation evaluatorDecision) evaluatorDecision {
	if !countsAsGateContinuation(evaluation) {
		return evaluation
	}
	limit := a.harnessOptions().GateContinuationLimit()
	if limit < 0 || call.gateContinuationRounds < limit {
		return evaluation
	}
	remaining := evaluation.Unresolved
	if remaining != "" {
		remaining += "\n\n"
	}
	remaining += evaluation.Continue
	evaluation.Unresolved = fmt.Sprintf("Automatic gate continuation limit reached (%d); remaining findings:\n%s", limit, remaining)
	evaluation.Continue = ""
	evaluation.ContinueKind = ""
	evaluation.ContinueReason = ""
	return evaluation
}
