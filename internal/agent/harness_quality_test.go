package agent

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestCraftsmanshipFindingsFlagsQualitySmellsAndRespectsSuppression(t *testing.T) {
	c := fileChange{
		path:    "internal/service/worker.go",
		existed: false,
		exists:  true,
		before:  "",
		after: `package service
import "time"
func run() {
	err := doWork()
	if err != nil {}
	time.Sleep(time.Second)
	panic("boom")
}
func ok() {
	if err := doWork(); err != nil {} // atlas:ignore-craft
}
`,
	}
	got := craftsmanshipFindings(c)
	joined := strings.Join(got, "\n")
	require.Contains(t, joined, "swallows error")
	require.Contains(t, joined, "time.Sleep")
	require.Contains(t, joined, "raw `panic(...)`")
	require.NotContains(t, joined, "worker.go:10:")

	// Oversized newly added function (>140 lines).
	var big strings.Builder
	big.WriteString("package service\nfunc giant() {\n")
	for i := range 150 {
		fmt.Fprintf(&big, "\t_ = %d\n", i)
	}
	big.WriteString("}\n")
	bigFindings := craftsmanshipFindings(fileChange{
		path:   "internal/service/giant.go",
		exists: true,
		after:  big.String(),
	})
	require.NotEmpty(t, bigFindings)
	require.Contains(t, bigFindings[0], "decompose")
}

func TestTargetedVerifyFindingsRequiresPostEditVerification(t *testing.T) {
	changes := []fileChange{
		{path: "internal/auth/login.go", exists: true},
		{path: "web/App.tsx", exists: true},
	}

	missing := targetedVerifyFindings("d:/Atlas", changes, nil)
	require.Len(t, missing, 1)
	require.Contains(t, missing[0], "go test ./internal/auth")
	require.Contains(t, missing[0], "tsc --noEmit")

	verified := targetedVerifyFindings("d:/Atlas", changes, []string{
		"go test ./internal/auth",
		"npm test",
	})
	require.Empty(t, verified)
}

func TestErrorEscalatorTriggersOnRepeatedSignatureAndResetsOnPass(t *testing.T) {
	esc := newErrorEscalator()
	sid := "sess-esc"

	stepFail1 := fantasy.StepResult{
		Response: fantasy.Response{
			Content: fantasy.ResponseContent{
				fantasy.ToolResultContent{
					ToolCallID: "1",
					ToolName:   "bash",
					Result:     fantasy.ToolResultOutputContentText{Text: "internal/foo/bar.go:12: undefined: missingHelper\nexit status 1"},
				},
			},
		},
	}
	stepFail2 := fantasy.StepResult{
		Response: fantasy.Response{
			Content: fantasy.ResponseContent{
				fantasy.ToolResultContent{
					ToolCallID: "2",
					ToolName:   "bash",
					Result:     fantasy.ToolResultOutputContentText{Text: "internal/foo/bar.go:19: undefined: missingHelper\nexit status 1"},
				},
			},
		},
	}
	stepPass := fantasy.StepResult{
		Response: fantasy.Response{
			Content: fantasy.ResponseContent{
				fantasy.ToolResultContent{
					ToolCallID: "3",
					ToolName:   "bash",
					Result:     fantasy.ToolResultOutputContentText{Text: "ok  \tgithub.com/example/foo\t0.12s"},
				},
			},
		},
	}

	require.Empty(t, esc.observeSteps(sid, []fantasy.StepResult{stepFail1}))
	block := esc.observeSteps(sid, []fantasy.StepResult{stepFail1, stepFail2})
	require.Contains(t, block, "<root_cause_escalation repeats=2>")
	require.Contains(t, block, "impact_analysis")

	require.Empty(t, esc.observeSteps(sid, []fantasy.StepResult{stepFail1, stepFail2, stepPass}))
}

func TestThreeJSCraftFindingsCatchesDeprecatedAPIsAndWeakLighting(t *testing.T) {
	c := fileChange{
		path:   "src/scene.ts",
		exists: true,
		after: `import * as THREE from 'https://cdn.jsdelivr.net/npm/three@latest/build/three.module.js';
const renderer = new THREE.WebGLRenderer({ antialias: true });
renderer.outputEncoding = THREE.sRGBEncoding;
renderer.shadowMap.type = THREE.PCFSoftShadowMap;
const clock = new THREE.Clock();
const x = Math.random();
const amb = new THREE.AmbientLight(0xffffff, 1);
const okClock = new THREE.Clock(); // atlas:ignore-3d
`,
	}
	findings := threejsCraftFindings(c)
	joined := strings.Join(findings, "\n")
	require.Contains(t, joined, "THREE.Timer")
	require.Contains(t, joined, "THREE.PCFShadowMap")
	require.Contains(t, joined, "THREE.SRGBColorSpace")
	require.Contains(t, joined, "three@latest")
	require.Contains(t, joined, "Math.random()")
	require.Contains(t, joined, "AmbientLight")
	require.Contains(t, joined, "setPixelRatio")
	require.NotContains(t, joined, "scene.ts:8:")
}

