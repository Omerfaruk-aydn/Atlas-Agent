---
name: threejs-worlds
description: Build polished three.js / WebGL scenes, worlds, procedural models and cinematic film or video shots with visual QA.
compatibility: Atlas native tools; browser tool for rendering and screenshots. Cinematic export includes local Three.js.
metadata:
  provenance: atlas-authored-adaptation
  reviewed-sources: mrdoob/three.js r187 examples and migration guide (MIT), MengTo/Skills 3d and threejs skills (MIT), majidmanzarpour/threejs-game-skills (MIT), scottstts/Threejs-Awesome-Graphics-Agent-Skills (MIT), CloudAI-X/threejs-skills (MIT), viettranx/3dviz-pro-max (MIT), Moh4696/open-3d-skills (MIT), gokayfem/shader-skills (MIT), hyeonsangjeon/threejs-sculpt-dna (MIT), cth9191/blender-to-web (MIT), N8python/n8ao (CC0), pmndrs/postprocessing (Zlib)
  pinned-three: "0.187.0"
---

# threejs-worlds

A craft guide for three.js scenes, worlds and models. The user's request wins;
if this is not 3D work, unload this guide.

For a focused task, load only the needed `threejs-*` topic skill through
`workflow` expertise. Those upstream examples target r188; check the actual
project version and WebGL/WebGPU renderer before applying them. The bundled
cinematic modules use r187. Never silently mix versions or renderer APIs.

For cinematic film or video requests, use `skill_manage` with
`{"action":"export-cinematic","scope":"project","name":"threejs-worlds","dest":"cinematic"}`
to copy the embedded starter into a new project directory. Follow
`references/cinematic.md` for shot design, capture and visual revision.
Deliver the user's finished original scene: the bundled showcase is only a
technical example, never the requested work. Do not substitute a demo, missing
assets, placeholder geometry or fabricated verification for the brief.
For an original scene, establish measured proportions, silhouette and real
openings/joints first; then build materials; then light and atmosphere. Use
identical locked camera and time for clay, material and final comparisons;
review motion separately. Do not present the included lens or station as the
user's finished scene. See `references/cinematic.md` for actual module APIs,
capture commands and known limitations.

For ordinary 3D work, implement the documented helpers inline in the page.
When useful for a still scene, the same `export-cinematic` action provides
reusable local modules; choose only components suitable for the brief.

For authored assets, choose tools and verify source, license, dimensions and
rendered output as described in `references/cinematic.md`. Never claim
missing assets or verification succeeded. Preserve explicit user budgets.

## 0. Scope discipline

Build exactly what the user asked for. Do **not** add HUD panels, title
cards, weather strips, sound toggles, overlay chrome or extra "experience"
furniture unless the request names them. Reproducible captures are driven by
URL parameters (`?view=`, `?t=`, `?static=1`), not on-screen widgets. If the
request does ask for controls, keep them small and out of the hero frame.
Keep bloom restrained (threshold 0.85-1.0, strength <= 0.4): only small
emissive accents should glow, never white blown-out signs or machines.

Work in complete slices so the file is always valid: first a minimal scene
that renders and passes the QA hook, then forms, surfaces, light, effects,
each appended as a complete section and checked. For ultra-realistic,
film-grade, or AAA game-grade requests, do **not** sacrifice geometry density,
panel seams, micro-detail, PBR textures, or physics to stay under an arbitrary
line count: split the project into clean ES modules (`index.html`,
`src/studio.js`, `src/materials.js`, `src/geometry.js`, `src/physics.js`,
`src/models/*.js`, `src/postprocessing.js`, `src/qa.js`) and follow
`references/aaa-pipeline.md`.

## 1. Brief before code (write it in the plan or a short comment block)

