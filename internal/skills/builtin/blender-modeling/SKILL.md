---
name: blender-modeling
description: Model detailed, accurate real-world objects (vehicles, products, props) in Blender the way a professional modeller does, in a live Blender session, matched to references and checked by mesh, silhouette and surface QA.
compatibility: Atlas native tools and the blender tool; a Blender 4.2+ executable (found on PATH, in the usual install folders, or through ATLAS_BLENDER). Reference images may come from the user or the web.
metadata:
  provenance: atlas-authored
  reviewed-sources: blender-agent-skills (EL4CTEO/blender-skills, MIT), blender-to-web and blender-by-parts (cth9191, MIT), 3dviz-pro-max (viettranx, MIT), Threejs-Awesome-Graphics-Agent-Skills (scottstts, MIT), threejs-sculpt-dna (hyeonsangjeon, MIT)
---

# blender-modeling

A method for Blender models that look like a professional modeller made
them, not like a program stacked boxes: a car, a product, a prop, a piece
of furniture. The user's request sets the bar; this guide sets the craft.
When they disagree, the request wins. If the work is not Blender modelling,
unload this guide.

## The tools

- **The `blender` tool** keeps one Blender running in the background with
  the scene in memory. Work in it the way a modeller works in the
  viewport: one change, one look, the next change.
  - `exec` runs Python in the scene (`code`, or a file in `path`). Names
    persist between calls; `kit` is already imported. The result lists
    what was added, removed or changed, and every exec that succeeds is
    journaled in `.atlas/blender/live/journal.py`.
  - `look` renders views in seconds: `solid` for colours, `clay` for
    form, `wire` for edge flow, `zebra` for surface quality, `render` for
    real materials and glass, `objects` for a close-up.
  - `qa` saves the model and runs the QA script on it (`script` model,
    game or print); `save` writes the .blend and a .glb.
  - `checkpoint` before a risky change, `restore` when it made things
    worse. `stats` lists objects, sizes, face counts and modifiers.
  - `match` and `compare` put a reference photo next to the model seen
    from the same camera.
- **`.atlas/blender/atlas_bpy_kit.py`** (as `kit`): lofting from measured
  profiles, regional shaping, parts fitted to the surface, wheels,
  materials and render presets. Read the functions you use
  (`view .atlas/blender/atlas_bpy_kit.py`).
- **`.atlas/blender/atlas_pro_kit.py`** (as `prokit`): full Sketchfab/Studio-grade modeling, lookdev & WebGL pipeline (`loft_profiles`, `curve_surface_patch`, `add_support_loops`, `boolean_clean_cut`, `project_part_to_surface`, `mirror_and_weld`, `apply_pro_finish`, `cut_panel_gap`, `recess_panel`; 3D badges/decals `build_3d_badge_text`, `build_license_plate`, `project_decal`; blueprints & proportions `setup_blueprint_planes`, `verify_proportions`; automotive & mechanical `build_wheel_assembly`, `build_headlight_housing`, `build_honeycomb_grille`, `build_sport_seat`, `build_steering_wheel`, `build_dashboard_cockpit`, `build_side_mirror`, `build_exhaust_diffuser`, `build_involute_gear`, `build_fastener_bolt`, `build_cable_hose`; architectural & environment `build_mullioned_window`, `build_paneled_door`, `build_staircase`, `build_pitched_roof`, `build_fluted_column`, `build_molding_trim`, `build_street_segment`, `build_building_facade`; nature/cloth/mecha/character `build_branching_tree`, `build_cliff_terrain`, `scatter_on_surface`, `build_tufted_cushion`, `build_draped_cloth`, `build_mecha_joint`, `build_armor_plate`, `build_human_base_mesh`, `build_garment_shell`, `rig_humanoid_simple`; 12 procedural PBR node materials `mat_*`; camera/lookdev & QA `configure_agx_lookdev`, `setup_hero_cameras`, `setup_turntable_camera`, `render_contact_sheet`; PBR baking, rigging & Zero-Defect gate `bake_pbr_maps`, `bake_collection_and_export_glb`, `rig_vehicle`, `rig_mechanical_piston`, `build_studio_hdri`, `generate_lods`, `audit_webgl_budget`, `run_quality_gate`, `heal_mesh`, `verify_assembly`, `bake_and_export_glb`).
- **`.atlas/blender/atlas_blender_qa.py`**: references traced to numbers
  (`--trace`), and the model checked against them: size, topology,
  floating and buried parts, z-fighting, wheels on the ground, outlines
  from four sides, surface fairness, lights and glass set into the body.

