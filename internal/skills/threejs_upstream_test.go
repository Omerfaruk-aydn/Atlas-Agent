package skills

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestThreeJSUpstreamEmbeddedDiscoveryAndDisabled(t *testing.T) {
	t.Parallel()
	names := []string{"fundamentals", "geometry", "materials", "lighting", "textures", "animation", "loaders", "shaders", "postprocessing", "interaction", "performance", "react-three-fiber", "asset-pipeline", "webxr", "labels", "physics", "audio", "exporters"}
	disabled := "threejs-lighting"
	all, active, states := DiscoverFromConfig(DiscoveryConfig{DisabledSkills: []string{disabled}})
	require.NotEmpty(t, states)
	for _, topic := range names {
		name := "threejs-" + topic
		t.Run(topic, func(t *testing.T) {
			skill, ok := Find(all, name)
			require.True(t, ok, name)
			require.True(t, skill.Builtin)
			require.Equal(t, fmt.Sprintf("atlas://skills/%s/SKILL.md", name), skill.SkillFilePath)
			body, metadata, err := ReadContent(all, nil, "", skill.SkillFilePath)
			require.NoError(t, err)
			require.Equal(t, name, metadata.Name)
			require.True(t, metadata.Builtin)
			require.Equal(t, SourceSystem, metadata.Source)
			require.Contains(t, string(body), "three.js")
			require.Contains(t, string(body), "atlas://skills/THREEJS-SKILLS-LICENSE.txt")
			_, enabled := Find(active, name)
			require.Equal(t, name != disabled, enabled)
			if name == disabled {
				_, _, err = ReadContent(active, nil, "", skill.SkillFilePath)
				require.ErrorIs(t, err, ErrSkillNotFound)
			}
		})
	}
}
