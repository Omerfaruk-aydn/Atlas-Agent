package agent

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	reThreeSignature       = regexp.MustCompile(`(?i)\b(?:from\s+['"]three|THREE\.|three\.module\.js|@react-three/fiber)\b`)
	reThreeClock           = regexp.MustCompile(`\bnew\s+THREE\.Clock\s*\(`)
	reThreePCFSoft         = regexp.MustCompile(`\bTHREE\.PCFSoftShadowMap\b`)
	reThreeOldEncoding     = regexp.MustCompile(`\b(?:THREE\.sRGBEncoding|outputEncoding\s*=)`)
	reThreeEnvMapIntensity = regexp.MustCompile(`\.envMapIntensity\s*=`)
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
)

// threejsCraftFindings enforces three.js r187 engineering craft rules on newly
// added lines of web 3D files (preventing deprecated APIs, unseeded Math.random,
// lone AmbientLight flat lighting, and missing pixel-ratio setup).
func threejsCraftFindings(c fileChange) []string {
	if !c.exists || !isSceneFile(c.path) || isTestFile(c.path, c.before) {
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
	ambientWarned := false
	randomWarned := false
	roomEnvWarned := false
	pbrWarned := false
	composerWarned := false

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
			out = append(out, fmt.Sprintf("%s:%d: `sRGBEncoding` / `outputEncoding` were removed in modern three.js; use `THREE.SRGBColorSpace` / `renderer.outputColorSpace`", c.path, line.n))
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
			out = append(out, fmt.Sprintf("%s:%d: `RoomEnvironment` used in an outdoor scene produces flat grey studio reflections; use `createSkyPMREM` (`assets/atlas3d-sky-pmrem.js`) or `PMREMGenerator.fromScene()` with your sky", c.path, line.n))
		}
		if !pbrWarned && pbrMatCount >= 3 && !hasPBRDetailMap && reThreePBRMat.MatchString(text) {
			pbrWarned = true
			out = append(out, fmt.Sprintf("%s:%d: %d PBR materials defined without any `normalMap`/`roughnessMap`/`aoMap`; use `createPBRTextureSet` (`assets/atlas3d-pbr.js`) to avoid plastic programmer-art surfaces", c.path, line.n, pbrMatCount))
		}
		if !composerWarned && !hasAOPass && reThreeComposer.MatchString(text) {
			composerWarned = true
			out = append(out, fmt.Sprintf("%s:%d: `EffectComposer` has no ambient occlusion pass (`GTAOPass` / `SSAOPass`); add AO so objects and architectural joints feel grounded", c.path, line.n))
		}
	}

	_ = path.Ext
	return out
}