Set `file` (for example `taycan.blend`) on the first blender call. If the
tool cannot run, fall back to `blender --background ... --python` scripts
with the same kit.

## Why programmer models look wrong, and the rules that fix it

1. **Drawn from memory.** Nobody models a known object without references.
   Measure them and build from the numbers.
2. **Assembled from primitives.** Main surfaces are one continuous mesh:
   lofted from sections or a quad cage, subdivided, shaded smooth.
3. **Detail before form.** Pass the silhouette gate before any detail.
4. **Razor edges and flat shading.** Every real edge is rounded: bevels,
   support loops, smooth shading with sharp edges marked.
5. **Parts that do not fit.** Lights, glass, grilles and handles sit in
   openings cut into the body, not on it; mirrors have a stalk into the
   door; wheels touch the ground and fill the arches evenly.
6. **Tuning numbers blind.** Look after every change. When the same check
   fails three times, the method is wrong, not the number: change it.

## 1. Brief (`.atlas/blender/brief.md`)

- The object, its real dimensions (length, width without mirrors,
  height, wheelbase, track, wheel size) and their source.
- **Identity features:** the 5-8 things that make it recognisable at a
  glance, each with where it is and how it will be checked. For a car:
  nose height and shape, the light signature (front and rear), the roof
  and glass line, the shoulder and haunch, the rear light band, the wheel
  design. Every one gets a close-up `look` and a `compare` against a
  reference photo before the end.
- Parts list by stage (body, openings, glass, lights, wheels, trim,
  interior) with a detail level for each.
- Constraints: no logos or lettering unless asked, file names, required
  views and renders.

## 2. References (`refs/`)

Use the user's images when given. Otherwise search for orthographic
references ("<object> blueprint", "<object> side view orthographic",
manufacturer dimension drawings, square-on press photos). Download image
files only and save `refs/side.png`, `front.png`, `rear.png`, `top.png`,
each cropped tightly to the object on a plain or transparent background,
wheels on one horizontal line. Keep two or three perspective photos too
(`refs/photo_front34.png`, `photo_rear34.png`), cut out if you can: they are
what `compare` judges identity against. Write sources in
`refs/SOURCES.md`.

Measure the orthographic references:

```
blender --background --factory-startup --python .atlas/blender/atlas_blender_qa.py -- \
  --refs refs --dims 4.963,1.966,1.379 --trace --ref-front left --out qa
```

`qa/profiles.json` gives roof and underside heights along the length, the
half width along the length and the half width at each height, in metres.
A `side_note` warning means the reference is not orthographic or badly
cropped: fix it before modelling.

## 3. Primary form: block out, then the silhouette gate

1. Loft the body from the profiles: `kit.body_from_profiles(...)` with a
   `section(hw, zb, zt, t)` that changes along the length (nose, cabin and
   tail differ). 24-40 points per section, 30-60 stations, subdivided once
   or twice. `look` it in `clay` from front34, side and rear34.
2. Shape it like a modeller, by region, never by single vertices:
   `kit.shape(body, "front_fender_peak", move=(0.01, 0, 0.03))`, or a
   dict of ranges `{"t": (0.2, 0.3), "h": (0.5, 1.0)}` (t along the length
   from the front, s across from the centre line, h up; all 0-1). Regions
   for cars are in `kit.CAR_REGIONS`. `kit.relax(body, region)` evens out a
   wavy area. After each move, `look` in `zebra`.
3. `qa` with `args: --refs refs --dims L,W,H --ref-front left --require-ref`.
   Each failing silhouette names the worst tenth and gives the `kit.shape`
   call that closes it. The result image shows all four overlays (red:
   model only, cyan: reference only).
4. **Gate:** every silhouette view at 0.95 overlap or more with no tenth
   off by more than 0.6% of the length, and `surface_fair` passing, before
   any detail. A difference that comes from the reference (perspective,
   cropping) is fixed in the reference, not in the model.

Checkpoint when the gate passes (`checkpoint name: form_ok`).

## 4. Secondary forms: openings and fitted parts

