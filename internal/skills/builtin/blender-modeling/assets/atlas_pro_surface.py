"""ATLAS-AGENT Pro Blender Surface, Decal/Badge & Blueprint Verification Kit.

Implements:
- System 2: Class-A Surface & Topology (`curve_surface_patch`,
  `add_support_loops`, `boolean_clean_cut`)
- System 3: 3D Badges, License Plates & Decals (`build_3d_badge_text`,
  `build_license_plate`, `project_decal`)
- System 5: Reference Blueprint Planes & Proportion Verification
  (`setup_blueprint_planes`, `verify_proportions`)
"""

import math
import os

import bpy
import bmesh
from mathutils import Euler, Matrix, Vector

from atlas_pro_materials import (
    mat_brushed_anodized,
    mat_car_paint_flake,
    mat_stitched_leather,
)


def _ensure_collection(collection_name):
    if not collection_name:
        return bpy.context.scene.collection
    col = bpy.data.collections.get(collection_name)
    if col is None:
        col = bpy.data.collections.new(collection_name)
        bpy.context.scene.collection.children.link(col)
    return col


def _link_obj(obj, collection_name="HeroAsset"):
    col = _ensure_collection(collection_name)
    for existing in list(obj.users_collection):
        existing.objects.unlink(obj)
    col.objects.link(obj)
    return obj


def _create_mesh(name, bm, material=None, collection_name="HeroAsset", location=(0, 0, 0), smooth=True):
    mesh = bpy.data.meshes.new(f"{name}_Mesh")
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    bm.to_mesh(mesh)
    bm.free()

    if smooth:
        for poly in mesh.polygons:
            poly.use_smooth = True

    obj = bpy.data.objects.new(name, mesh)
    obj.location = Vector(location)
    _link_obj(obj, collection_name)
    if material is not None:
        if len(obj.data.materials) == 0:
            obj.data.materials.append(material)
        else:
            obj.data.materials[0] = material
    return obj


# ---------------------------------------------------------------------------
# System 2: Class-A Surface & Topology
# ---------------------------------------------------------------------------


def _catmull_rom_point(p0, p1, p2, p3, t):
    """Evaluate a 1D Catmull-Rom spline segment at parameter t in [0, 1]."""
    t2 = t * t
    t3 = t2 * t
    return 0.5 * (
        (2.0 * p1)
        + (-p0 + p2) * t
        + (2.0 * p0 - 5.0 * p1 + 4.0 * p2 - p3) * t2
        + (-p0 + 3.0 * p1 - 3.0 * p2 + p3) * t3
    )


def _sample_catmull_curve(pts, samples):
    """Resample an open 3D control-point polyline smoothly with Catmull-Rom."""
    vecs = [Vector(p) for p in pts]
    n = len(vecs)
    if n < 2:
        return vecs
    if n == 2:
        return [vecs[0].lerp(vecs[1], i / max(1, samples - 1)) for i in range(samples)]

    padded = [vecs[0] + (vecs[0] - vecs[1])] + vecs + [vecs[-1] + (vecs[-1] - vecs[-2])]
    out = []
    segs = n - 1
    for i in range(samples):
        u = (i / max(1, samples - 1)) * segs
        idx = min(segs - 1, int(u))
        local_t = u - idx
        out.append(_catmull_rom_point(padded[idx], padded[idx + 1], padded[idx + 2], padded[idx + 3], local_t))
    return out


