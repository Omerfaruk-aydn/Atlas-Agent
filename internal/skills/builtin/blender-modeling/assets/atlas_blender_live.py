"""Atlas live Blender session: one Blender process that keeps the scene in
memory and answers requests from Atlas's `blender` tool.

Started by Atlas, never by hand:

    blender --background --factory-startup [model.blend] \
        --python atlas_blender_live.py -- --port 50123 --root <project>

Each request is one JSON line on a fresh TCP connection to 127.0.0.1:port,
carrying the session token from ATLAS_BLENDER_TOKEN; the answer is one JSON
line: {"ok": bool, "text": str, "image": path or null, "data": {...}}.

Actions: exec, look, qa, save, checkpoint, restore, stats, match, compare,
ping, quit. Code runs on Blender's main thread, in one namespace that lives
as long as the session, so names defined by one exec are there for the
next. Every exec that succeeds is appended to .atlas/blender/live/journal.py,
which rebuilds the scene from an empty file.
"""

import argparse
import contextlib
import io
import json
import math
import os
import socket
import subprocess
import sys
import time
import traceback

import bmesh
import bpy
import numpy as np
from mathutils import Matrix, Vector


def parse_args():
    argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    p = argparse.ArgumentParser(prog="atlas_blender_live")
    p.add_argument("--port", type=int, required=True)
    p.add_argument("--root", required=True)
    p.add_argument("--file", default="", help="the model file of the session, relative to root")
    p.add_argument("--parent", type=int, default=0, help="Atlas's process id; the session ends when it is gone")
    p.add_argument("--idle", type=float, default=3 * 3600, help="seconds without a request before the session ends")
    return p.parse_args(argv)


ARGS = parse_args()
TOKEN = os.environ.get("ATLAS_BLENDER_TOKEN", "")
ROOT = os.path.abspath(ARGS.root)
TOOLS = os.path.join(ROOT, ".atlas", "blender")
LIVE = os.path.join(TOOLS, "live")
os.makedirs(LIVE, exist_ok=True)
os.chdir(ROOT)
if TOOLS not in sys.path:
    sys.path.insert(0, TOOLS)

STATE = {"file": ARGS.file, "execs": 0, "last_autosave": 0.0, "dirty": False}
HELPER_WORDS = ("ground", "floor", "backdrop", "studio", "cyc", "shadow_catcher", "reflector", "softbox", "light_panel", "lightpanel", "cutter")
MAX_TEXT = 12000


def fresh_namespace():
    ns = {"__name__": "__atlas_live__", "bpy": bpy, "bmesh": bmesh, "math": math, "np": np,
          "Vector": Vector, "Matrix": Matrix, "ROOT": ROOT}
    try:
        import importlib

        import atlas_bpy_kit

        ns["kit"] = importlib.reload(atlas_bpy_kit)
    except Exception as exc:  # The kit is optional; say why it is missing.
        ns["kit_error"] = f"{type(exc).__name__}: {exc}"
    try:
        import importlib
        import atlas_pro_kit

        ns["prokit"] = importlib.reload(atlas_pro_kit)
    except Exception as exc:
        ns["prokit_error"] = f"{type(exc).__name__}: {exc}"
        traceback.print_exc()
    try:
        import atlas_pro_vehicles

        ns["vehicles"] = importlib.reload(atlas_pro_vehicles)
    except Exception as exc:
        ns["vehicles_error"] = f"{type(exc).__name__}: {exc}"
        traceback.print_exc()
    return ns


NS = fresh_namespace()


def rel(path):
    try:
        return os.path.relpath(path, ROOT).replace(os.sep, "/")
    except ValueError:
        return path.replace(os.sep, "/")


def abspath(path):
    return path if os.path.isabs(path) else os.path.join(ROOT, path)


def clip(text, limit=MAX_TEXT):
    if len(text) <= limit:
        return text
    half = limit // 2
    return text[:half] + f"\n... [{len(text) - limit} characters cut] ...\n" + text[-half:]


# --- Scene facts ---------------------------------------------------------


def is_helper(ob):
    n = ob.name.lower()
    return any(w in n for w in HELPER_WORDS)


def model_meshes():
    return [ob for ob in bpy.context.scene.objects
            if ob.type == "MESH" and not is_helper(ob) and not ob.hide_render and ob.visible_get()]


def world_bounds(objects):
    lo = np.full(3, np.inf)
    hi = np.full(3, -np.inf)
    for ob in objects:
        m = ob.matrix_world
        for c in ob.bound_box:
            p = np.array(m @ Vector(c))
            lo = np.minimum(lo, p)
            hi = np.maximum(hi, p)
    if not np.isfinite(lo).all():
        return np.zeros(3), np.zeros(3)
    return lo, hi


def snapshot():
    with contextlib.suppress(Exception):
        bpy.context.view_layer.update()
    out = {}
    for ob in bpy.context.scene.objects:
        entry = {"type": ob.type, "loc": tuple(round(v, 4) for v in ob.location),
                 "rot": tuple(round(v, 4) for v in ob.rotation_euler), "scale": tuple(round(v, 4) for v in ob.scale),
                 "dims": tuple(round(v, 4) for v in ob.dimensions),
                 "mods": tuple(m.type for m in getattr(ob, "modifiers", []))}
        if ob.type == "MESH":
            entry["verts"] = len(ob.data.vertices)
            entry["faces"] = len(ob.data.polygons)
            entry["mats"] = tuple(m.name if m else "" for m in ob.data.materials)
        out[ob.name] = entry
    return out


def describe(name, e):
    d = "x".join(f"{v:.3f}" for v in e["dims"])
    s = f"{name} ({e['type'].lower()}, {d} m"
    if "faces" in e:
        s += f", {e['faces']} faces"
    if e["mods"]:
        s += ", " + "+".join(m.lower() for m in e["mods"])
    return s + ")"


