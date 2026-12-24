package agent

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
)

// saveCompletionFailureCase stores one failure corpus case for a turn whose
// aggregated completion decision withheld completion without another
// continuation (unresolved work, missing/unverified requirement evidence,
// spec drift or an unavailable review). The failure corpus is the input to
// the eval -> bench -> improvement loop, so completion-level failures join
// evaluator and contract failures there. The caller holds no ledger lock.
func (a *sessionAgent) saveCompletionFailureCase(ctx context.Context, sessionID string, decision unifiedDecision) {
	if a.evaluatorLedgers == nil || a.workingDir == "" || a.isSubAgent {
		return
	}
	ledger, ok := a.evaluatorLedgers.Get(sessionID)
	if !ok {
		return
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.corpusSaved {
		return
	}
	findings := append(append([]string(nil), decision.Reasons...), decision.Missing...)
	if len(findings) == 0 {
		findings = []string{"completion verdict " + string(decision.Verdict)}
	}
	a.saveFailureCase(ctx, sessionID, ledger, "completion_"+string(decision.Verdict), strings.Join(uniqueRequirementStrings(findings), "\n"))
}

// recordOfferedMethodOutcomes feeds the final completion outcome back into
// the learned-method catalog for every method offered to this task. Success
// is validated by the store against verified requirements and the current
// aggregate completion decision; a final withheld turn records a failure.
// This closes the loop trace -> corpus/bench -> learned methods without any
// extra model claim.
func (a *sessionAgent) recordOfferedMethodOutcomes(ctx context.Context, sessionID string, decision unifiedDecision, input unifiedInput) {
	if a.engineering == nil || a.workingDir == "" || a.isSubAgent {
		return
	}
	success := decision.Complete()
	var fingerprint []string
	if success {
		if input.Checkpoint == nil || input.Checkpoint.TasksFingerprint == "" {
			return
		}
		fingerprint = []string{input.Checkpoint.TasksFingerprint}
	}
	methods, err := a.engineering.RecordOfferedMethodOutcomes(context.WithoutCancel(ctx), a.workingDir, sessionID, success, fingerprint...)
	if err != nil {
		slog.Debug("Could not record learned-method outcomes from completion", "session_id", sessionID, "success", success, "error", err)
		return
	}
	if len(methods) == 0 {
		return
	}
	ids := make([]string, 0, len(methods))
	for _, method := range methods {
		ids = append(ids, method.ID)
	}
	kind := harnessmetrics.Kind("rule_reuse_failed")
	if success {
		kind = harnessmetrics.Kind("rule_reuse_succeeded")
	}
	a.recordHarness(kind, sessionID, map[string]string{
		"source": "learned_method_auto", "count": strconv.Itoa(len(methods)), "method_ids": strings.Join(ids, ","),
	})
}
