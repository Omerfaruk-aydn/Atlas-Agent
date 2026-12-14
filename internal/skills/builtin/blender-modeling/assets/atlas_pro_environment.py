"""ATLAS-AGENT Pro Blender Environment, Street & Building Facade Kit.

Provides:
- `build_street_segment`: wet/dry asphalt road, raised sidewalks/curbs, lane
  stripes, and streetlamps with emissive globes + point lights
- `build_building_facade`: multi-story architectural facade with recessed
  windows and seeded lit/unlit interior glass
"""

import random

import bpy
import bmesh
from mathutils import Matrix, Vector

from atlas_pro_materials import (
    mat_aged_limestone,
    mat_brushed_anodized,
    mat_concrete_weathered,
    mat_emissive_glass,
    mat_wet_asphalt,
)


def _ensure_collection(collection_name):
    if not collection_name:
        return bpy.context.scene.collection
    col = bpy.data.collections.get(collection_name)
    if col is None:
        col = bpy.data.collections.new(collection_name)
        bpy.context.scene.collection.children.link(col)
    return col


def _link_obj(obj, collection_name="Environment"):
    col = _ensure_collection(collection_name)
    for existing in list(obj.users_collection):
        existing.objects.unlink(obj)
    col.objects.link(obj)
    return obj


def _create_mesh(name, bm, material=None, collection_name="Environment"):
    mesh = bpy.data.meshes.new(f"{name}_Mesh")
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    bm.to_mesh(mesh)
    bm.free()
    obj = bpy.data.objects.new(name, mesh)
    _link_obj(obj, collection_name)
    if material is not None:
        obj.data.materials.append(material)
    return obj


def _add_box(bm, center, size):
    mat = Matrix.Translation(Vector(center)) @ Matrix.Diagonal((size[0], size[1], size[2], 1.0))
    bmesh.ops.create_cube(bm, size=1.0, matrix=mat)


def build_street_segment(
    name="StreetSegment",
    length=24.0,
    road_width=7.5,
    sidewalk_width=2.4,
    wet=True,
    lamp_count=4,
    location=(0, 0, 0),
    collection_name="Environment",
):
    """Build a complete urban street segment with road, curbs, markings, and lamps."""
    road_mat = (
        mat_wet_asphalt(f"{name}_WetRoad")
        if wet
        else mat_concrete_weathered(f"{name}_DryAsphalt", base_color=(0.07, 0.072, 0.078, 1.0), roughness=0.78)
    )
    walk_mat = mat_concrete_weathered(f"{name}_Sidewalk", base_color=(0.48, 0.47, 0.45, 1.0), roughness=0.80)
    paint_mat = mat_concrete_weathered(f"{name}_LanePaint", base_color=(0.86, 0.84, 0.78, 1.0), roughness=0.55)
    pole_mat = mat_brushed_anodized(f"{name}_LampPole", base_color=(0.10, 0.11, 0.13, 1.0))
    bulb_mat = mat_emissive_glass(f"{name}_LampBulb", emission_color=(1.0, 0.84, 0.58, 1.0), emission_strength=16.0)

    root = bpy.data.objects.new(name, None)
    root.location = Vector(location)
    _link_obj(root, collection_name)

    bm_road = bmesh.new()
    _add_box(bm_road, (0, 0, -0.05), (length, road_width, 0.10))
    road_obj = _create_mesh(f"{name}_Road", bm_road, road_mat, collection_name)
    road_obj.parent = root

    bm_walk = bmesh.new()
    for side in (-1.0, 1.0):
        wy = side * (road_width * 0.5 + sidewalk_width * 0.5)
        _add_box(bm_walk, (0, wy, 0.06), (length, sidewalk_width, 0.14))
    walk_obj = _create_mesh(f"{name}_Sidewalks", bm_walk, walk_mat, collection_name)
    walk_obj.parent = root

    bm_stripes = bmesh.new()
    dash_count = max(2, int(length / 3.0))
    for i in range(dash_count):
        dx = -length * 0.5 + 1.5 + i * 3.0
        _add_box(bm_stripes, (dx, 0, 0.003), (1.3, 0.12, 0.005))
    stripes_obj = _create_mesh(f"{name}_LaneMarkings", bm_stripes, paint_mat, collection_name)
    stripes_obj.parent = root

    if lamp_count > 0:
        bm_poles = bmesh.new()
        bm_bulbs = bmesh.new()
        for i in range(lamp_count):
            t = (i + 0.5) / lamp_count
            lx = -length * 0.5 + t * length
            side = -1.0 if i % 2 == 0 else 1.0
            ly = side * (road_width * 0.5 + 0.45)
            _add_box(bm_poles, (lx, ly, 2.3), (0.11, 0.11, 4.6))
            _add_box(bm_poles, (lx, ly - side * 0.55, 4.55), (0.10, 1.15, 0.09))
            bulb_pos = (lx, ly - side * 1.05, 4.46)
            _add_box(bm_bulbs, bulb_pos, (0.28, 0.18, 0.08))

            ld = bpy.data.lights.new(f"{name}_LampLight_{i:02d}", type="POINT")
            ld.energy = 240.0
            ld.color = (1.0, 0.84, 0.62)
            ld.shadow_soft_size = 0.35
            lo = bpy.data.objects.new(f"{name}_LampLight_{i:02d}", ld)
            lo.location = (bulb_pos[0], bulb_pos[1], bulb_pos[2] - 0.15)
            lo.parent = root
            _link_obj(lo, collection_name)

        poles_obj = _create_mesh(f"{name}_LampPoles", bm_poles, pole_mat, collection_name)
        poles_obj.parent = root
        bulbs_obj = _create_mesh(f"{name}_LampBulbs", bm_bulbs, bulb_mat, collection_name)
        bulbs_obj.parent = root

    return root


