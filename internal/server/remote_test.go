package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkspaceRemoteLifecycle(t *testing.T) {
	t.Setenv("ATLAS_DEVICES_DIR", t.TempDir())

	c, wsID := buildAgentWorkspace(t, nil)
	t.Cleanup(func() { c.server.remote.closeAll() })

	// 1. Initially off.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces/"+wsID+"/remote", nil)
	req.SetPathValue("id", wsID)
	rec := httptest.NewRecorder()
	c.handleGetWorkspaceRemote(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var st RemoteStatus
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &st))
	require.False(t, st.Running)
	require.Equal(t, "off", st.Mode)
	require.NotNil(t, st.Devices)
	require.NotNil(t, st.Pending)

	// 2. Start in local mode and get initial pairing QR.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/remote/start", bytes.NewBufferString(`{"lan":false}`))
	req.SetPathValue("id", wsID)
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceRemoteStart(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &st))
	require.True(t, st.Running)
	require.Equal(t, "local", st.Mode)
	require.NotEmpty(t, st.URLs)
	require.NotEmpty(t, st.Fingerprint)
	require.NotNil(t, st.Pairing)
	require.True(t, strings.HasPrefix(st.Pairing.QRDataURL, "data:image/svg+xml;base64,"))

	// 3. Pair endpoint returns a fresh QR code and nonce.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/remote/pair", nil)
	req.SetPathValue("id", wsID)
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceRemotePair(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var pairing RemotePairing
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &pairing))
	require.NotEmpty(t, pairing.URL)
	require.True(t, strings.HasPrefix(pairing.QRDataURL, "data:image/svg+xml;base64,"))

	// 4. Redeem the pairing nonce like a phone, then approve via server API.
	parsed, err := url.Parse(pairing.URL)
	require.NoError(t, err)
	nonce := strings.TrimPrefix(parsed.Fragment, "pair=")
	require.NotEmpty(t, nonce)

	entry, ok := c.server.remote.get(wsID)
	require.True(t, ok)
	pending, _, err := entry.gw.Auth.Redeem(nonce, "Test Phone", "Mozilla/5.0", "127.0.0.1")
	require.NoError(t, err)

	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/remote/pending/"+pending.ID, bytes.NewBufferString(`{"accept":true}`))
	req.SetPathValue("id", wsID)
	req.SetPathValue("pid", pending.ID)
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceRemotePending(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &st))
	require.Empty(t, st.Pending)
	require.Len(t, st.Devices, 1)
	require.Equal(t, "Test Phone", st.Devices[0].Name)
	devID := st.Devices[0].ID

	// 5. Toggle previews for the paired device.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/remote/devices/"+devID+"/previews", bytes.NewBufferString(`{"enabled":true}`))
	req.SetPathValue("id", wsID)
	req.SetPathValue("did", devID)
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceRemoteDevicePreviews(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &st))
	require.True(t, st.Devices[0].Previews)

	// 6. Revoke the device.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/workspaces/"+wsID+"/remote/devices/"+devID, nil)
	req.SetPathValue("id", wsID)
	req.SetPathValue("did", devID)
	rec = httptest.NewRecorder()
	c.handleDeleteWorkspaceRemoteDevice(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &st))
	require.Empty(t, st.Devices)

	// 7. Stop the gateway.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/remote/stop", nil)
	req.SetPathValue("id", wsID)
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceRemoteStop(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &st))
	require.False(t, st.Running)
	require.Equal(t, "off", st.Mode)
}

func TestWorkspaceRemoteWANValidation(t *testing.T) {
	t.Setenv("ATLAS_DEVICES_DIR", t.TempDir())

	c, wsID := buildAgentWorkspace(t, nil)
	t.Cleanup(func() { c.server.remote.closeAll() })

	// Invalid WAN provider should return 400.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/remote/start", bytes.NewBufferString(`{"mode":"wan","wan_provider":"unknown"}`))
	req.SetPathValue("id", wsID)
	rec := httptest.NewRecorder()
	c.handlePostWorkspaceRemoteStart(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Relay mode without URL should return 400.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces/"+wsID+"/remote/start", bytes.NewBufferString(`{"mode":"wan","wan_provider":"relay"}`))
	req.SetPathValue("id", wsID)
	rec = httptest.NewRecorder()
	c.handlePostWorkspaceRemoteStart(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}