def curve_surface_patch(
    name="ClassAPatch",
    grid_points=None,
    u_res=16,
    v_res=16,
    thickness=0.0,
    material=None,
    collection_name="HeroAsset",
):
    """Interpolate a smooth bicubic Catmull-Rom quad surface across an M x N control grid."""
    if not grid_points or len(grid_points) < 2 or len(grid_points[0]) < 2:
        raise ValueError("curve_surface_patch requires at least a 2x2 grid_points matrix")

    u_rows = [_sample_catmull_curve(row, max(2, u_res)) for row in grid_points]
    cols = [[u_rows[r][c] for r in range(len(u_rows))] for c in range(len(u_rows[0]))]
    dense_cols = [_sample_catmull_curve(col, max(2, v_res)) for col in cols]

    rows_count = len(dense_cols[0])
    cols_count = len(dense_cols)

    bm = bmesh.new()
    bm_grid = []
    for r in range(rows_count):
        bm_row = []
        for c in range(cols_count):
            bm_row.append(bm.verts.new(dense_cols[c][r]))
        bm_grid.append(bm_row)

    for r in range(rows_count - 1):
        for c in range(cols_count - 1):
            bm.faces.new((bm_grid[r][c], bm_grid[r][c + 1], bm_grid[r + 1][c + 1], bm_grid[r + 1][c]))

    obj = _create_mesh(name, bm, material, collection_name)
    if thickness and thickness > 0.0:
        sol = obj.modifiers.new(name="PatchThickness", type="SOLIDIFY")
        sol.thickness = thickness
        sol.offset = 0.0
    wn = obj.modifiers.new(name="WeightedNormals", type="WEIGHTED_NORMAL")
    wn.keep_sharp = True
    return obj


def add_support_loops(obj, angle_deg=35.0, crease_weight=0.85, subdiv_levels=2):
    """Crease sharp edges above angle_deg (Blender 3/4/5 safe) and add SubSurf."""
    if obj is None or obj.type != "MESH":
        return obj

    bm = bmesh.new()
    bm.from_mesh(obj.data)

    # Blender 4.0+ stores edge crease in a float attribute layer "crease_edge".
    crease_layer = None
    try:
        crease_layer = bm.edges.layers.float.get("crease_edge")
        if crease_layer is None:
            crease_layer = bm.edges.layers.float.new("crease_edge")
    except Exception:
        crease_layer = bm.edges.layers.crease.verify()

    thresh = math.radians(angle_deg)
    for edge in bm.edges:
        if len(edge.link_faces) == 2:
            ang = edge.calc_face_angle(0.0)
            if ang >= thresh:
                edge[crease_layer] = crease_weight
        elif edge.is_boundary:
            edge[crease_layer] = crease_weight

    bm.to_mesh(obj.data)
    bm.free()
    obj.data.update()

    sub = obj.modifiers.get("ProSubdiv") or obj.modifiers.new(name="ProSubdiv", type="SUBSURF")
    sub.levels = subdiv_levels
    sub.render_levels = max(subdiv_levels, 2)
    return obj


def boolean_clean_cut(
    base_obj,
    cutter_obj,
    operation="DIFFERENCE",
    solver="EXACT",
    bevel_width=0.003,
    hide_cutter=True,
):
    """Apply a Boolean cut followed by Weld, angle-limited Bevel, and Weighted Normal."""
    if base_obj is None or cutter_obj is None:
        return base_obj

    bool_mod = base_obj.modifiers.new(name=f"Bool_{cutter_obj.name}", type="BOOLEAN")
    bool_mod.operation = operation
    bool_mod.object = cutter_obj
    try:
        bool_mod.solver = solver
    except Exception:
        pass

    weld = base_obj.modifiers.new(name="CleanWeld", type="WELD")
    weld.merge_threshold = 0.0002

    if bevel_width and bevel_width > 0.0:
        bev = base_obj.modifiers.new(name="CutBevel", type="BEVEL")
        bev.width = bevel_width
        bev.segments = 2
        bev.limit_method = "ANGLE"
        bev.angle_limit = math.radians(32.0)

    wn = base_obj.modifiers.new(name="CutWeightedNormal", type="WEIGHTED_NORMAL")
    wn.keep_sharp = True

    if hide_cutter:
        cutter_obj.display_type = "WIRE"
        cutter_obj.hide_render = True
        cutter_obj.hide_set(True)
    return base_obj


# ---------------------------------------------------------------------------
# System 3: 3D Badges, License Plates & Decals
# ---------------------------------------------------------------------------


