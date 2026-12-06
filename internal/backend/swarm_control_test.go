package backend

import (
	"context"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/app"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type stubSwarmCoordinator struct {
	agent.Coordinator
	active []proto.ActiveSwarm
}

func (s *stubSwarmCoordinator) StopSwarmWorker(context.Context, string, string) error { return nil }
func (s *stubSwarmCoordinator) SendSwarmMessage(context.Context, string, string) error {
	return nil
}
func (s *stubSwarmCoordinator) ActiveSwarms() []proto.ActiveSwarm { return s.active }

func TestBackend_ActiveSwarms(t *testing.T) {
	t.Parallel()

	b := New(context.Background(), nil, nil)

	// Missing workspace returns ErrWorkspaceNotFound.
	_, err := b.ActiveSwarms("missing-ws")
	require.ErrorIs(t, err, ErrWorkspaceNotFound)

	// Workspace with nil coordinator returns empty slice.
	wsNil := &Workspace{ID: uuid.New().String(), Path: t.TempDir(), App: &app.App{}}
	InsertWorkspaceForTest(b, wsNil)
	SetWorkspaceShutdownFnForTest(wsNil, func() {})
	got, err := b.ActiveSwarms(wsNil.ID)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Empty(t, got)

	// Workspace with SwarmController returns its active swarms.
	ws := &Workspace{
		ID:   uuid.New().String(),
		Path: t.TempDir(),
		App: &app.App{
			AgentCoordinator: &stubSwarmCoordinator{
				active: []proto.ActiveSwarm{{
					SessionID: "s-1",
					Status:    proto.SwarmStatus{Active: true, Task: "ship feature"},
				}},
			},
		},
	}
	InsertWorkspaceForTest(b, ws)
	SetWorkspaceShutdownFnForTest(ws, func() {})
	got, err = b.ActiveSwarms(ws.ID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "s-1", got[0].SessionID)
	require.Equal(t, "ship feature", got[0].Status.Task)
}
