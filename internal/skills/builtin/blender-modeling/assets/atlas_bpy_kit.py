"""Atlas bpy kit: building blocks for clean hard-surface models in Blender.

Import it from a build script in the same folder:

    import sys, os; sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    import atlas_bpy_kit as kit

Everything here is plain bpy/bmesh; read a function before you rely on it.
Units are metres, Z is up, the front of the object faces -Y.
"""

import math
import os

import bmesh
import bpy
from mathutils import Vector


# --- Scene ---------------------------------------------------------------


def reset_scene():
    """Empty the file: objects, meshes, materials, cameras and lights."""
    bpy.ops.wm.read_factory_settings(use_empty=True)
    scene = bpy.context.scene
    scene.unit_settings.system = "METRIC"
    scene.unit_settings.scale_length = 1.0
    return scene


def collection(name):
    col = bpy.data.collections.get(name)
    if col is None:
        col = bpy.data.collections.new(name)
        bpy.context.scene.collection.children.link(col)
    return col


def link(ob, col=None):
    (col or bpy.context.scene.collection).objects.link(ob)
    return ob


# --- Lofted surfaces -----------------------------------------------------


def lerp_table(table, x, key):
    """Smooth (Catmull-Rom) interpolation in a list of dicts sorted by 'x'
    (as written by atlas_blender_qa.py --trace). Missing values are
    skipped. Straight-line interpolation puts a kink at every station,
    which shows as a crease in every reflection."""
    rows = [r for r in table if r.get(key) is not None]
    if not rows:
        raise ValueError(f"no {key} values")
    if x <= rows[0]["x"]:
        return rows[0][key]
    if x >= rows[-1]["x"]:
        return rows[-1][key]
    for i, (a, b) in enumerate(zip(rows, rows[1:])):
        if a["x"] <= x <= b["x"]:
            t = (x - a["x"]) / max(1e-9, b["x"] - a["x"])
            p0 = rows[i - 1][key] if i > 0 else a[key]
            p3 = rows[i + 2][key] if i + 2 < len(rows) else b[key]
            p1, p2 = a[key], b[key]
            v = 0.5 * (2 * p1 + (p2 - p0) * t + (2 * p0 - 5 * p1 + 4 * p2 - p3) * t * t + (3 * p1 - p0 - 3 * p2 + p3) * t ** 3)
            return min(max(v, min(p1, p2) - abs(p2 - p1)), max(p1, p2) + abs(p2 - p1))  # No overshoot past a step.
    return rows[-1][key]


def smooth_table(table, key, passes=3):
    """Remove the pixel steps and drawing lines a traced reference leaves in
    a profile: a few passes of a 1-2-1 average, ends kept. Run it on every
    traced column before lofting; a noisy profile makes a lumpy body."""
    rows = [dict(r) for r in table]
    idx = [i for i, r in enumerate(rows) if r.get(key) is not None]
    for _ in range(passes):
        vals = [rows[i][key] for i in idx]
        for k in range(1, len(idx) - 1):
            rows[idx[k]][key] = 0.25 * vals[k - 1] + 0.5 * vals[k] + 0.25 * vals[k + 1]
    return rows


def smooth_profiles(profiles, passes=3):
    """smooth_table on every traced column of a profiles.json."""
    out = dict(profiles)
    if "side_profile" in out:
        out["side_profile"] = smooth_table(smooth_table(out["side_profile"], "top", passes), "bottom", passes)
    if "plan" in out:
        out["plan"] = smooth_table(out["plan"], "half_width", passes)
    if "front_section" in out:
        rows = [dict(r, x=r["z"]) for r in out["front_section"]]
        out["front_section"] = [dict(r) for r in smooth_table(rows, "half_width", passes)]
    return out


def superellipse_section(half_width, z_bottom, z_top, n=32, exponent=2.6, tumblehome=0.0, belt=0.55, flat_bottom=0.6):
    """A closed cross-section loop (list of (x, z)) for a body at one station.

    half_width: widest half width, at the belt height.
    exponent: 2 is an ellipse, higher is boxier; 2.4-3.2 suits car bodies.
    tumblehome: 0-0.4, how much the part above the belt narrows towards the
    top (a cabin leaning in).
    belt: 0-1, height of the widest point between bottom and top.
    flat_bottom: 0-1, how much of the underside is flat.
    Points run counter-clockwise seen from the front, starting at the
    bottom centre, so lofted faces point outwards.
    """
    pts = []
    zb, zt = z_bottom, z_top
    zbelt = zb + (zt - zb) * belt
    for i in range(n):
        a = 2 * math.pi * i / n - math.pi / 2  # Start at the bottom.
        c, s = math.cos(a), math.sin(a)
        x = half_width * math.copysign(abs(c) ** (2 / exponent), c)
        if s < 0:
            z = zbelt + (zbelt - zb) * math.copysign(abs(s) ** (2 / exponent), s)
            if abs(x) < half_width * flat_bottom:
                z = zb  # A flat floor between the sills.
        else:
            z = zbelt + (zt - zbelt) * (abs(s) ** (2 / exponent))
            x *= 1 - tumblehome * (abs(s) ** 1.5)
        pts.append((x, z))
    return pts


def loft(name, rings, cap_start=True, cap_end=True, smooth=True):
    """Join closed rings of equal point count into one quad surface.

    rings: list of lists of Vector/tuples (x, y, z), ordered along the
    object, each ring ordered the same way round. Returns the object.
    """
    count = len(rings[0])
    if any(len(r) != count for r in rings):
        raise ValueError("every ring needs the same number of points")
    bm = bmesh.new()
    verts = [[bm.verts.new(Vector(p)) for p in ring] for ring in rings]
    for a, b in zip(verts, verts[1:]):
        for i in range(count):
            j = (i + 1) % count
            bm.faces.new((a[i], a[j], b[j], b[i]))
    for ring, wanted in ((verts[0], cap_start), (verts[-1], cap_end)):
        if wanted:
            _cap(bm, ring)
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    me = bpy.data.meshes.new(name)
    bm.to_mesh(me)
    bm.free()
    ob = bpy.data.objects.new(name, me)
    link(ob)
    if smooth:
        shade_smooth(ob)
    return ob


def _cap(bm, ring):
    """Close a ring with a grid of quads. One n-gon cap turns into a pole
    under subdivision, a pinched star in every reflection."""
    edges = [e for e in bm.edges if e.is_boundary and e.verts[0] in ring and e.verts[1] in ring]
    if len(ring) % 2 == 0 and len(ring) >= 8:
        try:
            out = bmesh.ops.grid_fill(bm, edges=edges, use_interp_simple=False)
            if out.get("faces"):
                return
        except (RuntimeError, ValueError):
            pass
    bm.faces.new(ring)


def body_from_profiles(name, profiles, stations=40, section=None, x_offset=None, smooth=3, **section_args):
    """Loft a body from atlas_blender_qa.py --trace output.

    profiles: the parsed profiles.json, smoothed first with smooth passes
    (0 keeps the raw trace). Station x runs from the front (0) to
    the rear (length); the object's front ends at y = -length/2.
    section: function (half_width, z_bottom, z_top, t) -> ring of (x, z)
    where t is 0 at the front and 1 at the rear; by default a superellipse.
    The underside is taken as section_args.get('clearance', 0.14) above the
    ground, not the traced bottom (which includes the wheels). The nose and
    tail are rounded over section_args.get('end_round', 0.02) of the length
    and closed with quads.
    """
    if smooth:
        profiles = smooth_profiles(profiles, smooth)
    length = profiles["dims"][0]
    clearance = section_args.pop("clearance", 0.14)
    end = section_args.pop("end_round", 0.02) * length  # Depth of the rounded nose and tail.
    rings = []
    for k in range(stations + 1):
        t = k / stations
        # Slightly denser stations at the ends where the shape turns fastest.
        t = 0.5 - 0.5 * math.cos(math.pi * t)
        x = length * (0.002 + 0.996 * t)  # Not the very tip: the end ring closes with a small cap.
        top = lerp_table(profiles["side_profile"], x, "top")
        hw = lerp_table(profiles["plan"], x, "half_width") if "plan" in profiles else profiles["dims"][1] / 2
        zb = max(clearance, lerp_table(profiles["side_profile"], x, "bottom"))
        zb = min(zb, top - 0.02)
        hw = max(hw, 0.01)
        if end > 0:
            # Round the nose and tail: shrink the section towards its middle
            # along a quarter ellipse over the last `end` of the length. The
            # factor has zero slope where it starts, so no crease shows there.
            d = min(x, length - x)
            f = math.sqrt(max(0.0, 1 - (1 - min(d, end) / end) ** 2))
            zc = (zb + top) / 2
            hw, zb, top = hw * f, zc - (zc - zb) * f, zc + (top - zc) * f
        ring2d = section(hw, zb, top, t) if section else superellipse_section(hw, zb, top, **section_args)
        y = -length / 2 + x
        rings.append([(px, y, pz) for px, pz in ring2d])
    return loft(name, rings)


# --- Modifiers and shading -----------------------------------------------


