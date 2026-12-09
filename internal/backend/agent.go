package backend

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/shell"
)

// SendMessage validates and accepts a prompt for the workspace's agent,
// then dispatches the run on a goroutine bound to the workspace context
// and returns immediately. It does not wait for the LLM turn to
// complete: the run's lifetime is owned by the workspace, not by the
// caller. Errors from the dispatched run reach observers through the
// agent event channels (a notify.TypeAgentError notification), not
// through this return value.
//
// SendMessage returns synchronously when the request cannot be accepted:
// ErrWorkspaceNotFound if the workspace is missing, ErrAgentNotInitialized
// if its coordinator is nil, the structural validation errors from
// agent.ValidateCall (ErrEmptyPrompt, ErrSessionMissing) when the prompt
// or session is missing, and ErrWorkspaceClosing if the workspace is
// being torn down.
func (b *Backend) SendMessage(workspaceID string, msg proto.AgentMessage) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator == nil {
		return ErrAgentNotInitialized
	}

	if err := agent.ValidateCall(agent.SessionAgentCall{
		SessionID:   msg.SessionID,
		Prompt:      msg.Prompt,
		Attachments: proto.AttachmentsToMessage(msg.Attachments),
	}); err != nil {
		return err
	}

	// A retry of a request whose acknowledgement was lost carries the same
	// RunID. Accept it without dispatching a second run.
	if msg.RunID != "" && !ws.claimRunID(msg.RunID, time.Now()) {
		return ErrRunAlreadyAccepted
	}

	accept := ws.AgentCoordinator.BeginAccepted(msg.SessionID)

	ws.runMu.Lock()
	if ws.closing {
		ws.runMu.Unlock()
		accept.Close()
		return ErrWorkspaceClosing
	}
	ws.runWG.Add(1)
	ws.runMu.Unlock()

	go b.runAgent(ws, msg, accept)
	return nil
}

// runAgent executes an accepted agent run for the workspace. It owns the
// accept reservation (releasing it on return) and the runWG ticket added
// by SendMessage. The run is bound to the workspace context so its
// lifetime is independent of any client's HTTP request.
//
// On a non-cancel error it surfaces the failure to observers via a
// notify.TypeAgentError notification (lossy, best-effort). That alone is
// not a reliable terminal signal: the agent-event fan-in uses lossy
// subscribers, so a `Atlas-Agent run` caller blocking on its RunID could hang
// if the event is dropped. To guarantee termination, when msg.RunID is
// non-empty and the coordinator did not already publish the run's
// authoritative terminal RunComplete (e.g. the error was returned before
// sessionAgent.Run executed, such as a readyWg or UpdateModels failure),
// runAgent emits an errored RunComplete on the must-deliver
// runCompletions broker so the waiter observes a deterministic terminal
// event. context.Canceled is expected (sessionAgent.Run already
// publishes the cancelled terminal marker) and produces no error
// terminal event.
//
// When msg.RunID is non-empty it is attached to the context via
// agent.WithRunID so the coordinator can stamp the terminal
// notify.RunComplete event with that correlator. A run-complete marker
// is also attached so the coordinator can report whether it published
// the terminal event, letting runAgent avoid a duplicate fallback.
func (b *Backend) runAgent(ws *Workspace, msg proto.AgentMessage, accept *agent.AcceptedRun) {
	defer ws.runWG.Done()
	defer accept.Close()

	ctx := ws.ctx
	if msg.RunID != "" {
		ctx = agent.WithRunID(ctx, msg.RunID)
	}
	ctx = agent.WithRunCompleteMarker(ctx)

	_, err := ws.AgentCoordinator.RunAccepted(ctx, accept, msg.SessionID, msg.Prompt, proto.AttachmentsToMessage(msg.Attachments)...)
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}

	ws.AgentNotifications().Publish(pubsub.CreatedEvent, notify.Notification{
		SessionID: msg.SessionID,
		RunID:     msg.RunID,
		Type:      notify.TypeAgentError,
		Message:   err.Error(),
	})

	// Reliable terminal fallback. Only needed when a RunID waiter
	// exists and the coordinator has not already emitted the run's
	// terminal RunComplete; otherwise this would be a duplicate.
	if msg.RunID == "" || agent.RunCompletePublished(ctx) {
		return
	}
	if rc := ws.RunCompletions(); rc != nil {
		rc.PublishMustDeliver(ctx, pubsub.UpdatedEvent, notify.RunComplete{
			SessionID: msg.SessionID,
			RunID:     msg.RunID,
			Error:     err.Error(),
		})
	}
}

