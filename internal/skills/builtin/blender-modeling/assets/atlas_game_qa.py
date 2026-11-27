"""Atlas game asset QA: the checks a game engine and a technical artist apply
to a real-time model.

    blender --background asset.blend --python atlas_game_qa.py -- \
        --tris 15000 --lods 2 --texture 2048 --texel 512 --out qa

Checks: triangle budget (LOD0), UVs present and inside 0-1, UV overlap,
texel density spread, n-gons, applied transforms, origin at the base,
material count, LOD chain and reduction, flipped normals. The last line is
ATLAS_MESH_QA {"atlas_mesh_qa": 1, "ok": ..., "failed": [...], ...}.
"""

import argparse
import json
import math
import os
import re
import sys

import bmesh
import bpy
import numpy as np


def parse_args():
    argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    p = argparse.ArgumentParser(prog="atlas_game_qa")
    p.add_argument("--tris", type=int, default=0, help="triangle budget for LOD0 (all objects together)")
    p.add_argument("--lods", type=int, default=0, help="LOD levels required after LOD0 (names end in _LOD1, _LOD2, ...)")
    p.add_argument("--lod-ratio", type=float, default=0.6, help="each LOD has at most this share of the previous one's triangles")
    p.add_argument("--texture", type=int, default=2048, help="texture size in pixels, for texel density")
    p.add_argument("--texel", type=float, default=0.0, help="target texel density in px per metre (0: only check the spread)")
    p.add_argument("--max-materials", type=int, default=4, help="materials per object")
    p.add_argument("--allow-ngons", action="store_true")
    p.add_argument("--allow-overlap", type=float, default=0.02, help="share of UV area that may overlap (mirrored or stacked UVs on purpose)")
    p.add_argument("--origin", default="base", choices=["base", "center", "any"], help="where each root object's origin belongs")
    p.add_argument("--ignore", default="", help="comma separated name parts to leave out")
    p.add_argument("--out", default="qa")
    return p.parse_args(argv)


ARGS = parse_args()
os.makedirs(ARGS.out, exist_ok=True)
FAILED, DETAILS, INFO = [], {}, {}
HELPERS = ("ground", "floor", "backdrop", "studio", "cyc", "cutter", "collider", "ucx_")


def fail(name, reason):
    if name not in FAILED:
        FAILED.append(name)
    DETAILS[name] = (DETAILS[name] + "; " if name in DETAILS else "") + reason


def helper(ob):
    n = ob.name.lower()
    extra = tuple(w.strip().lower() for w in ARGS.ignore.split(",") if w.strip())
    return any(w in n for w in HELPERS + extra)


LOD_RE = re.compile(r"^(.*?)[_.-]?LOD(\d+)$", re.IGNORECASE)
DEPS = bpy.context.evaluated_depsgraph_get()
OBJECTS = [ob for ob in bpy.context.scene.objects if ob.type == "MESH" and not helper(ob) and not ob.hide_render]


def lod_of(ob):
    m = LOD_RE.match(ob.name)
    return (m.group(1), int(m.group(2))) if m else (ob.name, 0)


def evaluated(ob):
    ev = ob.evaluated_get(DEPS)
    me = ev.to_mesh()
    return ev, me


def tri_count(ob):
    ev, me = evaluated(ob)
    n = sum(len(p.vertices) - 2 for p in me.polygons)
    ev.to_mesh_clear()
    return n


def check_budget():
    lod0 = [ob for ob in OBJECTS if lod_of(ob)[1] == 0]
    total = sum(tri_count(ob) for ob in lod0)
    INFO["triangles_lod0"] = total
    INFO["objects"] = len(OBJECTS)
    if ARGS.tris and total > ARGS.tris:
        heavy = sorted(((tri_count(ob), ob.name) for ob in lod0), reverse=True)[:5]
        fail("tri_budget", f"{total} triangles in LOD0, budget {ARGS.tris}; heaviest: " + ", ".join(f"{n} ({t})" for t, n in heavy)
             + "; lower subdivision levels, remove hidden faces, bake small detail into the normal map")


def tri_area(a, b, c):
    return 0.5 * np.linalg.norm(np.cross(b - a, c - a), axis=-1)