def shade_smooth(ob, angle=35):
    """Smooth shading with sharp edges kept above angle degrees."""
    me = ob.data
    for p in me.polygons:
        p.use_smooth = True
    bpy.context.view_layer.objects.active = ob
    ob.select_set(True)
    for op in ("shade_smooth_by_angle", "shade_auto_smooth"):
        try:
            getattr(bpy.ops.object, op)(angle=math.radians(angle))
            break
        except (RuntimeError, AttributeError, TypeError):
            continue
    ob.select_set(False)
    return ob


def subsurf(ob, levels=2, render_levels=None):
    m = ob.modifiers.new("Subdivision", "SUBSURF")
    m.levels = levels
    m.render_levels = render_levels if render_levels is not None else levels
    return m


def bevel(ob, width=0.002, segments=3, angle=30):
    """Rounded hard edges: real objects have no razor edges, and a bevel
    catches the highlight that makes a part read as solid."""
    m = ob.modifiers.new("Bevel", "BEVEL")
    m.width = width
    m.segments = segments
    m.limit_method = "ANGLE"
    m.angle_limit = math.radians(angle)
    m.harden_normals = True
    return m


def weighted_normals(ob):
    m = ob.modifiers.new("WeightedNormal", "WEIGHTED_NORMAL")
    m.keep_sharp = True
    return m


def solidify(ob, thickness=0.003, offset=-1):
    m = ob.modifiers.new("Solidify", "SOLIDIFY")
    m.thickness = thickness
    m.offset = offset
    return m


def mirror_x(ob):
    m = ob.modifiers.new("Mirror", "MIRROR")
    m.use_axis = (True, False, False)
    m.use_clip = True
    return m


def apply_all(ob):
    bpy.context.view_layer.objects.active = ob
    for m in list(ob.modifiers):
        bpy.ops.object.modifier_apply(modifier=m.name)


# --- Materials -----------------------------------------------------------


def _bsdf(name):
    mat = bpy.data.materials.get(name) or bpy.data.materials.new(name)
    mat.use_nodes = True
    return mat, mat.node_tree.nodes.get("Principled BSDF")


def _set(node, key, value):
    if key in node.inputs:
        node.inputs[key].default_value = value


def car_paint(name="Paint", color=(0.02, 0.05, 0.12), metallic=0.6, roughness=0.32, coat=1.0):
    mat, p = _bsdf(name)
    _set(p, "Base Color", (*color, 1))
    _set(p, "Metallic", metallic)
    _set(p, "Roughness", roughness)
    _set(p, "Coat Weight", coat)
    _set(p, "Coat Roughness", 0.03)
    return mat


def glass(name="Glass", tint=(0.05, 0.06, 0.07), roughness=0.02, ior=1.5):
    mat, p = _bsdf(name)
    _set(p, "Base Color", (*tint, 1))
    _set(p, "Roughness", roughness)
    _set(p, "IOR", ior)
    _set(p, "Transmission Weight", 1.0)
    return mat


def simple(name, color, metallic=0.0, roughness=0.5):
    mat, p = _bsdf(name)
    _set(p, "Base Color", (*color, 1))
    _set(p, "Metallic", metallic)
    _set(p, "Roughness", roughness)
    return mat


def emissive(name, color=(1, 1, 1), strength=8.0):
    mat, p = _bsdf(name)
    _set(p, "Base Color", (*color, 1))
    _set(p, "Emission Color", (*color, 1))
    _set(p, "Emission Strength", strength)
    return mat


def assign(ob, mat):
    if ob.data.materials:
        ob.data.materials[0] = mat
    else:
        ob.data.materials.append(mat)
    return ob


# --- Studio and renders --------------------------------------------------


def studio(size=30.0, floor_color=(0.55, 0.56, 0.58)):
    """A curved floor-to-wall cyclorama and a soft three-light rig. Names
    start with 'studio' so atlas_blender_qa.py leaves them out."""
    col = collection("Studio")
    bm = bmesh.new()
    r, steps = size * 0.15, 12
    prof = [(-size / 2, 0.0)]
    for i in range(steps + 1):
        a = math.pi / 2 * i / steps
        prof.append((size / 2 - r + r * math.sin(a), r - r * math.cos(a)))
    prof.append((size / 2, size / 2))
    rows = []
    for x in (-size / 2, size / 2):
        rows.append([bm.verts.new((x, y, z)) for y, z in prof])
    for i in range(len(prof) - 1):
        bm.faces.new((rows[0][i], rows[1][i], rows[1][i + 1], rows[0][i + 1]))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    me = bpy.data.meshes.new("studio_cyc")
    bm.to_mesh(me)
    bm.free()
    cyc = bpy.data.objects.new("studio_cyc", me)
    link(cyc, col)
    for p in me.polygons:
        p.use_smooth = True
    assign(cyc, simple("studio_floor", floor_color, roughness=0.6))
    for name, loc, energy, size_l in (
        ("studio_key", (-4.0, -5.0, 6.0), 1500, 4.0),
        ("studio_fill", (5.0, -2.0, 3.0), 500, 5.0),
        ("studio_rim", (2.0, 6.0, 5.0), 1200, 3.0),
        ("studio_top", (0.0, 0.0, 8.0), 900, 6.0),
    ):
        light = bpy.data.lights.new(name, "AREA")
        light.energy = energy
        light.size = size_l
        ob = bpy.data.objects.new(name, light)
        ob.location = loc
        direction = Vector((0, 0, 0.6)) - Vector(loc)
        ob.rotation_euler = direction.to_track_quat("-Z", "Y").to_euler()
        link(ob, col)
    world = bpy.data.worlds.new("studio_world")
    world.use_nodes = True
    bg = world.node_tree.nodes.get("Background")
    bg.inputs["Color"].default_value = (0.8, 0.82, 0.85, 1)
    bg.inputs["Strength"].default_value = 0.35
    bpy.context.scene.world = world
    return cyc


STANDARD_VIEWS = {
    # name: (camera position as a multiple of the object size, focal length)
    "front34": ((-0.95, -1.25, 0.42), 70),
    "rear34": ((0.95, 1.25, 0.45), 70),
    "side": ((1.9, 0.0, 0.25), 85),
    "front": ((0.0, -2.2, 0.28), 85),
    "rear": ((0.0, 2.2, 0.3), 85),
    "top": ((0.0, 0.0, 2.6), 60),
}


def look_from(cam_ob, target):
    direction = Vector(target) - cam_ob.location
    cam_ob.rotation_euler = direction.to_track_quat("-Z", "Y").to_euler()


def render_views(out_dir, length, height, views=None, resolution=(1600, 1000), samples=96, engine="CYCLES", extra=None):
    """Render the standard views (and extra {name: (location, target, lens)})
    to out_dir/<name>.png. Returns the written paths."""
    scene = bpy.context.scene
    scene.render.engine = engine
    if engine == "CYCLES":
        scene.cycles.samples = samples
        scene.cycles.use_denoising = True
    scene.render.resolution_x, scene.render.resolution_y = resolution
    scene.view_settings.view_transform = "AgX" if "AgX" in [v.identifier for v in scene.view_settings.bl_rna.properties["view_transform"].enum_items] else "Filmic"
    os.makedirs(out_dir, exist_ok=True)
    cam_data = bpy.data.cameras.new("studio_camera")
    cam = bpy.data.objects.new("studio_camera", cam_data)
    link(cam)
    scene.camera = cam
    target = (0, 0, height * 0.45)
    shots = {}
    for name in views or STANDARD_VIEWS:
        (fx, fy, fz), lens = STANDARD_VIEWS[name]
        s = length * 1.6
        shots[name] = ((fx * s, fy * s, max(0.2, fz * s)), target, lens)
    shots.update(extra or {})
    paths = []
    for name, (loc, tgt, lens) in shots.items():
        cam.location = Vector(loc)
        cam_data.lens = lens
        look_from(cam, tgt)
        if name == "top":
            cam.rotation_euler = (0, 0, 0)
        path = os.path.abspath(os.path.join(out_dir, name + ".png"))
        scene.render.filepath = path
        bpy.ops.render.render(write_still=True)
        paths.append(path)
    return paths


def contact_sheet(paths, out_path, columns=3, cell=(800, 500)):
    """One image with several renders side by side, for a single look."""
    import numpy as np

    imgs = []
    for p in paths:
        im = bpy.data.images.load(os.path.abspath(p), check_existing=False)
        w, h = im.size
        px = np.empty(w * h * 4, np.float32)
        im.pixels.foreach_get(px)
        bpy.data.images.remove(im)
        a = px.reshape(h, w, 4)
        yi = (np.arange(cell[1]) * h / cell[1]).astype(int)
        xi = (np.arange(cell[0]) * w / cell[0]).astype(int)
        imgs.append(a[yi][:, xi])
    rows = math.ceil(len(imgs) / columns)
    sheet = np.ones((rows * cell[1], columns * cell[0], 4), np.float32)
    for i, a in enumerate(imgs):
        r, c = divmod(i, columns)
        y0 = (rows - 1 - r) * cell[1]
        sheet[y0:y0 + cell[1], c * cell[0]:(c + 1) * cell[0]] = a
    out = bpy.data.images.new("sheet", sheet.shape[1], sheet.shape[0], alpha=True)
    out.pixels.foreach_set(sheet.ravel())
    out.filepath_raw = os.path.abspath(out_path)
    out.file_format = "PNG"
    out.save()
    bpy.data.images.remove(out)
    return out_path


