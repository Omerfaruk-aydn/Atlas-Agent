package webui

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSettingsIncludeAuditModeAndSwitchIt(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	var settings map[string]any
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/settings"), nil, &settings))
	require.Equal(t, "normal", settings["audit_mode"], "normal audit mode is the default")

	var applied struct {
		AuditMode string `json:"audit_mode"`
	}
	for _, mode := range []string{"off", "strict", "normal"} {
		require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/audit-mode"), map[string]string{"mode": mode}, &applied))
		require.Equal(t, mode, applied.AuditMode)
		require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/settings"), nil, &settings))
		require.Equal(t, mode, settings["audit_mode"])
	}

	status, _ := b.raw(http.MethodPost, wsPath(ws.ID, "/audit-mode"), map[string]string{"mode": "sometimes"})
	require.Equal(t, http.StatusBadRequest, status, "unknown modes are refused")
}
