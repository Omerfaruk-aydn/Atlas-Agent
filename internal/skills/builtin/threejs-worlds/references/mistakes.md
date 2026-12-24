# Mistakes to avoid (three r187)

## Outdated APIs models still write

| Wrong (old) | Right (r187) |
|---|---|
| `build/three.js`, `three.min.js`, global `THREE` | ES modules with an importmap (removed r161) |
| `renderer.outputEncoding`, `sRGBEncoding` | `outputColorSpace`, `SRGBColorSpace` |
| `texture.encoding` | `texture.colorSpace` |
| `PCFSoftShadowMap` | `PCFShadowMap` with `shadow.radius` (r182) |
| `THREE.Clock` | `THREE.Timer` + `timer.update()` (r183) |
| `RGBELoader` | `HDRLoader` (r180) |
| `GammaCorrectionShader` pass | `OutputPass` |
| `material.envMapIntensity` for `scene.environment` | `scene.environmentIntensity` |
| `ColorManagement.fromWorkingColorSpace` | `workingToColorSpace` (r177) |
| manual `requestAnimationFrame` loop plus another loop | one `renderer.setAnimationLoop` |
| WebGPU `PostProcessing` | `RenderPipeline` (r183) |
| `three@latest`, mixed CDNs | exact version on one CDN |

`Sky` lost its legacy gamma (r183) and the `up` uniform (r186). From r188,
ambient and hemisphere lights add specular, so lower them when an environment
map is present.

## Looks bad

1. Flat ambient light plus a white directional and no environment map: matte
   plastic, no form.
2. Gamma or colour-space errors: canvas texture left in `NoColorSpace`, hand
   gamma, missing `OutputPass`, tone mapping twice.
3. No tone mapping: highlights clip to white.
4. Pure primaries and rainbow `Math.random() * 0xffffff` colours.
5. Uniform random heights on a perfect grid, no setbacks, no bevels.
6. Default +-5 shadow frustum (no shadows or blocky ones), shadow acne,
   `castShadow` on every tiny instance.
7. Fog colour different from the horizon (a visible band), or fog `far`
   shorter than the camera distance (everything grey).
8. Night as "everything darker": no emissive, no bloom, no exposure lift; or
   bloom threshold 0 so the whole frame glows.
9. `setColorAt` after the first render, or `vertexColors: true` with no colour
   attribute: black or white instances.
10. `metalness: 1` without an environment map: black.
11. Growth scenes: every part of a not-yet-built object (walls, roof, base,
    windows, each in its own InstancedMesh) must have a zero-scale matrix or
    be outside `mesh.count`. A roof or base left at full scale shows as flat
    tiles on empty land at t=0. The start state is a screenshot of its own.
12. Windows stretched with height, or the same window pattern on every building.
13. Camera: fov 75 at street level, straight top-down, target at the origin
    when the scene is offset, `near: 0.01` with `far: 100000` (z-fighting).
14. Thousands of separate meshes, a material per object, raw
    `devicePixelRatio` on a 3x phone.
15. Unseeded randomness and wall-clock animation: screenshots cannot be
    reproduced and "same seed, same world" is false.
16. Detail only on the hero object while ground, sky and background stay
    empty or flat.

## Named-effect failures (the reference reels)

17. Asking for "realistic" or "polished" instead of naming the effect and its
    placement. Name the surface: "displacement cracks on the cliff behind the
    falls", not "better rocks".
18. Applying an effect everywhere. Displacement belongs on the cliff mesh, not
    on window quads; moss belongs on up-facing ledges and crevices, not as a
    green tint over the whole rock; bloom belongs on emitters, not the frame.
19. Flat 2D brick/tile via `ctx.fillRect` with no normal or roughness map.
    Tile colour variation and mortar width need per-tile tone and recessed
    joints, not one repeated rectangle.
20. Alpha foliage using `transparent: true` cards without `alphaTest`: leaves
    sort wrong, halos appear and shadows vanish. Use `alphaTest` 0.4-0.5,
    `DoubleSide`, and crossed cards.
