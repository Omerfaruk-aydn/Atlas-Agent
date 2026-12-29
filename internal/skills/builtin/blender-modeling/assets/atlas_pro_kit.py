"""Atlas Pro Modeling Kit (prokit) for local Blender (bpy + bmesh).

Designed for Sketchfab / AAA hard-surface, automotive (e.g. Golf GTI class-A
panels, alloy wheels, brake calipers, LED projector headlights, honeycomb
grilles), architectural, and organic asset production with clean bevels,
weighted normals, Smart UV unwrapping, and Draco-compressed .glb export.
"""

from __future__ import annotations

import math
import os
import random

import bmesh
import bpy
from mathutils import Euler, Matrix, Vector


def _ensure_collection(name: str):
    if name in bpy.data.collections:
        return bpy.data.collections[name]
    col = bpy.data.collections.new(name)
    bpy.context.scene.collection.children.link(col)
    return col


def link_to_collection(obj, collection_name: str = "HeroAsset"):
    col = _ensure_collection(collection_name)
    if obj.name not in col.objects:
        col.objects.link(obj)
    for c in list(obj.users_collection):
        if c != col:
            c.objects.unlink(obj)
    return obj


def _set_smooth_auto(obj):
    if obj.type != "MESH":
        return
    for poly in obj.data.polygons:
        poly.use_smooth = True
    if hasattr(obj.data, "use_auto_smooth"):
        obj.data.use_auto_smooth = True
        obj.data.auto_smooth_angle = math.radians(35.0)
    elif hasattr(obj.data, "set_sharp_from_angle"):
        obj.data.set_sharp_from_angle(angle=math.radians(35.0))
    else:
        bm = bmesh.new()
        try:
            bm.from_mesh(obj.data)
            for edge in bm.edges:
                edge.smooth = len(edge.link_faces) == 2 and edge.calc_face_angle(0.0) <= math.radians(35.0)
            bm.to_mesh(obj.data)
        finally:
            bm.free()
        obj.data.update()


def apply_pro_finish(
    obj,
    bevel_width: float = 0.004,
    bevel_segments: int = 3,
    subdiv_levels: int = 0,
    weighted_normals: bool = True,
):
    """Apply clean bevels, optional Catmull-Clark subdiv, and weighted normals."""
    if obj is None or obj.type != "MESH":
        return obj
    _set_smooth_auto(obj)

    if bevel_width > 0:
        bev = obj.modifiers.get("ProBevel") or obj.modifiers.new("ProBevel", "BEVEL")
        bev.width = bevel_width
        bev.segments = bevel_segments
        bev.limit_method = "ANGLE"
        bev.angle_limit = math.radians(30.0)
        bev.harden_normals = False
        bev.use_clamp_overlap = True

    if subdiv_levels > 0:
        sub = obj.modifiers.get("ProSubdiv") or obj.modifiers.new("ProSubdiv", "SUBSURF")
        sub.levels = subdiv_levels
        sub.render_levels = subdiv_levels

    if weighted_normals:
        wn = obj.modifiers.get("ProWeightedNormal") or obj.modifiers.new(
            "ProWeightedNormal", "WEIGHTED_NORMAL"
        )
        wn.keep_sharp = True
    return obj


def cut_panel_gap(
    obj,
    plane_co=(0.0, 0.0, 0.0),
    plane_no=(1.0, 0.0, 0.0),
    gap_width: float = 0.004,
):
    """Bisect a mesh along a plane and solidify/inset a crisp shutline seam."""
    if obj is None or obj.type != "MESH":
        return obj
    bm = bmesh.new()
    bm.from_mesh(obj.data)
    res = bmesh.ops.bisect_plane(
        bm,
        geom=bm.verts[:] + bm.edges[:] + bm.faces[:],
        plane_co=Vector(plane_co),
        plane_no=Vector(plane_no).normalized(),
        clear_inner=False,
        clear_outer=False,
    )
    cut_edges = [g for g in res["geom_cut"] if isinstance(g, bmesh.types.BMEdge)]
    if cut_edges:
        bmesh.ops.bevel(
            bm,
            geom=cut_edges,
            offset=gap_width * 0.5,
            segments=2,
            affect="EDGES",
            clamp_overlap=True,
        )
    bm.to_mesh(obj.data)
    bm.free()
    obj.data.update()
    return obj