// GetAgentInfo returns the agent's model, busy status, and active session mode.
func (b *Backend) GetAgentInfo(workspaceID string) (proto.AgentInfo, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.AgentInfo{}, err
	}

	var agentInfo proto.AgentInfo
	if ws.AgentCoordinator != nil {
		m := ws.AgentCoordinator.Model()
		agentInfo = proto.AgentInfo{
			Model:      m.CatwalkCfg,
			ModelCfg:   m.ModelCfg,
			IsBusy:     ws.AgentCoordinator.IsBusy(),
			IsReady:    true,
			ActiveMode: ws.AgentCoordinator.ActiveMode(""),
		}
	}
	return agentInfo, nil
}

// ActiveMode returns the currently active mode name for sessionID in
// workspaceID (or the most recent session when sessionID is empty).
func (b *Backend) ActiveMode(workspaceID, sessionID string) (string, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return "", err
	}
	if ws.AgentCoordinator == nil {
		return "", nil
	}
	return ws.AgentCoordinator.ActiveMode(sessionID), nil
}

// InitAgent initializes the coder agent for the workspace.
func (b *Backend) InitAgent(ctx context.Context, workspaceID string, interactive bool) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if interactive {
		return ws.InitCoderAgent(ctx)
	}
	return ws.InitCoderAgentNonInteractive(ctx)
}

// UpdateAgent reloads the agent model configuration.
func (b *Backend) UpdateAgent(ctx context.Context, workspaceID string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	return ws.UpdateAgentModel(ctx)
}

// CancelSession cancels an ongoing agent operation for the given
// session.
func (b *Backend) CancelSession(workspaceID, sessionID string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator != nil {
		ws.AgentCoordinator.Cancel(sessionID)
	}
	return nil
}

// SummarizeSession triggers a session summarization.
func (b *Backend) SummarizeSession(ctx context.Context, workspaceID, sessionID string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator == nil {
		return ErrAgentNotInitialized
	}

	return ws.AgentCoordinator.Summarize(ctx, sessionID)
}

// SetGoal puts the session into an autonomous run towards goal. An empty
// goal ends the run and forgets the goal.
func (b *Backend) SetGoal(ctx context.Context, workspaceID, sessionID, goal string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator == nil {
		return ErrAgentNotInitialized
	}

	if strings.TrimSpace(goal) == "" {
		return ws.AgentCoordinator.ClearGoal(ctx, sessionID)
	}
	return ws.AgentCoordinator.StartGoal(ctx, sessionID, goal)
}

// GoalStatus reports the autonomous run of the session, if there is one.
func (b *Backend) GoalStatus(workspaceID, sessionID string) (proto.AgentGoalStatus, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.AgentGoalStatus{}, err
	}

	if ws.AgentCoordinator == nil {
		return proto.AgentGoalStatus{}, nil
	}

	goal, used, budget, ok := ws.AgentCoordinator.GoalStatus(sessionID)
	return proto.AgentGoalStatus{Active: ok, Goal: goal, Used: used, Budget: budget}, nil
}

// SetSwarm starts a swarm on the session with task, or stops an active swarm
// when task is empty.
func (b *Backend) SetSwarm(ctx context.Context, workspaceID, sessionID, task string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator == nil {
		return ErrAgentNotInitialized
	}

	if strings.TrimSpace(task) == "" {
		return ws.AgentCoordinator.StopSwarm(ctx, sessionID)
	}
	return ws.AgentCoordinator.StartSwarm(ctx, sessionID, task)
}

// SwarmStatus reports the swarm state of the session.
func (b *Backend) SwarmStatus(workspaceID, sessionID string) (proto.SwarmStatus, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.EmptySwarmStatus(), err
	}

	if ws.AgentCoordinator == nil {
		return proto.EmptySwarmStatus(), nil
	}

	return ws.AgentCoordinator.SwarmStatus(sessionID), nil
}

// ActiveSwarms returns every session with an active swarm in workspaceID.
func (b *Backend) ActiveSwarms(workspaceID string) ([]proto.ActiveSwarm, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}

	if ws.AgentCoordinator == nil {
		return []proto.ActiveSwarm{}, nil
	}

	ctrl, ok := ws.AgentCoordinator.(agent.SwarmController)
	if !ok {
		return []proto.ActiveSwarm{}, nil
	}

	swarms := ctrl.ActiveSwarms()
	if swarms == nil {
		return []proto.ActiveSwarm{}, nil
	}
	return swarms, nil
}

// StopSwarmWorker cancels a single background worker belonging to the
// session's swarm.
func (b *Backend) StopSwarmWorker(ctx context.Context, workspaceID, sessionID, workerID string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator == nil {
		return ErrAgentNotInitialized
	}

	ctrl, ok := ws.AgentCoordinator.(agent.SwarmController)
	if !ok {
		return errors.New("agent coordinator does not support per-worker swarm control")
	}

	return ctrl.StopSwarmWorker(ctx, sessionID, workerID)
}

