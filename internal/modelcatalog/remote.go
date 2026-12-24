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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultRemoteURL is the catalog published by the repository's
	// catalog-sync workflow. Raw GitHub serves it over HTTPS with an ETag.
	DefaultRemoteURL = "https://raw.githubusercontent.com/Omerfaruk-aydn/Atlas-Agent/main/catalog/catalog.json"

	// RemoteFileName is the cached remote document inside the catalog cache dir.
	RemoteFileName = "remote.json"
	// RemoteMetaFileName stores ETag, fetch time and integrity metadata.
	RemoteMetaFileName = "remote.meta.json"
	// OverridesFileName is the user's local overlay; it is applied after the
	// remote catalog and is never fetched from the network.
	OverridesFileName = "overrides.json"
	// DiscoveredFileName stores models learned from live provider endpoints.
	DiscoveredFileName = "discovered.json"

	// DefaultRemoteTTL is how long a fetched remote catalog is considered fresh.
	DefaultRemoteTTL = 24 * time.Hour
	// DefaultRemoteTimeout bounds one catalog fetch.
	DefaultRemoteTimeout = 8 * time.Second
	// DefaultRetryInterval avoids retrying a failed fetch on every command.
	DefaultRetryInterval = 10 * time.Minute

	catalogUserAgent = "Atlas-Agent-Catalog/1"
)

