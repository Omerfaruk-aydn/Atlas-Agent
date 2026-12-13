package agent

import (
	"context"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/stretchr/testify/require"
)

// TestAutoModeSwitchPublishesNotice pins the visibility fix: when the
// automatic router changes the session mode (e.g. frontend/coder flow ->
// security), it must publish the same capability notice a manual
// mode_switch does, instead of switching silently.
func TestAutoModeSwitchPublishesNotice(t *testing.T) {
	c := newSessionModeCoordinator(t, "auto")
	broker := pubsub.NewBroker[notify.Notification]()
	c.notify = broker

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := broker.Subscribe(ctx)

	mode, changed := c.selectSessionMode("sess-notify", "audit authentication for a security vulnerability")
	require.True(t, changed)
	require.Equal(t, "security", mode)

	select {
	case ev := <-events:
		require.Equal(t, notify.TypeCapabilityNotice, ev.Payload.Type)
		require.Equal(t, "sess-notify", ev.Payload.SessionID)
		require.Contains(t, ev.Payload.Message, `Switched to mode "security"`)
		require.Contains(t, ev.Payload.Message, "automatic routing")
	case <-time.After(2 * time.Second):
		t.Fatal("expected a capability notice for the automatic mode switch")
	}

	// A continuation turn that keeps the mode must not publish a notice.
	_, changedAgain := c.selectSessionMode("sess-notify", "devam et")
	require.False(t, changedAgain)
	select {
	case ev := <-events:
		t.Fatalf("unexpected notice when mode did not change: %+v", ev.Payload)
	case <-time.After(150 * time.Millisecond):
	}
}
