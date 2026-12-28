"""ATLAS-AGENT Pro Blender PBR Baking, Rigging, HDRI & WebGL Pipeline.

Implements:
- System 1: PBR Texture Baking Pipeline (`bake_pbr_maps`,
  `bake_collection_and_export_glb`)
- System 4: Automated Vehicle & Mechanical Rigging (`rig_vehicle`,
  `rig_mechanical_piston`)
- System 6: Procedural Studio HDRI & WebGL LOD/Budget Optimizer
  (`build_studio_hdri`, `generate_lods`, `audit_webgl_budget`)
"""

import math
import os

import bpy
import bmesh
from mathutils import Matrix, Vector

from atlas_pro_materials import mat_brushed_anodized, mat_weathered_metal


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


# ---------------------------------------------------------------------------
# System 1: PBR Texture Baking Pipeline for Three.js / WebGL
# ---------------------------------------------------------------------------


def _ensure_uv_map(obj):
    """Create a Smart UV Project map if the mesh has no UV layers."""
    if obj.type != "MESH" or len(obj.data.uv_layers) > 0:
        return
    obj.data.uv_layers.new(name="UVMap")
    prev_active = bpy.context.view_layer.objects.active
    prev_mode = prev_active.mode if prev_active else "OBJECT"
    try:
        bpy.context.view_layer.objects.active = obj
        if obj.mode != "EDIT":
            bpy.ops.object.mode_set(mode="EDIT")
        bpy.ops.mesh.select_all(action="SELECT")
        bpy.ops.uv.smart_project(angle_limit=math.radians(66.0), island_margin=0.02)
        bpy.ops.object.mode_set(mode="OBJECT")
    finally:
        if prev_active and prev_active.name in bpy.data.objects:
            bpy.context.view_layer.objects.active = prev_active
            if prev_mode != "OBJECT" and prev_active.mode != prev_mode:
                try:
                    bpy.ops.object.mode_set(mode=prev_mode)
                except Exception:
                    pass


def _rewire_baked_material(obj, baked_paths):
    """Build a clean glTF-2.0 Principled BSDF material wired to baked image textures."""
    mat = bpy.data.materials.new(name=f"{obj.name}_BakedPBR")
    mat.use_nodes = True
    nt = mat.node_tree
    nodes = nt.nodes
    links = nt.links
    nodes.clear()

    out = nodes.new("ShaderNodeOutputMaterial")
    out.location = (520, 0)
    bsdf = nodes.new("ShaderNodeBsdfPrincipled")
    bsdf.location = (200, 0)
    links.new(bsdf.outputs["BSDF"], out.inputs["Surface"])

    def _load_tex(path, colorspace="Non-Color", loc=(-260, 0)):
        img = bpy.data.images.load(os.path.abspath(path), check_existing=True)
        try:
            img.colorspace_settings.name = colorspace
        except Exception:
            pass
        tex = nodes.new("ShaderNodeTexImage")
        tex.image = img
        tex.location = loc
        return tex

    if "DIFFUSE" in baked_paths:
        tex_col = _load_tex(baked_paths["DIFFUSE"], colorspace="sRGB", loc=(-260, 260))
        if "AO" in baked_paths:
            tex_ao = _load_tex(baked_paths["AO"], colorspace="Non-Color", loc=(-260, 480))
            try:
                mix = nodes.new("ShaderNodeMix")
                mix.data_type = "RGBA"
                mix.blend_type = "MULTIPLY"
                mix.location = (-20, 320)
                mix.inputs[0].default_value = 0.65
                links.new(tex_col.outputs["Color"], mix.inputs[6])
                links.new(tex_ao.outputs["Color"], mix.inputs[7])
                links.new(mix.outputs[2], bsdf.inputs["Base Color"])
            except Exception:
                links.new(tex_col.outputs["Color"], bsdf.inputs["Base Color"])
        else:
            links.new(tex_col.outputs["Color"], bsdf.inputs["Base Color"])

    if "ROUGHNESS" in baked_paths:
        tex_r = _load_tex(baked_paths["ROUGHNESS"], colorspace="Non-Color", loc=(-260, 20))
        links.new(tex_r.outputs["Color"], bsdf.inputs["Roughness"])

    if "NORMAL" in baked_paths:
        tex_n = _load_tex(baked_paths["NORMAL"], colorspace="Non-Color", loc=(-360, -240))
        nmap = nodes.new("ShaderNodeNormalMap")
        nmap.location = (-80, -240)
        links.new(tex_n.outputs["Color"], nmap.inputs["Color"])
        links.new(nmap.outputs["Normal"], bsdf.inputs["Normal"])

    obj.data.materials.clear()
    obj.data.materials.append(mat)
    return mat


