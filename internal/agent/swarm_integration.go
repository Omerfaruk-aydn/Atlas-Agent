package agent

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

// maxSwarmIntegrationSendBacks is how many times a swarm coordinator is sent
// back to verify the integrated result for the same last-author finish time
// before the turn ends with an unresolved gap.
const maxSwarmIntegrationSendBacks = 2

// integrationGateState tracks per-session send-backs and ledger baselines for
// the latest completed author worker.
type integrationGateState struct {
	authorKey       string
	sendBacks       int
	baselineMaxSeq  int
	baselinePassing int
	verified        bool
	verifiedEdit    int
}

var (
	swarmIntegrationMu     sync.Mutex
	swarmIntegrationStates = map[string]*integrationGateState{}
)

// swarmIntegrationGate sends the coordinator back when the integrated result
// was never checked after the last worker finished. The caller holds l.mu.
func (a *sessionAgent) swarmIntegrationGate(_ context.Context, sessionID string, l *evaluatorLedger) (evaluatorDecision, bool) {
	if a == nil || sessionID == "" || !a.isSwarmSession(sessionID) {
		return evaluatorDecision{}, false
	}
	if !a.harnessOptions().GateEnabled("swarm_integration") {
		return evaluatorDecision{}, false
	}
	if a.swarmStatus == nil {
		return evaluatorDecision{}, false
	}

	status := a.swarmStatus(sessionID)
	latestAuthor, latestTime, ok := latestDoneAuthor(status.Workers)
	if !ok {
		return evaluatorDecision{}, false
	}

	authorKey := latestTime.UTC().Format(time.RFC3339Nano)
	maxPassSeq, passCount := ledgerPassingCheckStats(l)

	swarmIntegrationMu.Lock()
	state, exists := swarmIntegrationStates[sessionID]
	if !exists || state.authorKey != authorKey {
		state = &integrationGateState{
			authorKey:       authorKey,
			baselineMaxSeq:  maxPassSeq,
			baselinePassing: passCount,
		}
		swarmIntegrationStates[sessionID] = state
	}

	if hasVerifierAfter(status.Workers, latestTime) {
		state.verified = true
		swarmIntegrationMu.Unlock()
		a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
			Kind:    "gate",
			Name:    "swarm_integration",
			Outcome: "passed",
			Reason:  "verifier_done",
		})
		return evaluatorDecision{}, false
	}

	if hasNewLedgerCheck(l, state, maxPassSeq, passCount) {
		state.verified = true
		if l != nil {
			state.verifiedEdit = l.lastEdit
		}
		swarmIntegrationMu.Unlock()
		a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
			Kind:    "gate",
			Name:    "swarm_integration",
			Outcome: "passed",
			Reason:  "ledger_check_passed",
		})
		return evaluatorDecision{}, false
	}

	if state.sendBacks >= maxSwarmIntegrationSendBacks {
		swarmIntegrationMu.Unlock()
		a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
			Kind:    "gate",
			Name:    "swarm_integration",
			Outcome: "unresolved",
			Reason:  "integration_not_checked",
		})
		return evaluatorDecision{
			Unresolved: "The integrated result was not checked after the last worker finished.",
		}, true
	}

	state.sendBacks++
	swarmIntegrationMu.Unlock()

	authorName := latestAuthor.Label
	if authorName == "" {
		authorName = latestAuthor.ID
	}
	a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
		Kind:    "gate",
		Name:    "swarm_integration",
		Outcome: "send_back",
		Reason:  "integration_not_checked",
	})
	return evaluatorDecision{
		Continue: fmt.Sprintf(
			"The author workers finished (latest: %s), but the integrated result has not been checked since. "+
				"Do not finish yet. Start one quality_only verifier (agent_name \"review\" or \"test\", quality_only=true, run_in_background=true) "+
				"on the integrated tree that runs the project's full build, lint, and test commands, "+
				"collect it with agent_result, act on its findings, then finish.",
			authorName,
		),
		ContinueKind:   "swarm",
		ContinueReason: "The integrated swarm result still needs independent verification.",
	}, true
}

// latestDoneAuthor finds the completed author worker with the latest
// FinishedAt timestamp.
func latestDoneAuthor(workers []proto.SwarmWorker) (proto.SwarmWorker, time.Time, bool) {
	var latest proto.SwarmWorker
	var latestTime time.Time
	found := false
	for _, w := range workers {
		if w.Kind != "author" || w.State != "done" || w.FinishedAt == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, w.FinishedAt)
		if err != nil {
			continue
		}
		if !found || !t.Before(latestTime) {
			latest = w
			latestTime = t
			found = true
		}
	}
	return latest, latestTime, found
}

// hasVerifierAfter reports whether any verifier worker started at or after
// since and passed.
func hasVerifierAfter(workers []proto.SwarmWorker, since time.Time) bool {
	for _, w := range workers {
		if w.Kind != "verifier" || !verifierPassed(w) || w.StartedAt == "" {
			continue
		}
		started, err := time.Parse(time.RFC3339Nano, w.StartedAt)
		if err != nil {
			continue
		}
		if !started.Before(since) {
			return true
		}
	}
	return false
}

// ledgerPassingCheckStats returns the highest sequence number and count of
// passing non-scratch command runs recorded in l.
func ledgerPassingCheckStats(l *evaluatorLedger) (maxSeq int, count int) {
	if l == nil {
		return 0, 0
	}
	for _, run := range l.runs {
		if run.failed || workplan.IsScratchDir(run.dir) {
			continue
		}
		count++
		if run.seq > maxSeq {
			maxSeq = run.seq
		}
	}
	return maxSeq, count
}

// hasNewLedgerCheck reports whether the coordinator's ledger has observed a
// passing check since the gate first saw the current last-author finish time.
func hasNewLedgerCheck(l *evaluatorLedger, state *integrationGateState, maxPassSeq, passCount int) bool {
	if l == nil || state == nil {
		return false
	}
	if state.verified && l.lastEdit <= state.verifiedEdit {
		return true
	}
	if maxPassSeq > state.baselineMaxSeq && maxPassSeq >= l.lastEdit {
		return true
	}
	if passCount > state.baselinePassing && (l.lastEdit == 0 || maxPassSeq >= l.lastEdit) {
		return true
	}
	return false
}
