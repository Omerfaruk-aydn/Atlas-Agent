package autopsy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/rehearsal"
	"github.com/stretchr/testify/require"
)

type fakeSwarmBridge struct {
	startedSession string
	startedTask    string
	stoppedSession string
	status         proto.SwarmStatus
}

func (f *fakeSwarmBridge) StartSwarm(_ context.Context, sessionID, task string) error {
	f.startedSession = sessionID
	f.startedTask = task
	f.status.Active = true
	f.status.Task = task
	return nil
}

func (f *fakeSwarmBridge) SwarmStatus(_ string) proto.SwarmStatus {
	return f.status
}

func (f *fakeSwarmBridge) StopSwarm(_ context.Context, sessionID string) error {
	f.stoppedSession = sessionID
	f.status.Active = false
	return nil
}

func TestServiceStartFinalizeAndCancelWithFakes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "billing"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "billing", "charge.py"), []byte("def charge_card():\n    pass\n"), 0o644))

	t1 := time.Date(2026, 4, 5, 14, 0, 0, 0, time.UTC)
	bridge := &fakeSwarmBridge{
		status: proto.SwarmStatus{
			Active: true,
			Workers: []proto.SwarmWorker{
				{ID: "w1", Kind: "author", State: "done", StartedAt: t1.Format(time.RFC3339), FinishedAt: t1.Add(time.Minute).Format(time.RFC3339)},
				{ID: "w2", Kind: "verifier", State: "done", StartedAt: t1.Add(2 * time.Minute).Format(time.RFC3339), FinishedAt: t1.Add(3 * time.Minute).Format(time.RFC3339), Verdict: "pass"},
			},
			Messages: []proto.SwarmMessage{
				{Name: "hyp-1", Text: "[hypothesis] H1: zero count divides by zero\n[verdict: confirmed] H1: verified in charge.py"},
				{Name: "fixer", Text: "[root_cause] Missing count == 0 guard in charge_card"},
			},
		},
	}

	svc := NewService(root, filepath.Join(root, ".atlas"), config.IncidentAutopsyOptions{})
	svc.Swarm = bridge
	svc.Runner = &fakeReproRunner{
		results: []ReproRunResult{
			{ExitCode: 1, Output: "Traceback (most recent call last):\n  File \"/app/billing/charge.py\", line 10, in charge_card\nZeroDivisionError: division by zero"},
		},
	}

	rep, err := svc.Start(context.Background(), StartRequest{
		SessionID:    "sess-42",
		IncidentText: "Traceback (most recent call last):\n  File \"/srv/billing/charge.py\", line 10, in charge_card\nZeroDivisionError: division by zero",
		ReproCandidate: &ReproCandidate{
			File:    rehearsal.File{Path: "billing/test_repro.py", Content: "def test_repro(): pass"},
			Command: "pytest billing/test_repro.py",
		},
		StartSwarm: true,
	})
	require.NoError(t, err)
	require.Equal(t, StatusSwarmActive, rep.Status)
	require.True(t, rep.Reproduction.Verified)
	require.Equal(t, "sess-42", bridge.startedSession)
	require.Contains(t, bridge.startedTask, "Hypothesis workers")

	finalRep, err := svc.Finalize(rep.ID, GateInput{
		ReproExitCode:     0,
		ExistingTestExits: map[string]int{"pytest billing": 0},
		ChangedFiles:      []string{"billing/charge.py", "billing/test_repro.py"},
		RequireVerifier:   true,
	}, "--- a/billing/charge.py\n+++ b/billing/charge.py\n")
	require.NoError(t, err)
	require.Equal(t, StatusCompleted, finalRep.Status)
	require.True(t, finalRep.Gate.Passed)
	require.True(t, finalRep.LessonsStored)
	require.Len(t, finalRep.Hypotheses, 1)
	require.Contains(t, finalRep.RootCause.Summary, "count == 0")

	cancelled, err := svc.Cancel(context.Background(), rep.ID)
	require.NoError(t, err)
	require.Equal(t, StatusCancelled, cancelled.Status)
	require.Equal(t, "sess-42", bridge.stoppedSession)
}
