package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/stretchr/testify/require"
)

func TestThreeJSTopicRouting(t *testing.T) {
	t.Parallel()
	c := &coordinator{activeSkills: skills.DiscoverBuiltin()}
	a := &sessionAgent{domainGuide: c.domainGuide}
	web := []domainGuide{{name: threeDGuide, body: "BASE"}}
	cases := []struct {
		prompt string
		want   []string
	}{
		{"Three.js sahnesinde gölgelendirici ve doku oluştur", []string{"threejs-shaders", "threejs-textures"}},
		{"Three.js sahnesinde animasyonu ve dokuyu düzelt", []string{"threejs-animation", "threejs-textures"}},
		{"Three.js scene physics collision", []string{"threejs-physics"}},
		{"Three.js sahnesinde araba fizigi ve suspansiyon", []string{"threejs-physics"}},
		{"Three.js sahnesinde glb model indir", []string{"threejs-loaders"}},
		{"Three.js scene dracoloader", []string{"threejs-loaders"}},
		{"Three.js scene raycast vehicle", []string{"threejs-physics", "threejs-interaction"}},
		{"Three.js scene React Three Fiber post processing bloom", []string{"threejs-react-three-fiber", "threejs-postprocessing"}},
		{"Three.js scene shader animation physics texture", []string{"threejs-animation", "threejs-physics"}},
		{"Three.js sahnesinde threejs-textures kullan ve shader düzelt", []string{"threejs-textures", "threejs-shaders"}},
		{"CSS shadow UI", nil},
		{"CSS 3D UI shadow animation", nil},
		{"CSS UI için threejs-shaders kullan", []string{"threejs-shaders"}},
		{"Three.js sahnesi yap", nil},
		{"Three.js scene do not use threejs-shaders", nil},
	}
	for _, tc := range cases {
		t.Run(tc.prompt, func(t *testing.T) { t.Parallel(); require.Equal(t, tc.want, a.threeJSTopicHints(tc.prompt, web)) })
	}
	require.Empty(t, a.threeJSTopicHints("GLSL shader", []domainGuide{{name: blenderGuide, body: "BASE"}}))
	require.Empty(t, a.threeJSTopicHints("GLSL shader", nil))
}

func TestThreeJSTopicRoutingAllTopicsEnglishAndTurkish(t *testing.T) {
	t.Parallel()
	c := &coordinator{activeSkills: skills.DiscoverBuiltin()}
	a := &sessionAgent{domainGuide: c.domainGuide, isSubAgent: true}
	cases := []struct{ name, english, turkish string }{
		{"threejs-animation", "animation", "animasyonu"},
		{"threejs-asset-pipeline", "asset pipeline", "varlık hattı"},
		{"threejs-audio", "spatial audio", "ses"},
		{"threejs-exporters", "exporter", "dışa aktarım"},
		{"threejs-fundamentals", "scene graph", "sahne grafiği"},
		{"threejs-geometry", "geometry", "geometrisini"},
		{"threejs-interaction", "raycaster", "etkileşim"},
		{"threejs-labels", "labels", "etiketler"},
		{"threejs-lighting", "lighting", "ışıklandırma"},
		{"threejs-loaders", "gltfloader", "model yükle"},
		{"threejs-materials", "roughness", "malzemeyi"},
		{"threejs-performance", "performance", "performans"},
		{"threejs-physics", "collision", "çarpışma"},
		{"threejs-postprocessing", "postprocessing", "son işleme"},
		{"threejs-react-three-fiber", "react three fiber", "react three fiber"},
		{"threejs-shaders", "shader", "gölgelendirici"},
		{"threejs-textures", "texture", "dokuyu"},
		{"threejs-webxr", "webxr", "sanal gerçeklik"},
	}
	for _, tc := range cases {
		for _, topic := range []string{tc.english, tc.turkish} {
			t.Run(tc.name+"/"+topic, func(t *testing.T) {
				t.Parallel()
				prompt := "Three.js sahnesinde " + topic
				guides := a.domainGuidesForTurn(t.Context(), "test", prompt)
				require.Equal(t, sceneKindWeb, guideSceneKind(guides))
				hints := a.threeJSTopicHints(prompt, guides)
				require.Contains(t, hints, tc.name)
				require.LessOrEqual(t, len(hints), 2)
				messages := withThreeJSTopicHints(withDomainGuides([]fantasy.Message{fantasy.NewUserMessage(prompt)}, guides), hints)
				require.Len(t, messages, 3)
				text := messages[1].Content[0].(fantasy.TextPart).Text
				require.Contains(t, text, tc.name)
				require.NotContains(t, text, "# Three.js")
			})
		}
	}
}