def recess_panel(obj, face_indices, inset: float = 0.015, depth: float = 0.02):
    """Inset and extrude selected faces inward for vents, intakes, or plates."""
    if obj is None or obj.type != "MESH" or not face_indices:
        return obj
    bm = bmesh.new()
    bm.from_mesh(obj.data)
    bm.faces.ensure_lookup_table()
    targets = [bm.faces[i] for i in face_indices if 0 <= i < len(bm.faces)]
    if targets:
        inset_res = bmesh.ops.inset_region(
            bm, faces=targets, thickness=inset, depth=0.0, use_boundary=True
        )
        inner_faces = targets
        if depth != 0.0:
            ext = bmesh.ops.extrude_face_region(bm, geom=inner_faces)
            verts = [g for g in ext["geom"] if isinstance(g, bmesh.types.BMVert)]
            for f in inner_faces:
                bmesh.ops.translate(bm, verts=verts, vec=-f.normal * depth)
                break
        _ = inset_res
    bm.to_mesh(obj.data)
    bm.free()
    obj.data.update()
    return obj


def _make_principled_material(
    name: str,
    base_color=(0.8, 0.8, 0.8, 1.0),
    metallic: float = 0.0,
    roughness: float = 0.5,
    coat_weight: float = 0.0,
    coat_roughness: float = 0.05,
    transmission: float = 0.0,
    ior: float = 1.45,
    emission_color=None,
    emission_strength: float = 0.0,
):
    mat = bpy.data.materials.get(name) or bpy.data.materials.new(name)
    mat.use_nodes = True
    nt = mat.node_tree
    bsdf = nt.nodes.get("Principled BSDF")
    if bsdf is None:
        nt.nodes.clear()
        bsdf = nt.nodes.new("ShaderNodeBsdfPrincipled")
        out = nt.nodes.new("ShaderNodeOutputMaterial")
        nt.links.new(bsdf.outputs["BSDF"], out.inputs["Surface"])

    c = tuple(base_color) + (1.0,) if len(base_color) == 3 else tuple(base_color)
    bsdf.inputs["Base Color"].default_value = c
    bsdf.inputs["Metallic"].default_value = metallic
    bsdf.inputs["Roughness"].default_value = roughness

    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = coat_weight
        bsdf.inputs["Coat Roughness"].default_value = coat_roughness
    elif "Clearcoat" in bsdf.inputs:
        bsdf.inputs["Clearcoat"].default_value = coat_weight
        bsdf.inputs["Clearcoat Roughness"].default_value = coat_roughness

    if "Transmission Weight" in bsdf.inputs:
        bsdf.inputs["Transmission Weight"].default_value = transmission
    elif "Transmission" in bsdf.inputs:
        bsdf.inputs["Transmission"].default_value = transmission
    bsdf.inputs["IOR"].default_value = ior

    if emission_color is not None and emission_strength > 0:
        ec = tuple(emission_color) + (1.0,) if len(emission_color) == 3 else tuple(emission_color)
        if "Emission Color" in bsdf.inputs:
            bsdf.inputs["Emission Color"].default_value = ec
            bsdf.inputs["Emission Strength"].default_value = emission_strength
        elif "Emission" in bsdf.inputs:
            bsdf.inputs["Emission"].default_value = ec
    return mat


def build_car_paint_material(
    name: str = "CarPaint",
    base_color=(0.76, 0.03, 0.04),
    metallic: float = 0.85,
    roughness: float = 0.16,
):
    return _make_principled_material(
        name, base_color=base_color, metallic=metallic, roughness=roughness, coat_weight=1.0, coat_roughness=0.03
    )


def build_glass_material(name: str = "AutoGlass", tint=(0.08, 0.11, 0.14), roughness: float = 0.04):
    return _make_principled_material(
        name, base_color=tint, metallic=0.0, roughness=roughness, transmission=0.88, ior=1.52, coat_weight=0.5
    )


def build_rubber_tire_material(name: str = "TireRubber"):
    return _make_principled_material(name, base_color=(0.045, 0.047, 0.05), metallic=0.0, roughness=0.78)


def build_brushed_metal_material(name: str = "BrushedAlloy", color=(0.72, 0.74, 0.77), roughness: float = 0.24):
    return _make_principled_material(name, base_color=color, metallic=0.96, roughness=roughness)


