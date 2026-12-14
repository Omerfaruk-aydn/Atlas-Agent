// Package browser drives a real Chrome/Chromium instance over the Chrome
// DevTools Protocol (via chromedp) so the agent's browser tool can navigate,
// click, type, run JavaScript, and take screenshots against a live page --
// the kind of UI verification a headless test suite can't do (visual review,
// exploring a site with no API, following a login flow interactively).
package browser

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/activity"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// Options configures how new sessions are launched and reaped. The
// process-wide manager re-reads them on every GetManager call, so a
// setting the user changes mid-session takes effect on the next launch
// rather than at the next restart.
type Options struct {
	// initialURL is a one-launch navigation intent, never a persistent setting.
	initialURL           string
	OverlayDisabled      bool
	OverlayReducedMotion bool
	IsolateProfiles      bool
	// ExecutablePath is the Chrome/Chromium binary to launch. Empty lets
	// chromedp search the usual install locations.
	ExecutablePath string
	// Headless runs the browser without a visible window.
	Headless bool
	// UserDataDir is the Chrome profile directory to launch with. A
	// profile that persists is what lets the agent act as a signed-in
	// user: cookies written on one run are still there on the next.
	// Empty gets chromedp's throwaway profile, which starts signed out
	// of everything, every time.
	UserDataDir string
	// UseRealProfile copies the user's own Chrome profile into
	// UserDataDir before launching, so the agent starts signed into
	// whatever the user is signed into. See profile.go for why it is a
	// copy and what that costs.
	UseRealProfile bool
	// RealProfilePin names which profile to copy on a machine with
	// several ("Default", "Profile 2"). Empty copies the one the user
	// browsed with last.
	RealProfilePin string
	// RemoteURL is the DevTools endpoint of a browser someone else
	// started (say http://127.0.0.1:9222). Set, it is driven instead of
	// launching one, and ExecutablePath, Headless and UserDataDir no
	// longer apply -- they describe a launch that no longer happens.
	RemoteURL string
	// ActionTimeout bounds a single action (navigate, click, eval...).
	ActionTimeout time.Duration
	// IdleTimeout is how long an unused session is kept open before a
	// later call reaps it. Zero disables reaping.
	IdleTimeout time.Duration
}

// Session drives one open browser tab, kept alive across calls so a
// multi-step flow (navigate, then click, then read the result) operates on
// the same page instead of a fresh one each time.
type Session interface {
	Navigate(url string) error
	Back() error
	Forward() error
	Click(selector string) error
	// ClickAt presses the left button at viewport coordinates in CSS
	// pixels -- the coordinate fallback when a selector click fails
	// but a fresh snapshot still knows where the element is.
	ClickAt(x, y float64) error
	Type(selector, text string) error
	PressKey(name string) error
	Scroll(dx, dy int) error
	Eval(expression string) (string, error)
	Text(selector string) (string, error)
	HTML(selector string) (string, error)
	Screenshot(fullPage bool) ([]byte, error)
	// AnnotatedScreenshot captures the page like Screenshot, then
	// draws a numbered box over each interactive element, labeled
	// with its snapshot ref. The model aims by label, never by pixel
	// arithmetic: every box maps 1:1 onto the returned image.
	AnnotatedScreenshot(fullPage bool) ([]byte, error)
	URL() (string, error)
	// Snapshot returns every currently visible interactive element (or,
	// with full, every one in the document regardless of scroll
	// position), each tagged with a stable ref an action can target
	// instead of a hand-written CSS selector. Refs are assigned lazily
	// and persist across snapshots of the same page, but do not survive
	// a navigation -- the DOM they were attached to is gone.
	Snapshot(full bool) ([]SnapshotElement, error)
	// Images lists every <img> on the page, for finding something to
	// look at more closely (e.g. with Screenshot or an external vision
	// call) rather than guessing a selector.
	Images() ([]ImageInfo, error)
	// ConsoleLogs returns console API calls and uncaught exceptions
	// observed since the session opened, oldest first, bounded to the
	// most recent maxConsoleEntries.
	ConsoleLogs() []ConsoleEntry
	// PendingDialogs returns native JavaScript dialogs (alert/confirm/
	// prompt/beforeunload) waiting on a response, oldest first. A
	// pending dialog blocks the page -- and every subsequent action --
	// until HandleDialog answers it.
	PendingDialogs() []DialogInfo
	// HandleDialog answers the oldest pending dialog. promptText is
	// used only for a prompt() dialog being accepted; ignored otherwise.
	// Returns an error if nothing is pending.
	HandleDialog(accept bool, promptText string) error
	// RawCDP sends a Chrome DevTools Protocol command not covered by
	// the methods above -- an escape hatch, not the common path. See
	// https://chromedevtools.github.io/devtools-protocol/ for method
	// names and parameter shapes.
	RawCDP(method string, params map[string]any) (map[string]any, error)
	// Close releases the underlying browser process. Safe to call more
	// than once.
	Close()
}

