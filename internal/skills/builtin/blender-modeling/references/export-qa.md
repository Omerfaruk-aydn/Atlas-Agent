# Scene organization, LODs, export and round-trip verification

Companion to `SKILL.md` and the `blender-game-assets` guide for taking a
model from the live Blender session to a delivery file.

## 1. Organize before exporting

- **Units and scale:** check the scene's unit system and a known-length
  feature (door height, wheelbase, product spec) before trusting numbers.
  Changing unit settings alone does not resize geometry. Work in metres for
  games/web (1 unit = 1 m); millimetres for print.
- **Names:** stable, descriptive names survive reimports. Common
  conventions: `SM_` static mesh, `SK_` skeletal mesh, `M_` material,
  `T_Name_BC` / `_N` / `_ORM` / `_E` textures, `LOD0/1/2` suffixes, `.L` /
  `.R` side suffixes. Keep one naming scheme across the file.
- **Pivots/origins:** a door revolves around its hinge, a prop sits at its
  base/contact centre, a character origin between its feet, a modular kit
  shares a snap origin. Test rotating a hinged object before export.
- **Collections/hierarchy:** partition source (high-poly + cutters),
  delivery (low/LODs), collision, bake helpers and reference proxies.
  Exclude helpers/cutters from viewport, render, QA and export. Keep
  logically grouped parts under a parent empty or collection; parent moving
  parts so they carry children.
- **Transforms:** apply rotation and scale (`apply scale`) on static single-
  user meshes before bevel/bake/export. Inspect non-uniform and negative
  scale, linked data, shape keys, constraints and armatures before applying
  (applying transforms can change local coordinates and animation).
- Avoid thousands of tiny separate objects in a runtime scene: merge static
  same-material parts, instance repeats, or keep semantic names only where
  they matter.

## 2. Game/web asset budgets

Starting points (worst active view; document every deliberate overrun):

| Asset role | LOD0 triangles | LOD chain | Texture max | Typical texel density |
|---|---|---|---|---|
| Small prop | 300-2,000 | 50% / 25% / 10% | 1024-2048 | 512 px/m at 2-10 m |
| Furniture / mid prop | 1,000-5,000 | 3 LODs | 2048 | 512-1024 px/m |
| Hero weapon / close-up product | 8,000-20,000 | 3-4 LODs | 2048-4096 | 1024+ px/m |
| Vehicle | 30,000-100,000 | 3-4 LODs | 2048-4096 | 512-1024 px/m |
| Background building / tree | 150-2,000 | impostor/billboard | atlas | lower, shared atlas |

Runtime scene budget (desktop, 1440x900): under ~300 draw calls,
300k-1M triangles depending on target, under ~60 textures, under ~256 MB
texture memory, 1-2 shadow-casting lights. On mobile expect roughly a third
of desktop throughput and halve budgets.

- Spend triangles on silhouette and joints that read; flat panels need one
  quad; remove hidden faces only when they can never become visible.
- Keep flat detail in normal maps and textured trim sheets rather than
  geometry; keep bolts and small hardware if they carry recognisability —
  an automatic size threshold during decimation is the first thing that
  deletes them, so exclude them or lower the threshold (~1.5 mm).
- Texture memory: RGBA8 + mip chain ≈ 5.3 MB at 1024², 21 MB at 2048²,
  85 MB at 4096². Pack ORM only when channels share coordinates and
  resolution.
- Keep collision separate from the visual mesh: simple primitives or
  convex hulls, named by the target convention (`UCX_<Mesh>_00` for Unreal,
  `-colonly` style suffixes elsewhere, or a separate `Collision` collection).

## 3. LODs

- Generate LODs from the delivery LOD0 and keep the source untouched.
  Methods: `planar` for rigid flat panels (preserves sharp/material/UV/
  seam borders, may produce n-gons), `collapse` with ratios (0.5, 0.25,
  0.125) for organic props/scans, `unsubdivide` for regular subdivided
  grids, manual reduction with Shrinkwrap/projection for hero silhouettes.
- Preserve silhouette, UVs and material boundaries; protect small
  recognisability features. Check each level at its planned screen size
  and in motion: look for pivot shifts, popping silhouette, altered
  highlights, texture drift and LOD seams.
- LOD copies are static snapshots; skinned/animated assets need a separate
  LOD workflow that preserves weights, armature and shape keys, tested at
  extreme poses.
- Compare counts and statistics with the baseline after reduction.

## 4. Export presets and verification

- Know the destination's axes, unit scale, up vector, format and clip
  policy before exporting. glTF/GLB: +Y up, metres, separate animation
  clips; FBX: engine-specific axis/scale preset, unit scale, space
  transform only where appropriate; USD/scene interchange for pipelines.
- Export only the delivery scope (named objects/collection), temporarily
  revealing named LODs if the exporter requires it. Read the exporter
  result and check the object list; excluded/hidden collections may be
  omitted.
- For animations: bake constrained motion, choose explicit clip ranges or
  all-actions policy, verify take names, skin/joint counts, rest pose and
  morph targets on reimport; do not apply scale to an animated hierarchy.
- For web: glTF/GLB with Draco/meshopt geometry compression and
  KTX2/WebP textures only when the loader is configured; test the actual
  loader path. Keep file size reasonable for public pages; dense/huge files
  are fine only for local/desktop use.
- **Round-trip check:** re-import the exported file in a disposable scene
  (or a clean process) and compare against the source:
  - overall dimensions, bounds and centre within tolerance;
  - orientation/up-axis, pivot/origin, scale;
  - material names/count and assigned faces, texture references present;
  - active UV set inside 0-1 without degenerate triangles (for unique
    bakes), seam placement;
  - triangle count, LOD chain, required clips and their lengths, joint/
    morph counts;
  - a few sampled animated poses if rigged (rest pose alone can hide
    swapped weights).
- A passing export operation is not verification: inspect the reimported
  file visually in its target lighting and at real camera distance, compare
  with the original from the same camera, and record the files that
  survived export and any known limitations.

## 5. Final checklist

- [ ] Real-world scale, pivot/origin, applied scale, clean hierarchy.
- [ ] Triangle/LOD budgets measured, not guessed; feature-critical small
      parts preserved.
- [ ] UVs unique where baked, no accidental overlap, consistent texel
      density, padding for mips.
- [ ] Normal map convention matches target; colour vs data colourspace
      correct; ORM packing verified.
- [ ] Collision proxy separate and simpler than render mesh.
- [ ] Export scope clean (no cutters, helpers, cameras, lights or unused
      variants in the file).
- [ ] Reimport verified and viewed in target-like lighting; report the
      checks that ran and the numbers.