func TestThreeJSCraftFindingsFlagsFlatLegacyMaterialsAndTextureEncoding(t *testing.T) {
	c := fileChange{
		path:   "src/scene.js",
		exists: true,
		after: `import * as THREE from 'three';
renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
const wall = new THREE.MeshPhongMaterial({ color: 0xaaaaaa });
const rock = new THREE.MeshLambertMaterial({ color: 0x888888 });
const tex = new THREE.Texture();
tex.encoding = 3001;
light.castShadow = true;
`,
	}
	joined := strings.Join(threejsCraftFindings(c), "\n")
	require.Contains(t, joined, "MeshPhongMaterial")
	require.Contains(t, joined, "MeshLambertMaterial")
	require.Contains(t, joined, "texture.encoding")
	require.Contains(t, joined, "MeshPhysicalMaterial")
}

func TestThreeJSCraftFindingsFlagsBudgetOverrideFakeVerifyAndLightSpam(t *testing.T) {
	c := fileChange{
		path:   "src/alley.js",
		exists: true,
		after: `import * as THREE from 'three';
renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
scene.environment = env;
installAtlas3D({ budget: { calls: 900, triangles: 1200000 }, checks: {
  sameSeedSameWorld: () => mulberry32(417)() === mulberry32(417)(),
  effectsPlaced: () => fx.verify(scene, ['emissive']),
}});
const l1 = new THREE.PointLight(0xffffff, 1);
const l2 = new THREE.PointLight(0xffffff, 1);
const l3 = new THREE.PointLight(0xffffff, 1);
const l4 = new THREE.PointLight(0xffffff, 1);
const l5 = new THREE.PointLight(0xffffff, 1);
const l6 = new THREE.PointLight(0xffffff, 1);
const l7 = new THREE.PointLight(0xffffff, 1);
const l8 = new THREE.PointLight(0xffffff, 1);
const l9 = new THREE.SpotLight(0xffffff, 1);
`,
	}
	joined := strings.Join(threejsCraftFindings(c), "\n")
	require.Contains(t, joined, "hard cap")
	require.Contains(t, joined, "compares two PRNG")
	require.Contains(t, joined, "pass `{ camera }`")
	require.Contains(t, joined, "point/spot lights")
}

func TestThreeJSCraftFindingsAllowsHighTriangleBudget(t *testing.T) {
	t.Parallel()
	c := fileChange{path: "scene.js", exists: true, after: `import * as THREE from 'three';
installAtlas3D({ budget: { calls: 100, triangles: 1200000 } });`}
	require.NotContains(t, strings.Join(threejsCraftFindings(c), "\n"), "hard cap")
}

func TestThreeJSCraftFindingsFlagsHighMetalnessWithoutEnvironment(t *testing.T) {
	c := fileChange{
		path:   "src/coin.js",
		exists: true,
		after: `import * as THREE from 'three';
renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
const sun = new THREE.DirectionalLight(0xffffff, 3);
const gold = new THREE.MeshStandardMaterial({ color: 0xffcc33, metalness: 0.95, roughness: 0.2 });
`,
	}
	joined := strings.Join(threejsCraftFindings(c), "\n")
	require.Contains(t, joined, "environment map")
	ok := fileChange{
		path:   "src/coin.js",
		exists: true,
		after: `import * as THREE from 'three';
renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
scene.environment = skyPMREM.update({});
const gold = new THREE.MeshStandardMaterial({ color: 0xffcc33, metalness: 0.95, roughness: 0.2 });
`,
	}
	require.NotContains(t, strings.Join(threejsCraftFindings(ok), "\n"), "environment map")
}

