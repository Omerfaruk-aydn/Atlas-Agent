package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

func newConcurrencySwarm(t *testing.T) (*coordinator, string) {
	t.Helper()
	sessionID := "swarm-concurrency-" + t.Name()
	resetSwarmConcurrency(sessionID)
	c := &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
	require.NoError(t, c.StartSwarm(t.Context(), sessionID, "concurrency"))
	t.Cleanup(func() { resetSwarmConcurrency(sessionID) })
	return c, sessionID
}

// runFinished starts a run that ends at once and waits for it.
func runFinished(t *testing.T, sessionID string, resp fantasy.ToolResponse, err error) {
	t.Helper()
	id, startErr := sharedBackgroundRuns.startNamed(t.Context(), sessionID, "w", func(context.Context) (fantasy.ToolResponse, error) {
		return resp, err
	})
	require.NoError(t, startErr)
	require.Eventually(t, func() bool {
		sharedBackgroundRuns.mu.Lock()
		defer sharedBackgroundRuns.mu.Unlock()
		run := sharedBackgroundRuns.runs[id]
		return run != nil && finished(run)
	}, 5*time.Second, 10*time.Millisecond)
}

func TestSwarmConcurrencyStartsAtFour(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	require.Equal(t, 4, c.swarmWorkerLimit(id))
	require.Empty(t, c.swarmConcurrencyBlock(id))
	require.Empty(t, c.swarmConcurrencyRefusal(t.Context(), id))
	require.Equal(t, 0, c.swarmWorkerLimit("not-a-swarm-"+id))
}

func TestSwarmConcurrencyRateLimitLowers(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	runFinished(t, id, fantasy.ToolResponse{}, errors.New("HTTP 429 Too Many Requests"))
	require.Equal(t, 3, c.swarmWorkerLimit(id))
	require.Contains(t, c.swarmConcurrencyBlock(id), "Lowered after a rate limit.")

	runFinished(t, id, fantasy.NewTextErrorResponse("provider is overloaded"), nil)
	require.Equal(t, 2, c.swarmWorkerLimit(id))
	runFinished(t, id, fantasy.ToolResponse{}, errors.New("quota exceeded"))
	require.Equal(t, 2, c.swarmWorkerLimit(id))
	// Evaluating again does not count the same runs twice.
	require.Equal(t, 2, c.swarmWorkerLimit(id))
}

func TestSwarmConcurrencySuccessesRaise(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	for range 2 {
		runFinished(t, id, fantasy.NewTextResponse("ok"), nil)
	}
	require.Equal(t, 4, c.swarmWorkerLimit(id))
	runFinished(t, id, fantasy.NewTextResponse("ok"), nil)
	require.Equal(t, 5, c.swarmWorkerLimit(id))
	for range 12 {
		runFinished(t, id, fantasy.NewTextResponse("ok"), nil)
	}
	require.Equal(t, 8, c.swarmWorkerLimit(id))
	require.Contains(t, c.swarmConcurrencyBlock(id), "limit 8 (adaptive).")
}

func TestSwarmConcurrencyCancelledIgnored(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	for range 3 {
		runFinished(t, id, fantasy.ToolResponse{}, context.Canceled)
	}
	require.Equal(t, 4, c.swarmWorkerLimit(id))
}

func TestSwarmConcurrencyFixedLimit(t *testing.T) {
	t.Parallel()
	limit, ok := fixedSwarmWorkers(config.SwarmOptions{})
	require.False(t, ok)
	require.Zero(t, limit)
	limit, ok = fixedSwarmWorkers(config.SwarmOptions{MaxWorkers: 20})
	require.True(t, ok)
	require.Equal(t, 8, limit)
	limit, ok = fixedSwarmWorkers(config.SwarmOptions{MaxWorkers: 1})
	require.True(t, ok)
	require.Equal(t, 1, limit)
}

func newFixedConcurrencySwarm(t *testing.T, maxWorkers int) (*coordinator, string) {
	t.Helper()
	c, id := newConcurrencySwarm(t)
	c.cfg = config.NewTestStore(&config.Config{
		Options: &config.Options{Swarm: config.SwarmOptions{MaxWorkers: maxWorkers}},
	})
	return c, id
}

func TestSwarmConcurrencyFixedIgnoresFailuresAndSuccesses(t *testing.T) {
	c, id := newFixedConcurrencySwarm(t, 3)
	runFinished(t, id, fantasy.ToolResponse{}, errors.New("429"))
	for range 3 {
		runFinished(t, id, fantasy.NewTextResponse("ok"), nil)
	}
	require.Equal(t, 3, c.swarmWorkerLimit(id))
	require.Equal(t, "Workers: 0 running, limit 3 (fixed).", c.swarmConcurrencyBlock(id))
}