// SnapshotElement is one interactive element found by Session.Snapshot.
type SnapshotElement struct {
	Ref   string `json:"ref"`
	Role  string `json:"role"`
	Tag   string `json:"tag"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
	// Rect is the element's bounding box in CSS pixels, for grounding
	// the element on a screenshot (multiply by the device pixel ratio
	// for image pixels). Visible reports whether any part of the box
	// is inside the current viewport.
	Rect    ElementRect `json:"rect"`
	Visible bool        `json:"visible"`
	// State that the model needs to resolve targets and verify effects.
	// Every field is optional so older consumers keep working.
	Context  string `json:"context,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Checked  string `json:"checked,omitempty"`
	Expanded string `json:"expanded,omitempty"`
	Error    string `json:"error,omitempty"`
	Selected bool   `json:"selected,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Focused  bool   `json:"focused,omitempty"`
	Invalid  bool   `json:"invalid,omitempty"`
	Shadow   bool   `json:"shadow,omitempty"`
}

// PageObservation is one observation of the selected page. Document
// changes on every navigation; together with TabID it decides whether an
// earlier observation is still a valid base for a change-focused result.
type PageObservation struct {
	TabID       string            `json:"tab_id,omitempty"`
	Document    string            `json:"doc"`
	URL         string            `json:"url"`
	Title       string            `json:"title"`
	Elements    []SnapshotElement `json:"elements"`
	ScanLimited bool              `json:"scan_limited,omitempty"`
	Error       string            `json:"error,omitempty"`
	Count       int               `json:"count,omitempty"`
}

// ObserveRequest selects what an observation covers.
type ObserveRequest struct {
	Full  bool   `json:"full"`
	Scope string `json:"scope,omitempty"`
	// Identify asks only for the current identity of these refs.
	Identify []string `json:"identify,omitempty"`
}

// RefIdentity is what an observation reported for one ref: its role and
// accessible name. A node keeps its ref when an application reuses it for
// another item, so the pair, not the ref, identifies the target.
type RefIdentity struct {
	Role string `json:"role"`
	Name string `json:"name"`
}

// RefIdentitySession reports the current identity of issued refs without
// dispatching input. A missing entry means the ref is gone.
type RefIdentitySession interface {
	RefIdentities(ctx context.Context, refs []string) (map[string]RefIdentity, error)
}

// ScreenshotRefSession reports identities labeled in the last capture.
// These are captured alongside annotation, not inferred from a later DOM.
type ScreenshotRefSession interface {
	ScreenshotReferences() (ExecutionIdentity, map[string]RefIdentity)
}

var _ RefIdentitySession = (*chromedpSession)(nil)

// RefIdentities reads the current role and name of each ref in the selected
// tab, using the same naming as observation.
func (s *chromedpSession) RefIdentities(ctx context.Context, refs []string) (map[string]RefIdentity, error) {
	for _, ref := range refs {
		if ref == "" || len(ref) > 32 || strings.ContainsAny(ref, `"[]\`) {
			return nil, fmt.Errorf("invalid ref %q", ref)
		}
	}
	params, _ := json.Marshal(ObserveRequest{Identify: refs})
	var raw string
	if err := s.runContext(ctx, chromedp.Evaluate(strings.Replace(observeScript, "__PARAMS__", string(params), 1), &raw)); err != nil {
		return nil, err
	}
	var out struct {
		Identities map[string]*RefIdentity `json:"identities"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("parsing ref identities: %w", err)
	}
	found := map[string]RefIdentity{}
	for ref, id := range out.Identities {
		if id != nil {
			found[ref] = *id
		}
	}
	return found, nil
}

// ObservingSession is implemented by drivers that report document identity
// and container context with their element list.
type ObservingSession interface {
	Observe(ctx context.Context, req ObserveRequest) (PageObservation, error)
}

// ElementRect is a bounding box in CSS pixels, as reported by
// getBoundingClientRect.
type ElementRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Center returns the box center in CSS pixels, the point a coordinate
// fallback click aims at.
func (r ElementRect) Center() (x, y float64) {
	return r.X + r.Width/2, r.Y + r.Height/2
}

// ImageInfo is one <img> found by Session.Images.
type ImageInfo struct {
	Src string `json:"src"`
	Alt string `json:"alt,omitempty"`
}

// ConsoleEntry is one console API call or uncaught exception captured by
// Session.ConsoleLogs.
type ConsoleEntry struct {
	Type string    `json:"type"` // log, warning, error, info, debug, exception, ...
	Text string    `json:"text"`
	Time time.Time `json:"time"`
}

// DialogInfo is one native JavaScript dialog waiting on Session.HandleDialog.
type DialogInfo struct {
	Type          string `json:"type"` // alert, confirm, prompt, beforeunload
	Message       string `json:"message"`
	DefaultPrompt string `json:"default_prompt,omitempty"`
}

// maxConsoleEntries and maxPendingDialogs bound the in-memory buffers a
// long-lived session accumulates, the same way shell's background job
// output is capped -- a chatty page must not grow a session's memory
// without limit.
const (
	maxConsoleEntries = 200
	maxPendingDialogs = 20
)

// observeScript walks the document and open shadow roots for interactive
// elements, dialogs, live regions and invalid fields. A ref is a short
// stable id (data-atlas-ref="e3") assigned the first time an element is
// seen and reused on every later observation of the same page; it does not
// survive a navigation, since that replaces the DOM the attribute was
// attached to. __PARAMS__ receives {full, scope}.
//
//go:embed observe.js
var observeScript string

// imagesScript lists every <img> on the page as a JSON array of
// {src, alt}, capped so a page with thousands of images does not
// flood the response.
const imagesScript = `JSON.stringify(Array.from(document.images).slice(0, 200).map(function(img) {
	return {src: img.src, alt: img.alt || ''};
}))`

// namedKeys maps the tool's friendly key names to chromedp/kb's control
// character encoding for KeyEvent.
var namedKeys = map[string]string{
	"enter":      kb.Enter,
	"tab":        kb.Tab,
	"escape":     kb.Escape,
	"backspace":  kb.Backspace,
	"delete":     kb.Delete,
	"arrowup":    kb.ArrowUp,
	"arrowdown":  kb.ArrowDown,
	"arrowleft":  kb.ArrowLeft,
	"arrowright": kb.ArrowRight,
}

// ResolveKey translates a friendly key name (case-insensitive) into the
// encoding PressKey expects, and reports whether it was recognized.
func ResolveKey(name string) (string, bool) {
	k, ok := namedKeys[name]
	return k, ok
}

// SupportedKeys lists the key names ResolveKey accepts, for error messages.
func SupportedKeys() []string {
	names := make([]string, 0, len(namedKeys))
	for name := range namedKeys {
		names = append(names, name)
	}
	return names
}

type chromedpSession struct {
	activityClosed        bool
	activityManager       *activity.Manager
	activityNative        activity.Renderer
	observedTabs          map[string]bool
	tabRecords            map[string]*TabRecord
	destroyedTabs         map[string]bool
	lastRequestAt         time.Time
	downloads             map[string]browserDownload
	downloadFrames        map[string]bool
	activityEnabled       bool
	activityReducedMotion bool
	activityStopOnce      sync.Once
	activityStatus        activity.StatusPicker
	activityStopWatch     func()
	activityMascot        mascotStream
	pointerHeld           bool
	pointerDragged        bool
	pointerButton         string
	pointerX, pointerY    float64
	// inputMu serializes typed input and protects pending recovery.
	inputMu       sync.Mutex
	inputRecovery *inputRecovery
	// viewports holds recent screenshot grants that pointer input must
	// match; mu guards it.
	viewports            []Viewport
	screenshotReferences map[string]RefIdentity
	screenshotIdentity   ExecutionIdentity
	ctx                  context.Context
	rootCtx              context.Context
	tabCancels           []context.CancelFunc
	cancel               context.CancelFunc
	actionTimeout        time.Duration
	closeOnce            sync.Once
	ownedBrowser         bool

	// mu guards console and dialogs, which the CDP event listener
	// (chromedp.ListenTarget's callback, invoked synchronously and
	// concurrently with whatever action is in flight) appends to.
	mu                        sync.Mutex
	console                   []ConsoleEntry
	dialogs                   []DialogInfo
	network                   []NetworkEntry
	requests                  map[string]time.Time
	requestTrackingIncomplete bool
	activityEndpoint          string
	initialNavigation         string
	callContext               context.Context
	// instance identifies this browser connection; a reconnect is a new
	// session with a new instance, which invalidates evidence from before.
	instance string
}

// browserDialTimeout bounds dialing the browser's DevTools endpoint.
const browserDialTimeout = 60 * time.Second

func newChromedpSession(opts Options) (Session, error) {
	return newChromedpSessionContext(context.Background(), opts)
}

func newChromedpSessionContext(parent context.Context, opts Options) (Session, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	var (
		allocCtx    context.Context
		allocCancel context.CancelFunc
		startupTab  string
	)
	if opts.RemoteURL != "" {
		u, err := url.Parse(opts.RemoteURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss") {
			return nil, errors.New("invalid remote browser endpoint")
		}
		if u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1") {
			startupTab, err = ensureRemoteBrowser(opts)
			if err != nil {
				return nil, err
			}
		}
		if u.Scheme == "ws" || u.Scheme == "wss" {
			allocCtx, allocCancel = chromedp.NewRemoteAllocator(context.Background(), opts.RemoteURL, chromedp.NoModifyURL)
		} else {
			allocCtx, allocCancel = chromedp.NewRemoteAllocator(context.Background(), opts.RemoteURL)
		}
	} else {
		allocOpts := append(
			append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...),
			chromedp.Flag("headless", opts.Headless),
			// chromedp waits 20 seconds for Chrome to print its DevTools
			// address. A cold start on a loaded machine can take longer and
			// failed with "websocket url timeout reached".
			chromedp.WSURLReadTimeout(browserDialTimeout),
		)
		if opts.ExecutablePath != "" {
			allocOpts = append(allocOpts, chromedp.ExecPath(opts.ExecutablePath))
		}
		if opts.UserDataDir != "" {
			// chromedp deletes the profile it made itself; naming one
			// here also tells it to leave the directory alone, which is
			// the whole point -- the logins have to still be there next
			// time.
			allocOpts = append(allocOpts, chromedp.UserDataDir(opts.UserDataDir))
		}
		if opts.UseRealProfile {
			profile, err := snapshotRealProfile(opts.UserDataDir, opts.RealProfilePin)
			if err != nil {
				return nil, err
			}
			allocOpts = append(allocOpts, chromedp.Flag("profile-directory", profile))
		}
		allocCtx, allocCancel = chromedp.NewExecAllocator(context.Background(), allocOpts...)
	}
	var contextOptions []chromedp.ContextOption
	if startupTab != "" {
		contextOptions = append(contextOptions, chromedp.WithTargetID(target.ID(startupTab)))
	}
	// chromedp gives the DevTools dial only ten seconds. A cold Chrome on a
	// loaded or slow machine can need longer to open its debugging port, and
	// the launch timer below still bounds the whole start.
	contextOptions = append(contextOptions, chromedp.WithBrowserOption(chromedp.WithDialTimeout(browserDialTimeout)))
	ctx, cancel := chromedp.NewContext(allocCtx, contextOptions...)
	timeout := opts.ActionTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	stopParent := context.AfterFunc(parent, cancel)
	// Starting a browser may take longer than a single action.
	launchTimer := time.AfterFunc(max(timeout, browserDialTimeout), cancel)
	defer stopParent()
	defer launchTimer.Stop()

	s := &chromedpSession{
		ctx:                   ctx,
		rootCtx:               ctx,
		cancel:                func() { cancel(); allocCancel() },
		actionTimeout:         opts.ActionTimeout,
		ownedBrowser:          opts.RemoteURL == "",
		activityEnabled:       !opts.OverlayDisabled && (!opts.Headless || opts.RemoteURL != ""),
		activityReducedMotion: opts.OverlayReducedMotion,
		activityEndpoint:      opts.RemoteURL,
		initialNavigation:     opts.initialURL,
		instance:              newBrowserInstanceID(),
	}

	// Register reporting before the first destination loads, so startup
	// requests, console messages and dialogs remain observable.
	initialActions := []chromedp.Action{
		chromedp.ActionFunc(func(ctx context.Context) error {
			s.listenBrowserTarget(ctx)
			chromedp.ListenBrowser(ctx, s.handleBrowserEvent)
			return nil
		}),
		runtime.Enable(), page.Enable(), network.Enable(),
	}
	if opts.initialURL != "" && startupTab == "" {
		initialActions = append(initialActions, chromedp.Navigate(opts.initialURL))
	} else if startupTab != "" {
		initialActions = append(initialActions, chromedp.ActionFunc(waitInitialDestination))
	}
	if err := chromedp.Run(ctx, initialActions...); err != nil {
		s.cancel()
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		if opts.RemoteURL != "" {
			return nil, fmt.Errorf("failed to initialize remote browser or load its initial destination: %w", err)
		}
		return nil, fmt.Errorf("failed to initialize browser: %w", err)
	}
	if s.activityEnabled && !opts.Headless {
		// A headless browser has no window for a native overlay to own;
		// the in-page overlay is the only surface there (see the
		// activity mascot test, which runs headless).
		s.activityNative = newNativeBrowserActivity(s)
		if s.activityNative != nil {
			// A reused attached page may carry an older document indicator.
			// Native ownership must never leave a second page cursor behind.
			_ = s.activityEval(activityRemove, nil)
		}
	}

	return s, nil
}

// waitInitialDestination tolerates execution-context replacement during the
// launcher's navigation. Only this read is retried; no navigation is repeated.
func waitInitialDestination(ctx context.Context) error {
	for {
		var ready bool
		err := chromedp.Evaluate(`(location.protocol === 'http:' || location.protocol === 'https:') && document.readyState === 'complete'`, &ready).Do(ctx)
		if err == nil && ready {
			return nil
		}
		if err != nil && !strings.Contains(err.Error(), "Execution context was destroyed") && !strings.Contains(err.Error(), "Cannot find context") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// handleTargetEvent is chromedp's synchronous, non-blocking event
// callback (see chromedp.ListenTarget) -- it must never call an Action
// itself, only record what happened for a later call to read.
func (s *chromedpSession) handleTargetEvent(ev any) {
	switch ev := ev.(type) {
	case *network.EventRequestWillBeSent:
		s.startRequest(string(ev.RequestID))
	case *network.EventResponseReceived:
		if ev.Response != nil {
			s.appendNetwork(NetworkEntry{URL: redactedURL(ev.Response.URL), Status: int(ev.Response.Status), RequestID: string(ev.RequestID), Time: time.Now()})
		}
	case *network.EventLoadingFailed:
		s.appendNetwork(NetworkEntry{RequestID: string(ev.RequestID), Failed: true, Time: time.Now()})
		s.mu.Lock()
		delete(s.requests, string(ev.RequestID))
		s.mu.Unlock()
	case *network.EventLoadingFinished:
		s.mu.Lock()
		delete(s.requests, string(ev.RequestID))
		s.mu.Unlock()
	case *runtime.EventConsoleAPICalled:
		s.appendConsole(ConsoleEntry{Type: string(ev.Type), Text: formatConsoleArgs(ev.Args), Time: time.Now()})
	case *runtime.EventExceptionThrown:
		text := "uncaught exception"
		if ev.ExceptionDetails != nil {
			text = ev.ExceptionDetails.Error()
		}
		s.appendConsole(ConsoleEntry{Type: "exception", Text: text, Time: time.Now()})
	case *page.EventJavascriptDialogOpening:
		s.appendDialog(DialogInfo{Type: string(ev.Type), Message: ev.Message, DefaultPrompt: ev.DefaultPrompt})
	case *page.EventJavascriptDialogClosed:
		s.mu.Lock()
		if len(s.dialogs) > 0 {
			s.dialogs = s.dialogs[1:]
		}
		s.mu.Unlock()
	case *page.EventFrameNavigated:
		if ev.Frame != nil && ev.Frame.ParentID == "" {
			// A committed top-level document cannot retain an old modal.
			s.mu.Lock()
			s.dialogs = nil
			s.mu.Unlock()
		}
	}
}

func (s *chromedpSession) appendConsole(entry ConsoleEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.console = append(s.console, entry)
	if len(s.console) > maxConsoleEntries {
		s.console = s.console[len(s.console)-maxConsoleEntries:]
	}
}

func (s *chromedpSession) appendDialog(d DialogInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dialogs = append(s.dialogs, d)
	if len(s.dialogs) > maxPendingDialogs {
		s.dialogs = s.dialogs[len(s.dialogs)-maxPendingDialogs:]
	}
}

// formatConsoleArgs renders a console call's arguments the way a
// browser devtools panel would: each argument's literal value when
// available, else its object description.
func formatConsoleArgs(args []*runtime.RemoteObject) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		if a == nil {
			continue
		}
		switch {
		case len(a.Value) > 0:
			parts = append(parts, strings.Trim(string(a.Value), `"`))
		case a.Description != "":
			parts = append(parts, a.Description)
		case a.ClassName != "":
			parts = append(parts, a.ClassName)
		}
	}
	return strings.Join(parts, " ")
}

