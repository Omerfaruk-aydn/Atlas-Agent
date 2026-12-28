# Cinematic scene pipeline

This guide describes the first vertical slice and the proposed path to a
repeatable cinematic scene workflow. It is a development plan, not a claim
that every stage or quality gate is implemented.

[Back to the README](../../README.md) · [All guides](README.md)

## Workflow and boundaries

The intended workflow is: brief → measured scene and asset manifest → look
development → wide, detail and motion shots → independent visual inspection →
at most three targeted corrections, keeping the best version → delivery. The
optical lens scene is a reference example, not a requirement for other work.
The human or reviewing agent must actually inspect the captures; a passing
technical report alone does not establish photographic or artistic quality.

Go owns distribution of the built-in skill and its assets. The skill guides
the model through the workflow. The Three.js runtime owns rendering, camera
and resource lifecycle; the project owns scene art and assets. Browser-side
measurement and visual review remain independent of the scene's own claims.

## V1: working vertical slice

The V1 implementation includes a reusable Three.js runtime, project-local
export, a reference scene and browser QA integration. The specific end-to-end
result must be verified in the target browser; source presence is not a
successful visual test. Camera pose and fixed frame time have automated unit
coverage. Film quality here denotes a larger rendering budget and fixed-time
sampling, not an offline path tracer or a guarantee of film quality.

The built-in runtime is at
`internal/skills/builtin/threejs-worlds/assets/cinematic/runtime.mjs`. Export
the built-in asset tree with `skill_manage` using
`{"action":"export-cinematic","scope":"project","name":"threejs-worlds","dest":"cinematic"}`.
The destination must be a new project-relative directory and the write is
subject to the permission service. The example's import map uses the bundled
Three.js 0.187.0; other projects should use the same release for `three` and
`three/addons/`.

The exported example includes `capture.mjs`: run it from the project root
with Node, `playwright-core`, Chrome, FFmpeg with libx264 and zscale, and
FFprobe available. `node cinematic/capture.mjs --out captures --expect-motion`
creates a new output directory with `cinematic.mp4`, `report.json`, wide,
detail and sampled PNGs. Add `--sequence` to retain every PNG frame. Optional
`--width` and `--height` must be even; `--timeout-ms` bounds the run. Use
`CHROME_PATH`, `FFMPEG_PATH` and `FFPROBE_PATH` if the executables are not in
their expected locations. Browser requests are restricted to the local server;
place required assets locally. The capture tool requires integer fps from 1
to 120 and an integral duration × fps, with at most 18,000 frames.

For a project-authored page, pass `--root . --scene scene/index.html` to
serve that page and local assets. It must expose `window.__cinematic` with
`duration` and `fps`, and `window.__atlas3d.ready` and
`setState({view,t,pass})`, including `wide`, `detail` and (for video)
`motion` views. A separate `--compare --out comparison` run captures
clay/material/final PNGs and a report instead of video; it additionally
requires `window.__cinematicCompare.status()` returning
`{pass,seed,time,view,camera,geometry}`. Seed, time, camera and geometry
metadata must remain identical and the captures must be visibly distinct.
These checks are evidence for review, not a substitute for inspecting the
frames and motion.

```js
import { createCinematicScene } from './cinematic/runtime.mjs';

const world = await createCinematicScene({
  canvas: document.querySelector('canvas'),
  quality: 'cinematic', // preview, cinematic, or film
  width: 1280, height: 720, seed: 1, duration: 8, fps: 24,
  shots: { product: [
    { time: 0, position: [6, 3, 8], target: [0, 1, 0], fov: 45 },
    { time: 8, position: [4, 2, 5], target: [0, 1, 0], fov: 35, easing: 'smooth' },
  ] },
  onFrame(time, { scene }) { /* update project animation from time */ },
});
// Add project-owned meshes to world.scene; create PBR materials with
// world.material(options), or await world.loadGLB(url)/world.loadHDRI(url).
world.setShot('product');
world.renderAt(0);
world.sampleFrame(24); // exactly 24 / fps seconds, clamped to duration
// When finished: world.dispose();
```

Each named shot has ordered keyframes in seconds with position, target and
vertical FOV in degrees. The destination keyframe controls interpolation:
`linear` (default), `smooth`, `hold`, or `cut: true` for a hard cut at its
time. Invalid times, vectors and lenses are rejected. `initialShot` selects
the initial name; otherwise `wide` or the first named shot is used. Omitted
shots retain the compatible wide/detail/motion defaults.

`renderAt(seconds)` invokes the synchronous `onFrame` callback with clamped
time, positions the selected camera and renders one frame. Scene animation
must be driven by that callback; the runtime does not advance arbitrary
objects. `status()` reports rendered time, shot, render count and tracked
GLB/HDRI loads and errors. Browser QA also checks these tracked loads; assets
loaded through other APIs must be checked by the project. `seed`
is exposed to scene code and does not by itself seed random generation. The
runtime sets sRGB output, AgX tone mapping, a key and fill, and a drawing
buffer pixel budget. `resize(width, height)` updates the camera and buffer;
the application owns resize event handling. Dimensions must be between 1 and
16,384 pixels and fps must be greater than zero and at most 240. Loading requires the assets to be
available to the browser and subject to its normal cross-origin rules.

V1 acceptance: export into a clean project, load the example with pinned
imports, exercise all three shots and compare repeated fixed-time captures;
check renderer and browser errors independently; inspect a wide and detail
capture plus actual motion; report what was run and preserve the best of no
more than three corrections. Risks include GPU/browser differences, external
asset availability, and technically passing yet visually weak output.

## V2: asset and material discipline

Planned: a licensed asset inventory recording origin, licence and attribution;
physical scale and PBR texture-role checks; and three reference scenes
covering product, interior and exterior. Acceptance: each scene has a complete
asset manifest, metre-scale dimensions, documented material colour/data maps,
and reviewed wide/detail captures with no missing assets. Risks: licence
changes, scale ambiguity and PBR checks that cannot judge artistic realism.

## V3: cinematic sequence

The capture tool now checks encoded frame rate and BT.709 colour metadata.
Planned: multi-shot editorial sequencing, camera collision checks and more
complete temporal consistency checks. Acceptance: a
sequence renders reproducibly at declared resolution, colour settings and
fps; camera paths pass collision checks; frame count and encoded metadata are
verified and the moving result is reviewed. Risks: codec/colour differences,
temporal flicker and false positives on intentional camera intersections.

## V4: regression and final rendering

Planned: ten representative regression scenes, blind human comparisons,
documented hardware profiles and an optional Blender final-render path.
Acceptance: all ten have versioned inputs and captures, results include
performance and visual review on declared profiles, and Blender output records
its scene, renderer and settings. Risks: unstable GPU comparisons, reviewer
bias, and a Blender result drifting from the real-time scene.
