package skills

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The 3D guide is sent with every request of a 3D session, so its body must
// stay small; the detail lives in files it names, read on demand.
func TestThreeJSWorldsSkillIsCompleteAndCompact(t *testing.T) {
	t.Parallel()
	var skill *Skill
	for _, s := range DiscoverBuiltin() {
		if s.Name == "threejs-worlds" {
			skill = s
		}
	}
	require.NotNil(t, skill)
	require.False(t, skill.DisableModelInvocation)
	require.Less(t, ApproxTokenCount(skill.Instructions), 4500)
	for _, name := range []string{
		"references/polish.md", "references/modeling.md", "references/worlds.md",
		"references/mistakes.md", "references/qa.md", "assets/atlas3d-qa.js", "assets/model-kit.js",
	} {
		require.Contains(t, skill.Instructions, name, "the guide must point at %s", name)
		data, err := BuiltinFS().ReadFile("builtin/threejs-worlds/" + name)
		require.NoError(t, err, name)
		require.NotEmpty(t, data, name)
	}
	hook, err := BuiltinFS().ReadFile("builtin/threejs-worlds/assets/atlas3d-qa.js")
	require.NoError(t, err)
	// The completion gate reads these fields from the report.
	for _, field := range []string{"function installAtlas3D(", "atlas3d: 1", "ok: failed.length === 0", "failed,", "details,", "window.__atlas3d"} {
		require.True(t, strings.Contains(string(hook), field), field)
	}
	kit, err := BuiltinFS().ReadFile("builtin/threejs-worlds/assets/model-kit.js")
	require.NoError(t, err)
	for _, fn := range []string{"kit.bevelBox", "kit.lathe", "kit.panel", "kit.tube", "kit.ring", "kit.array", "kit.merge", "kit.surface", "kit.material", "kit.bakeAO", "kit.ground", "kit.studio", "kit.views", "kit.checks"} {
		require.Contains(t, string(kit), fn+" = ", fn)
		require.Contains(t, skill.Instructions, "`"+fn, "the guide must name %s", fn)
	}
}