def build_3d_badge_text(
    text,
    name="Badge3D",
    font_size=0.08,
    extrude=0.006,
    bevel_depth=0.0015,
    material=None,
    location=(0, 0, 0),
    rotation_deg=(90, 0, 0),
    collection_name="HeroAsset",
):
    """Create a beveled 3D extruded emblem text object (chrome by default)."""
    curve = bpy.data.curves.new(name=f"{name}_FontCurve", type="FONT")
    curve.body = str(text)
    curve.size = font_size
    curve.align_x = "CENTER"
    curve.align_y = "CENTER"
    curve.extrude = extrude
    curve.bevel_depth = bevel_depth
    curve.bevel_resolution = 3

    obj = bpy.data.objects.new(name, curve)
    obj.location = Vector(location)
    obj.rotation_euler = Euler([math.radians(a) for a in rotation_deg], "XYZ")
    _link_obj(obj, collection_name)

    mat = material if material is not None else mat_brushed_anodized(
        f"{name}_Chrome",
        base_color=(0.86, 0.88, 0.92, 1.0),
        metallic=0.98,
        roughness=0.10,
    )
    obj.data.materials.append(mat)
    return obj


def build_license_plate(
    plate_text="34 GTI 25",
    country_code="TR",
    name="LicensePlate",
    location=(0, 0, 0),
    rotation_deg=(0, 0, 0),
    collection_name="HeroAsset",
):
    """Build a 0.52m x 0.11m European license plate with frame, blue band, and embossed text."""
    frame_mat = mat_stitched_leather(f"{name}_Frame", base_color=(0.03, 0.03, 0.035, 1.0), roughness=0.45)
    white_mat = mat_car_paint_flake(f"{name}_White", base_color=(0.92, 0.93, 0.94, 1.0), metallic=0.05, roughness=0.25)
    blue_mat = mat_car_paint_flake(f"{name}_EuroBlue", base_color=(0.02, 0.14, 0.55, 1.0), metallic=0.1, roughness=0.25)
    black_mat = mat_car_paint_flake(f"{name}_InkBlack", base_color=(0.02, 0.02, 0.025, 1.0), metallic=0.1, roughness=0.30)

    root = bpy.data.objects.new(name, None)
    root.empty_display_type = "PLAIN_AXES"
    root.empty_display_size = 0.08
    root.location = Vector(location)
    root.rotation_euler = Euler([math.radians(a) for a in rotation_deg], "XYZ")
    _link_obj(root, collection_name)

    def _box(part_name, center, size, mat):
        bm = bmesh.new()
        m = Matrix.Translation(Vector(center)) @ Matrix.Diagonal((size[0], size[1], size[2], 1.0))
        bmesh.ops.create_cube(bm, size=1.0, matrix=m)
        o = _create_mesh(part_name, bm, mat, collection_name)
        o.parent = root
        return o

    _box(f"{name}_FrameHolder", (0.0, 0.0, 0.0), (0.535, 0.012, 0.125), frame_mat)
    _box(f"{name}_PlateBase", (0.0, -0.007, 0.0), (0.520, 0.004, 0.110), white_mat)
    _box(f"{name}_CountryBand", (-0.237, -0.0095, 0.0), (0.044, 0.002, 0.106), blue_mat)

    main_txt = build_3d_badge_text(
        plate_text,
        name=f"{name}_Number",
        font_size=0.068,
        extrude=0.0018,
        bevel_depth=0.0005,
        material=black_mat,
        location=(0.022, -0.010, 0.0),
        rotation_deg=(90, 0, 0),
        collection_name=collection_name,
    )
    main_txt.parent = root

    code_txt = build_3d_badge_text(
        country_code,
        name=f"{name}_Country",
        font_size=0.024,
        extrude=0.0012,
        bevel_depth=0.0003,
        material=white_mat,
        location=(-0.237, -0.011, -0.028),
        rotation_deg=(90, 0, 0),
        collection_name=collection_name,
    )
    code_txt.parent = root
    return root


