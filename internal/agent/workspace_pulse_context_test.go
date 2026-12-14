package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codegraph"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workspaceintel"
	"github.com/stretchr/testify/require"
)

func runGitFixture(t *testing.T, root string, args ...string) {
	t.Helper()
	full := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(t.Context(), "git", full...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func TestDeliveryContextIncludesWorkspacePulseAndPreservesDirectFastPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store := engineering.NewStore(t.TempDir())
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/pulse\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "core"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "api"), 0o755))
	corePath := filepath.Join(root, "core", "calc.go")
	apiPath := filepath.Join(root, "api", "use.go")
	require.NoError(t, os.WriteFile(corePath, []byte("package core\n\nfunc N() int { return 1 }\n"), 0o644))
	require.NoError(t, os.WriteFile(apiPath, []byte("package api\n\nimport \"example.com/pulse/core\"\n\nvar _ = core.N\n"), 0o644))

	runGitFixture(t, root, "init")
	runGitFixture(t, root, "config", "user.email", "test@example.com")
	runGitFixture(t, root, "config", "user.name", "Tester")
	runGitFixture(t, root, "add", ".")
	runGitFixture(t, root, "commit", "-m", "init")

	require.NoError(t, os.WriteFile(corePath, []byte("package core\n\nfunc N() int { return 2 }\n"), 0o644))
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(corePath, future, future))

	a := &sessionAgent{engineering: store, workingDir: root}
	text, err := a.deliveryContext(t.Context(), "sess-work", "Implement core fix", nil)
	require.NoError(t, err)
	require.Less(t, len(text), 25*1024)
	require.Contains(t, text, `"workspace_pulse"`)
	require.Contains(t, text, "core/calc.go")
	require.Contains(t, text, `"impacted_files":["api/use.go"]`)

	// Direct-tier fast path stays intact without scanning or embedding workspace_pulse.
	require.NoError(t, store.Update(t.Context(), "sess-direct", func(st *engineering.State) error {
		st.Work = &engineering.WorkState{Budget: engineering.WorkBudget{Tier: engineering.TierDirect}}
		return nil
	}))
	directText, err := a.deliveryContext(t.Context(), "sess-direct", "merhaba", nil)
	require.NoError(t, err)
	require.NotContains(t, directText, `"workspace_pulse"`)
	require.Contains(t, directText, `"omitted for a direct request"`)
}

func TestPrepareTaskContextWithSignalsPrioritizesDirtyAndDiagnosticFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store := engineering.NewStore(t.TempDir())
	cfg := config.NewTestStore(&config.Config{}).Scoped(root)
	require.NoError(t, os.WriteFile(filepath.Join(root, "alpha.go"), []byte("package main\nfunc alpha() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "beta.go"), []byte("package main\nfunc beta() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "gamma.go"), []byte("package main\nfunc gamma() {}\n"), 0o644))

	signals := workspaceintel.Signals{
		Dirty:      map[string]bool{"beta.go": true},
		Diagnostic: map[string]bool{"gamma.go": true},
	}
	packet, err := prepareTaskContextWithSignals(
		context.Background(),
		cfg,
		store,
		session.Todo{ID: "t1", Content: "Inspect handlers", OwnedPaths: []string{"."}},
		codegraph.CodeGraph{},
		signals,
	)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(packet.Sources), 3)
	require.Equal(t, "gamma.go", packet.Sources[0].Path)
	require.Equal(t, "beta.go", packet.Sources[1].Path)
}