# =========================================================================
# Shaping by region: how a modeller moves a surface ("raise the front
# fender peak 4 cm") instead of pushing single vertices.
# =========================================================================

# Regions in normalised coordinates of the object's cage: t along the
# length (0 front, 1 rear), s across (0 centre line, 1 widest), h up
# (0 lowest, 1 highest). Each value is a (start, end) range; the move fades
# out smoothly over the falloff outside it.
CAR_REGIONS = {
    "nose": {"t": (0.0, 0.08)},
    "front_bumper": {"t": (0.0, 0.1), "h": (0.0, 0.45)},
    "hood": {"t": (0.06, 0.3), "h": (0.45, 1.0), "s": (0.0, 0.75)},
    "front_fender": {"t": (0.08, 0.3), "s": (0.65, 1.0), "h": (0.35, 0.75)},
    "front_fender_peak": {"t": (0.1, 0.26), "s": (0.55, 0.95), "h": (0.5, 0.8)},
    "cowl": {"t": (0.28, 0.36), "h": (0.5, 0.85)},
    "windshield": {"t": (0.32, 0.46), "h": (0.6, 1.0), "s": (0.0, 0.8)},
    "roof": {"t": (0.42, 0.7), "h": (0.85, 1.0)},
    "greenhouse": {"t": (0.34, 0.8), "h": (0.62, 1.0)},
    "door": {"t": (0.32, 0.62), "s": (0.75, 1.0), "h": (0.2, 0.62)},
    "shoulder": {"t": (0.25, 0.9), "s": (0.75, 1.0), "h": (0.5, 0.66)},
    "sill": {"t": (0.25, 0.75), "s": (0.75, 1.0), "h": (0.0, 0.25)},
    "rear_haunch": {"t": (0.62, 0.88), "s": (0.7, 1.0), "h": (0.35, 0.75)},
    "rear_window": {"t": (0.66, 0.86), "h": (0.62, 1.0), "s": (0.0, 0.8)},
    "deck": {"t": (0.82, 0.97), "h": (0.5, 0.8)},
    "tail": {"t": (0.9, 1.0)},
    "rear_bumper": {"t": (0.9, 1.0), "h": (0.0, 0.5)},
    "front": {"t": (0.0, 0.5)},
    "rear": {"t": (0.5, 1.0)},
    "top": {"h": (0.6, 1.0)},
    "bottom": {"h": (0.0, 0.3)},
    "sides": {"s": (0.7, 1.0)},
}


def _smoothstep(x):
    x = min(1.0, max(0.0, x))
    return x * x * (3 - 2 * x)


def _window(x, lo, hi, fall):
    """1 inside [lo, hi], fading to 0 over fall outside with zero slope at
    both ends, so the move leaves no crease."""
    if x < lo:
        return _smoothstep(1 - (lo - x) / fall) if fall > 0 else 0.0
    if x > hi:
        return _smoothstep(1 - (x - hi) / fall) if fall > 0 else 0.0
    return 1.0


def _region(region):
    if isinstance(region, str):
        if region not in CAR_REGIONS:
            raise ValueError(f"unknown region {region!r}; use one of {', '.join(CAR_REGIONS)} or a dict of t/s/h ranges")
        return CAR_REGIONS[region]
    return region


def _cage_frame(ob, front="-Y"):
    """Bounds of the cage in object space and a function mapping a local
    vertex to normalised (t, s, h)."""
    co = [v.co for v in ob.data.vertices]
    lo = Vector((min(c.x for c in co), min(c.y for c in co), min(c.z for c in co)))
    hi = Vector((max(c.x for c in co), max(c.y for c in co), max(c.z for c in co)))
    size = hi - lo
    la = 1 if front[1] == "Y" else 0
    wa = 1 - la
    sign = -1 if front[0] == "-" else 1
    mid_w = (lo[wa] + hi[wa]) / 2
    half_w = max(size[wa] / 2, 1e-9)

    def tsh(c):
        t = (c[la] - lo[la]) / max(size[la], 1e-9)
        if sign > 0:
            t = 1 - t
        return t, (c[wa] - mid_w) / half_w, (c.z - lo.z) / max(size.z, 1e-9)

    return lo, hi, size, la, wa, tsh


def region_weights(ob, region, falloff=0.08, min_falloff_m=0.2, front="-Y"):
    """Weight 0-1 per cage vertex for a region (name or dict of t/s/h
    ranges). The falloff is at least min_falloff_m metres so a move never
    makes a narrow ridge."""
    spec = _region(region)
    lo, hi, size, la, wa, tsh = _cage_frame(ob, front)
    scale = ob.matrix_world.to_scale()
    fall_t = max(falloff, min_falloff_m / max(size[la] * abs(scale[la]), 1e-9))
    fall_s = max(falloff, min_falloff_m / max(size[wa] / 2 * abs(scale[wa]), 1e-9))
    fall_h = max(falloff, min_falloff_m / max(size.z * abs(scale.z), 1e-9))
    out = []
    for v in ob.data.vertices:
        t, s, h = tsh(v.co)
        w = 1.0
        if "t" in spec:
            w *= _window(t, *spec["t"], fall_t)
        if "s" in spec:
            w *= _window(abs(s), *spec["s"], fall_s)
        if "h" in spec:
            w *= _window(h, *spec["h"], fall_h)
        out.append(w)
    return out


def shape(ob, region, move=(0.0, 0.0, 0.0), scale=None, falloff=0.08, symmetric=True, front="-Y"):
    """Move a region of an object's cage smoothly, the way a modeller pulls
    a soft selection: shape(body, "front_fender_peak", move=(0.02, 0, 0.03)).

    region: a name from CAR_REGIONS or a dict such as
    {"t": (0.2, 0.3), "h": (0.5, 1.0)} (the QA report suggests these).
    move: metres in world axes. With symmetric (a body mirrored about the
    centre line) the sideways part pushes both sides outward for a
    positive value and inward for a negative one.
    scale: (sx, sy, sz) about the region's own centre, for widening or
    flattening a region (sx 1.05 is 5% wider).
    Returns (vertices moved, largest move in mm). Look at the result in the
    zebra mode: a good move leaves the stripes smooth.
    """
    spec = _region(region)
    w = region_weights(ob, spec, falloff, front=front)
    lo, hi, size, la, wa, tsh = _cage_frame(ob, front)
    inv = ob.matrix_world.to_3x3().inverted()
    mv = inv @ Vector(move)
    mid_w = (lo[wa] + hi[wa]) / 2
    center = Vector((0, 0, 0))
    total = 0.0
    if scale:
        for v, wi in zip(ob.data.vertices, w):
            center += v.co * wi
            total += wi
        center = center / total if total else center
    moved, largest = 0, 0.0
    for v, wi in zip(ob.data.vertices, w):
        if wi <= 1e-4:
            continue
        d = mv.copy()
        if symmetric and abs(d[wa]) > 0:
            side = 1 if v.co[wa] >= mid_w else -1
            d[wa] = d[wa] * side if abs(v.co[wa] - mid_w) > 1e-6 else 0.0
        if scale:
            rel = v.co - center
            if symmetric:
                rel[wa] = v.co[wa] - mid_w
            d += Vector((rel.x * (scale[0] - 1), rel.y * (scale[1] - 1), rel.z * (scale[2] - 1)))
        step = d * wi
        v.co += step
        moved += 1
        largest = max(largest, (ob.matrix_world.to_3x3() @ step).length)
    ob.data.update()
    print(f"shape {region if isinstance(region, str) else spec}: {moved} vertices, up to {largest * 1000:.0f} mm")
    return moved, round(largest * 1000)


def relax(ob, region=None, iterations=4, factor=0.5, keep_boundary=True, front="-Y"):
    """Even out a region (Laplacian smoothing) to remove dents and waves the
    zebra view shows. Open edges and the centre line stay put."""
    me = ob.data
    w = region_weights(ob, region, front=front) if region else [1.0] * len(me.vertices)
    bm = bmesh.new()
    bm.from_mesh(me)
    bm.verts.ensure_lookup_table()
    lo, hi, size, la, wa, tsh = _cage_frame(ob, front)
    mid_w = (lo[wa] + hi[wa]) / 2
    for _ in range(iterations):
        new = {}
        for v in bm.verts:
            wi = w[v.index] * factor
            if wi <= 1e-4 or not v.link_edges:
                continue
            if keep_boundary and v.is_boundary:
                continue
            avg = sum((e.other_vert(v).co for e in v.link_edges), Vector()) / len(v.link_edges)
            co = v.co.lerp(avg, wi)
            if abs(v.co[wa] - mid_w) < 1e-5:
                co[wa] = v.co[wa]  # Stay on the centre line.
            new[v] = co
        for v, co in new.items():
            v.co = co
    bm.to_mesh(me)
    bm.free()
    me.update()
    return ob


