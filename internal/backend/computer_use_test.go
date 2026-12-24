package backend

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

type computerUseCoordinator struct {
	*blockingCoordinator
	busy    bool
	checks  int
	busyAt  int
	updates int
	err     error
	cfg     *config.ConfigStore
	seen    []bool
}

func (c *computerUseCoordinator) IsBusy() bool {
	c.checks++
	return c.busy || c.busyAt > 0 && c.checks >= c.busyAt
}

func (c *computerUseCoordinator) UpdateModels(context.Context) error {
	c.updates++
	c.seen = append(c.seen, c.cfg.Config().Tools.Computer.IsEnabled())
	return c.err
}

func computerUseWorkspace(t *testing.T, baseline *bool) (*Backend, *Workspace, *computerUseCoordinator) {
	t.Helper()
	b, _ := newTestBackend(t)
	coord := &computerUseCoordinator{blockingCoordinator: newBlockingCoordinator()}
	ws := insertAgentWorkspace(t, b, coord)
	ws.Cfg = config.NewTestStore(&config.Config{
		Tools: config.Tools{Computer: config.ToolComputer{Enabled: baseline}},
	}).Scoped(ws.Path)
	coord.cfg = ws.Cfg
	return b, ws, coord
}

func TestComputerUseBackendRuntimeLifecycle(t *testing.T) {
	t.Parallel()
	b, ws, coord := computerUseWorkspace(t, nil)
	original := ws.Cfg.Config()
	for _, value := range []bool{true, false} {
		require.NoError(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, &value))
		state, err := b.GetComputerUse(ws.ID)
		require.NoError(t, err)
		require.Equal(t, ComputerUseState{Enabled: value, Runtime: true}, state)
	}
	require.NoError(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, nil))
	state, err := b.GetComputerUse(ws.ID)
	require.NoError(t, err)
	require.Equal(t, ComputerUseState{Enabled: true}, state)
	require.Equal(t, []bool{true, false, true}, coord.seen)
	require.Equal(t, original, ws.Cfg.Config())
	entries, err := os.ReadDir(ws.Path)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestComputerUseBackendBusyRejectsEnableButRevokesImmediately(t *testing.T) {
	t.Parallel()
	b, ws, coord := computerUseWorkspace(t, nil)
	coord.busy = true
	require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(true)), agent.ErrSessionBusy)
	require.Nil(t, ws.Cfg.Config().Tools.Computer.Enabled)
	require.Zero(t, coord.updates)
	coord.busy = false
	require.NoError(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(true)))
	coord.busy = true
	require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(true)), agent.ErrSessionBusy)
	require.NoError(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(false)))
	require.False(t, ws.Cfg.Config().Tools.Computer.IsEnabled())
	require.NoError(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, nil))
	require.Nil(t, ws.Cfg.Config().Tools.Computer.Enabled)
	require.Equal(t, 1, coord.updates, "never rebuild a busy agent")
}

func TestComputerUseBackendRechecksBusyBeforeRebuild(t *testing.T) {
	t.Parallel()
	for _, enabled := range []*bool{new(true), new(false), nil} {
		b, ws, coord := computerUseWorkspace(t, nil)
		coord.busyAt = 2
		err := b.SetRuntimeComputerUse(t.Context(), ws.ID, enabled)
		if enabled != nil && *enabled {
			require.ErrorIs(t, err, agent.ErrSessionBusy)
			require.Nil(t, ws.Cfg.Config().Tools.Computer.Enabled)
		} else {
			require.NoError(t, err)
			require.Equal(t, enabled, ws.Cfg.Config().Tools.Computer.Enabled)
		}
		require.Zero(t, coord.updates)
	}
}

func TestComputerUseBackendRebuildFailureRollsBackEnableOnly(t *testing.T) {
	t.Parallel()
	for _, baseline := range []*bool{nil, new(false), new(true)} {
		b, ws, coord := computerUseWorkspace(t, baseline)
		coord.err = errors.New("rebuild failed")
		require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(true)), coord.err)
		require.Equal(t, baseline, ws.Cfg.Config().Tools.Computer.Enabled)
		_, override := ws.Cfg.RuntimeComputerUse()
		require.Nil(t, override)
		ws.Cfg.SetRuntimeComputerUse(new(false))
		require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(true)), coord.err)
		_, override = ws.Cfg.RuntimeComputerUse()
		require.Equal(t, new(false), override, "restore the prior runtime override")
		require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(false)), coord.err)
		require.False(t, ws.Cfg.Config().Tools.Computer.IsEnabled())
		require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, nil), coord.err)
		require.Equal(t, baseline, ws.Cfg.Config().Tools.Computer.Enabled)
		_, override = ws.Cfg.RuntimeComputerUse()
		require.Nil(t, override, "clear remains effective even if the idle rebuild fails")
	}
}

func TestComputerUseBackendMissingAgentAndWorkspace(t *testing.T) {
	t.Parallel()
	b, ws, _ := computerUseWorkspace(t, new(true))
	ws.AgentCoordinator = nil
	require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(true)), ErrAgentNotInitialized)
	require.NoError(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(false)))
	require.NoError(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, nil))
	require.True(t, ws.Cfg.Config().Tools.Computer.IsEnabled())
	require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), "missing", new(true)), ErrWorkspaceNotFound)
	_, err := b.GetComputerUse("missing")
	require.ErrorIs(t, err, ErrWorkspaceNotFound)
	ws.closing = true
	require.ErrorIs(t, b.SetRuntimeComputerUse(t.Context(), ws.ID, new(false)), ErrWorkspaceClosing)
}
