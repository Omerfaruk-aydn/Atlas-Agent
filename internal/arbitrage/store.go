package arbitrage

import (
	"encoding/json"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"
)

// MarketStateFileName is the file under the workspace data directory where
// persisted market observations live.
const MarketStateFileName = "arbitrage_market.json"

const (
	// DefaultMaxEntries bounds how many (provider, account, model) entries
	// are persisted on disk so the state file never grows without bound.
	DefaultMaxEntries = 256
	// MaxLatencySamples caps the rolling latency ring buffer per route.
	MaxLatencySamples = 64
	// MaxOutcomeSamples caps the rolling success/failure window per route.
	MaxOutcomeSamples = 64
	// MaxSessionCaches bounds in-memory session cache warmth records.
	MaxSessionCaches = 256
)

// RouteStats holds rolling observations for one (provider, account, model).
type RouteStats struct {
	Key CandidateKey `json:"key"`
	// LatencyMs holds the bounded rolling window of request latencies in ms.
	LatencyMs []float64 `json:"latency_ms,omitempty"`
	// Outcomes holds the bounded rolling window of request outcomes
	// (true = success, false = failure).
	Outcomes []bool `json:"outcomes,omitempty"`
	// TotalRequests and TotalErrors are lifetime counters for visibility.
	TotalRequests     int64       `json:"total_requests,omitempty"`
	TotalErrors       int64       `json:"total_errors,omitempty"`
	ConsecutiveErrors int         `json:"consecutive_errors,omitempty"`
	Quota             QuotaWindow `json:"quota,omitzero"`
	UpdatedAt         time.Time   `json:"updated_at,omitzero"`
}

// LatencyPercentiles returns (p50, p95) in milliseconds, or (0, 0) when no
// latency samples have been observed.
func (s RouteStats) LatencyPercentiles() (p50, p95 float64) {
	if len(s.LatencyMs) == 0 {
		return 0, 0
	}
	sorted := slices.Clone(s.LatencyMs)
	sort.Float64s(sorted)
	return percentile(sorted, 0.50), percentile(sorted, 0.95)
}

// ErrorRate returns the rolling failure fraction in [0, 1] and the sample count.
func (s RouteStats) ErrorRate() (rate float64, samples int) {
	n := len(s.Outcomes)
	if n == 0 {
		return 0, 0
	}
	errs := 0
	for _, ok := range s.Outcomes {
		if !ok {
			errs++
		}
	}
	return float64(errs) / float64(n), n
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	idx = max(0, min(idx, len(sorted)-1))
	return sorted[idx]
}

// PersistedState is the bounded on-disk representation of MarketStore.
type PersistedState struct {
	Version   int          `json:"version"`
	UpdatedAt time.Time    `json:"updated_at,omitzero"`
	Routes    []RouteStats `json:"routes,omitempty"`
}

const persistedStateVersion = 1

// MarketStore holds per-(provider, account, model) rolling telemetry, quota
// windows, and per-session prompt-cache warmth. It is safe for concurrent use
// and persists bounded route telemetry to disk.
type MarketStore struct {
	mu         sync.Mutex
	path       string
	maxEntries int
	now        func() time.Time
	loaded     time.Time

	routes   map[string]*RouteStats
	sessions map[string]map[string]SessionCache // sessionID -> storageKey -> cache
}

// NewMarketStore returns an in-memory MarketStore without persistence.
func NewMarketStore() *MarketStore {
	return &MarketStore{
		maxEntries: DefaultMaxEntries,
		now:        time.Now,
		routes:     make(map[string]*RouteStats),
		sessions:   make(map[string]map[string]SessionCache),
	}
}

// LoadMarketStore opens or creates a persisted MarketStore at path. A missing
// or corrupt file starts cleanly with empty state.
func LoadMarketStore(path string) *MarketStore {
	s := NewMarketStore()
	s.path = path
	s.syncLocked()
	return s
}

// ReadMarketState reads persisted route observations from path without
// modifying the file, for read-only CLI consumers.
func ReadMarketState(path string) PersistedState {
	var st PersistedState
	data, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return PersistedState{}
	}
	return st
}

