package server

import (
	"net/http"
	"path/filepath"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/mobile"
)

type RemotePairing struct {
	URL       string `json:"url"`
	QRDataURL string `json:"qr_data_url"`
	ExpiresAt int64  `json:"expires_at"`
}

// RemotePendingDevice is a phone waiting for desktop/web approval.
type RemotePendingDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Code      string `json:"code"`
	UserAgent string `json:"user_agent,omitempty"`
	Remote    string `json:"remote,omitempty"`
	ExpiresAt int64  `json:"expires_at"`
}

// RemoteDevice is a paired remote device with credentials stripped.
type RemoteDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
	LastSeen  int64  `json:"last_seen"`
	Previews  bool   `json:"previews"`
	UserAgent string `json:"user_agent,omitempty"`
}

// RemoteStatus describes the phone control gateway state for a workspace.
type RemoteStatus struct {
	Running        bool                        `json:"running"`
	Mode           string                      `json:"mode"`
	URLs           []string                    `json:"urls"`
	Fingerprint    string                      `json:"fingerprint,omitempty"`
	RelayHost      string                      `json:"relay_host,omitempty"`
	RelayConnected bool                        `json:"relay_connected"`
	LANAddresses   []mobile.HomeNetworkAddress `json:"lan_addresses"`
	SelectedLAN    string                      `json:"selected_lan,omitempty"`
	Pending        []RemotePendingDevice       `json:"pending"`
	Devices        []RemoteDevice              `json:"devices"`
	Pairing        *RemotePairing              `json:"pairing,omitempty"`
}

type remoteStartRequest struct {
	LAN        bool   `json:"lan"`
	LANAddress string `json:"lan_address,omitempty"`
}

type remotePendingDecisionRequest struct {
	Accept bool `json:"accept"`
}

type remotePreviewsRequest struct {
	Enabled bool `json:"enabled"`
}

type remoteEntry struct {
	gw          *mobile.Gateway
	lan         bool
	selectedLAN string
}

type remoteHub struct {
	mu      sync.Mutex
	entries map[string]*remoteEntry
}

func (s *Server) remoteManager() *remoteHub {
	if s.remote != nil {
		return s.remote
	}
	s.remote = &remoteHub{entries: map[string]*remoteEntry{}}
	return s.remote
}

func (h *remoteHub) closeAll() {
	if h == nil {
		return
	}
	h.mu.Lock()
	entries := make([]*remoteEntry, 0, len(h.entries))
	for _, e := range h.entries {
		entries = append(entries, e)
	}
	h.entries = map[string]*remoteEntry{}
	h.mu.Unlock()
	for _, e := range entries {
		if e.gw != nil {
			_ = e.gw.Close()
		}
	}
}

func (h *remoteHub) get(wsID string) (*remoteEntry, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.entries[wsID]
	return e, ok
}

func (h *remoteHub) set(wsID string, e *remoteEntry) *remoteEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	prev := h.entries[wsID]
	h.entries[wsID] = e
	return prev
}

func (h *remoteHub) remove(wsID string) *remoteEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	prev := h.entries[wsID]
	delete(h.entries, wsID)
	return prev
}

func remoteStateDir() string {
	return filepath.Join(config.GlobalDevicesDir(), "mobile")
}

func toRemoteDevices(list []mobile.Device) []RemoteDevice {
	out := make([]RemoteDevice, 0, len(list))
	for _, d := range list {
		out = append(out, RemoteDevice{
			ID:        d.ID,
			Name:      d.Name,
			CreatedAt: d.CreatedAt,
			LastSeen:  d.LastSeen,
			Previews:  d.Previews,
			UserAgent: d.UserAgent,
		})
	}
	return out
}

func toRemotePending(list []mobile.Pending) []RemotePendingDevice {
	out := make([]RemotePendingDevice, 0, len(list))
	for _, p := range list {
		out = append(out, RemotePendingDevice{
			ID:        p.ID,
			Name:      p.Name,
			Code:      p.Code,
			UserAgent: p.UserAgent,
			Remote:    p.Remote,
			ExpiresAt: p.Expires.Unix(),
		})
	}
	return out
}

func buildRemotePairing(gw *mobile.Gateway) (*RemotePairing, error) {
	pairURL, exp := gw.PairingURL()
	qrData, err := mobile.QRDataURL(pairURL)
	if err != nil {
		return nil, err
	}
	return &RemotePairing{
		URL:       pairURL,
		QRDataURL: qrData,
		ExpiresAt: exp.Unix(),
	}, nil
}

func (c *controllerV1) remoteStatus(wsID string, includePairing bool) (RemoteStatus, error) {
	lanAddrs, _ := mobile.HomeNetworkAddresses()
	if lanAddrs == nil {
		lanAddrs = []mobile.HomeNetworkAddress{}
	}
	st := RemoteStatus{
		Mode:         "off",
		URLs:         []string{},
		LANAddresses: lanAddrs,
		Pending:      []RemotePendingDevice{},
		Devices:      []RemoteDevice{},
	}

	e, ok := c.server.remoteManager().get(wsID)
	if !ok || e.gw == nil {
		if auth, err := mobile.LoadAuth(remoteStateDir()); err == nil {
			st.Devices = toRemoteDevices(auth.Devices())
		}
		return st, nil
	}

	gw := e.gw
	st.Running = true
	st.SelectedLAN = e.selectedLAN
	st.URLs = gw.URLs()
	if st.URLs == nil {
		st.URLs = []string{}
	}
	st.Fingerprint = gw.Fingerprint()
	st.RelayHost = gw.RelayHost()
	st.RelayConnected = gw.RelayConnected()
	st.Pending = toRemotePending(gw.Auth.PendingList())
	st.Devices = toRemoteDevices(gw.Auth.Devices())

	switch {
	case gw.UsesFunnel():
		st.Mode = "funnel"
	case gw.UsesRelay():
		st.Mode = "relay"
	case e.lan:
		st.Mode = "lan"
	default:
		st.Mode = "local"
	}

	if includePairing {
		p, err := buildRemotePairing(gw)
		if err != nil {
			return st, err
		}
		st.Pairing = p
	}
	return st, nil
}

func (c *controllerV1) handleGetWorkspaceRemote(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	st, err := c.remoteStatus(id, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, st)
}

