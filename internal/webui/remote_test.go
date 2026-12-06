package webui

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/server"
	"github.com/stretchr/testify/require"
)

func TestRemoteControlRelay(t *testing.T) {
	t.Setenv("ATLAS_DEVICES_DIR", t.TempDir())
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	var st server.RemoteStatus
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/remote"), nil, &st))
	require.False(t, st.Running)
	require.Equal(t, "off", st.Mode)

	require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/remote/start"), map[string]any{"lan": false}, &st))
	require.True(t, st.Running)
	require.Equal(t, "local", st.Mode)
	require.NotNil(t, st.Pairing)
	require.True(t, strings.HasPrefix(st.Pairing.QRDataURL, "data:image/svg+xml;base64,"))

	var pairing server.RemotePairing
	require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/remote/pair"), nil, &pairing))
	require.NotEmpty(t, pairing.URL)
	require.True(t, strings.HasPrefix(pairing.QRDataURL, "data:image/svg+xml;base64,"))

	require.Equal(t, http.StatusOK, b.json(http.MethodPost, wsPath(ws.ID, "/remote/stop"), nil, &st))
	require.False(t, st.Running)
	require.Equal(t, "off", st.Mode)
}
