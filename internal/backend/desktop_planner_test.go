package backend

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/stretchr/testify/require"
)

type desktopPlanSessions struct {
	session.Service
}

func (*desktopPlanSessions) Get(_ context.Context, id string) (session.Session, error) {
	if id != "session" {
		return session.Session{}, errors.New("private database path")
	}
	return session.Session{ID: id}, nil
}

type desktopPlanCoordinator struct {
	*blockingCoordinator
	fantasy.LanguageModel
	images bool
	calls  int
	plan   func(context.Context, string, string, []byte, func(string) error) error
}

func (c *desktopPlanCoordinator) Model() agent.Model {
	return agent.Model{Model: c.LanguageModel, CatwalkCfg: catwalk.Model{SupportsImages: c.images}}
}

func (c *desktopPlanCoordinator) StreamDesktopPlan(ctx context.Context, sid, prompt string, image []byte, emit func(string) error) error {
	c.calls++
	return c.plan(ctx, sid, prompt, image, emit)
}

func desktopPlanBackendFixture(t *testing.T) (*Backend, *Workspace, *desktopPlanCoordinator, []byte) {
	t.Helper()
	b, _ := newTestBackend(t)
	coord := &desktopPlanCoordinator{blockingCoordinator: newBlockingCoordinator(), LanguageModel: &backendDesktopLanguageModel{}, images: true}
	ws := insertAgentWorkspace(t, b, coord)
	ws.Sessions = &desktopPlanSessions{}
	ws.Cfg = config.NewTestStore(&config.Config{Tools: config.Tools{Computer: config.ToolComputer{Enabled: new(true)}}}).Scoped(ws.Path)
	var jpg bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil))
	return b, ws, coord, jpg.Bytes()
}

type backendDesktopLanguageModel struct{ fantasy.LanguageModel }

func TestDesktopPlanBackendDelegatesOnlyOptionalPlanner(t *testing.T) {
	t.Parallel()
	b, ws, coord, jpg := desktopPlanBackendFixture(t)
	coord.plan = func(ctx context.Context, sid, prompt string, image []byte, emit func(string) error) error {
		require.Equal(t, "session", sid)
		require.Equal(t, "previous results and task", prompt)
		require.Equal(t, jpg, image)
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), agent.DesktopPlanTimeout)
		return emit("click 1 2\n")
	}
	var text string
	require.NoError(t, b.PreflightDesktopPlan(t.Context(), ws.ID, "session"))
	require.NoError(t, b.StreamDesktopPlan(t.Context(), ws.ID, "session", "previous results and task", jpg, func(delta string) error { text += delta; return nil }))
	require.Equal(t, "click 1 2\n", text)
	require.Equal(t, 1, coord.calls)
	require.Zero(t, coord.runCount.Load(), "never calls RunAccepted or Run")
	ws.runWG.Wait()
}

func TestDesktopPlanBackendPreflightGatesAndWorkspaceMembership(t *testing.T) {
	t.Parallel()
	b, ws, coord, _ := desktopPlanBackendFixture(t)
	ws.Cfg.SetRuntimeComputerUse(new(false))
	require.ErrorIs(t, b.PreflightDesktopPlan(t.Context(), ws.ID, "session"), ErrDesktopPlanDisabled)
	ws.Cfg.SetRuntimeComputerUse(new(true))
	require.ErrorIs(t, b.PreflightDesktopPlan(t.Context(), ws.ID, "other-workspace-session"), ErrDesktopPlanSession)
	require.ErrorIs(t, b.PreflightDesktopPlan(t.Context(), "missing", "session"), ErrWorkspaceNotFound)
	coord.images = false
	require.ErrorIs(t, b.PreflightDesktopPlan(t.Context(), ws.ID, "session"), agent.ErrDesktopPlanImages)
	coord.images = true
	ws.AgentCoordinator = newBlockingCoordinator()
	require.ErrorIs(t, b.PreflightDesktopPlan(t.Context(), ws.ID, "session"), agent.ErrDesktopPlanUnavailable)
	ws.closing = true
	require.ErrorIs(t, b.PreflightDesktopPlan(t.Context(), ws.ID, "session"), ErrWorkspaceClosing)
	require.Zero(t, coord.calls)
}

func TestDesktopPlanBackendLiveRevocationAndCancellation(t *testing.T) {
	t.Parallel()
	b, ws, coord, jpg := desktopPlanBackendFixture(t)
	coord.plan = func(ctx context.Context, _, _ string, _ []byte, emit func(string) error) error {
		require.NoError(t, emit("move 1 2\n"))
		ws.Cfg.SetRuntimeComputerUse(new(false))
		err := emit("click 1 2\n")
		require.ErrorIs(t, ctx.Err(), context.Canceled)
		return err
	}
	var count int
	err := b.StreamDesktopPlan(t.Context(), ws.ID, "session", "task", jpg, func(string) error { count++; return nil })
	require.ErrorIs(t, err, ErrDesktopPlanDisabled)
	require.Equal(t, 1, count)
	ws.Cfg.SetRuntimeComputerUse(new(true))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, b.StreamDesktopPlan(ctx, ws.ID, "session", "task", jpg, func(string) error { return nil }), context.Canceled)
	require.Equal(t, 1, coord.calls)
	coord.plan = func(ctx context.Context, _, _ string, _ []byte, _ func(string) error) error {
		ws.cancel()
		<-ctx.Done()
		return ctx.Err()
	}
	require.ErrorIs(t, b.StreamDesktopPlan(t.Context(), ws.ID, "session", "task", jpg, func(string) error { return nil }), context.Canceled)
	ws.runWG.Wait()
}

func TestDesktopPlanBackendRejectsInputBeforeDelegation(t *testing.T) {
	t.Parallel()
	b, ws, coord, jpg := desktopPlanBackendFixture(t)
	require.ErrorIs(t, b.StreamDesktopPlan(t.Context(), ws.ID, "session", "", jpg, func(string) error { return nil }), agent.ErrDesktopPlanInput)
	require.ErrorIs(t, b.StreamDesktopPlan(t.Context(), ws.ID, "session", "task", []byte("png"), func(string) error { return nil }), agent.ErrDesktopPlanInput)
	require.ErrorIs(t, b.StreamDesktopPlan(t.Context(), ws.ID, "session", "task", jpg, nil), agent.ErrDesktopPlanInput)
	require.Zero(t, coord.calls)
}
