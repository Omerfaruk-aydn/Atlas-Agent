package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/update"
)

type stubUpdateClient struct {
	release *update.Release
	err     error
}

func (s stubUpdateClient) Latest(context.Context) (*update.Release, error) {
	return s.release, s.err
}

func TestCheckForUpdates_ReplaysToLateAndReconnectingSubscribers(t *testing.T) {
	t.Parallel()

	a := &App{
		events: pubsub.NewBroker[tea.Msg](),
	}

	stub := stubUpdateClient{
		release: &update.Release{TagName: "v0.23.0"},
	}

	// Simulate update check completing before any TUI/SSE subscriber connects.
	a.checkForUpdatesWith(t.Context(), "v0.21.1", stub)

	sub1Ctx, cancel1 := context.WithCancel(t.Context())
	ch1 := a.Events(sub1Ctx)

	select {
	case ev, ok := <-ch1:
		require.True(t, ok)
		msg, isUpdate := ev.Payload.(UpdateAvailableMsg)
		require.True(t, isUpdate)
		require.Equal(t, "0.21.1", msg.CurrentVersion)
		require.Equal(t, "0.23.0", msg.LatestVersion)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replayed update event on first subscriber")
	}

	cancel1()
	select {
	case _, ok := <-ch1:
		require.False(t, ok, "expected first subscriber channel to close after cancel")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first subscriber channel close")
	}

	// Simulate reopening the TUI against an already-running daemon workspace.
	sub2Ctx, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	ch2 := a.Events(sub2Ctx)

	select {
	case ev, ok := <-ch2:
		require.True(t, ok)
		msg, isUpdate := ev.Payload.(UpdateAvailableMsg)
		require.True(t, isUpdate)
		require.Equal(t, "0.23.0", msg.LatestVersion)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replayed update event on second subscriber")
	}

	// Subsequent live events still flow through the wrapped channel.
	a.SendEvent("after")
	select {
	case ev, ok := <-ch2:
		require.True(t, ok)
		require.Equal(t, "after", ev.Payload)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for live event after replay")
	}
}

func TestCheckForUpdates_NoReplayWhenUpToDate(t *testing.T) {
	t.Parallel()

	a := &App{
		events: pubsub.NewBroker[tea.Msg](),
	}

	stub := stubUpdateClient{
		release: &update.Release{TagName: "v0.23.0"},
	}

	a.checkForUpdatesWith(t.Context(), "v0.23.0", stub)
	_, ok := a.cachedUpdate()
	require.False(t, ok)
}
