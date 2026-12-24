package modelcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

// DefaultDiscoveryTTL is how long a live provider model listing is reused.
const DefaultDiscoveryTTL = 12 * time.Hour

// DefaultMissingThreshold is how many consecutive successful provider listings
// must omit a curated model before discovery hides it. Requiring more than one
// observation keeps a transient partial listing from removing a model.
const DefaultMissingThreshold = 2

// MissingModel records consecutive successful listings that omitted a model
// from the curated catalog for one provider endpoint and credential.
type MissingModel struct {
	Misses      int       `json:"misses"`
	FirstMissed time.Time `json:"first_missed"`
	LastMissed  time.Time `json:"last_missed"`
}

// ObservationResult summarizes how one successful model listing changed the
// visibility of curated models for a provider endpoint.
type ObservationResult struct {
	// Hidden lists curated models currently confirmed missing from the
	// provider listing.
	Hidden []string
	// NewlyHidden lists models that reached the threshold with this listing.
	NewlyHidden []string
	// Restored lists previously hidden models the listing reported again.
	Restored []string
}

// DiscoveryEntry caches models one provider endpoint reported and tracks
// curated models missing from recent successful listings.
type DiscoveryEntry struct {
	ProviderID   string                  `json:"provider_id"`
	EndpointHash string                  `json:"endpoint_hash"`
	Models       []catwalk.Model         `json:"models"`
	FetchedAt    time.Time               `json:"fetched_at"`
	Missing      map[string]MissingModel `json:"missing,omitempty"`
}

// DiscoveryFile is the on-disk discovery cache.
type DiscoveryFile struct {
	SchemaVersion int                       `json:"schema_version"`
	Entries       map[string]DiscoveryEntry `json:"entries"`
}

// DiscoveryKey derives the cache key for a provider endpoint and credential.
// The credential is hashed, never stored.
func DiscoveryKey(providerID, baseURL, credential string) string {
	credSum := sha256.Sum256([]byte(credential))
	sum := sha256.Sum256([]byte(providerID + "\x00" + strings.TrimRight(baseURL, "/") + "\x00" + hex.EncodeToString(credSum[:])))
	return hex.EncodeToString(sum[:16])
}

// DiscoveryStore is a concurrency-safe persistent cache of live-discovered
// models, keyed by provider endpoint and credential fingerprint.
type DiscoveryStore struct {
	Path string
	TTL  time.Duration

	mu      sync.Mutex
	loaded  bool
	entries map[string]DiscoveryEntry
}

// OpenDiscoveryStore returns a store backed by path. The file is read lazily
// on first use; a missing or corrupt file starts an empty store.
func OpenDiscoveryStore(path string, ttl time.Duration) *DiscoveryStore {
	if ttl <= 0 {
		ttl = DefaultDiscoveryTTL
	}
	return &DiscoveryStore{Path: path, TTL: ttl}
}

func (s *DiscoveryStore) loadLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.entries = map[string]DiscoveryEntry{}
	if s.Path == "" {
		return
	}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return
	}
	var file DiscoveryFile
	if err := json.Unmarshal(data, &file); err != nil || file.SchemaVersion != CurrentSchemaVersion {
		return
	}
	for key, entry := range file.Entries {
		if entry.ProviderID == "" {
			continue
		}
		s.entries[key] = entry
	}
}

// Fresh reports whether an entry is within the store's TTL at now.
func (s *DiscoveryStore) Fresh(entry DiscoveryEntry, now time.Time) bool {
	return !entry.FetchedAt.IsZero() && now.Sub(entry.FetchedAt) < s.TTL
}

// Lookup returns cached models for a provider endpoint and whether the cache
// is still fresh. Stale entries are still returned so callers can fall back
// to them when a live probe fails.
func (s *DiscoveryStore) Lookup(providerID, baseURL, credential string, now time.Time) ([]catwalk.Model, bool) {
	key := DiscoveryKey(providerID, baseURL, credential)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	entry, ok := s.entries[key]
	if !ok {
		return nil, false
	}
	models := append([]catwalk.Model(nil), entry.Models...)
	return models, s.Fresh(entry, now)
}

// LookupEntry returns a copy of the cached entry for a provider endpoint and
// credential, including its missing-model ledger.
func (s *DiscoveryStore) LookupEntry(providerID, baseURL, credential string) (DiscoveryEntry, bool) {
	key := DiscoveryKey(providerID, baseURL, credential)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	entry, ok := s.entries[key]
	if !ok {
		return DiscoveryEntry{}, false
	}
	return cloneDiscoveryEntry(entry), true
}

// ConfirmedMissing returns the sorted model IDs whose missing record reached
// threshold. threshold <= 0 uses DefaultMissingThreshold.
func ConfirmedMissing(entry DiscoveryEntry, threshold int) []string {
	if threshold <= 0 {
		threshold = DefaultMissingThreshold
	}
	var hidden []string
	for id, record := range entry.Missing {
		if record.Misses >= threshold {
			hidden = append(hidden, id)
		}
	}
	sort.Strings(hidden)
	return hidden
}

