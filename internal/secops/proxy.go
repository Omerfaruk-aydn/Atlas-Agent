package secops

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultProxyMaxRecords = 250
	maxProxyMaxRecords     = 1000
	defaultProxyBodyBytes  = 64 << 10
	maxProxyBodyBytes      = 1 << 20
	maxProxyRequestBody    = 2 << 20
)

// ProxyOptions configures the local recording proxy.
type ProxyOptions struct {
	Listen        string
	CaptureBodies bool
	MaxRecords    int
	MaxBodyBytes  int
	// Transport lets tests trust an httptest TLS certificate. Production
	// callers leave it nil for the default transport.
	Transport *http.Transport
}

// TrafficRecord is one request/response pair observed by the recording
// proxy. Header values and bodies are redacted before they are stored.
type TrafficRecord struct {
	ID          string      `json:"id"`
	Method      string      `json:"method"`
	URL         string      `json:"url"`
	Host        string      `json:"host,omitempty"`
	Status      int         `json:"status"`
	ReqHeaders  http.Header `json:"request_headers,omitempty"`
	RespHeaders http.Header `json:"response_headers,omitempty"`
	ReqBody     string      `json:"request_body,omitempty"`
	RespBody    string      `json:"response_body,omitempty"`
	ReqBytes    int64       `json:"request_bytes,omitempty"`
	RespBytes   int64       `json:"response_bytes,omitempty"`
	DurationMS  int64       `json:"duration_ms"`
	At          time.Time   `json:"at"`
	Blocked     bool        `json:"blocked,omitempty"`
	BlockReason string      `json:"block_reason,omitempty"`
	Error       string      `json:"error,omitempty"`
}

// TrafficLog is a persisted proxy session.
type TrafficLog struct {
	ID         string          `json:"id"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt time.Time       `json:"finished_at,omitempty"`
	Listen     string          `json:"listen"`
	Records    []TrafficRecord `json:"records"`
	Dropped    int             `json:"dropped,omitempty"`
}

// TrafficLogSummary is the list projection of a traffic log.
type TrafficLogSummary struct {
	ID         string    `json:"id"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	Listen     string    `json:"listen"`
	Requests   int       `json:"requests"`
	Blocked    int       `json:"blocked"`
	Dropped    int       `json:"dropped,omitempty"`
}

// Summarize projects a traffic log for listings.
func (l TrafficLog) Summarize() TrafficLogSummary {
	summary := TrafficLogSummary{
		ID: l.ID, StartedAt: l.StartedAt, FinishedAt: l.FinishedAt, Listen: l.Listen,
		Requests: len(l.Records), Dropped: l.Dropped,
	}
	for _, record := range l.Records {
		if record.Blocked {
			summary.Blocked++
		}
	}
	return summary
}

// TrafficEvidence converts a traffic record into hashed evidence.
func (r TrafficRecord) Evidence() Evidence {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", r.Method, r.URL)
	if len(r.ReqHeaders) > 0 {
		b.WriteString(RedactHeaders(r.ReqHeaders))
	}
	if r.ReqBody != "" {
		b.WriteString("request body:\n" + truncateText(r.ReqBody, 2000) + "\n")
	}
	if r.Blocked {
		fmt.Fprintf(&b, "blocked by scope: %s\n", r.BlockReason)
	} else if r.Error != "" {
		fmt.Fprintf(&b, "error: %s\n", r.Error)
	} else {
		fmt.Fprintf(&b, "HTTP %d (%d bytes, %dms)\n", r.Status, r.RespBytes, r.DurationMS)
		if len(r.RespHeaders) > 0 {
			b.WriteString(RedactHeaders(r.RespHeaders))
		}
		if r.RespBody != "" {
			b.WriteString("response body:\n" + truncateText(r.RespBody, 3000) + "\n")
		}
	}
	summary := fmt.Sprintf("%s %s -> HTTP %d", r.Method, r.URL, r.Status)
	if r.Blocked {
		summary = fmt.Sprintf("%s %s -> blocked by scope", r.Method, r.URL)
	} else if r.Error != "" {
		summary = fmt.Sprintf("%s %s -> %s", r.Method, r.URL, truncateText(r.Error, 120))
	}
	return newEvidence("traffic", "proxy", summary, b.String())
}

