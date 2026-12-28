# Cinematic workflow

Use the cinematic starter only for film or video requests. Its destination must
be a new project directory with an existing parent; choose another destination
if it exists. Read its files and adapt the scene, shot and capture settings to
the brief. The bundled showcase is a technical example, not the user's scene.
For seeded PBR materials and planar-reflection water, see the exported
`surfaces.md`; adapt their scale and quality to the actual shot.
Create original objects and an environment matching the brief, with complete
materials, lighting, camera and motion; do not deliver a demo, skeleton or
placeholder as finished work. Resolve needed assets or clearly report the
missing asset and incomplete result. Never claim an unrun check passed.

Start with a measured scene plan and asset list. Build and inspect the
silhouette, real openings, depth and construction joints in clay first; then
add PBR material and texture detail; finally add motivated lighting,
reflections and atmosphere. Lock the same camera, viewport, seed and time
for each clay/material/final comparison, and inspect actual motion separately.
The provided `station.html` / `station.mjs` illustrates this workflow but is
not a substitute for a scene authored to the user's brief.

Use only modules suitable for the scene: `createCinematicScene` in
`runtime.mjs` accepts named `shots` keyframes and `onFrame` for deterministic
animation; `createStationArchitecture` in `architectural.mjs` creates a
parameterized stone arcade where appropriate; `createSurfaceTextures` and
`createWater` in `surfaces.mjs` provide procedural material maps and a water
surface. Consult `architecture.md` and `surfaces.md` in the exported
directory for arguments, ownership and limits. Supply project-specific
geometry, assets, cameras, lighting and animation rather than reusing the
included station or lens unchanged. Node's `node --test cinematic/*.test.mjs`
checks module contracts; browser screenshots and a moving review remain
necessary to judge the actual result.

After the final edit, open it in the browser, wait for
`window.__atlas3d.ready`, and evaluate `window.__atlas3d.report()`; inspect
and report the actual result. Use `window.__atlas3d.setState(...)` and the
browser screenshot tool to capture at least two distinct shots as screenshot
media, including a wide view and a close-up. Inspect those screenshots against
the brief. Make up to three defect-focused revision attempts, compare each
with the previous best, retain the best result, and repeat the browser report
and screenshots after any final change. PNG files alone do not replace this
browser evidence.

From the project root, install `playwright-core` as a development dependency.
For a project-authored page run `node cinematic/capture.mjs --root . --scene
scene/index.html --compare --out comparison`; use a new output directory.
The page must expose `window.__cinematic` with `duration` and integer `fps`,
`window.__atlas3d` with `ready` and `setState({view,t,pass})`, and
`window.__cinematicCompare.status()` returning `{pass,seed,time,view,camera,
geometry}`. Provide `wide` and `detail` views and distinct `clay`, `material`
and `final` passes; camera and geometry metadata, seed and time must remain
identical across them. The comparison produces PNGs and a report, not video.
Its pixel and metadata checks do not replace human inspection.

Run `node cinematic/capture.mjs --root . --scene scene/index.html --out captures --expect-motion`, where
`captures` is a new directory. It writes sampled frames, an H.264 MP4 and
`report.json`; the page also needs a `motion` view. Add `--sequence` to retain
the full PNG sequence. Set
`CHROME_PATH`, `FFMPEG_PATH` and `FFPROBE_PATH` when those executables are not
on the expected paths. ffmpeg needs libx264 and zscale. Replace `cinematic`
with the chosen destination. Three.js is bundled locally; Chrome, Node,
Playwright, ffmpeg and ffprobe must already be installed for offline capture.
Report the actual frames and output.

## Authored asset workflow

For a scene requiring authored assets, identify each hero asset, its dimensions,
visible views, source and required detail before choosing a method. Use the
active Blender workflow for close-up organic or hard-surface forms when needed;
use procedural architecture and modular instancing for repeated structures.
When Blender modeling is active, the export also supplies
`cinematic/blender/atlas_asset_pipeline.py`; inspect its `--help` and use it on
an actually authored `.blend` with attribution and licensing. Load its manifest
through `asset-library.mjs` or `asset-studio.html`, verify the GLBs in the target renderer and inspect
close and wide views. An absent source, Blender executable, texture, license,
asset or failed validation is an open issue, never evidence of completion.
UVs, baking, retopology, sculpting and photogrammetry require actual source
work and inspection; do not claim them merely because the pipeline exists.
For an authored high and low mesh, `blender/atlas_normal_bake.py --help`
describes the Cycles tangent-normal, albedo and AO bake and its output.
`blender/atlas_modeling.py --help` exposes subdivision, bevel, remeshing,
QuadriFlow, UV unwrapping and Geometry Nodes scattering on an actual source.
For calibrated local photographs, read `blender/photogrammetry.md` before using
`atlas_photogrammetry.py`; it needs OpenCV, NumPy and SciPy. Two-view pose estimation
requires known intrinsics and a physical baseline. Verify the reconstructed
mesh and its scale before using it.
Use `world-dressing.mjs` with a manifest catalog and terrain sampler to test
walkways, obstacles, slopes and collisions; inspect the resulting composition.
For suitable outdoor scenes, `forest.mjs` builds seeded layered foliage cards;
`river-bank.mjs` places the supplied textured GLB rocks along sampled banks.
The rock generator is `blender/atlas_river_rocks.py`. Review cutout silhouettes,
placement and the measured render triangle count from the requested camera.
For existing UV-mapped meshes, `blender/atlas_pbr_materials.py --help` describes
the procedural wood and metal image materials. Inspect them on the actual
asset; this tool does not unwrap geometry or produce arbitrary materials.
Choose LODs and decimation against visible quality and measured budgets.


