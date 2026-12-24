package skills

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The 3D guide is sent with every request of a 3D session, so its body must
// stay small; the detail lives in files it names, read on demand. It ships as
// markdown only: the model writes its helpers inline from the recipes.
func TestThreeJSWorldsSkillIsMarkdownOnly(t *testing.T) {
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

	refs := []string{
		"references/effects.md", "references/elements.md", "references/modeling.md",
		"references/polish.md", "references/worlds.md", "references/mistakes.md",
		"references/qa.md", "references/rendering.md", "references/shaders.md",
		"references/direction.md", "references/landscapes.md", "references/geometry-craft.md",
	}
	for _, name := range refs {
		require.Contains(t, skill.Instructions, name, "the guide must point at %s", name)
		data, err := BuiltinFS().ReadFile("builtin/threejs-worlds/" + name)
		require.NoError(t, err, name)
		require.NotEmpty(t, data, name)
	}

	entries, err := BuiltinFS().ReadDir("builtin/threejs-worlds")
	require.NoError(t, err)
	for _, e := range entries {
		require.NotEqual(t, "assets", e.Name(), "the 3D guide ships markdown only")
	}

	// The QA report protocol the completion gate parses must stay documented.
	qa, err := BuiltinFS().ReadFile("builtin/threejs-worlds/references/qa.md")
	require.NoError(t, err)
	for _, field := range []string{
		"function installAtlas3D(", "atlas3d: 1", "ok: failed.length === 0",
		"failed, details, warnings", "window.__atlas3d", "renderer.info.render", "verifyTags",
	} {
		require.Contains(t, string(qa), field, field)
	}

	// Nothing in the guide may point at helper scripts that do not ship.
	files := append([]string{"builtin/threejs-worlds/SKILL.md"}, func() []string {
		out := make([]string, 0, len(refs))
		for _, name := range refs {
			out = append(out, "builtin/threejs-worlds/"+name)
		}
		return out
	}()...)
	for _, name := range files {
		data, err := BuiltinFS().ReadFile(name)
		require.NoError(t, err, name)
		text := string(data)
		require.NotContains(t, text, "assets/", name)
		require.NotContains(t, text, "atlas3d-", name)
		require.NotContains(t, text, "model-kit", name)
	}
}