def scene_diff(before, after):
    added = [n for n in after if n not in before]
    removed = [n for n in before if n not in after]
    changed = [n for n in after if n in before and after[n] != before[n]]
    lines = []
    if added:
        lines.append("added: " + "; ".join(describe(n, after[n]) for n in added[:25]) + (f" and {len(added) - 25} more" if len(added) > 25 else ""))
    if removed:
        lines.append("removed: " + ", ".join(removed[:40]))
    if changed:
        lines.append("changed: " + "; ".join(describe(n, after[n]) for n in changed[:25]) + (f" and {len(changed) - 25} more" if len(changed) > 25 else ""))
    return lines, bool(added or removed or changed)


# --- exec ----------------------------------------------------------------


def journal(code, label):
    path = os.path.join(LIVE, "journal.py")
    new = not os.path.exists(path)
    with open(path, "a", encoding="utf-8") as fh:
        if new:
            fh.write("# Atlas live Blender journal: every exec that succeeded, in order.\n"
                     "# Rebuild: blender --background --factory-startup --python .atlas/blender/live/journal.py\n"
                     "import sys, os, math\nimport bpy, bmesh\nimport numpy as np\nfrom mathutils import Vector, Matrix\n"
                     "ROOT = os.getcwd()\nsys.path.insert(0, os.path.join(ROOT, '.atlas', 'blender'))\n"
                     "try:\n    import atlas_bpy_kit as kit\nexcept ImportError:\n    pass\n"
                     "try:\n    import atlas_pro_kit as prokit\nexcept ImportError:\n    pass\n")
        fh.write(f"\n# --- exec {STATE['execs']}: {label} ({time.strftime('%H:%M:%S')}) ---\n")
        fh.write("exec(compile(" + repr(code) + ", " + repr(label) + ", 'exec'))\n")


def autosave(force=False):
    now = time.time()
    if not force and now - STATE["last_autosave"] < 20:
        return
    path = os.path.join(LIVE, "autosave.blend")
    with contextlib.suppress(Exception):
        bpy.ops.wm.save_as_mainfile(filepath=path, copy=True, compress=False)
        STATE["last_autosave"] = now


def act_exec(req):
    code = req.get("code") or ""
    label = "inline"
    if req.get("file"):
        path = abspath(req["file"])
        with open(path, encoding="utf-8") as fh:
            code = fh.read()
        label = rel(path)
    if not code.strip():
        return {"ok": False, "text": "exec needs code or file"}
    if req.get("reset"):
        bpy.ops.wm.read_factory_settings(use_empty=True)
        globals()["NS"] = fresh_namespace()
        jp = os.path.join(LIVE, "journal.py")
        if os.path.exists(jp):
            os.replace(jp, os.path.join(LIVE, "journal.prev.py"))
    before = snapshot()
    out = io.StringIO()
    started = time.time()
    if req.get("file"):
        NS["__file__"] = abspath(req["file"])
    try:
        compiled = compile(code, label, "exec")
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
            exec(compiled, NS)
    except SystemExit:
        pass
    except Exception as exc:
        tb = traceback.extract_tb(exc.__traceback__)
        frames = [f for f in tb if f.filename == label] or tb[-1:]
        where = ""
        if frames:
            f = frames[-1]
            line = code.splitlines()[f.lineno - 1].strip() if f.filename == label and f.lineno and f.lineno <= len(code.splitlines()) else (f.line or "")
            where = f"\n{label} line {f.lineno}: {line}"
        deep = "".join(traceback.format_exception(type(exc), exc, exc.__traceback__)[-6:])
        after = snapshot()
        lines, changed = scene_diff(before, after)
        text = f"{type(exc).__name__}: {exc}{where}\n\n{clip(out.getvalue(), 4000)}\n{deep}"
        if changed:
            text += "\nThe scene changed before the error: " + " | ".join(lines)
            STATE["dirty"] = True
        return {"ok": False, "text": clip(text), "data": {"changed": changed}}
    STATE["execs"] += 1
    journal(code, label)
    after = snapshot()
    lines, changed = scene_diff(before, after)
    if changed:
        STATE["dirty"] = True
    autosave()
    took = time.time() - started
    text = clip(out.getvalue()).rstrip()
    summary = f"exec {STATE['execs']} ran in {took:.1f} s. " + (" | ".join(lines) if lines else "The scene did not change.")
    return {"ok": True, "text": (text + "\n\n" if text else "") + summary, "data": {"changed": changed}}


# --- Cameras and Workbench renders --------------------------------------

LOOK_VIEWS = {
    # name: (direction from the target to the camera, lens in mm or None for
    # orthographic). Front of the object faces -Y.
    "front34": ((-0.95, -1.25, 0.42), 70),
    "front34_r": ((0.95, -1.25, 0.42), 70),
    "rear34": ((0.95, 1.25, 0.45), 70),
    "rear34_l": ((-0.95, 1.25, 0.45), 70),
    "front34_low": ((-0.9, -1.3, 0.1), 50),
    "rear34_low": ((0.9, 1.3, 0.1), 50),
    "high34": ((-0.8, -1.0, 1.3), 60),
    "side": ((1.0, 0.0, 0.0), None),
    "side_l": ((-1.0, 0.0, 0.0), None),
    "front": ((0.0, -1.0, 0.0), None),
    "rear": ((0.0, 1.0, 0.0), None),
    "top": ((0.0, 0.0, 1.0), None),
    "bottom": ((0.0, 0.0, -1.0), None),
}
SENSOR = 36.0


def make_camera(name="atlas_live_cam"):
    data = bpy.data.cameras.new(name)
    data.sensor_width = SENSOR
    data.sensor_fit = "HORIZONTAL"
    cam = bpy.data.objects.new(name, data)
    bpy.context.scene.collection.objects.link(cam)
    return cam


def drop_camera(cam):
    data = cam.data
    bpy.data.objects.remove(cam)
    bpy.data.cameras.remove(data)


def aim(cam, direction, center, up=Vector((0, 0, 1))):
    look = -direction.normalized()
    if abs(look.dot(up)) > 0.99:
        up = Vector((0, 1, 0)) if look.z < 0 else Vector((0, -1, 0))
    right = look.cross(up).normalized()
    true_up = right.cross(look).normalized()
    cam.rotation_euler = Matrix((right, true_up, -look)).transposed().to_euler()


