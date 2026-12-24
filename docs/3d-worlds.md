# 3D worlds and models

Atlas has a method for 3D work (three.js/WebGL scenes, procedural worlds,
detailed models) that is used only when a request is 3D work. Nothing in it
is sent with other requests.

## When it applies

`engineering.Is3DRequest` recognizes 3D work from the request: three.js,
WebGL/WebGPU, glTF/GLB, react-three-fiber, Babylon.js, voxels, Blender, "3D"
as a word, "3 boyutlu" / "üç boyutlu". Words that only resemble it ("binaların
pencereleri", "3dB", "three tests") do not count. The session's work profile
becomes `3d`.

## What happens

1. **Guide.** The built-in skill `threejs-worlds` is recorded as loaded
   expertise for the session and its instructions are sent as a system message
   after the tool protocols, before the cache breakpoints, so after the first
   request it is read from cache. Follow-up turns keep it. The model can unload
   it with `workflow expertise unload` when the guess was wrong, and it is then
   not loaded again. A skill disabled in the configuration is never loaded.
   Sub-agents get it when their own task is 3D work.
2. **Skill files** (read on demand under `atlas://skills/threejs-worlds/`):
   - `references/polish.md`: colour pipeline, tone mapping, light, shadows,
     AO, bloom, fog and time of day, materials, windows, camera, budget.
   - `references/effects.md`: the two-pass "name the effect and its placement"
     method and the full visual-effect catalog (procedural texture, tile/brick
     variation, peeling paint, PBR/clearcoat, texture splatting, interior
     mapping, displacement, alpha-mask foliage, fractal trees, decals,
     atmospheric scattering, PCSS/GTAO/contact shadows, emissive+bloom,
     volumetric light, cloud shadows, aerial perspective, planar reflection,
     flow map, caustics, bioluminescence, mist, impact ripples, foam wake)
     with placement, build recipe and acceptance check.
   - `references/elements.md`: named architecture/landscape vocabulary with
     real sizes (market square, public steps, pocket park, gable roof, dormer,
     bay window, arcade, balustrade, loggia, tram stop, transit shelter,
     catenary street lighting, stepped cascade, wildlife pond, bubbling
     boulder, drift planting, layered planting, specimen tree) and a layered
     prompt template.
   - `references/modeling.md`: a generator-grade modelling pipeline (part
     tree in three detail levels, measured plan, block-out, refinement,
     surfaces, materials, views and checks), proportion table.
   - `references/worlds.md`: deterministic generation, city layout, growth,
     traffic, terrain, scatter, water, tile worlds, time-of-day table.
   - `references/mistakes.md`: r187 API changes and the mistakes that make
     generated scenes look bad, named-effect failures, blank-canvas triage.
   - `references/rendering.md`: r187-verified renderer flags, colour pipeline,
     texture roles/memory, physical lighting units, shadow tuning, composer
     MSAA + pass order, bloom calibration, performance budgets, disposal and
     the r187 API trap list (adapted from CloudAI-X/threejs-skills and related
     MIT packs).
   - `references/shaders.md`: material patching with `onBeforeCompile`
     (cache keys, depth materials), injection points, GLSL safety/NaN rules
     and proven patterns (fresnel, wind sway, night windows, snow, scrolling
     emissive, dissolve, gradient sky, water normals).
   - `references/direction.md`: decoding reference images, composition and
     object craft, camera/lens direction, evidence matrix and the quality
     scorecard with automatic failures.
   - `references/landscapes.md`: terrain/rock and ground contact, vegetation
     and planting, water optics and dynamics, sky/atmosphere/weather, world
     layout and growth.
   - `references/geometry-craft.md`: polygon-first modeling contract, topology
     and crease/sagitta audits, join floors and pixel-footprint detail sizing,
     procedural architecture grammar, three-view look-development and the
     Blender/external asset handoff.
   - `references/qa.md`: the reference inline QA hook (`installAtlas3D`,
     `window.__atlas3d.ready/report()/setState()`), evidence matrix (including
     effect close-ups), project checks, critique questions, pixel metrics.
     The page writes its QA object itself from this recipe; the report checks
     the canvas (blank, detail), geometry (NaN), objects in view, console
     errors, colour output, tone mapping, lighting, a full-screen loading
     overlay still covering the canvas (`overlay_cleared`), canvas fit, the
     render budget (hard-capped at 320 calls / 600k triangles so a page cannot
     raise its way past unmerged geometry) and the project's own checks.
   - Every helper is written inline from the recipes: procedural surfaces
     (albedo, roughness and normal maps), peeling paint, shingle/brick
     materials, displaced cliffs, moss splatting, alpha foliage cards, fractal
     trees, interior mapping, decals, sky PMREM, planar reflection + flow-map
     water with ellipse/edge fade, atmosphere sky, caustics, bioluminescence,
     mist particles, fireflies, volumetric light, cloud shadows, impact
     ripples, foam wake, contact shadows, emissive material and shadow fitting
     (effects.md); the named scene vocabulary builders and a frustum-aware
     `verifyTags` check for `userData.atlasFx` / `userData.atlasElement` tags
     (elements.md, qa.md); and the small model kit helpers (bevelled boxes,
     filleted lathes, bevelled panels, tubes, rings, arrays, merge, world-scale
     UVs, surfaces, PBR presets, baked AO, grounding, studio, camera views,
     model checks) in modeling.md.
   - The skill ships as markdown only: there are no JS assets to copy.
3. **Completion gate.** After a change to a scene file (`.html`, `.js`, `.ts`,
   shaders, ...) the request is not complete until a tool output shows a
   passing `__atlas3d` report and at least two screenshots were taken since the
   change. A passing report that still renders more than 320 draw calls / 600k
   triangles (including composer and reflection passes) is also rejected, as is
   a report with a visible loading overlay. Missing evidence is a required
   check in the unified completion decision, so the agent is sent back with the
   exact gap. The `contract` gate ablation turns it off with the rest of the
   contract.
4. **Review.** The reviewer sees up to five screenshots instead of three, the
   3D rubric (form and named elements, PBR depth and placed named effects,
   light/reflections/water/atmosphere, composition and completeness, zero
   defects) and a line with the latest QA report.

## Code

`internal/engineering/domain.go` (detection, profile),
`internal/agent/domain_guides.go` (loading and placement),
`internal/agent/scene_evidence.go` (evidence, gaps, rubric),
`internal/skills/builtin/threejs-worlds/` (the skill).

The skill adapts techniques from MIT-licensed packs (MengTo/Skills,
majidmanzarpour/threejs-game-skills, scottstts/Threejs-Awesome-Graphics,
CloudAI-X/threejs-skills), the three.js r187 examples, and the named-effect /
scene-vocabulary method from the reference reels (effect + exact placement,
layered architectural/landscape nouns, close-up surface and optical passes);
no text or assets were copied verbatim. The QA hook, model kit and effect
kit were tested in headless Chrome with SwiftShader against a good scene, a
deliberately broken scene and a detailed model.
