package designsync

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"
)

// SyncEvent records one observation or action performed by Watcher.
type SyncEvent struct {
	Timestamp    int64      `json:"timestamp"`
	Origin       SyncOrigin `json:"origin"`
	Action       string     `json:"action"` // "pull_code", "push_canvas", "suppressed", "conflict", "error"
	SyncRevision int64      `json:"sync_revision"`
	Details      string     `json:"details,omitempty"`
}

// Watcher monitors linked source files and the design file for changes and
// applies two-way sync while preventing feedback loops via origin tagging,
// revision numbers, and content-hash suppression.
type Watcher struct {
	engine     *Engine
	designFile string
	interval   time.Duration

	mu             sync.Mutex
	running        bool
	cancel         context.CancelFunc
	done           chan struct{}
	lastAppliedRev int64
	lastDesignRev  string
	lastFileHashes map[string]string
	events         []SyncEvent
	onEvent        func(SyncEvent)
}

// NewWatcher creates a bidirectional file watcher for designFile.
func NewWatcher(engine *Engine, designFile string, interval time.Duration) *Watcher {
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	return &Watcher{
		engine:         engine,
		designFile:     designFile,
		interval:       interval,
		lastFileHashes: map[string]string{},
	}
}

// OnEvent registers an optional callback fired on each sync event.
func (w *Watcher) OnEvent(fn func(SyncEvent)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onEvent = fn
}

// Running reports whether the background watch loop is active.
func (w *Watcher) Running() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

// Events returns a copy of recorded sync events.
func (w *Watcher) Events() []SyncEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]SyncEvent, len(w.events))
	copy(out, w.events)
	return out
}

// Start begins watching in a background goroutine until ctx is cancelled or
// Stop is called.
func (w *Watcher) Start(ctx context.Context) error {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return nil
	}
	if err := w.seedLocked(); err != nil {
		w.mu.Unlock()
		return err
	}
	watchCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.done = make(chan struct{})
	w.running = true
	w.mu.Unlock()

	go func() {
		defer func() {
			w.mu.Lock()
			w.running = false
			close(w.done)
			w.mu.Unlock()
		}()
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				if _, err := w.PollOnce(); errors.Is(err, ErrNotLinked) {
					return
				}
			}
		}
	}()
	return nil
}

// Stop terminates the background watch loop and waits for it to exit.
func (w *Watcher) Stop() {
	w.mu.Lock()
	if !w.running {
		w.mu.Unlock()
		return
	}
	cancel := w.cancel
	done := w.done
	w.mu.Unlock()

	cancel()
	<-done
}

// PollOnce checks linked source files and the design file once, performing at
// most one directional sync and suppressing self-originated echoes.
func (w *Watcher) PollOnce() (SyncEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	manifest, err := w.engine.LoadManifest(w.designFile)
	if err != nil {
		return SyncEvent{}, err
	}
	if w.lastAppliedRev == 0 {
		w.syncSnapshotLocked(manifest)
	}

	// Check if any linked source file changed externally (hash differs from
	// both our last written hash and the manifest's base hash).
	allFiles := append(append([]string{}, manifest.MarkupFiles...), manifest.StyleFiles...)
	codeChanged := false
	for _, rel := range allFiles {
		abs := filepath.Join(w.engine.Root, filepath.FromSlash(rel))
		h, err := HashFile(abs)
		if err != nil {
			continue
		}
		if h != w.lastFileHashes[rel] && h != manifest.BaseHashes[rel] {
			codeChanged = true
			break
		}
	}

	// Check if design file changed externally.
	curDesignRev, revErr := w.engine.Store.Stat(w.designFile)
	canvasChanged := revErr == nil && curDesignRev != w.lastDesignRev && curDesignRev != manifest.DesignRev

	if !codeChanged && !canvasChanged {
		return SyncEvent{}, nil
	}

	// If both changed simultaneously, report conflict and do not overwrite.
	if codeChanged && canvasChanged {
		ev := SyncEvent{
			Timestamp:    w.engine.now().Unix(),
			Origin:       manifest.LastOrigin,
			Action:       "conflict",
			SyncRevision: manifest.SyncRevision,
			Details:      "both canvas and source files changed concurrently",
		}
		w.recordEventLocked(ev)
		return ev, ErrConflict
	}

	if codeChanged {
		res, err := w.engine.PullCode(PullOptions{DesignFile: w.designFile})
		if err != nil {
			ev := SyncEvent{
				Timestamp:    w.engine.now().Unix(),
				Origin:       OriginCode,
				Action:       "error",
				SyncRevision: manifest.SyncRevision,
				Details:      err.Error(),
			}
			w.recordEventLocked(ev)
			return ev, err
		}
		if updated, err := w.engine.LoadManifest(w.designFile); err == nil {
			w.syncSnapshotLocked(updated)
		}
		action := "pull_code"
		if res.NoOp {
			action = "suppressed"
		}
		ev := SyncEvent{
			Timestamp:    w.engine.now().Unix(),
			Origin:       OriginCode,
			Action:       action,
			SyncRevision: res.SyncRevision,
		}
		w.recordEventLocked(ev)
		return ev, nil
	}

	// Canvas changed -> push to code.
	res, err := w.engine.PushCanvas(PushOptions{DesignFile: w.designFile, Force: false})
	if err != nil {
		action := "error"
		if err == ErrConflict {
			action = "conflict"
		}
		ev := SyncEvent{
			Timestamp:    w.engine.now().Unix(),
			Origin:       OriginCanvas,
			Action:       action,
			SyncRevision: manifest.SyncRevision,
			Details:      err.Error(),
		}
		w.recordEventLocked(ev)
		return ev, err
	}
	if updated, err := w.engine.LoadManifest(w.designFile); err == nil {
		w.syncSnapshotLocked(updated)
	} else {
		w.lastDesignRev = curDesignRev
	}
	action := "push_canvas"
	if res.NoOp {
		action = "suppressed"
		w.lastDesignRev = curDesignRev
	}
	ev := SyncEvent{
		Timestamp:    w.engine.now().Unix(),
		Origin:       OriginCanvas,
		Action:       action,
		SyncRevision: res.SyncRevision,
	}
	w.recordEventLocked(ev)
	return ev, nil
}

func (w *Watcher) seedLocked() error {
	manifest, err := w.engine.LoadManifest(w.designFile)
	if err != nil {
		return err
	}
	w.syncSnapshotLocked(manifest)
	return nil
}

func (w *Watcher) syncSnapshotLocked(m *LinkManifest) {
	w.lastAppliedRev = m.SyncRevision
	w.lastDesignRev = m.DesignRev
	w.lastFileHashes = make(map[string]string, len(m.BaseHashes))
	for k, v := range m.BaseHashes {
		w.lastFileHashes[k] = v
	}
}

func (w *Watcher) recordEventLocked(ev SyncEvent) {
	const maxEvents = 100
	if len(w.events) >= maxEvents {
		w.events = append(w.events[1:], ev)
	} else {
		w.events = append(w.events, ev)
	}
	if w.onEvent != nil {
		w.onEvent(ev)
	}
}