def frame(cam, objects, direction, lens, aspect, margin=1.08):
    """Place cam so objects fill the frame seen along direction."""
    lo, hi = world_bounds(objects)
    center = Vector(((lo + hi) / 2).tolist())
    direction = Vector(direction).normalized()
    aim(cam, direction, center)
    rot = cam.rotation_euler.to_matrix()
    right, up = rot.col[0], rot.col[1]
    corners = [Vector((x, y, z)) for x in (lo[0], hi[0]) for y in (lo[1], hi[1]) for z in (lo[2], hi[2])]
    xs = [abs((c - center).dot(right)) for c in corners]
    ys = [abs((c - center).dot(up)) for c in corners]
    deep = max(abs((c - center).dot(direction)) for c in corners)
    half_w = max(max(xs), max(ys) / aspect, 1e-3) * margin
    extent = float(np.linalg.norm(hi - lo)) or 1.0
    cam.data.clip_start = max(0.001, extent * 0.001)
    cam.data.clip_end = extent * 50
    if lens is None:
        cam.data.type = "ORTHO"
        cam.data.ortho_scale = 2 * half_w
        cam.location = center + direction * (deep + extent * 2)
        return
    cam.data.type = "PERSP"
    cam.data.lens = lens
    half_fov = math.atan(SENSOR / 2 / lens)
    dist = half_w / math.tan(half_fov) + deep
    cam.location = center + direction * dist


def sync_viewport_colors():
    """Workbench shows a material's viewport colour; take it from the
    Principled base colour so solid renders show the real colours."""
    for mat in bpy.data.materials:
        if not mat.use_nodes or not mat.node_tree:
            continue
        node = next((n for n in mat.node_tree.nodes if n.type == "BSDF_PRINCIPLED"), None)
        if node is None:
            continue
        col = node.inputs["Base Color"].default_value
        mat.diffuse_color = (col[0], col[1], col[2], 1.0)
        with contextlib.suppress(Exception):
            mat.metallic = node.inputs["Metallic"].default_value
            mat.roughness = node.inputs["Roughness"].default_value
        if "Emission Strength" in node.inputs and node.inputs["Emission Strength"].default_value > 0.5:
            e = node.inputs["Emission Color"].default_value
            mat.diffuse_color = (min(1, e[0] + 0.3), min(1, e[1] + 0.3), min(1, e[2] + 0.3), 1.0)


@contextlib.contextmanager
def render_setup(engine, size, transparent):
    scene = bpy.context.scene
    r = scene.render
    saved = (scene.camera, r.engine, r.resolution_x, r.resolution_y, r.resolution_percentage,
             r.film_transparent, r.filepath, r.image_settings.file_format, r.image_settings.color_mode)
    r.engine = engine
    r.resolution_x, r.resolution_y = size
    r.resolution_percentage = 100
    r.film_transparent = transparent
    r.image_settings.file_format = "PNG"
    r.image_settings.color_mode = "RGBA"
    try:
        yield scene
    finally:
        (scene.camera, r.engine, r.resolution_x, r.resolution_y, r.resolution_percentage,
         r.film_transparent, r.filepath, r.image_settings.file_format, r.image_settings.color_mode) = saved


@contextlib.contextmanager
def only_shown(objects):
    shown = {ob.name for ob in objects}
    hidden = []
    for ob in bpy.context.scene.objects:
        if ob.type in {"MESH", "CURVE", "SURFACE", "FONT", "META"} and ob.name not in shown and not ob.hide_render:
            ob.hide_render = True
            hidden.append(ob)
    try:
        yield
    finally:
        for ob in hidden:
            ob.hide_render = False


def eevee_engine():
    items = [e.identifier for e in bpy.types.RenderSettings.bl_rna.properties["engine"].enum_items]
    for name in ("BLENDER_EEVEE_NEXT", "BLENDER_EEVEE"):
        if name in items:
            return name
    return "CYCLES"