def bake_pbr_maps(
    obj,
    output_dir,
    resolution=1024,
    maps=("DIFFUSE", "ROUGHNESS", "NORMAL", "AO"),
    margin=8,
    samples=16,
    rewire_for_glb=True,
):
    """Bake procedural shader node materials into image maps and optionally rewire for GLB."""
    if obj is None or obj.type != "MESH" or len(obj.data.polygons) == 0:
        return {"object": getattr(obj, "name", None), "maps": {}, "skipped": True}

    os.makedirs(output_dir, exist_ok=True)
    _ensure_uv_map(obj)
    if len(obj.data.materials) == 0:
        obj.data.materials.append(mat_weathered_metal(f"{obj.name}_FallbackMat"))

    scene = bpy.context.scene
    prev_engine = scene.render.engine
    prev_samples = getattr(scene.cycles, "samples", 16) if hasattr(scene, "cycles") else 16
    prev_device = getattr(scene.cycles, "device", "CPU") if hasattr(scene, "cycles") else "CPU"
    prev_active = bpy.context.view_layer.objects.active
    prev_sel = [o for o in scene.objects if o.select_get()]

    baked_paths = {}
    temp_nodes = []
    try:
        scene.render.engine = "CYCLES"
        scene.cycles.device = "CPU"
        scene.cycles.samples = samples
        scene.render.bake.margin = margin
        scene.render.bake.use_selected_to_active = False

        for o in scene.objects:
            o.select_set(False)
        obj.select_set(True)
        bpy.context.view_layer.objects.active = obj

        for pass_name in maps:
            pass_up = pass_name.upper()
            img_name = f"{obj.name}_{pass_up}"
            img = bpy.data.images.new(img_name, width=resolution, height=resolution, alpha=False)
            try:
                img.colorspace_settings.name = "sRGB" if pass_up == "DIFFUSE" else "Non-Color"
            except Exception:
                pass

            # Place an active Image Texture node in every material slot so Cycles bakes into it.
            slot_nodes = []
            for slot in obj.material_slots:
                mat = slot.material
                if mat is None:
                    continue
                mat.use_nodes = True
                nodes = mat.node_tree.nodes
                for n in nodes:
                    n.select = False
                tex = nodes.new("ShaderNodeTexImage")
                tex.name = f"__BakeTarget_{pass_up}"
                tex.image = img
                tex.select = True
                nodes.active = tex
                slot_nodes.append((nodes, tex))
                temp_nodes.append((nodes, tex))

            if pass_up == "DIFFUSE":
                scene.render.bake.use_pass_direct = False
                scene.render.bake.use_pass_indirect = False
                scene.render.bake.use_pass_color = True

            bpy.ops.object.bake(type=pass_up)

            out_file = os.path.abspath(os.path.join(output_dir, f"{obj.name}_{pass_up.lower()}.png"))
            img.filepath_raw = out_file
            img.file_format = "PNG"
            img.save()
            baked_paths[pass_up] = out_file

            for nodes, tex in slot_nodes:
                nodes.remove(tex)
            temp_nodes.clear()

        if rewire_for_glb and baked_paths:
            _rewire_baked_material(obj, baked_paths)
    finally:
        for nodes, tex in temp_nodes:
            try:
                nodes.remove(tex)
            except Exception:
                pass
        scene.render.engine = prev_engine
        if hasattr(scene, "cycles"):
            scene.cycles.samples = prev_samples
            scene.cycles.device = prev_device
        for o in scene.objects:
            o.select_set(o in prev_sel)
        if prev_active and prev_active.name in bpy.data.objects:
            bpy.context.view_layer.objects.active = prev_active

    return {"object": obj.name, "maps": baked_paths, "skipped": False}


