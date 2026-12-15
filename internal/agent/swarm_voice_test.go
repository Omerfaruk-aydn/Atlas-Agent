package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/voice"
	"github.com/stretchr/testify/require"
)

func TestStopSwarmWorker_CancelsSingleWorkerAndSurfacesReason(t *testing.T) {
	t.Parallel()

	c := &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
	sid := "sess-stop-worker-" + t.Name()
	require.NoError(t, c.StartSwarm(t.Context(), sid, "refactor auth"))
	t.Cleanup(func() { _ = c.StopSwarm(context.Background(), sid) })

	w1Started := make(chan struct{})
	w2Started := make(chan struct{})
	w2Release := make(chan struct{})
	defer close(w2Release)

	w1ID, err := sharedBackgroundRuns.startNamed(t.Context(), sid, "auth tests", func(ctx context.Context) (fantasy.ToolResponse, error) {
		close(w1Started)
		<-ctx.Done()
		return fantasy.ToolResponse{}, ctx.Err()
	})
	require.NoError(t, err)
	sharedBackgroundRuns.setKind(w1ID, "author")

	w2ID, err := sharedBackgroundRuns.startNamed(t.Context(), sid, "api docs", func(ctx context.Context) (fantasy.ToolResponse, error) {
		close(w2Started)
		select {
		case <-w2Release:
			return fantasy.NewTextResponse("docs complete"), nil
		case <-ctx.Done():
			return fantasy.ToolResponse{}, ctx.Err()
		}
	})
	require.NoError(t, err)
	sharedBackgroundRuns.setKind(w2ID, "author")

	<-w1Started
	<-w2Started

	// Unknown worker ID returns ErrSwarmWorkerNotFound.
	err = c.StopSwarmWorker(t.Context(), sid, "agent-doesnotexist")
	require.ErrorIs(t, err, ErrSwarmWorkerNotFound)

	// Cancel only worker 1.
	require.NoError(t, c.StopSwarmWorker(t.Context(), sid, w1ID))

	// Wait for worker 1 to finish and verify lead sees "stopped by owner" in agent_result.
	resultTool := newAgentResultTool(sharedBackgroundRuns)
	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, sid)
	in, err := json.Marshal(AgentResultParams{ID: w1ID, Wait: true, WaitTimeout: 5})
	require.NoError(t, err)
	resp, err := resultTool.Run(ctx, fantasy.ToolCall{ID: "tc-1", Name: AgentResultToolName, Input: string(in)})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "stopped by owner")

	// Worker 2 must still be running.
	status := c.SwarmStatus(sid)
	var w1State, w2State string
	for _, w := range status.Workers {
		switch w.ID {
		case w1ID:
			w1State = w.State
		case w2ID:
			w2State = w.State
		}
	}
	require.Equal(t, "cancelled", w1State)
	require.Equal(t, "running", w2State)
}

func TestSendSwarmMessage_PostsToLeadAndWakes(t *testing.T) {
	t.Parallel()

	c := &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
	sid := "sess-send-msg-" + t.Name()

	// Inactive swarm is rejected.
	require.ErrorIs(t, c.SendSwarmMessage(t.Context(), sid, "focus on tests"), ErrSwarmNotActive)

	require.NoError(t, c.StartSwarm(t.Context(), sid, "ship billing"))
	t.Cleanup(func() { _ = c.StopSwarm(context.Background(), sid) })

	// Empty message is rejected.
	require.ErrorIs(t, c.SendSwarmMessage(t.Context(), sid, "   "), ErrSwarmInvalidInput)

	head := c.teams.Head(c.teams.TeamFor(sid))
	msgsBefore, bell := c.teams.AddressedSince(sid, head)
	require.Empty(t, msgsBefore)

	require.NoError(t, c.SendSwarmMessage(t.Context(), sid, "prioritize integration tests"))

	// Bell must close immediately, waking a parked lead.
	select {
	case <-bell:
	case <-time.After(2 * time.Second):
		t.Fatal("expected board mail bell to wake the lead")
	}

	msgsAfter, _ := c.teams.AddressedSince(sid, head)
	require.Len(t, msgsAfter, 1)
	require.Equal(t, "owner", msgsAfter[0].Name)
	require.Contains(t, msgsAfter[0].To, "lead")
	require.Contains(t, msgsAfter[0].Text, "@lead prioritize integration tests")
}