// Record stores freshly probed models for a provider endpoint and persists
// the cache atomically.
func (s *DiscoveryStore) Record(providerID, baseURL, credential string, models []catwalk.Model, now time.Time) error {
	key := DiscoveryKey(providerID, baseURL, credential)
	entry := DiscoveryEntry{
		ProviderID:   providerID,
		EndpointHash: key,
		Models:       append([]catwalk.Model(nil), models...),
		FetchedAt:    now.UTC(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	s.entries[key] = entry
	return s.saveLocked()
}

// RecordListing stores a successful model listing and advances the missing
// ledger for the curated model IDs in candidates. A model is hidden once it
// is missing from threshold consecutive non-empty listings, and restored as
// soon as a listing reports it again. An empty listing is inconclusive and
// leaves the cached entry untouched.
func (s *DiscoveryStore) RecordListing(
	providerID, baseURL, credential string,
	models []catwalk.Model,
	candidates []string,
	threshold int,
	now time.Time,
) (ObservationResult, error) {
	if threshold <= 0 {
		threshold = DefaultMissingThreshold
	}
	key := DiscoveryKey(providerID, baseURL, credential)
	now = now.UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	previous, existed := s.entries[key]
	if len(models) == 0 {
		if existed {
			return ObservationResult{Hidden: ConfirmedMissing(previous, threshold)}, nil
		}
		return ObservationResult{}, nil
	}

	missing := make(map[string]MissingModel, len(previous.Missing))
	for id, record := range previous.Missing {
		missing[id] = record
	}
	listed := make(map[string]bool, len(models))
	for _, model := range models {
		if id := strings.TrimSpace(model.ID); id != "" {
			listed[id] = true
		}
	}
	candidateSet := make(map[string]bool, len(candidates))
	for _, id := range candidates {
		if id = strings.TrimSpace(id); id != "" {
			candidateSet[id] = true
		}
	}

	var restored []string
	for id, record := range missing {
		if !candidateSet[id] {
			delete(missing, id)
			continue
		}
		if listed[id] {
			if record.Misses >= threshold {
				restored = append(restored, id)
			}
			delete(missing, id)
		}
	}
	for id := range candidateSet {
		if listed[id] {
			continue
		}
		record := missing[id]
		if record.Misses == 0 {
			record.FirstMissed = now
		}
		record.Misses++
		record.LastMissed = now
		missing[id] = record
	}
	if len(missing) == 0 {
		missing = nil
	}

	entry := DiscoveryEntry{
		ProviderID:   providerID,
		EndpointHash: key,
		Models:       append([]catwalk.Model(nil), models...),
		FetchedAt:    now,
		Missing:      missing,
	}
	result := ObservationResult{
		Hidden:   ConfirmedMissing(entry, threshold),
		Restored: restored,
	}
	for id, record := range missing {
		if record.Misses == threshold {
			result.NewlyHidden = append(result.NewlyHidden, id)
		}
	}
	sort.Strings(result.NewlyHidden)
	sort.Strings(result.Restored)

	s.entries[key] = entry
	return result, s.saveLocked()
}

func (s *DiscoveryStore) saveLocked() error {
	if s.Path == "" {
		return nil
	}
	file := DiscoveryFile{SchemaVersion: CurrentSchemaVersion, Entries: s.entries}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.Path, append(data, '\n'), 0o600)
}

func cloneDiscoveryEntry(entry DiscoveryEntry) DiscoveryEntry {
	out := entry
	out.Models = append([]catwalk.Model(nil), entry.Models...)
	if len(entry.Missing) > 0 {
		out.Missing = make(map[string]MissingModel, len(entry.Missing))
		for id, record := range entry.Missing {
			out.Missing[id] = record
		}
	}
	return out
}

// Entries returns a snapshot of every cached discovery entry.
func (s *DiscoveryStore) Entries() map[string]DiscoveryEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	out := make(map[string]DiscoveryEntry, len(s.entries))
	for k, v := range s.entries {
		out[k] = cloneDiscoveryEntry(v)
	}
	return out
}

// LoadDiscoveryFile reads a discovery cache for inspection. A missing file
// returns an empty map and no error.
func LoadDiscoveryFile(path string) (map[string]DiscoveryEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]DiscoveryEntry{}, nil
		}
		return nil, err
	}
	var file DiscoveryFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Entries == nil {
		file.Entries = map[string]DiscoveryEntry{}
	}
	return file.Entries, nil
}

// DiscoveryPath returns the discovery cache path inside a cache directory.
func DiscoveryPath(dir string) string {
	return filepath.Join(dir, DiscoveredFileName)
}
