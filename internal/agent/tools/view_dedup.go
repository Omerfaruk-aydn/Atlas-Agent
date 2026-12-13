package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const (
	viewDedupMinBytes   = 1024
	viewDedupMaxEntries = 256
	viewDedupTTL        = 5 * time.Minute
)

type viewCacheEntry struct {
	hash    string
	callID  string
	bytes   int
	lines   int
	readAt  time.Time
	hasMore bool
}

// viewReadCache deduplicates identical file-slice reads within a session so
// re-reading an unchanged section returns a compact content-addressed marker.
type viewReadCache struct {
	mu      sync.Mutex
	entries map[string]viewCacheEntry
	order   []string
}

func newViewReadCache() *viewReadCache {
	return &viewReadCache{
		entries: make(map[string]viewCacheEntry),
	}
}

func viewCacheKey(sessionID, filePath string, offset, limit int, hashAnchors bool) string {
	return sessionID + "\x00" + filepath.Clean(filePath) + "\x00" +
		strconv.Itoa(offset) + ":" + strconv.Itoa(limit) + ":" + strconv.FormatBool(hashAnchors)
}

func contentSHA256Short(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

func (c *viewReadCache) checkAndRecord(key, hash, callID string, byteLen, lineCount int, hasMore, force bool, now time.Time) (viewCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !force && byteLen >= viewDedupMinBytes {
		if existing, ok := c.entries[key]; ok && existing.hash == hash && now.Sub(existing.readAt) <= viewDedupTTL {
			updated := existing
			updated.readAt = now
			c.entries[key] = updated
			return existing, true
		}
	}

	if _, exists := c.entries[key]; !exists {
		for len(c.entries) >= viewDedupMaxEntries && len(c.order) > 0 {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.entries, oldest)
		}
		c.order = append(c.order, key)
	}
	c.entries[key] = viewCacheEntry{
		hash:    hash,
		callID:  callID,
		bytes:   byteLen,
		lines:   lineCount,
		readAt:  now,
		hasMore: hasMore,
	}
	return viewCacheEntry{}, false
}

func formatDeduplicatedView(filePath string, startLine, lineCount int, hash string, hit viewCacheEntry) string {
	endLine := startLine + max(lineCount-1, 0)
	return fmt.Sprintf(
		"<file unchanged=\"true\" path=%q lines=\"%d-%d\" sha256=%q>\n"+
			"[Unchanged since previous view (call_id: %s, %d bytes, %d lines) — omitted to save context. Reuse the content already in context, or call view with force:true if earlier context was compacted.]\n"+
			"</file>\n",
		filePath, startLine, endLine, hash, hit.callID, hit.bytes, hit.lines,
	)
}
