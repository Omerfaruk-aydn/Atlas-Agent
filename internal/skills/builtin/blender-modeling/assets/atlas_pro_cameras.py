"""ATLAS-AGENT Pro Blender Cinematic Camera, AgX Lookdev & Multi-Angle QA Kit.

Provides:
- `configure_agx_lookdev`: AgX color management (with Filmic fallback)
- `setup_hero_cameras`: 6 auto-framed cameras (3Q Hero, Front Low, Side Profile,
  Rear 3Q, Macro Detail, Top Overview) with DoF and Track-To constraints
- `render_contact_sheet`: batch multi-angle PNG rendering for visual inspection
- `setup_turntable_camera`: 360-degree animated turntable camera
"""

import math
import os

import bpy
from mathutils import Vector


def _ensure_collection(collection_name):
    if not collection_name:
        return bpy.context.scene.collection
    col = bpy.data.collections.get(collection_name)
    if col is None:
        col = bpy.data.collections.new(collection_name)
        bpy.context.scene.collection.children.link(col)
    return col


def _link_obj(obj, collection_name):
    col = _ensure_collection(collection_name)
    for existing in list(obj.users_collection):
        existing.objects.unlink(obj)
    col.objects.link(obj)
    return obj


def _target_bounds(target_obj=None, collection_name="HeroAsset"):
    if target_obj is not None and target_obj.type == "MESH":
        objs = [target_obj]
    else:
        col = bpy.data.collections.get(collection_name)
        pool = list(col.all_objects) if col else list(bpy.context.scene.objects)
        objs = [o for o in pool if o.type == "MESH" and len(o.data.vertices) > 0]

    if not objs:
        return Vector((0, 0, 0.75)), 2.5

    min_co = Vector((float("inf"), float("inf"), float("inf")))
    max_co = Vector((float("-inf"), float("-inf"), float("-inf")))
    for obj in objs:
        for corner in obj.bound_box:
            wc = obj.matrix_world @ Vector(corner)
            min_co.x = min(min_co.x, wc.x)
            min_co.y = min(min_co.y, wc.y)
            min_co.z = min(min_co.z, wc.z)
            max_co.x = max(max_co.x, wc.x)
            max_co.y = max(max_co.y, wc.y)
            max_co.z = max(max_co.z, wc.z)

    center = (min_co + max_co) * 0.5
    radius = max(0.5, (max_co - min_co).length * 0.5)
    return center, radius


def configure_agx_lookdev(exposure=0.0, contrast="AgX - Medium High Contrast"):
    """Configure Blender AgX color management with Filmic fallback."""
    vs = bpy.context.scene.view_settings
    for tf in ("AgX", "Filmic"):
        try:
            vs.view_transform = tf
            break
        except Exception:
            continue
    try:
        vs.look = contrast
    except Exception:
        try:
            vs.look = "Medium High Contrast"
        except Exception:
            pass
    vs.exposure = exposure
    return vs.view_transform


def _create_tracked_cam(name, location, target_empty, focal_length, fstop, cam_collection):
    cam_data = bpy.data.cameras.new(f"{name}_Data")
    cam_data.lens = focal_length
    cam_data.clip_start = 0.05
    cam_data.clip_end = 500.0
    cam_data.dof.use_dof = True
    cam_data.dof.focus_object = target_empty
    cam_data.dof.aperture_fstop = fstop

    cam_obj = bpy.data.objects.new(name, cam_data)
    cam_obj.location = Vector(location)
    _link_obj(cam_obj, cam_collection)

    track = cam_obj.constraints.new("TRACK_TO")
    track.target = target_empty
    track.track_axis = "TRACK_NEGATIVE_Z"
    track.up_axis = "UP_Y"
    return cam_obj


