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
	require.Len(t, second.Files, 1)
	require.Equal(t, first.Files[0].Fingerprint, second.Files[0].Fingerprint)
	require.Equal(t, 0, second.Changed)

	// Modifying content and advancing mtime invalidates the cached entry.
	require.NoError(t, os.WriteFile(goFile, []byte("package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println() }\n"), 0o644))
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(goFile, future, future))

	third, err := store.RefreshProject(t.Context(), root)
	require.NoError(t, err)
	require.Len(t, third.Files, 1)
	require.NotEqual(t, first.Files[0].Fingerprint, third.Files[0].Fingerprint)
	require.Equal(t, []string{"fmt"}, third.Files[0].Imports)
	require.Equal(t, 1, third.Changed)
}

func TestRefreshProject_PolyglotImportsAndReverseDependents(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dataDir := t.TempDir()
	files := map[string]string{
		"go.mod":                   "module example.com/app\n",
		"pkg/auth/token.go":        "package auth\n",
		"cmd/server/main.go":       "package main\n\nimport \"example.com/app/pkg/auth\"\n\nvar _ = auth.Token\n",
		"web/src/api.ts":           "export const ok = true;\n",
		"web/src/pages/home.tsx":   "import { ok } from '../api';\nimport './local';\nexport const Home = () => ok;\n",
		"py/app/core.py":           "VALUE = 1\n",
		"py/app/handler.py":        "from .core import VALUE\n",
		"py/tests/test_handler.py": "from app.core import VALUE\n",
		"src/engine/mod.rs":        "pub fn run() {}\n",
		"src/lib.rs":               "mod helper;\nuse crate::engine::run;\n",
		"src/helper.rs":            "pub fn help() {}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}

	store := NewStore(dataDir)
	m, err := store.RefreshProject(t.Context(), root)
	require.NoError(t, err)

	require.Equal(t, []string{"cmd/server/main.go"}, m.ReverseDependents([]string{"pkg/auth/token.go"}, 10))
	require.Equal(t, []string{"web/src/pages/home.tsx"}, m.ReverseDependents([]string{"web/src/api.ts"}, 10))
	require.Equal(t, []string{"py/app/handler.py", "py/tests/test_handler.py"}, m.ReverseDependents([]string{"py/app/core.py"}, 10))
	require.Equal(t, []string{"src/lib.rs"}, m.ReverseDependents([]string{"src/helper.rs"}, 10))
	require.Equal(t, []string{"src/lib.rs"}, m.ReverseDependents([]string{"src/engine/mod.rs"}, 10))
}
