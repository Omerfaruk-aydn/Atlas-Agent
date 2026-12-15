package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agentstate"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
)

//go:embed templates/swarm.md
var swarmProtocol string

// swarmStateNamespace is the agentstate namespace holding per-session swarm
// records so active swarms survive process restarts.
const swarmStateNamespace = "swarms"

// maxSwarmBoardMessages caps how many recent board messages SwarmStatus returns.
const maxSwarmBoardMessages = 50

// Sentinel errors returned by per-worker swarm control and owner messaging.
var (
	ErrSwarmWorkerNotFound = errors.New("swarm worker not found")
	ErrSwarmWorkerFinished = errors.New("swarm worker already finished")
	ErrSwarmNotActive      = errors.New("no active swarm for session")
	ErrSwarmInvalidInput   = errors.New("invalid swarm control input")
)

// SwarmController extends Coordinator with per-worker stop, owner board
// messaging, and active swarm listing.
type SwarmController interface {
	StopSwarmWorker(ctx context.Context, sessionID, workerID string) error
	SendSwarmMessage(ctx context.Context, sessionID, text string) error
	ActiveSwarms() []proto.ActiveSwarm
}

// swarmRecord is the persisted form of a session's swarm state.
type swarmRecord struct {
	Task      string `json:"task"`
	StartedAt int64  `json:"started_at"`
	Stopped   bool   `json:"stopped"`
	UpdatedAt int64  `json:"updated_at"`
}

// swarmRun holds the live in-memory state for one session's swarm.
type swarmRun struct {
	mu        sync.Mutex
	task      string
	startedAt time.Time
	stopped   bool
}

func (s *swarmRun) snapshot() (task string, startedAt time.Time, stopped bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.task, s.startedAt, s.stopped
}

// swarmRunFor returns the session's in-memory swarm run, if any.
func (c *coordinator) swarmRunFor(sessionID string) (*swarmRun, bool) {
	if c == nil || c.swarms == nil {
		return nil, false
	}
	return c.swarms.Get(sessionID)
}

// resumeSwarmRun returns the session's active swarm run, checking agentstate
// when it is not yet in memory (for example after a restart).
func (c *coordinator) resumeSwarmRun(ctx context.Context, sessionID string) (*swarmRun, bool) {
	if run, ok := c.swarmRunFor(sessionID); ok {
		_, _, stopped := run.snapshot()
		if stopped {
			return nil, false
		}
		return run, true
	}
	if c == nil || c.swarms == nil {
		return nil, false
	}
	store := c.stateStore()
	if store == nil {
		return nil, false
	}
	var saved swarmRecord
	rev, err := store.Get(ctx, swarmStateNamespace, sessionID, &saved)
	if err != nil {
		slog.Warn("Failed to restore swarm state", "session_id", sessionID, "error", err)
		return nil, false
	}
	if rev == 0 || saved.Stopped || strings.TrimSpace(saved.Task) == "" {
		return nil, false
	}
	startedAt := time.Unix(saved.StartedAt, 0).UTC()
	if saved.StartedAt == 0 {
		startedAt = time.Now().UTC()
	}
	run := &swarmRun{
		task:      saved.Task,
		startedAt: startedAt,
	}
	c.swarms.Set(sessionID, run)
	return run, true
}

// isSwarmSession reports whether sessionID currently has an active swarm.
func (c *coordinator) isSwarmSession(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	_, ok := c.resumeSwarmRun(context.Background(), sessionID)
	return ok
}

// swarmTask returns the active swarm task for sessionID, if any.
func (c *coordinator) swarmTask(sessionID string) (string, bool) {
	run, ok := c.resumeSwarmRun(context.Background(), sessionID)
	if !ok {
		return "", false
	}
	task, _, stopped := run.snapshot()
	if stopped || task == "" {
		return "", false
	}
	return task, true
}

// hasActiveSwarm reports whether any session currently has an active swarm.
func (c *coordinator) hasActiveSwarm() bool {
	if c == nil || c.swarms == nil {
		return false
	}
	active := false
	for _, run := range c.swarms.Seq2() {
		_, _, stopped := run.snapshot()
		if !stopped {
			active = true
			break
		}
	}
	if active {
		return true
	}
	store := c.stateStore()
	if store == nil {
		return false
	}
	records, err := store.List(context.Background(), swarmStateNamespace)
	if err != nil {
		return false
	}
	for _, rec := range records {
		var saved swarmRecord
		if err := json.Unmarshal(rec.Payload, &saved); err == nil && !saved.Stopped && strings.TrimSpace(saved.Task) != "" {
			return true
		}
	}
	return false
}

// StartSwarm activates swarm mode for sessionID with task, registers the team
// board tools on the coder agent, and starts the coordinator turn
// asynchronously so callers return immediately while the turn streams.
func (c *coordinator) StartSwarm(ctx context.Context, sessionID, task string) error {
	return c.startSwarm(ctx, sessionID, task, false)
}

