package agent

import (
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/stretchr/testify/require"
)

func finishTime(offset int) string {
	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	return base.Add(time.Duration(offset) * time.Second).Format(time.RFC3339)
}

// verifiedSwarm is a swarm that satisfies every waiver condition.
func verifiedSwarm() proto.SwarmStatus {
	return proto.SwarmStatus{
		Active: true,
		Workers: []proto.SwarmWorker{
			{ID: "a1", Kind: "author", State: "done", StartedAt: finishTime(0), FinishedAt: finishTime(10)},
			{ID: "a2", Kind: "author", State: "done", StartedAt: finishTime(0), FinishedAt: finishTime(20)},
			{ID: "v1", Kind: "verifier", State: "done", StartedAt: finishTime(25), FinishedAt: finishTime(40)},
		},
		Messages: []proto.SwarmMessage{
			{Seq: 1, Name: "a1", Text: "[result] ok", Time: finishTime(11)},
			{Seq: 2, Name: "lead", Text: "[done] all verified", Time: finishTime(45)},
		},
	}
}

func finishAgent(status *proto.SwarmStatus) (*sessionAgent, *evaluatorLedger) {
	a := &sessionAgent{isSwarm: func(string) bool { return true }}
	if status != nil {
		s := *status
		a.swarmStatus = func(string) proto.SwarmStatus { return s }
	}
	return a, &evaluatorLedger{}
}

func TestSwarmFinishWaivesAVerifiedAnnouncedSwarm(t *testing.T) {
	t.Parallel()
	status := verifiedSwarm()
	a, l := finishAgent(&status)
	decision, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
	require.True(t, ok)
	require.Equal(t, reviewWaived, decision.Review)
	require.Empty(t, decision.Continue)
}

func TestSwarmFinishAcceptsAPassingVerdict(t *testing.T) {
	t.Parallel()
	status := verifiedSwarm()
	status.Workers[2].Verdict = "pass"
	a, l := finishAgent(&status)
	_, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
	require.True(t, ok)
}

func TestSwarmFinishKeepsTheGateWhenEvidenceIsMissing(t *testing.T) {
	t.Parallel()
	cases := map[string]func(s *proto.SwarmStatus){
		"verifier started before the last author finished": func(s *proto.SwarmStatus) {
			s.Workers[2].StartedAt = finishTime(15)
		},
		"verifier failed":            func(s *proto.SwarmStatus) { s.Workers[2].State = "failed" },
		"verifier asked for changes": func(s *proto.SwarmStatus) { s.Workers[2].Verdict = "changes_required" },
		"verifier blocked":           func(s *proto.SwarmStatus) { s.Workers[2].Verdict = "blocked" },
		"a later verifier failed": func(s *proto.SwarmStatus) {
			s.Workers = append(s.Workers, proto.SwarmWorker{ID: "v2", Kind: "verifier", State: "failed", StartedAt: finishTime(30), FinishedAt: finishTime(35)})
		},
		"a later verifier was cancelled": func(s *proto.SwarmStatus) {
			s.Workers = append(s.Workers, proto.SwarmWorker{ID: "v2", Kind: "verifier", State: "cancelled", StartedAt: finishTime(30), FinishedAt: finishTime(35)})
		},
		"author finish time unreadable": func(s *proto.SwarmStatus) {
			s.Workers[0].FinishedAt = "soon"
		},
		"verifier finish time unreadable": func(s *proto.SwarmStatus) {
			s.Workers[2].FinishedAt = ""
		},
		"done message time unreadable": func(s *proto.SwarmStatus) {
			s.Messages[1].Time = ""
		},
		"no verifier": func(s *proto.SwarmStatus) {
			s.Workers = s.Workers[:2]
		},
		"no done message": func(s *proto.SwarmStatus) {
			s.Messages = s.Messages[:1]
		},
		"done message not from the lead": func(s *proto.SwarmStatus) {
			s.Messages[1].Name = "a1"
		},
		"done posted before the verifier finished": func(s *proto.SwarmStatus) {
			s.Messages[1].Time = finishTime(30)
		},
		"worker still running": func(s *proto.SwarmStatus) {
			s.Workers = append(s.Workers, proto.SwarmWorker{ID: "a3", Kind: "author", State: "running", StartedAt: finishTime(41)})
		},
		"swarm inactive": func(s *proto.SwarmStatus) { s.Active = false },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			status := verifiedSwarm()
			mutate(&status)
			a, l := finishAgent(&status)
			_, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
			require.False(t, ok)
		})
	}
}

