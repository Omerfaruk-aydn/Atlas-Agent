package skills

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSecurityAuditBuiltinDiscovered pins the vendored Cloudflare
// security-audit skill: it must be discoverable as a builtin and its
// runtime files must be embedded.
func TestSecurityAuditBuiltinDiscovered(t *testing.T) {
	t.Parallel()

	var found *Skill
	for _, s := range DiscoverBuiltin() {
		if s.Name == "security-audit" {
			found = s
		}
	}
	require.NotNil(t, found)
	require.Equal(t, "MIT", found.License)
	require.Contains(t, found.Description, "security audit")

	for _, name := range []string{"SKILL.md", "advise.cjs", "validate-findings.cjs", "unit-review/merge-units.cjs", "diff-review/gate.cjs"} {
		data, err := BuiltinFS().ReadFile("builtin/security-audit/" + name)
		require.NoError(t, err, name)
		require.NotEmpty(t, data, name)
	}

	// No upstream dev test file may ship in the binary.
	_, err := BuiltinFS().ReadFile("builtin/security-audit/advise.test.cjs")
	require.Error(t, err)
}
