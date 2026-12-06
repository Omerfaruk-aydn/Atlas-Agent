package designsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
)

var (
	managersMu     sync.RWMutex
	activeManagers = map[string]*WatcherManager{}
)

// WatcherManager manages background Watcher lifecycles for linked design files
// under one project root. Unlinked workspaces start zero watchers.
type WatcherManager struct {
	root     string
	interval time.Duration
	ctx      context.Context
	cancel   context.CancelFunc

	mu       sync.Mutex
	watchers map[string]*Watcher
	closed   bool
}

// NewWatcherManager creates and registers a WatcherManager for root. Call
// StopAll on shutdown to stop all active watchers and unregister the manager.
func NewWatcherManager(ctx context.Context, root string, interval time.Duration) *WatcherManager {
	if ctx == nil {
		ctx = context.Background()
	}
	watchCtx, cancel := context.WithCancel(ctx)
	canon := canonicalRoot(root)
	m := &WatcherManager{
		root:     canon,
		interval: interval,
		ctx:      watchCtx,
		cancel:   cancel,
		watchers: map[string]*Watcher{},
	}
	if canon != "" {
		managersMu.Lock()
		activeManagers[canon] = m
		managersMu.Unlock()
	}
	return m
}

// StartLinked scans .atlas/design/sync for existing link manifests and starts
// a Watcher for each linked design file. Returns 0 without spawning goroutines
// when the workspace has no linked design files.
func (m *WatcherManager) StartLinked() (int, error) {
	if m == nil || m.root == "" {
		return 0, nil
	}
	syncDir := filepath.Join(m.root, filepath.FromSlash(SyncDir))
	entries, err := os.ReadDir(syncDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	started := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		designFile := strings.TrimSuffix(entry.Name(), ".json")
		if !design.ValidName(designFile) {
			continue
		}
		if err := m.Ensure(designFile); err != nil {
			if errors.Is(err, ErrNotLinked) {
				continue
			}
			return started, err
		}
		started++
	}
	return started, nil
}

// Ensure starts a Watcher for designFile if one is not already running.
func (m *WatcherManager) Ensure(designFile string) error {
	if m == nil || !design.ValidName(designFile) {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	if existing, ok := m.watchers[designFile]; ok && existing.Running() {
		m.mu.Unlock()
		return nil
	}
	w := NewWatcher(NewEngine(m.root), designFile, m.interval)
	if err := w.Start(m.ctx); err != nil {
		m.mu.Unlock()
		return err
	}
	m.watchers[designFile] = w
	m.mu.Unlock()
	return nil
}

// Stop stops and removes the Watcher for designFile, if running.
func (m *WatcherManager) Stop(designFile string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	w, ok := m.watchers[designFile]
	delete(m.watchers, designFile)
	m.mu.Unlock()
	if ok && w != nil {
		w.Stop()
	}
}

// StopAll terminates every running watcher, waits for all goroutines to exit,
// and unregisters the manager.
func (m *WatcherManager) StopAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	watchers := make([]*Watcher, 0, len(m.watchers))
	for _, w := range m.watchers {
		watchers = append(watchers, w)
	}
	clear(m.watchers)
	cancel := m.cancel
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, w := range watchers {
		if w != nil {
			w.Stop()
		}
	}

	if m.root != "" {
		managersMu.Lock()
		if activeManagers[m.root] == m {
			delete(activeManagers, m.root)
		}
		managersMu.Unlock()
	}
}

// Active reports whether designFile has a running watcher in this manager.
func (m *WatcherManager) Active(designFile string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.watchers[designFile]
	return ok && w != nil && w.Running()
}

// ActiveCount returns the number of currently running watchers in this manager.
func (m *WatcherManager) ActiveCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, w := range m.watchers {
		if w != nil && w.Running() {
			n++
		}
	}
	return n
}

// ActiveWatcher reports whether a registered WatcherManager for root is
// actively watching designFile.
func ActiveWatcher(root, designFile string) bool {
	mgr := lookupManager(root)
	if mgr == nil {
		return false
	}
	return mgr.Active(designFile)
}

// NotifyLinked ensures a watcher is running for designFile when a
// WatcherManager is active for root.
func NotifyLinked(root, designFile string) {
	mgr := lookupManager(root)
	if mgr == nil {
		return
	}
	_ = mgr.Ensure(designFile)
}

// NotifyUnlinked stops any active watcher for designFile when a
// WatcherManager is active for root.
func NotifyUnlinked(root, designFile string) {
	mgr := lookupManager(root)
	if mgr == nil {
		return
	}
	mgr.Stop(designFile)
}

func lookupManager(root string) *WatcherManager {
	canon := canonicalRoot(root)
	if canon == "" {
		return nil
	}
	managersMu.RLock()
	mgr := activeManagers[canon]
	managersMu.RUnlock()
	return mgr
}

func canonicalRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return filepath.Clean(root)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return filepath.Clean(abs)
}
