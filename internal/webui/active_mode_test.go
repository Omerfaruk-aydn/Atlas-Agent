package webui

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSettingsIncludesActiveModePayload(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	var settings map[string]any
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/settings"), nil, &settings))
	_, hasSessionMode := settings["session_mode"]
	_, hasActiveMode := settings["active_mode"]
	require.True(t, hasSessionMode, "settings payload must include session_mode")
	require.True(t, hasActiveMode, "settings payload must include active_mode")
	require.Equal(t, "", settings["active_mode"])

	// Explicitly setting a mode updates both session_mode and active_mode.
	var applied struct {
		SessionMode string `json:"session_mode"`
		ActiveMode  string `json:"active_mode"`
	}
	require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/session-mode"), map[string]string{"mode": "review"}, &applied))
	require.Equal(t, "review", applied.SessionMode)
	require.Equal(t, "review", applied.ActiveMode)

	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/settings"), nil, &settings))
	require.Equal(t, "review", settings["session_mode"])
	require.Equal(t, "review", settings["active_mode"])

	// Setting "auto" is accepted and returns to automatic selection.
	require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/session-mode"), map[string]string{"mode": "auto"}, &applied))
	require.Equal(t, "auto", applied.SessionMode)
	require.Equal(t, "", applied.ActiveMode)
}