func (s *chromedpSession) run(actions ...chromedp.Action) error {
	timeout := s.actionTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	runCtx, cancel := context.WithTimeout(s.currentContext(), timeout)
	defer cancel()
	parent := s.operationContext()
	if err := parent.Err(); err != nil {
		return s.explainFailure(err)
	}
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	if err := chromedp.Run(runCtx, actions...); err != nil {
		return s.explainFailure(err)
	}
	return nil
}

// runContext is run bounded additionally by ctx, for calls that carry
// their own caller context.
func (s *chromedpSession) runContext(ctx context.Context, actions ...chromedp.Action) error {
	if ctx == nil {
		return s.run(actions...)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	timeout := s.actionTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	runCtx, cancel := context.WithTimeout(s.currentContext(), timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	parent := s.operationContext()
	stopParent := context.AfterFunc(parent, cancel)
	defer stopParent()
	if err := chromedp.Run(runCtx, actions...); err != nil {
		return s.explainFailure(err)
	}
	return nil
}

func (s *chromedpSession) Navigate(url string) error {
	s.mu.Lock()
	initial := s.initialNavigation
	s.initialNavigation = ""
	s.mu.Unlock()
	if initial != "" && initial == url {
		// Startup already completed this exact authorized navigation, including
		// redirects. Do not issue it a second time through the ordinary action.
		return nil
	}
	if err := s.run(chromedp.Navigate(url)); err != nil {
		return err
	}
	// The tab Atlas navigates is the one it works in. A background tab
	// suspends animation frames, which canvas editors render with and
	// target checks wait on, so it is brought to the front.
	_ = s.run(chromedp.ActionFunc(func(ctx context.Context) error {
		return page.BringToFront().Do(ctx)
	}))
	return nil
}

func (s *chromedpSession) Click(selector string) error {
	// Presence check first: fail fast with a stale-ref hint instead of
	// burning the whole action timeout waiting on an element that is
	// not there. The selector is JSON-quoted into the script so quotes
	// in attribute values cannot break out of the string.
	quoted, err := json.Marshal(selector)
	if err != nil {
		return fmt.Errorf("invalid selector %q: %w", selector, err)
	}
	var count int
	if err := s.run(chromedp.Evaluate(
		fmt.Sprintf("document.querySelectorAll(%s).length", quoted), &count,
	)); err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf(
			"no element matches %q -- if this came from a snapshot ref, the page changed since: take a new snapshot",
			selector,
		)
	}
	if count > 1 {
		return fmt.Errorf("ambiguous_target: selector resolves to %d elements", count)
	}
	timeoutMS := int(min(s.actionTimeout, 30*time.Second) / time.Millisecond)
	if timeoutMS <= 0 {
		timeoutMS = 30000
	}
	_, _, err = s.Advanced(s.operationContext(), Request{Action: "semantic_click", Selector: selector, TimeoutMS: timeoutMS})
	return err
}

// ClickAt presses the left button at viewport coordinates in CSS
// pixels -- the coordinate fallback when a selector click fails but a
// fresh snapshot still knows where the element is.
func (s *chromedpSession) ClickAt(x, y float64) error {
	if err := s.recoverInput(s.operationContext()); err != nil {
		return err
	}
	m, id := s.pointerOwner()
	presentPointer(m, id, "aim", x, y)
	err := s.run(chromedp.ActionFunc(func(ctx context.Context) error {
		press := input.DispatchMouseEvent(input.MousePressed, x, y).
			WithButton(input.Left).
			WithClickCount(1)
		if err := press.Do(ctx); err != nil {
			return err
		}
		release := input.DispatchMouseEvent(input.MouseReleased, x, y).
			WithButton(input.Left).
			WithClickCount(1)
		return release.Do(ctx)
	}))
	if err == nil {
		presentPointer(m, id, "click", x, y)
	}
	return err
}

func (s *chromedpSession) Type(selector, text string) error {
	timeoutMS := int(min(s.actionTimeout, 30*time.Second) / time.Millisecond)
	if timeoutMS <= 0 {
		timeoutMS = 30000
	}
	_, _, err := s.Advanced(s.operationContext(), Request{Action: "semantic_type", Selector: selector, Text: text, TimeoutMS: timeoutMS})
	return err
}

func (s *chromedpSession) PressKey(name string) error {
	key, ok := ResolveKey(name)
	if !ok {
		return fmt.Errorf("unsupported key %q (supported: %v)", name, SupportedKeys())
	}
	if err := s.recoverInput(s.operationContext()); err != nil {
		return err
	}
	return s.run(chromedp.KeyEvent(key))
}

func (s *chromedpSession) Back() error {
	return s.run(chromedp.NavigateBack())
}

func (s *chromedpSession) Forward() error {
	return s.run(chromedp.NavigateForward())
}

func (s *chromedpSession) Scroll(dx, dy int) error {
	return s.run(chromedp.Evaluate(fmt.Sprintf("window.scrollBy(%d, %d)", dx, dy), nil))
}

// EvalContext evaluates expression, awaiting a returned promise for at
// most timeout. A promise that waits on a permission prompt or never
// settles returns eval_timeout instead of holding the tool for the whole
// action timeout. The page-side promise itself cannot be canceled.
func (s *chromedpSession) EvalContext(ctx context.Context, expression string, timeout time.Duration) (string, error) {
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 10 * time.Second
	}
	evalCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var result json.RawMessage
	err := s.runContext(evalCtx, chromedp.Evaluate(expression, &result, func(params *runtime.EvaluateParams) *runtime.EvaluateParams {
		return params.WithAwaitPromise(true)
	}))
	if err != nil {
		if ctx.Err() == nil && evalCtx.Err() != nil {
			return "", fmt.Errorf("eval_timeout: the expression did not settle within %s (a pending permission prompt or a promise that never resolves). Nothing else was retried; observe the page, or set advanced.timeout_ms (up to 30000) for a deliberate wait", timeout)
		}
		return "", err
	}
	return string(result), nil
}