def uv_triangles(ob):
    ev, me = evaluated(ob)
    if not me.uv_layers:
        ev.to_mesh_clear()
        return None, None, None
    me.calc_loop_triangles()
    uv = me.uv_layers.active.data
    tris = me.loop_triangles
    n = len(tris)
    loops = np.empty(n * 3, np.int32)
    tris.foreach_get("loops", loops)
    verts = np.empty(n * 3, np.int32)
    tris.foreach_get("vertices", verts)
    uvs = np.empty(len(uv) * 2, np.float32)
    uv.foreach_get("uv", uvs)
    uvs = uvs.reshape(-1, 2)[loops].reshape(n, 3, 2)
    co = np.empty(len(me.vertices) * 3, np.float32)
    me.vertices.foreach_get("co", co)
    mw = np.array(ob.matrix_world)
    co = co.reshape(-1, 3) @ mw[:3, :3].T + mw[:3, 3]
    pos = co[verts].reshape(n, 3, 3)
    ev.to_mesh_clear()
    return uvs, pos, n


def raster_overlap(uvs, res=256):
    """Share of the covered UV area that more than one triangle covers."""
    grid = np.zeros((res, res), np.int16)
    for tri in uvs:
        p = tri * res
        x0, y0 = np.floor(p.min(axis=0)).astype(int)
        x1, y1 = np.ceil(p.max(axis=0)).astype(int)
        x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, res), min(y1, res)
        if x1 <= x0 or y1 <= y0:
            continue
        xs, ys = np.meshgrid(np.arange(x0, x1) + 0.5, np.arange(y0, y1) + 0.5)
        a, b, c = p
        d = (b[1] - c[1]) * (a[0] - c[0]) + (c[0] - b[0]) * (a[1] - c[1])
        if abs(d) < 1e-12:
            continue
        l1 = ((b[1] - c[1]) * (xs - c[0]) + (c[0] - b[0]) * (ys - c[1])) / d
        l2 = ((c[1] - a[1]) * (xs - c[0]) + (a[0] - c[0]) * (ys - c[1])) / d
        inside = (l1 >= 0) & (l2 >= 0) & (l1 + l2 <= 1)
        grid[y0:y1, x0:x1] += inside
    covered = (grid > 0).sum()
    return float((grid > 1).sum() / covered) if covered else 0.0, float(covered / res / res)


def check_uvs():
    densities = {}
    for ob in OBJECTS:
        uvs, pos, n = uv_triangles(ob)
        if uvs is None:
            fail("uv_present", f"{ob.name} has no UV map; unwrap it (Smart UV Project at 66 degrees, or seams on hard edges and Unwrap)")
            continue
        if n == 0:
            continue
        lo, hi = uvs.min(axis=(0, 1)), uvs.max(axis=(0, 1))
        if (lo < -0.001).any() or (hi > 1.001).any():
            fail("uv_bounds", f"{ob.name}: UVs reach {lo.round(2).tolist()}..{hi.round(2).tolist()}, outside 0-1; pack the islands into the square")
        area3 = tri_area(pos[:, 0], pos[:, 1], pos[:, 2])
        auv = 0.5 * np.abs((uvs[:, 1, 0] - uvs[:, 0, 0]) * (uvs[:, 2, 1] - uvs[:, 0, 1]) - (uvs[:, 2, 0] - uvs[:, 0, 0]) * (uvs[:, 1, 1] - uvs[:, 0, 1]))
        ok = area3 > 1e-10
        if ok.sum() == 0:
            continue
        dens = np.sqrt(auv[ok] / area3[ok]) * ARGS.texture  # Pixels per metre.
        w = area3[ok]
        mean = float(np.sum(dens * w) / w.sum())
        p10, p90 = np.percentile(dens, [10, 90])
        densities[ob.name] = round(mean)
        if p10 > 0 and p90 / p10 > 2.5:
            fail("uv_stretch", f"{ob.name}: texel density varies {p90 / p10:.1f}x between faces (10th-90th percentile); the UVs are stretched, re-unwrap with seams")
        if lod_of(ob)[1] == 0:
            overlap, used = raster_overlap(uvs)
            INFO.setdefault("uv_use", {})[ob.name] = round(used, 3)
            if overlap > ARGS.allow_overlap:
                fail("uv_overlap", f"{ob.name}: {overlap:.0%} of its UV area overlaps; a baked map would mix those faces")
            if used < 0.45:
                INFO.setdefault("uv_waste", []).append(f"{ob.name} uses {used:.0%} of the texture square")
    INFO["texel_density_px_per_m"] = densities
    if densities:
        vals = list(densities.values())
        if max(vals) / max(min(vals), 1) > 2.0:
            fail("texel_density", f"objects differ {max(vals) / max(min(vals), 1):.1f}x in texel density ({densities}); scale the UV islands to one density")
        if ARGS.texel:
            off = {k: v for k, v in densities.items() if abs(v - ARGS.texel) > 0.25 * ARGS.texel}
            if off:
                fail("texel_density", f"target {ARGS.texel:.0f} px/m; off by more than 25%: {off}")