// startSwarmFromTool activates swarm mode from inside a running tool call.
// Unlike user-initiated StartSwarm, it allows starting while the session's
// current turn is still active; RunAccepted then queues the swarm prompt on
// the session so it begins automatically as soon as the active turn ends.
func (c *coordinator) startSwarmFromTool(ctx context.Context, sessionID, task string) error {
	return c.startSwarm(ctx, sessionID, task, true)
}

// StartSwarmFromTool is the exported tool-facing entry point for launching a
// swarm from inside a running tool call. It lets swarm_control depend on the
// SwarmLocalController interface without exposing the unexported starter.
func (c *coordinator) StartSwarmFromTool(ctx context.Context, sessionID, task string) error {
	return c.startSwarmFromTool(ctx, sessionID, task)
}

func (c *coordinator) startSwarm(ctx context.Context, sessionID, task string, allowDuringTurn bool) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("session id is required")
	}
	task = strings.TrimSpace(task)
	if task == "" {
		return errors.New("a swarm task is required")
	}
	if c.swarms == nil {
		return errors.New("this coordinator cannot run swarms")
	}
	if !allowDuringTurn && c.currentAgent != nil && c.IsSessionBusy(sessionID) {
		return errors.New("stop the active turn before starting a swarm")
	}

	now := time.Now().UTC()
	if store := c.stateStore(); store != nil {
		if err := agentstate.Update[swarmRecord](ctx, store, swarmStateNamespace, sessionID, func(rec *swarmRecord) error {
			*rec = swarmRecord{
				Task:      task,
				StartedAt: now.Unix(),
				Stopped:   false,
				UpdatedAt: now.Unix(),
			}
			return nil
		}); err != nil {
			return err
		}
	}

	c.swarms.Set(sessionID, &swarmRun{
		task:      task,
		startedAt: now,
	})
	if c.teams != nil {
		c.teams.NameIfUnset(sessionID, "lead")
	}
	c.refreshCoderTools(ctx)
	c.onSwarmStart(ctx, sessionID)

	if c.currentAgent != nil {
		accept := c.BeginAccepted(sessionID)
		runCtx := c.lifetime
		if runCtx == nil {
			runCtx = context.WithoutCancel(ctx)
		}
		go func() {
			defer accept.Close()
			if _, err := c.RunAccepted(runCtx, accept, sessionID, task); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("Swarm turn failed", "session_id", sessionID, "error", err)
				if c.notify != nil {
					c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
						SessionID: sessionID,
						Type:      notify.TypeAgentError,
						Message:   err.Error(),
					})
				}
			}
		}()
	}
	return nil
}

// StopSwarm marks sessionID's swarm inactive, persists the stopped state, and
// cancels any background workers still running for that session along with
// the coordinator turn of an active swarm. Safe to call when no swarm is
// active; then a regular turn is left running.
func (c *coordinator) StopSwarm(ctx context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	_, wasActive := c.resumeSwarmRun(ctx, sessionID)
	if store := c.stateStore(); store != nil {
		if err := agentstate.Update[swarmRecord](ctx, store, swarmStateNamespace, sessionID, func(rec *swarmRecord) error {
			rec.Stopped = true
			rec.UpdatedAt = time.Now().UTC().Unix()
			return nil
		}); err != nil {
			return err
		}
	}
	if run, ok := c.swarmRunFor(sessionID); ok {
		run.mu.Lock()
		run.stopped = true
		run.mu.Unlock()
		c.swarms.Del(sessionID)
	}
	c.onSwarmStop(sessionID)
	sharedBackgroundRuns.cancelSession(sessionID)
	// The coordinator turn belongs to the swarm too. Left running, it sees
	// its workers cancelled and starts new ones.
	if wasActive && c.currentAgent != nil && c.IsSessionBusy(sessionID) {
		c.Cancel(sessionID)
	}
	c.refreshCoderTools(ctx)
	return nil
}

// StopSwarmWorker cancels exactly one background worker belonging to sessionID
// and records "stopped by owner" so the lead sees the reason in agent_result
// and can reassign the work.
func (c *coordinator) StopSwarmWorker(_ context.Context, sessionID, workerID string) error {
	sessionID = strings.TrimSpace(sessionID)
	workerID = strings.TrimSpace(workerID)
	if sessionID == "" {
		return fmt.Errorf("%w: session id is required", ErrSwarmInvalidInput)
	}
	if workerID == "" {
		return fmt.Errorf("%w: worker id is required", ErrSwarmInvalidInput)
	}
	return sharedBackgroundRuns.cancelOne(sessionID, workerID, "stopped by owner")
}