def build_carbon_fiber_material(name: str = "CarbonFiber"):
    return _make_principled_material(
        name, base_color=(0.04, 0.042, 0.045), metallic=0.2, roughness=0.28, coat_weight=0.7, coat_roughness=0.08
    )


def build_headlight_emissive_material(name: str = "LED_DRL", color=(1.0, 0.96, 0.90), strength: float = 12.0):
    return _make_principled_material(
        name, base_color=color, roughness=0.1, emission_color=color, emission_strength=strength
    )


def _create_mesh_obj(name: str, bm: bmesh.types.BMesh, material=None, collection_name: str = "HeroAsset"):
    mesh = bpy.data.meshes.new(name + "_Mesh")
    bm.normal_update()
    bm.to_mesh(mesh)
    bm.free()
    obj = bpy.data.objects.new(name, mesh)
    link_to_collection(obj, collection_name)
    if material is not None:
        obj.data.materials.append(material)
    _set_smooth_auto(obj)
    return obj


def build_wheel_assembly(
    name: str = "Wheel_FL",
    radius: float = 0.33,
    width: float = 0.235,
    spokes: int = 5,
    caliper_color=(0.82, 0.04, 0.04),
    side: int = 1,
    collection_name: str = "HeroAsset",
):
    """Build a multi-part Sketchfab-grade wheel: tire, alloy spokes, lugs, brake rotor & caliper."""
    root = bpy.data.objects.new(name, None)
    link_to_collection(root, collection_name)

    tire_mat = build_rubber_tire_material(f"{name}_TireMat")
    rim_mat = build_brushed_metal_material(f"{name}_RimMat", color=(0.78, 0.80, 0.84), roughness=0.20)
    dark_alloy = build_brushed_metal_material(f"{name}_DarkRimMat", color=(0.12, 0.13, 0.15), roughness=0.32)
    rotor_mat = build_brushed_metal_material(f"{name}_RotorMat", color=(0.56, 0.58, 0.60), roughness=0.30)
    caliper_mat = build_car_paint_material(f"{name}_CaliperMat", base_color=caliper_color, metallic=0.6, roughness=0.25)

    rim_r = radius * 0.68

    # 1. Contoured Tire Profile (lathed around X axis)
    bm = bmesh.new()
    profile = [
        (width * 0.42, rim_r * 0.98),
        (width * 0.49, rim_r + (radius - rim_r) * 0.45),
        (width * 0.46, radius * 0.965),
        (width * 0.34, radius),
        (0.0, radius * 1.004),
        (-width * 0.34, radius),
        (-width * 0.46, radius * 0.965),
        (-width * 0.49, rim_r + (radius - rim_r) * 0.45),
        (-width * 0.42, rim_r * 0.98),
    ]
    rings = []
    segs = 48
    for a in range(segs):
        ang = (a / segs) * math.tau
        ca, sa = math.cos(ang), math.sin(ang)
        ring = [bm.verts.new((px, ca * pr, sa * pr)) for px, pr in profile]
        rings.append(ring)
    for a in range(segs):
        r0 = rings[a]
        r1 = rings[(a + 1) % segs]
        for k in range(len(profile) - 1):
            bm.faces.new((r0[k], r1[k], r1[k + 1], r0[k + 1]))
    tire = _create_mesh_obj(f"{name}_Tire", bm, tire_mat, collection_name)
    tire.parent = root
    apply_pro_finish(tire, bevel_width=0.0, subdiv_levels=1)

    # 2. Alloy Rim Barrel + Lip
    bm_rim = bmesh.new()
    bmesh.ops.create_cone(
        bm_rim,
        cap_ends=False,
        cap_tris=False,
        segments=40,
        radius1=rim_r,
        radius2=rim_r,
        depth=width * 0.84,
        matrix=Matrix.Rotation(math.radians(90), 4, "Y"),
    )
    rim_barrel = _create_mesh_obj(f"{name}_RimBarrel", bm_rim, dark_alloy, collection_name)
    rim_barrel.parent = root

    # 3. Sculpted Split-Spoke Alloy Face + Hub + 5 Lug Nuts
    bm_sp = bmesh.new()
    hub_x = side * (width * 0.30)
    bmesh.ops.create_cone(
        bm_sp,
        cap_ends=True,
        segments=24,
        radius1=rim_r * 0.28,
        radius2=rim_r * 0.25,
        depth=width * 0.14,
        matrix=Matrix.Translation((hub_x, 0, 0)) @ Matrix.Rotation(math.radians(90), 4, "Y"),
    )
    for s in range(spokes):
        base_ang = (s / spokes) * math.tau
        for offset in (-0.16, 0.16):
            ang = base_ang + offset
            spoke_len = rim_r * 0.72
            mat = (
                Matrix.Translation((hub_x + side * 0.01, math.cos(ang) * (rim_r * 0.56), math.sin(ang) * (rim_r * 0.56)))
                @ Matrix.Rotation(ang, 4, "X")
                @ Matrix.Scale(spoke_len, 4, (0, 1, 0))
            )
            bmesh.ops.create_cube(bm_sp, size=1.0, matrix=mat @ Matrix.Diagonal((0.024, 1.0, 0.026, 1.0)))
    for l_idx in range(5):
        lang = (l_idx / 5.0) * math.tau
        lmat = (
            Matrix.Translation((hub_x + side * 0.055, math.cos(lang) * (rim_r * 0.17), math.sin(lang) * (rim_r * 0.17)))
            @ Matrix.Rotation(math.radians(90), 4, "Y")
        )
        bmesh.ops.create_cone(bm_sp, cap_ends=True, segments=6, radius1=0.012, radius2=0.010, depth=0.02, matrix=lmat)
    spokes_obj = _create_mesh_obj(f"{name}_Spokes", bm_sp, rim_mat, collection_name)
    spokes_obj.parent = root
    apply_pro_finish(spokes_obj, bevel_width=0.0025, bevel_segments=2)

    # 4. Brake Rotor & Caliper
    bm_rot = bmesh.new()
    bmesh.ops.create_cone(
        bm_rot,
        cap_ends=True,
        segments=36,
        radius1=rim_r * 0.72,
        radius2=rim_r * 0.72,
        depth=0.028,
        matrix=Matrix.Translation((side * width * 0.12, 0, 0)) @ Matrix.Rotation(math.radians(90), 4, "Y"),
    )
    rotor = _create_mesh_obj(f"{name}_Rotor", bm_rot, rotor_mat, collection_name)
    rotor.parent = root

    bm_cal = bmesh.new()
    bmesh.ops.create_cube(
        bm_cal,
        size=1.0,
        matrix=Matrix.Translation((side * width * 0.13, -rim_r * 0.52, rim_r * 0.18))
        @ Matrix.Diagonal((0.068, 0.11, 0.16, 1.0)),
    )
    caliper = _create_mesh_obj(f"{name}_Caliper", bm_cal, caliper_mat, collection_name)
    caliper.parent = root
    apply_pro_finish(caliper, bevel_width=0.008, bevel_segments=3)

    return root


