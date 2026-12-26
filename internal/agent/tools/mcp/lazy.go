package mcp

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

// Lazy MCP lifecycle.
//
// MCP servers are child processes (often npx/uv plus a whole tool runtime) and
// can hold 50-300 MB each. Starting them with the app meant paying that cost
// even when no turn ever used them, and keeping it for the whole process
// lifetime. With ArmLazy the servers start on the first turn or MCP operation
// that needs them, and close again after a period without MCP activity
// (default 10 minutes; ATLAS_MCP_IDLE_TIMEOUT overrides, "0"/"off" disables).
// The next turn starts them again.

const (
	defaultMCPIdleTimeout = 10 * time.Minute
	mcpIdleCheckInterval  = 30 * time.Second
)

var (
	lazyMu          sync.Mutex
	lazyCtx         context.Context
	lazyPermissions permission.Service
	lazyCfg         *config.ConfigStore
	lazyArmed       bool
	lazyStarted     bool
	lazyEpoch       uint64
	lazyActive      atomic.Int64
	lazyLastUse     atomic.Int64
)

// ArmLazy installs lazy MCP management for this app process. It does not
// connect any server until EnsureStarted is called.
func ArmLazy(ctx context.Context, permissions permission.Service, cfg *config.ConfigStore) {
	lazyMu.Lock()
	lazyCtx = ctx
	lazyPermissions = permissions
	lazyCfg = cfg
	lazyArmed = true
	if !lazyStarted {
		lazyLastUse.Store(time.Now().UnixNano())
	}
	lazyEpoch++
	epoch := lazyEpoch
	lazyMu.Unlock()
	go lazyWatchdog(ctx, epoch)
}

// EnsureStarted starts MCP initialization if it has not run yet. It is
// idempotent and never blocks: initialization connects servers in the
// background exactly like Initialize did at startup. It is a no-op for apps
// that never called ArmLazy (tests and embedders that manage Initialize
// themselves).
func EnsureStarted(ctx context.Context) {
	lazyMu.Lock()
	if !lazyArmed {
		lazyMu.Unlock()
		return
	}
	lazyLastUse.Store(time.Now().UnixNano())
	if lazyStarted {
		lazyMu.Unlock()
		return
	}
	lazyStarted = true
	runCtx, perms, cfg := lazyCtx, lazyPermissions, lazyCfg
	lazyMu.Unlock()
	if runCtx == nil {
		runCtx = ctx
	}
	epoch := armInitCycle()
	go initializeCore(runCtx, perms, cfg, epoch)
}

// Touch records MCP-related activity, keeping idle close from firing.
func Touch() {
	lazyMu.Lock()
	armed := lazyArmed
	lazyMu.Unlock()
	if armed {
		lazyLastUse.Store(time.Now().UnixNano())
	}
}

// BeginActivity marks a turn or operation as in flight so idle close will not
// tear servers down mid-run. The returned function releases the hold.
func BeginActivity() func() {
	lazyMu.Lock()
	armed := lazyArmed
	lazyMu.Unlock()
	if !armed {
		return func() {}
	}
	lazyActive.Add(1)
	lazyLastUse.Store(time.Now().UnixNano())
	var once sync.Once
	return func() {
		once.Do(func() {
			lazyActive.Add(-1)
			lazyLastUse.Store(time.Now().UnixNano())
		})
	}
}

// lazilyManaged reports whether Reinitialize should reconcile now. While lazy
// servers have never started, a config write does not need to spawn them: the
// next EnsureStarted reads the latest config anyway.
func lazilyManaged() bool {
	lazyMu.Lock()
	defer lazyMu.Unlock()
	return lazyArmed && !lazyStarted
}

// mcpIdleTimeout returns the configured idle window; 0 disables idle close.
func mcpIdleTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv("ATLAS_MCP_IDLE_TIMEOUT"))
	if raw == "" {
		return defaultMCPIdleTimeout
	}
	if raw == "0" || strings.EqualFold(raw, "off") || strings.EqualFold(raw, "false") {
		return 0
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed < 0 {
		slog.Warn("Ignoring invalid ATLAS_MCP_IDLE_TIMEOUT", "value", raw)
		return defaultMCPIdleTimeout
	}
	return parsed
}

func lazyWatchdog(ctx context.Context, epoch uint64) {
	ticker := time.NewTicker(mcpIdleCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		lazyMu.Lock()
		if !lazyArmed || lazyEpoch != epoch {
			lazyMu.Unlock()
			return
		}
		started := lazyStarted
		lazyMu.Unlock()
		if !started || lazyActive.Load() > 0 {
			continue
		}
		timeout := mcpIdleTimeout()
		if timeout <= 0 {
			continue
		}
		last := time.Unix(0, lazyLastUse.Load())
		if time.Since(last) < timeout {
			continue
		}
		closeIdleMCP()
	}
}

// closeIdleMCP tears down every MCP server session, clears what they
// registered in the process-global registries, and resets the lifecycle so
// the next EnsureStarted starts a fresh cycle.
func closeIdleMCP() {
	lazyMu.Lock()
	if !lazyStarted {
		lazyMu.Unlock()
		return
	}
	lazyStarted = false
	cfg := lazyCfg
	lazyMu.Unlock()

	names := map[string]struct{}{}
	for name := range states.Copy() {
		names[name] = struct{}{}
	}
	for name := range sessions.Copy() {
		names[name] = struct{}{}
	}
	if cfg != nil {
		for name := range cfg.Config().MCP {
			names[name] = struct{}{}
		}
	}
	for name := range names {
		teardown(name)
		states.Del(name)
	}

	// Invalidate the finished init cycle so stragglers from it are ignored
	// and a fresh cycle can arm the wait gate again.
	initMu.Lock()
	initEpoch++
	initStarted = false
	initClosed = true
	initMu.Unlock()

	slog.Info("Closed idle MCP servers", "count", len(names))
}