// Observe records a finished or failed request's latency, outcome, headers,
// error-derived quota cooldowns, and session cache warmth.
func (s *MarketStore) Observe(obs RequestObservation) {
	if s == nil || obs.Key.Provider == "" || obs.Key.Model == "" {
		return
	}
	now := obs.Now
	if now.IsZero() {
		now = s.now()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()

	sk := obs.Key.StorageKey()
	rs := s.routes[sk]
	if rs == nil {
		rs = &RouteStats{Key: obs.Key}
		s.routes[sk] = rs
	}

	rs.TotalRequests++
	if obs.Latency > 0 {
		ms := float64(obs.Latency) / float64(time.Millisecond)
		rs.LatencyMs = appendBoundedFloat(rs.LatencyMs, ms, MaxLatencySamples)
	}
	rs.Outcomes = appendBoundedBool(rs.Outcomes, obs.Succeeded, MaxOutcomeSamples)
	if obs.Succeeded {
		rs.ConsecutiveErrors = 0
		// A successful request clears any stale cooldown on this route.
		if !rs.Quota.CooldownUntil.IsZero() {
			rs.Quota.CooldownUntil = time.Time{}
			rs.Quota.CooldownReason = ""
		}
	} else {
		rs.TotalErrors++
		rs.ConsecutiveErrors++
	}

	// Merge rate-limit headers and error quota signals.
	if obs.Err != nil {
		if qw, ok := ParseErrorQuota(obs.Err.Error(), obs.ResponseHeaders, now); ok {
			rs.Quota = MergeQuota(rs.Quota, qw, now)
		}
	} else if len(obs.ResponseHeaders) > 0 {
		if qw, ok := ParseRateLimitHeaders(obs.ResponseHeaders, now); ok {
			rs.Quota = MergeQuota(rs.Quota, qw, now)
		}
	} else {
		rs.Quota = pruneExpiredQuota(rs.Quota, now)
	}

	rs.UpdatedAt = now

	// Update per-session cache warmth on success.
	if obs.Succeeded && obs.SessionID != "" && (obs.PromptTokens > 0 || obs.PrefixTokens > 0) {
		s.updateSessionCacheLocked(obs.SessionID, sk, obs.PromptTokens, obs.PrefixTokens, now)
	}

	s.evictExcessRoutesLocked()
	s.saveLocked(now)
}

// RecordQuota merges a direct quota observation (e.g. from response headers
// or an account cooldown) without altering latency or error counters.
func (s *MarketStore) RecordQuota(key CandidateKey, qw QuotaWindow, now time.Time) {
	if s == nil || key.Provider == "" || key.Model == "" {
		return
	}
	if now.IsZero() {
		now = s.now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()

	sk := key.StorageKey()
	rs := s.routes[sk]
	if rs == nil {
		rs = &RouteStats{Key: key}
		s.routes[sk] = rs
	}
	rs.Quota = MergeQuota(rs.Quota, qw, now)
	rs.UpdatedAt = now
	s.evictExcessRoutesLocked()
	s.saveLocked(now)
}

// RecordCacheWarmth updates the cached prompt/prefix tokens for a session on
// key without changing latency/error metrics.
func (s *MarketStore) RecordCacheWarmth(sessionID string, key CandidateKey, promptTokens, prefixTokens int64, now time.Time) {
	if s == nil || sessionID == "" || key.Provider == "" || key.Model == "" {
		return
	}
	if now.IsZero() {
		now = s.now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updateSessionCacheLocked(sessionID, key.StorageKey(), promptTokens, prefixTokens, now)
}

// ForgetSession removes cached warmth records for sessionID.
func (s *MarketStore) ForgetSession(sessionID string) {
	if s == nil || sessionID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, sessionID)
}

// Route returns a snapshot of the RouteStats for key, if any.
func (s *MarketStore) Route(key CandidateKey, now time.Time) (RouteStats, bool) {
	if s == nil {
		return RouteStats{}, false
	}
	if now.IsZero() {
		now = s.now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()

	rs, ok := s.routes[key.StorageKey()]
	if !ok {
		return RouteStats{}, false
	}
	cp := *rs
	cp.LatencyMs = slices.Clone(rs.LatencyMs)
	cp.Outcomes = slices.Clone(rs.Outcomes)
	cp.Quota = pruneExpiredQuota(rs.Quota, now)
	return cp, true
}

// SessionCache returns the cache warmth entry for (sessionID, key).
func (s *MarketStore) SessionCache(sessionID string, key CandidateKey) (SessionCache, bool) {
	if s == nil || sessionID == "" {
		return SessionCache{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	perKey := s.sessions[sessionID]
	if perKey == nil {
		return SessionCache{}, false
	}
	sc, ok := perKey[key.StorageKey()]
	return sc, ok
}

// Snapshot returns a sorted copy of all tracked routes.
func (s *MarketStore) Snapshot(now time.Time) []RouteStats {
	if s == nil {
		return nil
	}
	if now.IsZero() {
		now = s.now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()

	out := make([]RouteStats, 0, len(s.routes))
	for _, rs := range s.routes {
		cp := *rs
		cp.LatencyMs = slices.Clone(rs.LatencyMs)
		cp.Outcomes = slices.Clone(rs.Outcomes)
		cp.Quota = pruneExpiredQuota(rs.Quota, now)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Key.String() < out[j].Key.String()
	})
	return out
}

// Reset clears observations for provider, or for all providers when empty.
func (s *MarketStore) Reset(provider string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if provider == "" {
		s.routes = make(map[string]*RouteStats)
		s.sessions = make(map[string]map[string]SessionCache)
	} else {
		for k, rs := range s.routes {
			if rs.Key.Provider == provider {
				delete(s.routes, k)
			}
		}
	}
	s.saveLocked(s.now())
}

func (s *MarketStore) updateSessionCacheLocked(sessionID, storageKey string, promptTokens, prefixTokens int64, now time.Time) {
	if len(s.sessions) >= MaxSessionCaches && s.sessions[sessionID] == nil {
		// Evict the session with the oldest activity.
		var oldestID string
		var oldestTime time.Time
		for sid, entries := range s.sessions {
			var latest time.Time
			for _, sc := range entries {
				if sc.LastRequestAt.After(latest) {
					latest = sc.LastRequestAt
				}
			}
			if oldestID == "" || latest.Before(oldestTime) {
				oldestID, oldestTime = sid, latest
			}
		}
		if oldestID != "" {
			delete(s.sessions, oldestID)
		}
	}
	perKey := s.sessions[sessionID]
	if perKey == nil {
		perKey = make(map[string]SessionCache)
		s.sessions[sessionID] = perKey
	}
	prev := perKey[storageKey]
	if prefixTokens == 0 {
		prefixTokens = prev.PrefixTokens
	}
	if promptTokens == 0 {
		promptTokens = prev.PromptTokens
	}
	perKey[storageKey] = SessionCache{
		LastRequestAt: now,
		PromptTokens:  promptTokens,
		PrefixTokens:  prefixTokens,
	}
}

func (s *MarketStore) evictExcessRoutesLocked() {
	if s.maxEntries <= 0 || len(s.routes) <= s.maxEntries {
		return
	}
	type pair struct {
		key string
		at  time.Time
	}
	list := make([]pair, 0, len(s.routes))
	for k, rs := range s.routes {
		list = append(list, pair{key: k, at: rs.UpdatedAt})
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].at.Equal(list[j].at) {
			return list[i].at.Before(list[j].at)
		}
		return list[i].key < list[j].key
	})
	excess := len(s.routes) - s.maxEntries
	for i := range excess {
		delete(s.routes, list[i].key)
	}
}

func (s *MarketStore) syncLocked() {
	if s.path == "" {
		return
	}
	info, err := os.Stat(s.path)
	if err != nil || !info.ModTime().After(s.loaded) {
		return
	}
	st := ReadMarketState(s.path)
	routes := make(map[string]*RouteStats, len(st.Routes))
	for i := range st.Routes {
		rs := st.Routes[i]
		if rs.Key.Provider == "" || rs.Key.Model == "" {
			continue
		}
		cp := rs
		routes[rs.Key.StorageKey()] = &cp
	}
	s.routes = routes
	s.loaded = info.ModTime()
}

func (s *MarketStore) saveLocked(now time.Time) {
	if s.path == "" {
		return
	}
	routes := make([]RouteStats, 0, len(s.routes))
	for _, rs := range s.routes {
		cp := *rs
		cp.Quota = pruneExpiredQuota(rs.Quota, now)
		routes = append(routes, cp)
	}
	sort.Slice(routes, func(i, j int) bool {
		return routes[i].Key.String() < routes[j].Key.String()
	})
	st := PersistedState{
		Version:   persistedStateVersion,
		UpdatedAt: now.UTC(),
		Routes:    routes,
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		slog.Warn("Failed to persist arbitrage market state", "path", s.path, "error", err)
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		slog.Warn("Failed to persist arbitrage market state", "path", s.path, "error", err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		slog.Warn("Failed to persist arbitrage market state", "path", s.path, "error", err)
		return
	}
	if info, err := os.Stat(s.path); err == nil {
		s.loaded = info.ModTime()
	}
}

func appendBoundedFloat(buf []float64, v float64, limit int) []float64 {
	if len(buf) >= limit {
		copy(buf, buf[len(buf)-limit+1:])
		buf = buf[:limit-1]
	}
	return append(buf, v)
}

func appendBoundedBool(buf []bool, v bool, limit int) []bool {
	if len(buf) >= limit {
		copy(buf, buf[len(buf)-limit+1:])
		buf = buf[:limit-1]
	}
	return append(buf, v)
}