- **Thesis:** one sentence on the look (for example "warm dusk miniature city,
  muted limestone with saturated cabs and windows").
- **Spec in real units (meters):** every object class with its dimensions,
  parts and counts. A floor is about 3.3 m, a door 2.1 m, a car 4.5 x 1.8 x
  1.5 m, a person 1.75 m, a lane 3.5 m, a street tree 6-10 m. Wrong
  proportions are the most common failure. See `references/modeling.md`.
- **Palette:** one dominant hue family, one accent, a ground set; written as
  hex values. Low saturation on large surfaces; saturation only on small things.
- **Light plan:** key, fill, environment, and how they change over time.
- **States to verify:** list every visual state the request implies (start,
  growing, finished, day, dusk, night, close-up, each UI mode). These become
  the screenshot matrix in section 5.
- **Measurable checks:** turn each testable clause of the request into a
  check function (same seed gives the same world, counts grow over time,
  windows lit at night, nothing below the ground). Section 4.

### Composition and effects

Name structures, their layers, and each effect's exact supporting surface.
Select only effects that serve the brief. Follow `references/elements.md` and
`references/effects.md` for placement, implementation and acceptance checks.
Tag relevant roots with `userData.atlasElement` or `userData.atlasFx` and
verify visible placement from the requested camera.

## 2. Build in this order, and finish each layer before the next

0. **3-Tier Hero Asset Gate (before writing geometry).** Follow
   `references/aaa-pipeline.md`. Search `assets_3d` with `action: "search"`,
   `source: "all"` first for suitable artist-authored GLB, HDRI and 4K PBR
   maps; inspect every downloaded GLB/glTF for roles, dimensions and Draco.
   If an existing asset does not meet a custom brief, check the live `blender`
   tool and author, audit and export the hero in Blender as Tier 2. Tier 3,
   separate-panel procedural geometry, is permitted only if no matching GLB
   exists and Blender is unavailable. Never hand-write raw JS vertex buffers
   or loft math for cars, SUVs, characters, creatures or complex hero models
   while Tier 1 or 2 is available. Respect user asset and license limits.
   For driving, use `references/glb-rapier-vehicle.md` and `threejs-physics`.
1. **Forms (mandatory Clay Pass Gate).** Silhouettes must read as flat dark
   shapes. Use massing (base, body, crown), setbacks, bevels
   (`RoundedBoxGeometry`), lathe, extrude and tube shapes instead of bare boxes
   and spheres. One function per part, placed relative to its parent; named
   groups; pivots at joints. Verify `?pass=clay` multi-angle screenshots with
   the `visual-qa` subagent **before** moving to materials, lighting, or bloom.
2. **Variation.** Seeded PRNG (mulberry32) for everything; no `Math.random()`
   in generation. Height and density follow a distribution (falloff from a
   centre, lognormal sizes), never uniform noise on a perfect grid. Per-instance
   colour from the palette, brightness x0.94-1.06.
3. **Materials.** `MeshStandardMaterial` / `MeshPhysicalMaterial` with real PBR
   depth — never flat 2D `ctx.fillRect()` brick cartoons and never
   `MeshLambertMaterial` / `MeshPhongMaterial` on hero surfaces. Write one
   `proceduralSurface(kind, seed)` helper where suitable (details in
   `references/effects.md` section 2). Select albedo, normal, roughness,
   metalness and other maps according to the actual surface, rather than
   forcing a matched set on every material. Named material roles shared across objects (body, trim,
   glass, emissive, ground), UVs scaled to world size (box-project by meters,
   never 0..1 on a stretched box).
4. **Light & Reflections.** Never use `RoomEnvironment` on outdoor scenes (it
   reflects a grey indoor studio box). Bake your own gradient sky (or sky
   sphere) once with `PMREMGenerator.fromScene()` into `scene.environment`
   (refresh only when the time of day changes). One authoritative sun
   vector drives sky glow, the shadowed `DirectionalLight` and highlights;
   sky fill is ~0.10-0.15 of sun intensity (cool `HemisphereLight`, warm-lit
   faces, cool shadow pockets), never a lone `AmbientLight`. Practical
   lights use candela units with `decay = 2`, have a visible fixture, and
   zero-intensity lights are hidden. Exact r187 flags, units and shadow
   tuning are in `references/rendering.md`.
5. **Atmosphere, AO & Finish.** Fog colour equal to the horizon colour; one
   time-of-day keyframe table drives sky, fog, lights, exposure, bloom, and
   the environment. A composer with a restrained AO pass (`GTAOPass` or
   `N8AOPass`), bloom (`UnrealBloomPass` threshold 0.85-1.0, strength
   0.25-0.4) and a final `OutputPass` keeps contacts grounded and emissives
   controlled; make sure the composer is sized on resize and the canvas uses
   `renderer.setPixelRatio(Math.min(devicePixelRatio, 2))`.
6. **Real assets when the user allows them.** Follow the three-tier gate
   above and verify source, license, dimensions and output. A concept moodboard
   can help critique flagship scenes, but does not replace the actual model.

Glow, fog and darkness never stand in for missing geometry. If a shape only
reads because it glows, build the shape.

Exact values, code and the full checklist: `references/polish.md`.
Verified r187 renderer, lighting, post-processing order, bloom calibration,
performance budgets and r187 API traps: `references/rendering.md`.
Material patching (`onBeforeCompile`), shader safety and proven shader
patterns (fresnel, wind sway + depth material, night windows, snow, sky
dome, water normals): `references/shaders.md`.
Reference decoding, camera/lens direction, composition and the quality
scorecard: `references/direction.md`.
Named effect recipes and placements: `references/effects.md`.
Named architecture/landscape vocabulary and sizes: `references/elements.md`.
Polygon-first geometry craft, topology/crease audits, architecture grammar
and look-development: `references/geometry-craft.md`.
Terrain, rock, vegetation, water optics, sky and weather:
`references/landscapes.md`.
Procedural layouts (roads, parcels, terrain, scatter, growth animation,
day/night): `references/worlds.md`.

## 3. Baseline that is right by default (three r187)

```html
<script type="importmap">
{ "imports": {
  "three": "https://cdn.jsdelivr.net/npm/three@0.187.0/build/three.module.js",
  "three/addons/": "https://cdn.jsdelivr.net/npm/three@0.187.0/examples/jsm/"
}}
</script>
```

- Pin exact versions on one CDN; never `@latest`; never two copies of three.
- `renderer.outputColorSpace` stays sRGB; colour canvas textures get
  `colorSpace = THREE.SRGBColorSpace`; data maps (normal, roughness, masks)
  stay linear. Exactly one tone-mapping stage (`AgXToneMapping` for
  emissive-heavy night scenes, `ACESFilmicToneMapping` for contrast); with an
  `EffectComposer` end with `OutputPass` and leave `renderer.toneMapping` on.
- `renderer.setPixelRatio(Math.min(devicePixelRatio, 2))`, `setAnimationLoop`,
  `THREE.Timer` (not `Clock`), `PCFShadowMap` with `shadow.radius` (not
  `PCFSoftShadowMap`), `scene.environmentIntensity` (not `envMapIntensity`),
  `HDRLoader` (not `RGBELoader`), addons from `three/addons/...`. In r187 the
  composer buffer is already HalfFloat (HDR) but not multisampled: pass a
  `WebGLRenderTarget` with `samples: 4` and end the chain with `OutputPass`
  (SMAA before it; FXAA only after it). `GTAOPass`/`N8AOPass` are valid in
  r187; keep the page pinned to r187 (r188 removed several WebGL passes).
- Instance repeated objects and measure calls and triangles across all render
  passes. The QA hook retains its 320-call cap; triangle count is telemetry
  unless the user supplies a budget. Optimize against measured performance.
- Give every visible material a deliberate, physically scaled surface. Use
  appropriate PBR channels for that material and inspect close-ups under real
  scene lighting for UV seams, tiling, roughness and metallic response. Choose
  maps for the surface rather than forcing the same set onto every material.
- URL parameters for reproducible captures: `?seed=`, `?t=` or `?tod=`
  (time), `?static=1` (skip animation), `?view=` (camera preset).

Outdated APIs and the mistakes that make generated scenes look bad:
`references/mistakes.md`. Read it before writing the first file.

## 4. QA hook (required for a browser scene)

Write a small inline QA object in the page module and install it once the
scene exists. Target about 120-200 lines; `references/qa.md` has a complete
reference implementation you can adapt. Expose
`window.__atlas3d = { ready, report(), setState(state) }` where:

- `report()` renders a frame (through the composer when you have one) and
  returns a JSON-serializable object:
  `{"atlas3d":1,"ok":true,"failed":[],"details":{},"warnings":[],
  "renderer":{"calls":123,"triangles":45678},"pixels":{...}}`.
  It runs the built-in checks (non-blank canvas via pixel metrics, NaN
  geometry, something visible in the camera frustum, no console/window errors,
  colour pipeline set, at least one real light or environment, canvas fits the
  viewport, no full-screen loading/splash overlay still covering the canvas,
  draw-call cap and any explicitly supplied triangle budget) plus your project
  checks from `checks`.
  A project check returns `true`, or `{ ok, detail }`.
- Measure draw calls and triangles with `renderer.info.autoReset = false`,
  `renderer.info.reset()` before the frame's render, read
  `renderer.info.render.calls/triangles` after it.
- `ready` is a promise resolving after three rendered frames with the overlay
  cleared. `setState({ seed, t, tod, view })` applies only the keys present
  and renders one frame synchronously.
- Project checks for the brief's clauses — determinism (hash two seeded
  builds), growth over time, night emissive, ground contact, overlap, budget —
  and one `effects`/`elements` check that walks the scene for each required
  `userData.atlasFx` / `userData.atlasElement` tag, asserts its supporting
  material/geometry (for example `material.normalMap` for procedural grain),
  and asserts at least one tagged mesh is inside the camera frustum via
  `THREE.Frustum` + `Box3`/`Sphere` test (an off-screen effect fails).
  Never write tautological checks or compare two PRNG outputs.