def build_headlight_housing(
    name: str = "Headlight",
    width: float = 0.36,
    height: float = 0.13,
    depth: float = 0.16,
    drl_color=(1.0, 0.97, 0.92),
    accent_color=(0.86, 0.04, 0.04),
    collection_name: str = "HeroAsset",
):
    """Build a multi-layer automotive headlight: dark housing, projector lens, DRL strip, glass cover."""
    root = bpy.data.objects.new(name, None)
    link_to_collection(root, collection_name)

    dark_mat = _make_principled_material(f"{name}_HousingMat", base_color=(0.03, 0.032, 0.036), roughness=0.35)
    chrome_mat = build_brushed_metal_material(f"{name}_Chrome", color=(0.88, 0.90, 0.94), roughness=0.08)
    drl_mat = build_headlight_emissive_material(f"{name}_DRL", color=drl_color, strength=14.0)
    accent_mat = build_car_paint_material(f"{name}_Accent", base_color=accent_color, metallic=0.6, roughness=0.2)
    lens_mat = build_glass_material(f"{name}_LensMat", tint=(0.92, 0.96, 1.0), roughness=0.02)

    bm_h = bmesh.new()
    bmesh.ops.create_cube(bm_h, size=1.0, matrix=Matrix.Diagonal((depth, width, height, 1.0)))
    housing = _create_mesh_obj(f"{name}_Housing", bm_h, dark_mat, collection_name)
    housing.parent = root
    apply_pro_finish(housing, bevel_width=0.008, bevel_segments=2)

    bm_p = bmesh.new()
    bmesh.ops.create_uvsphere(
        bm_p,
        u_segments=20,
        v_segments=12,
        radius=height * 0.34,
        matrix=Matrix.Translation((depth * 0.22, -width * 0.15, 0.0)),
    )
    bmesh.ops.create_uvsphere(
        bm_p,
        u_segments=20,
        v_segments=12,
        radius=height * 0.28,
        matrix=Matrix.Translation((depth * 0.22, width * 0.18, 0.0)),
    )
    proj = _create_mesh_obj(f"{name}_Projectors", bm_p, chrome_mat, collection_name)
    proj.parent = root

    bm_drl = bmesh.new()
    bmesh.ops.create_cube(
        bm_drl,
        size=1.0,
        matrix=Matrix.Translation((depth * 0.42, 0.0, -height * 0.34))
        @ Matrix.Diagonal((0.016, width * 0.90, 0.014, 1.0)),
    )
    drl = _create_mesh_obj(f"{name}_DRL_Bar", bm_drl, drl_mat, collection_name)
    drl.parent = root

    bm_acc = bmesh.new()
    bmesh.ops.create_cube(
        bm_acc,
        size=1.0,
        matrix=Matrix.Translation((depth * 0.44, 0.0, -height * 0.45))
        @ Matrix.Diagonal((0.014, width * 0.94, 0.010, 1.0)),
    )
    acc = _create_mesh_obj(f"{name}_GTI_Strip", bm_acc, accent_mat, collection_name)
    acc.parent = root

    bm_g = bmesh.new()
    bmesh.ops.create_cube(
        bm_g,
        size=1.0,
        matrix=Matrix.Translation((depth * 0.48, 0.0, 0.0)) @ Matrix.Diagonal((0.012, width * 0.98, height * 0.96, 1.0)),
    )
    glass = _create_mesh_obj(f"{name}_Glass", bm_g, lens_mat, collection_name)
    glass.parent = root
    apply_pro_finish(glass, bevel_width=0.005, bevel_segments=2)
    return root


