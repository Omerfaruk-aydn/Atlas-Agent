# Renderer, lighting, post-processing and performance (three r187)

Verified against three.js r187 WebGLRenderer and the r187 addons listed
below. Keep the whole page on one pinned release. r188 and later moved
WebGL post passes to TSL/WebGPU and removed several addons mentioned here
(for example `GTAOPass`, `SSAOPass`, `SSARenderPass`, `TAARenderPass`), so
do not copy r188+ snippets into an r187 page.

## 1. Pinned imports and API facts

- Import map: `three` -> `.../three@0.187.0/build/three.module.js`,
  `three/addons/` -> `.../three@0.187.0/examples/jsm/`. Always import
  addons through `three/addons/...`; `three/examples/jsm/...` is not in the
  import map and fails in the browser.
- Available addons worth knowing: `OrbitControls`, `Reflector`,
  `EffectComposer`, `RenderPass`, `UnrealBloomPass`, `GTAOPass`,
  `SMAAPass`, `FXAAPass`, `OutputPass`, `RoundedBoxGeometry`,
  `DecalGeometry`, `BufferGeometryUtils`, `HDRLoader`, `SunLight`.
- r187 API names and replacements already in force:
  - `THREE.Timer` (`timer.connect(document)` once; `timer.update()` first
    each frame; then `timer.getDelta()` / `timer.getElapsed()`). Do not use
    `Clock`; `clock.getElapsedTime()` calls `getDelta()` internally and
    breaks the frame delta.
  - `PCFShadowMap` (plus `shadow.radius`) for soft shadows. Do not set
    `PCFSoftShadowMap`; it is deprecated and falls back with a warning.
  - `texture.colorSpace = THREE.SRGBColorSpace` for colour maps;
    `NoColorSpace` for data maps. `.encoding`, `sRGBEncoding` and
    `outputEncoding` were removed.
  - `scene.environmentIntensity` scales the scene environment.
    `material.envMapIntensity` scales only a material's own `envMap`.
  - `HDRLoader` replaces the old `RGBELoader`.
  - `renderer.compileAsync(scene, camera)` (preferred over `compile`,
    which returns before programs finish) during loading.
  - `renderer.setAnimationLoop(fn)` instead of a manual requestAnimationFrame
    loop.

## 2. Renderer, colour and textures

- Set `renderer.setPixelRatio(Math.min(devicePixelRatio, 2))` before the
  first frame and before constructing the composer (the composer copies
  the ratio at construction).
- Colour pipeline: `renderer.outputColorSpace = THREE.SRGBColorSpace`
  (default), `renderer.toneMapping = AgX | ACESFilmic | Neutral`, and
  exactly ONE tone-mapping + sRGB encode step at the end. Renderer-only
  pages: leave tone mapping on the renderer. Composer pages: end with
  `OutputPass`, which applies the renderer's tone mapping, exposure and
  output colour space; do not add GammaCorrectionShader, and do not disable
  `renderer.toneMapping`.
- Tone mapping choice: `AgXToneMapping` keeps saturated emissives (neon,
  lanterns, night windows) controlled; `ACESFilmicToneMapping` gives
  contrast and clip-friendly highlights; `NeutralToneMapping` for product
  or UI studies. Tune `toneMappingExposure` per time of day (about 0.9-1.1
  day, 0.65-0.9 night) instead of pushing light intensities at night.
- Texture roles: `map` and `emissiveMap` are sRGB; `normalMap`,
  `roughnessMap`, `metalnessMap`, `aoMap`, `alphaMap`, `displacementMap`
  are linear (`NoColorSpace`). Channel packing: `aoMap` reads red,
  `roughnessMap` reads green, `metalnessMap` reads blue, so one ORM texture
  can feed all three. `aoMap` samples the `uv` channel by default; no
  `uv2` attribute is required.
- Filtering: mipmaps are generated whenever `generateMipmaps` is true,
  regardless of `minFilter`; set `generateMipmaps = false` and
  `minFilter = LinearFilter` for UI/data textures to save memory.
  `texture.anisotropy = renderer.capabilities.getMaxAnisotropy()` keeps
  ground textures sharp at grazing angles.