Atlas reads this report from the browser eval output: after the last change
to the scene, a passing report is part of done.

## 5. Verify like a reviewer, then improve

1. Open the page with the browser tool (a `file://` path in the project or a
   local server). Wait for `window.__atlas3d.ready` before capturing.
2. Eval `window.__atlas3d.report()` and return the report as is. Atlas
   recognizes it by its `atlas3d` field; to add your own values, spread it:
   `({ ...window.__atlas3d.report(), buildings: n })`. A hand-made summary
   is not evidence. Fix every failed check first.
3. **Delegate visual screenshot critique to the `visual-qa` subagent**
   (`agent` tool with `subagent: "visual-qa"`). Pass the URL/file path,
   required views (`hero`, `front`, `side`, `rear`, `top`, `close-up`), active
   pass (`clay` or `final`), and acceptance criteria. Keeping browser
   screenshots inside the isolated vision-capable `visual-qa` subagent prevents
   raw images from bloating or hijacking the main coding session. Also run
   `window.__atlas3d.report()` at a common 1280x760 viewport and verify the
   hero frustum and budget hold in every view.
4. Critique each screenshot against the brief with yes/no questions: do the
   forms read as silhouettes; are proportions right next to a known object;
   is there visible variation; key/fill/shadow present; colours neither washed
   out nor crushed; horizon seamless; every requested element visible; every
   named hero effect visible on its intended surface (grain, mortar, leaflet
   cutouts, cracks, foam, reflection, glow, haze); does water reflect and
   interact; no z-fighting, black materials, stretched textures, floating or
   sunk objects, or glow/fog hiding flat geometry. Look especially for the
   failures that make a scene read as programmer art: floating white window
   quads in the sky, bright concentric ripple decals, flat crossed-plane
   plants, giant uninterrupted textured walls, muddy single-colour haze, a
   camera preset aimed at a blank wall, blown-out neon/emissive surfaces, and
   HUD/loading overlays left in the shot. Fix the worst visible defect, not
   just a metric.
