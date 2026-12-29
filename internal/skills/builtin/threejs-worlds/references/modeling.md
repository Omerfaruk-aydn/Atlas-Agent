# Detailed procedural models: generator-grade quality from code

The goal is a model that holds up in a close-up from every side, like the
output of a dedicated 3D model generator: correct proportions, rich but
purposeful detail, believable materials and no geometric errors. For hero
vehicles, SUVs, characters, organic forms, or film/game-grade physics builds,
follow `references/aaa-pipeline.md` first (Dual-Channel Blender/GLB gate,
modular ES files with no artificial line limit, separate-panel fallback, and
mandatory Clay-pass review via the `visual-qa` subagent). Write the
small builders, surface helpers, studio setup, camera views and model checks
yourself from section 4-6; each is 10-30 lines on top of three r187 geometry
classes.

## 1. The pipeline (do every step; do not jump to detail)

1. **Identify and decompose.** Name the object, its era/style and function.
   Write a part tree three levels deep before code:
   - primary forms (3-8): the masses that define the silhouette;
   - secondary forms (10-40): joints, trims, panels, handles, rims, vents,
     lids, feet, seams that explain how it is built and used;
   - tertiary detail (texture level): grain, brushing, wear, fasteners, text,
     knurling, stitching, tiny bevel highlights.
   A hero model has all three levels; a background model may stop at secondary.
2. **Measure.** Real dimensions for every primary and secondary part (table in
   section 3). Write the plan as data (section 2); proportions are checked
   against it.
3. **Block out** primary forms only, with the studio and the six views. Fix the
   silhouette and proportions now: from front, side and top, does it read as
   the object with no materials (temporarily set every material grey)?
4. **Refine primary forms:** replace boxes by bevelled boxes, profiles by
   lathes with fillets, flat outlines by extrusions with bevel, straight
   members by tubes along curves. Curved surfaces get enough segments that no
   facet shows in the close-up (lathe 64-128 around for hero objects, tube 12-24
   radial).
5. **Add secondary forms** relative to their parents' anchors: every joint has
   a visible mechanism (ring, hinge, bolt head), every opening has a lip or a
   frame, every edge that meets another part has a gap, trim or seam. Prefer a
   few meaningful details over scattered noise.
6. **Tertiary detail through surfaces, not triangles:** `surface(kind, seed)`
   gives albedo variation, roughness variation and a normal map (stone, metal,
   brushed, wood, fabric, plastic, concrete; implementation as in
   `references/effects.md` section 2). Small repeated hardware
   (bolts, vents, slats) goes through `array()` as one merged geometry.
7. **Materials** from `material(preset, textures)` roles (paint clearcoat,
   metal, brushed, chrome, rubber, plastic, ceramic, glass transmission, wood,
   fabric sheen, stone, concrete, emissive), one material object per role
   (never share a material that you then switch to `vertexColors`). Contrast
   roughness and metalness between neighbouring parts, not hue alone.
8. **Light and present** with `studio()` (baked PMREM environment, key, fill,
   rim, floor with contact shadows) for a single model, or the scene's lights
   for a world. AgX or ACES tone mapping.
9. **Verify** (section 6), critique, fix, recapture. At least one full
   improvement round after the first complete version.

## 2. Plan as data

```js
const plan = {
  name: 'desk lamp', style: 'mid-century, enamel and brass', size: [0.30, 0.50, 0.25],
  parts: [
    { id: 'base', level: 1, build: 'lathe', dims: { r: 0.11, h: 0.05 }, material: 'enamel', anchor: 'ground' },
    { id: 'collar', level: 2, parent: 'base', build: 'lathe', dims: { r: 0.018, h: 0.03 }, material: 'brass', anchor: 'top' },
    { id: 'lower-arm', level: 1, parent: 'collar', build: 'tube', dims: { len: 0.28, r: 0.007 }, material: 'brass' },
    // ... every part, with parent and anchor
  ],
};
```

Build from the plan, then assert the model's size against `plan.size`
(`modelChecks(model, { expectSize: plan.size })`, section 6).

## 3. Real proportions (meters)

| Thing | Size |
|---|---|
| Storey / floor height | 3.0-3.4 (ground floor 4-4.5) |
| Window bay | 1.2-1.8 wide, bay spacing 3.0-3.4 |
| Door | 0.9-1.0 x 2.1 |
| Person | 1.6-1.85 tall, 0.45 shoulders, head 1/7.5 of height |
| Car | 4.2-4.8 x 1.8 x 1.45; wheel diameter 0.65; wheelbase 2.6-2.9 |
| Bus / truck | 12 x 2.55 x 3.2 / 8 x 2.5 x 3.5 |
| Bicycle | 1.75 long, wheel 0.7 |
| Lane / sidewalk | 3.2-3.6 / 2-4; curb 0.15 high |
| Street lamp | 6-9 tall, every 25-35 m |
| Tree | 6-12 tall, crown 4-8; trunk 0.3-0.6 |
| House | 8-12 x 8-10 footprint, 2 storeys, roof pitch 30-45 degrees |
| Table / chair seat / desk lamp | 0.75 / 0.45 / 0.4-0.55 high |
| Mug / bottle / phone | 0.095 high, 0.08 wide / 0.25-0.3 / 0.15 x 0.07 x 0.008 |
| Sword / spear | 0.9-1.1 / 2-2.5 |
| Spaceship fighter / shuttle | 10-20 / 30-40 long |

Place a known object next to the subject in one verification view when scale
is in doubt.

## 4. Builders (small helpers you write)

