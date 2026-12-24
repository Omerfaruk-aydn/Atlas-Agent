package agent

import (
	"os"
	"os/exec"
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

func TestSnapshotProjectIgnoresPristineNestedRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is required for the nested repository fixture")
	}
	root := t.TempDir()
	clone := filepath.Join(root, "joyride")
	require.NoError(t, os.MkdirAll(clone, 0o755))
	run := func(args ...string) {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = clone
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("upstream\n"), 0o644))
	run("add", "README.md")
	run("commit", "-q", "-m", "initial")

	snapshot, err := snapshotProject(t.Context(), root)
	require.NoError(t, err)
	require.Empty(t, snapshot, "a pristine nested checkout is an import, not a change")
	require.NoError(t, os.WriteFile(filepath.Join(root, "REPORT.md"), []byte("report\n"), 0o644))
	snapshot, err = snapshotProject(t.Context(), root)
	require.NoError(t, err)
	require.Contains(t, snapshot, filepath.Join(root, "REPORT.md"))
	require.NotContains(t, snapshot, filepath.Join(clone, "README.md"))

	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("edited locally\n"), 0o644))
	snapshot, err = snapshotProject(t.Context(), root)
	require.NoError(t, err)
	require.Contains(t, snapshot, filepath.Join(clone, "README.md"))
}
