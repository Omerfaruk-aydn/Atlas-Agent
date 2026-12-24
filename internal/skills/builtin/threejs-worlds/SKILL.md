---
name: threejs-worlds
description: Build polished three.js / WebGL 3D scenes, worlds and procedural models with a self-written QA hook and multi-state screenshots.
compatibility: Atlas native tools; browser tool for rendering and screenshots. CDN modules need network access.
metadata:
  provenance: atlas-authored-adaptation
  reviewed-sources: mrdoob/three.js r187 examples and migration guide (MIT), MengTo/Skills 3d and threejs skills (MIT), majidmanzarpour/threejs-game-skills (MIT), scottstts/Threejs-Awesome-Graphics-Agent-Skills (MIT), CloudAI-X/threejs-skills (MIT), viettranx/3dviz-pro-max (MIT), Moh4696/open-3d-skills (MIT), gokayfem/shader-skills (MIT), hyeonsangjeon/threejs-sculpt-dna (MIT), cth9191/blender-to-web (MIT), N8python/n8ao (CC0), pmndrs/postprocessing (Zlib)
  pinned-three: "0.187.0"
---

# threejs-worlds

A method for 3D work that looks authored, not like programmer art: a world,
a scene, a procedural model, a game level or a product viewer in three.js.
The user's request sets the bar; this guide sets the craft. When they
disagree, the request wins. If this is not 3D work, unload this guide.

This guide is documentation only: every helper (textures, effects, elements,
model kit, QA hook) is written inline in your page from the recipes here. Do
not look for a helper `.js` file; implement the small function directly.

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
each appended as a complete section and checked. Keep the page compact
(roughly 1200-2200 lines for a hero scene); do not rewrite the whole file in
one giant edit.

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

### Two-pass naming: elements first, then named effects

A toy-set result comes from vague nouns and vague polish. Two explicit passes
fix it, because the renderer only builds what you can name and place:

- **Pass 1, composition:** name every structure and its layer (foreground
  frame / hero middle / far background). Use the concrete vocabulary and real
  sizes in `references/elements.md`: market square, public steps, pocket park,
  gable roof, dormer, bay window, arcade, balustrade, loggia, tram stop,
  transit shelter, catenary street lighting, stepped cascade, wildlife pond,
  bubbling boulder, drift planting, layered planting, specimen tree.
- **Pass 2, "Now look closer":** name the surface and optical effect **and the
  exact surface or region it belongs to**. Never write "make it realistic";
  write "displacement mapping carving deep cracks into the cliff faces behind
  the waterfall", "peeling teal paint over timber on the tavern wall", "planar
  reflection in the harbour basin with flow-map foam trailing the hull",
  "emissive lanterns with bloom under the porch eaves". Choose 5-8 hero
  effects that serve the thesis, not every recipe at once. An effect that reads
  as a decal or a floating light card is worse than no effect: keep ripple
  rings soft and faint, bake distant windows into dark building silhouettes
  (not glowing quads in the sky), and keep bloom threshold high (0.85-0.92)
  with strength <= 0.4 so only small emissive accents bloom.
- `references/effects.md` catalogs each effect with its placement, build
  recipe and acceptance check: procedural texture, tile colour variation,
  brick offset/mortar, peeling paint, PBR/clearcoat, texture splatting,
  interior mapping, displacement, alpha-mask foliage, fractal trees, decals,
  atmospheric scattering, soft shadows, GTAO/contact shadows, emissive+bloom,
  volumetric light, cloud shadows, aerial perspective, planar reflection, flow
  map, caustics, bioluminescence, mist particles, impact ripples, foam wake.
- Implement each chosen effect as a small function in the page from its
  recipe, and tag its root object (or owning material's mesh)
  `userData.atlasFx = '<effect_name>'` (for example `'displacement'`,
  `'peeling_paint'`, `'planar_reflection'`). `userData.atlasElement =
  '<element_name>'` does the same for named architecture/landscape parts
  (`gable_roof`, `stone_arcade`, `stepped_cascade`). Your QA check then proves
  each tagged object is present, visible and inside the camera frustum (see
  sections 4-5). Drive every effect's animation from the same seeded
  simulation clock (`?t=` / `setState({ t })`) so captures are reproducible.

## 2. Build in this order, and finish each layer before the next

1. **Forms.** Silhouettes must read as flat dark shapes. Use massing (base,
   body, crown), setbacks, bevels (`RoundedBoxGeometry`), lathe, extrude and
   tube shapes instead of bare boxes and spheres. One function per part,
   placed relative to its parent; named groups; pivots at joints.
2. **Variation.** Seeded PRNG (mulberry32) for everything; no `Math.random()`
   in generation. Height and density follow a distribution (falloff from a
   centre, lognormal sizes), never uniform noise on a perfect grid. Per-instance
   colour from the palette, brightness x0.94-1.06.
3. **Materials.** `MeshStandardMaterial` / `MeshPhysicalMaterial` with real PBR
   depth — never flat 2D `ctx.fillRect()` brick cartoons and never
   `MeshLambertMaterial` / `MeshPhongMaterial` on hero surfaces. Write one
   `proceduralSurface(kind, seed)` helper (details in `references/effects.md`
   section 2): a seeded canvas height field -> `map` (`SRGBColorSpace`), a
   Sobel-derived `normalMap`, and a `roughnessMap`. Every hero surface gets
   the matched set. Named material roles shared across objects (body, trim,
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
6. **Real assets when the user allows them.**
   - For flagship scenes, generate 1 concept moodboard via `image_generate`
     first and critique captures side-by-side against its palette, silhouette,
     and lighting.
   - `assets_3d` (Poly Haven CC0) can provide real `.hdr` HDRIs, PBR texture
     sets and CC0 `.glb` props/foliage instead of hand-coding low-detail
     primitives.
   - For complex hero models (cars, architecture, ships, vehicles, creatures),
     when the `blender` tool is available, model with `prokit`
     (`atlas_pro_kit.py`) in Blender, export `.glb` via
     `prokit.auto_uv_and_export_glb()`, and load via `GLTFLoader` instead of
     stacking primitive boxes/cylinders in JS.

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
- Instancing for repeated objects (`InstancedMesh`, `setColorAt` for every
  instance before the first render). Merge static meshes per material, use a
  few shadowed key lights (not 10+ point lights) and budget by default under
  about 150 draw calls / 300k triangles including post-processing and planar
  reflection passes; the QA hook hard-caps overrides at 320 calls / 600k
  triangles, so never raise `budget` to hide unmerged meshes.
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
  draw-call/triangle budget) plus your project checks from `checks`.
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
3. For each state from the brief: `window.__atlas3d.setState({...})`, then a
   screenshot. At least two distinct states or views, including one wide
   establishing shot and one close-up that proves the hero surface effects; a
   single frame proves nothing about time, growth, night or micro-detail.
   Check the report at a common 1280x760 viewport as well as your own: named
   elements must fit the hero frustum and the budget must hold in every view,
   with ~10% call headroom.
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
`references/geometry-craft.md` alongside the model helpers. Write the small
model helpers yourself from `references/modeling.md` section 4
(`bevelBox`, `lathe`, `panel`, `tube`, `ring`, `array`, `merge`, `boxUV`,
`surface`, `material`, `bakeAO`, `ground`, `studio`, `views`, plus model
checks: connected parts, nothing sunk, clean geometry, size against the plan,
detail target). Each is 10-30 lines on top of three r187 geometry classes.
External models only when the user allows them (section 9 of the modelling
reference).