| Need | Helper to write |
|---|---|
| Any box larger than a few cm | `bevelBox(w, h, d, bevel)` -> `RoundedBoxGeometry(w, h, d, 2, bevel)` (bevel 1-5 percent of the smallest side) or a bevelled extrude |
| Rotational part (base, bottle, wheel hub, column, dome, lamp shade) | `lathe([[r, y], ...], segments, fillet)` -> `LatheGeometry` with a smooth profile, 64-128 segments for hero parts, smoothed fillet points |
| Flat outline with thickness (panel, fin, sign, roof, blade) | `panel(points, depth, bevel)` -> `ExtrudeGeometry` with `bevelEnabled: true`; `roundedRect(w, h, r)` builds the outline shape |
| Tube, cable, rail, handle, pipe, frame | `tube(points, radius)` -> `TubeGeometry(new CatmullRomCurve3(points), 24-48, radius, 12-24)` |
| Ring, tyre, rim, gasket | `ring(radius, tubeRadius)` -> `TorusGeometry` (or lathe profile for a tyre cross-section) |
| Repeated small parts (bolts, slats, vents, keys) | `array(geometry, { count, step, axis })` -> merged copies (`mergeGeometries`) or `InstancedMesh` |
| Same-material parts into one draw call | `merge([...geometries])` with `mergeGeometries` from `three/addons/utils/BufferGeometryUtils.js` |
| Texture that must not stretch | `boxUV(geometry, metersPerTile)`: rewrite `uv` from vertex positions projected per face normal, divided by `metersPerTile` |
| Grounding without post-processing | `bakeAO(geometry)`: per-vertex darkening toward `min.y` / crevices in a `color` attribute; use a cloned `vertexColors` material |

Shape language: hard-surface objects get consistent bevel sizes (small on
small parts), chamfers where parts meet, and panel gaps of 1-3 mm; organic
objects get flowing lathe or tube profiles with tapered ends; architecture
gets base/body/crown with setbacks and ledges.

## 5. Surfaces and materials

- `surface(kind, seed, { color, repeat, roughness, bump })` returns
  `{ map, roughnessMap, normalMap }` (seeded canvas + Sobel normal as in
  `references/effects.md` section 2); spread it into the material:
  `material('brushed', { ...surface('brushed', 7, { color: 0xc9a46a }) })`.
- Presets: paint (clearcoat), metal, brushed, chrome, rubber, plastic,
  ceramic, glass (transmission), tinted glass, wood, fabric (sheen), stone,
  concrete, emissive. Metals need an environment map.
- Colour variation 8-15 percent, roughness variation +-0.1. Edges slightly
  lighter (wear) on painted metal, slightly darker (dirt) in crevices.
- Text, logos and labels: draw on a canvas, use it as a decal texture on a thin
  panel slightly in front of the surface (2 mm) with `polygonOffset`.

## 6. Verification for models

1. Pass `modelChecks(model, { expectSize: plan.size, minTriangles })` into
   your inline `installAtlas3D({ ..., checks })` (see `references/qa.md`).
   Model checks: every part connected to the ground or another part (nothing
   floating; sample bounding boxes / vertex contact), nothing sunk below the
   ground, no part enclosed by other parts so that it is never seen, no
   degenerate triangles, size within 15 percent of the plan, a minimum
   triangle count for hero detail.
2. `const views = modelViews(model, camera)` computes a `Box3` + sphere of the
   model and frames a set of camera positions/lookAt targets for
   `threeQuarter`, `front`, `side`, `top`, `back`, `closeUp`; in `setState`
   call `views.apply(s.view)`; capture all six views.
   `back` and `closeUp`. Each view is framed automatically from the bounds.
3. Critique every view: silhouette readable, proportions match the plan, all
   three detail levels present on the hero, bevel highlights on edges, no
   facets in the close-up, materials distinguishable, contact shadows ground
   it, no z-fighting, no gaps where parts should meet, no intersections that
   pierce visible surfaces.
4. Fix, recapture the same views, keep the better version.

Detail should suit the requested camera and object: each secondary part
should explain a function, and repeated background models can be instanced.
Report triangle counts; apply a numerical limit only if the brief specifies one.

## 7. Common geometry bugs

- Inward winding: walls vanish from outside. Orbit low and below the horizon;
  `side: DoubleSide` hides the bug, it does not fix it.
- `Math.pow` of a negative base gives NaN and the mesh disappears: clamp first.
- `BoxGeometry` UVs are 0..1 on every face regardless of size: use
  `boxUV` for textured boxes.
- Coplanar faces z-fight: offset 1-2 mm or `polygonOffset`.
- Floating or sunk parts: `ground(model)` shifts the model so `Box3.min.y = 0`;
  add a `model_connected` check.
- A material switched to `vertexColors` that other meshes share turns them
  black or grey (the QA hook reports it).
- Smooth shading across hard edges: split the hard edge into separate parts
  or use a bevel; smooth normals across a 90 degree corner look like a blob.

## 8. Construction sequences

- Each part gets an id, final transform, travel offset and start time, ordered
  by support (foundation, frame, floors, facade, roof).
- A self-building tower reads best with one rising clipping plane
  (`renderer.localClippingEnabled = true`, `material.clippingPlanes`,
  `clipShadows: true`), a cap at the plane height and scaffolding one step
  ahead; or per-instance scale.y with ease-out-back overshoot about 1.05.
- At progress 1 every offset is exactly zero; verify at progress 0, 0.5 and 1.

## 9. External models and generators (only when the user allows)

A configured 3D generation service (for example a Meshy, Tripo or TRELLIS
MCP) or CC0 libraries (Poly Haven, Kenney, Quaternius) can supply a hero
asset. Confirm cost and licence first, record the licence next to the file,
load with `GLTFLoader`, normalise scale and up-axis at one boundary, ground it,
run the same model checks and views, and keep a procedural fallback.
