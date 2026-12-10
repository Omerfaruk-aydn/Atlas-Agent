package engineering

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRefreshProject_IncrementalCache(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dataDir := t.TempDir()
	goFile := filepath.Join(root, "main.go")
	require.NoError(t, os.WriteFile(goFile, []byte("package main\n\nfunc main() {}\n"), 0o644))

	store := NewStore(dataDir)
	first, err := store.RefreshProject(t.Context(), root)
	require.NoError(t, err)
	require.Len(t, first.Files, 1)
	require.NotZero(t, first.Files[0].ModTimeUnixNano)
	require.Equal(t, 1, first.Changed)

	// Second refresh with unchanged mtime and size reuses cached entry.
	second, err := store.RefreshProject(t.Context(), root)
	require.NoError(t, err)
	require.Len(t, m.Files, 1)
	require.Equal(t, 1, m.Changed)
	require.Equal(t, []string{"fmt"}, m.Files[0].Imports)
	m, err = s.RefreshProject(t.Context(), root)
	require.NoError(t, err)
	require.Zero(t, m.Changed)
	require.NoError(t, os.Remove(filepath.Join(root, "main.go")))
	m, err = s.RefreshProject(t.Context(), root)
	require.NoError(t, err)
	require.Equal(t, 1, m.Removed)
}