def build_honeycomb_grille(
    name: str = "HoneycombGrille",
    width: float = 1.12,
    height: float = 0.20,
    cell: float = 0.032,
    depth: float = 0.025,
    collection_name: str = "HeroAsset",
):
    """Build a true 3D recessed hexagonal honeycomb intake grille."""
    mat = _make_principled_material(f"{name}_Mat", base_color=(0.03, 0.032, 0.035), roughness=0.42)
    bm = bmesh.new()
    dx = cell * 1.5
    dz = cell * math.sqrt(3.0) * 0.5
    cols = max(2, int(width / dx))
    rows = max(2, int(height / dz))
    for r in range(rows):
        z = -height * 0.5 + (r + 0.5) * dz
        y_off = (dx * 0.5) if (r % 2 == 1) else 0.0
        for c in range(cols):
            y = -width * 0.5 + c * dx + y_off
            if abs(y) > width * 0.48:
                continue
            mat_ring = Matrix.Translation((0.0, y, z)) @ Matrix.Rotation(math.radians(90), 4, "Y")
            bmesh.ops.create_cone(
                bm, cap_ends=False, segments=6, radius1=cell * 0.48, radius2=cell * 0.48, depth=depth, matrix=mat_ring
            )
    obj = _create_mesh_obj(name, bm, mat, collection_name)
    return obj


def build_chamfered_arch(
    name: str = "StoneArch",
    span: float = 3.0,
    height: float = 4.0,
    depth: float = 0.6,
    voussoirs: int = 11,
    collection_name: str = "HeroAsset",
):
    """Build a sculpted multi-voussoir stone arch with keystone."""
    stone_mat = _make_principled_material(f"{name}_Stone", base_color=(0.68, 0.65, 0.59), roughness=0.84)
    bm = bmesh.new()
    radius = span * 0.5
    spring_z = max(0.2, height - radius)
    for i in range(voussoirs):
        ang = (i + 0.5) / voussoirs * math.pi
        is_key = i == voussoirs // 2
        w_rad = 0.36 if is_key else 0.28
        d_scale = 1.12 if is_key else 1.0
        y = math.cos(ang) * (radius + w_rad * 0.5)
        z = spring_z + math.sin(ang) * (radius + w_rad * 0.5)
        mat = (
            Matrix.Translation((0.0, y, z))
            @ Matrix.Rotation(ang - math.pi * 0.5, 4, "X")
            @ Matrix.Diagonal((depth * d_scale, w_rad, span / voussoirs * 1.35, 1.0))
        )
        bmesh.ops.create_cube(bm, size=1.0, matrix=mat)
    obj = _create_mesh_obj(name, bm, stone_mat, collection_name)
    apply_pro_finish(obj, bevel_width=0.015, bevel_segments=2)
    return obj


