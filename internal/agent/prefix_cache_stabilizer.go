package agent

import (
	"crypto/sha256"
	"strings"
	"sync"
)

const maxPrefixCacheSessions = 64

// PrefixCacheStats reports prompt-prefix stabilization activity.
type PrefixCacheStats struct {
	Hits                int64
	Resets              int64
	VolatileDeltasMoved int64
}

type frozenPrefixEntry struct {
	modelID      string
	staticDigest [32]byte
	frozenPrompt string
	lastGitBlock string
	lastUsedSeq  uint64
}

// sessionPrefixCache keeps the provider-cached system prompt prefix
// byte-identical across turns within a session even when volatile <env>
// fields (such as Git status or date) drift on subsequent turns.
type sessionPrefixCache struct {
	mu      sync.Mutex
	entries map[string]*frozenPrefixEntry
	seq     uint64
	stats   PrefixCacheStats
}

func newSessionPrefixCache() *sessionPrefixCache {
	return &sessionPrefixCache{
		entries: make(map[string]*frozenPrefixEntry),
	}
}

// stabilize returns the stable system prompt prefix to send to the provider
// and an optional volatileDelta to append to <runtime_context> when the
// incoming prompt's git status changed after Turn 1.
func (c *sessionPrefixCache) stabilize(sessionID, modelID, incomingPrompt string) (stablePrompt, volatileDelta string) {
	if c == nil || sessionID == "" || incomingPrompt == "" {
		return incomingPrompt, ""
	}

	stripped, gitBlock := extractGitStatusSnapshot(incomingPrompt)
	staticDigest := sha256.Sum256([]byte(stripVolatileDate(stripped)))

	c.mu.Lock()
	defer c.mu.Unlock()

	c.seq++
	entry, ok := c.entries[sessionID]
	if !ok || entry.modelID != modelID || entry.staticDigest != staticDigest {
		if len(c.entries) >= maxPrefixCacheSessions {
			c.evictOldestLocked()
		}
		c.entries[sessionID] = &frozenPrefixEntry{
			modelID:      modelID,
			staticDigest: staticDigest,
			frozenPrompt: incomingPrompt,
			lastGitBlock: gitBlock,
			lastUsedSeq:  c.seq,
		}
		c.stats.Resets++
		return incomingPrompt, ""
	}

	entry.lastUsedSeq = c.seq
	c.stats.Hits++

	if gitBlock != "" && gitBlock != entry.lastGitBlock {
		entry.lastGitBlock = gitBlock
		c.stats.VolatileDeltasMoved++
		return entry.frozenPrompt, "<git_status_update>\n" + gitBlock + "\n</git_status_update>"
	}
	return entry.frozenPrompt, ""
}

func (c *sessionPrefixCache) Stats() PrefixCacheStats {
	if c == nil {
		return PrefixCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

func (c *sessionPrefixCache) evictOldestLocked() {
	var oldestKey string
	var oldestSeq uint64
	first := true
	for k, e := range c.entries {
		if first || e.lastUsedSeq < oldestSeq {
			first = false
			oldestKey = k
			oldestSeq = e.lastUsedSeq
		}
	}
	if oldestKey != "" {
		delete(c.entries, oldestKey)
	}
}

func extractGitStatusSnapshot(prompt string) (stripped, gitBlock string) {
	const marker = "Git status (snapshot at conversation start - may be outdated):"
	idx := strings.Index(prompt, marker)
	if idx >= 0 {
		endIdx := strings.Index(prompt[idx:], "\n</env>")
		if endIdx > 0 {
			block := strings.TrimSpace(prompt[idx+len(marker) : idx+endIdx])
			stripped = prompt[:idx] + prompt[idx+endIdx:]
			return stripped, block
		}
	}
	for _, tag := range []string{"git_status", "git-status"} {
		openTag := "<" + tag + ">"
		closeTag := "</" + tag + ">"
		start := strings.Index(prompt, openTag)
		if start < 0 {
			continue
		}
		end := strings.Index(prompt[start:], closeTag)
		if end < 0 {
			continue
		}
		block := strings.TrimSpace(prompt[start+len(openTag) : start+end])
		stripped = prompt[:start] + prompt[start+end+len(closeTag):]
		return stripped, block
	}
	return prompt, ""
}

func stripVolatileDate(prompt string) string {
	const prefix = "Today's date: "
	idx := strings.Index(prompt, prefix)
	if idx < 0 {
		return prompt
	}
	nl := strings.IndexByte(prompt[idx:], '\n')
	if nl < 0 {
		return prompt[:idx]
	}
	return prompt[:idx] + prompt[idx+nl:]
}
