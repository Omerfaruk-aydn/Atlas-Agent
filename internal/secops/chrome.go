package secops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

const chromeStartupTimeout = 30 * time.Second

// findChromeBrowser returns the path of an installed Chromium-based browser
// (Chrome, Edge, Chromium or Brave) or an empty string.
func findChromeBrowser() string {
	for _, env := range []string{"ATLAS_CHROME_PATH", "CHROME_PATH", "CHROME_BIN"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			if info, err := os.Stat(value); err == nil && !info.IsDir() {
				return value
			}
		}
	}
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		programFiles := os.Getenv("ProgramFiles")
		programFilesX86 := os.Getenv("ProgramFiles(x86)")
		localAppData := os.Getenv("LocalAppData")
		for _, base := range []string{programFiles, programFilesX86, localAppData} {
			if base == "" {
				continue
			}
			candidates = append(candidates,
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "Chromium", "Application", "chrome.exe"),
				filepath.Join(base, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
			)
		}
	case "darwin":
		candidates = append(candidates,
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		)
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"} {
			if path, err := exec.LookPath(name); err == nil {
				candidates = append(candidates, path)
			}
		}
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// BrowserAvailable reports whether a Chromium-based browser was found.
func BrowserAvailable() bool { return findChromeBrowser() != "" }

// headlessBrowser owns a recording proxy and a headless browser process
// routed through it. Every request, including page subresources and
// JavaScript-initiated calls, passes the scope authorization callback.
type headlessBrowser struct {
	ctx    context.Context
	cancel context.CancelFunc
	proxy  *RecordingProxy
	chrome string
	closed bool
}

func startHeadlessBrowser(parent context.Context, root string, authorize func(string) error, opts ProxyOptions) (*headlessBrowser, error) {
	chromePath := findChromeBrowser()
	if chromePath == "" {
		return nil, fmt.Errorf("Chrome, Edge, Chromium or Brave is required for browser automation; install one or set ATLAS_CHROME_PATH")
	}
	if opts.Listen == "" {
		opts.Listen = "127.0.0.1:0"
	}
	proxy, err := StartRecordingProxy(parent, root, authorize, opts)
	if err != nil {
		return nil, err
	}
	allocOpts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	allocOpts = append(allocOpts,
		chromedp.ExecPath(chromePath),
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("ignore-certificate-errors", true),
		chromedp.Flag("proxy-server", proxy.URL()),
		chromedp.Flag("proxy-bypass-list", "<-loopback>"),
		chromedp.Flag("window-size", "1280,900"),
		chromedp.WSURLReadTimeout(chromeStartupTimeout),
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx, chromedp.WithBrowserOption(chromedp.WithDialTimeout(chromeStartupTimeout)))
	stopParent := context.AfterFunc(parent, func() {
		cancelBrowser()
		cancelAlloc()
	})
	if err := chromedp.Run(browserCtx); err != nil {
		stopParent()
		cancelBrowser()
		cancelAlloc()
		_ = proxy.Close()
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		return nil, fmt.Errorf("starting headless browser: %w", err)
	}
	return &headlessBrowser{
		ctx: browserCtx,
		cancel: func() {
			stopParent()
			cancelBrowser()
			cancelAlloc()
		},
		proxy:  proxy,
		chrome: chromePath,
	}, nil
}

// Close terminates the browser and recording proxy. It is safe to call more
// than once; the proxy traffic log remains available afterwards.
func (h *headlessBrowser) Close() {
	if h == nil || h.closed {
		return
	}
	h.closed = true
	h.cancel()
	_ = h.proxy.Close()
}

// TrafficLog returns the recorded proxy traffic.
func (h *headlessBrowser) TrafficLog() TrafficLog {
	if h == nil || h.proxy == nil {
		return TrafficLog{}
	}
	return h.proxy.Log()
}