func encodeTestPNG(t *testing.T, fn func(x, y int) color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			img.SetNRGBA(x, y, fn(x, y))
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestScenePixelQAAndMultiViewDistinctness(t *testing.T) {
	blackB64 := encodeTestPNG(t, func(x, y int) color.NRGBA {
		return color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	})
	blackMetrics, ok := analyzeSceneImage("image/png", blackB64)
	require.True(t, ok)
	require.Contains(t, blackMetrics.defectReason(), "crushed black")

	viewAB64 := encodeTestPNG(t, func(x, y int) color.NRGBA {
		if x < 16 {
			return color.NRGBA{R: 220, G: 180, B: 90, A: 255}
		}
		return color.NRGBA{R: 30, G: 50, B: 90, A: 255}
	})
	viewBB64 := encodeTestPNG(t, func(x, y int) color.NRGBA {
		if y < 16 {
			return color.NRGBA{R: 40, G: 180, B: 220, A: 255}
		}
		return color.NRGBA{R: 20, G: 25, B: 35, A: 255}
	})

	// Duplicate screenshots fail multi-view distinctness.
	dupEv := sceneEvidence{
		active:   true,
		kind:     sceneKindWeb,
		lastEdit: 1,
		shots:    []int{2, 3},
		report:   &sceneReport{seq: 4, ok: true},
	}
	mA, okA := analyzeSceneImage("image/png", viewAB64)
	require.True(t, okA)
	mB, okB := analyzeSceneImage("image/png", viewBB64)
	require.True(t, okB)
	dupEv.shotMetrics = []sceneShotMetric{{seq: 2, metrics: mA}, {seq: 3, metrics: mA}}
	dupGaps := dupEv.gaps()
	require.Len(t, dupGaps, 1)
	require.Contains(t, dupGaps[0], "pixel-identical")

	// Distinct views pass cleanly.
	dupEv.shotMetrics = []sceneShotMetric{{seq: 2, metrics: mA}, {seq: 3, metrics: mB}}
	require.Empty(t, dupEv.gaps())
}

func TestThreeJSCraftGateV2FlagsRoomEnvPlasticPBRAndMissingAO(t *testing.T) {
	c := fileChange{
		path:   "src/world.js",
		exists: true,
		after: `import * as THREE from 'three';
import { RoomEnvironment } from 'three/addons/environments/RoomEnvironment.js';
import { EffectComposer } from 'three/addons/postprocessing/EffectComposer.js';
const sky = new THREE.Mesh(); // outdoor ocean terrain
const pmrem = new THREE.PMREMGenerator(renderer);
scene.environment = pmrem.fromScene(new RoomEnvironment()).texture;
const m1 = new THREE.MeshStandardMaterial({ color: 0xaaaaaa });
const m2 = new THREE.MeshStandardMaterial({ color: 0xbbbbbb });
const m3 = new THREE.MeshStandardMaterial({ color: 0xcccccc });
const composer = new EffectComposer(renderer);
renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
`,
	}
	joined := strings.Join(threejsCraftFindings(c), "\n")
	require.Contains(t, joined, "RoomEnvironment")
	require.Contains(t, joined, "normalMap")
	require.Contains(t, joined, "GTAOPass")
}

func TestSceneEvidenceTracksPolishPassesAndArtDirectorRubric(t *testing.T) {
	ev := sceneEvidence{
		active:   true,
		kind:     sceneKindWeb,
		lastEdit: 1,
		shots:    []int{2},
		report:   &sceneReport{seq: 3, ok: true},
	}
	require.Contains(t, ev.summary(), "0 post-capture polish pass(es)")
	ev.polishEdits = 2
	require.Contains(t, ev.summary(), "2 post-capture polish pass(es)")
	require.Contains(t, sceneReviewRubric, "AAA Art Director")
	require.Contains(t, sceneReviewRubric, "RoomEnvironment")
}

func TestComparePolishDeltaAndSceneSummary(t *testing.T) {
	blackB64 := encodeTestPNG(t, func(x, y int) color.NRGBA {
		return color.NRGBA{R: 4, G: 4, B: 4, A: 255}
	})
	richB64 := encodeTestPNG(t, func(x, y int) color.NRGBA {
		if (x+y)%2 == 0 {
			return color.NRGBA{R: 185, G: 165, B: 140, A: 255}
		}
		return color.NRGBA{R: 55, G: 65, B: 85, A: 255}
	})

	before, okB := analyzeSceneImage("image/png", blackB64)
	require.True(t, okB)
	after, okA := analyzeSceneImage("image/png", richB64)
	require.True(t, okA)

	improved, summary := comparePolishDelta(before, after)
	require.True(t, improved)
	require.Contains(t, summary, "visual polish improved")

	regressed, regSummary := comparePolishDelta(after, before)
	require.False(t, regressed)
	require.Contains(t, regSummary, "visual polish regressed")

	ev := sceneEvidence{
		active:           true,
		kind:             sceneKindWeb,
		lastEdit:         2,
		shots:            []int{1, 3},
		polishEdits:      1,
		prePolishMetrics: &before,
		shotMetrics:      []sceneShotMetric{{seq: 1, metrics: before}, {seq: 3, metrics: after}},
		report:           &sceneReport{seq: 3, ok: true},
	}
	require.Contains(t, ev.summary(), "visual polish improved")
}