func TestResolveSwarmWorker_Speech(t *testing.T) {
	t.Parallel()

	workers := []proto.SwarmWorker{
		{ID: "agent-1111aaaa", Label: "auth middleware", State: "running", Kind: "author"},
		{ID: "agent-2222bbbb", Label: "billing tests", State: "running", Kind: "author"},
		{ID: "agent-3333cccc", Label: "verify billing tests", State: "running", Kind: "verifier"},
		{ID: "agent-4444dddd", Label: "auth tests", State: "running", Kind: "author"},
	}

	cases := []struct {
		name      string
		query     string
		wantID    string
		wantErr   error
		wantCount int
	}{
		{name: "exact id", query: "agent-2222bbbb", wantID: "agent-2222bbbb"},
		{name: "id prefix", query: "agent-3333", wantID: "agent-3333cccc"},
		{name: "turkish second worker", query: "ikinci işçi", wantID: "agent-2222bbbb"},
		{name: "turkish first verifier", query: "ilk doğrulayıcı", wantID: "agent-3333cccc"},
		{name: "turkish last worker", query: "son işçi", wantID: "agent-4444dddd"},
		{name: "turkish numbered dot", query: "3.", wantID: "agent-3333cccc"},
		{name: "english second", query: "the second worker", wantID: "agent-2222bbbb"},
		{name: "english 2nd", query: "2nd", wantID: "agent-2222bbbb"},
		{name: "english first author", query: "first author", wantID: "agent-1111aaaa"},
		{name: "english third author", query: "third author", wantID: "agent-4444dddd"},
		{name: "english last", query: "last worker", wantID: "agent-4444dddd"},
		{name: "fuzzy label unique", query: "the billing tests worker", wantID: "agent-2222bbbb"},
		{name: "fuzzy middleware", query: "middleware", wantID: "agent-1111aaaa"},
		{name: "ambiguous tests", query: "the tests worker", wantErr: ErrAmbiguousWorker, wantCount: 3},
		{name: "unknown worker", query: "database migration", wantErr: ErrSwarmWorkerNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, cands, err := ResolveSwarmWorker(workers, tc.query)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				if tc.wantCount > 0 {
					require.Len(t, cands, tc.wantCount)
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantID, got.ID)
		})
	}
}

func TestFormatSwarmStatusSpoken_Exact(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 2, 19, 15, 0, 0, time.UTC)
	target := ActiveSwarmTarget{
		WorkspaceID:   "ws-1",
		WorkspacePath: "/work/atlas",
		SessionID:     "sess-1",
		Status: proto.SwarmStatus{
			Active:    true,
			Task:      "implement voice swarm control",
			StartedAt: now.Add(-12 * time.Minute).Format(time.RFC3339),
			Workers: []proto.SwarmWorker{
				{ID: "agent-1", Label: "backend", State: "running", Kind: "author"},
				{ID: "agent-2", Label: "tests", State: "running", Kind: "author"},
				{ID: "agent-3", Label: "verify", State: "done", Kind: "verifier", Verdict: "changes_required"},
			},
			Budget: &proto.SwarmBudget{
				SpentUSD: 1.60,
				LimitUSD: 2.00,
				Warning:  true,
			},
			Messages: []proto.SwarmMessage{
				{Seq: 1, Name: "lead", Text: "old message"},
				{Seq: 2, Name: "backend", Text: "API endpoints ready"},
				{Seq: 3, Name: "verify", Text: "needs unit tests"},
			},
			Alerts: []string{"worker tests quiet for 3m"},
		},
	}

	got := FormatSwarmStatusSpoken(target, now)
	want := "Swarm in atlas on implement voice swarm control, running for 12 minutes. " +
		"Workers: 2 running authors, 1 done verifier. " +
		"Verifier verdict: changes required. " +
		"Budget: $1.60 of $2.00 spent. Budget warning. " +
		"Recent board messages: backend said API endpoints ready; verify said needs unit tests. " +
		"Alerts: worker tests quiet for 3m."
	require.Equal(t, want, got)
}