// SendSwarmMessage posts an owner instruction to the session's swarm board
// addressed to the lead.
func (b *Backend) SendSwarmMessage(ctx context.Context, workspaceID, sessionID, text string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator == nil {
		return ErrAgentNotInitialized
	}

	ctrl, ok := ws.AgentCoordinator.(agent.SwarmController)
	if !ok {
		return errors.New("agent coordinator does not support swarm messaging")
	}

	return ctrl.SendSwarmMessage(ctx, sessionID, text)
}

// AskSideQuestion answers a question in a separate read-only context
// without touching the session's history. It does not wait for the
// session's own run, which may still be going.
func (b *Backend) AskSideQuestion(ctx context.Context, workspaceID, sessionID, question string) (proto.AgentSideQuestionResponse, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.AgentSideQuestionResponse{}, err
	}

	if ws.AgentCoordinator == nil {
		return proto.AgentSideQuestionResponse{}, ErrAgentNotInitialized
	}

	answer, err := ws.AgentCoordinator.AskSideQuestion(ctx, sessionID, question)
	if err != nil {
		return proto.AgentSideQuestionResponse{}, err
	}
	return proto.AgentSideQuestionResponse{Answer: answer.Text, Model: answer.Model}, nil
}

// QueuedPrompts returns the number of queued prompts for the session.
func (b *Backend) QueuedPrompts(workspaceID, sessionID string) (int, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return 0, err
	}

	if ws.AgentCoordinator == nil {
		return 0, nil
	}

	return ws.AgentCoordinator.QueuedPrompts(sessionID), nil
}

// ClearQueue clears the prompt queue for the session.
func (b *Backend) ClearQueue(workspaceID, sessionID string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if ws.AgentCoordinator != nil {
		ws.AgentCoordinator.ClearQueue(sessionID)
	}
	return nil
}

// DequeueLast removes and returns the most recently queued prompt so a
// frontend can restore it to the editor.
func (b *Backend) DequeueLast(workspaceID, sessionID string) (string, bool, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return "", false, err
	}
	if ws.AgentCoordinator == nil {
		return "", false, nil
	}
	prompt, ok := ws.AgentCoordinator.DequeueLast(sessionID)
	return prompt, ok, nil
}

// RemoveQueued removes the queued prompt at index.
func (b *Backend) RemoveQueued(workspaceID, sessionID string, index int) (bool, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return false, err
	}
	if ws.AgentCoordinator == nil {
		return false, nil
	}
	return ws.AgentCoordinator.RemoveQueued(sessionID, index), nil
}

// ReorderQueue moves a queued prompt from one position to another.
func (b *Backend) ReorderQueue(workspaceID, sessionID string, from, to int) (bool, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return false, err
	}
	if ws.AgentCoordinator == nil {
		return false, nil
	}
	return ws.AgentCoordinator.ReorderQueue(sessionID, from, to), nil
}

// QueuedPromptsList returns the list of queued prompt strings for a
// session.
func (b *Backend) QueuedPromptsList(workspaceID, sessionID string) ([]string, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}

	if ws.AgentCoordinator == nil {
		return nil, nil
	}

	return ws.AgentCoordinator.QueuedPromptsList(sessionID), nil
}

// GetDefaultSmallModel returns the default small model for a provider.
func (b *Backend) GetDefaultSmallModel(workspaceID, providerID string) (config.SelectedModel, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return config.SelectedModel{}, err
	}

	return ws.GetDefaultSmallModel(providerID), nil
}

// RunShellCommand runs a shell command in the workspace directory and
// persists the command + output as a user message in the session.
func (b *Backend) RunShellCommand(ctx context.Context, workspaceID string, req proto.ShellCommandRequest) (proto.ShellCommandResponse, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.ShellCommandResponse{}, err
	}

	var persist shell.PersistFunc
	if req.SessionID != "" {
		persist = func(cmd, output string, exitCode int) error {
			return shell.PersistOutput(ctx, ws.Messages, req.SessionID, cmd, output, exitCode)
		}
	}

	result, err := shell.RunAndPersist(ctx, shell.RunOptions{
		Command:   req.Command,
		Cwd:       ws.Path,
		Env:       append(os.Environ(), ws.Env...),
		TermWidth: req.TermWidth,
	}, persist)
	if err != nil {
		return proto.ShellCommandResponse{}, err
	}

	return proto.ShellCommandResponse{
		Output:   result.Output,
		ExitCode: result.ExitCode,
	}, nil
}