def build_organic_rock(
    name: str = "Boulder",
    radius: float = 1.4,
    seed: int = 1,
    detail: int = 3,
    collection_name: str = "HeroAsset",
):
    """Build a multi-frequency displaced organic boulder grounded at Z=0."""
    rng = random.Random(seed)
    rock_mat = _make_principled_material(f"{name}_Mat", base_color=(0.24, 0.25, 0.27), roughness=0.88)
    bm = bmesh.new()
    bmesh.ops.create_icosphere(bm, subdivisions=max(2, min(4, detail)), radius=radius)
    px, py, pz = rng.uniform(0, 10), rng.uniform(0, 10), rng.uniform(0, 10)
    for v in bm.verts:
        n = (
            0.28 * math.sin(v.co.x * 1.9 + px) * math.cos(v.co.y * 2.1 + py)
            + 0.14 * math.sin(v.co.z * 3.7 + pz)
        )
        v.co *= 1.0 + n
        if v.co.z < -radius * 0.45:
            v.co.z = -radius * 0.45
    min_z = min((v.co.z for v in bm.verts), default=0.0)
    for v in bm.verts:
        v.co.z -= min_z
    obj = _create_mesh_obj(name, bm, rock_mat, collection_name)
    return obj


def build_studio_cyclorama(
    name: str = "StudioBackdrop",
    width: float = 18.0,
    depth: float = 18.0,
    height: float = 7.0,
    collection_name: str = "StudioRig",
):
    """Build a seamless photography studio floor sweep + 3-point area softboxes."""
    bg_mat = _make_principled_material(f"{name}_SweepMat", base_color=(0.14, 0.15, 0.17), roughness=0.72)
    bm = bmesh.new()
    steps = 16
    r_curve = 3.2
    cols = 2
    rows = []
    for i in range(steps):
        t = i / (steps - 1)
        if t < 0.55:
            u = t / 0.55
            y = -depth * 0.45 + u * (depth * 0.55)
            z = 0.0
        else:
            u = (t - 0.55) / 0.45
            ang = u * (math.pi * 0.5)
            y = depth * 0.10 + math.sin(ang) * r_curve
            z = r_curve - math.cos(ang) * r_curve + u * (height - r_curve)
        rows.append([bm.verts.new((-width * 0.5, y, z)), bm.verts.new((width * 0.5, y, z))])
    for i in range(len(rows) - 1):
        bm.faces.new((rows[i][0], rows[i][1], rows[i + 1][1], rows[i + 1][0]))
    _ = cols
    backdrop = _create_mesh_obj(name, bm, bg_mat, collection_name)

    def _add_softbox(lname: str, loc, rot_deg, energy: float, size: float, color=(1.0, 0.98, 0.95)):
        ld = bpy.data.lights.new(lname, type="AREA")
        ld.energy = energy
        ld.size = size
        ld.color = color
        lo = bpy.data.objects.new(lname, ld)
        lo.location = loc
        lo.rotation_euler = Euler([math.radians(a) for a in rot_deg], "XYZ")
        link_to_collection(lo, collection_name)
        return lo

    _add_softbox("KeySoftbox", (-4.5, -4.0, 4.2), (55, 0, -45), 650.0, 4.0, (1.0, 0.96, 0.91))
    _add_softbox("FillSoftbox", (5.2, -3.0, 3.0), (62, 0, 52), 260.0, 5.5, (0.86, 0.92, 1.0))
    _add_softbox("RimStripLight", (0.0, 4.8, 3.4), (-58, 0, 0), 420.0, 6.0, (0.95, 0.97, 1.0))
    return backdrop


