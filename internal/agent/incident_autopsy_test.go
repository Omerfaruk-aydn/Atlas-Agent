package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/autopsy"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

type stubAutopsyRunner struct {
	out  string
	code int
}

func (s *stubAutopsyRunner) Run(_ context.Context, _ string, _ autopsy.ReproCandidate) (autopsy.ReproRunResult, error) {
	return autopsy.ReproRunResult{ExitCode: s.code, Output: s.out}, nil
}

type stubAutopsySwarm struct {
	started bool
	stopped bool
}

func (s *stubAutopsySwarm) StartSwarm(_ context.Context, _, _ string) error {
	s.started = true
	return nil
}

func (s *stubAutopsySwarm) SwarmStatus(_ string) proto.SwarmStatus {
	return proto.SwarmStatus{Active: s.started && !s.stopped}
}

func (s *stubAutopsySwarm) StopSwarm(_ context.Context, _ string) error {
	s.stopped = true
	return nil
}

func TestIncidentAutopsyToolActions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "billing"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "billing", "charge.py"), []byte("def charge_card(): pass\n"), 0o644))

	swarm := &stubAutopsySwarm{}
	svc := autopsy.NewService(root, filepath.Join(root, ".atlas"), config.IncidentAutopsyOptions{})
	svc.Swarm = swarm
	svc.Runner = &stubAutopsyRunner{
		code: 1,
		out:  "Traceback (most recent call last):\n  File \"/app/billing/charge.py\", line 10, in charge_card\nZeroDivisionError: division by zero",
	}

	tool := NewIncidentAutopsyTool(svc)
	require.Equal(t, IncidentAutopsyToolName, tool.Info().Name)

	runTool := func(params IncidentAutopsyParams) fantasy.ToolResponse {
		raw, err := json.Marshal(params)
		require.NoError(t, err)
		resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "call-1", Name: IncidentAutopsyToolName, Input: string(raw)})
		require.NoError(t, err)
		return resp
	}

	// Start action.
	startResp := runTool(IncidentAutopsyParams{
		Action:           "start",
		IncidentText:     "Traceback (most recent call last):\n  File \"/srv/billing/charge.py\", line 10, in charge_card\nZeroDivisionError: division by zero",
		ReproFilePath:    "billing/test_repro.py",
		ReproFileContent: "def test_repro(): pass",
		ReproCommand:     "pytest billing/test_repro.py",
	})
	require.False(t, startResp.IsError)
	require.True(t, swarm.started)

	var meta IncidentAutopsyMetadata
	require.NoError(t, json.Unmarshal([]byte(startResp.Metadata), &meta))
	require.NotEmpty(t, meta.AutopsyID)
	require.True(t, meta.Verified)

	// Status action.
	statusResp := runTool(IncidentAutopsyParams{Action: "status", AutopsyID: meta.AutopsyID})
	require.False(t, statusResp.IsError)
	require.Contains(t, statusResp.Content, meta.AutopsyID)

	// Report action.
	reportResp := runTool(IncidentAutopsyParams{Action: "report", AutopsyID: meta.AutopsyID})
	require.False(t, reportResp.IsError)
	require.Contains(t, reportResp.Content, "# Incident Autopsy:")

	// Cancel action.
	cancelResp := runTool(IncidentAutopsyParams{Action: "cancel", AutopsyID: meta.AutopsyID})
	require.False(t, cancelResp.IsError)
	require.True(t, swarm.stopped)

	// Invalid action.
	badResp := runTool(IncidentAutopsyParams{Action: "unknown"})
	require.True(t, badResp.IsError)
}

func TestIncidentAutopsyServiceUsesConfiguredOptions(t *testing.T) {
	t.Parallel()

	store := config.NewTestStore(&config.Config{Options: &config.Options{
		DataDirectory: t.TempDir(),
		IncidentAutopsy: config.IncidentAutopsyOptions{
			MaxReproAttempts:  7,
			HypothesisWorkers: 5,
		},
	}})
	c := &coordinator{cfg: store}

	svc := c.autopsyService()
	require.Equal(t, 7, svc.Options.EffectiveMaxReproAttempts())
	require.Equal(t, 5, svc.Options.EffectiveHypothesisWorkers())

	store.Config().Options.IncidentAutopsy.HypothesisWorkers = 2
	again := c.autopsyService()
	require.Same(t, svc, again)
	require.Equal(t, 2, again.Options.EffectiveHypothesisWorkers(), "a changed configuration reaches the cached service")
}

type busyAcceptSessionAgent struct {
	SessionAgent
	accepted []string
}

func (a *busyAcceptSessionAgent) IsSessionBusy(string) bool { return true }
func (a *busyAcceptSessionAgent) BeginAccepted(sessionID string) *AcceptedRun {
	a.accepted = append(a.accepted, sessionID)
	return nil
}

func TestIncidentAutopsyStartSwarmDuringActiveTurn(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "billing"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "billing", "charge.py"), []byte("def charge_card(): pass\n"), 0o644))

	lifetime, cancelLifetime := context.WithCancel(context.Background())
	cancelLifetime()

	agentStub := &busyAcceptSessionAgent{}
	c := &coordinator{
		cfg: config.NewTestStore(&config.Config{Options: &config.Options{
			DataDirectory: filepath.Join(root, ".atlas"),
		}}),
		swarms:       csync.NewMap[string, *swarmRun](),
		teams:        teams.NewRegistry(),
		currentAgent: agentStub,
		lifetime:     lifetime,
	}

	const sessionID = "sess-active-turn"

	// User-initiated StartSwarm must still reject while a turn is active.
	err := c.StartSwarm(context.Background(), sessionID, "user swarm")
	require.Error(t, err)
	require.Contains(t, err.Error(), "stop the active turn before starting a swarm")
	require.False(t, c.isSwarmSession(sessionID))

	// Tool-initiated incident_autopsy with start_swarm=true must succeed
	// during the active turn and schedule the swarm turn.
	svc := c.autopsyService()
	svc.RepoRoot = root
	svc.Runner = &stubAutopsyRunner{
		code: 1,
		out:  "Traceback (most recent call last):\n  File \"/app/billing/charge.py\", line 10, in charge_card\nZeroDivisionError: division by zero",
	}
	tool := NewIncidentAutopsyTool(svc)

	startSwarm := true
	raw, err := json.Marshal(IncidentAutopsyParams{
		Action:           "start",
		IncidentText:     "Traceback (most recent call last):\n  File \"/srv/billing/charge.py\", line 10, in charge_card\nZeroDivisionError: division by zero",
		ReproFilePath:    "billing/test_repro.py",
		ReproFileContent: "def test_repro(): pass",
		ReproCommand:     "pytest billing/test_repro.py",
		StartSwarm:       &startSwarm,
	})
	require.NoError(t, err)

	ctx := context.WithValue(context.Background(), tools.SessionIDContextKey, sessionID)
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "call-autopsy", Name: IncidentAutopsyToolName, Input: string(raw)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.NotContains(t, resp.Content, "stop the active turn")

	var meta IncidentAutopsyMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.True(t, meta.Verified)
	require.Equal(t, string(autopsy.StatusSwarmActive), meta.Status)
	require.Equal(t, sessionID, meta.SwarmSessionID)
	require.True(t, c.isSwarmSession(sessionID))
	require.Equal(t, []string{sessionID}, agentStub.accepted)
}