@contextlib.contextmanager
def shading_mode(mode, objects):
    """Workbench look for mode; restores everything afterwards."""
    scene = bpy.context.scene
    sh = scene.display.shading
    keys = ("light", "color_type", "single_color", "show_cavity", "show_specular_highlight",
            "show_object_outline", "show_shadows", "cavity_type", "background_type")
    saved = {k: getattr(sh, k) for k in keys if hasattr(sh, k)}
    saved_studio = sh.studio_light
    temp = []
    temp_world = []
    colors = {}
    try:
        sh.show_object_outline = True
        sh.show_specular_highlight = True
        sh.show_shadows = False
        sh.show_cavity = True
        with contextlib.suppress(Exception):
            sh.cavity_type = "BOTH"
        if mode in {"solid", "render"}:
            sync_viewport_colors()
            sh.light = "STUDIO"
            sh.color_type = "MATERIAL"
        elif mode == "clay":
            sh.light = "STUDIO"
            sh.color_type = "SINGLE"
            sh.single_color = (0.75, 0.75, 0.75)
        elif mode in {"zebra", "zebra_h"} or mode.startswith("matcap:"):
            wanted = {"zebra": ["check_reflection_vertical", "reflection_check_vertical"],
                      "zebra_h": ["check_reflection_horizontal", "reflection_check_horizontal"]}.get(mode, [mode[7:]])
            sh.light = "MATCAP"
            name = None
            for w in wanted:
                try:
                    sh.studio_light = w if w.endswith(".exr") else w + ".exr"
                    name = sh.studio_light
                    break
                except TypeError as exc:
                    choices = str(exc)
            if name is None:
                raise ValueError(f"no matcap {wanted[0]!r}: {choices[choices.find('(') if '(' in choices else 0:][:600]}")
            sh.color_type = "SINGLE"
            sh.single_color = (1, 1, 1)
            sh.show_cavity = False
            sh.show_object_outline = False
        elif mode == "wire":
            # The cage (the mesh before modifiers) drawn as dark wire over
            # the final surface in clay: what a modeller reads edge flow from.
            sh.light = "STUDIO"
            sh.color_type = "OBJECT"
            lo, hi = world_bounds(objects)
            thick = max(float(np.linalg.norm(hi - lo)) * 0.0009, 0.0004)
            for ob in objects:
                colors[ob.name] = tuple(ob.color)
                ob.color = (0.8, 0.8, 0.8, 1)
                w = bpy.data.objects.new(ob.name + "__atlas_wire", ob.data)
                w.matrix_world = ob.matrix_world.copy()
                w.color = (0.05, 0.05, 0.08, 1)
                mod = w.modifiers.new("wire", "WIREFRAME")
                mod.thickness = thick
                mod.use_replace = True
                mod.use_even_offset = True
                scene.collection.objects.link(w)
                temp.append(w)
        else:
            raise ValueError(f"unknown mode {mode!r}; use solid, clay, wire, zebra, zebra_h, render or matcap:<name>")
        if mode == "render" and not any(ob.type == "LIGHT" and not ob.hide_render for ob in scene.objects):
            # A scene without lights renders black in EEVEE: light it like a
            # soft studio for the look only.
            lo, hi = world_bounds(objects)
            c = Vector(((lo + hi) / 2).tolist())
            size = max(float(np.linalg.norm(hi - lo)), 0.1)
            for name, off, energy in (("atlas_look_key", (-0.8, -1.0, 1.2), 900), ("atlas_look_fill", (1.0, -0.4, 0.6), 350),
                                      ("atlas_look_rim", (0.4, 1.2, 1.0), 600)):
                data = bpy.data.lights.new(name, "AREA")
                data.energy = energy * size * size / 25
                data.size = size * 0.6
                ob = bpy.data.objects.new(name, data)
                ob.location = c + Vector(off) * size
                ob.rotation_euler = (c - ob.location).to_track_quat("-Z", "Y").to_euler()
                scene.collection.objects.link(ob)
                temp.append(ob)
            if scene.world is None:
                world = bpy.data.worlds.new("atlas_look_world")
                world.use_nodes = True
                bg = world.node_tree.nodes.get("Background")
                if bg:
                    bg.inputs["Color"].default_value = (0.75, 0.77, 0.8, 1)
                    bg.inputs["Strength"].default_value = 0.6
                scene.world = world
                temp_world.append(world)
        yield temp
    finally:
        for w in temp:
            data = w.data
            bpy.data.objects.remove(w)
            if isinstance(data, bpy.types.Light):
                bpy.data.lights.remove(data)
        for world in temp_world:
            scene.world = None
            bpy.data.worlds.remove(world)
        for name, col in colors.items():
            ob = bpy.data.objects.get(name)
            if ob:
                ob.color = col
        for k, v in saved.items():
            with contextlib.suppress(Exception):
                setattr(sh, k, v)
        with contextlib.suppress(Exception):
            sh.studio_light = saved_studio


def load_rgba(path):
    img = bpy.data.images.load(path, check_existing=False)
    w, h = img.size
    px = np.empty(w * h * 4, dtype=np.float32)
    img.pixels.foreach_get(px)
    bpy.data.images.remove(img)
    return px.reshape(h, w, 4)  # Row 0 at the bottom, as Blender stores it.


def save_rgba(path, arr):
    h, w = arr.shape[:2]
    out = bpy.data.images.new("atlas_live_out", w, h, alpha=True)
    out.pixels.foreach_set(np.ascontiguousarray(arr, dtype=np.float32).ravel())
    out.filepath_raw = path
    out.file_format = "PNG"
    out.save()
    bpy.data.images.remove(out)


def flatten(rgba, bg=(0.93, 0.93, 0.94)):
    a = rgba[..., 3:4]
    out = rgba.copy()
    out[..., :3] = rgba[..., :3] * a + np.array(bg, np.float32) * (1 - a)
    out[..., 3] = 1
    return out


def resize(arr, w, h):
    sh, sw = arr.shape[:2]
    yi = np.minimum((np.arange(h) * sh / h).astype(int), sh - 1)
    xi = np.minimum((np.arange(w) * sw / w).astype(int), sw - 1)
    return arr[yi][:, xi]


def grid(images, columns, gap=6):
    h, w = images[0].shape[:2]
    rows = math.ceil(len(images) / columns)
    sheet = np.ones((rows * h + (rows - 1) * gap, columns * w + (columns - 1) * gap, 4), np.float32)
    sheet[..., :3] = 0.35
    for i, im in enumerate(images):
        r, c = divmod(i, columns)
        y0 = (rows - 1 - r) * (h + gap)
        x0 = c * (w + gap)
        sheet[y0:y0 + h, x0:x0 + w] = im
    return sheet


def resolve_objects(names):
    """Objects by name; '*' and '?' match like a shell glob, case-insensitive."""
    import fnmatch

    if not names:
        return model_meshes()
    if isinstance(names, str):
        names = [names]
    found = []
    for pat in names:
        hits = [ob for ob in bpy.context.scene.objects
                if ob.type == "MESH" and fnmatch.fnmatch(ob.name.lower(), pat.lower())]
        if not hits:
            raise ValueError(f"no mesh object matches {pat!r}")
        found.extend(h for h in hits if h not in found)
    return found


def render_one(path, cam, mode, size, transparent=False, samples=16):
    scene = bpy.context.scene
    engine = eevee_engine() if mode == "render" else "BLENDER_WORKBENCH"
    with render_setup(engine, size, transparent):
        scene.camera = cam
        scene.render.filepath = path
        if engine != "BLENDER_WORKBENCH":
            with contextlib.suppress(Exception):
                scene.eevee.taa_render_samples = samples
        bpy.ops.render.render(write_still=True)


def transmissive(ob):
    for mat in getattr(ob.data, "materials", []) or []:
        if mat and mat.use_nodes and mat.node_tree:
            node = next((n for n in mat.node_tree.nodes if n.type == "BSDF_PRINCIPLED"), None)
            if node and "Transmission Weight" in node.inputs and node.inputs["Transmission Weight"].default_value > 0.5:
                return True
    return False


