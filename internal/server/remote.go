package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/mobile"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/tsfunnel"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
)

// RemotePairing holds a short-lived pairing URL and its SVG QR data URL.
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

// RemoteWANProviders describes which internet-facing transports are available on this host.
type RemoteWANProviders struct {
	Cloudflared bool   `json:"cloudflared"`
	Tailscale   bool   `json:"tailscale"`
	RelayURL    string `json:"relay_url,omitempty"`
}

// RemoteStatus describes the phone control gateway state for a workspace.
type RemoteStatus struct {
	Running        bool                        `json:"running"`
	Mode           string                      `json:"mode"`
	URLs           []string                    `json:"urls"`
	Fingerprint    string                      `json:"fingerprint,omitempty"`
	RelayHost      string                      `json:"relay_host,omitempty"`
	RelayConnected bool                        `json:"relay_connected"`
	WANProvider    string                      `json:"wan_provider,omitempty"`
	WANProviders   RemoteWANProviders          `json:"wan_providers"`
	LANAddresses   []mobile.HomeNetworkAddress `json:"lan_addresses"`
	SelectedLAN    string                      `json:"selected_lan,omitempty"`
	Pending        []RemotePendingDevice       `json:"pending"`
	Devices        []RemoteDevice              `json:"devices"`
	Pairing        *RemotePairing              `json:"pairing,omitempty"`
}

type remoteStartRequest struct {
	Mode        string `json:"mode,omitempty"`
	LAN         bool   `json:"lan"`
	LANAddress  string `json:"lan_address,omitempty"`
	WANProvider string `json:"wan_provider,omitempty"`
	RelayURL    string `json:"relay_url,omitempty"`
}

type remotePendingDecisionRequest struct {
	Accept bool `json:"accept"`
}

type remotePreviewsRequest struct {
	Enabled bool `json:"enabled"`
}

