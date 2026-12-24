# Hard-surface modeling craft

Companion to `SKILL.md` for props, furniture, vehicles and mechanical
parts. Works in the live `blender` tool and in standalone bpy scripts.

## 1. Order of work

1. Establish the dominant shapes from front, side and three-quarter views
   at the intended viewing distance. Record at least one known dimension.
2. Resolve proportions and contact points before cutting panels, adding
   fasteners or ornament.
3. Block out primary forms (lofts, extruded profiles, primitives only for
   hidden structure) and pass the silhouette check in clay.
4. Refine primary forms: bevels, fillets, support loops, weighted normals.
5. Add secondary forms (openings, lids, collars, handles, rails, seams) as
   real geometry fitted to the host surface, not floating overlays.
6. Add tertiary detail through materials (normal/roughness maps, decals,
   trim sheets) and only the few small parts that explain construction
   (fasteners, vents, gaskets, rivets) — instanced or merged per material.
7. Inspect from every side, check the wireframe, and check the surface
   under a moving highlight, not just a flat front view.

For a close product shot, choose one construction detail the viewer can
follow: seat each control on a collar with a visible gap, give openings a
rim and recessed interior, and let a real edge catch light at material
transitions. A feature that disappears at preview size needs a full-scale
check before adding more geometry.

## 2. Choose the construction for the destination

| Surface and destination | Construction |
|---|---|
| Real-time, broad planes and crisp edge highlights | Editable bevels, weighted normals, tiled textures or trim strips |
| Limited triangle budget, detailed close-up | Separate high and low meshes with matching silhouette; bake tangent-space normal/AO |
| Curved product, close camera | Subdivision with deliberate support loops and uninterrupted reflection lines |
| Flat panels, plates, frames | Extruded profile or bevelled panel; avoid subdivision on already-flat quads |
| Repeated parts | Build one accurate source, then instance/duplicate and merge by material |

Work on a copy before a destructive step (`checkpoint` in the live tool, or
save a copy) and keep an editable construction file next to the final one.

## 3. Bevels, booleans, subdivision and normals

- Every visible manufactured edge gets a scale-appropriate bevel or fillet:
  sharp 90° edges read as CG plastic. Typical radii: 0.5-3 mm on
  furniture/props, 3-10 mm on vehicles, larger architectural mouldings.
  Match the light-catching radius across parts made by the same process.
- Automatic width heuristics can be too large for thin parts; set the
  bevel width as a real dimension. The automatic width is often about 1%
  of the largest dimension — reduce it for thin parts and increase segments
  where the silhouette shows faceting.
- Boolean cuts: intersect decisively, avoid tangent/coplanar faces, verify
  winding. Use the solver that fits the operands (exact/manifold for clean
  closed solids); keep cutters in wire display with render/shadows off and
  exclude them from QA/export.
- Subdivision: keep poles away from curved highlight paths; place support
  loops evenly; transition density on flat sections. A non-planar n-gon can
  shade with a gradient — split it deliberately before finishing.
- Smooth shading with auto-smooth/weighted normals on flat faces keeps
  large panels flat while curved forms stay smooth. Mark sharp edges
  explicitly where a crease is intended and add a UV seam on hard edges
  that will be baked.
- Apply rotation and scale on static copies before beveling, simulating or
  baking (or account for the scale explicitly). Inspect negative scale and
  non-uniform scale; fix them before mirroring/booleans.

### Control table

| Symptom | Inspect and correct |
|---|---|
| Cut disappears or leaves slivers | Winding/tangent faces, coplanar overlap; change cut position or solver |
| Bevel vanishes near a notch | Clamp overlap from a short neighbouring edge; move the cut, simplify the corner or reduce radius |
| Flat panel has a gradient | Smooth faces, weighted normals, non-planar n-gon triangulation; split the n-gon or add a rule edge |
| Pinching under subdivision | Poles on the highlight path; move poles off, space loops evenly, transition density on flat areas |
| Round edge looks faceted | Increase segments where the outline is visible (see sagitta below) |
| Shading seam across a curve | Smooth angle threshold below the dihedral angle between faces, or inconsistent normals/winding |

### Crease and faceting rules

- Default curved surfaces to smooth shading; flat facets only for genuinely
  faceted forms (gems, flat-sided towers, dressed stone).
- The smooth-angle threshold must exceed the dihedral angle on a curved
  surface (`360° / sides` around a cylinder/lathe; an 8-sided part meets at
  45°, so a 34-40° threshold splits every longitudinal edge).
- Silhouette sagitta for radius `r` and `n` sides is
  `r * (1 - cos(pi / n))`. Keep it below about 0.5 px at the closest
  viewing distance when choosing segments.
- If a mirror is made with negative scale, apply it and recalculate normals
  (`bmesh.ops.recalc_face_normals`) — mirrored shells otherwise appear
  inside-out in single-sided views.

## 4. Joins and assembly

- Keep one semantic part per mesh; do not join unrelated parts before
  checking their relationship.
- Openings are built into the shell (boolean or modelled) with real wall
  thickness; never a dark plane placed on a solid.
- Mating parts share dimensions/coordinates (same datum); an intentional
  reveal or safe sink is named, not an accidental intersection.
- Flush but unrelated faces are forbidden: use a continuous mesh, exact
  shared coordinates, a safe sink or a visible gap (about 1.5-6 mm reveal;
  a gap meant to read at 2 m is at least 4 mm).
- Check pivots: a hinged part has its origin at the hinge, a prop on its
  contact plane, a character between its feet. Parent moving parts so they
  carry their children.

## 5. Verification

- Compare `tris_base` and `tris_final` (or polygon counts) after each
  major stack; avoid hidden over-tessellation.
- View in solid clay, wireframe and under a grazing/moving highlight:
  look for slivers, long thin triangles, pinched highlights, panel gaps,
  coplanar flicker, floating parts and sunk geometry.
- Hide or exclude cutters/helpers before QA and export.
- Check references next to the model from matching cameras when available;
  fix the largest silhouette deviation before adding detail.
