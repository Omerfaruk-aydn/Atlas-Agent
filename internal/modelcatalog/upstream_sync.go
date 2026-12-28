package modelcatalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	// UpstreamFileName is the cached models.dev metadata subset inside the
	// catalog cache dir.
	UpstreamFileName = "upstream.json"
	// UpstreamMetaFileName stores fetch time, ETag and last error.
	UpstreamMetaFileName = "upstream.meta.json"

	// DefaultUpstreamTTL is how long fetched models.dev metadata stays fresh.
	DefaultUpstreamTTL = 24 * time.Hour
	// DefaultUpstreamTimeout bounds one models.dev fetch.
	DefaultUpstreamTimeout = 20 * time.Second
)

// UpstreamMeta records what is known about the cached models.dev metadata.
type UpstreamMeta struct {
	URL           string    `json:"url,omitempty"`
	ETag          string    `json:"etag,omitempty"`
	FetchedAt     time.Time `json:"fetched_at,omitempty"`
	LastAttemptAt time.Time `json:"last_attempt_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	Bytes         int       `json:"bytes,omitempty"`
	SHA256        string    `json:"sha256,omitempty"`
}

// UpstreamSyncOptions configures a cached models.dev metadata refresh.
type UpstreamSyncOptions struct {
	URL           string
	Dir           string
	TTL           time.Duration
	Timeout       time.Duration
	RetryInterval time.Duration
	Client        *http.Client
	Force         bool
	Now           func() time.Time
}

type upstreamCacheFile struct {
	SchemaVersion int                         `json:"schema_version"`
	Providers     map[string]UpstreamProvider `json:"providers"`
}

// SyncUpstream loads cached models.dev metadata and refreshes it when stale.
// Only providers referenced by UpstreamSources are stored, which keeps the
// cache small. Status is "cached", "updated", "not_modified", "stale" or
// "missing". A failed refresh returns the stale cache when one exists.
func SyncUpstream(ctx context.Context, opts UpstreamSyncOptions) (map[string]UpstreamProvider, UpstreamMeta, string, error) {
	if opts.Dir == "" {
		return nil, UpstreamMeta{}, "missing", errors.New("catalog cache directory is empty")
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = DefaultUpstreamTTL
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultUpstreamTimeout
	}
	retry := opts.RetryInterval
	if retry <= 0 {
		retry = DefaultRetryInterval
	}
	if err := validateRemoteURL(opts.URL); err != nil {
		return nil, UpstreamMeta{}, "missing", err
	}

	cached, meta, cacheOK := loadCachedUpstream(opts.Dir)
	sameSource := cacheOK && meta.URL == opts.URL
	if cacheOK && !opts.Force && sameSource {
		if !meta.FetchedAt.IsZero() && now().Sub(meta.FetchedAt) < ttl {
			return cached, meta, "cached", nil
		}
		if !meta.LastAttemptAt.IsZero() && now().Sub(meta.LastAttemptAt) < retry && !meta.FetchedAt.IsZero() {
			return cached, meta, "stale", nil
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, opts.URL, nil)
	if err != nil {
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, err)
	}
	req.Header.Set("User-Agent", catalogUserAgent)
	req.Header.Set("Accept", "application/json")
	if cacheOK && meta.ETag != "" && meta.URL == opts.URL {
		req.Header.Set("If-None-Match", meta.ETag)
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("fetching upstream catalog: %w", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		if !cacheOK {
			err := errors.New("upstream catalog answered 304 Not Modified but no cached metadata exists")
			return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, err)
		}
		meta.URL = opts.URL
		meta.FetchedAt = now().UTC()
		meta.LastAttemptAt = meta.FetchedAt
		meta.LastError = ""
		if err := SaveUpstreamMeta(opts.Dir, meta); err != nil {
			return cached, meta, "not_modified", err
		}
		return cached, meta, "not_modified", nil
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamBytes+1))
	if readErr != nil {
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("reading upstream response: %w", readErr))
	}
	if resp.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("upstream catalog returned HTTP %d", resp.StatusCode)
		if snippet := sanitizeSnippet(body); snippet != "" {
			msg += ": " + snippet
		}
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, errors.New(msg))
	}
	if len(body) > maxUpstreamBytes {
		err := fmt.Errorf("upstream catalog response exceeds %d bytes", maxUpstreamBytes)
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, err)
	}
	var all map[string]UpstreamProvider
	if err := json.Unmarshal(body, &all); err != nil {
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("invalid upstream catalog JSON: %w", err))
	}
	providers := filterMappedUpstream(all)
	if len(providers) == 0 {
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, errors.New("upstream catalog has no mapped providers"))
	}
	saved, err := json.Marshal(upstreamCacheFile{SchemaVersion: CurrentSchemaVersion, Providers: providers})
	if err != nil {
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("encoding upstream cache: %w", err))
	}
	if err := writeFileAtomic(filepath.Join(opts.Dir, UpstreamFileName), saved, 0o644); err != nil {
		return upstreamFallback(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("saving upstream cache: %w", err))
	}
	sum := sha256.Sum256(body)
	meta = UpstreamMeta{
		URL:           opts.URL,
		ETag:          resp.Header.Get("ETag"),
		FetchedAt:     now().UTC(),
		LastAttemptAt: now().UTC(),
		Bytes:         len(body),
		SHA256:        hex.EncodeToString(sum[:]),
	}
	if err := SaveUpstreamMeta(opts.Dir, meta); err != nil {
		return providers, meta, "updated", err
	}
	return providers, meta, "updated", nil
}

func upstreamFallback(dir string, cached map[string]UpstreamProvider, cacheOK bool, meta UpstreamMeta, url string, now func() time.Time, cause error) (map[string]UpstreamProvider, UpstreamMeta, string, error) {
	meta.URL = url
	meta.LastAttemptAt = now().UTC()
	meta.LastError = truncateString(cause.Error(), 300)
	_ = SaveUpstreamMeta(dir, meta)
	if cacheOK {
		return cached, meta, "stale", cause
	}
	return nil, meta, "missing", cause
}

func filterMappedUpstream(all map[string]UpstreamProvider) map[string]UpstreamProvider {
	needed := make(map[string]bool, len(UpstreamSources))
	for _, source := range UpstreamSources {
		needed[source.ProviderID] = true
	}
	out := make(map[string]UpstreamProvider, len(needed))
	for id := range needed {
		if provider, ok := all[id]; ok {
			out[id] = provider
		}
	}
	return out
}

// LoadCachedUpstream returns the cached models.dev metadata subset and its
// meta header.
func LoadCachedUpstream(dir string) (map[string]UpstreamProvider, UpstreamMeta, bool) {
	return loadCachedUpstream(dir)
}

func loadCachedUpstream(dir string) (map[string]UpstreamProvider, UpstreamMeta, bool) {
	data, err := os.ReadFile(filepath.Join(dir, UpstreamFileName))
	if err != nil {
		return nil, UpstreamMeta{}, false
	}
	var file upstreamCacheFile
	if err := json.Unmarshal(data, &file); err != nil || file.SchemaVersion != CurrentSchemaVersion || len(file.Providers) == 0 {
		return nil, UpstreamMeta{}, false
	}
	var meta UpstreamMeta
	if data, err := os.ReadFile(filepath.Join(dir, UpstreamMetaFileName)); err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	return file.Providers, meta, true
}

// LoadUpstreamMeta reads the cached models.dev metadata header.
func LoadUpstreamMeta(dir string) UpstreamMeta {
	var meta UpstreamMeta
	data, err := os.ReadFile(filepath.Join(dir, UpstreamMetaFileName))
	if err != nil {
		return meta
	}
	_ = json.Unmarshal(data, &meta)
	return meta
}

// SaveUpstreamMeta writes the models.dev metadata header atomically.
func SaveUpstreamMeta(dir string, meta UpstreamMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, UpstreamMetaFileName), append(data, '\n'), 0o644)
}