# =========================================================================
# Fitting parts to a surface: openings, lenses, glass, gaps, seating.
# =========================================================================

# Views for 2D outlines: the ray direction into the object and the world
# axes of the outline's (u, v) coordinates. "front" looks at the front
# (-Y side) with u = x and v = z; "right" looks at the +X side with u = y
# and v = z; "top" looks down with u = x and v = y.
VIEWS = {
    "front": (Vector((0, 1, 0)), 0, 2),
    "rear": (Vector((0, -1, 0)), 0, 2),
    "right": (Vector((-1, 0, 0)), 1, 2),
    "left": (Vector((1, 0, 0)), 1, 2),
    "top": (Vector((0, 0, -1)), 0, 1),
}


class _suppress:
    """Ignore API differences between Blender versions."""

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return exc[0] is not None and issubclass(exc[0], (TypeError, AttributeError, ValueError, RuntimeError, KeyError))


def ellipse(cu, cv, a, b, n=48, angle=0.0):
    """Closed outline: an ellipse centred at (cu, cv) with radii a, b."""
    ca, sa = math.cos(angle), math.sin(angle)
    out = []
    for i in range(n):
        t = 2 * math.pi * i / n
        x, y = a * math.cos(t), b * math.sin(t)
        out.append((cu + x * ca - y * sa, cv + x * sa + y * ca))
    return out