func (s *chromedpSession) Eval(expression string) (string, error) {
	var result json.RawMessage
	if err := s.run(chromedp.Evaluate(expression, &result, func(params *runtime.EvaluateParams) *runtime.EvaluateParams {
		return params.WithAwaitPromise(true)
	})); err != nil {
		return "", err
	}
	return string(result), nil
}

func (s *chromedpSession) Text(selector string) (string, error) {
	restore, hideErr := s.suspendActivity()
	if hideErr != nil {
		return "", hideErr
	}
	defer restore()
	var result string
	if err := s.run(chromedp.Text(selector, &result, chromedp.ByQuery)); err != nil {
		return "", err
	}
	return result, nil
}

func (s *chromedpSession) HTML(selector string) (string, error) {
	restore, hideErr := s.suspendActivity()
	if hideErr != nil {
		return "", hideErr
	}
	defer restore()
	var result string
	encodedSelector, _ := json.Marshal(selector)
	script := fmt.Sprintf(`(() => { const e=document.querySelector(%s); if(!e)throw Error('target_missing: HTML target not found'); const clone=e.cloneNode(true); const host=window[Symbol.for('atlas.agent.activity.v1')]?.host; if(host===e)return ''; if(host&&e.contains(host)){const path=[];for(let n=host;n!==e;n=n.parentNode)path.unshift(Array.prototype.indexOf.call(n.parentNode.childNodes,n));let owned=clone;for(const i of path)owned=owned.childNodes[i];owned.remove();} return clone.outerHTML; })()`, encodedSelector)
	if err := s.run(chromedp.Evaluate(script, &result)); err != nil {
		return "", err
	}
	return result, nil
}

