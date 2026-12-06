Verify a 3D asset objectively instead of trusting your own description of it: the tool measures the model file, evaluates a spec, renders canonical views and compares them with the last accepted render, then returns a PASS/FAIL report with the measured value next to the expected one. Iterate until it passes.

Use it after you build or change a 3D asset or scene: a Blender model (the live `blender` session), a part from the kit generators, a glTF/GLB/STL/OBJ export, a three.js scene exported to glTF. Do not report a 3D deliverable as done while its latest check fails.

Actions:
- `check`: load `model`, measure it, evaluate the spec, render the views and compare them with the baseline. Returns the verdict, every failing check with measured value, expected value and a fix, and the contact sheet of the views as an image. `visual: false` skips the renders.
- `render`: only the renders and the baseline comparison (no geometry), for quick visual iterations.
- `accept`: make the latest renders the baseline. Refused while a geometry check fails (`force` overrides). Accept after you looked at the sheet and the model is what you intend, so later runs show what changed.
- `report`: read the latest report again (`format`: summary, markdown or json); without `id` it lists the runs.

Model: a `.gltf`, `.glb`, `.stl` or `.obj` file in the project. glTF node transforms are applied. With `source: "blender"` the live Blender scene is exported to a .glb first (set `model` to the .blend once) and the renders come from Blender (`renderer: "native"` renders the export with the built-in rasterizer instead).

Spec: JSON or YAML, inline in `spec` or in a project file `spec_path`; the spec of the last run of an `id` is reused when none is given. Keys (all optional; a check exists for each one you state):
- `units` (mm, cm, m, in, ft; default m), `file_units` (STL/OBJ unit if it differs), `file_up` (y or z). Reports are in Z-up: x width, y depth, z height.
- `dimensions: {x: {target: 120, tolerance: 0.5}, y: ..., z: {min: 40, max: 60}}` (tolerance_pct also; a bare number is a target with 1%), `on_ground`.
- `max_triangles`, `min_triangles`, `watertight`, `manifold`, `printable`, `volume`, `surface_area` (same range form).
- `max_degenerate_faces` (default 0) and `consistent_normals` (default true): always checked, so flipped faces and inside-out shells are found even with no spec.
- `connected`, `min_components`, `max_components`, `no_floating_parts`, `no_overlapping_parts`.
- `required_parts: [Wheel*, {name: Body, dimensions: {z: {max: 2}}}]` (names are glTF nodes, OBJ objects/groups, STL solids).
- `symmetry: {axis: x, about: center, min_ratio: 0.98}`.
- `visual: {views: [front, side, top, iso], size: 512, max_changed_ratio: 0.02, references: {front: refs/front.png}}`; views are front, back, side, left, top, bottom, iso, iso_back; a reference image (cut out on a plain background) is matched by silhouette.

Everything is stored under `.atlas/3d-verify/<id>/`: report.json, report.md, spec.json, renders/, diff/, sheet.png, baseline/. A check that fails three runs in a row is called out: change the construction, not the numbers. Overlap and connectivity are measured per connected piece (bounding-box gap for floating parts); self-intersection inside one piece is not tested.
