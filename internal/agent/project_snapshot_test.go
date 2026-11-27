package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSnapshotProjectTracksLargeFilesByStamp(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	big := filepath.Join(root, "model.glb")
	require.NoError(t, os.WriteFile(big, []byte(strings.Repeat("x", baselineMaxBytes+1)), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "build.py"), []byte("print(1)\n"), 0o644))

	before, err := snapshotProject(t.Context(), root)
	require.NoError(t, err)
	require.True(t, before[big].tooLarge)
	require.NotEmpty(t, before[big].stamp)
	require.Empty(t, before[big].content)

	same, err := snapshotProject(t.Context(), root)
	require.NoError(t, err)
	require.False(t, same[big].changedFrom(before[big]))

	require.NoError(t, os.WriteFile(big, []byte(strings.Repeat("y", baselineMaxBytes+2)), 0o644))
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(big, later, later))
	after, err := snapshotProject(t.Context(), root)
	require.NoError(t, err)
	require.True(t, after[big].changedFrom(before[big]))
}
