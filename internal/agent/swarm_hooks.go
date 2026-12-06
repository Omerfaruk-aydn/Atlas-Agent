package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// This file wires the swarm features into the agent tool, the coordinator's
// prompt, the swarm status and the completion gate. Each feature lives in its
// own file (swarm_budget.go, swarm_models.go, ...); this file only calls them
// in a fixed order.

// swarmOptions returns the configured swarm options, or the zero value.
func (c *coordinator) swarmOptions() config.SwarmOptions {
	if c == nil || c.cfg == nil {
		return config.SwarmOptions{}
	}
	cfg := c.cfg.Config()
	if cfg == nil || cfg.Options == nil {
		return config.SwarmOptions{}
	}
	return cfg.Options.Swarm
}

// prepareSwarmSpawn runs before a swarm coordinator starts a worker with the
// agent tool. It returns a refusal the coordinator sees as the tool's error,
// or "" to go ahead with params, which it may adjust (model, result schema,
// shared context). Calls outside a swarm pass through untouched.
func (c *coordinator) prepareSwarmSpawn(ctx context.Context, sessionID string, params *AgentParams) string {
	if c == nil || params == nil || !c.isSwarmSession(sessionID) {
		return ""
	}
	if refusal := c.swarmBudgetRefusal(ctx, sessionID); refusal != "" {
		return refusal
	}
	if params.RunInBackground {
		if refusal := c.swarmConcurrencyRefusal(ctx, sessionID); refusal != "" {
			return refusal
		}
	}
	if refusal := c.applySwarmModel(ctx, sessionID, params); refusal != "" {
		return refusal
	}
	c.applySwarmResultSchema(sessionID, params)
	c.applySwarmContextPack(ctx, sessionID, params)
	return ""
}

// swarmPromptBlock is the per-step state block the swarm coordinator sees in
// its dynamic context: budget, assignments unblocked since its last step,
// stalled workers and the worker limit.
func (c *coordinator) swarmPromptBlock(sessionID string) string {
	if c == nil || !c.isSwarmSession(sessionID) {
		return ""
	}
	ctx := context.Background()
	var parts []string
	for _, block := range []string{
		c.swarmBudgetBlock(ctx, sessionID),
		c.swarmConcurrencyBlock(sessionID),
		c.swarmStallBlock(sessionID),
		c.swarmRedTeamBlock(sessionID),
		c.swarmUnblockedBlock(ctx, sessionID),
	} {
		if block = strings.TrimSpace(block); block != "" {
			parts = append(parts, block)
		}
	}
	return strings.Join(parts, "\n\n")
}

// decorateSwarmStatus adds the feature fields to a swarm snapshot.
func (c *coordinator) decorateSwarmStatus(sessionID string, status *proto.SwarmStatus) {
	if c == nil || status == nil || !status.Active {
		return
	}
	ctx := context.Background()
	status.Budget = c.swarmBudgetStatus(ctx, sessionID)
	status.MaxWorkers = c.swarmWorkerLimit(sessionID)
}

// workerLabel is how listings name a worker: its specialist and its own
// brief, without the shared swarm context.
func workerLabel(params AgentParams) string {
	label := workerBrief(params.Prompt)
	if params.AgentName != "" {
		label = params.AgentName + ": " + label
	}
	return label
}

// swarmWorkerKind is "verifier" for a quality_only worker, "red" for a
// red_team worker, else "author".
func swarmWorkerKind(params AgentParams) string {
	if params.QualityOnly {
		return "verifier"
	}
	if params.RedTeam {
		return swarmWorkerKindRed
	}
	return "author"
}

// runTrackedSwarmWorker runs a swarm worker the coordinator waits on
// directly. It runs through the background registry anyway, already read when
// it returns, so the swarm's status, stall watchdog, worker limit and
// completion gates see it like any other worker: a verifier run this way
// still counts as verification.
func (c *coordinator) runTrackedSwarmWorker(ctx context.Context, sessionID string, params AgentParams, p agentToolCallParams) (fantasy.ToolResponse, error) {
	return runTracked(ctx, sharedBackgroundRuns, sessionID, workerLabel(params), swarmWorkerKind(params), func(bg context.Context) (fantasy.ToolResponse, error) {
		return c.runSwarmWorker(bg, params, p)
	})
}

// runTracked runs work in runs as an already-read run of sessionID tagged
// kind, waits for it and returns its answer. A full registry runs work
// untracked instead of refusing; a cancelled ctx cancels the run.
func runTracked(ctx context.Context, runs *backgroundRuns, sessionID, label, kind string, work func(context.Context) (fantasy.ToolResponse, error)) (fantasy.ToolResponse, error) {
	id, err := runs.startNamed(ctx, sessionID, label, work)
	if err != nil {
		return work(ctx)
	}
	runs.setKind(id, kind)
	run, ok := runs.get(id, sessionID)
	if !ok {
		return fantasy.ToolResponse{}, fmt.Errorf("worker %s disappeared", id)
	}
	// Its answer goes to this call; agent_result must never hand it out too.
	runs.markRead(run)
	select {
	case <-run.done:
	case <-ctx.Done():
		// The turn was cancelled: the worker goes with it.
		runs.markCancelled(run)
		run.cancel()
		select {
		case <-run.done:
		case <-time.After(10 * time.Second):
		}
		return fantasy.ToolResponse{}, ctx.Err()
	}
	return run.response, run.err
}

// swarmBoardMail is the team board agent_result watches while a swarm
// coordinator waits on its workers, or nil outside a swarm.
func (c *coordinator) swarmBoardMail(sessionID string) boardMail {
	if c == nil || c.teams == nil || !c.isSwarmSession(sessionID) {
		return nil
	}
	return c.teams
}

// onSwarmStart runs once a swarm is registered, before its first turn.
func (c *coordinator) onSwarmStart(ctx context.Context, sessionID string) {
	c.startSwarmBudget(ctx, sessionID)
	c.startSwarmWatchdog(sessionID)
	resetSwarmRedTeam(sessionID)
}

// onSwarmStop runs when a swarm is stopped, before its workers are cancelled.
func (c *coordinator) onSwarmStop(sessionID string) {
	c.stopSwarmWatchdog(sessionID)
	resetSwarmRedTeam(sessionID)
}

// swarmCompletionGate runs in the completion gate of a swarm coordinator,
// right after the background-workers gate. The integration check sends the
// coordinator back when the combined result was never checked; the finish
// waiver ends the turn without further review when the swarm already holds
// verification evidence. The caller holds l.mu.
func (a *sessionAgent) swarmCompletionGate(ctx context.Context, sessionID string, l *evaluatorLedger) (evaluatorDecision, bool) {
	if !a.isSwarmSession(sessionID) {
		return evaluatorDecision{}, false
	}
	if decision, stop := a.swarmRedTeamGate(ctx, sessionID, l); stop {
		return decision, true
	}
	if decision, stop := a.swarmIntegrationGate(ctx, sessionID, l); stop {
		return decision, true
	}
	return a.swarmFinishWaiver(ctx, sessionID, l)
}
