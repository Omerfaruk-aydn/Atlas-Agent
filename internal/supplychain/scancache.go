package supplychain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// RuleSetVersion identifies the scanner rule-set revision. Bump this constant
// whenever scanner logic changes in a way not captured by rule patterns alone.
const RuleSetVersion = 2

const (
	scanCacheFormatVersion = 1
	scanCacheFileName      = "scan-cache.json"
	maxScanCacheBytes      = 16 << 20
	maxScanCacheEntries    = 1024
)

var (
	defaultRuleSetOnce    sync.Once
	defaultRuleSetVersion string
)

// DefaultRuleSetVersion returns a version string combining RuleSetVersion and
// a deterministic digest of every active scanner rule definition so any rule
// change automatically invalidates persisted scan results.
func DefaultRuleSetVersion() string {
	defaultRuleSetOnce.Do(func() {
		h := sha256.New()
		fmt.Fprintf(h, "ruleset-v%d\n", RuleSetVersion)
		for _, r := range rules {
			fmt.Fprintf(h, "%s|%s|", r.id, r.re.String())
			if r.near != nil {
				fmt.Fprintf(h, "%s|%d|", r.near.String(), r.window)
			}
			for _, k := range []Kind{KindToolDescription, KindSkillDoc, KindModeFile, KindScript, KindToolResult} {
				fmt.Fprintf(h, "%s:%d,", k, r.sev[k])
			}
			fmt.Fprintln(h)
		}
		defaultRuleSetVersion = fmt.Sprintf("v%d-%s", RuleSetVersion, hex.EncodeToString(h.Sum(nil)[:8]))
	})
	return defaultRuleSetVersion
}

type cachedFinding struct {
	Finding
	Digest string `json:"digest,omitempty"`
}

type scanCacheDisk struct {
	Version        int                        `json:"version"`
	RuleSetVersion string                     `json:"rule_set_version"`
	Entries        map[string][]cachedFinding `json:"entries"`
}

// persistentScanCache stores scanner findings on disk keyed by content hash
// and rule-set version. Corrupt, oversized, or stale-version files are
// discarded safely without failing startup.
type persistentScanCache struct {
	path           string
	root           string
	ruleSetVersion string
	entries        map[string][]Finding
}

func newPersistentScanCache(path, root, ruleSetVersion string) *persistentScanCache {
	if ruleSetVersion == "" {
		ruleSetVersion = DefaultRuleSetVersion()
	}
	c := &persistentScanCache{
		path:           filepath.Clean(path),
		root:           root,
		ruleSetVersion: ruleSetVersion,
		entries:        map[string][]Finding{},
	}
	if path != "" {
		c.load()
	}
	return c
}

func (c *persistentScanCache) get(key string) ([]Finding, bool) {
	findings, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	return slices.Clone(findings), true
}

func (c *persistentScanCache) put(key string, findings []Finding) {
	if len(c.entries) >= maxScanCacheEntries {
		clear(c.entries)
	}
	c.entries[key] = slices.Clone(findings)
}

func (c *persistentScanCache) checkPath() error {
	if c.path == "" {
		return errors.New("empty cache path")
	}
	if c.root == "" {
		return nil
	}
	root, err := resolveExisting(c.root)
	if err != nil {
		return fmt.Errorf("resolve cache root: %w", err)
	}
	resolved, err := resolveExisting(c.path)
	if err != nil {
		return fmt.Errorf("resolve cache path: %w", err)
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("cache path %s resolves outside %s", c.path, root)
	}
	if info, err := os.Lstat(c.path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("cache path %s is not a regular file", c.path)
	}
	return nil
}

func (c *persistentScanCache) load() {
	if c.path == "" || c.checkPath() != nil {
		return
	}
	f, err := os.Open(c.path)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxScanCacheBytes+1))
	if err != nil || len(data) > maxScanCacheBytes || len(bytes.TrimSpace(data)) == 0 {
		return
	}
	var disk scanCacheDisk
	if err := json.Unmarshal(data, &disk); err != nil {
		return
	}
	if disk.Version != scanCacheFormatVersion || disk.RuleSetVersion != c.ruleSetVersion {
		return
	}
	for k, list := range disk.Entries {
		if len(c.entries) >= maxScanCacheEntries {
			break
		}
		out := make([]Finding, len(list))
		for i, cf := range list {
			item := cf.Finding
			item.digest = cf.Digest
			out[i] = item
		}
		c.entries[k] = out
	}
}

func (c *persistentScanCache) save() error {
	if c.path == "" {
		return nil
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := c.checkPath(); err != nil {
		return err
	}
	unlock, err := lockFile(c.path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()

	// Merge with any concurrent writer for the same rule-set version so
	// parallel workspaces do not overwrite each other's cached hashes.
	merged := make(map[string][]cachedFinding, len(c.entries))
	if f, err := os.Open(c.path); err == nil {
		if data, readErr := io.ReadAll(io.LimitReader(f, maxScanCacheBytes+1)); readErr == nil && len(data) <= maxScanCacheBytes {
			var existing scanCacheDisk
			if json.Unmarshal(data, &existing) == nil &&
				existing.Version == scanCacheFormatVersion &&
				existing.RuleSetVersion == c.ruleSetVersion {
				for k, v := range existing.Entries {
					if len(merged) < maxScanCacheEntries {
						merged[k] = v
					}
				}
			}
		}
		_ = f.Close()
	}
	for k, findings := range c.entries {
		encoded := make([]cachedFinding, len(findings))
		for i, item := range findings {
			encoded[i] = cachedFinding{Finding: item, Digest: item.digest}
		}
		merged[k] = encoded
	}
	if len(merged) > maxScanCacheEntries {
		trimmed := make(map[string][]cachedFinding, len(c.entries))
		for k, findings := range c.entries {
			encoded := make([]cachedFinding, len(findings))
			for i, item := range findings {
				encoded[i] = cachedFinding{Finding: item, Digest: item.digest}
			}
			trimmed[k] = encoded
		}
		merged = trimmed
	}

	disk := scanCacheDisk{
		Version:        scanCacheFormatVersion,
		RuleSetVersion: c.ruleSetVersion,
		Entries:        merged,
	}
	data, err := json.Marshal(disk)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".scan-cache-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		cleanup()
		return err
	}
	if err := renameWithRetry(tmpName, c.path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// resolveScanCacheLocation picks a safe scan-cache.json path next to the user
// ledger (preferred, because user data is outside untrusted project repos) or
// next to the project ledger when no user ledger is configured.
func resolveScanCacheLocation(o Options) (path, root string) {
	if o.ScanCachePath != "" {
		return o.ScanCachePath, ""
	}
	if o.User != nil && o.User.path != "" {
		return filepath.Join(filepath.Dir(o.User.path), scanCacheFileName), o.User.root
	}
	if o.Project != nil && o.Project.path != "" {
		return filepath.Join(filepath.Dir(o.Project.path), scanCacheFileName), o.Project.root
	}
	return "", ""
}