// RecordingProxy is an in-process HTTP/HTTPS intercepting proxy that enforces
// the workspace scope before every forwarded request and records redacted
// traffic for evidence.
type RecordingProxy struct {
	root      string
	id        string
	ca        *certAuthority
	authorize func(string) error
	opts      ProxyOptions
	transport *http.Transport

	listener net.Listener
	server   *http.Server
	started  time.Time

	mu      sync.Mutex
	records []TrafficRecord
	dropped int
	closed  bool
	conns   map[net.Conn]struct{}
	wg      sync.WaitGroup
}

// StartRecordingProxy starts the proxy on the requested (or an ephemeral)
// loopback address. authorize is called with the full target URL before each
// forwarded request and TLS interception.
func StartRecordingProxy(_ context.Context, root string, authorize func(string) error, opts ProxyOptions) (*RecordingProxy, error) {
	if authorize == nil {
		return nil, fmt.Errorf("recording proxy requires a scope authorization callback")
	}
	store := NewStore(root)
	scopeAuthorize := authorize
	authorize = func(target string) error {
		if store.KillSwitchActive() {
			return ErrKillSwitchActive
		}
		return scopeAuthorize(target)
	}
	listen := strings.TrimSpace(opts.Listen)
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("proxy listen must be host:port")
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return nil, fmt.Errorf("recording proxy only listens on loopback addresses")
	}
	if opts.MaxRecords <= 0 {
		opts.MaxRecords = defaultProxyMaxRecords
	}
	if opts.MaxRecords > maxProxyMaxRecords {
		opts.MaxRecords = maxProxyMaxRecords
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = defaultProxyBodyBytes
	}
	if opts.MaxBodyBytes > maxProxyBodyBytes {
		opts.MaxBodyBytes = maxProxyBodyBytes
	}
	ca, err := loadOrCreateCA(root)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, fmt.Errorf("starting recording proxy on %s: %w", listen, err)
	}
	transport := opts.Transport
	if transport == nil {
		cloned := http.DefaultTransport.(*http.Transport).Clone()
		cloned.Proxy = nil
		cloned.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		transport = cloned
	}
	now := time.Now().UTC()
	proxy := &RecordingProxy{
		root: root, id: "traffic-" + now.Format("20060102-150405") + "-" + ShortHash(fmt.Sprintf("%d|%s", now.UnixNano(), listen), 6),
		ca: ca, authorize: authorize, opts: opts, transport: transport,
		listener: ln, started: now, conns: map[net.Conn]struct{}{},
	}
	proxy.server = &http.Server{
		Handler:           http.HandlerFunc(proxy.handleProxyRequest),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	go func() { _ = proxy.server.Serve(ln) }()
	return proxy, nil
}

// ID returns the session identifier used when persisting the traffic log.
func (p *RecordingProxy) ID() string { return p.id }

// URL returns the proxy URL clients should use (http://host:port).
func (p *RecordingProxy) URL() string { return "http://" + p.listener.Addr().String() }

// Addr returns the listening address.
func (p *RecordingProxy) Addr() string { return p.listener.Addr().String() }

// CAFile returns the path of the PEM CA certificate that clients must trust
// to inspect intercepted HTTPS traffic.
func (p *RecordingProxy) CAFile() string { return p.ca.path }

// CAPEM returns the CA certificate PEM bytes.
func (p *RecordingProxy) CAPEM() []byte { return append([]byte(nil), p.ca.certPEM...) }

// Log returns a snapshot of the recorded traffic.
func (p *RecordingProxy) Log() TrafficLog {
	p.mu.Lock()
	defer p.mu.Unlock()
	return TrafficLog{
		ID: p.id, StartedAt: p.started, Listen: p.listener.Addr().String(),
		Records: append([]TrafficRecord(nil), p.records...), Dropped: p.dropped,
	}
}

