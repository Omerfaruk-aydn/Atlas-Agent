package workspaceintel

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/stretchr/testify/require"
)

type stubFileTracker struct {
	paths []string
}

func (s stubFileTracker) RecordRead(context.Context, string, string) {}

func (s stubFileTracker) LastReadTime(context.Context, string, string) time.Time {
	return time.Time{}
}

func (s stubFileTracker) ListReadFiles(context.Context, string) ([]string, error) {
	return s.paths, nil
}

func runGit(t *testing.T, root string, args ...string) {
	t.Helper()
	full := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(t.Context(), "git", full...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func TestParseGitStatusPorcelainZ(t *testing.T) {
	t.Parallel()

	raw := "## feat/deep-workspace...origin/main [ahead 2, behind 1]\x00" +
		" M internal/agent/delivery_context.go\x00" +
		"A  internal/workspaceintel/pulse.go\x00" +
		"R  new_name.go\x00old_name.go\x00" +
		"?? untracked.txt\x00" +
		"UU conflict.go\x00"

	gp := parseGitStatusPorcelainZ([]byte(raw))
	require.NotNil(t, gp)
	require.Equal(t, "feat/deep-workspace", gp.Branch)
	require.Equal(t, "origin/main", gp.Upstream)
	require.Equal(t, 2, gp.Ahead)
	require.Equal(t, 1, gp.Behind)
	require.Equal(t, []string{"internal/workspaceintel/pulse.go", "new_name.go"}, gp.Staged)
	require.Equal(t, []string{"internal/agent/delivery_context.go"}, gp.Modified)
	require.Equal(t, []string{"untracked.txt"}, gp.Untracked)
	require.Equal(t, []string{"conflict.go"}, gp.Conflicted)
	require.Equal(t, 5, gp.TotalDirty)
}

func TestCollectWorkspacePulseAndDependents(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store := engineering.NewStore(t.TempDir())

	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "core"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "api"), 0o755))
	coreFile := filepath.Join(root, "core", "store.go")
	apiFile := filepath.Join(root, "api", "handler.go")
	require.NoError(t, os.WriteFile(coreFile, []byte("package core\n\nfunc Value() int { return 1 }\n"), 0o644))
	require.NoError(t, os.WriteFile(apiFile, []byte("package api\n\nimport \"example.com/demo/core\"\n\nvar _ = core.Value\n"), 0o644))

	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Tester")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "init")

	// Modify core/store.go so api/handler.go appears as an impacted dependent.
	require.NoError(t, os.WriteFile(coreFile, []byte("package core\n\nfunc Value() int { return 2 }\n"), 0o644))
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(coreFile, future, future))

	pm, err := store.RefreshProject(t.Context(), root)
	require.NoError(t, err)

	pulse := Collect(t.Context(), Options{
		Root:        root,
		SessionID:   "s1",
		FileTracker: stubFileTracker{paths: []string{apiFile, filepath.Join(t.TempDir(), "outside.go")}},
		ProjectMap:  &pm,
	})
	require.False(t, pulse.IsEmpty())
	require.NotNil(t, pulse.Git)
	require.Equal(t, 1, pulse.Git.TotalDirty)
	require.Contains(t, pulse.Git.DirtyPaths(), "core/store.go")
	require.Equal(t, []string{"api/handler.go"}, pulse.RecentFiles)
	require.Equal(t, []string{"api/handler.go"}, pulse.ImpactedFiles)

	sig := pulse.Signals()
	require.True(t, sig.Dirty["core/store.go"])
	require.True(t, sig.Impacted["api/handler.go"])
	require.True(t, sig.Recent["api/handler.go"])

	bounded := pulse.Bounded(160)
	data, err := json.Marshal(bounded)
	require.NoError(t, err)
	require.LessOrEqual(t, len(data), 160)
	require.True(t, bounded.Truncated)
}

func TestCollectGracefulOutsideGit(t *testing.T) {
	nonGit := t.TempDir()
	// Prevent git from walking past the temp directory into an ancestor repo
	// (e.g. if the user's home or Temp parent contains a .git directory).
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(nonGit))
	pulse := Collect(t.Context(), Options{Root: nonGit})
	require.Nil(t, pulse.Git)
	require.True(t, pulse.IsEmpty())
}
