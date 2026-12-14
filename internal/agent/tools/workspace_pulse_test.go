package tools

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workspaceintel"
	"github.com/stretchr/testify/require"
)

func runGitToolFixture(t *testing.T, root string, args ...string) {
	t.Helper()
	full := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(t.Context(), "git", full...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func TestWorkspacePulseToolAndProjectMapDependents(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store := engineering.NewStore(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	libPath := filepath.Join(root, "src", "lib.ts")
	appPath := filepath.Join(root, "src", "app.ts")
	require.NoError(t, os.WriteFile(libPath, []byte("export const x = 1;\n"), 0o644))
	require.NoError(t, os.WriteFile(appPath, []byte("import { x } from './lib';\nconsole.log(x);\n"), 0o644))

	runGitToolFixture(t, root, "init")
	runGitToolFixture(t, root, "config", "user.email", "test@example.com")
	runGitToolFixture(t, root, "config", "user.name", "Tester")
	runGitToolFixture(t, root, "add", ".")
	runGitToolFixture(t, root, "commit", "-m", "init")

	require.NoError(t, os.WriteFile(libPath, []byte("export const x = 2;\n"), 0o644))
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(libPath, future, future))

	pulseTool := NewWorkspacePulseTool(root, store, nil, nil)
	resp, err := pulseTool.Run(t.Context(), fantasy.ToolCall{
		Name:  WorkspacePulseToolName,
		Input: `{"refresh_map":true}`,
	})
	require.NoError(t, err)
	require.False(t, resp.IsError)

	var pulse workspaceintel.Pulse
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &pulse))
	require.NotNil(t, pulse.Git)
	require.Contains(t, pulse.Git.DirtyPaths(), "src/lib.ts")
	require.Equal(t, []string{"src/app.ts"}, pulse.ImpactedFiles)

	pmTool := NewProjectMapTool(root, store)
	depResp, err := pmTool.Run(t.Context(), fantasy.ToolCall{
		Name:  "project_map",
		Input: `{"action":"dependents","file_path":"src/lib.ts"}`,
	})
	require.NoError(t, err)
	require.False(t, depResp.IsError)

	var depOut struct {
		Target     string   `json:"target"`
		Dependents []string `json:"dependents"`
		Count      int      `json:"count"`
	}
	require.NoError(t, json.Unmarshal([]byte(depResp.Content), &depOut))
	require.Equal(t, "src/lib.ts", depOut.Target)
	require.Equal(t, 1, depOut.Count)
	require.Equal(t, []string{"src/app.ts"}, depOut.Dependents)
}
