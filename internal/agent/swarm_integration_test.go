package agent

import (
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func newTestSwarmIntegrationAgent(isSwarm bool, statusFn func(string) proto.SwarmStatus) *sessionAgent {
	return &sessionAgent{
		isSwarm:     func(string) bool { return isSwarm },
		swarmStatus: statusFn,
	}
}

func TestSwarmIntegrationGatePassesWithNoAuthors(t *testing.T) {
	t.Parallel()
	sessionID := t.Name()
	a := newTestSwarmIntegrationAgent(true, func(string) proto.SwarmStatus {
		return proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "review: inspect", Kind: "verifier", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:01:00Z"},
				{ID: "agent-2", Label: "backend: failed slice", Kind: "author", State: "failed", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:01:00Z"},
			},
		}
	})

	decision, stop := a.swarmIntegrationGate(t.Context(), sessionID, &evaluatorLedger{})
	require.False(t, stop)
	require.Empty(t, decision.Continue)
	require.Empty(t, decision.Unresolved)
}

func TestSwarmIntegrationGateContinuesWhenAuthorDoneWithoutVerifier(t *testing.T) {
	t.Parallel()
	sessionID := t.Name()
	a := newTestSwarmIntegrationAgent(true, func(string) proto.SwarmStatus {
		return proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "backend: api slice", Kind: "author", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:02:00Z"},
				{ID: "agent-2", Label: "frontend: ui slice", Kind: "author", State: "done", StartedAt: "2026-01-01T10:01:00Z", FinishedAt: "2026-01-01T10:05:00Z"},
			},
		}
	})

	decision, stop := a.swarmIntegrationGate(t.Context(), sessionID, &evaluatorLedger{})
	require.True(t, stop)
	require.Empty(t, decision.Unresolved)
	require.Contains(t, decision.Continue, "frontend: ui slice")
	require.Contains(t, decision.Continue, "quality_only=true")
	require.Contains(t, decision.Continue, "run_in_background=true")
	require.Contains(t, decision.Continue, "agent_result")
}

func TestSwarmIntegrationGatePassesWhenVerifierStartedAtOrAfterLastAuthor(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 1, 1, 10, 5, 0, 0, time.UTC)

	for _, tc := range []struct {
		name          string
		verifierStart time.Time
	}{
		{name: "exact_same_timestamp", verifierStart: base},
		{name: "strictly_after", verifierStart: base.Add(30 * time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := newTestSwarmIntegrationAgent(true, func(string) proto.SwarmStatus {
				return proto.SwarmStatus{
					Active: true,
					Workers: []proto.SwarmWorker{
						{ID: "agent-1", Label: "backend: api", Kind: "author", State: "done", StartedAt: base.Add(-2 * time.Minute).Format(time.RFC3339), FinishedAt: base.Format(time.RFC3339)},
						{ID: "agent-2", Label: "test: integration", Kind: "verifier", State: "done", StartedAt: tc.verifierStart.Format(time.RFC3339), FinishedAt: tc.verifierStart.Add(time.Minute).Format(time.RFC3339)},
					},
				}
			})

			decision, stop := a.swarmIntegrationGate(t.Context(), t.Name(), &evaluatorLedger{})
			require.False(t, stop)
			require.Empty(t, decision.Continue)
			require.Empty(t, decision.Unresolved)
		})
	}
}

func TestSwarmIntegrationGateContinuesWhenVerifierStartedBeforeLastAuthor(t *testing.T) {
	t.Parallel()
	sessionID := t.Name()
	a := newTestSwarmIntegrationAgent(true, func(string) proto.SwarmStatus {
		return proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "backend: api", Kind: "author", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:02:00Z"},
				{ID: "agent-2", Label: "test: early check", Kind: "verifier", State: "done", StartedAt: "2026-01-01T10:03:00Z", FinishedAt: "2026-01-01T10:04:00Z"},
				{ID: "agent-3", Label: "backend: late fix", Kind: "author", State: "done", StartedAt: "2026-01-01T10:03:30Z", FinishedAt: "2026-01-01T10:06:00Z"},
			},
		}
	})

	decision, stop := a.swarmIntegrationGate(t.Context(), sessionID, &evaluatorLedger{})
	require.True(t, stop)
	require.NotEmpty(t, decision.Continue)
	require.Contains(t, decision.Continue, "backend: late fix")
	require.Empty(t, decision.Unresolved)
}

func TestSwarmIntegrationGateContinuesWhenVerifierFailed(t *testing.T) {
	t.Parallel()
	sessionID := t.Name()
	a := newTestSwarmIntegrationAgent(true, func(string) proto.SwarmStatus {
		return proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "backend: api", Kind: "author", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:02:00Z"},
				{ID: "agent-2", Label: "test: integration", Kind: "verifier", State: "failed", StartedAt: "2026-01-01T10:03:00Z", FinishedAt: "2026-01-01T10:04:00Z"},
				{ID: "agent-3", Label: "review: integration", Kind: "verifier", State: "cancelled", StartedAt: "2026-01-01T10:04:00Z", FinishedAt: "2026-01-01T10:04:10Z"},
			},
		}
	})

	decision, stop := a.swarmIntegrationGate(t.Context(), sessionID, &evaluatorLedger{})
	require.True(t, stop)
	require.NotEmpty(t, decision.Continue)
	require.Empty(t, decision.Unresolved)
}

