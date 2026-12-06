package designsync

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWatcherManagerUnlinkedWorkspaceStartsNothing(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	mgr := NewWatcherManager(context.Background(), root, 25*time.Millisecond)
	defer mgr.StopAll()

	n, err := mgr.StartLinked()
	require.NoError(t, err)
	require.Equal(t, 0, n)
	require.Equal(t, 0, mgr.ActiveCount())
	require.False(t, ActiveWatcher(root, "landing"))

	st, err := NewEngine(root).Status("landing")
	require.NoError(t, err)
	require.False(t, st.Linked)
	require.False(t, st.WatcherActive)
}

func TestWatcherManagerLifecycleLinkUnlinkAndShutdown(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, _ := makeTestDesign(t, root, "landing")

	htmlSrc := `<div data-atlas-id="card1" class="card"><p data-atlas-id="title1" class="title">Initial</p></div>` + "\n"
	cssSrc := ".title {\n  color: #111827;\n}\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(htmlSrc), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "styles.css"), []byte(cssSrc), 0o644))

	mgr := NewWatcherManager(context.Background(), root, 25*time.Millisecond)
	defer mgr.StopAll()

	// Before link: nothing active.
	n, err := mgr.StartLinked()
	require.NoError(t, err)
	require.Equal(t, 0, n)

	// Linking automatically starts the watcher for this workspace.
	engine := NewEngine(root)
	_, err = engine.Link(LinkOptions{
		DesignFile: "landing",
		Files:      []string{"index.html", "styles.css"},
	})
	require.NoError(t, err)

	require.True(t, mgr.Active("landing"))
	require.Equal(t, 1, mgr.ActiveCount())
	require.True(t, ActiveWatcher(root, "landing"))

	st, err := engine.Status("landing")
	require.NoError(t, err)
	require.True(t, st.Linked)
	require.True(t, st.WatcherActive)

	// Background watcher pulls an external code change into the design doc.
	editedHTML := `<div data-atlas-id="card1" class="card"><p data-atlas-id="title1" class="title">Watcher Synced</p></div>` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(editedHTML), 0o644))
	require.Eventually(t, func() bool {
		doc, _, loadErr := store.Load("landing")
		if loadErr != nil {
			return false
		}
		found := doc.Find("title1")
		return found != nil && found.Node.TextValue() == "Watcher Synced"
	}, 2*time.Second, 20*time.Millisecond)

	// Unlink stops the watcher cleanly.
	require.NoError(t, engine.Unlink("landing"))
	require.False(t, mgr.Active("landing"))
	require.Equal(t, 0, mgr.ActiveCount())
	require.False(t, ActiveWatcher(root, "landing"))

	st, err = engine.Status("landing")
	require.NoError(t, err)
	require.False(t, st.Linked)
	require.False(t, st.WatcherActive)
}

func TestWatcherManagerStartLinkedOnRestartAndNoGoroutineLeak(t *testing.T) {
	root := t.TempDir()
	_, _ = makeTestDesign(t, root, "landing")
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(`<p data-atlas-id="title1" class="title">Hello</p>`+"\n"), 0o644))

	// Link before any manager exists (simulates opening an already-linked workspace).
	engine := NewEngine(root)
	_, err := engine.Link(LinkOptions{
		DesignFile: "landing",
		Files:      []string{"index.html"},
	})
	require.NoError(t, err)
	require.False(t, ActiveWatcher(root, "landing"))

	baseGoroutines := runtime.NumGoroutine()

	mgr := NewWatcherManager(context.Background(), root, 25*time.Millisecond)
	n, err := mgr.StartLinked()
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.True(t, ActiveWatcher(root, "landing"))

	st, err := engine.Status("landing")
	require.NoError(t, err)
	require.True(t, st.WatcherActive)

	// Shutdown stops every watcher goroutine cleanly.
	mgr.StopAll()
	require.Equal(t, 0, mgr.ActiveCount())
	require.False(t, ActiveWatcher(root, "landing"))

	require.Eventually(t, func() bool {
		return runtime.NumGoroutine() <= baseGoroutines+1
	}, 2*time.Second, 20*time.Millisecond)
}