def auto_uv_and_export_glb(filepath: str, selected_only: bool = False, draco: bool = True):
    """Smart-UV unwrap meshes lacking UVs and export a clean Three.js-ready .glb."""
    os.makedirs(os.path.dirname(os.path.abspath(filepath)), exist_ok=True)
    for obj in bpy.context.scene.objects:
        if obj.type != "MESH":
            continue
        if selected_only and not obj.select_get():
            continue
        if len(obj.data.uv_layers) == 0:
            obj.data.uv_layers.new(name="UVMap")
            bpy.context.view_layer.objects.active = obj
            bpy.ops.object.mode_set(mode="EDIT")
            bpy.ops.mesh.select_all(action="SELECT")
            bpy.ops.uv.smart_project(angle_limit=math.radians(66.0), island_margin=0.02)
            bpy.ops.object.mode_set(mode="OBJECT")

    kwargs = {
        "filepath": filepath,
        "export_format": "GLB",
        "use_selection": selected_only,
        "export_apply": True,
        "export_yup": True,
        "export_normals": True,
        "export_materials": "EXPORT",
    }
    if draco:
        kwargs["export_draco_mesh_compression_enable"] = True
        kwargs["export_draco_mesh_compression_level"] = 6
    properties = set(bpy.ops.export_scene.gltf.get_rna_type().properties.keys())
    bpy.ops.export_scene.gltf(**{key: value for key, value in kwargs.items() if key in properties})
    return filepath


# ---------------------------------------------------------------------------
# Module 1: Surface Lofting, Shrinkwrap Projection & Symmetry Welding
# ---------------------------------------------------------------------------


def loft_profiles(
    name: str,
    profiles,
    closed_loops: bool = True,
    cap_ends: bool = False,
    material=None,
    collection_name: str = "HeroAsset",
):
    """Loft a smooth multi-section mesh skin across ordered 3D vertex rings."""
    if not profiles or len(profiles) < 2:
        raise ValueError("loft_profiles requires at least 2 profile rings")
    ring_len = len(profiles[0])
    if any(len(p) != ring_len for p in profiles):
        raise ValueError("All profile rings in loft_profiles must have identical vertex counts")

    bm = bmesh.new()
    bm_rings = [[bm.verts.new(Vector(pt)) for pt in ring] for ring in profiles]
    for r_idx in range(len(bm_rings) - 1):
        r0 = bm_rings[r_idx]
        r1 = bm_rings[r_idx + 1]
        limit = ring_len if closed_loops else ring_len - 1
        for i in range(limit):
            inext = (i + 1) % ring_len
            bm.faces.new((r0[i], r0[inext], r1[inext], r1[i]))
    if cap_ends and closed_loops and ring_len >= 3:
        bm.faces.new(list(reversed(bm_rings[0])))
        bm.faces.new(bm_rings[-1])

    obj = _create_mesh_obj(name, bm, material, collection_name)
    apply_pro_finish(obj, bevel_width=0.0, bevel_segments=1, weighted_normals=True)
    return obj


def project_part_to_surface(part_obj, target_obj, offset: float = 0.002, method: str = "PROJECT"):
    """Conform a badge, vent, or trim object flush onto a curved target surface."""
    if part_obj is None or target_obj is None:
        return part_obj
    mod = part_obj.modifiers.new(name="ProShrinkwrap", type="SHRINKWRAP")
    mod.target = target_obj
    mod.wrap_method = method
    mod.offset = offset
    mod.use_negative_direction = True
    mod.use_positive_direction = True
    return part_obj


def mirror_and_weld(obj, axis: str = "X", merge_threshold: float = 0.001, bisect: bool = True):
    """Add a centered Mirror modifier with seam welding and clipping enabled."""
    if obj is None:
        return obj
    mod = obj.modifiers.new(name="ProMirror", type="MIRROR")
    axis_up = axis.upper()
    mod.use_axis = (axis_up == "X", axis_up == "Y", axis_up == "Z")
    mod.use_bisect_axis = (bisect and axis_up == "X", bisect and axis_up == "Y", bisect and axis_up == "Z")
    mod.use_clip = True
    mod.merge_threshold = merge_threshold
    return obj


# ---------------------------------------------------------------------------
# Module 7: Auto-Heal, Assembly Verification & Bake-Ready GLB Export
# ---------------------------------------------------------------------------


