package secops

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxOOBHitsPerToken = 8
	maxOOBPathLength   = 512
	oobPollInterval    = 25 * time.Millisecond
)

// OOBHit is one inbound callback observed by the OOB listener.
type OOBHit struct {
	Token      string    `json:"-"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	Query      string    `json:"query,omitempty"`
	RemoteAddr string    `json:"remote_addr"`
	UserAgent  string    `json:"user_agent,omitempty"`
	ReceivedAt time.Time `json:"received_at"`
}

func (h OOBHit) summary() string {
	line := h.Method + " " + h.Path
	if h.Query != "" {
		line += "?" + h.Query
	}
	return fmt.Sprintf("%s from %s at %s", line, h.RemoteAddr, h.ReceivedAt.UTC().Format(time.RFC3339))
}

func splitOOBListen(listen string) (host, port string, err error) {
	host, port, err = net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return "", "", fmt.Errorf("oob listen must be host:port")
	}
	if port == "" {
		return "", "", fmt.Errorf("oob listen port is empty")
	}
	p, convErr := strconv.Atoi(port)
	if convErr != nil || p < 0 || p > 65535 {
		return "", "", fmt.Errorf("oob listen port is invalid")
	}
	return host, port, nil
}

// oobSession is a short-lived inbound HTTP listener used to detect
// out-of-band callbacks from targets during native template checks.
type oobSession struct {
	server   *http.Server
	listener net.Listener
	baseURL  string
	wait     time.Duration
	mu       sync.Mutex
	tokens   map[string]bool
	hits     map[string][]OOBHit
}

func startOOBSession(cfg OOBConfig) (*oobSession, error) {
	norm := cfg.Normalized()
	if err := norm.Validate(); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", norm.Listen)
	if err != nil {
		return nil, fmt.Errorf("starting OOB callback listener on %s: %w", norm.Listen, err)
	}
	base := norm.PublicBase
	if base == "" {
		addr := ln.Addr().String()
		host, port, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("resolving OOB listener address: %w", splitErr)
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		base = "http://" + net.JoinHostPort(host, port)
	}
	session := &oobSession{
		baseURL: strings.TrimRight(base, "/"),
		wait:    time.Duration(norm.WaitMS) * time.Millisecond,
		tokens:  map[string]bool{},
		hits:    map[string][]OOBHit{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", session.handle)
	session.listener = ln
	session.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() { _ = session.server.Serve(ln) }()
	return session, nil
}

func (s *oobSession) handle(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/")
	segment := trimmed
	if i := strings.IndexByte(trimmed, '/'); i >= 0 {
		segment = trimmed[:i]
	}
	if segment == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.mu.Lock()
	known := s.tokens[segment]
	if known && len(s.hits[segment]) < maxOOBHitsPerToken {
		hit := OOBHit{
			Token:      segment,
			Method:     r.Method,
			Path:       truncateText(r.URL.Path, maxOOBPathLength),
			Query:      truncateText(r.URL.RawQuery, maxOOBPathLength),
			RemoteAddr: r.RemoteAddr,
			UserAgent:  truncateText(r.UserAgent(), 256),
			ReceivedAt: time.Now().UTC(),
		}
		s.hits[segment] = append(s.hits[segment], hit)
	}
	s.mu.Unlock()
	if !known {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "ok")
}

func (s *oobSession) NewToken() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		now := time.Now().UnixNano()
		return fmt.Sprintf("%016x", now)
	}
	token := hex.EncodeToString(buf[:])
	s.mu.Lock()
	s.tokens[token] = true
	s.mu.Unlock()
	return token
}

func (s *oobSession) CallbackURL(token string) string {
	return s.baseURL + "/" + token
}

func (s *oobSession) CallbackHost(token string) string {
	if u, err := url.Parse(s.CallbackURL(token)); err == nil {
		return u.Host
	}
	return s.baseURL
}

// Hits returns the callbacks observed for a token so far.
func (s *oobSession) Hits(token string) []OOBHit {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]OOBHit(nil), s.hits[token]...)
	return out
}

// Wait polls until a callback for token arrives or the wait window ends.
func (s *oobSession) Wait(ctx context.Context, token string) []OOBHit {
	return s.WaitFor(ctx, token, s.wait)
}

// WaitFor is Wait with an explicit wait window.
func (s *oobSession) WaitFor(ctx context.Context, token string, wait time.Duration) []OOBHit {
	if wait <= 0 {
		wait = s.wait
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		if hits := s.Hits(token); len(hits) > 0 {
			return hits
		}
		ticker := time.NewTicker(oobPollInterval)
		select {
		case <-ctx.Done():
			ticker.Stop()
			return nil
		case <-deadline.C:
			ticker.Stop()
			return s.Hits(token)
		case <-ticker.C:
			ticker.Stop()
			if hits := s.Hits(token); len(hits) > 0 {
				return hits
			}
		}
	}
}

func (s *oobSession) Close() error {
	if s == nil || s.server == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := s.server.Shutdown(ctx)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