func (s *chromedpSession) Screenshot(fullPage bool) ([]byte, error) {
	restore, hideErr := s.suspendActivityForCapture()
	if hideErr != nil {
		return nil, hideErr
	}
	defer restore()
	return s.captureScreenshot(fullPage)
}

func (s *chromedpSession) captureScreenshot(fullPage bool) ([]byte, error) {
	var buf []byte
	if fullPage {
		// Quality 100 keeps the capture a PNG; any lower value makes chromedp
		// return a JPEG, which callers label and decode as PNG.
		if err := s.run(chromedp.FullScreenshot(&buf, 100)); err != nil {
			return nil, err
		}
		return buf, nil
	}
	if err := s.run(chromedp.CaptureScreenshot(&buf)); err != nil {
		return nil, err
	}
	return buf, nil
}

func (s *chromedpSession) URL() (string, error) {
	var url string
	if err := s.run(chromedp.Location(&url)); err != nil {
		return "", err
	}
	return url, nil
}

func (s *chromedpSession) AnnotatedScreenshot(fullPage bool) ([]byte, error) {
	before := s.ExecutionIdentity(s.operationContext())
	s.mu.Lock()
	s.screenshotReferences = nil
	s.mu.Unlock()
	var dpr float64
	if err := s.run(chromedp.Evaluate(`window.devicePixelRatio || 1`, &dpr)); err != nil {
		return nil, fmt.Errorf("reading device pixel ratio: %w", err)
	}
	data, err := s.Screenshot(fullPage)
	if err != nil {
		return nil, err
	}
	elements, err := s.Snapshot(fullPage)
	if err != nil {
		return nil, fmt.Errorf("snapshotting for annotation: %w", err)
	}
	if !fullPage {
		visible := elements[:0]
		for _, el := range elements {
			if el.Visible {
				visible = append(visible, el)
			}
		}
		elements = visible
	}
	data, refs, err := annotateScreenshotPNG(data, elements, dpr, MaxScreenshotWidth)
	if err != nil {
		return nil, err
	}
	if after := s.ExecutionIdentity(s.operationContext()); after == before && after.Document != "" {
		s.mu.Lock()
		s.screenshotIdentity, s.screenshotReferences = after, refs
		s.mu.Unlock()
	}
	return data, nil
}