21. Displaced geometry without recomputing normals (lighting reads flat) or on
    a low-segment plane (silhouette stays a flat card).
22. Interior mapping on a plain emissive quad: windows become flat yellow
    rectangles instead of parallax rooms; make sure the shader is attached to
    the glass mesh and tone-mapped once.
23. Planar water that renders itself, lacks the clipping plane, forgets to
    copy the camera projection, or is covered by a second opaque plane.
24. Caustics, bioluminescence or volumetric cones drawn as uniform full-frame
    overlays. They are additive local effects with animation and falloff.
25. Mist particles updated on the CPU every frame, or opaque white point
    sprites; use a seeded GPU shader drift with soft round sprites.
26. Cloud-shadow planes placed above tree height (they darken the scene like
    smoke) or rendered without depth testing. Keep them just above ground.
27. Foam wake not attached to the mover, or ripples missing at boulders, fall
    bases and fountain jets; water interaction must be visible in the
    close-up.
28. Custom `ShaderMaterial` lighting/colour mismatch: including
    `tonemapping_fragment`/`colorspace_fragment` is correct (they become no-ops
    while rendering to a render target and apply exactly once on the final
    OutputPass or direct screen render). Do not hand-apply gamma twice.
29. Procedural normal maps with the Y channel flipped: canvas y points down
    while `flipY=true` maps it to -v, so OpenGL +Y is `+dy`, not `-dy`.
    Inverted normals make bricks/cracks look pressed in under vertical light.
30. Non-periodic noise on repeating textures: `fbm(u*6, v*6)` is not wrap-exact
    and leaves visible tile seams. Use a periodic lattice (`fbm2Periodic`) for
    canvas surfaces; keep 3D noise for geometry displacement.
31. One `THREE.Mesh` per tree branch and a fresh canvas texture per tree: a
    tree line explodes the draw-call budget. Merge branches with
    `mergeGeometries` and draw leaf cards with one `InstancedMesh`.
32. Rectangular water/cloud/caustics planes with hard borders (a black box pond
    or a square cloud shadow on grass). Use `ellipse: true` + `edgeFade` on
    ponds/caustics/bioluminescence and the cloud-shadow edge fade; make water
    translucent enough for shallow sand/caustics to read through.
33. Animated effects that never receive the simulation clock: the tag check
    passes but the flow/ripples/mist are frozen. Call every effect's
    `update(t)` (or set its `uTime` uniform) from `setState({ t })`/`?t=` and
    capture two times to prove motion.
34. Distant lit windows as individual emissive quads or strong emissive maps on
    skyline boxes whose silhouettes disappear in haze: bloom turns them into
    white cards floating in the sky. Keep tower bodies readable against the
    sky, keep window emissive low (`emissiveIntensity` <= 1, no bloom on far
    buildings), and raise the bloom threshold so only nearby lamps/neon bloom.
35. Bright concentric ripple rings pasted flat on wet ground: they read as
    painted target decals, not water. Use soft low-alpha rings (`opacity`
    0.2-0.35, deformed radius), or perturb the water normal/reflection instead;
    never put 4 obvious circles on the hero puddle.
36. Huge uninterrupted wall/road planes with one repeating texture and no
    trims, stains, pipes, panels, posters, kerbs or openings at eye level. Break
    every wall the camera sees into a composition (base, panels, trim, inset
    windows/doors, a few signs) instead of a single textured box.
37. Flat crossed-plane foliage for bamboo, reeds or potted plants: use several
    arched cards with dense leaf alpha, or thin tapered culms with leaf
    clusters; a single sparse billboard reads as green paper.
38. 10+ point/spot lights in a small scene: overlapping light pools flatten the
    contrast and explode shader cost. Keep a key directional + hemisphere/fill
    + 2-3 practical lights; carry the rest with emissive surfaces and contact
    shadows.
39. Raising the QA `budget` to fit unmerged scene meshes (for example 700+
    draw calls). The hook hard-caps the budget; merge static meshes per
    material, instance repeated props, and share materials instead.
