package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

func TestSwarmStartStopStatus(t *testing.T) {
	t.Parallel()

	c := &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}

	// Empty task or session id is refused.
	require.Error(t, c.StartSwarm(t.Context(), "s1", ""))
	require.Error(t, c.StartSwarm(t.Context(), "s1", "   "))
	require.Error(t, c.StartSwarm(t.Context(), "", "build feature"))

	// Inactive status has non-nil slices and never serializes null.
	inactive := c.SwarmStatus("s1")
	require.False(t, inactive.Active)
	rawInactive, err := json.Marshal(inactive)
	require.NoError(t, err)
	require.NotContains(t, string(rawInactive), "null")

	// Start swarm records task, started_at, and names the lead on the board.
	require.NoError(t, c.StartSwarm(t.Context(), "s1", "ship the swarm feature"))
	require.True(t, c.isSwarmSession("s1"))
	require.False(t, c.isSwarmSession("other"))
	require.True(t, c.hasActiveSwarm())

	// Post >50 messages on the team board to verify last-50 oldest-first cap.
	c.teams.Join("s1", "w1")
	c.teams.SetName("w1", "backend")
	teamID := c.teams.TeamFor("s1")
	for i := 1; i <= 55; i++ {
		c.teams.Send(teamID, "w1", fmt.Sprintf("@lead update %d", i))
	}

	active := c.SwarmStatus("s1")
	require.True(t, active.Active)
	require.Equal(t, "ship the swarm feature", active.Task)
	require.NotEmpty(t, active.StartedAt)
	_, err = time.Parse(time.RFC3339, active.StartedAt)
	require.NoError(t, err)
	require.Len(t, active.Members, 2)
	require.Equal(t, "lead", active.Members[0].Name)
	require.Equal(t, "backend", active.Members[1].Name)
	require.Len(t, active.Messages, maxSwarmBoardMessages)
	require.Equal(t, 6, active.Messages[0].Seq)
	require.Equal(t, 55, active.Messages[len(active.Messages)-1].Seq)
	require.Equal(t, []string{"lead"}, active.Messages[0].To)

	rawActive, err := json.Marshal(active)
	require.NoError(t, err)
	require.NotContains(t, string(rawActive), "null")

	// StopSwarm marks inactive and is safe to call repeatedly.
	require.NoError(t, c.StopSwarm(t.Context(), "s1"))
	require.False(t, c.isSwarmSession("s1"))
	require.False(t, c.hasActiveSwarm())
	require.False(t, c.SwarmStatus("s1").Active)
	require.NoError(t, c.StopSwarm(t.Context(), "s1"))
}

func TestSwarmStopCancelsBackgroundWorkers(t *testing.T) {
	sessionID := "swarm-cancel-test-" + t.Name()
	c := &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "run background work"))

	canceled := make(chan struct{})
	id, err := sharedBackgroundRuns.startNamed(t.Context(), sessionID, "backend: build", func(ctx context.Context) (fantasy.ToolResponse, error) {
		<-ctx.Done()
		close(canceled)
		return fantasy.ToolResponse{}, ctx.Err()
	})
	require.NoError(t, err)

	before := c.SwarmStatus(sessionID)
	require.Len(t, before.Workers, 1)
	require.Equal(t, id, before.Workers[0].ID)
	require.Equal(t, "running", before.Workers[0].State)

	require.NoError(t, c.StopSwarm(t.Context(), sessionID))
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("expected StopSwarm to cancel running background worker")
	}

	require.Eventually(t, func() bool {
		st := c.SwarmStatus(sessionID)
		return len(st.Workers) == 1 && st.Workers[0].State == "cancelled"
	}, 5*time.Second, 20*time.Millisecond)
}

// busySessionAgent reports every session busy and records cancels.
type busySessionAgent struct {
	SessionAgent
	canceled []string
}

func (a *busySessionAgent) IsSessionBusy(string) bool { return true }
func (a *busySessionAgent) Cancel(sessionID string)   { a.canceled = append(a.canceled, sessionID) }

func TestSwarmStopCancelsCoordinatorTurn(t *testing.T) {
	t.Parallel()

	c := &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
	require.NoError(t, c.StartSwarm(t.Context(), "s1", "run background work"))
	agent := &busySessionAgent{}
	c.currentAgent = agent

	require.NoError(t, c.StopSwarm(t.Context(), "s1"))
	require.Equal(t, []string{"s1"}, agent.canceled)

	// Stopping again, with no active swarm, leaves a regular turn running.
	require.NoError(t, c.StopSwarm(t.Context(), "s1"))
	require.NoError(t, c.StopSwarm(t.Context(), "s2"))
	require.Equal(t, []string{"s1"}, agent.canceled)
}

func TestWorkersGateAppliesToSwarmSessions(t *testing.T) {
	sessionID := "swarm-gate-test-" + t.Name()
	active := true
	a := &sessionAgent{
		isSwarm: func(sid string) bool { return active && sid == sessionID },
	}

	release := make(chan struct{})
	defer close(release)
	_, err := sharedBackgroundRuns.startNamed(t.Context(), sessionID, "worker: test", func(ctx context.Context) (fantasy.ToolResponse, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return fantasy.NewTextResponse("done"), nil
	})
	require.NoError(t, err)

	// Gate holds back an active swarm coordinator while workers run.
	decision, stop := a.workersGate(sessionID, &evaluatorLedger{})
	require.True(t, stop)
	require.Contains(t, decision.Continue, "still running")

	// A non-swarm session is not held back.
	_, stop = a.workersGate("unrelated-session", &evaluatorLedger{})
	require.False(t, stop)

	// A sub-agent is never held back by its own gate.
	a.isSubAgent = true
	_, stop = a.workersGate(sessionID, &evaluatorLedger{})
	require.False(t, stop)

	// Once the swarm stops, the gate no longer applies.
	a.isSubAgent = false
	active = false
	_, stop = a.workersGate(sessionID, &evaluatorLedger{})
	require.False(t, stop)
}

func TestSwarmProtocolTemplateIncludesKeyRules(t *testing.T) {
	t.Parallel()

	for _, needle := range []string{
		"@lead",
		"@all",
		"#seq",
		`isolation="worktree"`,
		"[done]",
		"[spec]",
		"depends_on",
		"<swarm_state>",
		"worker limit",
		"quality_only",
		"commit_message",
		"verifier",
	} {
		require.Contains(t, swarmProtocol, needle)
	}
}