// ScreenshotReferences returns a copy of the last capture's target grants.
func (s *chromedpSession) ScreenshotReferences() (ExecutionIdentity, map[string]RefIdentity) {
	s.mu.Lock()
	defer s.mu.Unlock()
	refs := make(map[string]RefIdentity, len(s.screenshotReferences))
	for ref, identity := range s.screenshotReferences {
		refs[ref] = identity
	}
	return s.screenshotIdentity, refs
}

func (s *chromedpSession) Snapshot(full bool) ([]SnapshotElement, error) {
	obs, err := s.observe(s.operationContext(), ObserveRequest{Full: full})
	if err != nil {
		return nil, err
	}
	return obs.Elements, nil
}

// Observe returns the current elements with document and tab identity.
func (s *chromedpSession) Observe(ctx context.Context, req ObserveRequest) (PageObservation, error) {
	if len(req.Scope) > 4096 {
		return PageObservation{}, errors.New("scope exceeds limit")
	}
	if err := ctx.Err(); err != nil {
		return PageObservation{}, err
	}
	return s.observe(ctx, req)
}

func (s *chromedpSession) observe(ctx context.Context, req ObserveRequest) (PageObservation, error) {
	restore, hideErr := s.suspendActivity()
	if hideErr != nil {
		return PageObservation{}, hideErr
	}
	defer restore()
	params, _ := json.Marshal(req)
	var raw string
	var tab string
	err := s.runContext(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		if c := chromedp.FromContext(ctx); c != nil && c.Target != nil {
			tab = string(c.Target.TargetID)
		}
		return chromedp.Evaluate(strings.Replace(observeScript, "__PARAMS__", string(params), 1), &raw).Do(ctx)
	}))
	if err != nil {
		return PageObservation{}, err
	}
	var obs PageObservation
	if err := json.Unmarshal([]byte(raw), &obs); err != nil {
		return PageObservation{}, fmt.Errorf("parsing snapshot: %w", err)
	}
	if obs.Error != "" {
		return PageObservation{}, fmt.Errorf("target_resolution_failed: %s (%d matches); refine the scope", obs.Error, obs.Count)
	}
	obs.TabID = tab
	return obs, nil
}

