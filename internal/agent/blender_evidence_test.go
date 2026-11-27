package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/stretchr/testify/require"
)

func bashCall(command, output string) [2]any {
	input := `{"command":` + jsonString(command) + `}`
	return [2]any{fantasy.ToolCallContent{ToolName: "bash", Input: input}, fantasy.ToolResultOutputContentText{Text: output}}
}

func viewImageCall() [2]any {
	return viewImageAt("renders/side.png")
}

func viewImageAt(path string) [2]any {
	return [2]any{fantasy.ToolCallContent{ToolName: "view", Input: `{"file_path":` + jsonString(path) + `}`}, fantasy.ToolResultOutputContentMedia{MediaType: "image/png", Data: "AAAA"}}
}

func TestParseMeshReport(t *testing.T) {
	t.Parallel()
	out := "Read blend: car.blend\nATLAS_MESH_QA {\"atlas_mesh_qa\": 1, \"ok\": false, \"failed\": [\"silhouette_side\"], " +
		"\"details\": {\"silhouette_side\": \"overlap 0.81\"}, \"info\": {\"silhouettes\": {\"side\": {\"iou\": 0.81}}}}\nBlender quit\n"
	r, ok := parseMeshReport(out)
	require.True(t, ok)
	require.False(t, r.ok)
	require.Equal(t, []string{"silhouette_side"}, r.failed)
	require.Equal(t, "overlap 0.81", r.details["silhouette_side"])

	_, ok = parseMeshReport(`ATLAS_REF_PROFILE {"units": "metres"}`)
	require.False(t, ok, "a reference trace is not a model check")
	_, ok = parseMeshReport("no report here")
	require.False(t, ok)
}

func TestBlenderEvidenceGapsFollowTheLastChange(t *testing.T) {
	t.Parallel()
	l := &evaluatorLedger{noImages: true}
	l.scene.active = true
	l.scene.kind = sceneKindBlender

	l.record([]fantasy.StepResult{sceneStep(writeCall("index.html"))})
	require.Empty(t, l.scene.gaps(), "a web file is not a change to a Blender model")

	l.record([]fantasy.StepResult{sceneStep(writeCall("build_body.py"))})
	gaps := l.scene.gaps()
	require.Len(t, gaps, 2)
	require.Contains(t, gaps[0], "no ATLAS_MESH_QA report")
	require.Contains(t, gaps[1], "0 image(s)")

	failing := "ATLAS_MESH_QA {\"atlas_mesh_qa\": 1, \"ok\": false, \"failed\": [\"no_floating_parts\"], \"details\": {\"no_floating_parts\": \"Mirror_L\"}}"
	l.record([]fantasy.StepResult{sceneStep(bashCall("blender -b car.blend --python .atlas/blender/atlas_blender_qa.py -- --refs refs", failing))})
	gaps = l.scene.gaps()
	require.Contains(t, gaps[0], "no_floating_parts (Mirror_L)")

	passing := "ATLAS_MESH_QA {\"atlas_mesh_qa\": 1, \"ok\": true, \"failed\": [], \"details\": {}}"
	l.record([]fantasy.StepResult{sceneStep(
		bashCall("blender -b --python build.py && blender -b car.blend --python .atlas/blender/atlas_blender_qa.py -- --refs refs", passing),
		viewImageCall(), viewImageCall(),
	)})
	gaps = l.scene.gaps()
	require.Len(t, gaps, 1)
	require.Contains(t, gaps[0], "2 image(s)")

	l.record([]fantasy.StepResult{sceneStep(viewImageCall())})
	require.Empty(t, l.scene.gaps())

	// Running a build script is a change; the evidence is stale again.
	l.record([]fantasy.StepResult{sceneStep(bashCall(`"D:\Blender\blender.exe" --background --python build.py`, "saved"))})
	require.Len(t, l.scene.gaps(), 2)

	// Atlas's installed tools are not the model.
	require.False(t, isBlenderSource(".atlas/blender/atlas_bpy_kit.py"))
	require.True(t, isBlenderSource("tc_body.py"))
}

func TestBlenderEvidenceNeedsTheZebraImages(t *testing.T) {
	t.Parallel()
	l := &evaluatorLedger{noImages: true}
	l.scene.active = true
	l.scene.kind = sceneKindBlender
	l.record([]fantasy.StepResult{sceneStep(writeCall("build_body.py"))})

	passing := "ATLAS_MESH_QA {\"atlas_mesh_qa\": 1, \"ok\": true, \"failed\": [], \"details\": {}, " +
		"\"info\": {\"surface_images\": [\"qa/zebra_front34.png\", \"qa/dents_front34.png\"]}}"
	l.record([]fantasy.StepResult{sceneStep(
		bashCall("blender -b car.blend --python .atlas/blender/atlas_blender_qa.py -- --refs refs", passing),
		viewImageCall(), viewImageAt("renders/front34.png"), viewImageAt("qa/dents_front34.png"),
	)})
	gaps := l.scene.gaps()
	require.Len(t, gaps, 1)
	require.Contains(t, gaps[0], "no zebra image viewed")

	l.record([]fantasy.StepResult{sceneStep(viewImageAt(`D:\car\qa\zebra_front34.png`))})
	require.Empty(t, l.scene.gaps())

	// A rebuild makes the zebra images stale with the rest.
	l.record([]fantasy.StepResult{sceneStep(bashCall("blender -b --python build.py", "saved"))})
	require.Len(t, l.scene.gaps(), 2)
}