def act_look(req):
    views = req.get("views") or ["front34", "side", "rear34", "front"]
    if isinstance(views, str):
        views = [v.strip() for v in views.split(",") if v.strip()]
    mode = req.get("mode") or "solid"
    width = int(req.get("size") or (640 if len(views) > 1 else 1024))
    width = max(160, min(width, 1600))
    height = int(width * 0.7)
    targets = resolve_objects(req.get("objects"))
    if not targets:
        return {"ok": False, "text": "the scene has no model meshes to look at"}
    shown = targets if req.get("isolate") else model_meshes()
    see_through = []
    if mode in {"solid", "clay", "wire"} and not req.get("glass"):
        # Workbench draws glass opaque, which would hide what is behind a
        # light lens or a window; leave glass out of these looks.
        see_through = [ob for ob in shown if transmissive(ob)]
        shown = [ob for ob in shown if ob not in see_through]
        targets = [ob for ob in targets if ob not in see_through] or targets
    cam = make_camera()
    images, names = [], []
    started = time.time()
    try:
        with shading_mode(mode, shown) as extra:
            with only_shown(list(shown) + list(extra)):
                for view in views:
                    if view in LOOK_VIEWS:
                        direction, lens = LOOK_VIEWS[view]
                    elif view.startswith("az"):
                        # az<deg>_el<deg>: any direction around the model.
                        parts = dict(p.split("=") if "=" in p else (p[:2], p[2:]) for p in view.split("_"))
                        az, el = math.radians(float(parts.get("az", 0))), math.radians(float(parts.get("el", 10)))
                        direction, lens = (math.sin(az) * math.cos(el), -math.cos(az) * math.cos(el), math.sin(el)), 60
                    else:
                        raise ValueError(f"unknown view {view!r}; use {', '.join(LOOK_VIEWS)} or az<deg>_el<deg>")
                    if req.get("lens") and lens is not None:
                        lens = float(req["lens"])
                    frame(cam, targets, direction, lens, height / width)
                    path = os.path.join(LIVE, f"look_{view}.png")
                    render_one(path, cam, mode, (width, height), transparent=True)
                    images.append(flatten(load_rgba(path)))
                    names.append(view)
    finally:
        drop_camera(cam)
    columns = 1 if len(images) == 1 else (2 if len(images) in (2, 4) else 3)
    sheet = grid(images, columns)
    out = os.path.join(LIVE, "look.png")
    save_rgba(out, sheet)
    rows = [names[i:i + columns] for i in range(0, len(names), columns)]
    order = "; ".join(f"row {i + 1}: " + ", ".join(r) for i, r in enumerate(rows))
    what = ", ".join(ob.name for ob in targets[:8]) + (f" and {len(targets) - 8} more" if len(targets) > 8 else "")
    text = f"{mode} views of {what} in {time.time() - started:.1f} s ({order}). Image: {rel(out)}"
    if see_through:
        text += f". Glass and lenses ({len(see_through)} objects) are left out of {mode} looks; use mode render, or glass: true, to see them"
    if mode.startswith("zebra"):
        text += ". Zebra: stripes must flow in smooth, evenly spaced curves; a wobble, kink or pinch is a surface defect."
    return {"ok": True, "text": text, "image": out}


# --- QA -------------------------------------------------------------------


def model_file(req):
    path = req.get("model") or STATE["file"]
    if not path:
        raise ValueError("no model file: pass file (for example model.blend) once; the session keeps it")
    STATE["file"] = path
    return abspath(path)


def act_save(req):
    path = model_file(req)
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    bpy.ops.wm.save_as_mainfile(filepath=path, compress=True)
    STATE["dirty"] = False
    autosave(force=True)
    text = f"Saved {rel(path)}."
    glb = req.get("glb")
    if glb:
        glb_path = abspath(glb)
        kwargs = dict(filepath=glb_path, export_format="GLB", use_visible=True, export_apply=True)
        properties = set(bpy.ops.export_scene.gltf.get_rna_type().properties.keys())
        bpy.ops.export_scene.gltf(**{key: value for key, value in kwargs.items() if key in properties})
        text += f" Exported {rel(glb_path)}."
    return {"ok": True, "text": text}


def overlay_sheet(out_dir):
    paths = [os.path.join(out_dir, f"{v}_overlay.png") for v in ("side", "front", "rear", "top")]
    paths = [p for p in paths if os.path.isfile(p)]
    if not paths:
        return None
    imgs = []
    for p in paths:
        a = load_rgba(p)
        h, w = a.shape[:2]
        scale = 380 / max(h, w)
        imgs.append(resize(a, int(w * scale), int(h * scale)))
    hmax = max(i.shape[0] for i in imgs)
    wsum = sum(i.shape[1] for i in imgs) + 8 * (len(imgs) - 1)
    sheet = np.zeros((hmax, wsum, 4), np.float32)
    sheet[..., 3] = 1
    sheet[..., :3] = 0.2
    x = 0
    for im in imgs:
        sheet[:im.shape[0], x:x + im.shape[1]] = im
        x += im.shape[1] + 8
    out = os.path.join(out_dir, "overlays.png")
    save_rgba(out, sheet)
    return out


def act_qa(req):
    path = model_file(req)
    act_save({})
    out_dir = abspath(req.get("out") or "qa")
    os.makedirs(out_dir, exist_ok=True)
    scripts = {"model": "atlas_blender_qa.py", "game": "atlas_game_qa.py", "print": "atlas_print_qa.py"}
    script = req.get("script") or "model"
    if script not in scripts:
        return {"ok": False, "text": f"unknown script {script!r}; use model, game or print"}
    qa = os.path.join(TOOLS, scripts[script])
    args = [bpy.app.binary_path, "--background", "--factory-startup", path, "--python", qa, "--"]
    extra = req.get("args") or []
    if isinstance(extra, str):
        import shlex

        extra = shlex.split(extra)
    if "--out" not in extra:
        extra += ["--out", out_dir]
    started = time.time()
    proc = subprocess.run(args + extra, cwd=ROOT, capture_output=True, text=True, timeout=int(req.get("timeout") or 900),
                          encoding="utf-8", errors="replace")
    lines = [ln for ln in proc.stdout.splitlines() if ln.startswith("ATLAS_MESH_QA ") or ln.startswith("ATLAS_REF_PROFILE")]
    if not lines:
        tail = "\n".join((proc.stdout + proc.stderr).splitlines()[-40:])
        return {"ok": False, "text": f"The QA script printed no report (exit {proc.returncode}):\n{tail}"}
    report_line = lines[-1]
    text = report_line
    try:
        report = json.loads(report_line.split(" ", 1)[1])
    except (IndexError, ValueError):
        report = None
    summary = ""
    if isinstance(report, dict) and "ok" in report:
        failed = report.get("failed") or []
        summary = (f"QA {'passed' if report['ok'] else 'failed'} in {time.time() - started:.0f} s on {rel(path)}"
                   + (": " + ", ".join(failed) if failed else "") + ".\n")
    sheet = overlay_sheet(out_dir)
    if sheet:
        summary += f"Silhouette overlays (side, front, rear, top; white both, red model only, cyan reference only): {rel(sheet)}\n"
    return {"ok": True, "text": summary + text, "image": sheet, "data": {"report": report}}