type fakeSwarmRemote struct {
	mu         sync.Mutex
	workspaces []proto.Workspace
	swarms     map[string][]proto.ActiveSwarm // wsID -> active swarms

	stoppedWorkers []string
	stoppedSwarms  []string
	sentMessages   []string
	listErr        error
}

func (f *fakeSwarmRemote) ListWorkspaces(context.Context) ([]proto.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.workspaces, nil
}

func (f *fakeSwarmRemote) ListActiveSwarms(_ context.Context, wsID string) ([]proto.ActiveSwarm, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.swarms[wsID], nil
}

func (f *fakeSwarmRemote) StopSwarm(_ context.Context, wsID, sid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stoppedSwarms = append(f.stoppedSwarms, wsID+":"+sid)
	return nil
}

func (f *fakeSwarmRemote) StopSwarmWorker(_ context.Context, wsID, sid, wid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stoppedWorkers = append(f.stoppedWorkers, wsID+":"+sid+":"+wid)
	return nil
}

func (f *fakeSwarmRemote) SendSwarmMessage(_ context.Context, wsID, sid, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sentMessages = append(f.sentMessages, wsID+":"+sid+":"+text)
	return nil
}

func TestActiveSwarms_TwoSessionsOneActive(t *testing.T) {
	t.Parallel()

	c := &coordinator{
		swarms: csync.NewMap[string, *swarmRun](),
		teams:  teams.NewRegistry(),
	}
	sidActive := "sess-active-" + t.Name()
	sidStopped := "sess-stopped-" + t.Name()
	require.NoError(t, c.StartSwarm(t.Context(), sidActive, "active task"))
	require.NoError(t, c.StartSwarm(t.Context(), sidStopped, "stopped task"))
	require.NoError(t, c.StopSwarm(t.Context(), sidStopped))
	t.Cleanup(func() { _ = c.StopSwarm(context.Background(), sidActive) })

	got := c.ActiveSwarms()
	require.Len(t, got, 1)
	require.Equal(t, sidActive, got[0].SessionID)
	require.True(t, got[0].Status.Active)
	require.Equal(t, "active task", got[0].Status.Task)
}

func TestBuildTools_AlwaysIncludesSwarmControl(t *testing.T) {
	t.Parallel()

	build := func(t *testing.T, enabled bool) []string {
		t.Helper()
		dir := t.TempDir()
		voiceBlock := ""
		if enabled {
			voiceBlock = `,"tools":{"voice_calls":{"enabled":true}}`
		}
		atlasJSON := `{"options":{"disable_default_providers":true,"disable_provider_auto_update":true},"providers":{"mock":{"id":"mock","name":"Mock","type":"openai","base_url":"http://127.0.0.1","api_key":"test","models":[{"id":"m1","name":"m1"}]}}` + voiceBlock + `}`
		require.NoError(t, os.WriteFile(filepath.Join(dir, "atlas.json"), []byte(atlasJSON), 0o644))
		cfg, err := config.Init(dir, "", false)
		require.NoError(t, err)
		cfg.SetupAgents()
		c := &coordinator{
			cfg:         cfg,
			permissions: permission.NewPermissionService(dir, true, nil),
		}
		built, err := c.buildTools(t.Context(), cfg.Config().Agents[config.AgentCoder], false)
		require.NoError(t, err)
		names := make([]string, 0, len(built))
		for _, tool := range built {
			names = append(names, tool.Info().Name)
		}
		return names
	}

	// swarm_control is part of every text session: the model enters and
	// leaves swarm mode itself, independent of voice calls.
	require.Contains(t, build(t, true), SwarmControlToolName)
	require.Contains(t, build(t, false), SwarmControlToolName)
}