def bake_collection_and_export_glb(
    filepath,
    collection_name="HeroAsset",
    resolution=1024,
    maps=("DIFFUSE", "ROUGHNESS", "NORMAL"),
    draco=True,
):
    """Heal meshes, bake procedural shaders to PBR textures, and export a Three.js GLB."""
    from atlas_pro_kit import auto_uv_and_export_glb, heal_mesh

    out_dir = os.path.join(os.path.dirname(os.path.abspath(filepath)), "baked_textures")
    col = bpy.data.collections.get(collection_name)
    objs = list(col.all_objects) if col else list(bpy.context.scene.objects)

    results = []
    for obj in objs:
        if obj.type != "MESH" or len(obj.data.polygons) == 0:
            continue
        heal_mesh(obj)
        results.append(bake_pbr_maps(obj, out_dir, resolution=resolution, maps=maps, rewire_for_glb=True))

    glb_path = auto_uv_and_export_glb(filepath, draco=draco)
    return {"filepath": glb_path, "baked_objects": len(results), "details": results}


# ---------------------------------------------------------------------------
# System 4: Automated Vehicle & Mechanical Rigging
# ---------------------------------------------------------------------------


def _attach_obj_to_bone(obj, arm_obj, bone_name):
    if obj is None:
        return
    obj.parent = arm_obj
    obj.parent_type = "BONE"
    obj.parent_bone = bone_name


def rig_vehicle(
    name="VehicleRig",
    body_obj=None,
    wheel_objs=None,
    front_wheel_objs=None,
    door_objs=None,
    hood_obj=None,
    wheel_radius=0.33,
    animate_demo=True,
    collection_name="HeroAsset",
):
    """Build a vehicle Armature rig with wheel roll, front steering, and door/hood clips."""
    arm_data = bpy.data.armatures.new(f"{name}_Armature")
    arm_obj = bpy.data.objects.new(name, arm_data)
    _link_obj(arm_obj, collection_name)

    prev_active = bpy.context.view_layer.objects.active
    bpy.context.view_layer.objects.active = arm_obj
    bpy.ops.object.mode_set(mode="EDIT")

    eb = arm_data.edit_bones
    root_b = eb.new("Root")
    root_b.head = (0, 0, 0)
    root_b.tail = (0, 0.5, 0)

    body_b = eb.new("Body")
    body_b.head = (0, 0, wheel_radius)
    body_b.tail = (0, 0.6, wheel_radius)
    body_b.parent = root_b

    wheel_names = []
    for idx, wobj in enumerate(wheel_objs or []):
        loc = wobj.matrix_world.translation
        bname = f"Wheel_{idx:02d}"
        wb = eb.new(bname)
        wb.head = loc
        wb.tail = (loc.x + 0.25, loc.y, loc.z)
        wb.parent = root_b
        wheel_names.append((bname, wobj, wobj in (front_wheel_objs or [])))

    door_names = []
    for idx, dobj in enumerate(door_objs or []):
        loc = dobj.matrix_world.translation
        bname = f"Door_{idx:02d}"
        db = eb.new(bname)
        db.head = loc
        db.tail = (loc.x, loc.y, loc.z + 0.3)
        db.parent = body_b
        door_names.append((bname, dobj))

    hood_name = None
    if hood_obj is not None:
        loc = hood_obj.matrix_world.translation
        hb = eb.new("Hood")
        hb.head = loc
        hb.tail = (loc.x, loc.y + 0.35, loc.z)
        hb.parent = body_b
        hood_name = "Hood"

    bpy.ops.object.mode_set(mode="OBJECT")

    _attach_obj_to_bone(body_obj, arm_obj, "Body")
    for bname, wobj, _ in wheel_names:
        _attach_obj_to_bone(wobj, arm_obj, bname)
    for bname, dobj in door_names:
        _attach_obj_to_bone(dobj, arm_obj, bname)
    if hood_name and hood_obj is not None:
        _attach_obj_to_bone(hood_obj, arm_obj, hood_name)

    if animate_demo:
        bpy.context.scene.frame_start = 1
        bpy.context.scene.frame_end = 120
        for bname, _, is_front in wheel_names:
            pb = arm_obj.pose.bones[bname]
            pb.rotation_mode = "XYZ"
            pb.rotation_euler = (0.0, 0.0, 0.0)
            pb.keyframe_insert("rotation_euler", frame=1)
            pb.rotation_euler = (math.tau * 2.0, 0.0, math.radians(22.0) if is_front else 0.0)
            pb.keyframe_insert("rotation_euler", frame=60)
            pb.rotation_euler = (math.tau * 4.0, 0.0, 0.0)
            pb.keyframe_insert("rotation_euler", frame=120)

        for idx, (bname, _) in enumerate(door_names):
            pb = arm_obj.pose.bones[bname]
            pb.rotation_mode = "XYZ"
            sign = -1.0 if idx % 2 == 0 else 1.0
            pb.rotation_euler = (0.0, 0.0, 0.0)
            pb.keyframe_insert("rotation_euler", frame=1)
            pb.rotation_euler = (0.0, 0.0, sign * math.radians(52.0))
            pb.keyframe_insert("rotation_euler", frame=60)
            pb.rotation_euler = (0.0, 0.0, 0.0)
            pb.keyframe_insert("rotation_euler", frame=120)

        if hood_name:
            pb = arm_obj.pose.bones[hood_name]
            pb.rotation_mode = "XYZ"
            pb.rotation_euler = (0.0, 0.0, 0.0)
            pb.keyframe_insert("rotation_euler", frame=1)
            pb.rotation_euler = (math.radians(-42.0), 0.0, 0.0)
            pb.keyframe_insert("rotation_euler", frame=60)
            pb.rotation_euler = (0.0, 0.0, 0.0)
            pb.keyframe_insert("rotation_euler", frame=120)

    if prev_active and prev_active.name in bpy.data.objects:
        bpy.context.view_layer.objects.active = prev_active
    return arm_obj


