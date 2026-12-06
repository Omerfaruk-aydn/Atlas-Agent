package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

type todoSessions struct {
	session.Service
	todos []session.Todo
}

func (s *todoSessions) Get(_ context.Context, id string) (session.Session, error) {
	return session.Session{ID: id, Todos: s.todos}, nil
}

func newDepsSwarm(t *testing.T, todos []session.Todo) (*coordinator, *todoSessions, string) {
	t.Helper()
	id := "swarm-deps-" + t.Name()
	resetSwarmConcurrency(id)
	store := &todoSessions{todos: todos}
	c := &coordinator{
		swarms:   csync.NewMap[string, *swarmRun](),
		teams:    teams.NewRegistry(),
		sessions: store,
	}
	require.NoError(t, c.StartSwarm(t.Context(), id, "deps"))
	t.Cleanup(func() {
		resetSwarmConcurrency(id)
		swarmUnblockedTracker.mu.Lock()
		delete(swarmUnblockedTracker.calls, id)
		delete(swarmUnblockedTracker.shown, id)
		swarmUnblockedTracker.mu.Unlock()
	})
	return c, store, id
}

func TestSwarmDepsListsOnlyUnblockedItems(t *testing.T) {
	c, _, id := newDepsSwarm(t, []session.Todo{
		{ID: "api", Content: "Build API", Status: session.TodoStatusCompleted},
		{ID: "db", Content: "Build DB", Status: session.TodoStatusInProgress},
		{ID: "ui", Content: "Build UI", Status: session.TodoStatusPending, DependsOn: []string{"api"}},
		{ID: "e2e", Content: "E2E", Status: session.TodoStatusPending, DependsOn: []string{"api", "db"}},
		{ID: "docs", Content: "Docs", Status: session.TodoStatusCompleted, DependsOn: []string{"api"}},
	})
	got := c.swarmUnblockedBlock(t.Context(), id)
	require.Equal(t, "Ready to start now (dependencies done): ui: Build UI. Start them in parallel within the worker limit.", got)
}

func TestSwarmDepsDedupesAcrossCalls(t *testing.T) {
	c, store, id := newDepsSwarm(t, []session.Todo{
		{ID: "api", Content: "Build API", Status: session.TodoStatusCompleted},
		{ID: "ui", Content: "Build UI", Status: session.TodoStatusPending, DependsOn: []string{"api"}},
	})
	require.Contains(t, c.swarmUnblockedBlock(t.Context(), id), "ui")
	require.Empty(t, c.swarmUnblockedBlock(t.Context(), id))
	require.Empty(t, c.swarmUnblockedBlock(t.Context(), id))
	// Still pending after three steps: listed again.
	require.Contains(t, c.swarmUnblockedBlock(t.Context(), id), "ui")

	// A newly unblocked item is listed at once.
	store.todos = append(store.todos, session.Todo{ID: "cli", Content: "Build CLI", Status: session.TodoStatusPending, DependsOn: []string{"api"}})
	got := c.swarmUnblockedBlock(t.Context(), id)
	require.Contains(t, got, "cli:")
	require.NotContains(t, got, "ui:")
}

func TestSwarmDepsCapsAndTruncates(t *testing.T) {
	todos := []session.Todo{{ID: "root", Content: "Root", Status: session.TodoStatusCompleted}}
	for i := range 9 {
		todos = append(todos, session.Todo{ID: fmt.Sprintf("t%d", i), Content: strings.Repeat("x", 300), Status: session.TodoStatusPending, DependsOn: []string{"root"}})
	}
	c, _, id := newDepsSwarm(t, todos)
	got := c.swarmUnblockedBlock(t.Context(), id)
	body := strings.TrimSuffix(strings.TrimPrefix(got, "Ready to start now (dependencies done): "), ". Start them in parallel within the worker limit.")
	items := strings.Split(body, "; ")
	require.Len(t, items, 6)
	for _, item := range items {
		require.LessOrEqual(t, len([]rune(item)), 101)
	}
}

func TestSwarmDepsFlatListAndNonSwarmAreQuiet(t *testing.T) {
	c, _, id := newDepsSwarm(t, []session.Todo{{Content: "One", Status: session.TodoStatusPending}, {Content: "Two", Status: session.TodoStatusPending}})
	require.Empty(t, c.swarmUnblockedBlock(t.Context(), id))
	require.Empty(t, c.swarmUnblockedBlock(t.Context(), "not-a-swarm"))
	var nilCoordinator *coordinator
	require.Empty(t, nilCoordinator.swarmUnblockedBlock(t.Context(), id))
	require.Empty(t, (&coordinator{}).swarmUnblockedBlock(t.Context(), id))
}

func (s *todoSessions) ListByParent(context.Context, string) ([]session.Session, error) {
	return nil, nil
}
