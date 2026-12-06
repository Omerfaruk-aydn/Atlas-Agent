package agent

import (
	"context"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

// boardWithWorker returns a board where "lead" coordinates "worker".
func boardWithWorker(t *testing.T) (*teams.Registry, string) {
	t.Helper()
	reg := teams.NewRegistry()
	team := reg.Join("lead-session", "worker-session")
	reg.SetName("lead-session", "lead")
	reg.SetName("worker-session", "backend")
	return reg, team
}

func blockingRun(t *testing.T, runs *backgroundRuns, sessionID string) (string, chan struct{}) {
	t.Helper()
	release := make(chan struct{})
	id, err := runs.start(t.Context(), sessionID, func(ctx context.Context) (fantasy.ToolResponse, error) {
		select {
		case <-release:
			return fantasy.NewTextResponse("worker answer"), nil
		case <-ctx.Done():
			return fantasy.ToolResponse{}, ctx.Err()
		}
	})
	require.NoError(t, err)
	t.Cleanup(func() { runs.cancelSession(sessionID) })
	return id, release
}

func TestAgentResultWaitWakesOnBoardMailForTheWaiter(t *testing.T) {
	t.Parallel()
	reg, team := boardWithWorker(t)
	runs := newBackgroundRuns()
	tool := newAgentResultTool(runs, func(string) boardMail { return reg })
	blockingRun(t, runs, "lead-session")

	// A message posted before the wait began is not news.
	reg.Send(team, "worker-session", "@lead earlier note")

	go func() {
		time.Sleep(200 * time.Millisecond)
		reg.Send(team, "worker-session", "@lead which port should the API use?")
	}()
	start := time.Now()
	got := readResult(t, tool, "lead-session", `{"wait":true,"wait_timeout":30}`)
	require.Less(t, time.Since(start), 10*time.Second)
	require.Contains(t, got.Content, "board message for you")
	require.Contains(t, got.Content, "which port should the API use?")
	require.NotContains(t, got.Content, "earlier note")
	require.Contains(t, got.Content, "1 running")
}

func TestAgentResultWaitIgnoresMailForOthers(t *testing.T) {
	t.Parallel()
	reg, team := boardWithWorker(t)
	runs := newBackgroundRuns()
	tool := newAgentResultTool(runs, func(string) boardMail { return reg })
	_, release := blockingRun(t, runs, "lead-session")

	go func() {
		time.Sleep(100 * time.Millisecond)
		reg.Send(team, "lead-session", "@backend use port 8080")
		time.Sleep(100 * time.Millisecond)
		close(release)
	}()
	got := readResult(t, tool, "lead-session", `{"wait":true,"wait_timeout":30}`)
	require.Contains(t, got.Content, "worker answer")
}

func TestAgentResultWaitByIDWakesOnBoardMail(t *testing.T) {
	t.Parallel()
	reg, team := boardWithWorker(t)
	runs := newBackgroundRuns()
	tool := newAgentResultTool(runs, func(string) boardMail { return reg })
	id, _ := blockingRun(t, runs, "lead-session")

	go func() {
		time.Sleep(100 * time.Millisecond)
		reg.Send(team, "worker-session", "@lead blocked on the schema")
	}()
	got := readResult(t, tool, "lead-session", `{"id":"`+id+`","wait":true,"wait_timeout":30}`)
	require.Contains(t, got.Content, "blocked on the schema")
}

func TestAgentResultWithoutBoardBehavesAsBefore(t *testing.T) {
	t.Parallel()
	runs := newBackgroundRuns()
	tool := newAgentResultTool(runs, func(string) boardMail { return nil })
	_, release := blockingRun(t, runs, "solo-session")
	close(release)
	got := readResult(t, tool, "solo-session", `{"wait":true,"wait_timeout":5}`)
	require.Contains(t, got.Content, "worker answer")
}
