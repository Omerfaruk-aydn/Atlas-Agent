# Polish checklist (three r187), highest impact first

Values are starting points from the official examples and established
practice; tune them in the real view, never from memory alone. Exact r187
API names, shadow/post/perf rules and common traps are in
`references/rendering.md`; material patch snippets are in
`references/shaders.md`.

## 1. Colour management

- Leave `THREE.ColorManagement.enabled = true` and
  `renderer.outputColorSpace = THREE.SRGBColorSpace` (the defaults).
- Colour textures (canvas window atlases, signs, albedo images):
  `tex.colorSpace = THREE.SRGBColorSpace`. Data textures (roughness, normal,
  masks) stay `NoColorSpace`.
- Hex values are sRGB and convert automatically (`new THREE.Color(0xc6c0b2)`).
  Vertex colours and `setColorAt` take linear values: build them through
  `THREE.Color`, never raw `hex/255` floats. Never apply gamma by hand.
- Exactly one output transform. Renderer-only: set `renderer.toneMapping`.
  three `EffectComposer`: end with `OutputPass` (it tone-maps and encodes).
  pmndrs `postprocessing`: `renderer.toneMapping = NoToneMapping` and a
  `ToneMappingEffect` in the last `EffectPass`. Washed out means applied twice;
  too dark and clipped means never applied.

## 2. Tone mapping and exposure

- `AgXToneMapping`: best default with saturated emissives (night windows, neon).
- `ACESFilmicToneMapping`: punchier contrast. `NeutralToneMapping`: product/UI.
- `toneMappingExposure` about 1.0 with artist light units (sun 2-4). Animate it
  with time of day: about 1.0 by day, 0.6-0.8 at night, so night stays readable.

## 3. Light

- Environment first: `PMREMGenerator.fromScene()` baked from your own sky
  dome for outdoor scenes (never `RoomEnvironment` there — it reflects a
  grey indoor box; use it only for indoor/studio props). Rebake only when
  the sun moves noticeably (~every 6th frame during a blend), never every
  frame. Strength via `scene.environmentIntensity` 0.3-1.0.
- Key: one `DirectionalLight`, warm (`0xfff1e0` noon, `0xffb072` near the
  horizon), intensity 2.5-3.5.
- Fill: `HemisphereLight(0xbfd9ff, 0x5a4a3a, 0.4-0.8)`; key:fill about 3:1-4:1.
  A flat `AmbientLight` above about 0.3 removes form.
- Night: sun about 0; moon `DirectionalLight` `0x8fa8ff` 0.15-0.3; hemisphere
  `0x1a2340` / `0x0a0a10` about 0.15. Emissive windows and lamps carry the
  picture. Avoid dozens of `PointLight`s: fake lamp pools with emissive bulbs and
  additive ground discs.
- Sky colour, fog colour and hemisphere sky colour come from one table.

## 4. Shadows

- `renderer.shadowMap.type = THREE.PCFShadowMap` (soft since r182) with
  `light.shadow.radius = 2-4`. `PCFSoftShadowMap` is deprecated.
- `shadow.mapSize.set(2048, 2048)`; 1024 for headless capture.
- Fit the shadow camera to the scene bounds whenever the sun moves
  (`left/right/top/bottom/near/far`, then `updateProjectionMatrix()`). The
  default +-5 frustum is the most common reason shadows are missing or blocky.
- Prefer `shadow.normalBias = 0.02-0.05`; add `bias` -0.0005 only if needed.
- `castShadow` on buildings and vehicles, `receiveShadow` on ground and
  buildings; not on props under about 0.3 m. Fake contact shadows for small
  props with a blurred radial-gradient quad (`transparent`, `depthWrite:false`).
- Static scene: `renderer.shadowMap.autoUpdate = false` and set
  `needsUpdate = true` when something moves.

## 5. Ambient occlusion

- N8AO (`n8ao@2.1.0`, CC0) is the strongest single gain after lighting. It
  needs the importmap keys `postprocessing` and `three/examples/jsm/`:
  ```json
  "three/examples/jsm/": "https://cdn.jsdelivr.net/npm/three@0.187.0/examples/jsm/",
  "postprocessing": "https://cdn.jsdelivr.net/npm/postprocessing@6.39.6/build/index.js",
  "n8ao": "https://cdn.jsdelivr.net/npm/n8ao@2.1.0/dist/N8AO.js"
  ```
  `aoRadius` about scene size / 50, `intensity` 2-3, `color` dark blue
  (`0x101828`), quality `Performance` + `halfRes` for headless. Use SMAA, not
  MSAA, with AO.
- Without post: darken the bottom 20-35 percent of each building through
  vertex colours (ground-contact gradient). `GTAOPass` is the core alternative.

## 6. Bloom

- `UnrealBloomPass(resolution, strength 0.4-0.8, radius 0.4, threshold 0.85-1.0)`
  then `OutputPass`; or pmndrs `BloomEffect({ mipmapBlur: true,
  luminanceThreshold: 1.0, intensity: 0.6-1.2 })` with half-float buffers.
- Only emissive values above the threshold bloom: night windows
  `emissiveIntensity` 2-4, lit albedo always below 1. Scale bloom by the night
  factor (0 by day). The whole frame glowing means the threshold is too low.

## 7. Fog, sky, time of day

- `scene.fog = new THREE.Fog(color, 0.35 * R, 1.1 * R)` for a scene of radius R,
  or `FogExp2(color, 0.004-0.012)`. Fog colour equals the horizon colour at
  every time of day.
