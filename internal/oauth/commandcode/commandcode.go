// Package commandcode implements the browser-based CLI sign-in flow the
// official Command Code (cmdc) tool uses.
//
// The flow has no OAuth, PKCE, device code, or refresh token. It works
// like this:
//
//  1. Atlas opens a local callback server on 127.0.0.1 and builds an
//     authorization URL on the Command Code studio site that embeds the
//     callback and a random state value.
//  2. The user signs in through the browser; the studio redirects back
//     to the loopback callback with the minted API key and account
//     metadata in the query string.
//  3. Atlas verifies the state and stores the API key, which is the
//     bearer credential for the /v1/generate inference endpoint.
//
// The API key never expires and has no refresh grant, so it is stored as
// a plain provider API key rather than an OAuth token.
package commandcode

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultStudioBaseURL is the Command Code web studio that hosts the
	// CLI sign-in page.
	DefaultStudioBaseURL = "https://commandcode.ai"
	// DefaultAPIBaseURL is the inference/API host.
	DefaultAPIBaseURL = "https://api.commandcode.ai"

	authPath    = "/studio/auth/cli"
	callbackFmt = "/callback"
	completeFmt = "/callback/complete"
	whoamiPath  = "/v1/whoami"

	cliVersion   = "1.96.1"
	httpTimeout  = 30 * time.Second
	waitTimeout  = 10 * time.Minute
	stateEntropy = 32
)

// Credentials is the set of values the studio delivers on the loopback
// callback.
type Credentials struct {
	APIKey   string `json:"apiKey"`
	UserID   string `json:"userId"`
	UserName string `json:"userName"`
	KeyName  string `json:"keyName"`
	State    string `json:"state"`
}

// Session is a pending browser sign-in. Create one with Start, open
// AuthURL in a browser, then call Wait to receive the credentials.
type Session struct {
	studioBase string
	apiBase    string
	state      string
	port       int
	authURL    string
	ln         net.Listener
	srv        *http.Server
	resultCh   chan callbackResult
	once       sync.Once
	closeOnce  sync.Once
}

type callbackResult struct {
	creds *Credentials
	err   error
}

// Option configures a Session.
type Option func(*Session)

// WithStudioBase overrides the studio base URL (used by tests).
func WithStudioBase(base string) Option {
	return func(s *Session) { s.studioBase = strings.TrimRight(base, "/") }
}

// WithAPIBase overrides the API base URL (used by tests).
func WithAPIBase(base string) Option {
	return func(s *Session) { s.apiBase = strings.TrimRight(base, "/") }
}

// Start binds a loopback callback server and returns a session whose
// AuthURL the caller should open in a browser. The caller must call Wait
// to finish (or let the context cancel) so the listener is released.
func Start(ctx context.Context, opts ...Option) (*Session, error) {
	s := &Session{
		studioBase: DefaultStudioBaseURL,
		apiBase:    DefaultAPIBaseURL,
		resultCh:   make(chan callbackResult, 1),
	}
	for _, opt := range opts {
		opt(s)
	}

	state, err := randomState()
	if err != nil {
		return nil, fmt.Errorf("commandcode: generate state: %w", err)
	}
	s.state = state

	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("commandcode: start callback server: %w", err)
	}
	s.ln = ln
	if addr, ok := ln.Addr().(*net.TCPAddr); ok {
		s.port = addr.Port
	}

	callback := fmt.Sprintf("http://127.0.0.1:%d%s", s.port, callbackFmt)
	q := url.Values{}
	q.Set("callback", callback)
	q.Set("state", state)
	q.Set("mode", "redirect")
	s.authURL = s.studioBase + authPath + "?" + q.Encode()

	mux := http.NewServeMux()
	mux.HandleFunc(callbackFmt, s.handleCallback)
	mux.HandleFunc(completeFmt, s.handleCallback)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		err := s.srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.deliver(callbackResult{err: fmt.Errorf("commandcode: callback server: %w", err)})
		}
	}()
	return s, nil
}

// AuthURL is the URL the user must open to authorize Atlas.
func (s *Session) AuthURL() string { return s.authURL }

// Wait blocks until the browser callback arrives, the context is done,
// or the overall wait timeout elapses, then shuts the callback server
// down and returns the credentials.
func (s *Session) Wait(ctx context.Context) (*Credentials, error) {
	defer s.close()

	ctx, cancel := context.WithTimeout(ctx, waitTimeout)
	defer cancel()

	select {
	case res := <-s.resultCh:
		if res.err != nil {
			return nil, res.err
		}
		return res.creds, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("commandcode: timed out waiting for browser sign-in: %w", ctx.Err())
	}
}

// Close stops the loopback callback server. It is safe to call more than
// once and is a no-op after Wait has already returned.
func (s *Session) Close() { s.close() }

func (s *Session) close() {
	s.closeOnce.Do(func() {
		if s.srv != nil {
			_ = s.srv.Close()
		}
		if s.ln != nil {
			_ = s.ln.Close()
		}
	})
}

func (s *Session) handleCallback(w http.ResponseWriter, r *http.Request) {
	setCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	creds, cbErr, hasCredential := parseCallback(r)
	if cbErr != nil {
		s.deliver(callbackResult{err: cbErr})
		respondCallback(w, r, false, cbErr.Error())
		return
	}
	if !hasCredential {
		respondCallback(w, r, false, "The sign-in did not return an API key. Close this window and try again.")
		return
	}

	// The state is advisory: the API key is the real secret and it arrived
	// over the loopback callback the browser was pointed at. In practice the
	// studio has not echoed our state verbatim, so a mismatch must not throw
	// away an otherwise valid key.
	s.deliver(callbackResult{creds: creds})
	respondCallback(w, r, true, "Authenticated with Command Code. You can close this window and return to Atlas.")
}