def heal_mesh(obj, merge_distance: float = 0.0005, fix_normals: bool = True):
    """Merge duplicate vertices, remove degenerate faces, and unify outward normals."""
    if obj is None or obj.type != "MESH":
        return {"healed": False, "reason": "not_a_mesh"}
    bm = bmesh.new()
    bm.from_mesh(obj.data)
    before_verts = len(bm.verts)
    before_faces = len(bm.faces)
    bmesh.ops.remove_doubles(bm, verts=bm.verts[:], dist=merge_distance)
    bmesh.ops.dissolve_degenerate(bm, edges=bm.edges[:], dist=1e-6)
    if fix_normals and len(bm.faces) > 0:
        bmesh.ops.recalc_face_normals(bm, faces=bm.faces[:])
    bm.to_mesh(obj.data)
    after_verts = len(bm.verts)
    after_faces = len(bm.faces)
    bm.free()
    obj.data.update()
    return {
        "healed": True,
        "removed_verts": max(0, before_verts - after_verts),
        "removed_faces": max(0, before_faces - after_faces),
    }


def verify_assembly(collection_name: str = "HeroAsset"):
    """Audit all meshes in a collection for non-manifold edges, zero-area faces, and missing UVs."""
    col = bpy.data.collections.get(collection_name)
    objs = list(col.all_objects) if col else list(bpy.context.scene.objects)
    report = {
        "collection": collection_name,
        "mesh_count": 0,
        "total_verts": 0,
        "total_faces": 0,
        "missing_uvs": [],
        "non_manifold_objects": [],
        "degenerate_objects": [],
        "passed": True,
    }
    for obj in objs:
        if obj.type != "MESH":
            continue
        report["mesh_count"] += 1
        mesh = obj.data
        report["total_verts"] += len(mesh.vertices)
        report["total_faces"] += len(mesh.polygons)
        if len(mesh.uv_layers) == 0:
            report["missing_uvs"].append(obj.name)
        bm = bmesh.new()
        bm.from_mesh(mesh)
        non_manifold = sum(1 for e in bm.edges if not e.is_manifold)
        degenerate = sum(1 for f in bm.faces if f.calc_area() < 1e-8)
        bm.free()
        if non_manifold > 0:
            report["non_manifold_objects"].append({"name": obj.name, "edges": non_manifold})
        if degenerate > 0:
            report["degenerate_objects"].append({"name": obj.name, "faces": degenerate})

    if report["non_manifold_objects"] or report["degenerate_objects"]:
        report["passed"] = False
    return report


def bake_and_export_glb(filepath: str, heal_all: bool = True, selected_only: bool = False, draco: bool = True):
    """Optionally heal every mesh, auto-generate missing UVs, verify, and export .glb."""
    healed = []
    for obj in bpy.context.scene.objects:
        if obj.type != "MESH":
            continue
        if selected_only and not obj.select_get():
            continue
        if heal_all:
            res = heal_mesh(obj)
            if res.get("removed_verts", 0) > 0 or res.get("removed_faces", 0) > 0:
                healed.append({"name": obj.name, **res})
    out_path = auto_uv_and_export_glb(filepath, selected_only=selected_only, draco=draco)
    return {"filepath": out_path, "healed": healed}


# ---------------------------------------------------------------------------
# Re-export Material Library & Domain Builders so `prokit.<fn>` works directly
# ---------------------------------------------------------------------------

import sys as _sys  # noqa: E402

_THIS_DIR = os.path.dirname(os.path.abspath(__file__))
if _THIS_DIR not in _sys.path:
    _sys.path.insert(0, _THIS_DIR)

from atlas_pro_materials import *  # noqa: E402, F401, F403
from atlas_pro_builders import *  # noqa: E402, F401, F403
from atlas_pro_surface import *  # noqa: E402, F401, F403
from atlas_pro_pipeline import *  # noqa: E402, F401, F403
from atlas_pro_cameras import *  # noqa: E402, F401, F403
from atlas_pro_character import *  # noqa: E402, F401, F403
from atlas_pro_environment import *  # noqa: E402, F401, F403
from atlas_pro_vehicles import build_luxury_suv, audit_vehicle_assembly, export_vehicle_glb  # noqa: E402, F401
