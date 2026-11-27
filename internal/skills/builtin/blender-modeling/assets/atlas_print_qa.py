"""Atlas 3D print QA: what a slicer and a print would reject.

    blender --background part.blend --python atlas_print_qa.py -- \
        --unit m --bed 220,220,250 --min-wall 1.2 --export part.stl --out qa

The model's units: --unit m (1 Blender unit is a metre, Atlas's default for
real objects) or mm. All results are in millimetres.

Checks: watertight (no open or non-manifold edges), outward normals, no
self-intersections, loose shells, wall thickness, overhangs that need
support, the build volume, small details below the nozzle. The last line is
ATLAS_MESH_QA {"atlas_mesh_qa": 1, "ok": ..., "failed": [...], ...}.
"""

import argparse
import json
import math
import os
import sys

import bmesh
import bpy
import numpy as np
from mathutils import Vector
from mathutils.bvhtree import BVHTree


def parse_args():
    argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    p = argparse.ArgumentParser(prog="atlas_print_qa")
    p.add_argument("--unit", default="m", choices=["m", "mm"], help="what one Blender unit is")
    p.add_argument("--bed", default="220,220,250", help="build volume X,Y,Z in mm")
    p.add_argument("--min-wall", type=float, default=1.2, help="thinnest wall in mm (FDM 0.4 mm nozzle: 1.2; resin: 0.6)")
    p.add_argument("--min-detail", type=float, default=0.4, help="smallest feature in mm (the nozzle or the resin pixel)")
    p.add_argument("--max-overhang", type=float, default=45.0, help="steepest unsupported overhang, degrees from vertical")
    p.add_argument("--supports", action="store_true", help="supports are allowed: overhangs are reported, not failed")
    p.add_argument("--samples", type=int, default=4000, help="surface points for the wall thickness")
    p.add_argument("--export", default="", help="write the printable mesh to this .stl or .3mf path when every check passes")
    p.add_argument("--ignore", default="", help="comma separated name parts to leave out")
    p.add_argument("--out", default="qa")
    return p.parse_args(argv)


ARGS = parse_args()
os.makedirs(ARGS.out, exist_ok=True)
MM = 1000.0 if ARGS.unit == "m" else 1.0
FAILED, DETAILS, INFO = [], {}, {}
HELPERS = ("ground", "floor", "backdrop", "studio", "cyc", "cutter", "support_preview")


def fail(name, reason):
    if name not in FAILED:
        FAILED.append(name)
    DETAILS[name] = (DETAILS[name] + "; " if name in DETAILS else "") + reason


def helper(ob):
    n = ob.name.lower()
    extra = tuple(w.strip().lower() for w in ARGS.ignore.split(",") if w.strip())
    return any(w in n for w in HELPERS + extra)


DEPS = bpy.context.evaluated_depsgraph_get()
OBJECTS = [ob for ob in bpy.context.scene.objects if ob.type == "MESH" and not helper(ob) and not ob.hide_render]


def world_bmesh(ob):
    ev = ob.evaluated_get(DEPS)
    me = ev.to_mesh()
    bm = bmesh.new()
    bm.from_mesh(me)
    ev.to_mesh_clear()
    bm.transform(ob.matrix_world)
    bm.normal_update()
    return bm


MESHES = {ob.name: world_bmesh(ob) for ob in OBJECTS}


def check_manifold():
    for name, bm in MESHES.items():
        open_edges = sum(1 for e in bm.edges if e.is_boundary)
        bad = sum(1 for e in bm.edges if not e.is_manifold and not e.is_boundary)
        if open_edges or bad:
            fail("watertight", f"{name}: {open_edges} open edges and {bad} non-manifold edges; a slicer needs a closed solid "
                 "(fill holes, merge by distance, remove inner faces; Solidify a single-sided surface)")
            continue
        vol = bm.calc_volume(signed=True)
        INFO.setdefault("volume_cm3", {})[name] = round(abs(vol) * MM ** 3 / 1000, 2)
        if vol < 0:
            fail("normals", f"{name}: the solid is inside out (negative volume); recalculate normals outside")