def rounded_rect(cu, cv, w, h, r, n=64, angle=0.0):
    """Closed outline: a w x h rectangle with corner radius r."""
    r = min(r, w / 2, h / 2)
    corners = ((w / 2 - r, h / 2 - r, 0), (-w / 2 + r, h / 2 - r, 90), (-w / 2 + r, -h / 2 + r, 180), (w / 2 - r, -h / 2 + r, 270))
    per = max(2, n // 4)
    pts = []
    for x0, y0, a0 in corners:
        for i in range(per):
            a = math.radians(a0 + 90 * i / (per - 1))
            pts.append((x0 + r * math.cos(a), y0 + r * math.sin(a)))
    ca, sa = math.cos(angle), math.sin(angle)
    return [(cu + x * ca - y * sa, cv + x * sa + y * ca) for x, y in pts]


def smooth_outline(points, n=64, closed=True):
    """Resample a hand-placed outline (a few key points traced from a
    reference) into n evenly spaced points on a Catmull-Rom curve, so the
    shape has no corners where none were meant."""
    P = [Vector((p[0], p[1], 0)) for p in points]
    m = len(P)
    if m < 2 or closed and m < 3:
        raise ValueError("an outline needs at least 3 points (2 for an open line)")
    dense = []
    segs = m if closed else m - 1
    for i in range(segs):
        p0 = P[(i - 1) % m] if closed or i > 0 else P[0]
        p1, p2 = P[i], P[(i + 1) % m]
        p3 = P[(i + 2) % m] if closed or i + 2 < m else P[-1]
        for k in range(16):
            t = k / 16
            dense.append(0.5 * (2 * p1 + (p2 - p0) * t + (2 * p0 - 5 * p1 + 4 * p2 - p3) * t * t + (3 * p1 - p0 - 3 * p2 + p3) * t ** 3))
    ring = dense + [dense[0] if closed else P[-1]]
    lengths = [0.0]
    for a, b in zip(ring, ring[1:]):
        lengths.append(lengths[-1] + (b - a).length)
    total = lengths[-1]
    out = []
    j = 0
    for k in range(n):
        target = total * k / (n if closed else n - 1)
        while j < len(lengths) - 2 and lengths[j + 1] < target:
            j += 1
        seg = max(lengths[j + 1] - lengths[j], 1e-12)
        p = ring[j].lerp(ring[j + 1], min(1.0, (target - lengths[j]) / seg))
        out.append((p.x, p.y))
    return out


def mirror_outline(points, view="front"):
    """The same outline on the other side of the centre line: u becomes -u
    in the front, rear and top views; a side outline keeps its (y, z) and
    is used with the other side view."""
    if view in ("front", "rear", "top"):
        return [(-u, v) for u, v in reversed(points)]
    return list(points)


def other_side(view):
    return {"left": "right", "right": "left"}.get(view, view)


def _mirror_name(name):
    if name.endswith("_R"):
        return name[:-2] + "_L"
    if name.endswith("_L"):
        return name[:-2] + "_R"
    return name + "_M"


def surface_bvh(ob, with_booleans=False):
    """BVH of the evaluated surface, in object space. Boolean cuts are left
    out by default, so parts land on the skin, not inside an opening."""
    from mathutils.bvhtree import BVHTree

    off = []
    if not with_booleans:
        for m in ob.modifiers:
            if m.type == "BOOLEAN" and m.show_viewport:
                m.show_viewport = False
                off.append(m)
    try:
        deps = bpy.context.evaluated_depsgraph_get()
        deps.update()
        return BVHTree.FromObject(ob, deps)
    finally:
        for m in off:
            m.show_viewport = True


def _world_bounds(ob):
    pts = [ob.matrix_world @ Vector(c) for c in ob.bound_box]
    lo = Vector((min(p.x for p in pts), min(p.y for p in pts), min(p.z for p in pts)))
    hi = Vector((max(p.x for p in pts), max(p.y for p in pts), max(p.z for p in pts)))
    return lo, hi


def project(ob, points, view="front", bvh=None):
    """Cast each (u, v) point onto the object's surface from the view.
    Returns [(location, normal)] in world space, None for a miss."""
    d, ua, va = VIEWS[view]
    bvh = bvh or surface_bvh(ob)
    lo, hi = _world_bounds(ob)
    mw = ob.matrix_world
    inv = mw.inverted()
    nmat = mw.to_3x3().inverted().transposed()
    axis = next(i for i in range(3) if abs(d[i]) > 0.5)
    dir_o = (inv.to_3x3() @ d).normalized()
    out = []
    for u, v in points:
        origin = Vector((0.0, 0.0, 0.0))
        origin[ua], origin[va] = u, v
        origin[axis] = lo[axis] - 1.0 if d[axis] > 0 else hi[axis] + 1.0
        loc, nor, _, _ = bvh.ray_cast(inv @ origin, dir_o)
        out.append(None if loc is None else (mw @ loc, (nmat @ nor).normalized()))
    return out


def _need_hits(hits, what):
    missed = sum(1 for h in hits if h is None)
    if missed:
        raise ValueError(f"{what}: {missed} of {len(hits)} outline points miss the surface; move the outline onto the body "
                         f"(look at the view the outline is drawn in)")


def _mesh_object(name, bm, col=None, smooth=True):
    me = bpy.data.meshes.new(name)
    bm.to_mesh(me)
    bm.free()
    ob = bpy.data.objects.new(name, me)
    link(ob, col)
    if smooth:
        for p in me.polygons:
            p.use_smooth = True
    return ob


def _dense(outline, n=48):
    return smooth_outline(outline, n=max(n, len(outline))) if len(outline) < n // 2 else list(outline)


def _centre(pts):
    return sum(p[0] for p in pts) / len(pts), sum(p[1] for p in pts) / len(pts)


def _shrink(pts, by):
    cu, cv = _centre(pts)
    out = []
    for u, v in pts:
        du, dv = u - cu, v - cv
        r = math.hypot(du, dv) or 1.0
        out.append((u - du / r * by, v - dv / r * by))
    return out


def surface_patch(body, outline, view="front", name="Patch", offset=0.0, thickness=0.003, rings=None, material=None):
    """A shell that follows the body surface inside an outline: a lens, a
    glass pane, a flush handle, a trim plate. Edge loops follow the outline
    (rings shrinking towards its centre), as a modeller would lay them.

    outline: closed (u, v) points in the view's plane (see VIEWS), from
    ellipse, rounded_rect or smooth_outline. The outline should be roughly
    convex around its centre. offset: metres along the surface normal
    (-0.002 is a lens just below the paint). thickness: solidified inward.
    """
    pts = _dense(outline, 48)
    if len(pts) % 2:
        pts = pts[:-1]
    cu, cv = _centre(pts)
    span = max(max(abs(p[0] - cu) for p in pts), max(abs(p[1] - cv) for p in pts))
    K = rings or max(3, min(12, int(span / 0.012)))
    flat = [(cu + (u - cu) * (1 - k / K), cv + (v - cv) * (1 - k / K)) for k in range(K) for u, v in pts] + [(cu, cv)]
    hits = project(body, flat, view)
    _need_hits(hits, name)
    bm = bmesh.new()
    verts = [bm.verts.new(loc + nor * offset) for loc, nor in hits]
    n = len(pts)
    for k in range(K - 1):
        for i in range(n):
            j = (i + 1) % n
            bm.faces.new((verts[k * n + i], verts[k * n + j], verts[(k + 1) * n + j], verts[(k + 1) * n + i]))
    last = (K - 1) * n
    for i in range(n):
        bm.faces.new((verts[last + i], verts[last + (i + 1) % n], verts[-1]))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    d = VIEWS[view][0]
    if sum(f.normal.dot(-d) for f in bm.faces) < 0:
        bmesh.ops.reverse_faces(bm, faces=list(bm.faces))
    ob = _mesh_object(name, bm)
    if thickness:
        solidify(ob, thickness, offset=-1)
    if material:
        assign(ob, material)
    return ob


def _prism(name, top, bottom, col=None):
    """Closed solid between two rings of equal count."""
    bm = bmesh.new()
    a = [bm.verts.new(p) for p in top]
    b = [bm.verts.new(p) for p in bottom]
    n = len(a)
    for i in range(n):
        j = (i + 1) % n
        bm.faces.new((a[i], a[j], b[j], b[i]))
    bm.faces.new(list(reversed(a)))
    bm.faces.new(b)
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    return _mesh_object(name, bm, col, smooth=False)


def _hide_helper(ob):
    ob.display_type = "WIRE"
    ob.hide_render = True
    with _suppress():
        ob.visible_camera = False
        ob.visible_shadow = False
    return ob


def _evaluated_size(ob):
    deps = bpy.context.evaluated_depsgraph_get()
    deps.update()
    ev = ob.evaluated_get(deps)
    me = ev.to_mesh()
    n = len(me.polygons)
    dims = Vector(ev.dimensions)
    ev.to_mesh_clear()
    return n, dims


def _boolean(body, cutter):
    """Add a Boolean cut and check it: a cut that removes most of the body
    or changes its size (a bad cutter, a self-intersection) is taken back
    with an error instead of leaving a broken model."""
    before = _evaluated_size(body)
    m = body.modifiers.new(cutter.name, "BOOLEAN")
    m.operation = "DIFFERENCE"
    with _suppress():
        m.solver = "EXACT"
    m.object = cutter
    # Keep cuts above weighted normals, which must see the final faces.
    names = [x.name for x in body.modifiers]
    for i, x in enumerate(body.modifiers):
        if x.type == "WEIGHTED_NORMAL" and i < names.index(m.name):
            with _suppress():
                bpy.context.view_layer.objects.active = body
                bpy.ops.object.modifier_move_to_index(modifier=m.name, index=i)
            break
    after = _evaluated_size(body)
    shrunk = any(after[1][k] < before[1][k] * 0.97 - 0.01 for k in range(3))
    if after[0] < before[0] * 0.7 or shrunk:
        body.modifiers.remove(m)
        bpy.data.objects.remove(cutter)
        raise ValueError(f"the cut {cutter.name} broke {body.name} ({before[0]} -> {after[0]} faces, size "
                         f"{tuple(round(x, 3) for x in before[1])} -> {tuple(round(x, 3) for x in after[1])}); it was removed. "
                         "Check the outline: it must lie on the surface, not cross itself, and not run off the edge of the body")
    return m


def recess(body, outline, view="front", depth=0.04, name="cutter", outside=0.05):
    """Cut an opening into the body along the view: a Boolean DIFFERENCE
    (exact solver) with a prism of the outline from outside the skin to
    depth metres inside it. The cutter is hidden and named cutter_*, which
    the QA script leaves out. Returns the cutter."""
    pts = _dense(outline, 64)
    hits = project(body, pts, view)
    _need_hits(hits, name)
    d = VIEWS[view][0]
    cname = name if name.startswith("cutter") else "cutter_" + name
    cut = _hide_helper(_prism(cname, [loc - d * outside for loc, _ in hits], [loc + d * depth for loc, _ in hits], collection("Cutters")))
    _boolean(body, cut)
    return cut


def housing(body, outline, view="front", depth=0.04, name="Housing", material=None, inset=0.0015):
    """The inside of an opening: walls and a back plate, dark, so a cut
    light or intake reads as deep instead of hollow."""
    pts = _shrink(_dense(outline, 64), inset)
    hits = project(body, pts, view)
    _need_hits(hits, name)
    d = VIEWS[view][0]
    bm = bmesh.new()
    top = [bm.verts.new(loc + d * 0.001) for loc, _ in hits]
    back = [bm.verts.new(loc + d * depth * 0.96) for loc, _ in hits]
    n = len(top)
    for i in range(n):
        j = (i + 1) % n
        bm.faces.new((top[i], top[j], back[j], back[i]))
    mid = bm.verts.new(sum((v.co for v in back), Vector()) / n)
    for i in range(n):
        bm.faces.new((back[(i + 1) % n], back[i], mid))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    ob = _mesh_object(name, bm)
    solidify(ob, 0.0015, offset=1)
    assign(ob, material or material_preset("plastic_black"))
    return ob


def tube(name, points, radius=0.004, segments=12, closed=False, normals=None, flat=1.0, material=None):
    """A swept tube along a 3D polyline (LED bars, trim, seals, cables).
    flat scales the section along the given normals: below 1 a ribbon,
    above 1 a deep blade (a panel-gap cutter)."""
    P = [Vector(p) for p in points]
    if len(P) < 2:
        raise ValueError("a tube needs two points or more")
    bm = bmesh.new()
    rings = []
    prev = None
    count = len(P)
    for i, p in enumerate(P):
        a = P[i - 1] if (i > 0 or closed) else p
        b = P[(i + 1) % count] if (i < count - 1 or closed) else p
        t = (b - a).normalized()
        if normals:
            n0 = Vector(normals[i])
        else:
            n0 = prev or (Vector((0, 0, 1)) if abs(t.z) < 0.9 else Vector((1, 0, 0)))
        n0 = (n0 - t * n0.dot(t)).normalized()
        prev = n0
        bv = t.cross(n0).normalized()
        rings.append([bm.verts.new(p + (n0 * math.cos(2 * math.pi * k / segments) * flat + bv * math.sin(2 * math.pi * k / segments)) * radius)
                      for k in range(segments)])
    pairs = list(zip(rings, rings[1:])) + ([(rings[-1], rings[0])] if closed else [])
    for r1, r2 in pairs:
        for k in range(segments):
            j = (k + 1) % segments
            bm.faces.new((r1[k], r1[j], r2[j], r2[k]))
    if not closed:
        bm.faces.new(list(reversed(rings[0])))
        bm.faces.new(rings[-1])
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    ob = _mesh_object(name, bm)
    if material:
        assign(ob, material)
    return ob


def _perp(d, angle):
    a = Vector((1, 0, 0)) if abs(d.x) < 0.9 else Vector((0, 0, 1))
    u = d.cross(a).normalized()
    v = d.cross(u).normalized()
    return u * math.cos(angle) + v * math.sin(angle)


def _sphere(name, location, radius, scale=(1, 1, 1), material=None):
    bm = bmesh.new()
    bmesh.ops.create_uvsphere(bm, u_segments=24, v_segments=12, radius=radius)
    for v in bm.verts:
        v.co = Vector((v.co.x * scale[0], v.co.y * scale[1], v.co.z * scale[2])) + Vector(location)
    ob = _mesh_object(name, bm)
    if material:
        assign(ob, material)
    return ob


def light_unit(body, name, outline, view="front", depth=0.05, elements=(), lens_offset=-0.0015, mirror=False,
               lens_material=None, housing_material=None, light_color=(1.0, 0.97, 0.92), strength=12.0):
    """A complete light set into the body: the opening is cut, a dark
    housing fills it, the elements glow inside, and a clear lens closes it
    flush, following the body's curve.

    outline: the light's shape in the view's (u, v) plane. elements: dicts
    in the same coordinates, placed behind the lens at "inset" metres
    (default 40% of depth):
      {"kind": "bar", "points": [(u, v), ...], "radius": 0.004}
      {"kind": "dots", "points": [(u, v), ...], "radius": 0.007}
      {"kind": "strip", "points": [(u, v), ...], "width": 0.012}
      {"kind": "projector", "center": (u, v), "radius": 0.03}
      plus optional "color", "strength", "inset".
    mirror: also build the unit on the other side of the centre line.
    Returns {"cutter", "housing", "lens", "elements"}, each a list of two
    when mirrored.
    """
    first = _light_unit_one(body, name, outline, view, depth, elements, lens_offset, lens_material, housing_material, light_color, strength)
    if not mirror:
        return first
    flip = view in ("front", "rear", "top")
    els = []
    for e in elements:
        e2 = dict(e)
        if "points" in e and flip:
            e2["points"] = [(-u, v) for u, v in e["points"]]
        if "center" in e and flip:
            e2["center"] = (-e["center"][0], e["center"][1])
        els.append(e2)
    second = _light_unit_one(body, _mirror_name(name), mirror_outline(outline, view), other_side(view), depth, els, lens_offset,
                             lens_material, housing_material, light_color, strength)
    return {k: [first[k], second[k]] for k in first}


def _light_unit_one(body, name, outline, view, depth, elements, lens_offset, lens_material, housing_material, light_color, strength):
    d = VIEWS[view][0]
    cut = recess(body, outline, view, depth, name="cutter_" + name)
    hs = housing(body, outline, view, depth, name=name + "_Housing", material=housing_material)
    lens = surface_patch(body, outline, view, name=name + "_Lens", offset=lens_offset, thickness=0.003,
                         material=lens_material or material_preset("lens"))
    lens_bvh = surface_bvh(lens)
    parts = []
    for i, e in enumerate(elements):
        kind = e.get("kind", "bar")
        inset = e.get("inset", depth * 0.4)
        mat = emissive(f"{name}_LED", e.get("color", light_color), e.get("strength", strength))
        ename = f"{name}_{kind.capitalize()}{i + 1}"
        if kind in ("bar", "strip", "dots"):
            hits = project(lens, e["points"], view, lens_bvh)
            _need_hits(hits, ename)
            pts3 = [loc + d * inset for loc, _ in hits]
            if kind == "dots":
                r = e.get("radius", 0.007)
                sq = [1.0, 1.0, 1.0]
                sq[next(k for k in range(3) if abs(d[k]) > 0.5)] = 0.5
                parts += [_sphere(f"{ename}_{k + 1}", p, r, sq, mat) for k, p in enumerate(pts3)]
            elif kind == "strip":
                parts.append(tube(ename, pts3, radius=e.get("width", 0.012) / 2, segments=12, normals=[-d] * len(pts3), flat=0.18, material=mat))
            else:
                if len(pts3) < 6:
                    pts3 = [loc + d * inset for loc, _ in project(lens, smooth_outline(e["points"], n=24, closed=False), view, lens_bvh) if loc is not None]
                parts.append(tube(ename, pts3, radius=e.get("radius", 0.004), segments=12, material=mat))
        elif kind == "projector":
            hit = project(lens, [e["center"]], view, lens_bvh)[0]
            if hit is None:
                raise ValueError(f"{ename}: the centre misses the lens")
            r = e.get("radius", 0.03)
            c = hit[0] + d * inset
            ring_pts = [c + _perp(d, 2 * math.pi * k / 48) * r for k in range(48)]
            parts.append(tube(ename + "_Ring", ring_pts, radius=r * 0.12, segments=10, closed=True, material=material_preset("chrome")))
            sq = [1.0, 1.0, 1.0]
            sq[next(k for k in range(3) if abs(d[k]) > 0.5)] = 0.45
            parts.append(_sphere(ename + "_Lens", c - d * r * 0.1, r * 0.85, sq, material_preset("lens")))
            back = [c + d * r * 0.6 + _perp(d, 2 * math.pi * k / 48) * r * 1.2 for k in range(48)]
            parts.append(tube(ename + "_Glow", back, radius=r * 0.06, segments=8, closed=True, material=mat))
        else:
            raise ValueError(f"unknown element kind {kind!r}: bar, strip, dots or projector")
    return {"cutter": cut, "housing": hs, "lens": lens, "elements": parts}


def window(body, name, outline, view="right", recess_depth=0.006, glass_inset=0.004, mirror=True, frit=0.018, material=None):
    """A side window or windscreen: an opening cut a few mm into the body,
    glass following the body's curve slightly inside it, and a dark frit
    band round the edge. Returns {"cutter", "glass", "frit"} (lists of two
    when mirrored)."""
    def one(nm, ol, vw):
        cut = recess(body, ol, vw, recess_depth, name="cutter_" + nm)
        glass_ob = surface_patch(body, ol, vw, name=nm, offset=-glass_inset, thickness=0.004, material=material or material_preset("glass"))
        fr = None
        if frit:
            outer_hits = project(body, _dense(ol, 64), vw)
            inner_hits = project(body, _shrink(_dense(ol, 64), frit), vw)
            _need_hits(outer_hits + inner_hits, nm + "_Frit")
            bm = bmesh.new()
            a = [bm.verts.new(loc - nor * (glass_inset - 0.0008)) for loc, nor in outer_hits]
            b = [bm.verts.new(loc - nor * (glass_inset - 0.0008)) for loc, nor in inner_hits]
            for i in range(len(a)):
                j = (i + 1) % len(a)
                bm.faces.new((a[i], a[j], b[j], b[i]))
            bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
            fr = _mesh_object(nm + "_Frit", bm)
            assign(fr, material_preset("frit"))
        return {"cutter": cut, "glass": glass_ob, "frit": fr}

    first = one(name, outline, view)
    if not mirror or view not in ("left", "right"):
        return first
    second = one(_mirror_name(name), outline, other_side(view))
    return {k: [first[k], second[k]] for k in first}


def panel_gap(body, points, view="right", width=0.004, depth=0.007, name="gap", mirror=True):
    """A panel gap (door, hood, boot, flap shut lines): a thin groove cut
    along a polyline traced in the view, following the body surface.
    points: an open polyline of (u, v); repeat the first point to close it."""
    pts2 = [tuple(p) for i, p in enumerate(points) if i == 0 or math.dist(p, points[i - 1]) > 1e-6]
    closed = len(pts2) > 3 and math.dist(pts2[0], pts2[-1]) < 1e-6
    if closed:
        pts2 = pts2[:-1]

    def one(vw, nm):
        pts = smooth_outline(pts2, n=max(48, len(pts2) * 16), closed=closed)
        hits = project(body, pts, vw)
        _need_hits(hits, nm)
        cut = tube("cutter_" + nm, [loc for loc, _ in hits], radius=width / 2, segments=8, closed=closed,
                   normals=[nor for _, nor in hits], flat=max(1.0, 2 * depth / width))
        _hide_helper(cut)
        for c in list(cut.users_collection):
            c.objects.unlink(cut)
        collection("Cutters").objects.link(cut)
        _boolean(body, cut)
        return cut

    first = one(view, name)
    if mirror and view in ("left", "right"):
        return [first, one(other_side(view), name + "_mirror")]
    return first


def seat(part, body, direction=None, gap=0.0005, back_off=0.3):
    """Move a part along direction until it just touches the body: a
    mirror stalk, a trim piece, an aerial. Default direction: towards the
    body's centre line. A part sunk into the body comes out first.
    Returns the distance moved in mm."""
    deps = bpy.context.evaluated_depsgraph_get()
    lo, hi = _world_bounds(body)
    center = (lo + hi) / 2
    pl, ph = _world_bounds(part)
    pc = (pl + ph) / 2
    if direction is None:
        direction = Vector((center.x - pc.x, 0, 0)) if abs(center.x - pc.x) > 1e-4 else Vector((0, 0, -1))
    d = Vector(direction).normalized()
    part.location -= d * back_off
    deps.update()
    ev = part.evaluated_get(deps)
    me = ev.to_mesh()
    verts = [part.matrix_world @ v.co for v in me.vertices]
    ev.to_mesh_clear()
    bvh = surface_bvh(body)
    inv = body.matrix_world.inverted()
    dir_o = (inv.to_3x3() @ d).normalized()
    best = None
    for p in verts[:: max(1, len(verts) // 3000)]:
        loc, _, _, _ = bvh.ray_cast(inv @ p, dir_o)
        if loc is not None:
            dw = (body.matrix_world @ loc - p).length
            best = dw if best is None else min(best, dw)
    if best is None:
        part.location += d * back_off
        raise ValueError(f"{part.name} does not reach {body.name} along {tuple(round(x, 3) for x in d)}")
    part.location += d * (best - gap)
    moved = (best - gap - back_off) * 1000
    print(f"seat {part.name}: moved {moved:.1f} mm onto {body.name}")
    return round(moved, 1)


# =========================================================================
# Wheels, mirrors, handles.
# =========================================================================


def wheel(name, radius=0.36, width=0.265, rim_radius=0.27, spokes=5, style="twin", side="right", tread_blocks=60,
          brake=True, caliper_color=(0.75, 0.05, 0.04)):
    """A complete wheel with the axle along X: a tyre with a rounded
    sidewall and tread grooves, rim barrel and lip, spokes (style "twin",
    "blade" or "solid"), centre cap and nuts, brake disc and caliper. side
    "right" faces +X. Returns the root empty (custom property "radius");
    place it with place_wheel. Match the spoke count and style to the
    reference."""
    col = collection("Wheels")
    root = bpy.data.objects.new(name, None)
    root.empty_display_type = "SPHERE"
    root.empty_display_size = radius * 0.3
    root["radius"] = radius
    link(root, col)
    out = 1 if side == "right" else -1
    parts = []

    # Tyre: a profile from bead to bead, revolved, with three
    # circumferential grooves and lateral sipes in the tread.
    prof = []
    steps = 32
    for i in range(steps + 1):
        a = math.pi * i / steps
        r = rim_radius + (radius - rim_radius) * (0.5 + 0.5 * math.sin(a) ** 0.6)
        w = -width / 2 * math.cos(a) * (0.94 + 0.06 * math.sin(a))
        prof.append((r, w))
    segs = max(96, tread_blocks * 3)
    bm = bmesh.new()
    rings = []
    for k in range(segs):
        ang = 2 * math.pi * k / segs
        sipe = (k % 3) == 0
        ring = []
        for r, w in prof:
            dr = 0.0
            if r > radius - 0.012:
                if any(abs(w / (width / 2) - g) < 0.06 for g in (-0.28, 0.0, 0.28)):
                    dr = 0.006
                elif sipe and abs(w) < width * 0.42:
                    dr = 0.0035
            rr = r - dr
            ring.append(bm.verts.new((w * out, rr * math.cos(ang), rr * math.sin(ang))))
        rings.append(ring)
    for k in range(segs):
        a, b = rings[k], rings[(k + 1) % segs]
        for i in range(len(prof) - 1):
            bm.faces.new((a[i], a[i + 1], b[i + 1], b[i]))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    tyre = _mesh_object(name + "_Tire", bm, col)
    assign(tyre, material_preset("tyre"))
    parts.append(tyre)

    # Rim barrel with a rolled lip.
    lip_x = width / 2 * 0.86
    bm = bmesh.new()
    rings = []
    for x, r in ((lip_x * out, rim_radius * 1.03), ((lip_x - 0.012) * out, rim_radius * 0.985), (-width * 0.42 * out, rim_radius * 0.955)):
        rings.append([bm.verts.new((x, r * math.cos(2 * math.pi * k / 96), r * math.sin(2 * math.pi * k / 96))) for k in range(96)])
    for r1, r2 in zip(rings, rings[1:]):
        for k in range(96):
            j = (k + 1) % 96
            bm.faces.new((r1[k], r1[j], r2[j], r2[k]))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    rim = _mesh_object(name + "_Rim", bm, col)
    solidify(rim, 0.006, offset=-1)
    assign(rim, material_preset("wheel_alloy"))
    parts.append(rim)

    # Spokes, dished: the hub sits further in than the rim face.
    face_x = (lip_x - 0.005) * out
    hub_x = (lip_x - 0.045) * out
    hub_r, end_r = 0.075, rim_radius * 0.97
    offsets = {"twin": (-0.055, 0.055)}.get(style, (0.0,))
    spoke_w = {"twin": (0.022, 0.016), "blade": (0.05, 0.03), "solid": (0.075, 0.055)}.get(style, (0.04, 0.03))
    bm = bmesh.new()
    for s in range(spokes):
        base = 2 * math.pi * s / spokes
        for off in offsets:
            sec = []
            for ang, r, x, wdt in ((base + off * 1.6, hub_r, hub_x, spoke_w[0]), (base + off * 0.9, end_r, face_x, spoke_w[1])):
                c = Vector((x, r * math.cos(ang), r * math.sin(ang)))
                tan = Vector((0, -math.sin(ang), math.cos(ang)))
                deep = Vector((-0.03 * out, 0, 0))
                sec.append([c + tan * wdt / 2, c - tan * wdt / 2, c - tan * wdt / 2 + deep, c + tan * wdt / 2 + deep])
            v0 = [bm.verts.new(p) for p in sec[0]]
            v1 = [bm.verts.new(p) for p in sec[1]]
            for i in range(4):
                j = (i + 1) % 4
                bm.faces.new((v0[i], v0[j], v1[j], v1[i]))
            bm.faces.new(list(reversed(v0)))
            bm.faces.new(v1)
    hub = [bm.verts.new((hub_x, hub_r * 1.05 * math.cos(2 * math.pi * k / 48), hub_r * 1.05 * math.sin(2 * math.pi * k / 48))) for k in range(48)]
    hub_back = [bm.verts.new((hub_x - 0.03 * out, v.co.y, v.co.z)) for v in hub]
    for k in range(48):
        j = (k + 1) % 48
        bm.faces.new((hub[k], hub[j], hub_back[j], hub_back[k]))
    bm.faces.new(hub)
    bm.faces.new(list(reversed(hub_back)))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    sp = _mesh_object(name + "_Spokes", bm, col, smooth=False)
    bevel(sp, 0.003, 2, 35)
    shade_smooth(sp, 40)
    assign(sp, material_preset("wheel_alloy"))
    parts.append(sp)

    def disc(nm, radius_, depth_, x, verts, mat):
        bm_ = bmesh.new()
        bmesh.ops.create_cone(bm_, cap_ends=True, segments=verts, radius1=radius_, radius2=radius_, depth=depth_)
        for v in bm_.verts:
            v.co = Vector((v.co.z + x, v.co.x, v.co.y))
        bmesh.ops.recalc_face_normals(bm_, faces=bm_.faces)
        ob = _mesh_object(nm, bm_, col, smooth=False)
        bevel(ob, min(0.002, depth_ * 0.25), 2)
        shade_smooth(ob, 40)
        assign(ob, mat)
        return ob

    parts.append(disc(name + "_Cap", 0.042, 0.012, hub_x + 0.006 * out, 48, material_preset("plastic_gloss_black")))
    for k in range(5):
        a = 2 * math.pi * k / 5 + math.pi / 5
        nut = disc(f"{name}_Nut{k + 1}", 0.009, 0.014, hub_x + 0.004 * out, 6, material_preset("chrome"))
        nut.location = (0, 0.058 * math.cos(a), 0.058 * math.sin(a))
        parts.append(nut)

    if brake:
        disc_r = rim_radius * 0.83
        parts.append(disc(name + "_BrakeDisc", disc_r, 0.03, -0.02 * out, 96, material_preset("brake_disc")))
        bm = bmesh.new()
        a0, a1 = math.radians(20), math.radians(75)
        r_in, r_out = disc_r - 0.06, disc_r + 0.018
        rings = []
        for i in range(13):
            a = a0 + (a1 - a0) * i / 12
            ca, sa = math.cos(a), math.sin(a)
            rings.append([bm.verts.new((x, r * ca, r * sa)) for x, r in (
                (0.03 * out, r_in), (0.03 * out, r_out), (-0.07 * out, r_out), (-0.07 * out, r_in))])
        for r1, r2 in zip(rings, rings[1:]):
            for i in range(4):
                j = (i + 1) % 4
                bm.faces.new((r1[i], r1[j], r2[j], r2[i]))
        bm.faces.new(list(reversed(rings[0])))
        bm.faces.new(rings[-1])
        bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
        cal = _mesh_object(name + "_Caliper", bm, col, smooth=False)
        bevel(cal, 0.006, 3, 30)
        shade_smooth(cal, 40)
        assign(cal, material_preset("caliper", color=caliper_color))
        parts.append(cal)

    for p in parts:
        p.parent = root
    return root


def place_wheel(root, x, y, ground=0.0, steer=0.0):
    """Put a wheel root at (x, y) with the tyre bottom on the ground."""
    r = root.get("radius", 0.35)
    root.location = (x, y, ground + r)
    root.rotation_euler = (0, 0, math.radians(steer))
    return root


def door_handle(body, center, view="right", length=0.19, height=0.032, flush=True, mirror=True, name="Handle_R", material=None):
    """A flush (or slightly proud) door handle: a shallow recess and a
    handle surface following the door's curve. center: (y, z)."""
    def one(vw, nm):
        rec = recess(body, rounded_rect(center[0], center[1], length, height, height * 0.48, n=48), vw, 0.012, name="cutter_" + nm)
        hd = surface_patch(body, rounded_rect(center[0], center[1], length - 0.008, height - 0.008, height * 0.42, n=48),
                           vw, name=nm, offset=-0.002 if flush else 0.004, thickness=0.006, material=material or material_preset("chrome"))
        return {"cutter": rec, "handle": hd}

    first = one(view, name)
    if mirror and view in ("left", "right"):
        return [first, one(other_side(view), _mirror_name(name))]
    return first


def mirror_unit(body, at, side="right", size=(0.11, 0.17, 0.11), stalk=0.025, name="Mirror_R", material=None, mirror=True):
    """An outside mirror: a head with a domed front and a flat back that
    holds the glass, and a stalk that enters the door. at: (y, z) of the
    head's centre; the head starts stalk metres out from the body surface.
    size: (depth along the car, width outwards, height); a car mirror is
    about 0.10 x 0.17 x 0.11 m and stands 0.15-0.2 m out from the body
    (the gap between width with and without mirrors, per side)."""
    def one(sd, nm):
        hit = project(body, [at], sd)[0]
        if hit is None:
            raise ValueError(f"{nm}: ({at[0]}, {at[1]}) misses the body in the {sd} view")
        out = 1 if sd == "right" else -1
        base = hit[0]
        L, D, H = size
        cx = base.x + out * (stalk + D / 2)
        rings = []
        # The dome: quickly full, so the head reads as a shell, not an egg.
        for t, f in ((0.0, 0.42), (0.05, 0.66), (0.14, 0.82), (0.28, 0.92), (0.5, 0.98), (0.75, 1.0), (1.0, 1.0)):
            y = at[0] - L / 2 + L * t  # The front of the head at -Y.
            sec = superellipse_section(D / 2 * f, at[1] - H / 2 * f, at[1] + H / 2 * f, n=24, exponent=3.2, belt=0.5, flat_bottom=0.0)
            rings.append([(cx + px, y, pz) for px, pz in sec])
        head = loft(nm, rings, cap_start=False)
        # Close the rounded front with a fan to one tip vertex: a grid cap
        # on so small a ring twists under subdivision.
        bm = bmesh.new()
        bm.from_mesh(head.data)
        bm.verts.ensure_lookup_table()
        first = bm.verts[:len(rings[0])]
        tip = bm.verts.new(sum((v.co for v in first), Vector()) / len(first) + Vector((0, -L * 0.02, 0)))
        for i in range(len(first)):
            bm.faces.new((first[(i + 1) % len(first)], first[i], tip))
        bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
        bm.to_mesh(head.data)
        bm.free()
        subsurf(head, 2)
        assign(head, material or bpy.data.materials.get("Paint") or material_preset("paint_metallic"))
        bm = bmesh.new()
        gy = at[0] + L / 2 + 0.001
        c = Vector((cx, gy, at[1]))
        bm.faces.new([bm.verts.new(c.lerp(Vector((px, gy, pz)), 0.86)) for px, _, pz in rings[-1]])
        bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
        glass_ob = _mesh_object(nm + "_Glass", bm)
        assign(glass_ob, material_preset("mirror_glass"))
        st = tube(nm + "_Stalk", [Vector((cx - out * D * 0.3, at[0] + L * 0.1, at[1] - H * 0.2)),
                                  Vector((base.x + out * 0.01, at[0] + L * 0.1, at[1] - H * 0.2))],
                  radius=0.018, segments=16, flat=0.5, material=material_preset("plastic_black"))
        seat(st, body, direction=Vector((-out, 0, 0)), gap=-0.004)
        return {"head": head, "glass": glass_ob, "stalk": st}

    first = one(side, name)
    if mirror:
        return [first, one(other_side(side), _mirror_name(name))]
    return first


# =========================================================================
# Materials: a checked library. Each also sets the viewport colour so
# solid looks show the real colours.
# =========================================================================

MATERIAL_PRESETS = {
    # name: (base colour, metallic, roughness, extra Principled inputs)
    "paint_metallic": ((0.02, 0.05, 0.12), 0.75, 0.3, {"Coat Weight": 1.0, "Coat Roughness": 0.03}),
    "paint_solid": ((0.6, 0.6, 0.62), 0.0, 0.35, {"Coat Weight": 1.0, "Coat Roughness": 0.02}),
    "paint_pearl": ((0.85, 0.85, 0.84), 0.35, 0.28, {"Coat Weight": 1.0, "Coat Roughness": 0.02, "Sheen Weight": 0.3}),
    "glass": ((0.04, 0.05, 0.06), 0.0, 0.01, {"Transmission Weight": 1.0, "IOR": 1.5}),
    "lens": ((0.95, 0.96, 0.97), 0.0, 0.02, {"Transmission Weight": 1.0, "IOR": 1.49}),
    "lens_red": ((0.6, 0.02, 0.02), 0.0, 0.04, {"Transmission Weight": 0.9, "IOR": 1.49}),
    "mirror_glass": ((0.9, 0.9, 0.92), 1.0, 0.02, {}),
    "frit": ((0.015, 0.015, 0.015), 0.0, 0.5, {}),
    "chrome": ((0.9, 0.9, 0.92), 1.0, 0.08, {}),
    "aluminium_brushed": ((0.8, 0.8, 0.82), 1.0, 0.3, {"Anisotropic": 0.6}),
    "wheel_alloy": ((0.55, 0.56, 0.58), 1.0, 0.25, {}),
    "tyre": ((0.025, 0.025, 0.027), 0.0, 0.85, {}),
    "plastic_black": ((0.03, 0.03, 0.032), 0.0, 0.55, {}),
    "plastic_gloss_black": ((0.012, 0.012, 0.014), 0.0, 0.12, {"Coat Weight": 0.5}),
    "carbon": ((0.03, 0.03, 0.035), 0.3, 0.25, {"Coat Weight": 1.0}),
    "brake_disc": ((0.35, 0.35, 0.36), 1.0, 0.45, {}),
    "caliper": ((0.75, 0.05, 0.04), 0.0, 0.3, {"Coat Weight": 0.6}),
    "leather": ((0.08, 0.06, 0.05), 0.0, 0.6, {"Sheen Weight": 0.2}),
    "fabric": ((0.1, 0.1, 0.11), 0.0, 0.9, {"Sheen Weight": 0.5}),
    "rubber_seal": ((0.02, 0.02, 0.02), 0.0, 0.7, {}),
}


def material_preset(preset, name=None, color=None, **inputs):
    """A material from MATERIAL_PRESETS, reused by name. color overrides
    the base colour (paint, caliper); keyword inputs set Principled inputs
    by name with underscores for spaces (Coat_Weight=0.5)."""
    if preset not in MATERIAL_PRESETS:
        raise ValueError(f"unknown preset {preset!r}; use one of {', '.join(MATERIAL_PRESETS)}")
    base, metal, rough, extra = MATERIAL_PRESETS[preset]
    if color is not None:
        base = tuple(color)
    name = name or (preset if color is None else f"{preset}_{'_'.join(str(round(c, 2)) for c in base)}")
    existing = bpy.data.materials.get(name)
    if existing is not None:
        return existing
    mat, p = _bsdf(name)
    _set(p, "Base Color", (*base, 1))
    _set(p, "Metallic", metal)
    _set(p, "Roughness", rough)
    for k, v in extra.items():
        _set(p, k, v)
    for k, v in inputs.items():
        _set(p, k.replace("_", " "), v)
    mat.diffuse_color = (*base, 1)
    mat.metallic = metal
    mat.roughness = rough
    if extra.get("Transmission Weight", 0) > 0.5:
        mat.diffuse_color = (*base, 0.3)
        with _suppress():
            mat.surface_render_method = "BLENDED"
    return mat


# =========================================================================
# Render presets and an exposure check.
# =========================================================================


def render_preset(kind="studio", engine="CYCLES", samples=128):
    """Light and world for the final renders.
    studio: the cyclorama with soft boxes (kit.studio).
    showroom: a dark floor and long strip lights overhead, which draw clean
    highlight lines along a car's shoulder and roof.
    outdoor: a physical sky with sun and an asphalt ground.
    Helpers are named studio_* so the QA script leaves them out."""
    scene = bpy.context.scene
    for ob in [o for o in scene.objects if o.name.startswith("studio")]:
        bpy.data.objects.remove(ob)
    if kind == "studio":
        studio()
    elif kind == "showroom":
        studio(floor_color=(0.08, 0.08, 0.09))
        for ob in [o for o in scene.objects if o.name.startswith("studio") and o.type == "LIGHT"]:
            ob.data.energy *= 0.4
        col = collection("Studio")
        for i, x in enumerate((-1.6, 0.0, 1.6)):
            light = bpy.data.lights.new(f"studio_strip{i}", "AREA")
            light.shape = "RECTANGLE"
            light.size, light.size_y = 0.35, 7.0
            light.energy = 900
            ob = bpy.data.objects.new(f"studio_strip{i}", light)
            ob.location = (x, 0, 4.5)
            link(ob, col)
    elif kind == "outdoor":
        world = bpy.data.worlds.new("studio_sky")
        world.use_nodes = True
        nt = world.node_tree
        bg = nt.nodes.get("Background")
        sky = nt.nodes.new("ShaderNodeTexSky")
        with _suppress():
            sky.sun_elevation = math.radians(35)
            sky.sun_rotation = math.radians(150)
        nt.links.new(sky.outputs["Color"], bg.inputs["Color"])
        bg.inputs["Strength"].default_value = 0.2
        scene.world = world
        bm = bmesh.new()
        bmesh.ops.create_grid(bm, x_segments=1, y_segments=1, size=30)
        ground = _mesh_object("studio_ground", bm, collection("Studio"))
        assign(ground, simple("studio_asphalt", (0.09, 0.09, 0.09), roughness=0.8))
    else:
        raise ValueError("kind is studio, showroom or outdoor")
    scene.render.engine = engine
    if engine == "CYCLES":
        scene.cycles.samples = samples
        scene.cycles.use_denoising = True
    names = [v.identifier for v in scene.view_settings.bl_rna.properties["view_transform"].enum_items]
    scene.view_settings.view_transform = "AgX" if "AgX" in names else "Filmic"
    return scene


def exposure_report(paths):
    """Clipped highlights, crushed shadows and mean brightness per render.
    More than 4% clipped or 30% crushed pixels, or a mean outside
    0.12-0.85, hides the form: change the light, not the model."""
    import numpy as np

    out = {}
    for p in paths:
        im = bpy.data.images.load(os.path.abspath(p), check_existing=False)
        w, h = im.size
        px = np.empty(w * h * 4, np.float32)
        im.pixels.foreach_get(px)
        bpy.data.images.remove(im)
        rgb = px.reshape(-1, 4)[:, :3]
        lum = rgb @ np.array([0.2126, 0.7152, 0.0722], np.float32)
        clipped = float((rgb.max(axis=1) > 0.985).mean())
        crushed = float((lum < 0.02).mean())
        mean = float(lum.mean())
        problems = []
        if clipped > 0.04:
            problems.append(f"{clipped:.0%} clipped highlights")
        if crushed > 0.3:
            problems.append(f"{crushed:.0%} crushed shadows")
        if not 0.12 <= mean <= 0.85:
            problems.append(f"mean brightness {mean:.2f}")
        out[os.path.basename(p)] = {"clipped": round(clipped, 4), "crushed": round(crushed, 4), "mean": round(mean, 3),
                                    "ok": not problems, "problems": problems}
    bad = {k: v["problems"] for k, v in out.items() if not v["ok"]}
    print("exposure:", "all renders fine" if not bad else bad)
    return out
