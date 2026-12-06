package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
)

// Dependency-driven scheduling of swarm assignments. The coordinator plans
// with the todos tool (id, depends_on); each step this lists the pending
// items whose dependencies are all completed.

const (
	swarmUnblockedMax      = 6
	swarmUnblockedWidth    = 100
	swarmUnblockedRepeatAt = 3
	// swarmUnblockedMaxSessions bounds how many sessions are tracked.
	swarmUnblockedMaxSessions = 256
)

// swarmUnblockedState remembers, per session, which items were already
// listed and at which call, so a line is not repeated every step.
type swarmUnblockedState struct {
	mu    sync.Mutex
	calls map[string]int            // Per session call counter.
	shown map[string]map[string]int // Session -> item key -> call number.
}

var swarmUnblockedTracker = &swarmUnblockedState{
	calls: map[string]int{},
	shown: map[string]map[string]int{},
}

// swarmUnblockedBlock lists assignments whose dependencies are now done, or "".
func (c *coordinator) swarmUnblockedBlock(ctx context.Context, sessionID string) string {
	if c == nil || c.sessions == nil || sessionID == "" || !c.isSwarmSession(sessionID) {
		return ""
	}
	sess, err := c.sessions.Get(ctx, sessionID)
	if err != nil {
		return ""
	}
	return swarmUnblockedTracker.render(sessionID, sess.Todos)
}

// swarmReadyTodos returns pending todos whose dependencies are all completed.
// A list that uses no dependencies at all yields nothing, so a flat plan
// stays quiet.
func swarmReadyTodos(todos []session.Todo) []session.Todo {
	hasDeps := false
	status := map[string]session.TodoStatus{}
	for _, t := range todos {
		if len(t.DependsOn) > 0 {
			hasDeps = true
		}
		if t.ID != "" {
			status[t.ID] = t.Status
		}
	}
	if !hasDeps {
		return nil
	}
	var ready []session.Todo
	for _, t := range todos {
		if t.Status != session.TodoStatusPending {
			continue
		}
		ok := true
		for _, dep := range t.DependsOn {
			if s, known := status[dep]; !known || s != session.TodoStatusCompleted {
				ok = false
				break
			}
		}
		if ok {
			ready = append(ready, t)
		}
	}
	return ready
}

func (s *swarmUnblockedState) render(sessionID string, todos []session.Todo) string {
	ready := swarmReadyTodos(todos)
	s.mu.Lock()
	defer s.mu.Unlock()
	// Bound memory for long-lived processes that run many swarms: forget the
	// other sessions' bookkeeping, which only costs one repeated line.
	if _, known := s.calls[sessionID]; !known && len(s.calls) >= swarmUnblockedMaxSessions {
		clear(s.calls)
		clear(s.shown)
	}
	s.calls[sessionID]++
	call := s.calls[sessionID]
	shown := s.shown[sessionID]
	if shown == nil {
		shown = map[string]int{}
		s.shown[sessionID] = shown
	}
	current := map[string]bool{}
	var items []string
	for _, t := range ready {
		key := t.ID
		if key == "" {
			key = t.Content
		}
		current[key] = true
		if last, ok := shown[key]; ok && call-last < swarmUnblockedRepeatAt {
			continue
		}
		if len(items) >= swarmUnblockedMax {
			continue
		}
		shown[key] = call
		items = append(items, truncateRunes(swarmTodoLabel(t), swarmUnblockedWidth))
	}
	// Forget items that are no longer ready so a reopened one is listed again.
	for key := range shown {
		if !current[key] {
			delete(shown, key)
		}
	}
	if len(items) == 0 {
		return ""
	}
	return fmt.Sprintf("Ready to start now (dependencies done): %s. Start them in parallel within the worker limit.", strings.Join(items, "; "))
}

func swarmTodoLabel(t session.Todo) string {
	label := strings.Join(strings.Fields(t.Content), " ")
	if t.ID != "" {
		return t.ID + ": " + label
	}
	return label
}