def check_intersections():
    for name, bm in MESHES.items():
        if len(bm.faces) > 300000:
            INFO.setdefault("skipped", []).append(f"self-intersection of {name}: too many faces")
            continue
        tree = BVHTree.FromBMesh(bm)
        pairs = tree.overlap(tree)
        bm.faces.ensure_lookup_table()
        hits = 0
        for a, b in pairs:
            if a >= b:
                continue
            fa, fb = bm.faces[a], bm.faces[b]
            if set(fa.verts) & set(fb.verts):
                continue
            hits += 1
        if hits:
            fail("self_intersection", f"{name}: {hits} pairs of faces cross each other; union overlapping parts (Boolean UNION) into one solid")
    # Shells: separate solids in one print are fine when they rest on the
    # bed or on another supported solid; one in the air cannot print. A
    # shell with negative volume is a void inside a solid.
    shells = []
    for name, bm in MESHES.items():
        bm.verts.ensure_lookup_table()
        seen = set()
        for v in bm.verts:
            if v.index in seen:
                continue
            stack, verts = [v], []
            seen.add(v.index)
            while stack:
                cur = stack.pop()
                verts.append(cur)
                for e in cur.link_edges:
                    o = e.other_vert(cur)
                    if o.index not in seen:
                        seen.add(o.index)
                        stack.append(o)
            faces = {f for vv in verts for f in vv.link_faces}
            vol = 0.0
            for f in faces:
                co = [x.co for x in f.verts]
                for i in range(1, len(co) - 1):
                    vol += co[0].dot(co[i].cross(co[i + 1])) / 6
            pts = np.array([x.co[:] for x in verts])
            shells.append({"name": name, "lo": pts.min(axis=0), "hi": pts.max(axis=0), "vol": vol})
    solids = [sh for sh in shells if sh["vol"] >= 0]
    voids = [sh for sh in shells if sh["vol"] < 0]
    INFO["shells"] = len(solids)
    if voids:
        INFO["voids"] = (f"{len(voids)} closed internal void(s); fine for FDM, but resin prints need a drain hole "
                         "(a 2-3 mm hole from each void to the outside)")
    zmin = min((sh["lo"][2] for sh in solids), default=0.0)
    tol = 0.1 / MM
    supported = [sh for sh in solids if sh["lo"][2] - zmin <= 0.2 / MM]
    rest = [sh for sh in solids if sh not in supported]
    grew = True
    while grew and rest:
        grew = False
        for sh in list(rest):
            if any((sh["lo"] <= o["hi"] + tol).all() and (o["lo"] <= sh["hi"] + tol).all() for o in supported):
                supported.append(sh)
                rest.remove(sh)
                grew = True
    if rest and not ARGS.supports:
        names = sorted({sh["name"] for sh in rest})
        fail("floating_shells", f"{len(rest)} solid(s) in {', '.join(names)} neither rest on the bed nor touch another part; "
             "join them to the body (Boolean UNION) or allow supports")


def check_size():
    lo = np.array([np.inf] * 3)
    hi = -lo
    for bm in MESHES.values():
        co = np.array([v.co[:] for v in bm.verts])
        if len(co):
            lo, hi = np.minimum(lo, co.min(axis=0)), np.maximum(hi, co.max(axis=0))
    size = (hi - lo) * MM
    bed = [float(x) for x in ARGS.bed.split(",")]
    INFO["size_mm"] = [round(float(x), 2) for x in size]
    INFO["lowest_z_mm"] = round(float(lo[2] * MM), 3)
    if any(s > b for s, b in zip(sorted(size[:2]) + [size[2]], sorted(bed[:2]) + [bed[2]])):
        fail("build_volume", f"the part is {size.round(1).tolist()} mm, the bed {bed} mm; scale it, or split it into parts with pins")
    if abs(lo[2] * MM) > 0.05:
        fail("on_bed", f"the lowest point is at z = {lo[2] * MM:.2f} mm; move the part so it rests on z = 0")
    if max(size) < 2:
        fail("units", f"the part is only {max(size):.2f} mm; check --unit (the model may be in millimetres already)")