func (s *chromedpSession) Images() ([]ImageInfo, error) {
	restore, hideErr := s.suspendActivity()
	if hideErr != nil {
		return nil, hideErr
	}
	defer restore()
	var raw string
	if err := s.run(chromedp.Evaluate(imagesScript, &raw)); err != nil {
		return nil, err
	}
	var images []ImageInfo
	if err := json.Unmarshal([]byte(raw), &images); err != nil {
		return nil, fmt.Errorf("parsing image list: %w", err)
	}
	return images, nil
}

func (s *chromedpSession) ConsoleLogs() []ConsoleEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ConsoleEntry(nil), s.console...)
}

func (s *chromedpSession) PendingDialogs() []DialogInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]DialogInfo(nil), s.dialogs...)
}

func (s *chromedpSession) HandleDialog(accept bool, promptText string) error {
	s.mu.Lock()
	if len(s.dialogs) == 0 {
		s.mu.Unlock()
		return errors.New("no pending dialog to handle")
	}
	s.mu.Unlock()

	err := s.run(chromedp.ActionFunc(func(ctx context.Context) error {
		return page.HandleJavaScriptDialog(accept).WithPromptText(promptText).Do(ctx)
	}))
	if err != nil {
		return err
	}
	// The closed event removes the actual dialog, including closures from
	// browser UI or another CDP client. Do not remove a newly opened dialog
	// with identical text after the acknowledgement returns.
	return nil
}

func (s *chromedpSession) RawCDP(method string, params map[string]any) (map[string]any, error) {
	if strings.HasPrefix(method, "Input.") {
		if err := s.recoverInput(s.operationContext()); err != nil {
			return nil, err
		}
	}
	m, pointerID := s.pointerOwner()
	if method == "Input.dispatchMouseEvent" && (params["type"] == "mousePressed" || params["type"] == "mouseReleased") {
		s.presentMouseAim(m, pointerID, params)
	}
	switch method {
	case "Page.captureScreenshot", "DOM.getDocument", "DOM.getOuterHTML", "Accessibility.getFullAXTree":
		restore, err := s.suspendActivity()
		if err != nil {
			return nil, err
		}
		defer restore()
	}
	var result map[string]any
	err := s.run(chromedp.ActionFunc(func(ctx context.Context) error {
		c := chromedp.FromContext(ctx)
		if c == nil || c.Target == nil {
			return errors.New("no active browser target")
		}
		return c.Target.Execute(ctx, method, params, &result)
	}))
	if err != nil {
		return nil, err
	}
	if method == "Input.dispatchMouseEvent" {
		s.presentMouseEvent(m, pointerID, params)
	}
	return result, nil
}

func (s *chromedpSession) Close() {
	s.closeOnce.Do(func() {
		_ = s.CloseActivity()
		s.mu.Lock()
		cancels := append([]context.CancelFunc(nil), s.tabCancels...)
		current := s.ctx
		s.mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
		if s.ownedBrowser {
			// Graceful owned-browser shutdown flushes persistent profile data.
			// Attached user browsers retain their existing tab-only cleanup.
			closeCtx := s.rootCtx
			if closeCtx == nil {
				closeCtx = current
			}
			ctx, cancel := context.WithTimeout(closeCtx, 5*time.Second)
			defer cancel()
			_ = chromedp.Cancel(ctx)
		}
		s.cancel()
	})
}

// newSessionFunc lets tests substitute a fake driver instead of launching a
// real browser process.
type newSessionFunc func(Options) (Session, error)

// Manager keeps at most one open Session per chat session ID, so a
// multi-step browser flow within a turn (and across turns of the same
// session) reuses the same tab instead of relaunching Chrome each call.
type Manager struct {
	mu         sync.Mutex
	opts       Options
	newSession newSessionFunc
	sessions   map[string]Session
	lastUsed   map[string]time.Time
	pending    map[string]*pendingSession
	epochs     map[string]uint64
	generation uint64
	connect    func(context.Context, Options) (Session, error)
}

func newManager(opts Options, newSession newSessionFunc) *Manager {
	return &Manager{
		opts:       opts,
		newSession: newSession,
		sessions:   map[string]Session{},
		lastUsed:   map[string]time.Time{},
		pending:    map[string]*pendingSession{},
		epochs:     map[string]uint64{},
		connect: func(ctx context.Context, opts Options) (Session, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return newSession(opts)
		},
	}
}

