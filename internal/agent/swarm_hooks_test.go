package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestRunTrackedListsTheWorkerAndReturnsItsAnswer(t *testing.T) {
	t.Parallel()
	runs := newBackgroundRuns()

	resp, err := runTracked(t.Context(), runs, "s1", "test: verify", "verifier", func(context.Context) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(`{"verdict":"pass","checks_run":[],"findings":[],"summary":"ok"}`), nil
	})
	require.NoError(t, err)
	require.Contains(t, resp.Content, `"verdict":"pass"`)

	workers := runs.workers("s1")
	require.Len(t, workers, 1)
	require.Equal(t, "verifier", workers[0].Kind)
	require.Equal(t, "done", workers[0].State)
	require.Equal(t, "pass", workers[0].Verdict)
	require.NotEmpty(t, workers[0].FinishedAt)

	// Already read: neither agent_result nor the workers gate waits for it.
	state := runs.pending("s1")
	require.Empty(t, state.Running)
	require.Empty(t, state.Unread)
	ready, _, running := runs.next("s1")
	require.Nil(t, ready)
	require.Zero(t, running)
}

func TestRunTrackedPassesErrorsThrough(t *testing.T) {
	t.Parallel()
	runs := newBackgroundRuns()
	boom := errors.New("boom")
	_, err := runTracked(t.Context(), runs, "s1", "backend: x", "author", func(context.Context) (fantasy.ToolResponse, error) {
		return fantasy.ToolResponse{}, boom
	})
	require.ErrorIs(t, err, boom)
	require.Equal(t, "failed", runs.workers("s1")[0].State)
}

func TestRunTrackedCancelsTheWorkerWithTheTurn(t *testing.T) {
	t.Parallel()
	runs := newBackgroundRuns()
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := runTracked(ctx, runs, "s1", "backend: x", "author", func(bg context.Context) (fantasy.ToolResponse, error) {
		<-bg.Done()
		close(stopped)
		return fantasy.ToolResponse{}, bg.Err()
	})
	require.ErrorIs(t, err, context.Canceled)
	<-stopped
	require.Equal(t, "cancelled", runs.workers("s1")[0].State)
}

func TestRunTrackedRunsUntrackedWhenTheRegistryIsFull(t *testing.T) {
	t.Parallel()
	runs := newBackgroundRuns()
	for range maxBackgroundRuns {
		_, err := runs.start(t.Context(), "s1", func(ctx context.Context) (fantasy.ToolResponse, error) {
			<-ctx.Done()
			return fantasy.ToolResponse{}, ctx.Err()
		})
		require.NoError(t, err)
	}
	t.Cleanup(func() { runs.cancelSession("s1") })

	resp, err := runTracked(t.Context(), runs, "s1", "backend: x", "author", func(context.Context) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse("done anyway"), nil
	})
	require.NoError(t, err)
	require.Equal(t, "done anyway", resp.Content)
}

func TestWorkerLabelAndKind(t *testing.T) {
	t.Parallel()

	wrapped := "<swarm_context>\nSwarm task: x\n</swarm_context>\n\n<brief>\nBuild the parser\n</brief>"
	require.Equal(t, "backend: Build the parser", workerLabel(AgentParams{AgentName: "backend", Prompt: wrapped}))
	require.Equal(t, "plain", workerLabel(AgentParams{Prompt: "plain"}))
	require.Equal(t, "verifier", swarmWorkerKind(AgentParams{QualityOnly: true}))
	require.Equal(t, "author", swarmWorkerKind(AgentParams{}))
}