func TestBuildTools_SwarmPolicyOffHidesControl(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	atlasJSON := `{"options":{"disable_default_providers":true,"disable_provider_auto_update":true},"providers":{"mock":{"id":"mock","name":"Mock","type":"openai","base_url":"http://127.0.0.1","api_key":"test","models":[{"id":"m1","name":"m1"}]}},"tools":{"swarm":{"mode":"off"}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atlas.json"), []byte(atlasJSON), 0o644))
	cfg, err := config.Init(dir, "", false)
	require.NoError(t, err)
	cfg.SetupAgents()
	c := &coordinator{
		cfg:         cfg,
		permissions: permission.NewPermissionService(dir, true, nil),
	}
	built, err := c.buildTools(t.Context(), cfg.Config().Agents[config.AgentCoder], false)
	require.NoError(t, err)
	for _, tool := range built {
		require.NotEqual(t, SwarmControlToolName, tool.Info().Name)
	}
}

func TestSwarmControlTool_LocalStartAndStop(t *testing.T) {
	t.Parallel()

	local := &stubLocalSwarmController{}
	tool := NewSwarmControlToolWithRemote(nil, nil, nil, WithLocalSwarmController(local))

	resp, err := tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"start"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "non-empty task")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"start","task":"sweep every module"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "queued")
	require.Equal(t, "sweep every module", local.startedTask)

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"stop_swarm"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "Stopped")
	require.True(t, local.stopped)
}

type stubLocalSwarmController struct {
	startedTask string
	stopped     bool
}

func (s *stubLocalSwarmController) StartSwarmFromTool(_ context.Context, _, task string) error {
	s.startedTask = task
	return nil
}

func (s *stubLocalSwarmController) StopSwarm(_ context.Context, _ string) error {
	s.stopped = true
	return nil
}

func TestSwarmControlTool_DiscoveryAndActions(t *testing.T) {
	t.Parallel()

	now := func() time.Time { return time.Date(2026, 12, 2, 19, 30, 0, 0, time.UTC) }

	t.Run("zero active swarms", func(t *testing.T) {
		t.Parallel()
		remote := &fakeSwarmRemote{
			workspaces: []proto.Workspace{{ID: "ws-1", Path: "/work/empty"}},
			swarms:     map[string][]proto.ActiveSwarm{},
		}
		tool := NewSwarmControlToolWithRemote(remote, nil, now)
		resp, err := tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"status"}`})
		require.NoError(t, err)
		require.False(t, resp.IsError)
		require.Equal(t, "There are no active swarms right now.", resp.Content)
	})

	t.Run("single active swarm status and mutations with voice policy", func(t *testing.T) {
		t.Parallel()
		remote := &fakeSwarmRemote{
			workspaces: []proto.Workspace{{ID: "ws-1", Path: "/work/atlas"}},
			swarms: map[string][]proto.ActiveSwarm{
				"ws-1": {{
					SessionID: "s-1",
					Status: proto.SwarmStatus{
						Active:    true,
						Task:      "add billing",
						StartedAt: now().Add(-5 * time.Minute).Format(time.RFC3339),
						Workers: []proto.SwarmWorker{
							{ID: "agent-1", Label: "schema", State: "running", Kind: "author"},
							{ID: "agent-2", Label: "unit tests", State: "running", Kind: "author"},
						},
					},
				}},
			},
		}
		tool := tools.WithVoicePolicy(NewSwarmControlToolWithRemote(remote, nil, now))

		// Voice turn: status runs without confirmation; mutations require confirmation.
		confirmed := false
		var confirmPrompt string
		turn := &voice.Turn{
			CallID: "call-1",
			TurnID: "t-1",
			Policy: voice.NewToolPolicy(voice.ToolPolicyConfig{}, VoiceReadOnlyTool),
			Confirm: func(_ context.Context, req voice.ConfirmRequest) (bool, error) {
				confirmPrompt = req.Summary
				return confirmed, nil
			},
		}
		vctx := voice.WithTurn(t.Context(), turn)

		// Read-only status succeeds without asking confirmation.
		resp, err := tool.Run(vctx, fantasy.ToolCall{ID: "c1", Name: SwarmControlToolName, Input: `{"action":"status"}`})
		require.NoError(t, err)
		require.False(t, resp.IsError)
		require.Empty(t, confirmPrompt)
		require.Contains(t, resp.Content, "Swarm in atlas on add billing")

		// Declined stop_worker does not call remote.
		resp, err = tool.Run(vctx, fantasy.ToolCall{ID: "c2", Name: SwarmControlToolName, Input: `{"action":"stop_worker","worker":"ikinci işçi"}`})
		require.NoError(t, err)
		require.True(t, resp.IsError)
		require.Contains(t, confirmPrompt, "stop_worker")
		require.Empty(t, remote.stoppedWorkers)

		// Confirmed stop_worker cancels worker 2.
		confirmed = true
		resp, err = tool.Run(vctx, fantasy.ToolCall{ID: "c3", Name: SwarmControlToolName, Input: `{"action":"stop_worker","worker":"ikinci işçi"}`})
		require.NoError(t, err)
		require.False(t, resp.IsError)
		require.Equal(t, []string{"ws-1:s-1:agent-2"}, remote.stoppedWorkers)

		// Confirmed message posts to lead.
		resp, err = tool.Run(vctx, fantasy.ToolCall{ID: "c4", Name: SwarmControlToolName, Input: `{"action":"message","message":"skip snapshots"}`})
		require.NoError(t, err)
		require.False(t, resp.IsError)
		require.Equal(t, []string{"ws-1:s-1:skip snapshots"}, remote.sentMessages)

		// Confirmed stop_swarm stops the swarm.
		resp, err = tool.Run(vctx, fantasy.ToolCall{ID: "c5", Name: SwarmControlToolName, Input: `{"action":"stop_swarm"}`})
		require.NoError(t, err)
		require.False(t, resp.IsError)
		require.Equal(t, []string{"ws-1:s-1"}, remote.stoppedSwarms)
	})

	t.Run("multiple workspaces asks back when unspecified", func(t *testing.T) {
		t.Parallel()
		remote := &fakeSwarmRemote{
			workspaces: []proto.Workspace{
				{ID: "ws-1", Path: "/work/alpha"},
				{ID: "ws-2", Path: "/work/beta"},
			},
			swarms: map[string][]proto.ActiveSwarm{
				"ws-1": {{SessionID: "s-1", Status: proto.SwarmStatus{Active: true, Task: "fix login"}}},
				"ws-2": {{SessionID: "s-2", Status: proto.SwarmStatus{Active: true, Task: "add search"}}},
			},
		}
		tool := NewSwarmControlToolWithRemote(remote, nil, now)

		// List shows both.
		resp, err := tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"list"}`})
		require.NoError(t, err)
		require.Contains(t, resp.Content, "Active swarms (2)")
		require.Contains(t, resp.Content, "alpha")
		require.Contains(t, resp.Content, "beta")

		// Status without workspace asks back.
		resp, err = tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"status"}`})
		require.NoError(t, err)
		require.Contains(t, resp.Content, "Which workspace do you mean?")

		// Status with workspace hint resolves cleanly.
		resp, err = tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"status","workspace":"beta"}`})
		require.NoError(t, err)
		require.Contains(t, resp.Content, "Swarm in beta on add search")
	})

	t.Run("unreachable server returns clear error", func(t *testing.T) {
		t.Parallel()
		remote := &fakeSwarmRemote{listErr: errors.New("connection refused")}
		tool := NewSwarmControlToolWithRemote(remote, nil, now)
		resp, err := tool.Run(t.Context(), fantasy.ToolCall{Name: SwarmControlToolName, Input: `{"action":"list"}`})
		require.NoError(t, err)
		require.True(t, resp.IsError)
		require.Contains(t, resp.Content, "Could not reach")
	})
}