Draw each outline in the view it is seen from, in metres, from the
reference (`kit.rounded_rect`, `kit.ellipse`, or a few key points through
`kit.smooth_outline`). The kit projects it onto the body, so parts follow
the surface and sit in it:

- `kit.light_unit(body, "Headlight_R", outline, view="front", depth=0.05,
  elements=[...], mirror=True)`: cuts the opening, builds a dark housing,
  places LED bars, dots, strips or projectors in the real pattern, and
  closes it with a lens that follows the body's curve, flush.
- `kit.window(body, "Glass_Side_R", outline, view="right")`: opening,
  glass a few mm inside it, black frit band; mirrored to the other side.
- `kit.panel_gap(body, points, view="right")`: door, hood, boot and flap
  shut lines as 3-5 mm grooves.
- `kit.door_handle(...)`, `kit.mirror_unit(...)`, `kit.seat(part, body)`
  (moves a part until it touches the body).
- `kit.recess`, `kit.housing`, `kit.surface_patch` and `kit.tube` are the
  pieces these are built from, for grilles, intakes, vents and trim.

A cut that would break the body is refused with the reason; fix the
outline. `look` every fitted part in a close-up (`objects:
["Headlight_R*"]`, mode `render` to see through the lens).

## 5. Detail where the eye goes

- Wheels: `kit.wheel(name, radius, width, rim_radius, spokes, style,
  side)` builds tyre (rounded sidewall, tread), rim, spokes, cap, nuts,
  brake disc and caliper; `kit.place_wheel(root, x, y)` puts the tyre on
  the ground. Match the spoke count and style to the reference.
- Mirrors with a stalk, flush handles, wipers on the cowl, sensors,
  diffuser fins, door frames and seals.
- Interior visible through the glass: seats with bolsters, a dashboard,
  a steering wheel, dark materials.
- Clear names (`Body`, `Glass_Side_R`, `Wheel_FL`, `Mirror_L`,
  `Light_Rear_Band`): the QA script finds wheels, lights and glass by name.

## 6. Identity review

For each identity feature in the brief:

1. `look` it in a close-up and in the view it is known from.
2. `compare` with the reference photo (`ref: refs/photo_front34.png`;
   `match` runs first and finds the camera). Name what differs and where:
   "the headlight's four LED dots are too small and too low", "the roof
   peaks 10% too far back".
3. Fix it, then compare again.

Write the verdict per feature into `brief.md`. A model whose identity
features do not read in the comparison is not done, whatever the numbers.

## 7. Materials, light, renders

- `kit.material_preset(...)`: paint_metallic, paint_solid, paint_pearl,
  glass, lens, lens_red, chrome, wheel_alloy, tyre, plastic_black,
  plastic_gloss_black, carbon, brake_disc, caliper, leather, fabric, frit
  (pass `color=` for paint and calipers). No pure black or pure white.
- `kit.render_preset("studio" | "showroom" | "outdoor")`, then
  `kit.render_views(out_dir, length, height, ...)` for front34, rear34,
  side, front, rear, top and the close-ups the request names, and
  `kit.contact_sheet(...)`.
- `kit.exposure_report(paths)` flags clipped or murky renders: fix the
  light, then view the sheet and each close-up.

## 8. When something keeps failing

The `qa` result says when a check has failed three runs in a row, with a
different method to try. Follow it: a fourth round of the same tuning
does not work. At five, checkpoint, compare with the reference photo and
restore the last good checkpoint if the model got worse. At eight, finish
the rest and report the open check honestly with its numbers.

## 9. Finish

1. `qa` passes after the last change; `look` in `zebra` after it.
2. Renders made and viewed, exposure checked.
3. `save` with `glb` for the .glb the request names.
4. The report: QA result, silhouette overlap per view, each identity
   feature with its verdict and the image that shows it, what is missing.

References: `references/surfacing.md` (sections, shaping, fitted parts and
wheels in code), `references/qa.md` (every QA check and its fix),
`references/hardsurface.md` (bevels, booleans, subdivision, normals, crease
and faceting rules, join discipline), `references/materials-uv.md` (PBR
channel meanings, ORM packing, normal convention, UV/texel density, baking
diagnosis, finish layers, lookdev rigs and three-view review),
`references/export-qa.md` (scene organization, LOD/budgets, collision,
export presets and round-trip verification).