func TestBlenderPromptLoadsBlenderGuideAndInstallsTools(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := engineering.NewStore(t.TempDir())
	var loaded []string
	a := &sessionAgent{
		engineering: store,
		workingDir:  dir,
		domainGuide: func(name string) (string, bool) { return "GUIDE " + name, true },
		skillLoaded: func(name string) { loaded = append(loaded, name) },
	}
	ctx := t.Context()

	guides := a.domainGuidesForTurn(ctx, "s", "Blender ile detaylı bir 3D araba modeli üret")
	require.Len(t, guides, 1)
	require.Equal(t, blenderGuide, guides[0].name)
	require.Equal(t, sceneKindBlender, guideSceneKind(guides))
	require.Equal(t, []string{blenderGuide}, loaded)
	for _, f := range []string{"atlas_blender_qa.py", "atlas_bpy_kit.py"} {
		data, err := os.ReadFile(filepath.Join(dir, ".atlas", "blender", f))
		require.NoError(t, err)
		require.NotEmpty(t, data)
	}

	// A follow-up keeps the Blender guide and does not add the web one.
	guides = a.domainGuidesForTurn(ctx, "s", "now make a three.js viewer for it")
	require.Len(t, guides, 1)
	require.Equal(t, blenderGuide, guides[0].name)

	web := a.domainGuidesForTurn(ctx, "w", "three.js ile şehir yap")
	require.Equal(t, sceneKindWeb, guideSceneKind(web))
	require.Equal(t, "", guideSceneKind(nil))

	msgs := withDomainGuides([]fantasy.Message{fantasy.NewUserMessage("hi")}, []domainGuide{{name: blenderGuide, body: "B"}})
	text := msgs[0].Content[0].(fantasy.TextPart).Text
	require.Contains(t, text, "because this is Blender modelling")
	require.Contains(t, text, ".atlas/blender/")
}

func blenderToolCall(input string, result fantasy.ToolResultOutputContent) [2]any {
	return [2]any{fantasy.ToolCallContent{ToolName: "blender", Input: input}, result}
}

// The live session tool counts as model evidence: exec changes the model,
// qa carries the report, look returns the images (zebra in its mode).
func TestBlenderToolEvidence(t *testing.T) {
	t.Parallel()
	l := &evaluatorLedger{noImages: true}
	l.scene.active = true
	l.scene.kind = sceneKindBlender

	l.record([]fantasy.StepResult{sceneStep(blenderToolCall(`{"action":"look","views":["side"]}`,
		fantasy.ToolResultOutputContentMedia{MediaType: "image/png", Data: "AAAA", Text: "solid views"}))})
	require.Empty(t, l.scene.gaps(), "a look before any change asks for nothing")

	l.record([]fantasy.StepResult{sceneStep(blenderToolCall(`{"action":"exec","code":"kit.shape(body, 'hood')"}`,
		fantasy.ToolResultOutputContentText{Text: "exec 1 ran"}))})
	gaps := l.scene.gaps()
	require.Contains(t, gaps[0], "no ATLAS_MESH_QA report")
	require.Contains(t, gaps[0], "action qa")

	report := "QA failed.\nATLAS_MESH_QA {\"atlas_mesh_qa\": 1, \"ok\": true, \"failed\": [], \"details\": {}, \"info\": {\"zebra\": true}}"
	l.record([]fantasy.StepResult{sceneStep(blenderToolCall(`{"action":"qa","args":"--refs refs"}`,
		fantasy.ToolResultOutputContentMedia{MediaType: "image/png", Data: "AAAA", Text: report}))})
	for range blenderEvidenceMinShots - 1 {
		l.record([]fantasy.StepResult{sceneStep(blenderToolCall(`{"action":"look","mode":"zebra"}`,
			fantasy.ToolResultOutputContentMedia{MediaType: "image/png", Data: "AAAA", Text: "zebra views"}))})
	}
	require.Empty(t, l.scene.gaps())

	// A failed exec that left the scene changed is a change too.
	l.record([]fantasy.StepResult{sceneStep(blenderToolCall(`{"action":"exec","code":"x"}`,
		fantasy.ToolResultOutputContentError{Error: errors.New("NameError\nThe scene changed before the error: added: Box")}))})
	require.NotEmpty(t, l.scene.gaps())
}

func TestSpecialisedGuidesLoadBeforeGeneralOnes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := &sessionAgent{
		engineering: engineering.NewStore(t.TempDir()),
		workingDir:  dir,
		domainGuide: func(name string) (string, bool) { return "GUIDE " + name, true },
	}
	ctx := t.Context()
	cases := map[string]string{
		"p": "3D yazıcı için bir kablo klipsi tasarla, STL ver",
		"c": "build123d ile bir montaj braketi modelle",
		"g": "Blender ile Unity için low poly bir varil, LOD'larıyla",
	}
	want := map[string]string{"p": printGuide, "c": cadGuide, "g": gameAssetGuide}
	for session, prompt := range cases {
		guides := a.domainGuidesForTurn(ctx, session, prompt)
		require.Len(t, guides, 1, prompt)
		require.Equal(t, want[session], guides[0].name, prompt)
	}
	require.Equal(t, sceneKindBlender, guideSceneKind([]domainGuide{{name: printGuide}}))
	require.Equal(t, "", guideSceneKind([]domainGuide{{name: cadGuide}}))
	for _, f := range []string{".atlas/blender/atlas_print_qa.py", ".atlas/blender/atlas_game_qa.py", ".atlas/blender/atlas_blender_live.py", ".atlas/cad/atlas_cad_check.py"} {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f)))
		require.NoError(t, err, f)
	}
	require.True(t, a.sessionUsesBlender(ctx, "p"))
	require.False(t, a.sessionUsesBlender(ctx, "c"))
}