func TestSwarmIntegrationGateUnresolvedOnThirdSendBack(t *testing.T) {
	t.Parallel()
	sessionID := t.Name()
	finishTime := "2026-01-01T10:02:00Z"
	a := newTestSwarmIntegrationAgent(true, func(string) proto.SwarmStatus {
		return proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "backend: api", Kind: "author", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: finishTime},
			},
		}
	})

	// First two send-backs ask the coordinator to continue.
	for i := range maxSwarmIntegrationSendBacks {
		decision, stop := a.swarmIntegrationGate(t.Context(), sessionID, &evaluatorLedger{})
		require.True(t, stop, "send-back %d should stop", i+1)
		require.NotEmpty(t, decision.Continue, "send-back %d should continue", i+1)
		require.Empty(t, decision.Unresolved)
	}

	// Third attempt ends the turn honestly as unresolved.
	decision, stop := a.swarmIntegrationGate(t.Context(), sessionID, &evaluatorLedger{})
	require.True(t, stop)
	require.Empty(t, decision.Continue)
	require.Equal(t, "The integrated result was not checked after the last worker finished.", decision.Unresolved)

	// A newer author finish resets the send-back counter.
	finishTime = "2026-01-01T10:10:00Z"
	decision, stop = a.swarmIntegrationGate(t.Context(), sessionID, &evaluatorLedger{})
	require.True(t, stop)
	require.NotEmpty(t, decision.Continue)
	require.Empty(t, decision.Unresolved)
}

func TestSwarmIntegrationGatePassesOnNonSwarmAndNilStatus(t *testing.T) {
	t.Parallel()

	nonSwarm := newTestSwarmIntegrationAgent(false, func(string) proto.SwarmStatus {
		return proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "backend: api", Kind: "author", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:02:00Z"},
			},
		}
	})
	decision, stop := nonSwarm.swarmIntegrationGate(t.Context(), t.Name()+"-nonswarm", &evaluatorLedger{})
	require.False(t, stop)
	require.Empty(t, decision.Continue)
	require.Empty(t, decision.Unresolved)

	nilStatus := newTestSwarmIntegrationAgent(true, nil)
	decision, stop = nilStatus.swarmIntegrationGate(t.Context(), t.Name()+"-nilstatus", &evaluatorLedger{})
	require.False(t, stop)
	require.Empty(t, decision.Continue)
	require.Empty(t, decision.Unresolved)
}

func TestSwarmIntegrationGateAcceptsNewPassingLedgerCheck(t *testing.T) {
	t.Parallel()
	sessionID := t.Name()
	a := newTestSwarmIntegrationAgent(true, func(string) proto.SwarmStatus {
		return proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "backend: api", Kind: "author", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:02:00Z"},
			},
		}
	})
	ledger := &evaluatorLedger{
		runs: map[string]evaluatorCommand{
			"go test ./...": {command: "go test ./...", failed: false, seq: 1},
		},
	}

	// Pre-existing run before the gate first saw the author finish does not count.
	decision, stop := a.swarmIntegrationGate(t.Context(), sessionID, ledger)
	require.True(t, stop)
	require.NotEmpty(t, decision.Continue)

	// A new passing run recorded in the ledger after the send-back satisfies the gate.
	ledger.runs["go test ./..."] = evaluatorCommand{command: "go test ./...", failed: false, seq: 2}
	decision, stop = a.swarmIntegrationGate(t.Context(), sessionID, ledger)
	require.False(t, stop)
	require.Empty(t, decision.Continue)
	require.Empty(t, decision.Unresolved)
}

func TestSwarmIntegrationGateRespectsAblation(t *testing.T) {
	c := newSessionModeCoordinator(t, "")
	c.cfg.Config().Options.Harness = &config.Harness{
		DisabledGates: []string{"swarm_integration"},
	}
	a := &sessionAgent{
		taskContextConfig: c.cfg,
		isSwarm:           func(string) bool { return true },
		swarmStatus: func(string) proto.SwarmStatus {
			return proto.SwarmStatus{
				Active: true,
				Workers: []proto.SwarmWorker{
					{ID: "agent-1", Label: "backend: api", Kind: "author", State: "done", StartedAt: "2026-01-01T10:00:00Z", FinishedAt: "2026-01-01T10:02:00Z"},
				},
			}
		},
	}

	decision, stop := a.swarmIntegrationGate(t.Context(), t.Name(), &evaluatorLedger{})
	require.False(t, stop)
	require.Empty(t, decision.Continue)
	require.Empty(t, decision.Unresolved)
}

func TestHasVerifierAfterNeedsAPassingVerdict(t *testing.T) {
	t.Parallel()

	since := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	at := since.Add(time.Second).Format(time.RFC3339)
	verifier := func(verdict string) []proto.SwarmWorker {
		return []proto.SwarmWorker{{ID: "v", Kind: "verifier", State: "done", StartedAt: at, FinishedAt: at, Verdict: verdict}}
	}
	require.True(t, hasVerifierAfter(verifier(""), since))
	require.True(t, hasVerifierAfter(verifier("pass"), since))
	require.False(t, hasVerifierAfter(verifier("changes_required"), since))
	require.False(t, hasVerifierAfter(verifier("blocked"), since))
}
