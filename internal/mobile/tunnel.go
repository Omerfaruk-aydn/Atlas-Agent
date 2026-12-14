package mobile

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var tryCloudflareRe = regexp.MustCompile(`https://([a-z0-9-]+\.trycloudflare\.com)`)

type tunnelTarget struct {
	host    atomic.Pointer[string]
	ln      net.Listener
	srv     *http.Server
	onClose func() error
	once    sync.Once
	err     error
}

func (tt *tunnelTarget) close() error {
	tt.once.Do(func() {
		if tt.onClose != nil {
			tt.err = tt.onClose()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tt.srv.Shutdown(ctx)
		_ = tt.ln.Close()
	})
	return tt.err
}

// UsesTunnel reports whether phones reach this gateway through an external WAN tunnel.
func (g *Gateway) UsesTunnel() bool { return g.tunnel.Load() != nil }

// TunnelURL returns the active public tunnel URL, or "".
func (g *Gateway) TunnelURL() string {
	tt := g.tunnel.Load()
	if tt == nil {
		return ""
	}
	h := tt.host.Load()
	if h == nil || *h == "" {
		return ""
	}
	return "https://" + *h
}

// CloudflaredAvailable reports whether the cloudflared CLI is on PATH.
func CloudflaredAvailable() bool {
	_, err := exec.LookPath("cloudflared")
	return err == nil
}

// serveTunnel opens a loopback HTTP listener that accepts requests for the
// given public hostname (or dynamically populated once the tunnel URL arrives).
func (g *Gateway) serveTunnel(ctx context.Context, initialHost string) (*tunnelTarget, int, error) {
	if g.opts.RelayURL != "" {
		return nil, 0, errors.New("phone gateway already uses a relay")
	}
	if g.UsesFunnel() {
		return nil, 0, errors.New("phone gateway already serves a Tailscale Funnel")
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	tt := &tunnelTarget{ln: ln}
	if initialHost != "" {
		h := strings.ToLower(strings.TrimSpace(initialHost))
		tt.host.Store(&h)
	}
	var cachedMu sync.Mutex
	var cachedHost string
	var cachedHandler http.Handler

	tt.srv = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hp := tt.host.Load()
			if hp == nil || *hp == "" {
				http.Error(w, "tunnel not ready", http.StatusServiceUnavailable)
				return
			}
			host := *hp
			if ip := tunnelClientIP(r); ip != "" {
				r.RemoteAddr = net.JoinHostPort(ip, "0")
			}
			cachedMu.Lock()
			if cachedHandler == nil || cachedHost != host {
				cachedHost = host
				cachedHandler = g.handlerForHost(host)
			}
			h := cachedHandler
			cachedMu.Unlock()
			h.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	if !g.tunnel.CompareAndSwap(nil, tt) {
		_ = ln.Close()
		return nil, 0, errors.New("phone gateway already serves a tunnel")
	}
	go func() {
		if err := tt.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			g.opts.Logger.Error("Phone tunnel listener stopped", "error", err)
		}
	}()
	return tt, ln.Addr().(*net.TCPAddr).Port, nil
}

func tunnelClientIP(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		if ip := net.ParseIP(cf); ip != nil {
			return ip.String()
		}
	}
	return forwardedClient(r)
}

// StartCloudflareTunnel launches a Cloudflare Quick Tunnel (`cloudflared tunnel --url`)
// pointing at a dedicated loopback listener and returns its public HTTPS URL.
func (g *Gateway) StartCloudflareTunnel(ctx context.Context) (string, error) {
	bin, err := exec.LookPath("cloudflared")
	if err != nil {
		return "", errors.New("cloudflared is not installed (install with 'winget install Cloudflare.cloudflared' or 'brew install cloudflared')")
	}
	tt, port, err := g.serveTunnel(ctx, "")
	if err != nil {
		return "", err
	}

	cleanupTarget := func() {
		if g.tunnel.CompareAndSwap(tt, nil) {
			_ = tt.close()
		}
	}

	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, bin, "tunnel", "--no-autoupdate", "--url", fmt.Sprintf("http://127.0.0.1:%d", port))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		procCancel()
		cleanupTarget()
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		procCancel()
		cleanupTarget()
		return "", err
	}
	if err := cmd.Start(); err != nil {
		procCancel()
		cleanupTarget()
		return "", fmt.Errorf("start cloudflared: %w", err)
	}

	tt.onClose = func() error {
		procCancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil
	}

	urlCh := make(chan string, 1)
	errCh := make(chan error, 1)
	scan := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			line := sc.Text()
			if m := tryCloudflareRe.FindStringSubmatch(line); len(m) == 2 {
				select {
				case urlCh <- m[1]:
				default:
				}
			}
		}
	}
	go scan(stdout)
	go scan(stderr)
	go func() {
		if waitErr := cmd.Wait(); waitErr != nil {
			select {
			case errCh <- waitErr:
			default:
			}
		}
	}()

	waitCtx, waitCancel := context.WithTimeout(ctx, 25*time.Second)
	defer waitCancel()

	select {
	case host := <-urlCh:
		if err := checkHostname(host); err != nil {
			cleanupTarget()
			return "", fmt.Errorf("invalid tunnel hostname %q: %w", host, err)
		}
		tt.host.Store(&host)
		return "https://" + host, nil
	case waitErr := <-errCh:
		cleanupTarget()
		return "", fmt.Errorf("cloudflared exited before publishing tunnel URL: %w", waitErr)
	case <-waitCtx.Done():
		cleanupTarget()
		return "", fmt.Errorf("timed out waiting for cloudflared tunnel URL: %w", waitCtx.Err())
	}
}
