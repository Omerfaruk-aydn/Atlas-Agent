# Geometry craft: polygon-first modeling, audits and look-development

Use this together with `references/modeling.md` when a modeled object is
the hero (vehicle, machine, product, statue, building, prop) or when a
procedural mesh looks "assembled from primitives". The rule: polygon
operations are the design model; triangle emission is the last step.

## 1. Craft loop for a hero mesh

1. Define units, frames, real dimensions, bounds, primary profiles,
   topology intent, shell thickness, apertures, material slots and a
   triangle band before writing geometry code.
2. Declare every required contact, support, clearance, reveal, penetration
   and moving envelope as numbers (table or constants).
3. Pick a modeling operation for each visible form: profile extrusion,
   inset, loft along sections, revolve/lathe, sweep along a path,
   solidify, subdivision, bevel, fillet or direct-topology opening. Build
   openings into one closed shell instead of stacking a dark plane on a
   solid.
4. Keep polygons/quads/n-gons through design. Preserve one named mesh per
   semantic part; do not weld unrelated parts or merge material slots yet.
5. Apply operations/modifiers in a deliberate order, then clean within each
   part, repair winding, assign a part-specific smooth angle and emit
   triangles.
6. Run the topology audit, then audit the world assembly for coplanar
   overlap, invalid data and substantial solid clashes (see section 3).
7. Run object-specific semantic checks: support, openings, shell thickness
   samples, clearance at mating parts, moving extremes.
8. Only then merge by material slot for draw-call efficiency, audit again,
   and inspect fixed silhouettes, hidden sides, joints, wireframe, normals
   and grazing light.

## 2. Modeling bar and failure conditions

- Use primitives only for genuinely primitive or hidden structural parts.
- Give every visible manufactured edge a scale-appropriate bevel or fillet
  (hard-surface: about 0.5-3 mm on furniture/props, 1-5% of the smallest
  dimension on machined parts, wider on large architecture). Consistent
  bevel radius across parts made by the same process.
- Build openings through the full wall/shell thickness with jambs, rims
  and recessed interior; never a dark quad overlay.
- Exposed shells have real thickness (paired profiles or solidify); never
  paper-thin rims.
- Drive mating parts from the same datum/constant; a late visual nudge is
  a failed dimension contract. Mating parts may be exact-contact or use a
  named intentional overlap/reveal, not accidental interpenetration.
- Choose continuity at joins: one continuous skin for a continuous
  manufactured/organic form; overlapping layers for shingles, feathers,
  plates; separate articulated parts where motion/clearance requires it.
- A continuous manufactured form is one mesh, not a pile of intersecting
  primitives. Small assembly parts (fasteners, collars, gussets, pads,
  seams) come after the primary form and its joins are correct.
- Failure conditions to reject before delivery: same-facing coplanar
  triangles at visible scale; loose vertices, degenerate faces, open
  solids, non-manifold edges, detached components, zero-length normals or
  inward closed volumes; unrelated solids substantially intersecting;
  unsupported/floating parts; exposed paper-thin shells; visible primitives
  with razor edges; caps sharing smooth normals with sides; UV density
  that changes with segment count; merging material slots before auditing
  named parts; triangle count as the only complexity evidence.

## 3. Topology, shading and defect audits

A compact audit written inline (no helper library needed):

- **Positions/normals:** every position finite; every normal unit length;
  normals not opposed to triangle winding.
- **Faces:** no zero-area/degenerate triangles; no unused/lone vertices or
  duplicates within ~0.02 mm; boundary and non-manifold edges on closed
  solids; consistent winding per shell (signed volume positive); separate
  edge-connected components counted.
- **Coplanar overlap:** same-facing coplanar triangles within ~2 mm / near-
  parallel normals and overlapping area at visible scale are z-fighting
  hazards: offset 1-2 mm or use `polygonOffset`.
- **Solid clashes:** test bounding boxes then triangle intersections or
  ray tests for unrelated parts; allow only named intentional overlaps.
- **Support chains:** every object's lowest vertices sit on its support
  within tolerance (or are intentionally suspended); nothing below ground.
- **Visual:** view in single-sided clay (double-sided clay hides flipped
  faces) from hero + 4 orbit angles and a grazing light; wireframe for thin
  slivers and long triangles.

### Smooth shading and the crease rule

- Default curved surfaces to smooth shading; reserve flat facets for
  genuinely faceted forms (cut gems, flat-sided towers, dressed ashlar).
- The smooth-angle threshold must exceed the dihedral angle between
  neighbouring faces on a curved surface: `360° / sides` around a lathe or
  cylinder; for an 8-sided part that is 45°, so a 34-40° threshold splits
  every longitudinal edge. Keep caps and 90° steps sharp while low-sided
  curved bodies stay smooth.
- **Sagitta:** smooth normals hide facets in shading, never in outline.
  Choose radial segments `n` for radius `r` so chord sagitta
  `r * (1 - cos(pi / n))` stays below about 0.5 px at the closest viewing
  distance (segment table in section 4).
- `BufferGeometry.computeVertexNormals()` averages across shared indexed
  vertices; on non-indexed geometry it yields flat face normals. Keep
  `flatShading = false` on smooth surfaces. Mirroring with negative
  determinant flips winding; transform normals with the inverse-transpose
  (three handles `applyMatrix4` on normals) and verify.

