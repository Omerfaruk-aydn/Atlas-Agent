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
   - `references/modeling.md`: a generator-grade modelling pipeline (part
     tree in three detail levels, measured plan, block-out, refinement,
     surfaces, materials, views and checks), proportion table.
   - `references/worlds.md`: deterministic generation, city layout, growth,
     traffic, terrain, scatter, tile worlds, time-of-day table.
   - `references/mistakes.md`: r187 API changes and the mistakes that make
     generated scenes look bad, blank-canvas triage.
   - `references/qa.md`: evidence matrix, project checks, critique questions,
     pixel metrics.
   - `assets/atlas3d-qa.js`: the QA hook (`installAtlas3D`), copied into the
     page. `window.__atlas3d.report()` renders a frame and checks the canvas
     (blank, detail, exposure), geometry (NaN, vertex colours without a colour
     attribute), objects in view, console errors, colour output, tone mapping,
     lighting, canvas fit (camera aspect, drawing buffer, page overflow), the
     render budget and the project's own checks. `setState` passes the page
     only the keys of each call.
   - `assets/model-kit.js`: builders (bevelled boxes, filleted lathes,
     bevelled panels, tubes, rings, arrays, merge, world-scale UVs),
     procedural surfaces (albedo, roughness and normal maps), PBR presets,
     baked AO, grounding, a studio, automatically framed camera views and
     model checks (connected parts, nothing sunk, no part enclosed by others
     (ray test), clean geometry, size, detail target).
3. **Completion gate.** After a change to a scene file (`.html`, `.js`, `.ts`,
   shaders, ...) the request is not complete until a tool output shows a
   passing `__atlas3d` report and at least two screenshots were taken since the
   change. Missing evidence is a required check in the unified completion
   decision, so the agent is sent back with the exact gap. The `contract` gate
   ablation turns it off with the rest of the contract.
4. **Review.** The reviewer sees up to five screenshots instead of three, the
   3D rubric (form, detail, light and colour, completeness, defects) and a line
   with the latest QA report.

## Code

`internal/engineering/domain.go` (detection, profile),
`internal/agent/domain_guides.go` (loading and placement),
`internal/agent/scene_evidence.go` (evidence, gaps, rubric),
`internal/skills/builtin/threejs-worlds/` (the skill).

The skill adapts techniques from MIT-licensed packs (MengTo/Skills,
majidmanzarpour/threejs-game-skills, scottstts/Threejs-Awesome-Graphics,
CloudAI-X/threejs-skills) and the three.js r187 examples; no text or assets
were copied verbatim. The QA hook and model kit were tested in headless
Chrome with SwiftShader against a good scene, a deliberately broken scene and
a detailed model.