func TestSwarmFinishKeepsTheGateAfterAFailingCheck(t *testing.T) {
	t.Parallel()
	status := verifiedSwarm()
	a, l := finishAgent(&status)
	l.lastFailed = true
	_, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
	require.False(t, ok)

	l.lastFailed = false
	l.projectError = "build broke"
	_, ok = a.swarmFinishWaiver(t.Context(), "s1", l)
	require.False(t, ok)
}

func TestSwarmFinishIgnoresNonSwarmSessions(t *testing.T) {
	t.Parallel()
	status := verifiedSwarm()
	a, l := finishAgent(&status)
	a.isSwarm = func(string) bool { return false }
	_, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
	require.False(t, ok)

	a.isSwarm = nil
	_, ok = a.swarmFinishWaiver(t.Context(), "s1", l)
	require.False(t, ok)
}

func TestSwarmFinishNeedsASwarmStatus(t *testing.T) {
	t.Parallel()
	a, l := finishAgent(nil)
	_, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
	require.False(t, ok)
	_, ok = a.swarmFinishWaiver(t.Context(), "s1", nil)
	require.False(t, ok)
}

func TestSwarmVerifiedTakesTheLedgerLockItself(t *testing.T) {
	t.Parallel()
	status := verifiedSwarm()
	a, l := finishAgent(&status)
	a.evaluatorLedgers = csync.NewMap[string, *evaluatorLedger]()
	require.False(t, a.swarmVerified("s1"), "no ledger yet")
	a.evaluatorLedgers.Set("s1", l)
	require.True(t, a.swarmVerified("s1"))
	l.lastFailed = true
	require.False(t, a.swarmVerified("s1"))
}

func TestSwarmFinishIgnoresAnOlderFailedVerifier(t *testing.T) {
	t.Parallel()
	status := verifiedSwarm()
	status.Workers = append(status.Workers, proto.SwarmWorker{ID: "v0", Kind: "verifier", State: "failed", StartedAt: finishTime(2), FinishedAt: finishTime(8)})
	a, l := finishAgent(&status)
	_, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
	require.True(t, ok, "a verifier of an older state does not veto the final one")
}

func TestSwarmFinishRespectsAblation(t *testing.T) {
	c := newSessionModeCoordinator(t, "")
	c.cfg.Config().Options.Harness = &config.Harness{DisabledGates: []string{"swarm_finish"}}
	status := verifiedSwarm()
	a, l := finishAgent(&status)
	a.taskContextConfig = c.cfg
	_, ok := a.swarmFinishWaiver(t.Context(), "s1", l)
	require.False(t, ok)

	c.cfg.Config().Options.Harness = &config.Harness{}
	_, ok = a.swarmFinishWaiver(t.Context(), "s1", l)
	require.True(t, ok, "enabled again")
}

func TestSharedCompletionPromptSkipsAVerifiedSwarm(t *testing.T) {
	a, sessionID := sharedOutcomeAgent(t, session.Todo{ID: "task", Content: "Finish task", Status: session.TodoStatusPending})
	a.evaluatorLedgers = csync.NewMap[string, *evaluatorLedger]()
	ledger := &evaluatorLedger{}
	a.evaluatorLedgers.Set(sessionID, ledger)
	require.True(t, a.sharedCompletionPrompt(t.Context(), sessionID, sharedEndTurn(), 0).Continue, "control: not a swarm yet")

	status := verifiedSwarm()
	a.isSwarm = func(string) bool { return true }
	a.swarmStatus = func(string) proto.SwarmStatus { return status }
	decision := a.sharedCompletionPrompt(t.Context(), sessionID, sharedEndTurn(), 0)
	require.False(t, decision.Continue)
	require.Empty(t, decision.StopReason)

	ledger.mu.Lock()
	ledger.lastFailed = true
	ledger.mu.Unlock()
	require.True(t, a.sharedCompletionPrompt(t.Context(), sessionID, sharedEndTurn(), 0).Continue, "a failing check restores the continuation")
}
