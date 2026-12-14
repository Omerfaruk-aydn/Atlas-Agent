"""ATLAS-AGENT Pro Blender Character, Driver & Humanoid Rig Kit.

Provides:
- `build_human_base_mesh`: anatomically proportioned articulated figure
  (`standing` or `seated_driver` pose)
- `build_garment_shell`: solidified fabric garment shell
- `rig_humanoid_simple`: clean Humanoid Armature rig
"""

import math

import bpy
import bmesh
from mathutils import Euler, Matrix, Vector

from atlas_pro_materials import mat_fabric_weave, mat_stitched_leather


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


def _create_limb(bm, p0, p1, r0, r1, segments=14):
    v0 = Vector(p0)
    v1 = Vector(p1)
    delta = v1 - v0
    length = max(0.01, delta.length)
    mid = (v0 + v1) * 0.5
    rot = Vector((0, 0, 1)).rotation_difference(delta.normalized()).to_matrix().to_4x4()
    mat = Matrix.Translation(mid) @ rot
    bmesh.ops.create_cone(
        bm,
        cap_ends=True,
        cap_tris=False,
        segments=segments,
        radius1=r0,
        radius2=r1,
        depth=length,
        matrix=mat,
    )


def build_human_base_mesh(
    name="HumanBase",
    height=1.75,
    pose="standing",
    location=(0, 0, 0),
    collection_name="HeroAsset",
):
    """Build an anatomically proportioned multi-part human figure (`standing` or `seated_driver`)."""
    s = height / 1.75
    skin_mat = mat_stitched_leather(
        f"{name}_SkinMat",
        base_color=(0.68, 0.51, 0.41, 1.0),
        roughness=0.58,
        grain_scale=180.0,
        bump_strength=0.02,
    )
    suit_mat = mat_fabric_weave(f"{name}_SuitMat", base_color=(0.11, 0.13, 0.17, 1.0), weave_scale=160.0)

    bm_body = bmesh.new()
    bm_head = bmesh.new()

    if pose == "seated_driver":
        # Seated automotive driver pose (hips near Z=0.22*s, legs forward, arms reaching wheel).
        _create_limb(bm_body, (0, 0, 0.20 * s), (0, 0.08 * s, 0.68 * s), 0.14 * s, 0.16 * s, 16)
        for side in (-1.0, 1.0):
            hip = (side * 0.10 * s, 0.0, 0.22 * s)
            knee = (side * 0.11 * s, -0.40 * s, 0.28 * s)
            ankle = (side * 0.11 * s, -0.62 * s, 0.05 * s)
            _create_limb(bm_body, hip, knee, 0.085 * s, 0.062 * s)
            _create_limb(bm_body, knee, ankle, 0.060 * s, 0.042 * s)

            sh = (side * 0.20 * s, 0.07 * s, 0.63 * s)
            elb = (side * 0.23 * s, -0.18 * s, 0.52 * s)
            hand = (side * 0.14 * s, -0.40 * s, 0.58 * s)
            _create_limb(bm_body, sh, elb, 0.052 * s, 0.042 * s)
            _create_limb(bm_body, elb, hand, 0.040 * s, 0.032 * s)
        head_center = Vector((0.0, 0.09 * s, 0.85 * s))
    else:
        # Standing neutral anatomical pose.
        _create_limb(bm_body, (0, 0, 0.88 * s), (0, 0, 1.42 * s), 0.14 * s, 0.165 * s, 16)
        for side in (-1.0, 1.0):
            hip = (side * 0.10 * s, 0.0, 0.88 * s)
            knee = (side * 0.10 * s, 0.0, 0.48 * s)
            ankle = (side * 0.10 * s, 0.0, 0.06 * s)
            _create_limb(bm_body, hip, knee, 0.085 * s, 0.060 * s)
            _create_limb(bm_body, knee, ankle, 0.058 * s, 0.040 * s)

            sh = (side * 0.21 * s, 0.0, 1.38 * s)
            elb = (side * 0.25 * s, 0.02 * s, 1.10 * s)
            hand = (side * 0.26 * s, -0.02 * s, 0.82 * s)
            _create_limb(bm_body, sh, elb, 0.052 * s, 0.042 * s)
            _create_limb(bm_body, elb, hand, 0.040 * s, 0.030 * s)
        head_center = Vector((0.0, 0.0, 1.60 * s))

    bmesh.ops.create_uvsphere(bm_head, u_segments=20, v_segments=14, radius=0.105 * s, matrix=Matrix.Translation(head_center))

    root = bpy.data.objects.new(name, None)
    root.empty_display_type = "PLAIN_AXES"
    root.empty_display_size = 0.12
    root.location = Vector(location)
    _link_obj(root, collection_name)

    for sub_name, bm, mat in ((f"{name}_TorsoLimbs", bm_body, suit_mat), (f"{name}_Head", bm_head, skin_mat)):
        mesh = bpy.data.meshes.new(f"{sub_name}_Mesh")
        bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
        bm.to_mesh(mesh)
        bm.free()
        for poly in mesh.polygons:
            poly.use_smooth = True
        obj = bpy.data.objects.new(sub_name, mesh)
        obj.data.materials.append(mat)
        obj.parent = root
        _link_obj(obj, collection_name)

    return root


