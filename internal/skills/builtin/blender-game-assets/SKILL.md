---
name: blender-game-assets
description: Build game-ready 3D assets in Blender (props, vehicles, environment pieces, characters' hard-surface parts) with a polygon budget, clean UVs, baked detail, LODs and engine-ready export, checked by the game asset QA.
compatibility: Atlas native tools and the blender tool; a Blender 4.2+ executable. Exports glTF/GLB and FBX for Unity, Unreal and Godot.
metadata:
  provenance: atlas-authored
---

# blender-game-assets

A real-time asset is judged twice: by how it looks in the engine and by
what it costs. A beautiful 2-million-triangle prop with overlapping UVs is
not game-ready. This guide is the method a technical artist follows; the
modelling craft (references, silhouette, surfaces, fitted parts) is the
same as in the blender-modeling guide, whose files under
`atlas://skills/blender-modeling/` and kit functions all apply. The deeper
craft references live there too: `references/hardsurface.md` (bevels,
booleans, subdivision, normals), `references/materials-uv.md` (PBR channels,
ORM, UV/texel density, baking) and `references/export-qa.md` (LODs, budgets,
collision, export presets, round-trip verification).

## Tools

- The `blender` tool (live session): `exec`, `look` (`wire` shows the
  topology a game artist judges), `qa` with `script: game`, `save` with
  `glb`, `checkpoint`/`restore`.
- `.atlas/blender/atlas_bpy_kit.py` as `kit`, and
  `.atlas/blender/atlas_game_qa.py`:
  `--tris 15000 --lods 2 --texture 2048 --texel 512 --max-materials 2`.

## 1. Brief

Write `.atlas/blender/brief.md`: the engine (Unity, Unreal, Godot, web),
the asset's role and camera distance (hero, mid-ground, background), the
triangle budget per LOD, texture size and texel density (for example 512
px/m for props seen at 2-10 m; 1024 for first-person hero props), the
material count, the scale (1 unit = 1 m), pivot (base centre for props,
hinge for doors), and the identity features that must read at play
distance.

Typical LOD0 budgets: small prop 300-2,000 triangles; furniture
1,000-5,000; hero weapon 8,000-20,000; vehicle 30,000-100,000 (mid-range
mobile a third of that). LOD1 about 50%, LOD2 about 25%, LOD3 about 10%.

## 2. High poly, then low poly

1. Model the high-poly with the blender-modeling method (references,
   silhouette, bevels, fitted parts). Detail here is free; it is baked.
2. Build the low-poly over it: the silhouette needs geometry, flat detail
   does not. Spend triangles where the outline curves (wheels, round
   edges in profile), save them on flat panels (one quad), remove faces
   that are never seen (undersides on the ground, insides). Keep
   triangles even; no long slivers.
3. Hard edges: split the UVs on every hard edge (sharp edge = UV seam),
   and give the low-poly smooth shading with weighted normals
   (`kit.weighted_normals`) so large flat faces shade flat.
4. `look` with `wire` in front34 and side: even density, loops follow the
   form, no poles on curved highlights.

## 3. UVs

- Seams where the eye does not go (under, behind, along hard edges).
- Unwrap; then check: no stretch (checker look in `render` mode or the QA
  `uv_stretch`), islands straightened where they are rectangular, one
  texel density across the asset (QA `texel_density`), 4-8 px padding at
  2048, islands packed to use most of the square (QA reports `uv_use`).
- Overlap only on purpose (mirrored halves, repeated bolts) and then
  move the overlapping copies one unit to the right in U so the bake
  ignores them.

## 4. Bake and materials

- Bake normal (and AO, curvature if the material needs them) from high
  to low with a cage or ray distance just large enough; check the normal
  map for waviness and skewed details, fix with more support on the low.
- PBR textures: base colour, roughness, metallic, normal (OpenGL for
  Unity and Godot, DirectX green-flipped for Unreal), AO. One material
  per asset if possible; atlases for kits of props.
- Materials from `kit.material_preset` are a starting point for the look;
  the engine needs image textures, so bake them for the final.

## 5. LODs and collision

- LOD copies named `<Asset>_LOD0`, `_LOD1`, `_LOD2`: Decimate (collapse,
  then planar for flat parts) or hand-reduce, keeping the silhouette and
  the UVs. `look` each from the distance it shows at.
- Collision: a few convex hulls named `UCX_<Asset>_00` (Unreal) or a
  simple separate mesh; never the render mesh.

## 6. Export

- Apply rotation and scale; origin at the pivot; +Y forward for glTF,
  check the engine's axis settings for FBX.
- `save` with `glb` for glTF/GLB; for FBX run
  `bpy.ops.export_scene.fbx(filepath=..., apply_unit_scale=True,
  bake_space_transform=True, use_mesh_modifiers=True)` in an exec.
- Name everything clearly; no lights or cameras in the export.

## 7. QA and finish

`qa` with `script: game` and the brief's numbers must pass after the last
change: budget, UVs, texel density, n-gons, transforms, origin, materials,
LOD chain. Then a `look` in `solid` and `wire` from front34 and the play
distance. The report gives triangles per LOD, texture sizes, texel
density, material count, and the files.
