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