def rig_mechanical_piston(
    name="HydraulicPiston",
    base_loc=(0, 0, 0),
    tip_loc=(0, 0, 0.45),
    radius=0.025,
    animate_stroke=0.12,
    collection_name="HeroAsset",
):
    """Build a self-aligning two-stage hydraulic piston with Track-To constraints."""
    base_v = Vector(base_loc)
    tip_v = Vector(tip_loc)
    length = max(0.05, (tip_v - base_v).length)

    outer_mat = mat_weathered_metal(f"{name}_BarrelMat")
    rod_mat = mat_brushed_anodized(f"{name}_ChromeRod", base_color=(0.88, 0.90, 0.94, 1.0), metallic=0.98, roughness=0.08)

    base_empty = bpy.data.objects.new(f"{name}_BaseTarget", None)
    base_empty.empty_display_type = "PLAIN_AXES"
    base_empty.empty_display_size = 0.06
    base_empty.location = base_v
    _link_obj(base_empty, collection_name)

    tip_empty = bpy.data.objects.new(f"{name}_TipTarget", None)
    tip_empty.empty_display_type = "PLAIN_AXES"
    tip_empty.empty_display_size = 0.06
    tip_empty.location = tip_v
    _link_obj(tip_empty, collection_name)

    def _cyl(part_name, r, depth, z_offset, mat):
        bm = bmesh.new()
        bmesh.ops.create_cone(
            bm,
            cap_ends=True,
            cap_tris=False,
            segments=24,
            radius1=r,
            radius2=r,
            depth=depth,
            matrix=Matrix.Translation((0, 0, z_offset)),
        )
        mesh = bpy.data.meshes.new(f"{part_name}_Mesh")
        bm.to_mesh(mesh)
        bm.free()
        obj = bpy.data.objects.new(part_name, mesh)
        obj.data.materials.append(mat)
        _link_obj(obj, collection_name)
        return obj

    barrel = _cyl(f"{name}_Barrel", radius, length * 0.58, length * 0.29, outer_mat)
    barrel.location = base_v
    c1 = barrel.constraints.new("TRACK_TO")
    c1.target = tip_empty
    c1.track_axis = "TRACK_Z"
    c1.up_axis = "UP_Y"

    rod = _cyl(f"{name}_Rod", radius * 0.55, length * 0.58, -length * 0.29, rod_mat)
    rod.location = tip_v
    c2 = rod.constraints.new("TRACK_TO")
    c2.target = base_empty
    c2.track_axis = "TRACK_NEGATIVE_Z"
    c2.up_axis = "UP_Y"

    if animate_stroke and animate_stroke > 0.0:
        direction = (tip_v - base_v).normalized()
        tip_empty.location = tip_v
        tip_empty.keyframe_insert("location", frame=1)
        tip_empty.location = tip_v + direction * animate_stroke
        tip_empty.keyframe_insert("location", frame=60)
        tip_empty.location = tip_v
        tip_empty.keyframe_insert("location", frame=120)

    return {"base": base_empty, "tip": tip_empty, "barrel": barrel, "rod": rod}


