package backend

import (
	"context"
	"errors"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
)

var (
	ErrDesktopPlanDisabled = errors.New("computer-use must be explicitly enabled before desktop planning")
	ErrDesktopPlanSession  = errors.New("desktop planning session was not found in this workspace")
)

// PreflightDesktopPlan checks live opt-in, workspace session membership, and
// the optional planner before an HTTP caller commits to streaming headers.
func (b *Backend) PreflightDesktopPlan(ctx context.Context, workspaceID, sessionID string) error {
	_, _, err := b.desktopPlanner(ctx, workspaceID, sessionID)
	return err
}

func (b *Backend) desktopPlanner(ctx context.Context, workspaceID, sessionID string) (*Workspace, agent.DesktopPlanner, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	ws.runMu.Lock()
	closing := ws.closing
	ws.runMu.Unlock()
	if closing {
		return nil, nil, ErrWorkspaceClosing
	}
	if ws.Cfg == nil || !ws.Cfg.Config().Tools.Computer.IsEnabled() {
		return nil, nil, ErrDesktopPlanDisabled
	}
	if ws.App == nil || ws.Sessions == nil || sessionID == "" {
		return nil, nil, ErrDesktopPlanSession
	}
	// Sessions is scoped to the workspace database, not a global lookup.
	se, err := ws.Sessions.Get(ctx, sessionID)
	if err != nil || se.ID != sessionID {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, ErrDesktopPlanSession
	}
	planner, ok := ws.AgentCoordinator.(agent.DesktopPlanner)
	if !ok || planner == nil {
		return nil, nil, agent.ErrDesktopPlanUnavailable
	}
	model := ws.AgentCoordinator.Model()
	if model.Model == nil {
		return nil, nil, agent.ErrDesktopPlanUnavailable
	}
	if !model.CatwalkCfg.SupportsImages {
		return nil, nil, agent.ErrDesktopPlanImages
	}
	return ws, planner, nil
}

// StreamDesktopPlan delegates only to the tool-free optional interface.
// The caller owns cancellation; workspace shutdown also stops this request.
func (b *Backend) StreamDesktopPlan(ctx context.Context, workspaceID, sessionID, prompt string, image []byte, emit func(string) error) error {
	ws, planner, err := b.desktopPlanner(ctx, workspaceID, sessionID)
	if err != nil {
		return err
	}
	if emit == nil {
		return agent.ErrDesktopPlanInput
	}
	if err := agent.ValidateDesktopPlanInput(prompt, image); err != nil {
		return err
	}
	ws.runMu.Lock()
	if ws.closing {
		ws.runMu.Unlock()
		return ErrWorkspaceClosing
	}
	ws.runWG.Add(1)
	ws.runMu.Unlock()
	defer ws.runWG.Done()

	ctx, cancel := context.WithTimeout(ctx, agent.DesktopPlanTimeout)
	defer cancel()
	if ws.ctx != nil {
		stop := context.AfterFunc(ws.ctx, cancel)
		defer stop()
		if ws.ctx.Err() != nil {
			return ErrWorkspaceClosing
		}
	}
	if !ws.Cfg.Config().Tools.Computer.IsEnabled() {
		return ErrDesktopPlanDisabled
	}
	return planner.StreamDesktopPlan(ctx, sessionID, prompt, image, func(text string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Revocation takes effect even for a stream already in progress.
		if !ws.Cfg.Config().Tools.Computer.IsEnabled() {
			cancel()
			return ErrDesktopPlanDisabled
		}
		return emit(text)
	})
}