// Close stops the proxy and closes any intercepted connections.
func (p *RecordingProxy) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	conns := make([]net.Conn, 0, len(p.conns))
	for conn := range p.conns {
		conns = append(conns, conn)
	}
	p.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
	p.wg.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := p.server.Shutdown(ctx)
	_ = p.listener.Close()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (p *RecordingProxy) record(record TrafficRecord) {
	if record.At.IsZero() {
		record.At = time.Now().UTC()
	}
	if record.ID == "" {
		record.ID = "T-" + ShortHash(fmt.Sprintf("%s|%s|%s|%d", record.Method, record.URL, record.At.Format(time.RFC3339Nano), record.Status), 10)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.records) >= p.opts.MaxRecords {
		p.dropped++
		return
	}
	p.records = append(p.records, record)
}

func (p *RecordingProxy) recordBlocked(method, target string, cause error) {
	record := TrafficRecord{
		Method: method, URL: RedactSecrets(target), Host: hostFromURL(target), Status: http.StatusForbidden,
		Blocked: true, BlockReason: RedactSecrets(cause.Error()),
	}
	p.record(record)
}

func hostFromURL(raw string) string {
	if idx := strings.Index(raw, "://"); idx >= 0 {
		rest := raw[idx+3:]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			rest = rest[:slash]
		}
		return rest
	}
	return raw
}

func (p *RecordingProxy) handleProxyRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	target := r.URL.String()
	if !r.URL.IsAbs() || (r.URL.Scheme != "http" && r.URL.Scheme != "https") {
		// Some clients send origin-form requests to an explicit proxy. They
		// are treated as plain HTTP to the Host header, still scope-checked.
		if r.Host == "" || strings.ContainsAny(r.Host, " \t/\\") {
			http.Error(w, "Atlas recording proxy requires an absolute http(s) URL", http.StatusBadRequest)
			return
		}
		target = "http://" + r.Host + r.URL.RequestURI()
	}
	if err := p.authorize(target); err != nil {
		p.recordBlocked(r.Method, target, err)
		http.Error(w, "Atlas scope: "+RedactSecrets(err.Error()), http.StatusForbidden)
		return
	}
	p.forward(w, r, target)
}

func (p *RecordingProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	hostport := r.Host
	if _, _, err := net.SplitHostPort(hostport); err != nil {
		hostport = net.JoinHostPort(hostport, "443")
	}
	target := "https://" + hostport
	if err := p.authorize(target); err != nil {
		p.recordBlocked(http.MethodConnect, target, err)
		http.Error(w, "Atlas scope: "+RedactSecrets(err.Error()), http.StatusForbidden)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "proxy does not support hijacking", http.StatusInternalServerError)
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		return
	}
	if _, err := conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = conn.Close()
		return
	}
	leaf, err := p.ca.leafFor(hostport)
	if err != nil {
		_ = conn.Close()
		return
	}
	tlsConn := tls.Server(conn, &tls.Config{
		Certificates: []tls.Certificate{*leaf},
		MinVersion:   tls.VersionTLS12,
		NextProtos:   []string{"http/1.1"},
	})
	_ = tlsConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := tlsConn.Handshake(); err != nil {
		_ = tlsConn.Close()
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = tlsConn.Close()
		return
	}
	p.conns[tlsConn] = struct{}{}
	p.wg.Add(1)
	p.mu.Unlock()
	defer func() {
		p.wg.Done()
		p.mu.Lock()
		delete(p.conns, tlsConn)
		p.mu.Unlock()
	}()
	wrapped := newCloseNotifyConn(tlsConn)
	listener := &singleConnListener{conn: wrapped, addr: tlsConn.LocalAddr(), done: wrapped.done}
	server := &http.Server{
		Handler: http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			p.handleTunnelRequest(rw, req, hostport)
		}),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	_ = server.Serve(listener)
}

func (p *RecordingProxy) handleTunnelRequest(w http.ResponseWriter, r *http.Request, hostport string) {
	u := *r.URL
	u.Scheme = "https"
	u.Host = hostport
	if u.Path == "" {
		u.Path = "/"
	}
	target := u.String()
	if err := p.authorize(target); err != nil {
		p.recordBlocked(r.Method, target, err)
		http.Error(w, "Atlas scope: "+RedactSecrets(err.Error()), http.StatusForbidden)
		return
	}
	p.forward(w, r, target)
}

