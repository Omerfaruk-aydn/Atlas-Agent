# Reading the QA report

Run after every change that matters, with the `blender` tool:
action `qa`, `args` `--refs refs --dims L,W,H --require-ref`. It saves the
model first, so the file on disk is the one checked, and returns the
report with the four silhouette overlays as one image. Outside the live
session:

```
blender --background model.blend --python .atlas/blender/atlas_blender_qa.py --   --refs refs --dims L,W,H --out qa [--require-ref]
```

Pass `--require-ref` for any real object: a model of a real thing with no
references fails. `--front`, `--ground`, `--min-iou` and `--ignore` (name
parts of helper objects) adjust the defaults; `--max-dev` (largest
error per tenth, as a share of the length), `--fair-tol` (share of the
main surface allowed to be dented) and `--body` (name parts of the main
surface's objects or materials, when they are not called paint or body)
are there for an object that needs them, not to make a failing model
pass. `--no-images` skips the zebra and dent renders.

| Check | What it means | Usual fix |
|---|---|---|
| `dimensions` | Overall size off by more than 1.5% (mirrors and antennas excluded by name) | Scale the body sections, not the object; recheck the wheelbase |
| `normals_consistent` | Neighbouring faces wound opposite ways, or a closed shell inside out | `bmesh.ops.recalc_face_normals` after building; never mirror by negative scale without applying it |
| `no_degenerate_faces` | Zero-area faces, often from merged poles or collapsed caps | Build caps as triangle fans or leave the end open; `bmesh.ops.dissolve_degenerate` |
| `smooth_shading` | A mesh with 400+ faces shaded flat | `kit.shade_smooth(ob)`; mark real hard edges sharp |
| `clean_shading` | Smooth edges with over 60 degrees between faces: pinches and streaks | Add support loops or a bevel, mark the edge sharp, or add sections where the surface turns |
| `above_ground` | A part goes below z = 0 | Raise it or trim it; tyres touch, not sink |
| `no_floating_parts` | A part touches neither the ground nor another part | `kit.seat(part, body)`, or extend its mount into the parent (mirror stalk, wiper arm) |
| `no_z_fighting` | Coplanar faces of two parts at the same place | Delete the hidden one or offset it 0.5-1 mm |
| `wheels_on_ground` | No part named tire/tyre/wheel reaches the ground | Place tyres from the axle height and radius |
| `silhouette_<view>` | Outline overlap below 0.95, or a tenth of the view off by more than 0.6% of the length | Read the per-tenth error and the overlay; run the `kit.shape` call the detail gives for the worst tenth (or change the sections there), look, and check again |
| `surface_fair` | Over 5% of the main surface (paint/body faces, underside excluded) leaves a smooth patch 1.6% of the length across by more than 0.01% of the length (0.5 mm on a 5 m car): dents, waves, lumps, kinks between sections | Open `qa/dents_*.png` and `qa/zebra_*.png` at the named spots. Smooth the profiles (`kit.smooth_profiles`), use fewer, evenly spaced sections with smooth interpolation, never push single vertices; remove the extra loops a snap or a merge left; then subdivide |
| `parts_seated` | Most of a light or glass part has body skin 0.6% of the length (3 cm) or less behind it: it lies on the paint with no opening or housing | Build it with `kit.light_unit` or `kit.window`, which cut the opening and set the part in it |
| `parts_visible` | Body skin covers a light or glass part from the outside | Cut the opening, or move the part out to the surface |
| `lights_shaped` | A light lens is flat while the body under it is curved | `kit.light_unit` / `kit.surface_patch` build the lens from the body surface itself |
| `references` | `--require-ref` and no reference image | Get references (SKILL.md step 2) |

The images: `qa/zebra_front34.png`, `zebra_side.png`, `zebra_rear34.png`
render every part as chrome reflecting horizontal stripes. On a fair
surface the stripes are smooth, continuous curves whose spacing changes
gradually; a dent bends them, a kink breaks them, a pole pinches them into
a star. `qa/dents_front34.png` and `dents_side.png` colour the main
surface green where it is fair and red where it is dented. The report's
`info.parts` gives, per light and glass part, the share with body skin
right behind it (`on_body_skin`) and the curvature of the part against the
body under it.

The silhouette numbers: `top_edge_mm_by_tenth` (side, front, rear) is
the model's top edge minus the reference's in each tenth of the image, front
first for the side view; positive means the model is too high.
`width_mm_by_tenth` (top) is the width difference along the length. The
overlay is white where both agree, red where only the model is, cyan where
only the reference is.

A difference that comes from the reference (a perspective photo, an open
door, a different trim level) is not a reason to bend the model: replace
the reference or explain the difference in the final report.

## Other checks

`script: game` runs `atlas_game_qa.py` (triangle budget, UVs, texel
density, LODs, transforms, origin) and `script: print` runs
`atlas_print_qa.py` (watertight, self-intersections, floating shells, wall
thickness, overhangs, build volume); their guides explain the options.
Both print the same `ATLAS_MESH_QA` line.
