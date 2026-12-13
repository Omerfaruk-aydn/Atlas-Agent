package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/stretchr/testify/require"
)

func TestInstallSecurityAuditMaterializesSkill(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir, written, skipped, err := InstallSecurityAudit(root, false)
	require.NoError(t, err)
	require.Greater(t, written, 50)
	require.Equal(t, 0, skipped)
	require.True(t, strings.HasSuffix(dir, "/.atlas/security-audit") || strings.HasSuffix(dir, "\\.atlas\\security-audit"), dir)

	for _, name := range []string{"SKILL.md", "advise.cjs", "validate-findings.cjs", "unit-review/merge-units.cjs", "diff-review/gate.cjs"} {
		_, err := os.Stat(filepath.Join(root, ".atlas", "security-audit", filepath.FromSlash(name)))
		require.NoError(t, err, name)
	}

	// Second install skips everything already matching.
	_, written2, skipped2, err := InstallSecurityAudit(root, false)
	require.NoError(t, err)
	require.Equal(t, 0, written2)
	require.Equal(t, written, skipped2)

	// Force rewrites.
	_, written3, skipped3, err := InstallSecurityAudit(root, true)
	require.NoError(t, err)
	require.Equal(t, written, written3)
	require.Equal(t, 0, skipped3)
}

func TestSecurityAuditToolInstalls(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tool := NewSecurityAuditTool(permission.NewPermissionService(root, true, nil), root)
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "1", Name: SecurityAuditToolName, Input: `{}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, ".atlas/security-audit")
}