5. Fix the worst finding, recapture the same state, and compare. Keep the
   better version; revert a change that made it worse. Repeat until the
   critique has no material finding. One improvement pass after the first
   working version is the minimum, not an option.
6. Report which states and checks actually ran, with their results.

Details, pixel metrics and the evidence matrix: `references/qa.md`.

## 6. Detailed models

Every model is built to hold up in a close-up from every side, like a
dedicated 3D generator's output. Follow `references/modeling.md` step by step:
part tree in three detail levels (primary forms, secondary parts, tertiary
surface detail), measured plan, block-out checked in silhouette, refined
forms (bevels, fillets, lathes, tubes; no bare boxes), secondary parts that
explain function, procedural surfaces (albedo, roughness and normal maps),
material roles, studio light, then six framed views and model checks.

For polygon-first assembly, bevel/crease/sagitta rules, topology audits,
procedural architecture grammar and three-view look-development, follow
`references/geometry-craft.md` alongside the model helpers. For permitted Tier 3 fallback or simple non-hero models, write helpers from `references/modeling.md` section 4
(`bevelBox`, `lathe`, `panel`, `tube`, `ring`, `array`, `merge`, `boxUV`,
`surface`, `material`, `bakeAO`, `ground`, `studio`, `views`, plus model
checks: connected parts, nothing sunk, clean geometry, size against the plan,
detail target). Each is 10-30 lines on top of three r187 geometry classes.
External models only when the user allows them (section 9 of the modelling
reference).

