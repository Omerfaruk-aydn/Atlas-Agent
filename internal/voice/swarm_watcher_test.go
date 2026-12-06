package voice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestToolPolicy_SwarmControlClassification(t *testing.T) {
	t.Parallel()

	p := NewToolPolicy(ToolPolicyConfig{}, func(name string) bool { return name == "view" })

	// Read-only actions run without confirmation.
	require.Equal(t, ToolAllow, p.DecideCall("swarm_control", `{"action":"status"}`))
	require.Equal(t, ToolAllow, p.DecideCall("swarm_control", `{"action":"list"}`))

	// State-changing actions require spoken confirmation.
	require.Equal(t, ToolConfirm, p.DecideCall("swarm_control", `{"action":"stop_worker","worker":"2"}`))
	require.Equal(t, ToolConfirm, p.DecideCall("swarm_control", `{"action":"stop_swarm"}`))
	require.Equal(t, ToolConfirm, p.DecideCall("swarm_control", `{"action":"message","message":"pause"}`))

	// Explicit block overrides even read-only actions.
	blocked := NewToolPolicy(ToolPolicyConfig{Block: []string{"swarm_control"}}, nil)
	require.Equal(t, ToolBlock, blocked.DecideCall("swarm_control", `{"action":"status"}`))

	// Spoken confirmation summary includes action and target.
	summary := SummarizeToolCall("swarm_control", `{"action":"stop_worker","worker":"ikinci işçi"}`)
	require.Contains(t, summary, "action stop_worker")
	require.Contains(t, summary, "worker ikinci işçi")
}

func TestAdvanceSwarm_TransitionsAndDedup(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 2, 19, 0, 0, 0, time.UTC)
	base := SwarmSnapshot{
		WorkspaceID:   "ws-1",
		WorkspaceName: "atlas",
		SessionID:     "s-1",
		Active:        true,
		Task:          "ship feature",
		StartedAt:     "2026-12-02T18:50:00Z",
		Workers:       []SwarmWorkerInfo{{ID: "a1", Label: "api", State: "running", Kind: "author"}},
	}

	// Initial poll while healthy emits no events.
	st, evs := AdvanceSwarm(SwarmWatchState{Key: base.Key()}, &base, now)
	require.Empty(t, evs)
	require.True(t, st.Active)

	// Budget warning + stalled alert emit once.
	warnSnap := base
	warnSnap.Budget = &SwarmBudgetInfo{SpentUSD: 4.10, LimitUSD: 5.00, Warning: true}
	warnSnap.Alerts = []string{"worker api stalled"}
	st, evs = AdvanceSwarm(st, &warnSnap, now.Add(time.Minute))
	require.Len(t, evs, 2)
	require.Equal(t, SwarmEventBudgetWarning, evs[0].Kind)
	require.Equal(t, SwarmEventStalled, evs[1].Kind)

	// Repeating the same state emits nothing (dedup).
	st, evs = AdvanceSwarm(st, &warnSnap, now.Add(2*time.Minute))
	require.Empty(t, evs)

	// Budget exhausted emits once.
	exSnap := warnSnap
	exSnap.Budget = &SwarmBudgetInfo{SpentUSD: 5.00, LimitUSD: 5.00, Warning: true, Exhausted: true}
	st, evs = AdvanceSwarm(st, &exSnap, now.Add(3*time.Minute))
	require.Len(t, evs, 1)
	require.Equal(t, SwarmEventBudgetExhausted, evs[0].Kind)

	// Transition to inactive with a failed worker emits failed.
	failSnap := base
	failSnap.Active = false
	failSnap.Workers = []SwarmWorkerInfo{{ID: "a1", Label: "api", State: "failed", Kind: "author"}}
	st, evs = AdvanceSwarm(st, &failSnap, now.Add(4*time.Minute))
	require.Len(t, evs, 1)
	require.Equal(t, SwarmEventFailed, evs[0].Kind)
	require.False(t, st.Active)

	// New swarm run on same session (new StartedAt) that disappears without
	// [done] or passing verifier emits "stopped" (not "done").
	run2 := base
	run2.StartedAt = "2026-12-02T19:10:00Z"
	st, evs = AdvanceSwarm(st, &run2, now.Add(10*time.Minute))
	require.Empty(t, evs)
	st, evs = AdvanceSwarm(st, nil, now.Add(15*time.Minute))
	require.Len(t, evs, 1)
	require.Equal(t, SwarmEventStopped, evs[0].Kind)

	// New swarm run that disappears after lead posted [done] emits "done".
	run3 := base
	run3.StartedAt = "2026-12-02T19:20:00Z"
	st, evs = AdvanceSwarm(st, &run3, now.Add(20*time.Minute))
	require.Empty(t, evs)
	doneSnap := run3
	doneSnap.Active = false
	doneSnap.HasDoneMessage = true
	st, evs = AdvanceSwarm(st, &doneSnap, now.Add(25*time.Minute))
	require.Len(t, evs, 1)
	require.Equal(t, SwarmEventDone, evs[0].Kind)

	// New swarm run that disappears after completion gate passed (author done +
	// verifier passed) emits "done".
	run4 := base
	run4.StartedAt = "2026-12-02T19:30:00Z"
	st, evs = AdvanceSwarm(st, &run4, now.Add(30*time.Minute))
	require.Empty(t, evs)
	verifiedSnap := run4
	verifiedSnap.Active = false
	verifiedSnap.Workers = []SwarmWorkerInfo{
		{ID: "a1", Label: "api", State: "done", Kind: "author"},
		{ID: "v1", Label: "verify", State: "done", Kind: "verifier", Verdict: "pass"},
	}
	_, evs = AdvanceSwarm(st, &verifiedSnap, now.Add(35*time.Minute))
	require.Len(t, evs, 1)
	require.Equal(t, SwarmEventDone, evs[0].Kind)
}