type remoteEntry struct {
	gw          *mobile.Gateway
	mode        string
	wanProvider string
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

func tailscaleAvailable() bool {
	_, err := exec.LookPath("tailscale")
	return err == nil
}

func (c *controllerV1) configuredRelayURL(wsID string) string {
	ws, err := c.backend.GetWorkspace(wsID)
	if err != nil || ws.Cfg == nil {
		return ""
	}
	if ccfg := ws.Cfg.Config(); ccfg != nil {
		return strings.TrimSpace(ccfg.Tools.Devices.MobileRelayURL)
	}
	return ""
}

func (c *controllerV1) remoteStatus(wsID string, includePairing bool) (RemoteStatus, error) {
	lanAddrs, _ := mobile.HomeNetworkAddresses()
	if lanAddrs == nil {
		lanAddrs = []mobile.HomeNetworkAddress{}
	}
	st := RemoteStatus{
		Mode: "off",
		URLs: []string{},
		WANProviders: RemoteWANProviders{
			Cloudflared: mobile.CloudflaredAvailable(),
			Tailscale:   tailscaleAvailable(),
			RelayURL:    c.configuredRelayURL(wsID),
		},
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
	st.WANProvider = e.wanProvider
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
	case gw.UsesTunnel():
		st.Mode = "tunnel"
		if st.WANProvider == "" {
			st.WANProvider = "cloudflared"
		}
	case gw.UsesFunnel():
		st.Mode = "funnel"
		if st.WANProvider == "" {
			st.WANProvider = "tailscale"
		}
	case gw.UsesRelay():
		st.Mode = "relay"
		if st.WANProvider == "" {
			st.WANProvider = "relay"
		}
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

func (c *controllerV1) handlePostWorkspaceRemoteStart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ws, err := c.backend.GetWorkspace(id)
	if err != nil {
		c.handleError(w, r, err)
		return
	}

	var req remoteStartRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
			http.Error(w, "invalid JSON body", http.StatusBadRequest)
			return
		}
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		if req.LAN {
			mode = "lan"
		} else {
			mode = "local"
		}
	}
	wanProvider := strings.ToLower(strings.TrimSpace(req.WANProvider))
	switch mode {
	case "local":
		req.LAN = false
	case "lan":
		req.LAN = true
	case "tunnel":
		mode = "wan"
		wanProvider = "cloudflared"
	case "funnel":
		mode = "wan"
		wanProvider = "tailscale"
	case "relay":
		mode = "wan"
		wanProvider = "relay"
	case "wan":
		if wanProvider == "" {
			wanProvider = "auto"
		}
	default:
		http.Error(w, "invalid mode", http.StatusBadRequest)
		return
	}

	if mode == "lan" && req.LANAddress != "" && !mobile.IsHomeNetworkAddress(req.LANAddress) {
		http.Error(w, "invalid LAN address", http.StatusBadRequest)
		return
	}

	if e, ok := c.server.remoteManager().get(id); ok && e.gw != nil {
		// Already running with matching network selection; return current status + fresh QR.
		if e.mode == mode && e.lan == req.LAN && e.selectedLAN == req.LANAddress && (mode != "wan" || e.wanProvider == wanProvider || wanProvider == "auto") {
			st, err := c.remoteStatus(id, true)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			jsonEncode(w, st)
			return
		}
	}

	backendAPI, events, preview, err := mobile.FromApp(ws.App)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	opts := mobile.Options{
		StateDir: remoteStateDir(),
		Version:  version.Version,
		Backend:  backendAPI,
		Events:   events,
		Preview:  preview,
	}
	if preview != nil {
		opts.Screen = mobile.DesktopScreen()
	}
	if ws.Cfg != nil {
		if ccfg := ws.Cfg.Config(); ccfg != nil {
			dev := ccfg.Tools.Devices
			opts.Listen = dev.MobileListen
			opts.LAN = dev.MobileLAN
			opts.Hosts = dev.MobileHosts
			opts.TLSCert = dev.MobileTLSCert
			opts.TLSKey = dev.MobileTLSKey
			opts.RelayURL = dev.MobileRelayURL
			opts.RelayTokenFile = dev.MobileRelayTokenFile
		}
	}

	if reqRelay := strings.TrimSpace(req.RelayURL); reqRelay != "" {
		opts.RelayURL = reqRelay
	}

	if mode == "wan" && wanProvider == "auto" {
		switch {
		case tailscaleAvailable() && tsfunnel.Inspect(r.Context(), tsfunnel.CLI{}, tsfunnel.SystemServiceState).Ready():
			wanProvider = "tailscale"
		case mobile.CloudflaredAvailable():
			wanProvider = "cloudflared"
		case opts.RelayURL != "":
			wanProvider = "relay"
		default:
			http.Error(w, "no WAN provider available: install cloudflared ('winget install Cloudflare.cloudflared' / 'brew install cloudflared'), sign into Tailscale, or configure a relay URL", http.StatusBadRequest)
			return
		}
	}

	switch mode {
	case "lan":
		opts.LAN = true
		opts.RelayURL = ""
		if req.LANAddress != "" {
			opts.Listen = net.JoinHostPort(req.LANAddress, "0")
		} else if opts.Listen == "" {
			opts.Listen = "0.0.0.0:0"
		}
	case "wan":
		opts.LAN = false
		opts.Listen = "127.0.0.1:0"
		switch wanProvider {
		case "cloudflared", "tailscale":
			opts.RelayURL = ""
		case "relay":
			if strings.TrimSpace(opts.RelayURL) == "" {
				http.Error(w, "relay URL is required for relay mode", http.StatusBadRequest)
				return
			}
		default:
			http.Error(w, "invalid WAN provider", http.StatusBadRequest)
			return
		}
	default:
		opts.LAN = false
		opts.RelayURL = ""
		if opts.Listen == "" {
			opts.Listen = "127.0.0.1:0"
		}
	}

	gw, err := mobile.Start(context.Background(), opts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if mode == "wan" {
		switch wanProvider {
		case "cloudflared":
			if _, err := gw.StartCloudflareTunnel(r.Context()); err != nil {
				_ = gw.Close()
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
		case "tailscale":
			ready := tsfunnel.Inspect(r.Context(), tsfunnel.CLI{}, tsfunnel.SystemServiceState)
			if !ready.Ready() {
				_ = gw.Close()
				msg := string(ready.Problem)
				if msg == "" {
					msg = "Tailscale is not ready; install and sign into Tailscale first"
				}
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			mgr := &tsfunnel.Manager{
				CLI:       tsfunnel.CLI{},
				StateFile: filepath.Join(config.GlobalDevicesDir(), "tailscale-funnel.json"),
			}
			plan, err := mgr.Prepare(r.Context(), ready)
			if err != nil {
				_ = gw.Close()
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var linkMu sync.Mutex
			var link *tsfunnel.Link
			port, err := gw.ServeFunnel(r.Context(), plan.HostHeader(), func() error {
				linkMu.Lock()
				l := link
				linkMu.Unlock()
				if l == nil {
					return nil
				}
				return l.Close()
			})
			if err != nil {
				_ = gw.Close()
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			l, err := mgr.Start(r.Context(), plan, port, tsfunnel.NewProgress())
			if err != nil {
				_ = gw.Close()
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			linkMu.Lock()
			link = l
			linkMu.Unlock()
		}
	}

	if prev := c.server.remoteManager().set(id, &remoteEntry{
		gw:          gw,
		mode:        mode,
		wanProvider: wanProvider,
		lan:         req.LAN,
		selectedLAN: req.LANAddress,
	}); prev != nil && prev.gw != nil {
		_ = prev.gw.Close()
	}

	st, err := c.remoteStatus(id, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, st)
}

func (c *controllerV1) handlePostWorkspaceRemoteStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	if prev := c.server.remoteManager().remove(id); prev != nil && prev.gw != nil {
		_ = prev.gw.Close()
	}
	st, err := c.remoteStatus(id, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, st)
}

func (c *controllerV1) handlePostWorkspaceRemotePair(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	e, ok := c.server.remoteManager().get(id)
	if !ok || e.gw == nil {
		http.Error(w, "remote control is not running", http.StatusConflict)
		return
	}
	p, err := buildRemotePairing(e.gw)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, p)
}

func (c *controllerV1) handlePostWorkspaceRemotePending(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	pid := r.PathValue("pid")
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	var req remotePendingDecisionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	e, ok := c.server.remoteManager().get(id)
	if !ok || e.gw == nil {
		http.Error(w, "remote control is not running", http.StatusConflict)
		return
	}
	if _, err := e.gw.Auth.Decide(pid, req.Accept); err != nil {
		if errors.Is(err, mobile.ErrNotPending) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	st, err := c.remoteStatus(id, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, st)
}

func (c *controllerV1) handlePostWorkspaceRemoteDevicePreviews(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	did := r.PathValue("did")
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	var req remotePreviewsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}

	var auth *mobile.Auth
	if e, ok := c.server.remoteManager().get(id); ok && e.gw != nil {
		auth = e.gw.Auth
	} else {
		var err error
		auth, err = mobile.LoadAuth(remoteStateDir())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if err := auth.SetPreviews(did, req.Enabled); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	st, err := c.remoteStatus(id, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, st)
}

func (c *controllerV1) handleDeleteWorkspaceRemoteDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	did := r.PathValue("did")
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	var auth *mobile.Auth
	if e, ok := c.server.remoteManager().get(id); ok && e.gw != nil {
		auth = e.gw.Auth
	} else {
		var err error
		auth, err = mobile.LoadAuth(remoteStateDir())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if err := auth.Revoke(did); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	st, err := c.remoteStatus(id, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, st)
}

func (c *controllerV1) handleDeleteWorkspaceRemoteDevices(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	var auth *mobile.Auth
	if e, ok := c.server.remoteManager().get(id); ok && e.gw != nil {
		auth = e.gw.Auth
	} else {
		var err error
		auth, err = mobile.LoadAuth(remoteStateDir())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if _, err := auth.RevokeAll(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	st, err := c.remoteStatus(id, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonEncode(w, st)
}