# ---------------------------------------------------------------------------
# System 6: Procedural Studio HDRI & WebGL LOD/Budget Optimizer
# ---------------------------------------------------------------------------


def build_studio_hdri(
    name="ProStudioHDRI",
    strength=1.2,
    overhead_strip=True,
    warm_key=True,
    cool_rim=True,
):
    """Build a procedural studio World shader with softbox reflections for car paint & chrome."""
    world = bpy.data.worlds.get(name) or bpy.data.worlds.new(name)
    world.use_nodes = True
    bpy.context.scene.world = world

    nt = world.node_tree
    nodes = nt.nodes
    links = nt.links
    nodes.clear()

    out = nodes.new("ShaderNodeOutputWorld")
    out.location = (640, 0)
    bg = nodes.new("ShaderNodeBackground")
    bg.location = (420, 0)
    bg.inputs["Strength"].default_value = strength
    links.new(bg.outputs["Background"], out.inputs["Surface"])

    tc = nodes.new("ShaderNodeTexCoord")
    tc.location = (-720, 0)
    sep = nodes.new("ShaderNodeSeparateXYZ")
    sep.location = (-520, 0)
    links.new(tc.outputs["Generated"], sep.inputs["Vector"])

    # Vertical gradient (dark floor -> mid studio horizon -> softbox ceiling).
    ramp = nodes.new("ShaderNodeValToRGB")
    ramp.location = (-260, 120)
    cr = ramp.color_ramp
    cr.elements[0].position = 0.42
    cr.elements[0].color = (0.04, 0.045, 0.055, 1.0)
    cr.elements[1].position = 0.62
    cr.elements[1].color = (0.24, 0.26, 0.30, 1.0)
    if overhead_strip:
        e2 = cr.elements.new(0.84)
        e2.color = (1.6, 1.65, 1.75, 1.0)
    links.new(sep.outputs["Z"], ramp.inputs["Fac"])

    current_color = ramp.outputs["Color"]

    def _add_accent_tint(prev_sock, x_pos, color, loc_y):
        mr = nodes.new("ShaderNodeMapRange")
        mr.location = (-260, loc_y)
        mr.inputs["From Min"].default_value = x_pos - 0.12
        mr.inputs["From Max"].default_value = x_pos + 0.12
        mr.inputs["To Min"].default_value = 0.0
        mr.inputs["To Max"].default_value = 0.45
        links.new(sep.outputs["X"], mr.inputs["Value"])
        try:
            mix = nodes.new("ShaderNodeMix")
            mix.data_type = "RGBA"
            mix.blend_type = "ADD"
            mix.location = (80, loc_y)
            mix.inputs[7].default_value = color
            links.new(mr.outputs["Result"], mix.inputs[0])
            links.new(prev_sock, mix.inputs[6])
            return mix.outputs[2]
        except Exception:
            return prev_sock

    if warm_key:
        current_color = _add_accent_tint(current_color, 0.25, (0.45, 0.36, 0.24, 1.0), -120)
    if cool_rim:
        current_color = _add_accent_tint(current_color, 0.78, (0.22, 0.34, 0.55, 1.0), -300)

    links.new(current_color, bg.inputs["Color"])
    return world


