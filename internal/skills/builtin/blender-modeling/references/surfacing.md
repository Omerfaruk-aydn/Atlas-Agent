# Surfacing in bpy

Code patterns for the forms in SKILL.md. All in metres, Z up, front at -Y.
In the live session (`blender` tool, action `exec`) `kit`, `bpy`, `bmesh`,
`math`, `np`, `Vector` and `Matrix` are already there. A standalone build
script imports the kit itself:

```python
import sys, os, json
sys.path.insert(0, os.path.join(os.getcwd(), ".atlas", "blender"))
import atlas_bpy_kit as kit
import bpy, bmesh, math
from mathutils import Vector
```

Work in small execs: one part or one region edit each, then `look`. The
journal (`.atlas/blender/live/journal.py`) keeps the whole build
reproducible; copy stable steps into `build_*.py` files and run them with
`exec path` when you want named modules.

## A section that changes along the length

A car is not one section swept: the nose is low and wide, the cabin has a
narrow greenhouse on a wide body, the tail is high and squared. Pass a
function to `body_from_profiles`:

```python
def section(hw, zb, zt, t):
    # t: 0 at the front, 1 at the rear.
    cabin = max(0.0, 1 - abs(t - 0.52) / 0.28)          # 1 over the cabin
    return kit.superellipse_section(
        hw, zb, zt, n=36,
        exponent=2.4 + 0.8 * (1 - cabin),                # boxier at the ends
        tumblehome=0.32 * cabin,                         # glasshouse leans in
        belt=0.42 + 0.15 * (1 - cabin),                  # high shoulder at the ends
    )

prof = json.load(open("qa/profiles.json"))
body = kit.body_from_profiles("Body", prof, stations=48, section=section, clearance=0.13)
kit.subsurf(body, 2)
kit.assign(body, kit.material_preset("paint_metallic", name="Paint", color=(0.55, 0.57, 0.6)))
```

For shapes a superellipse cannot give (a shoulder line, a crease along
the side, a concave door), write the ring point by point: a list of (x, z)
going counter-clockwise from the bottom centre, the same count for every
station. A crease is two neighbouring points close together; a concave side
is a point inside the line between its neighbours.

## Shaping by region

```python
kit.shape(body, "front_fender_peak", move=(0.012, 0, 0.035))   # wider and higher
kit.shape(body, {"t": (0.0, 0.1), "h": (0.5, 1.0)}, move=(0, 0, -0.04))  # nose top down
kit.shape(body, "greenhouse", scale=(0.96, 1, 1))              # cabin narrower
kit.relax(body, "hood", iterations=3)                          # even out waves
```

`t` runs along the length from the front, `s` across from the centre line
to the widest point, `h` from the lowest to the highest point, all 0-1, on
the object's cage. The move fades out over at least 20 cm, so it never
leaves a ridge, and is mirrored on both sides (`symmetric=True`). The QA
report's silhouette failures print the exact `kit.shape` call for their
worst tenth. Look in `zebra` after every move: smooth, evenly spaced
stripes mean the surface stayed fair.

Never move single vertices or snap a narrow band onto a curve (an arch, a
light outline): that is a dent in every reflection. Change the sections,
shape a region, or cut with the fitted-part functions below.

## Fitted parts

Every outline is drawn in the view it is seen from (`kit.VIEWS`):
`front`/`rear` use (x, z), `right`/`left` use (y, z), `top` uses (x, y).
Take the numbers from the reference: the trace gives the body; for a light
or a window read its corners off the reference image scaled by the known
length or width.