func TestSwarmConcurrencyFixedClampsAndRefuses(t *testing.T) {
	c, id := newFixedConcurrencySwarm(t, 50)
	require.Equal(t, 8, c.swarmWorkerLimit(id))

	c, id = newFixedConcurrencySwarm(t, 1)
	require.Equal(t, 1, c.swarmWorkerLimit(id))
	_, err := sharedBackgroundRuns.startNamed(t.Context(), id, "w", func(ctx context.Context) (fantasy.ToolResponse, error) {
		<-ctx.Done()
		return fantasy.ToolResponse{}, ctx.Err()
	})
	require.NoError(t, err)
	t.Cleanup(func() { sharedBackgroundRuns.cancelSession(id) })
	require.Contains(t, c.swarmConcurrencyRefusal(t.Context(), id), "1 workers are running and the swarm's worker limit is 1")
}

func TestSwarmConcurrencyOtherFailureResetsStreak(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	ok := fantasy.NewTextResponse("ok")
	runFinished(t, id, ok, nil)
	runFinished(t, id, ok, nil)
	runFinished(t, id, fantasy.ToolResponse{}, errors.New("compile error"))
	runFinished(t, id, ok, nil)
	runFinished(t, id, ok, nil)
	require.Equal(t, 4, c.swarmWorkerLimit(id))
	runFinished(t, id, ok, nil)
	require.Equal(t, 5, c.swarmWorkerLimit(id))
}

func TestSwarmConcurrencyRaiseClearsLoweredNote(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	runFinished(t, id, fantasy.ToolResponse{}, errors.New("rate limit"))
	require.Contains(t, c.swarmConcurrencyBlock(id), "Lowered")
	for range 3 {
		runFinished(t, id, fantasy.NewTextResponse("ok"), nil)
	}
	require.Equal(t, 4, c.swarmWorkerLimit(id))
	require.Equal(t, "Workers: 0 running, limit 4 (adaptive).", c.swarmConcurrencyBlock(id))
}

func TestSwarmConcurrencyRefusalBelowLimitAndNonSwarm(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	_, err := sharedBackgroundRuns.startNamed(t.Context(), id, "w", func(ctx context.Context) (fantasy.ToolResponse, error) {
		<-ctx.Done()
		return fantasy.ToolResponse{}, ctx.Err()
	})
	require.NoError(t, err)
	t.Cleanup(func() { sharedBackgroundRuns.cancelSession(id) })
	require.Empty(t, c.swarmConcurrencyRefusal(t.Context(), id))
	require.Equal(t, "Workers: 1 running, limit 4 (adaptive).", c.swarmConcurrencyBlock(id))

	var nilC *coordinator
	require.Empty(t, nilC.swarmConcurrencyRefusal(t.Context(), id))
	require.Zero(t, nilC.swarmWorkerLimit(id))
	require.Empty(t, c.swarmConcurrencyBlock("other-"+id))
}

func TestSwarmConcurrencyRefusalAndBlock(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	for range 4 {
		_, err := sharedBackgroundRuns.startNamed(t.Context(), id, "w", func(ctx context.Context) (fantasy.ToolResponse, error) {
			<-ctx.Done()
			return fantasy.ToolResponse{}, ctx.Err()
		})
		require.NoError(t, err)
	}
	t.Cleanup(func() { sharedBackgroundRuns.cancelSession(id) })

	require.Equal(t, "4 workers are running and the swarm's worker limit is 4 right now (adapts to rate limits). Collect one with agent_result wait=true, then start the next assignment.",
		c.swarmConcurrencyRefusal(t.Context(), id))
	require.Equal(t, "Workers: 4 running, limit 4 (adaptive).", c.swarmConcurrencyBlock(id))
}

func TestSwarmConcurrencyNewSwarmStartsFresh(t *testing.T) {
	c, id := newConcurrencySwarm(t)
	runFinished(t, id, fantasy.ToolResponse{}, errors.New("rate limit"))
	require.Equal(t, 3, c.swarmWorkerLimit(id))

	// A new swarm run on the same session has a different start time.
	run, ok := c.swarmRunFor(id)
	require.True(t, ok)
	run.mu.Lock()
	run.startedAt = run.startedAt.Add(time.Hour)
	run.mu.Unlock()
	require.Equal(t, 4, c.swarmWorkerLimit(id))
}

func TestSwarmFallbackNoteMarksPressure(t *testing.T) {
	t.Parallel()

	text := fantasy.NewTextResponse("Retried on openai/gpt-5 after rate limit exceeded.\nthe answer")
	require.Equal(t, "Retried on openai/gpt-5 after rate limit exceeded.", swarmFallbackNote(text))
	require.Equal(t, outcomePressure, classifyRun(&backgroundRun{response: text}))

	structured := fantasy.WithResponseMetadata(fantasy.NewTextResponse(`{"status":"done"}`), AgentResponseMetadata{Fallback: "Retried on x after 429 Too Many Requests."})
	require.Equal(t, outcomePressure, classifyRun(&backgroundRun{response: structured}))

	otherFallback := fantasy.NewTextResponse("Retried on x after model not supported.\nok")
	require.Equal(t, outcomeSuccess, classifyRun(&backgroundRun{response: otherFallback}))
	require.Equal(t, outcomeSuccess, classifyRun(&backgroundRun{response: fantasy.NewTextResponse("plain answer")}))
}
