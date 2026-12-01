package webui

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRunCompleteRepublishesTheSessionState: a run that starts and ends
// between two checks reads as "idle" both times, and the app still has to be
// told, since it marked the session busy when it sent.
func TestRunCompleteRepublishesTheSessionState(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // The scheduled check returns at once.
	h := newHub(&Gateway{ctx: ctx}, "ws", "path")
	h.sessions["s1"] = &sessionState{known: true}

	h.relay([]byte(`{"type":"message","payload":{"type":"updated","payload":{"session_id":"s1"}}}`))
	h.mu.Lock()
	require.True(t, h.sessions["s1"].known, "ordinary events publish only changes")
	h.mu.Unlock()

	h.relay([]byte(`{"type":"run_complete","payload":{"type":"updated","payload":{"session_id":"s1"}}}`))
	h.mu.Lock()
	defer h.mu.Unlock()
	require.False(t, h.sessions["s1"].known)
}
