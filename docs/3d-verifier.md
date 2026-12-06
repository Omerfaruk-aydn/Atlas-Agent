# 3D verifier (`verify_3d`)

When the agent builds or edits a 3D asset it should not trust its own
description of the result. `verify_3d` measures the model file, evaluates a
declarative spec, renders canonical views and compares them with the last
accepted render, then returns a PASS/FAIL report with the measured value next
to the expected one. The agent iterates until the spec holds.

Everything runs in Go with no CGO, no GPU and no network: model parsing,
geometry analysis, rendering and image comparison are all native.

## When it is offered

`verify_3d` is part of the 3D tool group (the same group as `blender`). It is
registered for the coder agent like other tools and, with tool-schema deferral
on, it is found through `tool_search` (category `3d`) rather than sent with
every request. Use it after any change to a Blender model, a kit-generated
part, a glTF/GLB/STL/OBJ export, or a three.js scene exported to glTF.

## Actions

| Action | What it does |
|---|---|
| `check` | Load `model`, run the geometry checks against the spec, render the views, compare them with the baseline. Returns the verdict, each failing check with measured value, expected value and a fix, and the contact sheet as an image. `visual: false` skips the renders. |
| `render` | Renders and baseline comparison only (no geometry). |
| `accept` | Makes the latest renders the baseline. Refused while a geometry check fails unless `force` is set; a failed visual diff does not block it, because accepting is how an intended change becomes the new reference. |
| `report` | Prints the latest report (`format`: `summary`, `markdown`, `json`). Without `id` it lists runs. |

Parameters: `model`, `id`, `source` (`file` or `blender`), `spec` (inline
JSON/YAML) or `spec_path`, `views`, `size`, `renderer` (`auto` or `native`),
`visual`, `force`, `format`. When no spec is passed, the spec stored with the
last run of the same `id` is reused.

## Sources and renderers

- `source: file` (default): `.gltf` (JSON plus external or embedded buffers),
  `.glb`, `.stl` (binary and ASCII) and `.obj`. glTF node hierarchies, matrix
  and TRS transforms, mirrored (negative-determinant) nodes, normalized
  quantized accessors, sparse accessors, triangle strips and fans are
  supported. Draco and meshopt compressed files are refused with a message to
  decompress them first.
- `source: blender`: the live `blender` session saves the scene (set `model`
  to the `.blend` once) and exports a `.glb` into the run folder; that export
  is verified natively. The views are rendered by Blender (`solid` mode, one
  `look` per view). `renderer: native` renders the export with the built-in
  rasterizer instead.
- The native renderer is a deterministic z-buffered, flat-shaded orthographic
  rasterizer (2x2 supersampling). Faces seen from behind are painted magenta,
  so flipped faces and open surfaces are visible in the picture. Because the
  framing is stored with the baseline, a model that grows or shrinks shows up
  in the diff instead of being rescaled to fit.
- Blender and native pictures are never compared with each other; a baseline
  from the other renderer is reported as informational until you accept again.

Coordinates are reported in Z-up space (x width, y depth, z height). glTF
(Y-up) is rotated on load; STL and OBJ are assumed Z-up unless `file_up` says
otherwise. glTF is always metres; STL and OBJ units come from `file_units`
(default: the spec's `units`).

## Spec

JSON or YAML. Unknown keys are errors so a typo never silently drops a
requirement. Every key is optional and a check exists for each one you state.

```yaml
name: shelf            # run id (folder name) when no id is given
units: mm              # mm, cm, m, km, in, ft, yd (default m)
dimensions:            # bounding box, Z-up
  x: {target: 400, tolerance: 2}   # or tolerance_pct; a bare number = target, 1%
  y: 200
  z: {min: 280, max: 320}
on_ground: true        # lowest point at z = 0
max_triangles: 20000
watertight: true       # no open or non-manifold edges
printable: true        # watertight + consistent winding + outward + volume > 0
volume: {min: 1.0e6}
connected: true        # one piece (or min_components / max_components)
no_floating_parts: true
no_overlapping_parts: true
required_parts:
  - Leg*
  - {name: Top, min_triangles: 2, dimensions: {z: {max: 20}}}
symmetry: {axis: x, about: center, min_ratio: 0.98}
visual:
  views: [front, side, top, iso]   # also back, left, bottom, iso_back
  size: 512
  max_changed_ratio: 0.02
  references: {front: refs/front.png}   # silhouette must match this cut-out
```

Always on (no spec needed): finite geometry, `max_degenerate_faces` (default
0), and `consistent_normals` (default true: no flipped faces, no inside-out
shell, file normals agree with the winding).

## What is measured

Triangles and welded vertices, bounding box, surface area, enclosed volume of
closed shells (a cavity subtracts; an inside-out shell is flagged and its
volume reported as a magnitude), open edges, non-manifold edges, edges whose
faces disagree on winding, an estimate of flipped faces per edge-connected
patch, zero-area faces, declared-normal mismatches, connected pieces (with
the bounding-box gap to the nearest piece), per-part statistics for named
parts, mirror symmetry of the welded vertices across a plane, and strictly
crossing triangle pairs between pieces. Vertices are welded within 1e-6 of the
model diagonal. Numbers are deterministic.

## Report and storage

Under `.atlas/3d-verify/<id>/`:

- `report.json`, `report.md` (the latest run), `history.jsonl`, `spec.json`
- `renders/<view>.png`, `sheet.png` (labelled contact sheet)
- `baseline/` (accepted renders plus `baseline.json` with framing and the
  geometry numbers), `diff/<view>.png` and `diff-sheet.png` (changed pixels in
  red, changed regions outlined)

The summary starts with `3D VERIFY <id> run N: PASS|FAIL (n failed, m passed)`
and lists each failing check as `FAIL <check>: measured ...; expected ...`
with a `fix:` line, so an evaluator can read it directly. A check that fails
three runs in a row adds a note telling the agent to change the construction
rather than the numbers. A failed verification is a normal tool result, not a
tool error.

The image comparison converts to CIE Lab and counts a pixel as changed above a
colour difference of 6 (`visual.delta_e`); isolated pixels are ignored by
grouping into 16 px cells, and the report lists up to eight changed regions
with their position, size and share of the picture. A view fails when more than
`max_changed_ratio` of pixels changed or any single region covers more than
`max_region_ratio` (default 1%).

## Safety

`verify_3d` only reads the model and reference files and writes under
`.atlas/3d-verify/`. With `source: blender` it uses the same Blender session
as the `blender` tool (`save` and `look` actions, which need no extra
permission). Model files are capped at 512 MiB; glTF buffer URIs must be data
URIs or relative paths.

## Limits

- Overlap is tested between connected pieces, not as self-intersection inside
  one piece; coplanar contact does not count. A triangle-pair budget of 20
  million applies and the check is reported as skipped when it runs out.
- Floating parts use the bounding-box gap, so a piece enclosed by another is
  treated as attached.
- Symmetry compares welded vertex positions, so a mirror-symmetric shape that
  is tessellated differently on each side can read as asymmetric.
- OBJ polygons are fan-triangulated (exact for convex faces).
- Wall thickness and overhang analysis for printing stay with the Blender
  print QA script; the verifier checks that the surface is closed and
  outward.
- There is no headless WebGL path: renders come from the built-in rasterizer
  or Blender, which keeps them deterministic. A three.js scene is verified by
  exporting it to glTF.