# --- Checkpoints ----------------------------------------------------------


def checkpoint_path(name):
    safe = "".join(ch if ch.isalnum() or ch in "-_" else "_" for ch in name) or "checkpoint"
    return os.path.join(LIVE, "checkpoints", safe + ".blend")


def act_checkpoint(req):
    name = req.get("name") or time.strftime("cp_%H%M%S")
    path = checkpoint_path(name)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    bpy.ops.wm.save_as_mainfile(filepath=path, copy=True, compress=True)
    with contextlib.suppress(OSError):
        jp = os.path.join(LIVE, "journal.py")
        if os.path.exists(jp):
            with open(jp, encoding="utf-8") as src, open(path[:-6] + ".journal.py", "w", encoding="utf-8") as dst:
                dst.write(src.read())
    names = sorted(f[:-6] for f in os.listdir(os.path.dirname(path)) if f.endswith(".blend"))
    return {"ok": True, "text": f"Checkpoint {name!r} saved. Checkpoints: {', '.join(names)}"}


def act_restore(req):
    name = req.get("name")
    if not name:
        folder = os.path.join(LIVE, "checkpoints")
        names = sorted(f[:-6] for f in os.listdir(folder) if f.endswith(".blend")) if os.path.isdir(folder) else []
        return {"ok": False, "text": "restore needs name; checkpoints: " + (", ".join(names) or "none")}
    path = checkpoint_path(name) if name != "autosave" else os.path.join(LIVE, "autosave.blend")
    if not os.path.isfile(path):
        return {"ok": False, "text": f"no checkpoint {name!r}"}
    bpy.ops.wm.open_mainfile(filepath=path)
    globals()["NS"] = fresh_namespace()
    journal_copy = path[:-6] + ".journal.py"
    if os.path.isfile(journal_copy):
        with open(journal_copy, encoding="utf-8") as src, open(os.path.join(LIVE, "journal.py"), "w", encoding="utf-8") as dst:
            dst.write(src.read())
    STATE["dirty"] = True
    objs = model_meshes()
    return {"ok": True, "text": f"Restored {name!r}: {len(objs)} model meshes. Python names from earlier execs are gone; look objects up by name.",
            "data": {"changed": True}}


# --- Stats ------------------------------------------------------------------


def act_stats(req):
    objs = resolve_objects(req.get("objects")) if req.get("objects") else [ob for ob in bpy.context.scene.objects]
    deps = bpy.context.evaluated_depsgraph_get()
    rows = []
    tris = 0
    for ob in objs:
        line = f"{ob.name}: {ob.type.lower()}"
        if ob.type == "MESH":
            ev = ob.evaluated_get(deps)
            me = ev.to_mesh()
            t = sum(len(p.vertices) - 2 for p in me.polygons)
            tris += t if not is_helper(ob) else 0
            ngons = sum(1 for p in me.polygons if len(p.vertices) > 4)
            ev.to_mesh_clear()
            d = ob.dimensions
            line += (f", {d.x:.3f}x{d.y:.3f}x{d.z:.3f} m at ({ob.location.x:.3f}, {ob.location.y:.3f}, {ob.location.z:.3f})"
                     f", cage {len(ob.data.vertices)} verts / {len(ob.data.polygons)} faces, final {t} tris")
            if ngons:
                line += f", {ngons} n-gons"
            if ob.modifiers:
                line += ", modifiers " + "+".join(f"{m.type.lower()}" for m in ob.modifiers)
            mats = [m.name for m in ob.data.materials if m]
            if mats:
                line += ", materials " + ", ".join(mats)
            if ob.parent:
                line += f", parent {ob.parent.name}"
        rows.append(line)
    lo, hi = world_bounds(model_meshes())
    size = hi - lo
    head = (f"{len(objs)} objects; model bounds {size[0]:.3f} x {size[1]:.3f} x {size[2]:.3f} m "
            f"(x {lo[0]:.3f}..{hi[0]:.3f}, y {lo[1]:.3f}..{hi[1]:.3f}, z {lo[2]:.3f}..{hi[2]:.3f}); {tris} model triangles; "
            f"file {STATE['file'] or 'not set'}{' (unsaved changes)' if STATE['dirty'] else ''}")
    return {"ok": True, "text": head + "\n" + clip("\n".join(rows))}


# --- Camera match and reference comparison -------------------------------


def photo_mask(path):
    rgba = load_rgba(path)[::-1]  # Row 0 at the top.
    alpha = rgba[..., 3]
    if alpha.min() < 0.5 and alpha.max() > 0.5:
        mask = alpha > 0.5
    else:
        rgb = rgba[..., :3]
        border = np.concatenate([rgb[0], rgb[-1], rgb[:, 0], rgb[:, -1]])
        bgc = np.median(border, axis=0)
        mask = np.linalg.norm(rgb - bgc, axis=2) > 0.12
    return fill(mask), rgba


def fill(mask):
    bg = np.zeros_like(mask)
    bg[0, :], bg[-1, :], bg[:, 0], bg[:, -1] = ~mask[0, :], ~mask[-1, :], ~mask[:, 0], ~mask[:, -1]
    for _ in range(4 * max(mask.shape)):
        grown = bg.copy()
        grown[1:, :] |= bg[:-1, :]
        grown[:-1, :] |= bg[1:, :]
        grown[:, 1:] |= bg[:, :-1]
        grown[:, :-1] |= bg[:, 1:]
        grown &= ~mask
        if np.array_equal(grown, bg):
            break
        bg = grown
    return ~bg