var proxyHopHeaders = map[string]bool{
	"connection": true, "proxy-connection": true, "keep-alive": true, "proxy-authenticate": true,
	"proxy-authorization": true, "te": true, "trailer": true, "transfer-encoding": true, "upgrade": true,
}

func (p *RecordingProxy) forward(w http.ResponseWriter, r *http.Request, target string) {
	start := time.Now()
	body, readErr := io.ReadAll(io.LimitReader(r.Body, maxProxyRequestBody+1))
	if readErr != nil {
		http.Error(w, "could not read request body", http.StatusBadRequest)
		return
	}
	if len(body) > maxProxyRequestBody {
		p.record(TrafficRecord{
			Method: r.Method, URL: RedactSecrets(target), Host: r.Host, Status: http.StatusRequestEntityTooLarge,
			Error: "request body exceeds proxy limit", At: time.Now().UTC(),
		})
		http.Error(w, "request body too large for the recording proxy", http.StatusRequestEntityTooLarge)
		return
	}
	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, target, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "invalid proxy request", http.StatusBadRequest)
		return
	}
	copyProxyHeaders(outReq.Header, r.Header)
	outReq.Host = outReq.URL.Host
	outReq.ContentLength = int64(len(body))
	resp, err := p.transport.RoundTrip(outReq)
	if err != nil {
		record := TrafficRecord{
			Method: r.Method, URL: RedactSecrets(target), Host: outReq.URL.Host, Status: http.StatusBadGateway,
			ReqHeaders: redactTrafficHeaders(r.Header), ReqBytes: int64(len(body)),
			Error: RedactSecrets(err.Error()), DurationMS: time.Since(start).Milliseconds(), At: time.Now().UTC(),
		}
		if p.opts.CaptureBodies {
			record.ReqBody = captureTrafficBody(body, r.Header.Get("Content-Type"), p.opts.MaxBodyBytes)
		}
		p.record(record)
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	responseHeaders := make(http.Header, len(resp.Header))
	for key, values := range resp.Header {
		if proxyHopHeaders[strings.ToLower(key)] {
			continue
		}
		for _, value := range values {
			responseHeaders.Add(key, value)
		}
	}
	for key, values := range responseHeaders {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	capture := &limitedBuffer{limit: 0}
	if p.opts.CaptureBodies {
		capture.limit = p.opts.MaxBodyBytes
	}
	var total int64
	var streamErr error
	buf := make([]byte, 32<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			total += int64(n)
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				streamErr = writeErr
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = capture.Write(buf[:n])
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				streamErr = readErr
			}
			break
		}
	}
	record := TrafficRecord{
		Method: r.Method, URL: RedactSecrets(target), Host: outReq.URL.Host, Status: resp.StatusCode,
		ReqHeaders: redactTrafficHeaders(r.Header), RespHeaders: redactTrafficHeaders(resp.Header),
		ReqBytes: int64(len(body)), RespBytes: total, DurationMS: time.Since(start).Milliseconds(), At: time.Now().UTC(),
	}
	if streamErr != nil {
		record.Error = RedactSecrets(streamErr.Error())
	}
	if p.opts.CaptureBodies {
		record.ReqBody = captureTrafficBody(body, r.Header.Get("Content-Type"), p.opts.MaxBodyBytes)
		record.RespBody = captureTrafficBody(capture.Bytes(), resp.Header.Get("Content-Type"), p.opts.MaxBodyBytes)
	}
	p.record(record)
}