- VRAM estimate: an RGBA8 texture with its mip chain is about 5.3 MB at
  1024², 21 MB at 2048², 85 MB at 4096². For canvas ground/asphalt/wood/
  wall textures, 512-1024² with good noise is usually enough; keep 2048²
  only for hero close-ups.
- Materials: `MeshStandardMaterial` for most surfaces.
  `MeshPhysicalMaterial` only where a feature is visible: clearcoat
  (lacquer, car paint), sheen (cloth), transmission (hero glass with real
  refraction), iridescence, anisotropy (brushed metal), dispersion.
  - `transmission > 0` renders an extra full scene pass every frame into a
    transmission buffer. Use it on one or two hero panes at most; repeated
    windows and props use a cheap glossy transparent material with low
    opacity, clearcoat and an environment map.
  - A `transparent` material with `DoubleSide` can draw twice; prefer
    `alphaTest` cutouts (opaque, depth-writing) for foliage.
  - Changing compiled flags at runtime (`transparent`, `side`, `blending`,
    `flatShading`, `vertexColors`, adding/removing a map) triggers a
    shader recompile; avoid flipping them per frame.

## 3. Lighting that reads as real

- One authoritative sun/key vector: the visible sky glow, the
  `DirectionalLight` position, shadows and specular highlights must agree.
  You may paint the sky sun at a lower elevation than the light that
  illuminates faces (for example 5° sky, 9° light) so facades stay readable.
- Clear-sky fill ratio: diffuse sky light is roughly 0.10-0.15 of the
  direct sun. With a directional sun at 3.0, the up-facing sky fill
  (`HemisphereLight` sky colour or `scene.environment`) should be around
  0.3-0.5, not another 3.0. A too-bright flat fill is the main cause of
  overcast, flat renders. Sunlit faces stay warm (5500-6000 K high,
  2800-4000 K low); shadow pockets are filled with cool sky blue.
- Use `HemisphereLight(skyColor, groundColor, intensity)` rather than a
  white `AmbientLight`. Ground colour should be the ground albedo under
  bounce, not grey. `HemisphereLight` does not cast shadows.
- Environment (`scene.environment`) is image-based fill and reflection, not
  a visible backdrop and not a second sun. Never use `RoomEnvironment` on
  outdoor scenes (it reflects a grey indoor studio box). Bake your own sky
  into `scene.environment` with `PMREMGenerator.fromScene()`; refresh it
  when the time of day changes (every ~6 frames during a blend). The
  generator is cheap enough at startup and expensive enough per frame to
  amortise.
- HDRI files (through the `assets_3d` tool when allowed): strip or avoid
  the solar disc before using it as fill (a second unshadowed sun washes
  out shadows), align `scene.environmentRotation.y` to the sun azimuth, and
  keep a separate sky dome for the visible sky. A dark HDRI makes metals
  look black; use a brighter studio-like environment for hero close-ups.
- Practical lights use physical units: `PointLight` / `SpotLight`
  `intensity` is candela with inverse-square falloff (`decay = 2`), so
  typical values are tens to hundreds (for example a lantern 10-60 cd at
  2-4 m, a flood 100-500 cd), not `1`. `distance` limits range; `angle`
  and `penumbra` shape a spot cone; `SpotLight.target` must be in the scene.
- Every visible emitter (lantern, sign, lamp, vending-machine panel, lit
  window) should be an emissive fixture AND have a small real light nearby
  that illuminates its receivers. A glowing quad with no light looks pasted
  on. Distant skyline windows stay baked dim emissive texture, not real
  lights.
- Lights with `intensity = 0` still cost shadow work: set `visible = false`.
  Keep shadow-casting practical lights to one or two; carry the rest with
  emissive, AO/contact shadows, and baked gradients.

### Shadow tuning

