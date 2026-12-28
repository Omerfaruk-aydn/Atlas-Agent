# Reusable surfaces and water

`createSurfaceTextures(THREE, {kind, seed, size, repeats})` generates periodic
albedo, normal, roughness and wetness textures from one seeded height field.
Choose `stone`, `metal`, `wood`, or `wet-pavement`. Assign `map`, `normalMap`,
and `roughnessMap` to a standard or physical material. `wetnessMap` is a
single-channel data mask for custom material shading. `repeats` controls the
number of joints in the texture; use texture.repeat and geometry UVs to set
the physical tile scale. Avoid obvious repetitions by varying UV offsets,
rotating pieces, and using distinct seeds. Dispose the returned textures.

`createWater(THREE, {width, height, quality})` returns `{mesh, update, dispose}`.
Add the horizontal mesh to the scene and call `update(renderer, scene, camera,
time)` before each rendered frame. Reflection uses the local Three.js Reflector
with an obliquely clipped mirrored camera, animated wave distortion and Fresnel.
Low/medium/high use 256/512/1024-pixel render targets; low updates reflection on
alternate frames to reduce software-rendering cost. Hide water during clay or
other passes where the reflection is unwanted. Dispose it with the scene.
Rendering tests are still required: a passing data test does not prove that
the reflection, wetness or tile scale looks correct in the target shot.