- Sky: an inverted sphere with a 3-6 stop vertical gradient is cheap and fully
  art-directable; put the horizon stop slightly below the horizon so fog meets
  it without a line. `Sky` addon: turbidity 8, rayleigh 3, mieCoefficient 0.008,
  mieDirectionalG 0.88. A raw `ShaderMaterial` sky bypasses tone mapping:
  author its colours in display space.
- One keyframe table drives everything (sky top, horizon, fog, sun colour and
  intensity, hemisphere colours, exposure, bloom, night factor); lerp linear
  `THREE.Color`s. Dusk (warm horizon `0xff9a5c`, purple zenith `0x3b2f6b`) is
  the most photogenic time: spend more of the cycle there than at flat noon.

## 8. Materials and variation

- Masonry roughness 0.75-0.9, metalness 0; glass roughness 0.2-0.35, metalness
  0.3-0.6 (only with an environment map; metalness without one renders black).
- Building palette (from the r187 city generator): limestone `0xc6c0b2 0xbdb7a8
  0xd1ccbe 0xb4afa1` (repeat these, they are the common case), buff `0xc4a370
  0xb89a6f`, grey `0x9a988f 0x8b8983`, brownstone `0x8a6a52`, brick `0xa8553c
  0x9c4a34`, steel `0x7c868d`; roofs darker and desaturated `0x4a4a4e`.
- Cars: mostly desaturated (black `0x111216`, white `0xe9e8e3`, silver `0xb2b5b8`,
  graphite `0x3e4247`, navy `0x1c2a3f`) with rare accents (cab `0xf5c518`,
  burgundy `0x571f1f`).
- Ground: asphalt `0x2a2c31-0x3b3f46`, sidewalk `0x9a968c`, grass `0x5f7f3a`,
  markings `0xd0ccc0`. Never pure black or white on large surfaces
  (darkest about `0x1a1a1e`, brightest about `0xe8e6e0`).
- Warm key against cool shadow and fill: the single most effective palette rule.

## 9. Windows

- One `CanvasTexture` atlas (for example 512x512) of window cells: dark glass
  `#1a1d22` with frames; 35-60 percent of cells lit warm (`#ffd9a0`, `#ffcf87`,
  `#fff3d6`), about 10 percent cool `#cfe3ff`; brightness 0.6-1.0 per cell.
- Use it as `map` (sRGB) and `emissiveMap` with `emissive 0xffffff`,
  `emissiveIntensity = night * 2.5`. `RepeatWrapping`, mipmaps, anisotropy 4-8.
- UVs in world units (floors x bays) so windows never stretch; offset per
  building so patterns differ; no windows on roofs (material array per face or
  a UV mask). Windows switch on progressively at dusk (per-cell threshold
  against the night factor, or 2-3 atlas variants).

## 10. Camera and composition

- `PerspectiveCamera` fov 35-50 (narrow looks architectural or miniature; 75+
  distorts). `near`/`far` tight, for example 0.5 to 3x the scene size.
- 3/4 view from 25-40 degrees elevation at the centre of mass, target slightly
  below centre, horizon on a third. Fit: `dist = r / Math.sin(fov / 2) * 1.1`.
- `OrbitControls`: `enableDamping`, `dampingFactor 0.05-0.08`,
  `maxPolarAngle = Math.PI * 0.45`, clamped distances, optional slow autoRotate.
- Foreground interest plus fog depth; optional vignette (offset 0.3, darkness
  0.5) and contrast +0.05-0.1.

## 11. Animation and life

- Growth: scale or a rising clipping plane with ease-out-back, staggered by
  distance from the centre; update instance matrices once per frame, then one
  `instanceMatrix.needsUpdate = true`.
- `THREE.Timer` with `timer.update()` per frame; all motion from a seeded
  simulation clock so `?t=` reproduces a frame.
- Vehicles follow lanes at varied speed; head and tail lights emissive only at
  night.

## 11b. Named effects and close-up detail

Polish words do not render; named effects with a placement do. Before the
finishing pass read `references/effects.md` and `references/elements.md`.
Start with the surfaces the close-up camera will see: procedural wood grain
and bark, per-tile shingle variation, brick offset/mortar, peeling paint over
timber, vertex-splat moss on up-facing rock, alpha-cutout ferns and fronds,
displacement cracks carved into cliff geometry, interior-mapped rooms behind
windows, and decals wrapped onto curved hero surfaces. Then add the optical
layer where it belongs: atmospheric scattering sky, PCSS soft shadows, GTAO
and contact shadows, emissive lights with thresholded bloom, volumetric
shafts, cloud shadows, planar reflection with flow-map ripples and foam,
caustics on submerged sand, bioluminescent ripple filaments, GPU mist, impact
ripples and foam wakes. Build them inline from `references/effects.md` and
tag each with `userData.atlasFx`; prove hero effects with a frustum-aware tag
check (`references/qa.md` section 1b).

## 12. Performance budget

| Item | Headless capture | Desktop GPU |
|---|---|---|
| Pixel ratio | 1 | min(dpr, 2) |
| Draw calls | 50-100 | 300-500 |
| Triangles | Measure and report | Measure and report |
| Shadow maps | one, 1024 | one or two, 2048 |
| Real point/spot lights | 0-2 | up to about 8 |
| Distinct materials | 6-8 | more |

Cut in this order when slow: post and shadows, then culling/LOD/instancing,
then density where it is least visible. `renderer.compile(scene, camera)` before
the first frame avoids a stall.