```js
renderer.shadowMap.enabled = true;
renderer.shadowMap.type = THREE.PCFShadowMap;      // soft filtered default
const sun = new THREE.DirectionalLight(0xfff1dd, 3.0);
sun.position.set(8, 14, 9);
sun.castShadow = true;
sun.shadow.mapSize.set(1024, 1024);                // 2048 for hero shadows
const sc = sun.shadow.camera;
sc.left = -14; sc.right = 14; sc.top = 14; sc.bottom = -14;
sc.near = 1; sc.far = 40; sc.updateProjectionMatrix();
sun.shadow.normalBias = 0.02;                      // scale with world size
sun.shadow.bias = -0.0002;                         // start tiny
sun.shadow.radius = 2;                             // PCF blur width
sun.shadow.intensity = 0.8;                        // lighten shadows, no extra light
```

- Fit the shadow camera to the visible casters/receivers, not the whole
  world; an oversized frustum spends texels on empty space. Centre it on
  the camera target and snap the target to whole shadow texels to stop
  crawling edges.
- Static scene: freeze the maps with `renderer.shadowMap.autoUpdate = false;
  renderer.shadowMap.needsUpdate = true` (or per light `sun.shadow.autoUpdate
  = false`). Moving shadow casters (wind-blown foliage, characters,
  vehicles) must update every frame.
- Small relief only casts a visible shadow if its depth exceeds the shadow
  texel width plus bias; increase map size or model it as material detail
  instead.
- VSM (`VSMShadowMap`) blurs the map itself (extra draws) and makes every
  receiver cast; point-light VSM is unsupported. Prefer PCF.

## 4. Post-processing

- `EffectComposer(renderer)` in r187 allocates a `HalfFloatType` buffer by
  default (HDR values above 1 survive), but the default buffer is not
  multisampled: `antialias: true` on the renderer does not reach composer
  passes. Pass your own target once:

```js
const composer = new EffectComposer(renderer, new THREE.WebGLRenderTarget(
  innerWidth, innerHeight, { type: THREE.HalfFloatType, samples: 4 }));
composer.setSize(innerWidth, innerHeight);   // scales by pixel ratio
composer.addPass(new RenderPass(scene, camera));
// ... GTAO / bloom / DOF ...
composer.addPass(new SMAAPass());            // no size args since r175
composer.addPass(new OutputPass());          // tone map + sRGB, last unless FXAA
```

- On resize: update `camera.aspect`, `camera.updateProjectionMatrix()`,
  `renderer.setSize`, `composer.setSize`; never resize a pass by hand.
- Pass order: `RenderPass` -> linear-space effects (`GTAOPass` or
  `N8AOPass`, `UnrealBloomPass`, DOF/outline) -> `SMAAPass` (works in
  linear) -> `OutputPass` -> `FXAAPass` only when using FXAA (it needs sRGB
  input) -> display-space finishing (subtle vignette, grain, optical
  flashes). Without FXAA, `OutputPass` is the last pass.
- Bloom calibration on HDR: `UnrealBloomPass(resolution, strength, radius,
  threshold)` with `threshold` about 0.9-1.1, `strength` 0.25-0.4
  (night accents up to ~0.5), `radius` 0.2-0.35 for a tight halo. Emissive
  `emissiveIntensity` 1.5-4 pushes fixtures past threshold; lit albedo stays
  below 1 and never blooms. A whole frame glowing means the threshold is
  too low. Distant windows must stay below the bloom threshold. Selective
  bloom (two composers) must restore substituted materials in
  `try/finally`.
- AO: `GTAOPass` exists in r187 alongside `N8AOPass` (third-party). If you
  use `GTAOPass`, hide sky domes, particles and pure emitters from the AO
  pass (temporarily toggle `visible` or mark them), keep AO scale subtle so
  crevices darken without grey halos, and never stack AO above ~1.2 or
  double it with per-vertex AO. If no AO pass is available, bake vertex
  AO or use contact-shadow planes.
- HDR NaN safety: with a `HalfFloatType` composer and bloom, one NaN
  pixel spreads through the blur mip chain and blacks out the whole frame.
  In GLSL, `pow(x, y)` is undefined for `x < 0` (even `pow(x, 2.0)`): use
  `x * x` for squares, `pow(max(0.0001, x), p)` for fractional powers, and
  `normalize(v + vec3(1e-5))` for vectors that can collapse to zero.
  Check the browser console after every shader change.