def check_walls():
    """Thickness at sampled surface points: a ray from just inside the
    surface along the inward normal to the opposite side."""
    thin_total, samples, worst = 0, 0, []
    for name, bm in MESHES.items():
        if not bm.faces:
            continue
        tree = BVHTree.FromBMesh(bm)
        bm.faces.ensure_lookup_table()
        areas = np.array([f.calc_area() for f in bm.faces])
        if areas.sum() <= 0:
            continue
        rng = np.random.default_rng(7)
        idx = rng.choice(len(areas), size=min(ARGS.samples, len(areas) * 4), p=areas / areas.sum())
        thick = []
        for i in idx:
            f = bm.faces[int(i)]
            n = f.normal
            p = f.calc_center_median() - n * (0.001 / MM)
            loc, nor, _, dist = tree.ray_cast(p, -n)
            if loc is None:
                continue
            if nor.dot(n) < 0:  # The back side of the same wall.
                thick.append((dist + 0.001 / MM) * MM)
        if not thick:
            continue
        t = np.array(thick)
        thin = int((t < ARGS.min_wall).sum())
        thin_total += thin
        samples += len(t)
        INFO.setdefault("wall_mm", {})[name] = {"min": round(float(t.min()), 2), "p5": round(float(np.percentile(t, 5)), 2), "median": round(float(np.median(t)), 2)}
        if thin:
            worst.append(f"{name}: {thin} of {len(t)} samples under {ARGS.min_wall} mm (thinnest {t.min():.2f} mm)")
    if worst and thin_total > max(3, 0.01 * samples):
        fail("wall_thickness", "; ".join(worst) + "; thicken those walls (Solidify, or offset the inner surface) or they will break or not print")


def check_overhangs():
    limit = math.cos(math.radians(90 - ARGS.max_overhang))
    zmin = min((min(v.co.z for v in bm.verts) for bm in MESHES.values() if bm.verts), default=0.0)
    over, total = 0.0, 0.0
    for bm in MESHES.values():
        for f in bm.faces:
            a = f.calc_area()
            total += a
            if f.normal.z < -limit and f.calc_center_median().z - zmin > 0.3 / MM:
                over += a
    share = over / total if total else 0.0
    INFO["overhang_area_share"] = round(share, 3)
    INFO["overhang_area_cm2"] = round(over * MM * MM / 100, 2)
    if share > 0.03:
        msg = (f"{share:.0%} of the surface overhangs more than {ARGS.max_overhang:.0f} degrees; turn the part so the large flat face is on the bed, "
               "add 45-degree chamfers under ledges, or split it")
        if ARGS.supports:
            INFO["overhangs"] = msg + " (supports allowed)"
        else:
            fail("overhangs", msg)


def check_details():
    small = []
    for name, bm in MESHES.items():
        short = [e.calc_length() * MM for e in bm.edges if e.calc_length() * MM < ARGS.min_detail * 0.25]
        if len(short) > 0.02 * max(1, len(bm.edges)):
            small.append(f"{name}: {len(short)} edges under {ARGS.min_detail * 0.25:.2f} mm")
    if small:
        INFO["tiny_detail"] = small


def export():
    if not ARGS.export or FAILED:
        return
    path = os.path.abspath(ARGS.export)
    for ob in bpy.context.scene.objects:
        ob.select_set(ob in OBJECTS)
    scale = 1000.0 if ARGS.unit == "m" else 1.0
    if path.lower().endswith(".stl"):
        try:
            bpy.ops.wm.stl_export(filepath=path, export_selected_objects=True, global_scale=scale, apply_modifiers=True)
        except AttributeError:
            bpy.ops.export_mesh.stl(filepath=path, use_selection=True, global_scale=scale)
    else:
        fail("export", "only .stl export is built in; save a .stl and convert in the slicer")
        return
    INFO["exported"] = path


for check in (check_manifold, check_intersections, check_size, check_walls, check_overhangs, check_details, export):
    try:
        check()
    except Exception as exc:  # A broken check must show, not pass silently.
        fail(check.__name__, f"{type(exc).__name__}: {exc}")

for bm in MESHES.values():
    bm.free()

report = {"atlas_mesh_qa": 1, "kind": "print", "ok": not FAILED, "failed": FAILED, "details": DETAILS, "info": INFO}
with open(os.path.join(ARGS.out, "report.json"), "w", encoding="utf-8") as fh:
    json.dump(report, fh, indent=2)
print("ATLAS_MESH_QA " + json.dumps(report))