40. Loading/splash overlay or a big title card left over the canvas during QA
    and screenshots: `window.__atlas3d.ready` and the `overlay_cleared` check
    refuse this. Remove the overlay once the first frame is drawn and wait for
    `ready` before capturing. (This includes unrequested HUD/title cards:
    do not add them unless the request asks for UI.)
41. Tautological project checks (`sameSeedSameWorld: () => mulberry32(417)() ===
    mulberry32(417)()`) and tag checks that skip the camera frustum: they
    prove nothing about the rendered world. Hash the built scene from two
    seeded builds and test tagged objects against `THREE.Frustum` with the
    live camera.
42. Camera presets that frame a wall or the back of the scene: after adding a
    view, take its screenshot and confirm it shows the named hero subject, not
    dependency-free empty space.
43. QA that only passes on the author's wide monitor: verify the report at
    1280x760 too; named elements must fit the hero frustum and the draw-call
    budget must hold in every view (keep ~10% headroom below your own budget).
44. Vertex-patched materials whose shadows stay still (wind-blown foliage,
    flags, waves): give the mesh a `customDepthMaterial` with the same
    `onBeforeCompile` patch. Patches with different code also need their own
    `customProgramCacheKey`.
45. `pow(x, y)` on a possibly negative/zero `x`, `normalize(vec3(0))` or
    `sqrt(negative)`: under HalfFloat bloom one NaN pixel blacks out the
    whole frame. Square with `x * x`, clamp with `max(1e-4, x)`, add
    `vec3(1e-5)` before normalising.
46. `MeshPhysicalMaterial` transmission on repeated windows/glass props: every
    transmissive material triggers an extra full opaque scene render. Use one
    or two hero panes with transmission, and cheap glossy transparent
    materials elsewhere.
47. `EffectComposer(renderer)` assumed to inherit canvas antialiasing: its
    buffers are not multisampled. Pass a `HalfFloatType` target with
    `samples: 4` (and test 4x MSAA cost in headless before relying on it).
48. Double tone mapping or double AO: `OutputPass` + renderer tone mapping is
    one transform (no GammaCorrectionShader); never stack vertex AO, `aoMap`
    and a full-strength AO pass on the same surfaces.
49. Dark moody HDRI for a hero metal/glass close-up: metal reflects a dark
    room and reads as black. Use a bright studio-like environment for
    reflections, keep the mood in the visible backdrop and lights, and strip
    the HDRI's own sun so it does not act as a second unshadowed sun.
50. Relying on "all checks passed" without looking at a capture: state checks
    prove behaviour, not composition. Open the page, inspect every required
    view, and compare with the reference before finishing.
51. Over-wide FOV or default camera position so a hero looks toy-like or the
    scene is cramped: use a normal lens (about 35-55 mm equivalent), derive
    distance from the subject's real size, and keep near/far tight.
52. Shadow camera fitted to the whole world or left at defaults: fit it to
    visible casters/receivers, scale `normalBias` to world size, snap the
    shadow centre to texels on pans, and freeze maps for static scenery so
    edges do not crawl or wash out.

## Blank or black canvas triage (in this order)

Canvas in the DOM and sized by CSS; drawing buffer vs pixel ratio; WebGL
context created (headless Chrome needs SwiftShader); exactly one render loop;
camera aspect, near and far; objects actually in the frustum; materials visible
(`side`, `opacity`, `visible`); lights for lit materials; background not the
same colour as the objects; resize handler; overlays covering the canvas;
composer output reaching the screen. The QA hook's `nonblank`, `in_view`,
`lighting`, `viewport_fit` and `console_errors` checks cover most of this list.

Narrow windows: a fixed-width control panel covers most of a phone-width
scene. Below about 600px, collapse the panel (a toggle button, or a bottom
sheet at most 40 percent of the height) and keep the resize handler updating
`camera.aspect`, `updateProjectionMatrix()` and `renderer.setSize` together.