def setup_hero_cameras(
    target_obj=None,
    collection_name="HeroAsset",
    focal_length=55.0,
    fstop=2.8,
    cam_collection="Cameras",
):
    """Build 6 auto-framed studio/QA cameras around the hero subject."""
    configure_agx_lookdev()
    center, radius = _target_bounds(target_obj, collection_name)
    dist = max(2.2, radius * 2.45)

    focus = bpy.data.objects.new("HeroCamFocus", None)
    focus.empty_display_type = "PLAIN_AXES"
    focus.empty_display_size = 0.15
    focus.location = center
    _link_obj(focus, cam_collection)

    specs = [
        ("Cam_Hero_3Q", center + Vector((dist * 0.78, -dist * 0.85, dist * 0.34)), focal_length),
        ("Cam_Front_Low", center + Vector((dist * 0.98, -dist * 0.16, -radius * 0.08)), focal_length * 0.9),
        ("Cam_Side_Profile", center + Vector((0.0, -dist * 1.15, radius * 0.06)), 85.0),
        ("Cam_Rear_3Q", center + Vector((-dist * 0.82, dist * 0.82, dist * 0.36)), focal_length),
        ("Cam_Detail_Macro", center + Vector((radius * 0.85, -radius * 0.75, radius * 0.22)), 85.0),
        ("Cam_Top_Overview", center + Vector((0.0, -0.05, dist * 1.35)), 40.0),
    ]

    cams = []
    for cname, loc, lens in specs:
        cams.append(_create_tracked_cam(cname, loc, focus, lens, fstop, cam_collection))
    bpy.context.scene.camera = cams[0]
    return cams


def setup_turntable_camera(
    target_obj=None,
    collection_name="HeroAsset",
    frames=120,
    focal_length=55.0,
    cam_collection="Cameras",
):
    """Create a 360-degree orbiting turntable camera keyframed from frame 1 to `frames`."""
    center, radius = _target_bounds(target_obj, collection_name)
    dist = max(2.5, radius * 2.55)

    focus = bpy.data.objects.new("TurntableFocus", None)
    focus.empty_display_type = "PLAIN_AXES"
    focus.empty_display_size = 0.15
    focus.location = center
    _link_obj(focus, cam_collection)

    pivot = bpy.data.objects.new("TurntablePivot", None)
    pivot.location = center
    _link_obj(pivot, cam_collection)

    cam = _create_tracked_cam("Cam_Turntable", center + Vector((0, -dist, radius * 0.35)), focus, focal_length, 4.0, cam_collection)
    cam.parent = pivot

    scene = bpy.context.scene
    scene.frame_start = 1
    scene.frame_end = frames
    pivot.rotation_euler = (0.0, 0.0, 0.0)
    pivot.keyframe_insert("rotation_euler", frame=1)
    pivot.rotation_euler = (0.0, 0.0, math.tau)
    pivot.keyframe_insert("rotation_euler", frame=frames)
    return cam


def render_contact_sheet(
    output_dir,
    cameras=None,
    res_x=960,
    res_y=540,
    samples=32,
):
    """Render all provided cameras (or `Cameras` collection) to PNG files for inspection."""
    os.makedirs(output_dir, exist_ok=True)
    scene = bpy.context.scene
    if cameras is None:
        col = bpy.data.collections.get("Cameras")
        pool = list(col.all_objects) if col else list(scene.objects)
        cameras = [o for o in pool if o.type == "CAMERA"]

    if not cameras:
        return []

    prev_cam = scene.camera
    prev_x = scene.render.resolution_x
    prev_y = scene.render.resolution_y
    prev_path = scene.render.filepath
    prev_samples = getattr(scene.cycles, "samples", 32) if hasattr(scene, "cycles") else 32

    rendered = []
    try:
        scene.render.resolution_x = res_x
        scene.render.resolution_y = res_y
        scene.render.image_settings.file_format = "PNG"
        if hasattr(scene, "cycles"):
            scene.cycles.samples = samples

        for cam in cameras:
            scene.camera = cam
            out_file = os.path.abspath(os.path.join(output_dir, f"{cam.name}.png"))
            scene.render.filepath = out_file
            bpy.ops.render.render(write_still=True)
            rendered.append(out_file)
    finally:
        scene.camera = prev_cam
        scene.render.resolution_x = prev_x
        scene.render.resolution_y = prev_y
        scene.render.filepath = prev_path
        if hasattr(scene, "cycles"):
            scene.cycles.samples = prev_samples
    return rendered