## 5. Performance and memory budget

- Measure first: `renderer.info.autoReset = false; renderer.info.reset()`
  before the frame's renders, read `renderer.info.render.calls` and
  `.triangles` after the last render, and reset once per frame. Shadow-map
  passes and reflection passes count in `calls` and `triangles`;
  `info.memory.geometries/textures` are counts, not bytes.
- Budget starting points for a hero scene (worst view, including post and
  planar reflection passes):

| Item | Target (desktop) | Hard stop in this guide's QA |
|---|---|---|
| Draw calls | 80-200 | 300 (320 absolute cap) |
| Triangles | Measure per scene | Only an explicitly requested budget |
| Shadow-casting lights | 1-2 | 3 |
| Shadow map size | 1024-2048 | 4096 |
| Post passes beyond RenderPass + OutputPass | 1-3 | 4 |
| Distinct materials | 6-15 | ~24 |
| Pixel ratio | min(dpr, 2) | 2 |
| Texture memory (est.) | under 128 MB | 256 MB |

- Biggest wins in order:
  1. Merge static meshes that share a material (`mergeGeometries`) and
     instance repeated parts (`InstancedMesh`, `setColorAt` before first
     render, `instanceMatrix.needsUpdate = true`,
     `computeBoundingSphere()` after moving). Merge trades frustum-culling
     granularity for call count: merge per cluster, not one mesh for the
     whole world.
  2. Share named material roles; avoid one-off materials per object.
  3. Cast shadows only for objects whose shadow is visible; disable
     `castShadow` on tiny/background/flat props; freeze static shadow maps.
  4. Bake static transforms: `mesh.matrixAutoUpdate = false;
     mesh.updateMatrix()` on scenery that never moves saves a full matrix
     recomposition every frame.
  5. Pre-compile before the first frame:
     `await renderer.compileAsync(scene, camera)` behind the loader.
  6. Keep allocations out of the loop (reuse vectors/matrices); narrow
     raycasts with layers and explicit object lists; skip rendering when
     nothing moves and the camera is still (static capture mode).
  7. Transparent layers and full-screen overlays cost overdraw that
     `renderer.info` cannot show; keep transparent quads few and small.
- Disposal: `material.dispose()` frees shader programs, never its textures;
  walk `Object.values(material)` and dispose each texture, then geometry,
  then remove from the scene. `Object3D.dispose()` alone does not visit
  children.
- Quality tiers: high = DPR 2, AO, 2048 shadows; balanced = DPR 1.5, no AO,
  1024 shadows; fast = DPR 1, no bloom/AO, 1024 or no shadows. Never
  oscillate tiers; dropping once on sustained slow frames is enough. In
  headless captures cap DPR at 1.
- Optional assets: KTX2/Basis compressed textures for photographic files,
  Draco/meshopt for large glTF meshes, only when the matching loader is
  configured; procedural canvas textures need none of this.

## 6. Quick mistake checklist

- `three/examples/jsm/...` import -> use `three/addons/...`.
- Composer without `OutputPass` -> linear/dark or double-encoded output;
  `OutputPass` + renderer tone mapping is the single transform.
- `SMAAPass(width, height)` / `FXAAPass(width, height)` -> no arguments in
  r187 (composer sizes them).
- `bloomPass.resolution.set(...)` / per-pass resize -> `composer.setSize`.
- `requestAnimationFrame` loop -> `renderer.setAnimationLoop`.
- `Clock` / `getElapsedTime()` -> `THREE.Timer`.
- `material.envMapIntensity` to dim the scene environment ->
  `scene.environmentIntensity`.
- `light.intensity = 0` kept visible -> `light.visible = false`.
- `PointLight(0xffffff, 1, 100)` -> candela values with `decay: 2`.
- `renderer.shadowMap.type = PCFSoftShadowMap` -> `PCFShadowMap` + radius.
- Reading `renderer.info` before `render()` -> read after, with
  `autoReset = false` for multi-pass frames.
- `mesh.geometry.dispose()` without texture disposal -> textures leak on
  GPU.
- `RoomEnvironment` outdoors -> bake your own sky into the environment.