```python
# Headlights: outline from four key points, four LED dots and a DRL bar.
hl = kit.smooth_outline([(0.52, 0.70), (0.80, 0.66), (0.84, 0.61), (0.55, 0.62)], n=64)
kit.light_unit(body, "Headlight_R", hl, view="front", depth=0.05, mirror=True, elements=[
    {"kind": "dots", "points": [(0.60, 0.665), (0.66, 0.665), (0.60, 0.635), (0.66, 0.635)], "radius": 0.011},
    {"kind": "bar", "points": [(0.56, 0.69), (0.70, 0.685), (0.80, 0.655)], "radius": 0.003},
])

# Rear light band across the tail, red lens.
band = kit.rounded_rect(0.0, 0.86, 1.62, 0.045, 0.02)
kit.light_unit(body, "Light_Rear_Band", band, view="rear", depth=0.035,
               lens_material=kit.material_preset("lens_red"),
               elements=[{"kind": "strip", "points": [(-0.78, 0.86), (0.0, 0.86), (0.78, 0.86)],
                          "width": 0.01, "color": (1, 0.04, 0.02)}])

# Side glass (both sides), windscreen from the front.
side = kit.smooth_outline([(-0.75, 0.98), (0.0, 1.0), (0.85, 0.96), (0.95, 1.1), (0.3, 1.27), (-0.35, 1.25)], n=64)
kit.window(body, "Glass_Side_R", side, view="right")

# Shut lines: a door, as a closed loop (repeat the first point).
kit.panel_gap(body, [(-0.9, 0.3), (-0.9, 0.9), (0.2, 0.92), (0.2, 0.3), (-0.9, 0.3)], view="right")

kit.door_handle(body, (-0.1, 0.82), view="right")
kit.mirror_unit(body, (-0.95, 0.98), side="right", size=(0.11, 0.17, 0.11))
```

What the functions do, so you can build other parts from the same pieces:

- `recess(body, outline, view, depth)`: a Boolean cut (exact solver) by a
  prism from outside the skin to `depth` inside; the cutter is hidden and
  named `cutter_*` (QA ignores it). A cut that removes most of the body or
  changes its size is undone with an error.
- `housing(...)`: dark walls and back plate inside an opening.
- `surface_patch(body, outline, view, offset, thickness)`: a shell that
  follows the body inside the outline, edge loops along the outline; a
  lens (`offset=-0.0015`), glass (`-0.004`), a flush plate.
- `tube(name, points, radius, normals=..., flat=...)`: a swept section
  along 3D points: LED bars, seals, trim, cables.
- `seat(part, body, direction)`: moves a part until it touches the body.
- `project(body, points, view)`: the surface points and normals under an
  outline, for your own parts.

Grilles and intakes: `recess` the opening, `housing` it, then fill it with
slats (`tube` with `flat` < 1, or bevelled boxes) or a hex mesh (an array
of small cylinders), all dark. Never a black painted rectangle.

## Glass and interior

Glass sits in an opening with the interior visible behind it. After the
windows, block the interior: seats as lofted shapes with bolsters, a
dashboard with screens (dark gloss), a steering wheel (`tube` along a
circle plus spokes). Look in `render` mode to see through the glass.

## Wheels

```python
for name, x, y, side in (("Wheel_FL", -0.84, -1.49, "left"), ("Wheel_FR", 0.84, -1.49, "right"),
                         ("Wheel_RL", -0.84, 1.41, "left"), ("Wheel_RR", 0.84, 1.41, "right")):
    root = kit.wheel(name, radius=0.355, width=0.265, rim_radius=0.27, spokes=5, style="twin", side=side)
    kit.place_wheel(root, x, y)
```

Styles: `twin` (paired thin spokes), `blade` (wide flat spokes), `solid`
(a near-closed aero face). For a design the kit does not have, model one
spoke and repeat it by rotation, keep the barrel and lip, and dish the hub
behind the rim face. Wheel arches: cut them (`recess` with an ellipse in
the side view, deep enough to pass the body), flare the lip with
`kit.shape` on the region over the wheel, and leave an even 20-40 mm gap to
the tyre.

## Panel gaps by hand

When a gap must follow a path the side views cannot describe (over the
roof, round a fuel flap on a curve), sweep `kit.tube` along points from
`kit.project`, with the surface normals as `normals` and `flat` near
`2 * depth / width`, hide it, and add it as a Boolean difference.

## Materials and renders

```python
kit.render_preset("showroom")                    # or "studio", "outdoor"
paths = kit.render_views("renders", 4.96, 1.38, extra={
    "wheel": ((1.6, -1.6, 0.45), (0.84, -1.49, 0.36), 85),
    "headlight": ((0.9, -3.2, 0.9), (0.66, -2.4, 0.66), 100),
})
kit.exposure_report(paths)
kit.contact_sheet(paths, "renders/sheet.png")
```
