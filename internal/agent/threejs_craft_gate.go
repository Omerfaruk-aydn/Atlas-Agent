package agent

import (
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

var (
	reThreeSignature       = regexp.MustCompile(`(?i)\b(?:from\s+['"]three|THREE\.|three\.module\.js|@react-three/fiber)\b`)
	reThreeClock           = regexp.MustCompile(`\bnew\s+THREE\.Clock\s*\(`)
	reThreePCFSoft         = regexp.MustCompile(`\bTHREE\.PCFSoftShadowMap\b`)
	reThreeOldEncoding     = regexp.MustCompile(`\b(?:THREE\.sRGBEncoding|outputEncoding\s*=|\w+\.encoding\s*=)`)
	reThreeEnvMapIntensity = regexp.MustCompile(`\.envMapIntensity\s*=`)
	reThreeOldMat          = regexp.MustCompile(`\bnew\s+THREE\.Mesh(?:Lambert|Phong|Toon)Material\s*\(`)
	reThreeLatestCDN       = regexp.MustCompile(`https?://[^"'\s]*three@latest\b`)
	reThreeMathRandom      = regexp.MustCompile(`\bMath\.random\s*\(`)
	reThreeAmbientLight    = regexp.MustCompile(`\bnew\s+THREE\.AmbientLight\s*\(`)
	reThreeProperLight     = regexp.MustCompile(`\b(?:DirectionalLight|HemisphereLight|PointLight|SpotLight|RectAreaLight|PMREMGenerator|RoomEnvironment|scene\.environment)\b`)
	reThreeWebGLRenderer   = regexp.MustCompile(`\bnew\s+THREE\.WebGLRenderer\b`)
	reThreeRoomEnv         = regexp.MustCompile(`\bRoomEnvironment\b`)
	reThreeOutdoorCue      = regexp.MustCompile(`(?i)\b(?:ocean|sea|sky|skydome|terrain|island|sunset|sunrise|horizon|sunlight|outdoor)\b`)
	reThreePBRMat          = regexp.MustCompile(`\bnew\s+THREE\.Mesh(?:Standard|Physical)Material\b`)
	reThreePBRDetailMap    = regexp.MustCompile(`\b(?:normalMap|roughnessMap|bumpMap|aoMap|createPBRTextureSet)\b`)
	reThreeComposer        = regexp.MustCompile(`\bnew\s+EffectComposer\b`)
	reThreeAOPass          = regexp.MustCompile(`\b(?:GTAOPass|SSAOPass|N8AOPass|N8AOPostPass)\b`)
	reThreeHighMetal       = regexp.MustCompile(`\bmetalness\s*:\s*(?:0?\.(?:[7-9]\d*)|1(?:\.0*)?)\b`)
	reThreeEnvironment     = regexp.MustCompile(`scene\.environment|envMap|PMREMGenerator|RoomEnvironment|createSkyPMREM|HDRIEnvironment`)
	reThreeBudgetBlock     = regexp.MustCompile(`\bbudget\s*:\s*\{([^}]*)\}`)
	reThreeBudgetCalls     = regexp.MustCompile(`\bcalls\s*:\s*(\d+)`)
	reThreeFakeVerify      = regexp.MustCompile(`\b(?:fx|el)\.verify\s*\(`)
	reThreePointSpotLight  = regexp.MustCompile(`\bnew\s+THREE\.(?:PointLight|SpotLight)\s*\(`)
	reThreeMockCheck       = regexp.MustCompile(`\b(sameSeedSameWorld|seedMatches|sameSeed)\s*:\s*\(\)\s*=>\s*mulberry32`)
)

// The call cap mirrors the independent draw-call check in references/qa.md.
const (
	threejsQABudgetCallsCap = 320
	threejsQAPointLightCap  = 8
)

// threejsCraftFindings enforces three.js r187 engineering craft rules on newly
// added lines of web 3D files (preventing deprecated APIs, unseeded Math.random,
// lone AmbientLight flat lighting, and missing pixel-ratio setup).
func threejsCraftFindings(c fileChange) []string {
	if !c.exists || !isSceneFile(c.path) || isTestFile(c.path, c.before) || isUnmodifiedCinematicDependency(c.path, c.after) {
		return nil
	}
	if !reThreeSignature.MatchString(c.after) {
		return nil
	}

	added := addedLines(c.before, c.after)
	if len(added) == 0 {
		return nil
	}

	var out []string
	hasProperLight := reThreeProperLight.MatchString(c.after)
	hasSetPixelRatio := strings.Contains(c.after, "setPixelRatio")
	isOutdoorScene := reThreeOutdoorCue.MatchString(c.after)
	hasPBRDetailMap := reThreePBRDetailMap.MatchString(c.after)
	hasAOPass := reThreeAOPass.MatchString(c.after)
	pbrMatCount := len(reThreePBRMat.FindAllStringIndex(c.after, -1))
	hasEnvironment := reThreeEnvironment.MatchString(c.after)
	ambientWarned := false
	randomWarned := false
	roomEnvWarned := false
	pbrWarned := false
	composerWarned := false
	metalWarned := false
	budgetWarned := false
	verifyWarned := false
	mockCheckWarned := false
	lightCount := len(reThreePointSpotLight.FindAllStringIndex(c.after, -1))
	lightsWarned := lightCount <= threejsQAPointLightCap

	for _, line := range added {
		text := line.text
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.Contains(strings.ToLower(text), "atlas:ignore-3d") {
			continue
		}

		if reThreeClock.MatchString(text) {
			out = append(out, fmt.Sprintf("%s:%d: `new THREE.Clock()` is deprecated in three r187; use `new THREE.Timer()` and `timer.update()`", c.path, line.n))
		}
		if reThreePCFSoft.MatchString(text) {
			out = append(out, fmt.Sprintf("%s:%d: `THREE.PCFSoftShadowMap` is deprecated in three r187; use `THREE.PCFShadowMap` with `light.shadow.radius`", c.path, line.n))
		}
		if reThreeOldEncoding.MatchString(text) {
			out = append(out, fmt.Sprintf("%s:%d: `sRGBEncoding` / `outputEncoding` / `texture.encoding` were removed in modern three.js; use `THREE.SRGBColorSpace` / `renderer.outputColorSpace` / `texture.colorSpace`", c.path, line.n))
		}
		if reThreeOldMat.MatchString(text) {
			out = append(out, fmt.Sprintf("%s:%d: flat `MeshLambertMaterial` / `MeshPhongMaterial` looks like toy-set plastic; use `MeshStandardMaterial` or `MeshPhysicalMaterial` with a procedural normal/roughness map (see `references/effects.md`)", c.path, line.n))
		}
		if !metalWarned && !hasEnvironment && reThreeHighMetal.MatchString(text) {
			metalWarned = true
			out = append(out, fmt.Sprintf("%s:%d: high `metalness` without an environment map renders black; set `scene.environment` via `createSkyPMREM`/`loadHDRIEnvironment`/HDRI before metallic materials", c.path, line.n))
		}
		if reThreeEnvMapIntensity.MatchString(text) {
			out = append(out, fmt.Sprintf("%s:%d: prefer `scene.environmentIntensity` over per-material `.envMapIntensity` in three r187", c.path, line.n))
		}
		if reThreeLatestCDN.MatchString(text) {
			out = append(out, fmt.Sprintf("%s:%d: unpinned `three@latest` CDN import; pin an exact version (e.g. `three@0.187.0`)", c.path, line.n))
		}
		if !randomWarned && reThreeMathRandom.MatchString(text) {
			randomWarned = true
			out = append(out, fmt.Sprintf("%s:%d: `Math.random()` inside a 3D scene breaks deterministic seeds; use a seeded PRNG (e.g. mulberry32) so `?seed=` captures are reproducible", c.path, line.n))
		}
		if !ambientWarned && !hasProperLight && reThreeAmbientLight.MatchString(text) {
			ambientWarned = true
			out = append(out, fmt.Sprintf("%s:%d: lone `AmbientLight` flattens 3D forms; pair a key `DirectionalLight` with `HemisphereLight` or `PMREMGenerator` environment lighting", c.path, line.n))
		}
		if reThreeWebGLRenderer.MatchString(text) && !hasSetPixelRatio {
			out = append(out, fmt.Sprintf("%s:%d: `WebGLRenderer` created without `renderer.setPixelRatio(Math.min(devicePixelRatio, 2))`", c.path, line.n))
		}
		if !roomEnvWarned && isOutdoorScene && reThreeRoomEnv.MatchString(text) {
			roomEnvWarned = true
			out = append(out, fmt.Sprintf("%s:%d: `RoomEnvironment` used in an outdoor scene produces flat grey studio reflections; use `PMREMGenerator.fromScene()` with your own gradient sky (see `references/effects.md`)", c.path, line.n))
		}
		if !pbrWarned && pbrMatCount >= 3 && !hasPBRDetailMap && reThreePBRMat.MatchString(text) {
			pbrWarned = true
			out = append(out, fmt.Sprintf("%s:%d: %d PBR materials defined without any `normalMap`/`roughnessMap`/`aoMap`; write a procedural surface helper (see `references/effects.md`) to avoid plastic programmer-art surfaces", c.path, line.n, pbrMatCount))
		}
		if !composerWarned && !hasAOPass && reThreeComposer.MatchString(text) {
			composerWarned = true
			out = append(out, fmt.Sprintf("%s:%d: `EffectComposer` has no ambient occlusion pass (`GTAOPass` / `SSAOPass`); add AO so objects and architectural joints feel grounded", c.path, line.n))
		}
		if !budgetWarned {
			if m := reThreeBudgetBlock.FindStringSubmatch(text); m != nil {
				calls := threejsBudgetCalls(m[1])
				if calls > threejsQABudgetCallsCap {
					budgetWarned = true
					out = append(out, fmt.Sprintf("%s:%d: QA `budget` asks for %d calls, above the harness hard cap (%d calls); merge static meshes and instance repeats instead of raising the budget", c.path, line.n, calls, threejsQABudgetCallsCap))
				}
			}
		}
		if !verifyWarned && reThreeFakeVerify.MatchString(text) && !strings.Contains(text, "camera") && !strings.Contains(text, "allowOffscreen") {
			verifyWarned = true
			out = append(out, fmt.Sprintf("%s:%d: pass `{ camera }` to `fx.verify` / `el.verify` so off-screen effects fail; a camera-less verify only proves a marker was attached", c.path, line.n))
		}
		if !mockCheckWarned && reThreeMockCheck.MatchString(text) {
			mockCheckWarned = true
			out = append(out, fmt.Sprintf("%s:%d: this determinism check compares two PRNG outputs, not the built world; hash the generated scene (object names/positions/colours) from two seeded builds", c.path, line.n))
		}
	}
	if !lightsWarned {
		out = append(out, fmt.Sprintf("%s: %d point/spot lights in one scene; each adds per-fragment cost and overlapping pools of light. Keep a few key lights and let emissive materials, bloom and baked contact shadows carry the rest", c.path, lightCount))
	}

	_ = path.Ext
	return out
}

// isUnmodifiedCinematicDependency recognizes only exact embedded copies.
func isUnmodifiedCinematicDependency(name, content string) bool {
	if !filepath.IsLocal(name) {
		return false
	}
	_, rel, found := strings.Cut("/"+filepath.ToSlash(filepath.Clean(name)), "/third_party/three/")
	if !found || rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return false
	}
	expected, err := skills.BuiltinFS().ReadFile("builtin/threejs-worlds/assets/cinematic/third_party/three/" + rel)
	return err == nil && bytes.Equal(expected, []byte(content))
}

// threejsBudgetCalls reads the calls number from a QA budget object literal.
func threejsBudgetCalls(body string) (calls int) {
	if m := reThreeBudgetCalls.FindStringSubmatch(body); m != nil {
		calls, _ = strconv.Atoi(m[1])
	}
	return calls
}