def check_topology():
    for ob in OBJECTS:
        ev, me = evaluated(ob)
        ngons = sum(1 for p in me.polygons if len(p.vertices) > 4)
        bm = bmesh.new()
        bm.from_mesh(me)
        ev.to_mesh_clear()
        degenerate = sum(1 for f in bm.faces if f.calc_area() < 1e-9)
        closed = all(e.is_manifold for e in bm.edges) and len(bm.edges) > 0
        vol = bm.calc_volume(signed=True) if closed else None
        bm.free()
        if ngons and not ARGS.allow_ngons:
            fail("ngons", f"{ob.name}: {ngons} faces with more than 4 sides; triangulate or cut them into quads so the engine's triangulation is predictable")
        if degenerate:
            fail("degenerate_faces", f"{ob.name}: {degenerate} faces of zero area; merge by distance")
        if vol is not None and vol < 0:
            fail("normals", f"{ob.name}: normals point inwards (negative volume); recalculate them outside")


def check_transforms():
    for ob in OBJECTS:
        s = ob.scale
        if max(abs(s.x - 1), abs(s.y - 1), abs(s.z - 1)) > 1e-4 or max(abs(r) for r in ob.rotation_euler) > 1e-4:
            fail("transforms", f"{ob.name}: rotation {tuple(round(math.degrees(r), 1) for r in ob.rotation_euler)} deg, scale "
                 f"{tuple(round(v, 3) for v in s)}; apply rotation and scale so the engine imports it as modelled")
    if ARGS.origin == "any":
        return
    for ob in OBJECTS:
        if ob.parent is not None or lod_of(ob)[1] > 0:
            continue
        pts = [ob.matrix_world @ v.co for v in ob.data.vertices]
        if not pts:
            continue
        zmin = min(p.z for p in pts)
        cx = (min(p.x for p in pts) + max(p.x for p in pts)) / 2
        cy = (min(p.y for p in pts) + max(p.y for p in pts)) / 2
        size = max(max(p.x for p in pts) - min(p.x for p in pts), max(p.y for p in pts) - min(p.y for p in pts), max(p.z for p in pts) - zmin, 1e-6)
        o = ob.matrix_world.translation
        want_z = zmin if ARGS.origin == "base" else (zmin + max(p.z for p in pts)) / 2
        if abs(o.z - want_z) > 0.02 * size or math.hypot(o.x - cx, o.y - cy) > 0.05 * size:
            fail("origin", f"{ob.name}: origin at ({o.x:.3f}, {o.y:.3f}, {o.z:.3f}), the {ARGS.origin} is at ({cx:.3f}, {cy:.3f}, {want_z:.3f}); "
                 "set the origin there so the asset sits on the ground when placed")


def check_materials():
    for ob in OBJECTS:
        mats = [m for m in ob.data.materials if m]
        if len(mats) > ARGS.max_materials:
            fail("materials", f"{ob.name}: {len(mats)} materials (limit {ARGS.max_materials}); each is a draw call; merge them into one atlas")
        if not mats:
            fail("materials", f"{ob.name} has no material")


def check_lods():
    if not ARGS.lods:
        return
    groups = {}
    for ob in OBJECTS:
        base, level = lod_of(ob)
        groups.setdefault(base, {})[level] = ob
    roots = {b: g for b, g in groups.items() if 0 in g and len(g) > 1} or groups
    INFO["lods"] = {}
    for base, levels in roots.items():
        counts = {lv: tri_count(ob) for lv, ob in levels.items()}
        INFO["lods"][base] = counts
        missing = [lv for lv in range(1, ARGS.lods + 1) if lv not in counts]
        if missing:
            fail("lods", f"{base}: missing LOD{', LOD'.join(map(str, missing))} (name them {base}_LOD1 ...; Decimate the LOD0 copy)")
            continue
        for lv in range(1, ARGS.lods + 1):
            if counts[lv] > counts[lv - 1] * ARGS.lod_ratio:
                fail("lods", f"{base}_LOD{lv} has {counts[lv]} triangles, more than {ARGS.lod_ratio:.0%} of LOD{lv - 1} ({counts[lv - 1]})")


for check in (check_budget, check_uvs, check_topology, check_transforms, check_materials, check_lods):
    try:
        check()
    except Exception as exc:  # A broken check must show, not pass silently.
        fail(check.__name__, f"{type(exc).__name__}: {exc}")

report = {"atlas_mesh_qa": 1, "kind": "game", "ok": not FAILED, "failed": FAILED, "details": DETAILS, "info": INFO}
with open(os.path.join(ARGS.out, "report.json"), "w", encoding="utf-8") as fh:
    json.dump(report, fh, indent=2)
print("ATLAS_MESH_QA " + json.dumps(report))