## 4. Detail sizing, joins and budgets

- **Projected pixel footprint:** `footprint ≈ 2 * d * tan(fov/2) / H_px`
  metres per pixel at distance `d` and render height `H_px`.
  - `< 1 px`: sub-pixel shimmer; omit or handle via roughness/normal AA.
  - `1-3 px`: reads as a drawn line; no real form or shadow.
  - `3-10 px`: texture-like relief; reads only if it catches light/casts
    shadow.
  - `> 10 px`: true 3D form that occludes neighbours and casts shadows.
- **Relief that must cast shadows** must exceed the shadow texel world
  size plus bias (for a 2048 map over a 30 m frustum, one texel is about
  15 mm). Tiny grooves belong in normal maps; large ledges belong in
  geometry.
- **Segment allocation by visible radius:** `<= 0.025 m` 10-14 segments;
  `<= 0.1 m` 16-24; `>= 0.15 m` hero-adjacent forms 28-48. Allocate by
  silhouette curvature, not uniformly.
- **Join floors** (metre-scale prop): applied detail proud of host
  >= 0.0008 m; intentional reveal 0.0015-0.006 m; a gap meant to read at
  2 m >= 0.004 m. Flush unrelated faces are forbidden: choose continuous
  mesh, exact contact, safe sink or visible reveal.
- Report both part/mesh count and triangle count; triangles alone hide a
  model made of hundreds of primitives, parts alone hide over-tessellation.

## 5. Procedural architecture grammar

Separate planning from mesh emission:

```text
settings -> mass grammar & depth layers -> exposed-surface graph
-> facade/roof/opening placements -> module registry
-> material-slot mesh writer -> geometries
```

- Settle massing, dominant depth breaks and façade rhythm in single-sided
  clay before ornament. Resolve exposed convex edges once; never decorate
  hidden internal faces.
- Façade bay rhythm is regular (real bay width, storey height, trim
  projection); openings cut through full wall thickness and every backing
  layer; curved walls sweep trims along the host arc, not straight chords.
- Stop string courses, mouldings, friezes and plinths cleanly at openings
  and blank faces.
- Decide carved versus applied relief from structural evidence. Compose
  ornament continuously from stems/axes (scrolls, acanthus, cartouches,
  coffers, rosettes) with rounded sections; do not scatter disconnected
  primitives or trace raw image pixels.
- Size relief depth to viewing pixel footprint and shadow texel width.
- Compile by material slot (one mesh per material) only after named-part
  audits; provide deterministic seeded variants, dual-LOD instances for
  distant buildings, and report module/triangle counts.
- Acceptance: survives silhouette-only clay from hero + 4 angles, raking
  light, close inspection of openings/corners/roof junctions/ornament
  ownership, seed variation without broken bays or floating ornament.

## 6. Look-development: material truth

When the silhouette reads correctly but the render still looks flat:

- **Independent PBR channels:** albedo, roughness, normal/height and AO
  are generated or authored separately; never reuse the albedo as a
  roughness, height, normal or AO map.
- **Scale hierarchy:** describe macro (weathering, large stains), meso
  (plank seams, mortar, panel gaps) and micro (grain, pores, scratches)
  frequency bands with relative scale and strength, relative to the
  object's size. A wood grain is not noise at one frequency; it has
  direction (along the board), knots, end-grain and wear at edges.
- **Local overrides:** place wear, dirt, moss, wetness, soot, rust, chips
  and stains where use/weather puts them: worn lighter edges, darker
  cavities, wet base near water, soot above lamps, moss on up-facing
  surfaces. Keep clean areas between worn ones; do not spread uniform
  noise over the whole surface.
- **Roughness variation** breaks highlights independently of albedo; check
  under grazing light that roughness changes are visible.
- **Geometry for silhouette changes:** if a crack, ridge, bark plate or
  dent changes the outline, model/displace it; do not rely on a normal map
  alone.
- Describe materials in PBR terms ("teal paint roughness 0.45 over wood
  roughness 0.85, peeling on lower panels, worn lighter edges at the
  door"), never just "brown wood" or "dark metal".
- **Three lookdev views:** neutral (broad soft key/fill: honest albedo and
  form), grazing (low-angle hard key: exposes plastic highlights, weak
  normals, uniform roughness, tiling) and reference-match (source camera
  and light). A material that only looks good in the reference light is not
  finished; fix its PBR response first.
- Compare in this order: albedo palette -> value range (dark cavities/bright
  highlights) -> surface response -> locality of wear/stains -> light
  structure (key/fill/rim/contact/exposure) -> material-without-light.

## 7. Blender / external asset handoff

When the `blender` tool or `assets_3d` is available and the hero object is
too complex for pure JS primitives:

- Model hard-surface/hero geometry in Blender with the modeling pipeline
  (references, silhouette gate, bevels, fitted parts, weighted normals),
  export `.glb` with applied transforms, real scale, pivots at contact/
  hinge and clean hierarchy.
- Verify after import: bounds/size against the plan, up-axis/orientation,
  material count, texture roles, triangle count, animation clips; load via
  `GLTFLoader`, normalise scale/up-axis at one boundary, add a simple
  collision proxy separate from the visual mesh, and add LOD variants when
  reused.
- Compress only when loaders are configured (Draco/meshopt/KTX2). Keep a
  procedural fallback if the asset fails to load.