def bbox_norm(mask, canvas=200):
    """The outline cropped to its box and scaled to canvas pixels wide,
    bottom-aligned on a square canvas, so position and scale drop out."""
    ys, xs = np.nonzero(mask)
    if len(xs) == 0:
        return None
    crop = mask[ys.min():ys.max() + 1, xs.min():xs.max() + 1]
    h, w = crop.shape
    s = canvas / w
    nh = min(canvas * 2, max(1, int(round(h * s))))
    out = np.zeros((canvas * 2, canvas), bool)
    out[canvas * 2 - nh:] = resize(crop, canvas, nh)
    return out


def iou(a, b):
    u = np.logical_or(a, b).sum()
    return float(np.logical_and(a, b).sum() / u) if u else 0.0


def model_silhouette(cam, size):
    path = os.path.join(LIVE, "match_mask.png")
    sh = bpy.context.scene.display.shading
    saved = (sh.light, sh.color_type, sh.show_object_outline)
    try:
        sh.light, sh.color_type, sh.show_object_outline = "FLAT", "SINGLE", False
        render_one(path, cam, "clay", size, transparent=True)
    finally:
        sh.light, sh.color_type, sh.show_object_outline = saved
    return load_rgba(path)[::-1][..., 3] > 0.5


def place_orbit(cam, objects, az, el, lens, aspect):
    direction = (math.sin(math.radians(az)) * math.cos(math.radians(el)),
                 -math.cos(math.radians(az)) * math.cos(math.radians(el)),
                 math.sin(math.radians(el)))
    frame(cam, objects, direction, lens, aspect, margin=1.15)


def act_match(req):
    """Find the camera that sees the model as the reference photo does."""
    ref = abspath(req.get("ref") or "")
    if not os.path.isfile(ref):
        return {"ok": False, "text": f"match needs ref, an image file; {req.get('ref')!r} was not found"}
    mask, _ = photo_mask(ref)
    target = bbox_norm(mask)
    if target is None:
        return {"ok": False, "text": "could not separate the object from the background in the reference; cut it out (transparent PNG) first"}
    objects = model_meshes()
    ys, xs = np.nonzero(mask)
    aspect = (ys.max() - ys.min() + 1) / (xs.max() - xs.min() + 1)
    size = (128, max(64, int(128 * min(aspect * 1.3, 1.5))))
    cam = make_camera("atlas_match_cam")
    tried = 0
    started = time.time()

    def score(az, el, lens):
        nonlocal tried
        tried += 1
        place_orbit(cam, objects, az, el, lens, size[1] / size[0])
        m = bbox_norm(model_silhouette(cam, size))
        return iou(m, target) if m is not None else 0.0

    scene = bpy.context.scene
    r = scene.render
    saved = (r.use_simplify, r.simplify_subdivision, r.simplify_subdivision_render)
    try:
        # The outline does not need subdivision: render the cages for speed.
        r.use_simplify, r.simplify_subdivision, r.simplify_subdivision_render = True, 0, 0
        with only_shown(objects):
            hint = req.get("azimuth")
            azs = [float(hint) + d for d in range(-30, 31, 10)] if hint is not None else list(range(0, 360, 20))
            best = max(((score(az, el, 50), az, el, 50) for az in azs for el in (4, 14, 28)), key=lambda t: t[0])
            for step_az, step_el in ((8, 5), (3, 2), (1, 1)):
                _, az0, el0, lens0 = best
                for da, de in ((-step_az, 0), (step_az, 0), (0, -step_el), (0, step_el), (-step_az, -step_el), (step_az, step_el), (-step_az, step_el), (step_az, -step_el)):
                    s = score(az0 + da, max(-5, el0 + de), lens0)
                    if s > best[0]:
                        best = (s, az0 + da, max(-5, el0 + de), lens0)
            _, az0, el0, _ = best
            for ln in (28, 35, 85, 135):
                s = score(az0, el0, ln)
                if s > best[0]:
                    best = (s, az0, el0, ln)
    finally:
        drop_camera(cam)
        r.use_simplify, r.simplify_subdivision, r.simplify_subdivision_render = saved
    s, az, el, lens = best
    az %= 360
    stem = os.path.splitext(os.path.basename(ref))[0]
    matches_path = os.path.join(LIVE, "matches.json")
    matches = {}
    if os.path.isfile(matches_path):
        with contextlib.suppress(ValueError, OSError), open(matches_path, encoding="utf-8") as fh:
            matches = json.load(fh)
    matches[rel(ref)] = {"azimuth": az, "elevation": el, "lens": lens, "iou": round(s, 4)}
    with open(matches_path, "w", encoding="utf-8") as fh:
        json.dump(matches, fh, indent=2)
    result = act_compare({"ref": rel(ref), "mode": req.get("mode") or "solid"})
    result["text"] = (f"Best camera for {rel(ref)}: azimuth {az:.0f} deg, elevation {el:.0f} deg, lens {lens:.0f} mm; "
                      f"silhouette overlap {s:.3f} after {tried} renders in {time.time() - started:.0f} s. "
                      f"An overlap under 0.9 means the outline differs in this view or the photo was cut out badly.\n" + result["text"])
    return result