// RemoteMeta records what is known about the cached remote catalog.
type RemoteMeta struct {
	URL           string    `json:"url,omitempty"`
	ETag          string    `json:"etag,omitempty"`
	Revision      string    `json:"revision,omitempty"`
	SHA256        string    `json:"sha256,omitempty"`
	Bytes         int       `json:"bytes,omitempty"`
	FetchedAt     time.Time `json:"fetched_at,omitempty"`
	LastAttemptAt time.Time `json:"last_attempt_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
}

// RemoteOptions configures a catalog sync.
type RemoteOptions struct {
	URL           string
	Dir           string
	TTL           time.Duration
	Timeout       time.Duration
	RetryInterval time.Duration
	Client        *http.Client
	// Force fetches even when the cached document is fresh or recently failed.
	Force bool
	Now   func() time.Time
}

// SyncRemote loads the cached remote catalog and refreshes it when stale.
// Status is one of "cached", "updated", "not_modified", "stale" or "missing".
// On a network or validation error the previously cached document is
// returned alongside the error when one exists, so callers can keep working
// offline. A document that fails validation never replaces the cache.
func SyncRemote(ctx context.Context, opts RemoteOptions) (*Document, RemoteMeta, string, error) {
	if opts.Dir == "" {
		return nil, RemoteMeta{}, "missing", errors.New("catalog cache directory is empty")
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = DefaultRemoteTTL
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultRemoteTimeout
	}
	retry := opts.RetryInterval
	if retry <= 0 {
		retry = DefaultRetryInterval
	}

	if err := validateRemoteURL(opts.URL); err != nil {
		return nil, RemoteMeta{}, "missing", err
	}

	cached, meta, cacheOK := loadCachedRemote(opts.Dir)
	sameSource := cacheOK && meta.URL == opts.URL
	if cacheOK && !opts.Force && sameSource {
		if !meta.FetchedAt.IsZero() && now().Sub(meta.FetchedAt) < ttl {
			return &cached, meta, "cached", nil
		}
		if !meta.LastAttemptAt.IsZero() && now().Sub(meta.LastAttemptAt) < retry && !meta.FetchedAt.IsZero() {
			return &cached, meta, "stale", nil
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, opts.URL, nil)
	if err != nil {
		return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, err)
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
		return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("fetching catalog: %w", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		if !cacheOK {
			err := errors.New("catalog server answered 304 Not Modified but no cached document exists")
			return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, err)
		}
		meta.URL = opts.URL
		meta.FetchedAt = now().UTC()
		meta.LastAttemptAt = meta.FetchedAt
		meta.LastError = ""
		if err := SaveRemoteMeta(opts.Dir, meta); err != nil {
			return &cached, meta, "not_modified", err
		}
		return &cached, meta, "not_modified", nil
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxDocumentBytes+1))
	if readErr != nil {
		return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("reading catalog response: %w", readErr))
	}
	if resp.StatusCode != http.StatusOK {
		snippet := sanitizeSnippet(body)
		msg := fmt.Sprintf("catalog server returned HTTP %d", resp.StatusCode)
		if snippet != "" {
			msg += ": " + snippet
		}
		return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, errors.New(msg))
	}
	if len(body) > MaxDocumentBytes {
		err := fmt.Errorf("catalog response exceeds %d bytes", MaxDocumentBytes)
		return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, err)
	}
	doc, err := DecodeDocument(body)
	if err != nil {
		return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("rejecting remote catalog: %w", err))
	}
	if err := writeFileAtomic(filepath.Join(opts.Dir, RemoteFileName), body, 0o644); err != nil {
		return fallbackResult(opts.Dir, cached, cacheOK, meta, opts.URL, now, fmt.Errorf("saving catalog cache: %w", err))
	}
	sum := sha256.Sum256(body)
	meta = RemoteMeta{
		URL:           opts.URL,
		ETag:          resp.Header.Get("ETag"),
		Revision:      doc.Revision,
		SHA256:        hex.EncodeToString(sum[:]),
		Bytes:         len(body),
		FetchedAt:     now().UTC(),
		LastAttemptAt: now().UTC(),
	}
	if err := SaveRemoteMeta(opts.Dir, meta); err != nil {
		return &doc, meta, "updated", err
	}
	return &doc, meta, "updated", nil
}

func fallbackResult(dir string, cached Document, cacheOK bool, meta RemoteMeta, url string, now func() time.Time, cause error) (*Document, RemoteMeta, string, error) {
	meta.URL = url
	meta.LastAttemptAt = now().UTC()
	meta.LastError = truncateString(cause.Error(), 300)
	// Best effort: a meta write failure must not hide the original error.
	_ = SaveRemoteMeta(dir, meta)
	if cacheOK {
		return &cached, meta, "stale", cause
	}
	return nil, meta, "missing", cause
}

func validateRemoteURL(raw string) error {
	if raw == "" {
		return errors.New("catalog URL is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid catalog URL: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("catalog URL must use http or https, got scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("catalog URL has no host")
	}
	return nil
}

func sanitizeSnippet(body []byte) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, string(body))
	s = strings.Join(strings.Fields(s), " ")
	return truncateString(s, 200)
}

func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func loadCachedRemote(dir string) (Document, RemoteMeta, bool) {
	data, err := os.ReadFile(filepath.Join(dir, RemoteFileName))
	if err != nil {
		return Document{}, RemoteMeta{}, false
	}
	doc, err := DecodeDocument(data)
	if err != nil {
		return Document{}, RemoteMeta{}, false
	}
	var meta RemoteMeta
	if data, err := os.ReadFile(filepath.Join(dir, RemoteMetaFileName)); err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	return doc, meta, true
}

// LoadRemoteMeta reads the remote cache metadata; a missing file is not an error.
func LoadRemoteMeta(dir string) RemoteMeta {
	var meta RemoteMeta
	if data, err := os.ReadFile(filepath.Join(dir, RemoteMetaFileName)); err == nil {
		_ = json.Unmarshal(data, &meta)
	}
	return meta
}

// SaveRemoteMeta atomically writes remote cache metadata.
func SaveRemoteMeta(dir string, meta RemoteMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, RemoteMetaFileName), append(data, '\n'), 0o644)
}

// LoadCachedRemoteDocument returns the cached remote document and its meta.
func LoadCachedRemoteDocument(dir string) (Document, RemoteMeta, bool) {
	return loadCachedRemote(dir)
}

// LoadDocumentFile reads and validates a catalog document from disk.
func LoadDocumentFile(path string) (Document, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Document{}, err
	}
	if info.Size() > MaxDocumentBytes {
		return Document{}, fmt.Errorf("%s is %d bytes, more than the limit of %d", path, info.Size(), MaxDocumentBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Document{}, err
	}
	doc, err := DecodeDocument(data)
	if err != nil {
		return Document{}, fmt.Errorf("%s: %w", path, err)
	}
	return doc, nil
}

// SaveDocument writes a catalog document atomically as indented JSON.
func SaveDocument(path string, doc Document) error {
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'), 0o644)
}

// LoadOverrides reads the local overrides document. A missing file returns
// (Document{}, false, nil); a malformed file is reported as an error so the
// user learns their local override is not in effect.
func LoadOverrides(dir string) (Document, bool, error) {
	path := filepath.Join(dir, OverridesFileName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return Document{}, false, nil
	}
	doc, err := LoadDocumentFile(path)
	if err != nil {
		return Document{}, false, err
	}
	return doc, true, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".atlas-catalog-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