def project_decal(decal_obj, target_obj, offset=0.0015, method="NEAREST_SURFACEPOINT"):
    """Conform a badge, stripe, or decal flush onto a curved target surface."""
    if decal_obj is None or target_obj is None:
        return decal_obj
    mod = decal_obj.modifiers.new(name="DecalShrinkwrap", type="SHRINKWRAP")
    mod.target = target_obj
    mod.wrap_method = method
    mod.offset = offset
    return decal_obj


# ---------------------------------------------------------------------------
# System 5: Reference Blueprint Planes & Proportion Verification
# ---------------------------------------------------------------------------


def setup_blueprint_planes(
    front=None,
    side=None,
    top=None,
    back=None,
    length=4.29,
    width=1.79,
    height=1.47,
    opacity=0.45,
    collection_name="Blueprints",
):
    """Load ortho blueprint reference images onto correctly scaled Empty planes."""
    specs = [
        ("Blueprint_Side", side, (0.0, width * 0.65, height * 0.5), (90, 0, 0), length),
        ("Blueprint_Front", front, (length * 0.65, 0.0, height * 0.5), (90, 0, 90), width),
        ("Blueprint_Back", back, (-length * 0.65, 0.0, height * 0.5), (90, 0, -90), width),
        ("Blueprint_Top", top, (0.0, 0.0, height * 1.35), (0, 0, 0), length),
    ]
    created = {}
    for plane_name, img_path, loc, rot_deg, size in specs:
        if not img_path or not os.path.isfile(img_path):
            continue
        img = bpy.data.images.load(os.path.abspath(img_path), check_existing=True)
        empty = bpy.data.objects.new(plane_name, None)
        empty.empty_display_type = "IMAGE"
        empty.data = img
        empty.empty_display_size = size
        empty.use_empty_image_alpha = True
        empty.color = (1.0, 1.0, 1.0, opacity)
        empty.location = Vector(loc)
        empty.rotation_euler = Euler([math.radians(a) for a in rot_deg], "XYZ")
        _link_obj(empty, collection_name)
        created[plane_name] = empty
    return created


def verify_proportions(
    collection_name="HeroAsset",
    target_length=None,
    target_width=None,
    target_height=None,
    tolerance=0.05,
):
    """Measure combined world-space AABB of a collection and check target dimensions."""
    col = bpy.data.collections.get(collection_name)
    objs = list(col.all_objects) if col else list(bpy.context.scene.objects)
    meshes = [o for o in objs if o.type == "MESH" and len(o.data.vertices) > 0]
    if not meshes:
        return {"collection": collection_name, "passed": False, "reason": "no_meshes"}

    min_co = Vector((float("inf"), float("inf"), float("inf")))
    max_co = Vector((float("-inf"), float("-inf"), float("-inf")))
    for obj in meshes:
        for corner in obj.bound_box:
            wc = obj.matrix_world @ Vector(corner)
            min_co.x = min(min_co.x, wc.x)
            min_co.y = min(min_co.y, wc.y)
            min_co.z = min(min_co.z, wc.z)
            max_co.x = max(max_co.x, wc.x)
            max_co.y = max(max_co.y, wc.y)
            max_co.z = max(max_co.z, wc.z)

    span_x = max_co.x - min_co.x
    span_y = max_co.y - min_co.y
    span_z = max_co.z - min_co.z

    # Support either X-forward or Y-forward conventions when checking length/width.
    measured_length = max(span_x, span_y)
    measured_width = min(span_x, span_y)
    measured_height = span_z

    checks = {}
    passed = True
    for label, measured, target in (
        ("length", measured_length, target_length),
        ("width", measured_width, target_width),
        ("height", measured_height, target_height),
    ):
        if target is None:
            continue
        delta = abs(measured - target)
        ok = delta <= tolerance
        if not ok:
            passed = False
        checks[label] = {
            "measured": round(measured, 4),
            "target": round(target, 4),
            "delta": round(delta, 4),
            "ok": ok,
        }

    return {
        "collection": collection_name,
        "length": round(measured_length, 4),
        "width": round(measured_width, 4),
        "height": round(measured_height, 4),
        "ground_clearance": round(min_co.z, 4),
        "checks": checks,
        "passed": passed,
    }
