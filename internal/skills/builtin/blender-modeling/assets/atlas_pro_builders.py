"""ATLAS-AGENT Pro Blender Geometry Builders (Modules 2, 3, 4, 5).

Provides procedural, multi-part, bevel-ready builders for:
- Module 2: Automotive Cockpit & Mechanical (sport seat, steering wheel,
  dashboard cockpit, side mirror, exhaust diffuser, involute gear, bolt, hose)
- Module 3: Architectural & Interior (mullioned window, paneled door,
  staircase, pitched roof, fluted column, molding trim)
- Module 4: Organic Nature & Scatter (branching tree, cliff terrain, scatter)
- Module 5: Soft Surfaces, Cloth & Mecha (tufted cushion, draped cloth,
  mecha joint, armor plate)
"""

import math
import random

import bpy
import bmesh
from mathutils import Euler, Matrix, Vector, noise

from atlas_pro_materials import (
    mat_aged_limestone,
    mat_brushed_anodized,
    mat_car_paint_flake,
    mat_concrete_weathered,
    mat_emissive_glass,
    mat_fabric_weave,
    mat_frosted_acrylic,
    mat_stitched_leather,
    mat_weathered_metal,
    mat_wood_grain,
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


def _add_bevel(obj, width=0.004, segments=3):
    bev = obj.modifiers.new(name="ProBevel", type="BEVEL")
    bev.width = width
    bev.segments = segments
    bev.limit_method = "ANGLE"
    bev.angle_limit = math.radians(30.0)
    bev.harden_normals = False
    return bev


def _add_box_to_bm(bm, center, size):
    mat = Matrix.Translation(Vector(center)) @ Matrix.Diagonal((size[0], size[1], size[2], 1.0))
    bmesh.ops.create_cube(bm, size=1.0, matrix=mat)


def _add_cylinder_to_bm(bm, center, radius, depth, segments=24, rot_euler=(0, 0, 0)):
    mat = Matrix.Translation(Vector(center)) @ Euler(rot_euler, "XYZ").to_matrix().to_4x4()
    bmesh.ops.create_cone(
        bm,
        cap_ends=True,
        cap_tris=False,
        segments=segments,
        radius1=radius,
        radius2=radius,
        depth=depth,
        matrix=mat,
    )


def _parent_group(root_name, children, location=(0, 0, 0), collection_name="HeroAsset"):
    root = bpy.data.objects.new(root_name, None)
    root.empty_display_type = "PLAIN_AXES"
    root.empty_display_size = 0.1
    root.location = Vector(location)
    _link_obj(root, collection_name)
    for child in children:
        child.parent = root
    return root


# ---------------------------------------------------------------------------
# Module 2: Automotive Cockpit & Mechanical
# ---------------------------------------------------------------------------


def build_sport_seat(name="SportSeat", location=(0, 0, 0), scale=1.0, collection_name="HeroAsset"):
    """Build a bolstered sport bucket seat with headrest and red accent stitching."""
    leather = mat_stitched_leather(f"{name}_Leather", base_color=(0.04, 0.04, 0.045, 1.0))
    fabric = mat_fabric_weave(f"{name}_Alcantara", base_color=(0.14, 0.03, 0.04, 1.0), weave_scale=180.0)
    metal = mat_brushed_anodized(f"{name}_Frame")

    parts = []

    # Base cushion + side bolsters.
    bm_base = bmesh.new()
    _add_box_to_bm(bm_base, (0, 0, 0.07), (0.46, 0.50, 0.11))
    _add_box_to_bm(bm_base, (-0.23, 0.01, 0.12), (0.09, 0.48, 0.16))
    _add_box_to_bm(bm_base, (0.23, 0.01, 0.12), (0.09, 0.48, 0.16))
    base_obj = _create_mesh(f"{name}_Base", bm_base, leather, collection_name)
    _add_bevel(base_obj, 0.018, 3)
    parts.append(base_obj)

    # Reclined backrest + shoulder bolsters.
    bm_back = bmesh.new()
    _add_box_to_bm(bm_back, (0, 0, 0.34), (0.42, 0.10, 0.58))
    _add_box_to_bm(bm_back, (-0.22, -0.04, 0.32), (0.09, 0.14, 0.52))
    _add_box_to_bm(bm_back, (0.22, -0.04, 0.32), (0.09, 0.14, 0.52))
    back_obj = _create_mesh(f"{name}_Backrest", bm_back, leather, collection_name, location=(0, 0.22, 0.08))
    back_obj.rotation_euler = (math.radians(-16.0), 0.0, 0.0)
    _add_bevel(back_obj, 0.018, 3)
    parts.append(back_obj)

    # Center Alcantara insert.
    bm_ins = bmesh.new()
    _add_box_to_bm(bm_ins, (0, -0.052, 0.33), (0.24, 0.02, 0.46))
    ins_obj = _create_mesh(f"{name}_CenterInsert", bm_ins, fabric, collection_name, location=(0, 0.22, 0.08))
    ins_obj.rotation_euler = (math.radians(-16.0), 0.0, 0.0)
    _add_bevel(ins_obj, 0.008, 2)
    parts.append(ins_obj)

    # Headrest + metal rails.
    bm_head = bmesh.new()
    _add_box_to_bm(bm_head, (0, 0.39, 0.72), (0.24, 0.11, 0.20))
    head_obj = _create_mesh(f"{name}_Headrest", bm_head, leather, collection_name)
    _add_bevel(head_obj, 0.02, 3)
    parts.append(head_obj)

    bm_rails = bmesh.new()
    _add_box_to_bm(bm_rails, (-0.18, 0.0, 0.0), (0.035, 0.46, 0.03))
    _add_box_to_bm(bm_rails, (0.18, 0.0, 0.0), (0.035, 0.46, 0.03))
    rails_obj = _create_mesh(f"{name}_Rails", bm_rails, metal, collection_name)
    _add_bevel(rails_obj, 0.004, 2)
    parts.append(rails_obj)

    root = _parent_group(name, parts, location=location, collection_name=collection_name)
    root.scale = (scale, scale, scale)
    return root


def build_steering_wheel(name="SteeringWheel", radius=0.175, location=(0, 0, 0), tilt_deg=22.0, collection_name="HeroAsset"):
    """Build a flat-bottom sport steering wheel with 3 spokes and center hub."""
    leather = mat_stitched_leather(f"{name}_Leather")
    metal = mat_brushed_anodized(f"{name}_Trim")
    accent = mat_car_paint_flake(f"{name}_RedStripe", base_color=(0.82, 0.02, 0.04, 1.0))

    parts = []

    # Rim (torus-like via bmesh circle extrusion).
    bm_rim = bmesh.new()
    major_segs = 48
    minor_segs = 14
    tube_r = radius * 0.105
    rings = []
    for i in range(major_segs):
        ang = (2.0 * math.pi * i) / major_segs
        # Slight flat-bottom compression near -Z.
        cy = math.cos(ang) * radius
        cz = math.sin(ang) * radius
        if cz < -radius * 0.78:
            cz = -radius * 0.78
        center = Vector((0.0, cy, cz))
        radial = Vector((0.0, math.cos(ang), math.sin(ang))).normalized()
        ring = []
        for j in range(minor_segs):
            phi = (2.0 * math.pi * j) / minor_segs
            pt = center + radial * (math.cos(phi) * tube_r) + Vector((math.sin(phi) * tube_r, 0.0, 0.0))
            ring.append(bm_rim.verts.new(pt))
        rings.append(ring)
    for i in range(major_segs):
        r1 = rings[i]
        r2 = rings[(i + 1) % major_segs]
        for j in range(minor_segs):
            jn = (j + 1) % minor_segs
            bm_rim.faces.new((r1[j], r2[j], r2[jn], r1[jn]))
    rim_obj = _create_mesh(f"{name}_Rim", bm_rim, leather, collection_name)
    parts.append(rim_obj)

    # Hub + 3 spokes.
    bm_hub = bmesh.new()
    _add_cylinder_to_bm(bm_hub, (0.025, 0, 0), radius * 0.34, 0.055, segments=28, rot_euler=(0, math.pi / 2, 0))
    _add_box_to_bm(bm_hub, (0.015, -radius * 0.48, 0.0), (0.02, radius * 0.75, radius * 0.16))
    _add_box_to_bm(bm_hub, (0.015, radius * 0.48, 0.0), (0.02, radius * 0.75, radius * 0.16))
    _add_box_to_bm(bm_hub, (0.015, 0.0, -radius * 0.45), (0.02, radius * 0.18, radius * 0.68))
    hub_obj = _create_mesh(f"{name}_Hub", bm_hub, metal, collection_name)
    _add_bevel(hub_obj, 0.005, 2)
    parts.append(hub_obj)

    # Top 12-o'clock red marker.
    bm_mark = bmesh.new()
    _add_cylinder_to_bm(bm_mark, (0, 0, radius), tube_r * 1.06, 0.016, segments=18, rot_euler=(math.pi / 2, 0, 0))
    mark_obj = _create_mesh(f"{name}_TopMarker", bm_mark, accent, collection_name)
    parts.append(mark_obj)

    root = _parent_group(name, parts, location=location, collection_name=collection_name)
    root.rotation_euler = (0.0, math.radians(tilt_deg), 0.0)
    return root


def build_dashboard_cockpit(name="DashboardCockpit", width=1.45, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a multi-tiered automotive dashboard with gauge binnacle, infotainment screen, and vents."""
    dash_mat = mat_stitched_leather(f"{name}_Dash", base_color=(0.045, 0.045, 0.05, 1.0), roughness=0.48)
    trim_mat = mat_brushed_anodized(f"{name}_Trim")
    screen_mat = mat_emissive_glass(
        f"{name}_Screen",
        base_color=(0.05, 0.08, 0.12, 1.0),
        emission_color=(0.15, 0.55, 0.95, 1.0),
        emission_strength=3.5,
    )

    parts = []
    bm_body = bmesh.new()
    _add_box_to_bm(bm_body, (0, 0, 0.15), (width, 0.42, 0.24))
    _add_box_to_bm(bm_body, (-width * 0.24, -0.04, 0.29), (0.36, 0.28, 0.12))  # Gauge hood.
    body_obj = _create_mesh(f"{name}_Body", bm_body, dash_mat, collection_name)
    _add_bevel(body_obj, 0.018, 3)
    parts.append(body_obj)

    bm_trim = bmesh.new()
    _add_box_to_bm(bm_trim, (0, -0.215, 0.18), (width * 0.96, 0.015, 0.03))
    _add_box_to_bm(bm_trim, (0.04, -0.20, 0.28), (0.28, 0.03, 0.16))  # Screen housing.
    trim_obj = _create_mesh(f"{name}_Trim", bm_trim, trim_mat, collection_name)
    _add_bevel(trim_obj, 0.004, 2)
    parts.append(trim_obj)

    bm_scr = bmesh.new()
    _add_box_to_bm(bm_scr, (0.04, -0.216, 0.28), (0.25, 0.006, 0.135))
    _add_box_to_bm(bm_scr, (-width * 0.24, -0.182, 0.28), (0.28, 0.006, 0.095))
    scr_obj = _create_mesh(f"{name}_Displays", bm_scr, screen_mat, collection_name)
    parts.append(scr_obj)

    return _parent_group(name, parts, location=location, collection_name=collection_name)


def build_side_mirror(name="SideMirror", side=1, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build an aerodynamic automotive side mirror with stalk, cap, and LED turn strip."""
    paint = mat_car_paint_flake(f"{name}_Paint")
    trim = mat_brushed_anodized(f"{name}_Trim", base_color=(0.06, 0.06, 0.06, 1.0), metallic=0.15, roughness=0.4)
    glass = mat_brushed_anodized(f"{name}_MirrorGlass", base_color=(0.88, 0.91, 0.94, 1.0), metallic=1.0, roughness=0.02)
    led = mat_emissive_glass(f"{name}_TurnLED", emission_color=(1.0, 0.45, 0.02, 1.0), emission_strength=8.0)

    s = 1.0 if side >= 0 else -1.0
    parts = []

    bm_cap = bmesh.new()
    _add_box_to_bm(bm_cap, (s * 0.11, 0.0, 0.03), (0.18, 0.11, 0.095))
    cap_obj = _create_mesh(f"{name}_Cap", bm_cap, paint, collection_name)
    _add_bevel(cap_obj, 0.022, 3)
    parts.append(cap_obj)

    bm_stalk = bmesh.new()
    _add_box_to_bm(bm_stalk, (s * 0.03, 0.02, -0.02), (0.08, 0.055, 0.045))
    stalk_obj = _create_mesh(f"{name}_Stalk", bm_stalk, trim, collection_name)
    _add_bevel(stalk_obj, 0.006, 2)
    parts.append(stalk_obj)

    bm_gl = bmesh.new()
    _add_box_to_bm(bm_gl, (s * 0.11, 0.056, 0.03), (0.15, 0.005, 0.075))
    gl_obj = _create_mesh(f"{name}_Glass", bm_gl, glass, collection_name)
    parts.append(gl_obj)

    bm_led = bmesh.new()
    _add_box_to_bm(bm_led, (s * 0.12, -0.056, 0.025), (0.14, 0.008, 0.012))
    led_obj = _create_mesh(f"{name}_TurnSignal", bm_led, led, collection_name)
    parts.append(led_obj)

    return _parent_group(name, parts, location=location, collection_name=collection_name)


def build_exhaust_diffuser(name="ExhaustDiffuser", width=1.42, fin_count=5, dual_tips=True, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a rear aerodynamic diffuser with vertical strakes and chrome exhaust tips."""
    matte = mat_brushed_anodized(f"{name}_DiffuserMat", base_color=(0.05, 0.05, 0.055, 1.0), metallic=0.1, roughness=0.48)
    chrome = mat_brushed_anodized(f"{name}_Chrome", base_color=(0.82, 0.84, 0.88, 1.0), metallic=0.98, roughness=0.14)

    parts = []
    bm_diff = bmesh.new()
    _add_box_to_bm(bm_diff, (0, 0, 0.08), (width, 0.18, 0.14))
    span = width * 0.56
    for i in range(max(2, fin_count)):
        fx = -span * 0.5 + (span * i) / max(1, fin_count - 1)
        _add_box_to_bm(bm_diff, (fx, 0.04, 0.05), (0.016, 0.22, 0.11))
    diff_obj = _create_mesh(f"{name}_Body", bm_diff, matte, collection_name)
    _add_bevel(diff_obj, 0.005, 2)
    parts.append(diff_obj)

    bm_tips = bmesh.new()
    tip_xs = [-width * 0.34, width * 0.34]
    if dual_tips:
        tip_xs = [-width * 0.38, -width * 0.30, width * 0.30, width * 0.38]
    for tx in tip_xs:
        _add_cylinder_to_bm(bm_tips, (tx, 0.09, 0.08), 0.042, 0.14, segments=24, rot_euler=(math.pi / 2, 0, 0))
    tips_obj = _create_mesh(f"{name}_Tips", bm_tips, chrome, collection_name)
    _add_bevel(tips_obj, 0.003, 2)
    parts.append(tips_obj)

    return _parent_group(name, parts, location=location, collection_name=collection_name)


def build_involute_gear(name="Gear", teeth=20, module=0.015, thickness=0.025, bore_radius=0.03, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a precision mechanical spur gear with involute-style tooth profile and center bore."""
    metal = mat_weathered_metal(f"{name}_Steel", wear=0.3)
    pitch_r = (teeth * module) * 0.5
    outer_r = pitch_r + module
    root_r = max(bore_radius + 0.01, pitch_r - 1.25 * module)

    bm = bmesh.new()
    outer_verts = []
    inner_verts = []
    steps_per_tooth = 4
    total = teeth * steps_per_tooth
    for i in range(total):
        ang = (2.0 * math.pi * i) / total
        phase = i % steps_per_tooth
        r = outer_r if phase in (1, 2) else root_r
        outer_verts.append(bm.verts.new((math.cos(ang) * r, math.sin(ang) * r, 0.0)))
        inner_verts.append(bm.verts.new((math.cos(ang) * bore_radius, math.sin(ang) * bore_radius, 0.0)))

    for i in range(total):
        inext = (i + 1) % total
        bm.faces.new((inner_verts[i], outer_verts[i], outer_verts[inext], inner_verts[inext]))

    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    res = bmesh.ops.extrude_face_region(bm, geom=bm.faces[:])
    top_verts = [ele for ele in res["geom"] if isinstance(ele, bmesh.types.BMVert)]
    bmesh.ops.translate(bm, verts=top_verts, vec=(0.0, 0.0, thickness))

    obj = _create_mesh(name, bm, metal, collection_name, location=location, smooth=False)
    _add_bevel(obj, 0.0015, 2)
    return obj


def build_fastener_bolt(name="HexBolt", radius=0.008, length=0.04, head_type="hex", location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a hex or socket-cap bolt with chamfered head and threaded-look shaft."""
    metal = mat_weathered_metal(f"{name}_BoltSteel", wear=0.25)
    bm = bmesh.new()
    head_segs = 6 if head_type == "hex" else 24
    _add_cylinder_to_bm(bm, (0, 0, length + radius * 0.45), radius * 1.75, radius * 0.9, segments=head_segs)
    _add_cylinder_to_bm(bm, (0, 0, length * 0.5), radius, length, segments=20)
    obj = _create_mesh(name, bm, metal, collection_name, location=location)
    _add_bevel(obj, radius * 0.12, 2)
    return obj


def build_cable_hose(name="CableHose", points=None, radius=0.012, resolution=16, collection_name="HeroAsset"):
    """Build a smooth Bezier cable, brake line, or coolant hose along control points."""
    if not points:
        points = [(0, 0, 0), (0.2, 0.08, 0.12), (0.45, -0.05, 0.18), (0.65, 0.0, 0.05)]

    curve_data = bpy.data.curves.new(f"{name}_Curve", type="CURVE")
    curve_data.dimensions = "3D"
    curve_data.bevel_depth = radius
    curve_data.bevel_resolution = max(3, resolution // 4)
    curve_data.resolution_u = resolution

    spline = curve_data.splines.new("NURBS")
    spline.points.add(len(points) - 1)
    for idx, pt in enumerate(points):
        spline.points[idx].co = (pt[0], pt[1], pt[2], 1.0)
    spline.use_endpoint_u = True

    obj = bpy.data.objects.new(name, curve_data)
    _link_obj(obj, collection_name)
    mat = mat_stitched_leather(f"{name}_Rubber", base_color=(0.03, 0.03, 0.035, 1.0), roughness=0.55)
    obj.data.materials.append(mat)
    return obj


# ---------------------------------------------------------------------------
# Module 3: Architectural & Interior
# ---------------------------------------------------------------------------


def build_mullioned_window(name="MullionedWindow", width=1.4, height=1.8, cols=2, rows=3, depth=0.12, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a multi-pane mullioned architectural window with sill and glass panes."""
    frame_mat = mat_wood_grain(f"{name}_FrameWood")
    glass_mat = mat_frosted_acrylic(f"{name}_PaneGlass", roughness=0.04, transmission=0.92, ior=1.52)

    parts = []
    bm_frame = bmesh.new()
    fw = 0.06
    # Outer frame + sill.
    _add_box_to_bm(bm_frame, (-width * 0.5 + fw * 0.5, 0, height * 0.5), (fw, depth, height))
    _add_box_to_bm(bm_frame, (width * 0.5 - fw * 0.5, 0, height * 0.5), (fw, depth, height))
    _add_box_to_bm(bm_frame, (0, 0, height - fw * 0.5), (width, depth, fw))
    _add_box_to_bm(bm_frame, (0, -0.02, 0.025), (width + 0.08, depth + 0.06, 0.05))  # Sill.

    inner_w = width - fw * 2
    inner_h = height - fw * 2
    for c in range(1, max(1, cols)):
        mx = -inner_w * 0.5 + (inner_w * c) / cols
        _add_box_to_bm(bm_frame, (mx, 0, height * 0.5), (0.03, depth * 0.55, inner_h))
    for r in range(1, max(1, rows)):
        mz = fw + (inner_h * r) / rows
        _add_box_to_bm(bm_frame, (0, 0, mz), (inner_w, depth * 0.55, 0.03))

    frame_obj = _create_mesh(f"{name}_Frame", bm_frame, frame_mat, collection_name)
    _add_bevel(frame_obj, 0.004, 2)
    parts.append(frame_obj)

    bm_glass = bmesh.new()
    _add_box_to_bm(bm_glass, (0, 0, height * 0.5), (inner_w, 0.012, inner_h))
    glass_obj = _create_mesh(f"{name}_Glass", bm_glass, glass_mat, collection_name)
    parts.append(glass_obj)

    return _parent_group(name, parts, location=location, collection_name=collection_name)


def build_paneled_door(name="PaneledDoor", width=0.92, height=2.15, thickness=0.05, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a recessed paneled interior/exterior door with casing and brass handle."""
    wood = mat_wood_grain(f"{name}_Wood")
    brass = mat_brushed_anodized(f"{name}_Brass", base_color=(0.76, 0.58, 0.24, 1.0), metallic=0.95, roughness=0.22)

    parts = []
    bm_door = bmesh.new()
    _add_box_to_bm(bm_door, (0, 0, height * 0.5), (width, thickness, height))
    # Recessed-look raised trim panels.
    _add_box_to_bm(bm_door, (0, -thickness * 0.52, height * 0.68), (width * 0.64, 0.012, height * 0.36))
    _add_box_to_bm(bm_door, (0, -thickness * 0.52, height * 0.26), (width * 0.64, 0.012, height * 0.28))
    door_obj = _create_mesh(f"{name}_Leaf", bm_door, wood, collection_name)
    _add_bevel(door_obj, 0.005, 2)
    parts.append(door_obj)

    bm_hw = bmesh.new()
    _add_box_to_bm(bm_hw, (width * 0.38, -thickness * 0.7, 1.02), (0.045, 0.02, 0.16))
    _add_box_to_bm(bm_hw, (width * 0.33, -thickness * 1.35, 1.02), (0.12, 0.022, 0.022))
    hw_obj = _create_mesh(f"{name}_Handle", bm_hw, brass, collection_name)
    _add_bevel(hw_obj, 0.003, 2)
    parts.append(hw_obj)

    return _parent_group(name, parts, location=location, collection_name=collection_name)


def build_staircase(name="Staircase", steps=14, width=1.1, step_rise=0.18, step_run=0.28, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build an architectural staircase with treads, stringer, and handrail."""
    tread_mat = mat_wood_grain(f"{name}_TreadWood")
    steel_mat = mat_brushed_anodized(f"{name}_Steel", base_color=(0.10, 0.10, 0.11, 1.0))

    parts = []
    bm_treads = bmesh.new()
    for i in range(max(1, steps)):
        y = i * step_run
        z = (i + 1) * step_rise
        _add_box_to_bm(bm_treads, (0, y, z), (width, step_run + 0.02, 0.045))
    treads_obj = _create_mesh(f"{name}_Treads", bm_treads, tread_mat, collection_name)
    _add_bevel(treads_obj, 0.005, 2)
    parts.append(treads_obj)

    bm_rail = bmesh.new()
    for i in range(0, max(1, steps), 2):
        y = i * step_run
        z = (i + 1) * step_rise + 0.45
        _add_box_to_bm(bm_rail, (-width * 0.48, y, z), (0.025, 0.025, 0.90))
        _add_box_to_bm(bm_rail, (width * 0.48, y, z), (0.025, 0.025, 0.90))
    total_run = max(1, steps - 1) * step_run
    total_rise = max(1, steps - 1) * step_rise
    rail_len = math.hypot(total_run, total_rise)
    rail_ang = math.atan2(total_rise, total_run)
    for sx in (-width * 0.48, width * 0.48):
        mat = (
            Matrix.Translation((sx, total_run * 0.5, total_rise * 0.5 + 0.92 + step_rise))
            @ Euler((rail_ang, 0, 0), "XYZ").to_matrix().to_4x4()
            @ Matrix.Diagonal((0.045, rail_len, 0.035, 1.0))
        )
        bmesh.ops.create_cube(bm_rail, size=1.0, matrix=mat)
    rail_obj = _create_mesh(f"{name}_Railing", bm_rail, steel_mat, collection_name)
    _add_bevel(rail_obj, 0.004, 2)
    parts.append(rail_obj)

    return _parent_group(name, parts, location=location, collection_name=collection_name)


def build_pitched_roof(name="PitchedRoof", width=6.0, length=8.0, pitch_deg=32.0, overhang=0.45, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a pitched gable roof with ridge beam and overhanging eaves."""
    roof_mat = mat_concrete_weathered(f"{name}_RoofSlate", base_color=(0.16, 0.17, 0.19, 1.0), roughness=0.72)
    half_w = width * 0.5 + overhang
    ridge_h = math.tan(math.radians(pitch_deg)) * half_w
    slope_len = math.hypot(half_w, ridge_h)
    ang = math.radians(pitch_deg)

    bm = bmesh.new()
    for side in (-1.0, 1.0):
        mat = (
            Matrix.Translation((side * half_w * 0.5, 0.0, ridge_h * 0.5))
            @ Euler((0, -side * ang, 0), "XYZ").to_matrix().to_4x4()
            @ Matrix.Diagonal((slope_len, length + overhang * 2.0, 0.14, 1.0))
        )
        bmesh.ops.create_cube(bm, size=1.0, matrix=mat)
    _add_box_to_bm(bm, (0, 0, ridge_h), (0.18, length + overhang * 2.05, 0.16))

    obj = _create_mesh(name, bm, roof_mat, collection_name, location=location)
    _add_bevel(obj, 0.01, 2)
    return obj


def build_fluted_column(name="FlutedColumn", radius=0.28, height=3.6, flutes=20, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a classical fluted architectural column with plinth base and capital."""
    stone = mat_aged_limestone(f"{name}_Limestone")
    bm = bmesh.new()

    # Plinth + torus base.
    _add_box_to_bm(bm, (0, 0, 0.12), (radius * 2.8, radius * 2.8, 0.24))
    _add_cylinder_to_bm(bm, (0, 0, 0.28), radius * 1.2, 0.10, segments=32)

    # Fluted shaft.
    shaft_h = max(0.5, height - 0.62)
    shaft_segs = flutes * 2
    ring_bot = []
    ring_top = []
    for i in range(shaft_segs):
        ang = (2.0 * math.pi * i) / shaft_segs
        r = radius * (0.91 if i % 2 == 1 else 1.0)
        ring_bot.append(bm.verts.new((math.cos(ang) * r, math.sin(ang) * r, 0.33)))
        ring_top.append(bm.verts.new((math.cos(ang) * r * 0.88, math.sin(ang) * r * 0.88, 0.33 + shaft_h)))
    for i in range(shaft_segs):
        inext = (i + 1) % shaft_segs
        bm.faces.new((ring_bot[i], ring_bot[inext], ring_top[inext], ring_top[i]))

    # Capital.
    _add_cylinder_to_bm(bm, (0, 0, height - 0.22), radius * 1.15, 0.14, segments=32)
    _add_box_to_bm(bm, (0, 0, height - 0.08), (radius * 2.7, radius * 2.7, 0.16))

    obj = _create_mesh(name, bm, stone, collection_name, location=location)
    _add_bevel(obj, 0.008, 2)
    return obj


def build_molding_trim(name="MoldingTrim", points=None, profile_width=0.08, profile_height=0.12, collection_name="HeroAsset"):
    """Build a swept architectural crown/baseboard molding along a 3D path."""
    if not points:
        points = [(-2, -2, 0), (2, -2, 0), (2, 2, 0), (-2, 2, 0)]

    wood = mat_wood_grain(f"{name}_MoldingWood", dark_color=(0.75, 0.73, 0.70, 1.0), light_color=(0.88, 0.86, 0.82, 1.0))
    curve_data = bpy.data.curves.new(f"{name}_Curve", type="CURVE")
    curve_data.dimensions = "3D"
    curve_data.bevel_depth = min(profile_width, profile_height) * 0.5
    curve_data.bevel_resolution = 2

    spline = curve_data.splines.new("POLY")
    spline.points.add(len(points) - 1)
    for idx, pt in enumerate(points):
        spline.points[idx].co = (pt[0], pt[1], pt[2], 1.0)
    spline.use_cyclic_u = True

    obj = bpy.data.objects.new(name, curve_data)
    _link_obj(obj, collection_name)
    obj.data.materials.append(wood)
    return obj


# ---------------------------------------------------------------------------
# Module 4: Organic Nature & Scatter
# ---------------------------------------------------------------------------


def build_branching_tree(name="BranchingTree", height=5.5, trunk_radius=0.24, levels=3, seed=42, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a multi-level procedural branching tree with canopy foliage clusters."""
    rng = random.Random(seed)
    bark_mat = mat_wood_grain(f"{name}_Bark", dark_color=(0.11, 0.07, 0.04, 1.0), light_color=(0.22, 0.15, 0.09, 1.0), roughness=0.90)
    leaf_mat = mat_fabric_weave(f"{name}_Foliage", base_color=(0.11, 0.28, 0.08, 1.0), roughness=0.72, weave_scale=40.0)

    bm_bark = bmesh.new()
    bm_leaf = bmesh.new()

    def _grow_branch(origin, direction, length, r_base, depth):
        tip = origin + direction.normalized() * length
        mid = (origin + tip) * 0.5
        rot = Vector((0, 0, 1)).rotation_difference(direction.normalized()).to_matrix().to_4x4()
        mat = Matrix.Translation(mid) @ rot
        bmesh.ops.create_cone(
            bm_bark,
            cap_ends=True,
            cap_tris=False,
            segments=max(6, 12 - depth * 2),
            radius1=r_base,
            radius2=r_base * 0.62,
            depth=length,
            matrix=mat,
        )
        if depth >= levels:
            bmesh.ops.create_icosphere(
                bm_leaf,
                subdivisions=2,
                radius=max(0.35, length * 0.72),
                matrix=Matrix.Translation(tip),
            )
            return

        branches = 3 if depth == 0 else 2
        for b in range(branches):
            az = (2.0 * math.pi * b) / branches + rng.uniform(-0.4, 0.4)
            spread = rng.uniform(0.38, 0.68)
            new_dir = Vector((
                direction.x + math.cos(az) * spread,
                direction.y + math.sin(az) * spread,
                max(0.25, direction.z * 0.85),
            )).normalized()
            _grow_branch(tip, new_dir, length * rng.uniform(0.62, 0.75), r_base * 0.62, depth + 1)

    _grow_branch(Vector((0, 0, 0)), Vector((0.03, -0.02, 1.0)), height * 0.42, trunk_radius, 0)

    trunk_obj = _create_mesh(f"{name}_Trunk", bm_bark, bark_mat, collection_name)
    leaf_obj = _create_mesh(f"{name}_Canopy", bm_leaf, leaf_mat, collection_name)
    return _parent_group(name, [trunk_obj, leaf_obj], location=location, collection_name=collection_name)


def build_cliff_terrain(name="CliffTerrain", size_x=16.0, size_y=16.0, subdivisions=48, height_scale=3.5, seed=7, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a multi-octave noise cliff/terrain mesh with limestone rock shader."""
    rock_mat = mat_aged_limestone(f"{name}_Rock")
    bm = bmesh.new()
    bmesh.ops.create_grid(bm, x_segments=subdivisions, y_segments=subdivisions, size=0.5)
    offset = Vector((seed * 13.7, seed * 5.3, 0.0))

    for v in bm.verts:
        wx = v.co.x * size_x
        wy = v.co.y * size_y
        p = Vector((wx * 0.14, wy * 0.14, 0.0)) + offset
        n = noise.multi_fractal(p, 1.0, 2.1, 4)
        wz = max(0.0, n * height_scale)
        v.co = Vector((wx, wy, wz))

    obj = _create_mesh(name, bm, rock_mat, collection_name, location=location)
    return obj


def scatter_on_surface(target_obj, asset_objects, count=40, min_scale=0.7, max_scale=1.35, align_to_normal=True, seed=11, collection_name="Scatter"):
    """Scatter linked duplicates of asset_objects across target_obj faces."""
    if target_obj is None or target_obj.type != "MESH" or not asset_objects:
        return []
    rng = random.Random(seed)
    mesh = target_obj.data
    if not mesh.polygons:
        return []

    world_mat = target_obj.matrix_world
    normal_mat = world_mat.to_3x3().inverted_safe().transposed()
    created = []
    for i in range(count):
        poly = rng.choice(mesh.polygons)
        world_pos = world_mat @ poly.center
        world_n = (normal_mat @ poly.normal).normalized()
        src = rng.choice(asset_objects)
        dup = src.copy()
        dup.data = src.data
        dup.name = f"{src.name}_Scatter_{i:03d}"
        dup.location = world_pos
        s = rng.uniform(min_scale, max_scale)
        dup.scale = (s, s, s)
        if align_to_normal:
            rot = Vector((0, 0, 1)).rotation_difference(world_n).to_euler()
            rot.z += rng.uniform(0, 2.0 * math.pi)
            dup.rotation_euler = rot
        else:
            dup.rotation_euler = (0, 0, rng.uniform(0, 2.0 * math.pi))
        _link_obj(dup, collection_name)
        created.append(dup)
    return created


# ---------------------------------------------------------------------------
# Module 5: Soft Surfaces, Cloth & Mecha
# ---------------------------------------------------------------------------


def build_tufted_cushion(name="TuftedCushion", width=0.75, depth=0.75, height=0.18, tufts_x=3, tufts_y=3, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a soft tufted sofa/chair cushion with pillowed top and button dimples."""
    fabric = mat_fabric_weave(f"{name}_Fabric")
    bm = bmesh.new()
    segs_x, segs_y = max(16, tufts_x * 6), max(16, tufts_y * 6)
    bmesh.ops.create_grid(bm, x_segments=segs_x, y_segments=segs_y, size=0.5)

    for v in bm.verts:
        nx = v.co.x * 2.0
        ny = v.co.y * 2.0
        dome = max(0.0, (1.0 - nx * nx * 0.72) * (1.0 - ny * ny * 0.72))
        tuft = abs(math.sin(nx * math.pi * tufts_x * 0.5) * math.sin(ny * math.pi * tufts_y * 0.5))
        v.co = Vector((v.co.x * width, v.co.y * depth, height * (0.25 + 0.75 * dome * (0.65 + 0.35 * tuft))))

    obj = _create_mesh(name, bm, fabric, collection_name, location=location)
    sub = obj.modifiers.new("SmoothSubdiv", "SUBSURF")
    sub.levels = 1
    sub.render_levels = 2
    return obj


def build_draped_cloth(name="DrapedCloth", width=1.6, length=2.0, subdivisions=32, drape_amp=0.14, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a draped fabric runner/tablecloth with natural gravity folds."""
    fabric = mat_fabric_weave(f"{name}_Cloth", base_color=(0.55, 0.52, 0.48, 1.0))
    bm = bmesh.new()
    bmesh.ops.create_grid(bm, x_segments=subdivisions, y_segments=subdivisions, size=0.5)

    for v in bm.verts:
        x = v.co.x * width
        y = v.co.y * length
        fold = math.sin(x * 8.0) * math.cos(y * 3.0) * drape_amp * (abs(v.co.y) * 1.4)
        drop = -max(0.0, (abs(v.co.y) - 0.32)) * 0.75
        v.co = Vector((x, y, fold + drop))

    obj = _create_mesh(name, bm, fabric, collection_name, location=location)
    sol = obj.modifiers.new("Thickness", "SOLIDIFY")
    sol.thickness = 0.008
    return obj


def build_mecha_joint(name="MechaJoint", radius=0.12, width=0.22, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build an articulated robotic/mecha cylindrical hinge joint with hydraulic collar."""
    metal = mat_weathered_metal(f"{name}_ArmorMetal")
    accent = mat_brushed_anodized(f"{name}_Titanium", base_color=(0.45, 0.48, 0.52, 1.0))

    parts = []
    bm_core = bmesh.new()
    _add_cylinder_to_bm(bm_core, (0, 0, 0), radius, width, segments=28, rot_euler=(0, math.pi / 2, 0))
    _add_cylinder_to_bm(bm_core, (0, 0, 0), radius * 1.24, width * 0.45, segments=28, rot_euler=(0, math.pi / 2, 0))
    core_obj = _create_mesh(f"{name}_Drum", bm_core, metal, collection_name)
    _add_bevel(core_obj, 0.004, 2)
    parts.append(core_obj)

    bm_cap = bmesh.new()
    _add_cylinder_to_bm(bm_cap, (-width * 0.52, 0, 0), radius * 0.65, 0.025, segments=16, rot_euler=(0, math.pi / 2, 0))
    _add_cylinder_to_bm(bm_cap, (width * 0.52, 0, 0), radius * 0.65, 0.025, segments=16, rot_euler=(0, math.pi / 2, 0))
    cap_obj = _create_mesh(f"{name}_Caps", bm_cap, accent, collection_name)
    _add_bevel(cap_obj, 0.003, 2)
    parts.append(cap_obj)

    return _parent_group(name, parts, location=location, collection_name=collection_name)


def build_armor_plate(name="ArmorPlate", width=0.45, height=0.55, thickness=0.025, curve_amount=0.06, location=(0, 0, 0), collection_name="HeroAsset"):
    """Build a curved hard-surface sci-fi/mecha armor plate with chamfered edges."""
    metal = mat_weathered_metal(f"{name}_PlateMetal")
    bm = bmesh.new()
    bmesh.ops.create_grid(bm, x_segments=12, y_segments=12, size=0.5)
    for v in bm.verts:
        nx = v.co.x * 2.0
        v.co = Vector((v.co.x * width, -curve_amount * (1.0 - nx * nx), v.co.y * height))

    obj = _create_mesh(name, bm, metal, collection_name, location=location)
    sol = obj.modifiers.new("PlateThickness", "SOLIDIFY")
    sol.thickness = thickness
    _add_bevel(obj, 0.004, 3)
    return obj