def build_building_facade(
    name="BuildingFacade",
    width=12.0,
    height=16.0,
    floors=4,
    bays=4,
    lit_ratio=0.45,
    seed=7,
    location=(0, 0, 0),
    collection_name="Environment",
):
    """Build a multi-story architectural facade with cornice and seeded lit windows."""
    rng = random.Random(seed)
    wall_mat = mat_aged_limestone(f"{name}_FacadeStone")
    trim_mat = mat_brushed_anodized(f"{name}_WindowMullion", base_color=(0.12, 0.13, 0.15, 1.0))
    lit_mat = mat_emissive_glass(f"{name}_LitGlass", emission_color=(1.0, 0.85, 0.56, 1.0), emission_strength=6.5)
    dark_mat = mat_brushed_anodized(f"{name}_DarkGlass", base_color=(0.04, 0.06, 0.09, 1.0), metallic=0.25, roughness=0.06)

    root = bpy.data.objects.new(name, None)
    root.location = Vector(location)
    _link_obj(root, collection_name)

    bm_wall = bmesh.new()
    _add_box(bm_wall, (0, 0, height * 0.5), (width, 1.2, height))
    _add_box(bm_wall, (0, -0.68, height + 0.18), (width + 0.35, 1.5, 0.36))  # Cornice.
    wall_obj = _create_mesh(f"{name}_Wall", bm_wall, wall_mat, collection_name)
    wall_obj.parent = root

    bm_trim = bmesh.new()
    bm_lit = bmesh.new()
    bm_dark = bmesh.new()

    floor_h = height / max(1, floors)
    bay_w = width / max(1, bays)
    for f in range(floors):
        cz = (f + 0.52) * floor_h
        for b in range(bays):
            cx = -width * 0.5 + (b + 0.5) * bay_w
            win_w = bay_w * 0.56
            win_h = floor_h * 0.54
            _add_box(bm_trim, (cx, -0.62, cz), (win_w + 0.12, 0.08, win_h + 0.12))
            target_bm = bm_lit if rng.random() < lit_ratio else bm_dark
            _add_box(target_bm, (cx, -0.65, cz), (win_w, 0.02, win_h))

    for part_name, bm, mat in (
        (f"{name}_WindowFrames", bm_trim, trim_mat),
        (f"{name}_WindowsLit", bm_lit, lit_mat),
        (f"{name}_WindowsDark", bm_dark, dark_mat),
    ):
        obj = _create_mesh(part_name, bm, mat, collection_name)
        obj.parent = root

    return root