func TestSuggestedThreeJSSkillLoadsThroughRealExpertiseWorkflow(t *testing.T) {
	t.Parallel()
	active := skills.DiscoverBuiltin()
	store := engineering.NewStore(t.TempDir())
	tracker := skills.NewTracker(active)
	c := &coordinator{engineering: store, activeSkills: active, skillTracker: tracker}
	a := &sessionAgent{domainGuide: c.domainGuide}
	hints := a.threeJSTopicHints("Three.js shader GLSL", []domainGuide{{name: threeDGuide, body: "BASE"}})
	require.Equal(t, []string{"threejs-shaders"}, hints)
	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "topic-session")
	view := tools.NewViewTool(nil, permission.NewPermissionService(t.TempDir(), true, nil), nil, tracker, t.TempDir(), tools.ViewLimits{})
	invoke := func(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		require.Equal(t, tools.ViewToolName, call.Name)
		return view.Run(ctx, call)
	}
	result, err := c.expertiseWorkflow(ctx, WorkflowParams{ExpertiseAction: "load", ExpertiseName: hints[0]}, fantasy.ToolCall{ID: "load-topic"}, invoke)
	require.NoError(t, err)
	require.False(t, result.IsError, result.Content)
	require.Contains(t, result.Content, "Three.js Shaders")
	state, err := store.Read(ctx, "topic-session")
	require.NoError(t, err)
	require.Len(t, state.Expertise, 1)
	require.True(t, state.Expertise[0].Active)
	require.Equal(t, "threejs-shaders", state.Expertise[0].Name)
	result, err = c.expertiseWorkflow(ctx, WorkflowParams{ExpertiseAction: "unload", ExpertiseName: hints[0]}, fantasy.ToolCall{ID: "unload-topic"}, invoke)
	require.NoError(t, err)
	require.False(t, result.IsError, result.Content)
	state, err = store.Read(ctx, "topic-session")
	require.NoError(t, err)
	require.False(t, state.Expertise[0].Active)
}

func TestThreeJSTopicRoutingRespectsAvailabilityAndDoesNotEmbedBodies(t *testing.T) {
	t.Parallel()
	_, active, _ := skills.DiscoverFromConfig(skills.DiscoveryConfig{DisabledSkills: []string{"threejs-shaders"}})
	c := &coordinator{activeSkills: active}
	a := &sessionAgent{domainGuide: c.domainGuide}
	web := []domainGuide{{name: threeDGuide, body: "BASE"}}
	hints := a.threeJSTopicHints("Three.js scene shader texture", web)
	require.Equal(t, []string{"threejs-textures"}, hints)
	input := []fantasy.Message{fantasy.NewSystemMessage("BASE"), fantasy.NewUserMessage("scene shader texture")}
	result := withThreeJSTopicHints(input, hints)
	require.Len(t, result, 3)
	text := result[1].Content[0].(fantasy.TextPart).Text
	require.Contains(t, text, "workflow")
	require.Contains(t, text, "threejs-textures")
	require.Contains(t, text, "r187 versus r188")
	require.NotContains(t, text, "threejs-shaders")
	require.Less(t, len(text), 1000)
	require.False(t, strings.Contains(text, "# Three.js Textures"))
	require.Equal(t, input, withThreeJSTopicHints(input, nil))
}

func TestThreeJSTopicRoutingRespectsModelInvocationFlag(t *testing.T) {
	t.Parallel()
	c := &coordinator{activeSkills: []*skills.Skill{{Name: "threejs-physics", Instructions: "secret", DisableModelInvocation: true}}}
	a := &sessionAgent{domainGuide: c.domainGuide}
	require.Empty(t, a.threeJSTopicHints("physics", []domainGuide{{name: threeDGuide, body: "BASE"}}))
}

func TestDisabledThreeJSSkillsAreNeitherSuggestedNorLoadable(t *testing.T) {
	t.Parallel()
	all := skills.DiscoverBuiltin()
	for _, rule := range threeJSTopicRules {
		t.Run(rule.name, func(t *testing.T) {
			t.Parallel()
			active := skills.Filter(all, []string{rule.name})
			c := &coordinator{engineering: engineering.NewStore(t.TempDir()), activeSkills: active}
			a := &sessionAgent{domainGuide: c.domainGuide}
			guides := []domainGuide{{name: threeDGuide, body: "BASE"}}
			require.NotContains(t, a.threeJSTopicHints("Three.js scene "+rule.name, guides), rule.name)
			ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "disabled-topic")
			result, err := c.expertiseWorkflow(ctx, WorkflowParams{ExpertiseAction: "load", ExpertiseName: rule.name}, fantasy.ToolCall{ID: "load"}, nil)
			require.NoError(t, err)
			require.True(t, result.IsError)
			require.Contains(t, result.Content, "unavailable")
		})
	}
}

func TestEveryThreeJSTopicLoadsThroughRealViewAndWorkflow(t *testing.T) {
	t.Parallel()
	active := skills.DiscoverBuiltin()
	for _, rule := range threeJSTopicRules {
		t.Run(rule.name, func(t *testing.T) {
			t.Parallel()
			tracker := skills.NewTracker(active)
			store := engineering.NewStore(t.TempDir())
			c := &coordinator{engineering: store, activeSkills: active, skillTracker: tracker}
			a := &sessionAgent{domainGuide: c.domainGuide, isSubAgent: true}
			prompt := "Three.js scene: use " + rule.name
			guides := a.domainGuidesForTurn(t.Context(), "live-topic", prompt)
			hints := a.threeJSTopicHints(prompt, guides)
			require.Contains(t, hints, rule.name)
			ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "live-topic")
			view := tools.NewViewTool(nil, permission.NewPermissionService(t.TempDir(), true, nil), nil, tracker, t.TempDir(), tools.ViewLimits{})
			invoke := func(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
				return view.Run(ctx, call)
			}
			result, err := c.expertiseWorkflow(ctx, WorkflowParams{ExpertiseAction: "load", ExpertiseName: rule.name}, fantasy.ToolCall{ID: "load"}, invoke)
			require.NoError(t, err)
			require.False(t, result.IsError, result.Content)
			state, err := store.Read(ctx, "live-topic")
			require.NoError(t, err)
			require.Len(t, state.Expertise, 1)
			require.Equal(t, rule.name, state.Expertise[0].Name)
			require.True(t, state.Expertise[0].Active)
		})
	}
}