def act_compare(req):
    """Reference and model side by side from the matched camera, plus an
    outline overlay."""
    ref = abspath(req.get("ref") or "")
    if not os.path.isfile(ref):
        return {"ok": False, "text": f"compare needs ref, an image file; {req.get('ref')!r} was not found"}
    matches_path = os.path.join(LIVE, "matches.json")
    matches = {}
    if os.path.isfile(matches_path):
        with contextlib.suppress(ValueError, OSError), open(matches_path, encoding="utf-8") as fh:
            matches = json.load(fh)
    m = matches.get(rel(ref))
    if m is None:
        return act_match({"ref": rel(ref), "mode": req.get("mode")})
    mask, rgba = photo_mask(ref)
    ys, xs = np.nonzero(mask)
    pad = 0.06
    h0, w0 = mask.shape
    y1, y2 = max(0, int(ys.min() - pad * h0)), min(h0, int(ys.max() + pad * h0) + 1)
    x1, x2 = max(0, int(xs.min() - pad * w0)), min(w0, int(xs.max() + pad * w0) + 1)
    photo = rgba[y1:y2, x1:x2]
    if rgba[..., 3].min() < 0.5:
        photo = flatten(photo)
    cw = 640
    ch = int(cw * photo.shape[0] / photo.shape[1])
    ch = max(200, min(ch, 900))
    objects = model_meshes()
    cam = make_camera("atlas_compare_cam")
    path = os.path.join(LIVE, "compare_model.png")
    try:
        place_orbit(cam, objects, m["azimuth"], m["elevation"], m["lens"], ch / cw)
        mode = req.get("mode") or "solid"
        with shading_mode(mode, objects) as extra, only_shown(objects + list(extra)):
            render_one(path, cam, mode, (cw, ch), transparent=True)
        model_rgba = load_rgba(path)[::-1]
        model_mask = model_silhouette(cam, (cw, ch))
    finally:
        drop_camera(cam)
    # Crop the model render to its outline with the same margin as the photo.
    ys2, xs2 = np.nonzero(model_mask)
    if len(xs2) == 0:
        return {"ok": False, "text": "the model is not in view"}
    hh, ww = model_mask.shape
    my1, my2 = max(0, int(ys2.min() - pad * hh)), min(hh, int(ys2.max() + pad * hh) + 1)
    mx1, mx2 = max(0, int(xs2.min() - pad * ww)), min(ww, int(xs2.max() + pad * ww) + 1)
    model_img = flatten(model_rgba[my1:my2, mx1:mx2])
    a = bbox_norm(mask, 320)
    b = bbox_norm(model_mask, 320)
    over = np.zeros(a.shape + (4,), np.float32)
    over[..., 3] = 1
    over[a & b] = (1, 1, 1, 1)
    over[b & ~a] = (1, 0.15, 0.15, 1)
    over[a & ~b] = (0.1, 0.85, 0.95, 1)
    rows = np.nonzero((a | b).any(axis=1))[0]
    over = over[max(0, rows.min() - 8):rows.max() + 9] if len(rows) else over
    panels = [resize(photo, cw, ch), resize(model_img, cw, ch), resize(over, cw, ch)]
    sheet = grid([p[::-1] for p in panels], 3)
    stem = os.path.splitext(os.path.basename(ref))[0]
    out = os.path.join(LIVE, f"compare_{stem}.png")
    save_rgba(out, sheet)
    score = iou(a, b)
    text = (f"Compare {rel(ref)} (left: reference, middle: model at azimuth {m['azimuth']:.0f}, elevation {m['elevation']:.0f}, "
            f"lens {m['lens']:.0f} mm, right: outlines, white both, red model only, cyan reference only); overlap {score:.3f}. "
            f"Image: {rel(out)}. Name each identity feature from the brief that differs and where.")
    return {"ok": True, "text": text, "image": out}


# --- Server ---------------------------------------------------------------

ACTIONS = {"exec": act_exec, "look": act_look, "qa": act_qa, "save": act_save, "checkpoint": act_checkpoint,
           "restore": act_restore, "stats": act_stats, "match": act_match, "compare": act_compare}


def handle(req):
    if TOKEN and req.get("token") != TOKEN:
        return {"ok": False, "text": "bad token"}
    if req.get("model"):
        STATE["file"] = req["model"]
    action = req.get("action")
    if action == "ping":
        return {"ok": True, "text": f"Blender {bpy.app.version_string} ready; file {STATE['file'] or 'not set'}",
                "data": {"version": bpy.app.version_string, "file": STATE["file"], "dirty": STATE["dirty"]}}
    fn = ACTIONS.get(action)
    if fn is None:
        return {"ok": False, "text": f"unknown action {action!r}"}
    try:
        res = fn(req)
    except Exception as exc:
        res = {"ok": False, "text": f"{action} failed: {type(exc).__name__}: {exc}\n" + "".join(traceback.format_exc().splitlines(True)[-6:])}
    res.setdefault("data", {})
    res["data"]["dirty"] = STATE["dirty"]
    res["data"]["file"] = STATE["file"]
    return res


def recv_line(conn):
    buf = bytearray()
    while not buf.endswith(b"\n"):
        chunk = conn.recv(65536)
        if not chunk:
            break
        buf.extend(chunk)
        if len(buf) > 64 << 20:
            raise ValueError("request too large")
    return bytes(buf)


def parent_alive(pid):
    if pid <= 0:
        return True
    if sys.platform == "win32":
        import ctypes

        k32 = ctypes.windll.kernel32
        handle = k32.OpenProcess(0x00100000 | 0x1000, False, pid)  # SYNCHRONIZE | QUERY_LIMITED_INFORMATION
        if not handle:
            return False
        try:
            return k32.WaitForSingleObject(handle, 0) == 0x102  # WAIT_TIMEOUT: still running.
        finally:
            k32.CloseHandle(handle)
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    return True


def serve():
    srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    srv.bind(("127.0.0.1", ARGS.port))
    srv.listen(4)
    srv.settimeout(5.0)
    print(f"ATLAS_BLENDER_READY {ARGS.port} {bpy.app.version_string}", flush=True)
    last = time.time()
    while True:
        try:
            conn, _ = srv.accept()
        except socket.timeout:
            if not parent_alive(ARGS.parent) or time.time() - last > ARGS.idle:
                if STATE["dirty"]:
                    autosave(force=True)
                break
            continue
        last = time.time()
        conn.settimeout(None)
        with conn:
            try:
                req = json.loads(recv_line(conn).decode("utf-8"))
            except Exception as exc:
                conn.sendall((json.dumps({"ok": False, "text": f"bad request: {exc}"}) + "\n").encode())
                continue
            if req.get("action") == "quit" and (not TOKEN or req.get("token") == TOKEN):
                conn.sendall((json.dumps({"ok": True, "text": "bye"}) + "\n").encode())
                break
            res = handle(req)
            conn.sendall((json.dumps(res) + "\n").encode("utf-8"))
    srv.close()


serve()