def build_garment_shell(
    base_obj,
    name="GarmentShell",
    thickness=0.008,
    color=(0.12, 0.14, 0.18, 1.0),
    collection_name="HeroAsset",
):
    """Create a solidified fabric clothing shell over a human mesh."""
    if base_obj is None or base_obj.type != "MESH":
        return None
    dup = base_obj.copy()
    dup.data = base_obj.data.copy()
    dup.name = name
    _link_obj(dup, collection_name)
    sol = dup.modifiers.new("GarmentThickness", "SOLIDIFY")
    sol.thickness = thickness
    sol.offset = 1.0
    mat = mat_fabric_weave(f"{name}_Fabric", base_color=color)
    dup.data.materials.clear()
    dup.data.materials.append(mat)
    return dup


def rig_humanoid_simple(
    name="HumanoidRig",
    height=1.75,
    pose="standing",
    location=(0, 0, 0),
    collection_name="HeroAsset",
):
    """Create a clean Humanoid Armature skeleton scaled to `height`."""
    s = height / 1.75
    arm_data = bpy.data.armatures.new(f"{name}_Armature")
    arm_obj = bpy.data.objects.new(name, arm_data)
    arm_obj.location = Vector(location)
    _link_obj(arm_obj, collection_name)

    prev_active = bpy.context.view_layer.objects.active
    bpy.context.view_layer.objects.active = arm_obj
    bpy.ops.object.mode_set(mode="EDIT")
    eb = arm_data.edit_bones

    pelvis = eb.new("Pelvis")
    pelvis.head = (0, 0, 0.88 * s)
    pelvis.tail = (0, 0, 1.02 * s)

    spine = eb.new("Spine")
    spine.head = pelvis.tail
    spine.tail = (0, 0, 1.24 * s)
    spine.parent = pelvis

    chest = eb.new("Chest")
    chest.head = spine.tail
    chest.tail = (0, 0, 1.44 * s)
    chest.parent = spine

    head = eb.new("Head")
    head.head = (0, 0, 1.48 * s)
    head.tail = (0, 0, 1.72 * s)
    head.parent = chest

    for label, sign in (("L", -1.0), ("R", 1.0)):
        arm = eb.new(f"UpperArm.{label}")
        arm.head = (sign * 0.21 * s, 0, 1.38 * s)
        arm.tail = (sign * 0.25 * s, 0, 1.10 * s)
        arm.parent = chest

        fore = eb.new(f"Forearm.{label}")
        fore.head = arm.tail
        fore.tail = (sign * 0.26 * s, 0, 0.84 * s)
        fore.parent = arm

        thigh = eb.new(f"Thigh.{label}")
        thigh.head = (sign * 0.10 * s, 0, 0.88 * s)
        thigh.tail = (sign * 0.10 * s, 0, 0.48 * s)
        thigh.parent = pelvis

        shin = eb.new(f"Shin.{label}")
        shin.head = thigh.tail
        shin.tail = (sign * 0.10 * s, 0, 0.06 * s)
        shin.parent = thigh

    bpy.ops.object.mode_set(mode="OBJECT")

    if pose == "seated_driver":
        for label in ("L", "R"):
            arm_obj.pose.bones[f"Thigh.{label}"].rotation_mode = "XYZ"
            arm_obj.pose.bones[f"Thigh.{label}"].rotation_euler = (math.radians(-85.0), 0, 0)
            arm_obj.pose.bones[f"Shin.{label}"].rotation_mode = "XYZ"
            arm_obj.pose.bones[f"Shin.{label}"].rotation_euler = (math.radians(78.0), 0, 0)
            arm_obj.pose.bones[f"UpperArm.{label}"].rotation_mode = "XYZ"
            arm_obj.pose.bones[f"UpperArm.{label}"].rotation_euler = (math.radians(-48.0), 0, 0)
            arm_obj.pose.bones[f"Forearm.{label}"].rotation_mode = "XYZ"
            arm_obj.pose.bones[f"Forearm.{label}"].rotation_euler = (math.radians(-35.0), 0, 0)

    if prev_active and prev_active.name in bpy.data.objects:
        bpy.context.view_layer.objects.active = prev_active
    return arm_obj
