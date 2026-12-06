package designsync

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/browser"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
)

// PageCapturer renders a URL at a given viewport and returns PNG bytes.
// Tests can inject a deterministic mock; production uses BrowserCapturer.
type PageCapturer interface {
	CaptureURL(ctx context.Context, targetURL string, vp Viewport) ([]byte, error)
}

// BrowserCapturer renders pages in real headless Chromium via internal/browser.
// Screenshots are taken with Session.Screenshot, which runs
// suspendActivityForCapture so the activity overlay never pollutes captures.
type BrowserCapturer struct {
	Options browser.Options
}

// NewBrowserCapturer returns a Chromium capturer configured for deterministic
// headless visual contract captures.
func NewBrowserCapturer() *BrowserCapturer {
	return &BrowserCapturer{
		Options: browser.Options{
			Headless:        true,
			OverlayDisabled: true,
			ActionTimeout:   30 * time.Second,
		},
	}
}

// CaptureURL opens a headless Chromium session, emulates vp, navigates to
// targetURL, waits for fonts, and returns a clean viewport PNG screenshot.
func (c *BrowserCapturer) CaptureURL(ctx context.Context, targetURL string, vp Viewport) ([]byte, error) {
	if strings.TrimSpace(targetURL) == "" {
		return nil, fmt.Errorf("target URL is required")
	}
	if vp.Width <= 0 || vp.Height <= 0 {
		return nil, fmt.Errorf("invalid viewport %dx%d", vp.Width, vp.Height)
	}
	opts := c.Options
	if opts.ActionTimeout <= 0 {
		opts.ActionTimeout = 30 * time.Second
	}
	opts.Headless = true
	opts.OverlayDisabled = true

	mgr := browser.NewManager(opts)
	defer mgr.CloseAll()

	sess, err := mgr.Session("design-contract-guard")
	if err != nil {
		return nil, fmt.Errorf("start chromium session: %w", err)
	}
	defer sess.Close()

	if _, err := sess.RawCDP("Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             vp.Width,
		"height":            vp.Height,
		"deviceScaleFactor": 1,
		"mobile":            vp.Width <= 500,
	}); err != nil {
		return nil, fmt.Errorf("set viewport %dx%d: %w", vp.Width, vp.Height, err)
	}

	if err := sess.Navigate(targetURL); err != nil {
		return nil, fmt.Errorf("navigate to %s: %w", targetURL, err)
	}

	// Wait briefly for web fonts and layout to settle without blocking forever.
	_, _ = sess.Eval(`(async () => { if (document.fonts && document.fonts.ready) { await Promise.race([document.fonts.ready, new Promise(r => setTimeout(r, 1500))]); } return "ready"; })()`)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Session.Screenshot calls suspendActivityForCapture() internally.
	pngBytes, err := sess.Screenshot(false)
	if err != nil {
		return nil, fmt.Errorf("capture screenshot at %s: %w", vp.Name, err)
	}
	return pngBytes, nil
}

// CaptureHTML serves htmlDoc on an ephemeral loopback HTTP server and captures
// it via capturer at the requested viewport.
func CaptureHTML(ctx context.Context, capturer PageCapturer, htmlDoc string, vp Viewport) ([]byte, error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen ephemeral capture server: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(htmlDoc))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	return capturer.CaptureURL(ctx, "http://"+ln.Addr().String()+"/", vp)
}

// RenderDesignHTML builds a self-contained HTML page that renders the design
// page's SVG faithfully at (0,0) with no browser chrome or default margins.
func RenderDesignHTML(doc *design.Doc, pageID string) (string, error) {
	page, err := selectPage(doc, pageID)
	if err != nil {
		return "", err
	}
	svg, err := design.SVG(doc, page, nil)
	if err != nil {
		return "", fmt.Errorf("render design SVG: %w", err)
	}
	bg := page.Background
	if bg == "" {
		bg = "#ffffff"
	}
	return fmt.Sprintf(`<!doctype html>
<html>
<head>
<meta charset="utf-8">
<style>
html, body { margin: 0; padding: 0; background: %s; overflow: hidden; }
svg { display: block; }
</style>
</head>
<body>%s</body>
</html>`, bg, svg), nil
}
