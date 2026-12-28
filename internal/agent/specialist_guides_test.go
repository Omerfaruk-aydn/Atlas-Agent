package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/stretchr/testify/require"
)

func TestSpecialistGuidesFor3DRequests(t *testing.T) {
	t.Parallel()
	agent := &sessionAgent{domainGuide: func(name string) (string, bool) { return "instructions for " + name, name != "scene-modeling-disabled" }}
	web := []domainGuide{{name: threeDGuide, body: "base"}}
	blender := []domainGuide{{name: blenderGuide, body: "base"}}
	cases := []struct {
		prompt string
		base   []domainGuide
		want   []string
	}{
		{"yağmurlu neon sokak", web, []string{threeDGuide, "environment-art", "cinematic-lighting"}},
		{"Blender ile taş kemer", blender, []string{blenderGuide, "scene-modeling"}},
		{"orman ve şelale Three.js", web, []string{threeDGuide, "environment-art"}},
		{"rüzgârlı", web, []string{threeDGuide, "environment-art"}},
		{"CSS shadow UI", web, []string{threeDGuide}},
		{"CSS shadow UI", nil, nil},
		{"3D mesh geometry and cinematic lighting", web, []string{threeDGuide, "scene-modeling", "cinematic-lighting"}},
		{"Three.js sculpt and GLB model", web, []string{threeDGuide, blenderGuide, "scene-modeling"}},
		{"Three.js high poly hard surface", web, []string{threeDGuide, blenderGuide}},
		{"Güneş alçakta, rüzgârlı bir nehir kıyısında 3D taş değirmen ve ışıklı pencereler yap", web, []string{threeDGuide, "scene-modeling", "environment-art", "cinematic-lighting"}},
	}
	for _, tc := range cases {
		t.Run(tc.prompt, func(t *testing.T) {
			t.Parallel()
			got := agent.specialistsForPrompt(tc.prompt, tc.base)
			names := make([]string, 0, len(got))
			for _, guide := range got {
				names = append(names, guide.name)
			}
			if tc.want == nil {
				require.Empty(t, names)
			} else {
				require.Equal(t, tc.want, names)
			}
		})
	}
}

func TestWebBlenderGuideRespectsDisabledSkill(t *testing.T) {
	t.Parallel()
	_, active, _ := skills.DiscoverFromConfig(skills.DiscoveryConfig{DisabledSkills: []string{blenderGuide}})
	c := &coordinator{activeSkills: active}
	a := &sessionAgent{domainGuide: c.domainGuide}
	guides := a.specialistsForPrompt("Three.js sculpt GLB model", []domainGuide{{name: threeDGuide, body: "base"}})
	for _, guide := range guides {
		require.NotEqual(t, blenderGuide, guide.name)
	}
}

func TestSpecialistGuidesRespectAvailabilityAndInjectSystemPrompt(t *testing.T) {
	t.Parallel()
	c := &coordinator{activeSkills: []*skills.Skill{
		{Name: "cinematic-lighting", Instructions: "LIGHT GUIDE"},
		{Name: "environment-art", Instructions: "DISABLED", DisableModelInvocation: true},
	}}
	a := &sessionAgent{domainGuide: c.domainGuide}
	guides := a.specialistsForPrompt("3D forest lighting", []domainGuide{{name: threeDGuide, body: "BASE"}})
	require.Len(t, guides, 2)
	require.Equal(t, "cinematic-lighting", guides[1].name)
	messages := withDomainGuides([]fantasy.Message{fantasy.NewUserMessage("request")}, guides)
	require.Equal(t, fantasy.MessageRoleSystem, messages[0].Role)
	require.Contains(t, messages[0].Content[0].(fantasy.TextPart).Text, "LIGHT GUIDE")
}

func TestBuiltinSpecialistSelectionAndPrompt(t *testing.T) {
	t.Parallel()
	c := &coordinator{activeSkills: skills.DiscoverBuiltin()}
	a := &sessionAgent{isSubAgent: true, domainGuide: c.domainGuide}
	prompt := "Güneş alçakta, rüzgârlı bir nehir kıyısında 3D taş değirmen ve ışıklı pencereler yap"
	guides := a.domainGuidesForTurn(t.Context(), "s", prompt)
	guides = a.specialistsForPrompt(prompt, guides)
	require.Len(t, guides, 4)
	require.Equal(t, threeDGuide, guides[0].name)
	require.Equal(t, "scene-modeling", guides[1].name)
	require.Equal(t, "environment-art", guides[2].name)
	require.Equal(t, "cinematic-lighting", guides[3].name)
	out := withDomainGuides([]fantasy.Message{fantasy.NewUserMessage(prompt)}, guides)
	text := out[0].Content[0].(fantasy.TextPart).Text
	for _, name := range []string{"scene-modeling", "environment-art", "cinematic-lighting"} {
		require.Contains(t, text, `<expertise name="`+name+`"`)
	}
}

func TestConfiguredDisabledSpecialistIsNotInjected(t *testing.T) {
	t.Parallel()
	_, active, _ := skills.DiscoverFromConfig(skills.DiscoveryConfig{DisabledSkills: []string{"environment-art"}})
	c := &coordinator{activeSkills: active}
	a := &sessionAgent{isSubAgent: true, domainGuide: c.domainGuide}
	prompt := "three.js rainy forest and neon light"
	guides := a.specialistsForPrompt(prompt, a.domainGuidesForTurn(t.Context(), "s", prompt))
	for _, guide := range guides {
		require.NotEqual(t, "environment-art", guide.name)
	}
	require.Contains(t, withDomainGuides(nil, guides)[0].Content[0].(fantasy.TextPart).Text, `name="cinematic-lighting"`)
}