def generate_lods(obj, ratios=(0.5, 0.2), collection_name="LODs"):
    """Create decimated LOD1/LOD2 duplicates of a mesh object for WebGL/Three.js."""
    if obj is None or obj.type != "MESH":
        return []
    created = []
    base_faces = len(obj.data.polygons)
    for idx, ratio in enumerate(ratios, start=1):
        dup = obj.copy()
        dup.data = obj.data.copy()
        dup.name = f"{obj.name}_LOD{idx}"
        _link_obj(dup, collection_name)
        dec = dup.modifiers.new(name="LODDecimate", type="DECIMATE")
        dec.ratio = max(0.05, min(1.0, float(ratio)))
        dec.use_collapse_triangulate = False
        created.append({
            "name": dup.name,
            "object": dup,
            "ratio": ratio,
            "estimated_faces": int(base_faces * ratio),
        })
    return created


def audit_webgl_budget(collection_name="HeroAsset", max_tris=None, max_materials=24):
    """Audit triangle count, unique materials, draw calls, and UV readiness for WebGL."""
    col = bpy.data.collections.get(collection_name)
    objs = list(col.all_objects) if col else list(bpy.context.scene.objects)

    total_tris = 0
    draw_calls = 0
    unique_mats = set()
    missing_uvs = []

    for obj in objs:
        if obj.type != "MESH":
            continue
        mesh = obj.data
        draw_calls += max(1, len(mesh.materials))
        for m in mesh.materials:
            if m is not None:
                unique_mats.add(m.name)
        if len(mesh.uv_layers) == 0:
            missing_uvs.append(obj.name)
        for poly in mesh.polygons:
            vcount = len(poly.vertices)
            total_tris += max(1, vcount - 2)

    warnings = []
    if max_tris is not None and total_tris > max_tris:
        warnings.append(f"Triangle count {total_tris} exceeds WebGL budget {max_tris}")
    if len(unique_mats) > max_materials:
        warnings.append(f"Material count {len(unique_mats)} exceeds budget {max_materials}")
    if missing_uvs:
        warnings.append(f"{len(missing_uvs)} mesh(es) lack UV maps")

    return {
        "collection": collection_name,
        "total_tris": total_tris,
        "material_count": len(unique_mats),
        "draw_calls_est": draw_calls,
        "missing_uvs": missing_uvs,
        "warnings": warnings,
        "passed": len(warnings) == 0,
    }


def run_quality_gate(
    collection_name="HeroAsset",
    target_length=None,
    target_width=None,
    target_height=None,
    max_tris=None,
    max_materials=24,
    require_ground_contact=True,
    ground_tolerance=0.03,
):
    """Run unified Zero-Defect QA across topology, proportions, ground contact, and WebGL budget."""
    from atlas_pro_kit import verify_assembly
    from atlas_pro_surface import verify_proportions

    assembly = verify_assembly(collection_name)
    proportions = verify_proportions(
        collection_name=collection_name,
        target_length=target_length,
        target_width=target_width,
        target_height=target_height,
    )
    budget = audit_webgl_budget(
        collection_name=collection_name,
        max_tris=max_tris,
        max_materials=max_materials,
    )

    issues = []
    if not assembly.get("passed", False):
        issues.append("assembly_topology_issues")
    if not proportions.get("passed", False):
        issues.append("proportion_mismatch")
    if not budget.get("passed", False):
        issues.extend(budget.get("warnings", []))

    ground_clearance = proportions.get("ground_clearance")
    if require_ground_contact and ground_clearance is not None:
        if abs(ground_clearance) > ground_tolerance:
            issues.append(f"ground_clearance_off_by_{round(ground_clearance, 4)}m")

    return {
        "collection": collection_name,
        "passed": len(issues) == 0,
        "issues": issues,
        "assembly": assembly,
        "proportions": proportions,
        "budget": budget,
    }