// NewManager creates an independently owned manager, for example for a
// remote-support host. Closing it never closes the local agent's sessions.
func NewManager(opts Options) *Manager {
	m := newManager(opts, newChromedpSession)
	m.connect = newChromedpSessionContext
	return m
}

var (
	defaultManager     *Manager
	defaultManagerOnce sync.Once
	defaultManagerMu   sync.RWMutex
)

// GetManager returns the process-wide browser manager, built on first
// use and kept for the life of the process so a multi-step flow survives
// the agent's tool list being reassembled mid-session -- as
// shell.GetBackgroundShellManager does for the bash tools.
//
// Every call re-applies opts, because reassembling that tool list is
// exactly how a changed setting arrives. Without this the first opts
// seen won the process, and turning the visible window on or off did
// nothing until the next restart.
func GetManager(opts Options) *Manager {
	defaultManagerOnce.Do(func() {
		defaultManagerMu.Lock()
		defer defaultManagerMu.Unlock()
		defaultManager = newManager(opts, newChromedpSession)
		defaultManager.connect = newChromedpSessionContext
	})
	defaultManager.setOptions(opts)
	return defaultManager
}

// CloseAllSessions closes every open session if a manager was ever
// started, and does nothing if none was. Shutdown uses it rather than
// GetManager so tearing down cannot overwrite the running options with
// a zero value on the way out.
func CloseAllSessions() {
	manager := currentManager()
	if manager == nil {
		return
	}
	manager.CloseAll()
}

// CloseSession closes the browser session for id, if a manager was ever
// started and has one open. Like CloseAllSessions it never starts a
// manager just to find nothing open.
func CloseSession(id string) {
	manager := currentManager()
	if manager == nil {
		return
	}
	manager.Close(id)
}

func currentManager() *Manager {
	defaultManagerMu.RLock()
	defer defaultManagerMu.RUnlock()
	return defaultManager
}

// setOptions adopts opts for sessions launched from here on. A change to
// how the browser is launched cannot reach a process already running, so
// open sessions are closed instead of left contradicting the setting:
// the next action relaunches under what the user actually chose.
func (m *Manager) setOptions(opts Options) {
	m.mu.Lock()

	if m.opts == opts {
		m.mu.Unlock()
		return
	}
	relaunch := m.opts.Headless != opts.Headless ||
		m.opts.OverlayDisabled != opts.OverlayDisabled || m.opts.OverlayReducedMotion != opts.OverlayReducedMotion ||
		m.opts.ExecutablePath != opts.ExecutablePath ||
		m.opts.UserDataDir != opts.UserDataDir ||
		m.opts.RemoteURL != opts.RemoteURL ||
		m.opts.UseRealProfile != opts.UseRealProfile ||
		m.opts.RealProfilePin != opts.RealProfilePin
	relaunch = relaunch || m.opts.IsolateProfiles != opts.IsolateProfiles
	m.opts = opts
	if !relaunch {
		m.mu.Unlock()
		return
	}
	m.generation++
	var retired []retiredSession
	for id := range m.sessions {
		retired = append(retired, m.dropLocked(id))
	}
	m.mu.Unlock()
	m.releaseSessions(retired)
}

// Session returns the open session for id, launching one if none exists.
func (m *Manager) Session(id string) (Session, error) {
	return m.SessionContext(context.Background(), id)
}

// OwnershipResource serializes explicit connections to the same user browser.
func (m *Manager) OwnershipResource(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.RemoteURL != "" {
		hash := sha256.Sum256([]byte(m.opts.RemoteURL))
		return fmt.Sprintf("shared/browser/%x", hash[:16])
	}
	return "browser/" + id
}

// UsesDesktop reports whether browser lifecycle can affect foreground focus.
func (m *Manager) UsesDesktop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.opts.Headless || m.opts.RemoteURL != ""
}

// Close closes the session for id, if one is open. Safe to call when none
// is.
func (m *Manager) Close(id string) {
	m.mu.Lock()
	m.epochs[id]++
	retired := m.dropLocked(id)
	m.mu.Unlock()
	m.releaseSessions([]retiredSession{retired})
}

// CloseAll closes every open session. Called on process shutdown so a
// headless Chrome instance never outlives the agent that launched it.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	m.generation++
	var retired []retiredSession
	for id := range m.sessions {
		retired = append(retired, m.dropLocked(id))
	}
	m.mu.Unlock()
	m.releaseSessions(retired)
}

// reapLocked closes and drops sessions idle for longer than opts.IdleTimeout.
// Called with mu held, on every Session lookup rather than off a background
// goroutine, so a manager nobody is using holds no timers.
func (m *Manager) reapLocked() []retiredSession {
	var retired []retiredSession
	cutoff := time.Now().Add(-m.opts.IdleTimeout)
	for id, last := range m.lastUsed {
		if driver, ok := m.sessions[id].(*chromedpSession); ok {
			driver.mu.Lock()
			busy := driver.callContext != nil && driver.callContext.Err() == nil
			driver.mu.Unlock()
			if busy {
				continue
			}
		}
		// A session whose browser is gone can never act again; handing it
		// out would fail every later call with a bare "context canceled".
		dead := false
		if probe, ok := m.sessions[id].(interface{ disconnected() bool }); ok {
			dead = probe.disconnected()
		}
		if m.pending[id] == nil && (dead || (m.opts.IdleTimeout > 0 && last.Before(cutoff))) {
			retired = append(retired, m.dropLocked(id))
		}
	}
	return retired
}