type flakySwarmLister struct {
	polls int
	failN int
}

func (f *flakySwarmLister) ListActiveSwarms(context.Context) ([]SwarmSnapshot, error) {
	f.polls++
	if f.polls <= f.failN {
		return nil, errors.New("connection refused")
	}
	return nil, nil
}

func TestSwarmWatcher_BackoffAndCleanStop(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	lister := &flakySwarmLister{failN: 4}
	w := NewSwarmWatcher(SwarmNotifyConfig{
		Enabled:           true,
		Events:            []string{SwarmEventDone},
		PollSeconds:       15,
		MaxBackoffSeconds: 60,
	}, NewMemoryStore(), lister, nil, nil)

	var delays []time.Duration
	w.sleep = func(ctx context.Context, d time.Duration) bool {
		delays = append(delays, d)
		if len(delays) >= 6 {
			cancel()
			return false
		}
		return ctx.Err() == nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher Run did not stop cleanly on context cancel")
	}

	// 4 failures back off 15s -> 30s -> 60s -> 60s (capped), then success resets to 15s.
	require.Equal(t, []time.Duration{
		15 * time.Second,
		30 * time.Second,
		60 * time.Second,
		60 * time.Second,
		15 * time.Second,
		15 * time.Second,
	}, delays)
}

type fakeSwarmLister struct {
	active []SwarmSnapshot
	final  map[string]SwarmSnapshot
}

func (f *fakeSwarmLister) ListActiveSwarms(context.Context) ([]SwarmSnapshot, error) {
	return f.active, nil
}

func (f *fakeSwarmLister) GetSwarm(_ context.Context, wsID, sid string) (SwarmSnapshot, error) {
	return f.final[wsID+":"+sid], nil
}

func TestSwarmWatcher_PersistsDedupAcrossRestart(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store, err := OpenStore(dir)
	require.NoError(t, err)

	cfg := SwarmNotifyConfig{
		Enabled: true,
		Events:  []string{SwarmEventDone, SwarmEventBudgetWarning},
	}
	snap := SwarmSnapshot{
		WorkspaceID:   "ws-1",
		WorkspaceName: "atlas",
		SessionID:     "s-1",
		Active:        true,
		Task:          "build api",
		StartedAt:     "2026-12-02T18:00:00Z",
		Budget:        &SwarmBudgetInfo{SpentUSD: 8.5, LimitUSD: 10.0, Warning: true},
	}
	lister := &fakeSwarmLister{active: []SwarmSnapshot{snap}}

	var received []SwarmEvent
	w := NewSwarmWatcher(cfg, store, lister, func(_ context.Context, ev SwarmEvent) {
		received = append(received, ev)
	}, nil)
	require.NoError(t, w.PollOnce(t.Context()))
	require.Len(t, received, 1)
	require.Equal(t, SwarmEventBudgetWarning, received[0].Kind)

	// Reopen store from disk (simulating voice service restart) and poll again.
	reloaded, err := OpenStore(dir)
	require.NoError(t, err)
	w2 := NewSwarmWatcher(cfg, reloaded, lister, func(_ context.Context, ev SwarmEvent) {
		received = append(received, ev)
	}, nil)
	require.NoError(t, w2.PollOnce(t.Context()))
	require.Len(t, received, 1, "dedup state must survive store reload")
}
