---
name: blender-3d-print
description: Design and prepare 3D-printable models in Blender (functional parts, enclosures, figurines, replacement parts) with real dimensions, tolerances and printable geometry, checked by the print QA and exported as STL.
compatibility: Atlas native tools and the blender tool; a Blender 4.2+ executable. FDM and resin (SLA/MSLA) printers.
metadata:
  provenance: atlas-authored
---

# blender-3d-print

A print fails for reasons a render never shows: an open edge, a wall
thinner than the nozzle, an overhang with nothing under it, a hole that
comes out too small to fit the bolt. Design for the process from the first
step, then prove it with the print QA. For a dimensioned mechanical part
with many tolerances, the cad-mechanical method (build123d) may suit
better; say so if the request is that kind of part.

## Tools

- The `blender` tool (live session): `exec`, `look` (`clay` and `wire`),
  `qa` with `script: print`, `save`, `checkpoint`/`restore`.
- `.atlas/blender/atlas_print_qa.py`: `--unit mm --bed 220,220,250
  --min-wall 1.2 --max-overhang 45 [--supports] --export part.stl`.
- `.atlas/blender/atlas_bpy_kit.py` as `kit` for lofted and fitted forms.

## 1. Brief (`.atlas/blender/brief.md`)

- The printer and process (FDM nozzle size, resin), the material (PLA,
  PETG, ABS/ASA, TPU, resin), the build volume.
- Every functional dimension and what it mates with: "fits a 608 bearing
  (22 mm OD): hole 22.2 mm", "M3 bolt: 3.4 mm clearance hole, 5.6 mm head
  counterbore", "slides over a 25 mm tube".
- Loads and orientation on the bed; the face that must be smooth.

## 2. Units and modelling

- Work in millimetres: set `bpy.context.scene.unit_settings.scale_length
  = 0.001` and model 1 unit = 1 mm, and pass `--unit mm` to the QA (or
  model in metres and pass `--unit m`; never mix).
- Solids only: closed meshes, outward normals. Combine parts with Boolean
  UNION (exact solver) instead of letting them intersect.
- Clearances for FDM: 0.2-0.3 mm per side for a sliding fit, 0.1 mm for
  a press fit, holes printed 0.1-0.2 mm undersize (add it); resin:
  half of that. Print a small test piece for critical fits and say so.
- Walls at least 3 perimeters (1.2 mm at 0.4 mm nozzle); bosses for
  screws 2-2.5x the screw diameter; ribs instead of thick walls.
- Overhangs over 45 degrees need support: chamfer the underside of
  ledges, turn holes in vertical walls into teardrops, split the part
  so each piece prints flat.
- Round outer edges (fillet with a Bevel, 0.5-2 mm) except the edge on
  the bed, which gets a 0.4-0.6 mm chamfer against elephant's foot.
- Text and fine relief: 0.6 mm deep or more, 0.8 mm wide strokes.

## 3. Check and fix

`qa` with `script: print`:

| Check | Fix |
|---|---|
| `watertight` | Merge by distance, fill holes, delete inner faces; Solidify a surface |
| `normals` | Recalculate outside |
| `self_intersection` | Boolean UNION the overlapping parts into one solid |
| `floating_shells` | Join the part to the body or plan supports (`--supports`) |
| `wall_thickness` | Thicken (Solidify or offset the inner surface) |
| `overhangs` | Reorient, chamfer, teardrop holes, split, or allow supports |
| `build_volume` / `on_bed` / `units` | Scale, split with pins and sockets, place on z = 0, check units |

The report also gives volume (for material and time), the size, wall
thickness statistics, and internal voids (resin needs a drain hole).

## 4. Export and finish

`qa` with `--export part.stl` writes the STL only when every check passes.
`look` the part in `clay` from the print orientation and a section view
for the walls (`exec` a Boolean with a half-space box on a copy). The
report: dimensions, every functional fit with its clearance, orientation,
supports needed, estimated volume, and the file.