// SendSwarmMessage posts an owner instruction to sessionID's team board
// addressed to the lead, waking the lead just like board mail does.
func (c *coordinator) SendSwarmMessage(ctx context.Context, sessionID, text string) error {
	sessionID = strings.TrimSpace(sessionID)
	text = strings.TrimSpace(text)
	if sessionID == "" {
		return fmt.Errorf("%w: session id is required", ErrSwarmInvalidInput)
	}
	if text == "" {
		return fmt.Errorf("%w: message text is required", ErrSwarmInvalidInput)
	}
	if c == nil || c.teams == nil {
		return errors.New("team board is not available")
	}
	if _, ok := c.resumeSwarmRun(ctx, sessionID); !ok {
		return ErrSwarmNotActive
	}
	teamID := c.teams.TeamFor(sessionID)
	leadName := c.teams.Name(sessionID)
	if leadName == "" {
		leadName = "lead"
	}
	mentions := teams.Mentions(text)
	if !slices.Contains(mentions, strings.ToLower(leadName)) && !slices.Contains(mentions, "all") {
		text = "@" + leadName + " " + text
	}
	c.teams.Send(teamID, "owner", text)
	return nil
}

// SwarmStatus builds the current swarm snapshot for sessionID, combining the
// swarm registry, team board members/messages/alerts, and background workers.
// All slices are non-nil so JSON serialization always emits [] rather than null.
func (c *coordinator) SwarmStatus(sessionID string) proto.SwarmStatus {
	status := proto.EmptySwarmStatus()
	if sessionID == "" {
		return status
	}
	if run, ok := c.resumeSwarmRun(context.Background(), sessionID); ok {
		task, startedAt, stopped := run.snapshot()
		if !stopped && task != "" {
			status.Active = true
			status.Task = task
			if !startedAt.IsZero() {
				status.StartedAt = startedAt.UTC().Format(time.RFC3339)
			}
		}
	}

	if c != nil && c.teams != nil {
		teamID := c.teams.TeamFor(sessionID)
		board := c.teams.Snapshot(teamID)
		for _, m := range board.Members {
			member := proto.SwarmMember{
				Name:  m.Name,
				State: string(m.State),
				Since: m.Since.UTC().Format(time.RFC3339),
			}
			if !m.LastPost.IsZero() {
				member.LastPost = m.LastPost.UTC().Format(time.RFC3339)
			}
			status.Members = append(status.Members, member)
		}
		msgs := board.Messages
		if len(msgs) > maxSwarmBoardMessages {
			msgs = msgs[len(msgs)-maxSwarmBoardMessages:]
		}
		for _, msg := range msgs {
			to := make([]string, len(msg.To))
			copy(to, msg.To)
			status.Messages = append(status.Messages, proto.SwarmMessage{
				Seq:  msg.Seq,
				Name: msg.Name,
				Text: msg.Text,
				Time: msg.Time.UTC().Format(time.RFC3339),
				To:   to,
			})
		}
		for _, alert := range teams.Diagnose(board) {
			status.Alerts = append(status.Alerts, alert.Text)
		}
	}

	status.Workers = sharedBackgroundRuns.workers(sessionID)
	c.decorateSwarmStatus(sessionID, &status)
	return status
}

// ActiveSwarms returns every session with an active swarm in this coordinator
// along with its current SwarmStatus snapshot, sorted by session ID.
func (c *coordinator) ActiveSwarms() []proto.ActiveSwarm {
	out := []proto.ActiveSwarm{}
	if c == nil || c.swarms == nil {
		return out
	}
	seen := map[string]bool{}
	for sid, run := range c.swarms.Seq2() {
		task, _, stopped := run.snapshot()
		if !stopped && strings.TrimSpace(task) != "" {
			seen[sid] = true
		}
	}
	if store := c.stateStore(); store != nil {
		if records, err := store.List(context.Background(), swarmStateNamespace); err == nil {
			for _, rec := range records {
				if seen[rec.Key] {
					continue
				}
				var saved swarmRecord
				if json.Unmarshal(rec.Payload, &saved) == nil && !saved.Stopped && strings.TrimSpace(saved.Task) != "" {
					if _, ok := c.resumeSwarmRun(context.Background(), rec.Key); ok {
						seen[rec.Key] = true
					}
				}
			}
		}
	}
	ids := make([]string, 0, len(seen))
	for sid := range seen {
		ids = append(ids, sid)
	}
	slices.Sort(ids)
	for _, sid := range ids {
		st := c.SwarmStatus(sid)
		if !st.Active {
			continue
		}
		out = append(out, proto.ActiveSwarm{
			SessionID: sid,
			Status:    st,
		})
	}
	return out
}

// refreshCoderTools rebuilds the coder agent's tool palette so team_send and
// team_read appear immediately when a swarm starts and disappear when the last
// swarm stops (unless otherwise enabled in config or session mode).
func (c *coordinator) refreshCoderTools(ctx context.Context) {
	if c == nil || c.currentAgent == nil || c.cfg == nil {
		return
	}
	cfg := c.cfg.Config()
	if cfg == nil {
		return
	}
	agentCfg, ok := cfg.Agents[config.AgentCoder]
	if !ok {
		return
	}
	rebuilt, err := c.buildTools(context.WithoutCancel(ctx), agentCfg, false)
	if err != nil {
		slog.Warn("Failed to refresh coder tools for swarm", "error", err)
		return
	}
	c.currentAgent.SetTools(rebuilt)
}
