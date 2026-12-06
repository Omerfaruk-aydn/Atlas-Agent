package agent

import (
	"context"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// Finish waiver: skip redundant review rounds once a swarm holds verification
// evidence.
//
// A swarm that already ran an independent verifier over the final integrated
// state, and whose lead announced "[done]" on the team board afterwards, has
// nothing left to prove. Without this waiver two more gates sent the
// coordinator back anyway: the shared task continuation
// (sharedCompletionPrompt, which treats todos in the "applied" phase as open
// work) and the completion review in evaluateTurn. Both are skipped through
// swarmVerified.

const (
	swarmLeadName   = "lead"
	swarmDoneMarker = "[done]"
)

// swarmFinishWaiver ends the swarm coordinator's turn without further review
// when verification evidence already exists. The caller holds l.mu.
func (a *sessionAgent) swarmFinishWaiver(ctx context.Context, sessionID string, l *evaluatorLedger) (evaluatorDecision, bool) {
	if l == nil || !a.swarmVerifiedLocked(sessionID, l) {
		return evaluatorDecision{}, false
	}
	a.traceSwarmFinish(sessionID, "verified_and_announced")
	return evaluatorDecision{Review: reviewWaived}, true
}

func (a *sessionAgent) traceSwarmFinish(sessionID, reason string) {
	a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{Kind: "gate", Name: "swarm_finish", Outcome: "waived", Reason: reason})
}

// swarmVerified reports whether sessionID is a swarm coordinator whose
// result was verified and announced, with no failing check since. It takes
// the evaluator ledger's lock, so callers must not hold it.
func (a *sessionAgent) swarmVerified(sessionID string) bool {
	if a == nil || a.evaluatorLedgers == nil {
		return false
	}
	ledger, ok := a.evaluatorLedgers.Get(sessionID)
	if !ok || ledger == nil {
		return false
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	return a.swarmVerifiedLocked(sessionID, ledger)
}

// swarmVerifiedLocked is swarmVerified for a caller holding l.mu.
func (a *sessionAgent) swarmVerifiedLocked(sessionID string, l *evaluatorLedger) bool {
	if !a.isSwarmSession(sessionID) || a.swarmStatus == nil || !a.harnessOptions().GateEnabled("swarm_finish") {
		return false
	}
	if l.lastFailed || l.projectError != "" {
		return false
	}
	status := a.swarmStatus(sessionID)
	if !a.swarmRedTeamSatisfied(sessionID, status) {
		return false
	}
	return swarmStatusVerified(status)
}

// swarmStatusVerified is the pure predicate over a swarm snapshot: no worker
// is running, an independent verifier finished after the last author, and
// the lead announced "[done]" after that verifier finished.
func swarmStatusVerified(status proto.SwarmStatus) bool {
	if !status.Active {
		return false
	}
	var lastAuthor, verifiedAt time.Time
	for _, w := range status.Workers {
		if w.State == "running" {
			return false
		}
		if w.Kind != "author" || w.State != "done" {
			continue
		}
		t, ok := parseSwarmTime(w.FinishedAt)
		if !ok {
			// An author without a finish time cannot be ordered against the
			// verifier, so the verification is not known to cover its work.
			return false
		}
		if t.After(lastAuthor) {
			lastAuthor = t
		}
	}
	for _, w := range status.Workers {
		if w.Kind != "verifier" {
			continue
		}
		started, ok := parseSwarmTime(w.StartedAt)
		if !ok || started.Before(lastAuthor) {
			// A verifier of an older state says nothing about the final one.
			continue
		}
		if !verifierPassed(w) {
			// A verifier of the final state that failed, was cancelled or
			// asked for changes leaves the result unverified, whatever an
			// earlier one said.
			return false
		}
		finished, ok := parseSwarmTime(w.FinishedAt)
		if !ok {
			return false
		}
		if finished.After(verifiedAt) {
			verifiedAt = finished
		}
	}
	if verifiedAt.IsZero() {
		return false
	}
	for _, m := range status.Messages {
		if !strings.EqualFold(strings.TrimSpace(m.Name), swarmLeadName) || !strings.HasPrefix(strings.TrimSpace(m.Text), swarmDoneMarker) {
			continue
		}
		if at, ok := parseSwarmTime(m.Time); ok && !at.Before(verifiedAt) {
			return true
		}
	}
	return false
}

func parseSwarmTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}