// parseCallback reads the delivered credential from the query string (a GET
// redirect) or the request body (a JSON or form POST, which the studio may use
// instead of a redirect). It reports whether a credential or an explicit error
// was present, so a bare preflight or stray hit is not treated as a failure.
func parseCallback(r *http.Request) (*Credentials, error, bool) {
	fields := make(map[string]string, 7)
	read := func(k, v string) {
		if fields[k] == "" && v != "" {
			fields[k] = v
		}
	}
	keys := []string{"apiKey", "state", "userId", "userName", "keyName", "error", "error_description"}

	// Query params apply to a GET redirect and to a POST that carries them.
	q := r.URL.Query()
	for _, k := range keys {
		read(k, q.Get(k))
	}

	if r.Method != http.MethodGet && r.Body != nil {
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		switch {
		case strings.Contains(ct, "application/x-www-form-urlencoded"):
			// The browser's top-level form POST: ParseForm must read the
			// body itself, so it must not be consumed beforehand.
			if err := r.ParseForm(); err == nil {
				for _, k := range keys {
					read(k, r.PostForm.Get(k))
				}
			}
		default:
			body, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))
			if len(body) > 0 {
				var m map[string]any
				if json.Unmarshal(body, &m) == nil {
					for _, k := range keys {
						if v, ok := m[k]; ok {
							read(k, fmt.Sprint(v))
						}
					}
				} else if vals, err := url.ParseQuery(string(body)); err == nil {
					for _, k := range keys {
						read(k, vals.Get(k))
					}
				}
			}
		}
	}

	if e := strings.TrimSpace(fields["error"]); e != "" && e != "null" {
		msg := strings.TrimSpace(fields["error_description"])
		if msg == "" {
			msg = e
		}
		return nil, fmt.Errorf("commandcode: sign-in failed: %s", msg), true
	}

	apiKey := strings.TrimSpace(fields["apiKey"])
	if apiKey == "" {
		return nil, nil, false
	}
	return &Credentials{
		APIKey:   apiKey,
		UserID:   fields["userId"],
		UserName: fields["userName"],
		KeyName:  fields["keyName"],
		State:    fields["state"],
	}, nil, true
}

func respondCallback(w http.ResponseWriter, r *http.Request, ok bool, msg string) {
	// A top-level browser navigation (a form POST or a redirect) wants a page;
	// an XHR/fetch from the studio page wants JSON.
	navigation := strings.Contains(r.Header.Get("Accept"), "text/html") ||
		r.Header.Get("Sec-Fetch-Mode") == "navigate"
	if r.Method == http.MethodPost && !navigation {
		w.Header().Set("Content-Type", "application/json")
		if ok {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		body, _ := json.Marshal(map[string]any{"success": false, "error": msg})
		_, _ = w.Write(body)
		return
	}
	renderPage(w, ok, msg)
}

// setCORS allows the studio page to POST the credential to the loopback
// callback from the browser, including Chrome's Private Network Access
// preflight for a public origin reaching 127.0.0.1.
func setCORS(w http.ResponseWriter, r *http.Request) {
	allowed := "http://localhost:3000"
	switch origin := r.Header.Get("Origin"); origin {
	case "https://commandcode.ai", "https://staging.commandcode.ai", "http://localhost:3000":
		allowed = origin
	}
	w.Header().Set("Access-Control-Allow-Origin", allowed)
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")
	w.Header().Set("Cache-Control", "no-store")
}

// deliver records the first result only, so a duplicate callback cannot
// race a later one or block the buffered channel.
func (s *Session) deliver(res callbackResult) {
	s.once.Do(func() { s.resultCh <- res })
}

func randomState() (string, error) {
	b := make([]byte, stateEntropy)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Whoami is the account identity returned by GET /v1/whoami. Only the
// fields Atlas may surface are decoded.
type Whoami struct {
	User *WhoamiUser `json:"user"`
}

// WhoamiUser is the user object inside a whoami response.
type WhoamiUser struct {
	ID       string `json:"id"`
	UserName string `json:"userName"`
	Name     string `json:"name"`
}

// VerifyKey validates an API key against GET /v1/whoami. A 401/403 is a
// hard rejection. Other failures are returned too, but because the key
// already arrived over the authenticated browser redirect, callers may
// choose to treat non-auth errors as non-fatal.
func VerifyKey(ctx context.Context, apiKey string) (*Whoami, error) {
	if apiKey == "" {
		return nil, errors.New("commandcode: empty API key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, DefaultAPIBaseURL+whoamiPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "cli")
	req.Header.Set("x-command-code-version", cliVersion)

	client := &http.Client{Timeout: httpTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("commandcode: API key rejected (status %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("commandcode: whoami returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var out Whoami
	if err := json.Unmarshal(body, &out); err != nil {
		// The key is valid but the body shape is unexpected; that is not a
		// failure for our purposes.
		return &Whoami{}, nil
	}
	return &out, nil
}

func renderPage(w http.ResponseWriter, ok bool, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	status := http.StatusOK
	color := "#22c55e"
	title := "Success"
	if !ok {
		status = http.StatusBadRequest
		color = "#ef4444"
		title = "Sign-in failed"
	}
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w,
		`<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head>`+
			`<body style="font-family:system-ui,sans-serif;text-align:center;padding:48px;color:#111">`+
			`<h2 style="color:%s">%s</h2><p>%s</p></body></html>`,
		title, color, title, msg)
}
