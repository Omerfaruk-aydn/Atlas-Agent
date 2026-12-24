package skills

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpecialistSkillsAreEmbedded(t *testing.T) {
	t.Parallel()
	all, states := DiscoverBuiltinWithStates()
	for _, state := range states {
		require.NoError(t, state.Err, state.Path)
	}
	names := map[string]bool{}
	for _, skill := range all {
		names[skill.Name] = true
	}
	for _, name := range []string{"design-system", "visual-quality", "motion-design", "desktop-automation", "browser-automation", "office-documents", "office-presentations", "data-analysis", "mcp-integration", "team-operations", "security-evidence", "patch-review", "technical-diagrams", "research-evidence", "remote-it-support", "codebase-map"} {
		require.True(t, names[name], name)
	}
}
