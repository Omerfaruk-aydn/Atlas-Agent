---
name: environment-art
description: Build and review 3D terrain, vegetation, water, weather and environmental composition.
---

# Environment art

Use for 3D terrain, vegetation, water, weather, landscape or world dressing;
do not load for a CSS background or 2D website decoration. Pair with
`threejs-worlds` or `blender-modeling` as appropriate.

Diagnose foreground, hero and horizon layers, elevation, scale, sightlines,
waterline and asset contact. Block terrain and composition before scattering.
Place objects with a seeded distribution, masks and density tied to slope,
water and paths; instance repeated meshes and vary rotation, scale and colour.
Avoid evenly spaced trees, identical silhouettes, floating roots, flat crossed
cards close to camera, repeating texture grids and fog hiding absent geometry.

The exported `cinematic/terrain.mjs` provides `createTerrain(THREE,
{seed,width,depth,resolution,erosionIterations,riverWidth})`, returning
`{mesh,sample(x,z),riverAt(z),stats,dispose()}`. Coordinates are metres,
Y-up, and the waterline is y=0; `sample` follows the rendered triangles and
returns height, interpolated normal, slope and moisture. Use the same sample
for foundations and vegetation contact. `riverAt(z)` gives the meandering
river centre. The grid uses multiscale noise, closed-boundary water/sediment
transport and a carved channel; it is a controllable approximation, not a
validated watershed simulation. Resolution and iterations are bounded; test
cost, shoreline continuity and composition at the intended camera.

If the exported cinematic package includes `vegetation.mjs`,
`createVegetation(THREE, {seed, trees, reeds, terrain, mask, quality})` returns
`{group, update(time), dispose, stats}`. Supply position arrays and optional
height/mask functions; advance wind with deterministic time and verify roots
stay planted. `createSurfaceTextures(THREE, options)` supplies material maps;
`createWater(THREE, {width, height, quality})` returns `{mesh, update,
dispose}`. Use reflection/water only when appropriate and check its viewport,
occlusion and performance. Rain needs a coherent wetness, impact and surface
plan; particles alone do not make a wet scene. Wetness modifies surface
reflection and roughness; it does not turn a dielectric into a metal. Layer
large-scale branch bending and finer leaf movement with distinct frequencies;
keep both driven by deterministic time. Water caustics are focused light,
particularly visible on shallow receivers, not generic bright rings.

Acceptance: inspect a wide and close view at identical seed and time, verify
ground/water contacts and required landscape elements, compare at least two
motion times for wind or rain, check transparency sorting and reflection
artifacts, and report measured draw calls, triangles and actual visual review.

References: https://google.github.io/filament/main/materials.html and
https://developer.nvidia.com/gpugems/gpugems3/part-iii-rendering/chapter-16-vegetation-procedural-animation-and-shading-crysis
and https://developer.nvidia.com/gpugems/gpugems/part-i-natural-effects/chapter-2-rendering-water-caustics
and https://hgpu.org/?p=2256 and https://threejs.org/docs/pages/BufferGeometry.html
