---
name: cinematic-lighting
description: Design and verify physically motivated 3D lighting, HDR, exposure and camera rendering.
---

# Cinematic lighting

Use for lighting, shadows, exposure, lens and cinematic look in a 3D scene.
Do not apply to CSS box shadows, a 2D UI theme or image-only typography. Pair
with `threejs-worlds` for browser scenes or `blender-modeling` for Blender.

Diagnose subject readability, motivated key/fill/rim, environment reflections,
shadow direction, contact and luminance range before post effects. Set a
single physical scale and exposure baseline; use an HDR environment when
appropriate. Separate direct illumination from emissive appearance: an
emissive surface alone is not automatically global illumination. Use actual
GI or a documented approximation and label the difference. AO is local
contact shading, not a replacement for GI; keep it subtle and avoid doubling.
GTAO is a separate pass with its own performance cost, not a GI solution.

For Three.js, treat colour textures as sRGB and normal/roughness data as
non-colour; keep lighting and effects linear, then perform tone mapping and
output conversion exactly once. Render shadows with a fitted frustum and
appropriate bias; inspect acne, peter-panning and moving edges. Add restrained
bloom only to bright accents and compare with bloom disabled. Choose lens,
camera target and depth of field from composition, not as a substitute for
geometry; keep the subject legible.

When the exported cinematic package is appropriate, `hdr.mjs` offers
`createHDRPipeline(renderer, {quality, threshold, knee, strength, exposure})`.
It returns `render(scene,camera)`, `resize(width,height)`,
`setEnabled(boolean)` and `dispose()`; attach it through
`runtime.setRenderPipeline(pipeline)` and detach with `null`. Check the actual
target device, linear HDR output and colour conversion; this bloom pipeline
does not supply GI, AO or velocity-based motion blur.

Acceptance: compare clay, material and final at the same camera, seed and
time, inspect a separate motion sequence for flicker, examine highlight and
shadow detail at delivery exposure, and report actual render settings,
performance and any missing GI, reflections or tests. Avoid fake claims that
a raster effect provides physically correct global illumination.

Optional screen-space sun shafts in the HDR pipeline use
`sunShafts: {position: new THREE.Vector3(x,y,z), intensity: .2, color:
0xffd7a0, density: .85}`. Change them with `pipeline.setSunShafts(options)` or
disable with `pipeline.setSunShafts(null)`. This radial depth-mask approximation
is composited in linear HDR before tone mapping; it is not volumetric ray
marching. It requires an unobstructed visible sun and clear sky depth: opaque
geometry or a sky dome at the sun pixel blocks it. Screen-space information
cannot represent off-screen occluders. Compare enabled and disabled renders at
the same camera and inspect occlusion and performance before claiming success.

Screen-space motion blur based on a depth/velocity buffer has disocclusion and
moving-object limitations; verify the source of velocity and inspect motion,
especially independently moving objects. Do not call an image smear accurate
motion blur.

Technical references: https://threejs.org/manual/pages/color-management.html,
https://github.com/mrdoob/three.js/blob/r187/examples/jsm/postprocessing/GTAOPass.js and
https://developer.nvidia.com/gpugems/gpugems3/part-ii-light-and-shadows/chapter-13-volumetric-light-scattering-post-process and
https://developer.nvidia.com/gpugems/gpugems3/part-iv-image-effects/chapter-27-motion-blur-post-processing-effect