func copyProxyHeaders(dst, src http.Header) {
	for key, values := range src {
		lower := strings.ToLower(key)
		if proxyHopHeaders[lower] || lower == "content-length" || lower == "host" {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func redactTrafficHeaders(headers http.Header) http.Header {
	if len(headers) == 0 {
		return nil
	}
	out := make(http.Header, len(headers))
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		lower := strings.ToLower(key)
		switch {
		case lower == "set-cookie":
			for _, value := range headers[key] {
				out.Add(key, sanitizeSetCookie(value))
			}
		case isSensitiveHeaderName(key):
			out.Add(key, "[redacted]")
		default:
			for _, value := range headers[key] {
				out.Add(key, RedactSecrets(value))
			}
		}
	}
	return out
}

func captureTrafficBody(data []byte, contentType string, maxBytes int) string {
	if len(data) == 0 {
		return ""
	}
	lower := strings.ToLower(contentType)
	textual := lower == "" || strings.HasPrefix(lower, "text/") ||
		strings.Contains(lower, "json") || strings.Contains(lower, "xml") ||
		strings.Contains(lower, "javascript") || strings.Contains(lower, "x-www-form-urlencoded") ||
		strings.Contains(lower, "graphql") || strings.Contains(lower, "yaml")
	sample := data
	if len(sample) > maxBytes {
		sample = sample[:maxBytes]
	}
	if !textual {
		if !isProbablyText(sample) {
			return fmt.Sprintf("[%d bytes binary body omitted]", len(data))
		}
	}
	return truncateText(RedactSecrets(string(sample)), maxBytes)
}

func isProbablyText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	check := data
	if len(check) > 512 {
		check = check[:512]
	}
	for _, b := range check {
		if b == 0 {
			return false
		}
	}
	return true
}

type closeNotifyConn struct {
	net.Conn
	once sync.Once
	done chan struct{}
}

func newCloseNotifyConn(conn net.Conn) *closeNotifyConn {
	return &closeNotifyConn{Conn: conn, done: make(chan struct{})}
}

func (c *closeNotifyConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.Conn.Close()
}

type singleConnListener struct {
	conn  net.Conn
	addr  net.Addr
	done  <-chan struct{}
	mu    sync.Mutex
	taken bool
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if !l.taken {
		l.taken = true
		conn := l.conn
		l.mu.Unlock()
		return conn, nil
	}
	l.mu.Unlock()
	<-l.done
	return nil, net.ErrClosed
}

func (l *singleConnListener) Close() error { return nil }

func (l *singleConnListener) Addr() net.Addr { return l.addr }

// --- traffic log persistence ---

// TrafficDir returns the directory holding persisted proxy traffic logs.
func (s *Store) TrafficDir() string {
	return filepath.Join(s.Dir(), "traffic")
}

func (s *Store) trafficPath(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\..`) {
		return "", fmt.Errorf("invalid traffic log id")
	}
	return filepath.Join(s.TrafficDir(), id+".json"), nil
}

// SaveTrafficLog persists a proxy session log.
func (s *Store) SaveTrafficLog(log TrafficLog) error {
	path, err := s.trafficPath(log.ID)
	if err != nil {
		return err
	}
	if log.Records == nil {
		log.Records = []TrafficRecord{}
	}
	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.TrafficDir(), 0o755); err != nil {
		return fmt.Errorf("creating traffic directory: %w", err)
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// LoadTrafficLog reads one persisted traffic log.
func (s *Store) LoadTrafficLog(id string) (TrafficLog, error) {
	path, err := s.trafficPath(id)
	if err != nil {
		return TrafficLog{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return TrafficLog{}, fmt.Errorf("traffic log %q not found", id)
	}
	if err != nil {
		return TrafficLog{}, fmt.Errorf("reading traffic log: %w", err)
	}
	var log TrafficLog
	if err := json.Unmarshal(data, &log); err != nil {
		return TrafficLog{}, fmt.Errorf("parsing traffic log: %w", err)
	}
	return log, nil
}

// ListTrafficLogs lists persisted proxy sessions, newest first.
func (s *Store) ListTrafficLogs(limit int) ([]TrafficLogSummary, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	entries, err := os.ReadDir(s.TrafficDir())
	if errors.Is(err, os.ErrNotExist) {
		return []TrafficLogSummary{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing traffic logs: %w", err)
	}
	out := make([]TrafficLogSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(s.TrafficDir(), entry.Name()))
		if readErr != nil {
			continue
		}
		var log TrafficLog
		if json.Unmarshal(data, &log) != nil || log.ID == "" {
			continue
		}
		out = append(out, log.Summarize())
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// DeleteTrafficLog removes one persisted traffic log.
func (s *Store) DeleteTrafficLog(id string) error {
	path, err := s.trafficPath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("traffic log %q not found", id)
		}
		return err
	}
	return nil
}
