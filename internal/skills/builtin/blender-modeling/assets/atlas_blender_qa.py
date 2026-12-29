"""Atlas Blender QA: silhouette match against references and mesh defects.

Run on a saved model, in the background:

    blender --background model.blend --python atlas_blender_qa.py -- \
        --refs refs --dims 4.963,1.966,1.379 --out qa

Reference images live in --refs as side.png, front.png, rear.png and
top.png (any of them; jpg also works). Each is a picture of the real object
seen straight from that side: a blueprint, an orthographic drawing or a
photo cut out against a plain background. The model is rendered as a
silhouette from the same side and both outlines are compared.

Axes: Z is up and the front of the object faces -Y (pass --front +Y, -X or
+X otherwise). "side" looks along X at the object, "front" looks at its
front, "top" looks down.

The last line printed is the report, one JSON object:

    ATLAS_MESH_QA {"atlas_mesh_qa": 1, "ok": true, "failed": [], "details": {...}}

Every check that fails is named in "failed" with a reason in "details";
silhouette checks also write qa/<view>_overlay.png (white: both, red: only
the model, cyan: only the reference) and list where the outlines differ.
"""

import argparse
import json
import math
import os
import sys

import bmesh
import bpy
import numpy as np
from mathutils import Matrix, Vector
from mathutils.bvhtree import BVHTree

MASK = 512  # Silhouette render size in pixels (long side).
CANVAS = 400  # Width the outlines are scaled to before they are compared.
# Name parts of studio helpers. Not "light": headlights and tail lights are
# part of the model; studio lights are light objects, not meshes.
HELPER_WORDS = ("ground", "floor", "backdrop", "studio", "cyc", "shadow_catcher", "reflector", "softbox", "light_panel", "lightpanel", "cutter")


def parse_args():
    argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    p = argparse.ArgumentParser(prog="atlas_blender_qa")
    p.add_argument("--refs", default="refs", help="folder with side/front/rear/top reference images")
    p.add_argument("--dims", default="", help="target length,width,height in metres")
    p.add_argument("--dims-tol", type=float, default=0.015, help="allowed relative size error")
    p.add_argument("--front", default="-Y", choices=["-Y", "+Y", "-X", "+X"])
    p.add_argument("--ground", type=float, default=0.0)
    p.add_argument("--min-iou", type=float, default=0.95, help="silhouette overlap needed per view")
    p.add_argument("--max-dev", type=float, default=0.006,
                   help="largest outline difference allowed in any tenth of a view, as a fraction of the object's length")
    p.add_argument("--fair-tol", type=float, default=0.05,
                   help="share of the body surface allowed to be dented or wavy")
    p.add_argument("--body", default="",
                   help="comma separated name parts of the objects or materials that are the main surface (default: paint and body)")
    p.add_argument("--no-images", action="store_true", help="skip the zebra and dent map renders")
    p.add_argument("--require-ref", action="store_true", help="fail when no reference image is found")
    p.add_argument("--ignore", default="", help="comma separated name parts of helper objects to leave out")
    p.add_argument("--out", default="qa")
    p.add_argument("--trace", action="store_true",
                   help="measure the reference outlines in metres (needs --dims) instead of checking a model")
    p.add_argument("--ref-front", default="left", choices=["left", "right"],
                   help="side of the side and top reference images the front of the object is on")
    p.add_argument("--stations", type=int, default=41, help="measurement stations along the length for --trace")
    return p.parse_args(argv)


ARGS = parse_args()
os.makedirs(ARGS.out, exist_ok=True)
FAILED = []
DETAILS = {}
INFO = {}


def fail(name, reason):
    if name not in FAILED:
        FAILED.append(name)
    DETAILS[name] = reason


# --- Model objects -------------------------------------------------------


def is_helper(ob):
    name = ob.name.lower()
    extra = tuple(w.strip().lower() for w in ARGS.ignore.split(",") if w.strip())
    return any(w in name for w in HELPER_WORDS + extra)


def model_objects():
    out = []
    for ob in bpy.context.scene.objects:
        if ob.type not in {"MESH", "CURVE", "SURFACE", "FONT", "META"}:
            continue
        if ob.hide_render or not ob.visible_get() or is_helper(ob):
            continue
        out.append(ob)
    return out


DEPS = bpy.context.evaluated_depsgraph_get()
OBJECTS = model_objects()
MESHES = {}  # name -> (world vertices np array, bmesh)
MATERIALS = {}  # name -> material names by slot
for ob in OBJECTS:
    ev = ob.evaluated_get(DEPS)
    try:
        me = ev.to_mesh()
    except RuntimeError:
        continue
    if me is None or len(me.vertices) == 0:
        ev.to_mesh_clear()
        continue
    bm = bmesh.new()
    bm.from_mesh(me)
    bm.transform(ob.matrix_world)
    bm.normal_update()
    ev.to_mesh_clear()
    co = np.array([v.co[:] for v in bm.verts], dtype=np.float64)
    MESHES[ob.name] = (co, bm)
    MATERIALS[ob.name] = [(slot.material.name if slot.material else "") for slot in ob.material_slots]

if not MESHES:
    fail("model_present", "no visible mesh objects besides studio helpers")

ALL = np.concatenate([c for c, _ in MESHES.values()]) if MESHES else np.zeros((1, 3))
LO, HI = ALL.min(axis=0), ALL.max(axis=0)
SIZE = HI - LO
INFO["bounds"] = {"min": [round(x, 4) for x in LO], "max": [round(x, 4) for x in HI]}
INFO["objects"] = len(MESHES)
INFO["faces"] = int(sum(len(bm.faces) for _, bm in MESHES.values()))

# Length runs along the front axis, width across it.
LEN_AXIS = 1 if ARGS.front[1] == "Y" else 0
WID_AXIS = 1 - LEN_AXIS
FRONT_SIGN = -1 if ARGS.front[0] == "-" else 1


# --- Size ----------------------------------------------------------------


def check_dims():
    if not ARGS.dims:
        return
    want = [float(x) for x in ARGS.dims.split(",")]
    skip = ("mirror", "ayna", "antenna", "anten")
    body = [c for n, (c, _) in MESHES.items() if not any(w in n.lower() for w in skip)]
    pts = np.concatenate(body) if body else ALL
    span = pts.max(axis=0) - pts.min(axis=0)
    got = [span[LEN_AXIS], span[WID_AXIS], span[2]]
    INFO["dims"] = {"want": want, "got": [round(x, 4) for x in got]}
    bad = []
    for label, w, g in zip(("length", "width", "height"), want, got):
        if w > 0 and abs(g - w) / w > ARGS.dims_tol:
            bad.append(f"{label} {g:.3f} m, want {w:.3f} m")
    if bad:
        fail("dimensions", "; ".join(bad) + " (objects named mirror or antenna are left out)")


# --- Mesh defects --------------------------------------------------------


def check_topology():
    flipped, degenerate, flat_big, harsh = [], [], [], []
    for name, (_, bm) in MESHES.items():
        bad_wind = 0
        for e in bm.edges:
            if len(e.link_loops) == 2 and e.link_loops[0].vert == e.link_loops[1].vert:
                bad_wind += 1
        if bad_wind:
            flipped.append(f"{name} ({bad_wind} edges)")
        tiny = sum(1 for f in bm.faces if f.calc_area() < 1e-10)
        if tiny > max(2, len(bm.faces) * 0.001):
            degenerate.append(f"{name} ({tiny} faces)")
        if len(bm.faces) >= 400:
            smooth = sum(1 for f in bm.faces if f.smooth)
            if smooth < len(bm.faces) * 0.5:
                flat_big.append(name)
            else:
                creases = 0
                for e in bm.edges:
                    if not e.smooth or len(e.link_faces) != 2:
                        continue
                    a, b = e.link_faces
                    if a.smooth and b.smooth and a.normal.angle(b.normal, 0) > math.radians(60):
                        creases += 1
                if creases > max(8, len(bm.edges) * 0.01):
                    harsh.append(f"{name} ({creases} edges)")
        # A closed shell with negative volume is turned inside out.
        if bm.edges and all(len(e.link_faces) == 2 for e in bm.edges) and not bad_wind:
            vol = bm.calc_volume(signed=True)
            if vol < -1e-9:
                flipped.append(f"{name} (whole shell inside out)")
    if flipped:
        fail("normals_consistent", "faces wound against their neighbours, shading and backface culling break: " + ", ".join(flipped[:12]))
    if degenerate:
        fail("no_degenerate_faces", "zero-area faces: " + ", ".join(degenerate[:12]))
    if flat_big:
        fail("smooth_shading", "dense meshes shaded flat, every polygon shows: " + ", ".join(flat_big[:12]))
    if harsh:
        fail("clean_shading", "smooth-shaded edges with over 60 degrees between faces, shading pinches and streaks; mark them sharp, bevel them or fix the topology: " + ", ".join(harsh[:12]))


# --- Placement -----------------------------------------------------------


def check_placement():
    if not MESHES:
        return
    trees = {}
    boxes = {}
    for name, (co, bm) in MESHES.items():
        trees[name] = BVHTree.FromBMesh(bm)
        boxes[name] = (co.min(axis=0), co.max(axis=0))
    tol = max(0.002, float(SIZE.max()) * 0.002)
    below, floating, fights = [], [], []
    for name, (co, bm) in MESHES.items():
        lo, hi = boxes[name]
        if lo[2] < ARGS.ground - 0.003:
            below.append(f"{name} ({(ARGS.ground - lo[2]) * 1000:.0f} mm)")
        if lo[2] <= ARGS.ground + tol:
            continue  # Touches the ground.
        step = max(1, len(co) // 400)
        sample = co[::step]
        touching = False
        for other, tree in trees.items():
            if other == name:
                continue
            olo, ohi = boxes[other]
            if np.any(lo > ohi + tol) or np.any(hi < olo - tol):
                continue
            for p in sample:
                hit = tree.find_nearest(Vector(p), tol)
                if hit[0] is not None:
                    touching = True
                    break
            if touching:
                break
        if not touching:
            floating.append(name)
    # Coplanar faces of two objects at the same place flicker (z-fighting).
    names = list(MESHES)
    for i, a in enumerate(names):
        alo, ahi = boxes[a]
        bm_a = MESHES[a][1]
        faces = bm_a.faces
        step = max(1, len(faces) // 600)
        centers = [(f.calc_center_median(), f.normal.copy(), f.calc_area()) for f in list(faces)[::step]]
        for b in names[i + 1:]:
            blo, bhi = boxes[b]
            if np.any(alo > bhi) or np.any(ahi < blo):
                continue
            count = 0
            for c, n, area in centers:
                if area < 1e-8:
                    continue
                loc, nb, _, dist = trees[b].find_nearest(c, 0.0002)
                if loc is not None and abs(n.dot(nb)) > 0.999:
                    count += 1
            if count >= 3:
                fights.append(f"{a} / {b} ({count} faces)")
    if below:
        fail("above_ground", "parts below the ground plane: " + ", ".join(below[:12]))
    if floating:
        fail("no_floating_parts", "parts touching neither the ground nor another part: " + ", ".join(floating[:12]))
    if fights:
        fail("no_z_fighting", "coplanar overlapping faces that flicker; offset one by a millimetre or delete it: " + ", ".join(fights[:12]))


def check_wheels():
    words = ("tire", "tyre", "wheel", "lastik")
    wheels = [n for n in MESHES if any(w in n.lower() for w in words)]
    if not wheels:
        return
    off = []
    for n in wheels:
        lo = MESHES[n][0].min(axis=0)[2]
        if lo > ARGS.ground + 0.01:
            off.append(f"{n} ({(lo - ARGS.ground) * 1000:.0f} mm up)")
    lowest = min(MESHES[n][0].min(axis=0)[2] for n in wheels)
    if lowest > ARGS.ground + 0.01 and off:
        fail("wheels_on_ground", "no tyre reaches the ground: " + ", ".join(off[:8]))


# --- Surface quality -----------------------------------------------------

BODY_WORDS = ("paint", "body", "boya", "kaporta", "govde", "shell")
NOT_BODY_WORDS = ("tire", "tyre", "wheel", "rim", "lastik", "jant", "brake", "caliper", "interior", "seat", "dash",
                  "steering", "cabin", "glass", "window", "windshield", "windscreen", "light", "lamp", "lens", "led",
                  "mirror", "ayna", "grille", "plate", "gap", "well", "trim")
LIGHT_WORDS = ("light", "lamp", "lens", "led", "drl", "indicator", "far", "stop")
GLASS_WORDS = ("glass", "window", "windshield", "windscreen", "cam", "glas")
FRAME_WORDS = ("trim", "frame", "surround", "seal", "chrome", "bezel", "pillar")


def name_has(name, words):
    """Whole-token match for short words (far, cam, led), substring
    otherwise; names split on non-letters and camelCase."""
    import re
    low = name.lower()
    tokens = set(re.findall(r"[a-z]+", re.sub(r"([a-z])([A-Z])", r"\1 \2", name).lower()))
    return any((w in tokens) if len(w) <= 4 else (w in low) for w in words)


def body_faces():
    """{object name: [faces]} of the main surface: faces with a paint or
    body material, or every face of an object named body. Small pieces
    (handles, mirror caps) are left out; their curvature is not a body's."""
    words = tuple(w.strip().lower() for w in ARGS.body.split(",") if w.strip()) or BODY_WORDS
    picked = {}
    for name, (_, bm) in MESHES.items():
        if not ARGS.body and name_has(name, NOT_BODY_WORDS) and not name_has(name, ("body",)):
            continue
        mats = MATERIALS.get(name, [])
        whole = any(w in name.lower() for w in words)
        faces = [f for f in bm.faces if whole or (f.material_index < len(mats) and any(w in mats[f.material_index].lower() for w in words))]
        if faces:
            picked[name] = faces
    if not picked and MESHES:
        name = max((n for n in MESHES if not name_has(n, NOT_BODY_WORDS)), default=None,
                   key=lambda n: sum(f.calc_area() for f in MESHES[n][1].faces))
        if name:
            picked[name] = list(MESHES[name][1].faces)
    if picked:
        area = {n: sum(f.calc_area() for f in fs) for n, fs in picked.items()}
        top = max(area.values())
        picked = {n: fs for n, fs in picked.items() if area[n] >= 0.1 * top}
    return picked


BODY = {}  # Filled by check_surfaces: object name -> faces of the main surface.


def place_label(p):
    """Where a point is on the object, in words: share of the length from
    the front, height band and side."""
    along = (p[LEN_AXIS] - LO[LEN_AXIS]) / max(SIZE[LEN_AXIS], 1e-9)
    if FRONT_SIGN > 0:
        along = 1 - along
    tenth = min(9, int(along * 10))
    up = (p[2] - LO[2]) / max(SIZE[2], 1e-9)
    height = "lower" if up < 0.4 else "middle" if up < 0.7 else "upper"
    across = p[WID_AXIS] - (LO[WID_AXIS] + HI[WID_AXIS]) / 2
    side = "centre" if abs(across) < SIZE[WID_AXIS] * 0.15 else ("+" if across > 0 else "-") + "XY"[WID_AXIS] + " side"
    return f"{tenth * 10}-{tenth * 10 + 10}% from the front, {height}, {side}"


def patch_residual(p0, n0, t1, t2, radius):
    """RMS distance of the main surface around p0 from a cubic patch fitted
    to it within radius, and the patch's strongest curvature (1/m). None
    at an edge or a narrow strip, where no patch fits."""
    P, N, kd = SURFACE["P"], SURFACE["N"], SURFACE["kd"]
    idx = np.array([j for _, j, _ in kd.find_range(p0, radius)])
    if len(idx) < 25:
        return None
    idx = idx[N[idx] @ n0 > math.cos(math.radians(40))]
    if len(idx) < 25:
        return None
    d = P[idx] - p0
    x, y, z = d @ t1, d @ t2, d @ n0
    if np.ptp(x) < radius or np.ptp(y) < radius:
        return None
    A = np.stack([np.ones_like(x), x, y, x * x, x * y, y * y, x ** 3, x * x * y, x * y * y, y ** 3], 1)
    c, *_ = np.linalg.lstsq(A, z, rcond=None)
    r = z - A @ c
    curve = float(np.abs(np.linalg.eigvalsh(np.array([[2 * c[3], c[4]], [c[4], 2 * c[5]]]))).max())
    return float(np.sqrt(np.mean(r * r))), curve


def check_surfaces():
    """Fairness of the main surface: at points spread over it, fit a smooth
    cubic patch to the surface within a radius of 1.6% of the length and
    measure how far the mesh leaves it. A fair surface (what reflections
    need) stays within a tenth of a millimetre per metre of length; dents,
    waves, bumps and lofting kinks do not. Hard edges are skipped: only
    neighbours facing within 40 degrees of the point take part."""
    from mathutils.kdtree import KDTree
    BODY.clear()
    BODY.update(body_faces())
    if not BODY:
        INFO["surface"] = "no main surface found (no paint or body material, no object named body); pass --body"
        return
    length = float(SIZE.max())
    radius = 0.016 * length
    tol = 1e-4 * length
    verts = {}
    for faces in BODY.values():
        for f in faces:
            for v in f.verts:
                verts[v] = True
    vs = list(verts)
    P = np.array([v.co[:] for v in vs])
    N = np.array([v.normal[:] for v in vs])
    kd = KDTree(len(P))
    for i, p in enumerate(P):
        kd.insert(p, i)
    kd.balance()
    SURFACE["P"], SURFACE["N"], SURFACE["kd"] = P, N, kd
    # One point per cell of a grid, so the share is a share of the area and
    # densely meshed spots (poles, small fillets) do not outvote the rest.
    cell = radius * 0.5
    _, first = np.unique(np.floor(P / cell).astype(np.int64), axis=0, return_index=True)
    pts, res = [], []
    for i in first:
        p0, n0 = P[i], N[i]
        if not np.isfinite(n0).all() or np.linalg.norm(n0) < 0.5:
            continue
        if n0[2] < -0.6:
            continue  # The underside is not seen.
        a = np.array([1.0, 0, 0]) if abs(n0[0]) < 0.9 else np.array([0, 1.0, 0])
        t1 = np.cross(n0, a)
        t1 /= np.linalg.norm(t1)
        t2 = np.cross(n0, t1)
        r = patch_residual(p0, n0, t1, t2, radius)
        if r is None:
            continue
        rms, curve = r
        # A tightly curved spot (a nose, a fillet) is fitted over a smaller
        # patch: its shape changes faster than a cubic follows, which is
        # design, not a dent.
        if curve * radius > 0.35:
            small = patch_residual(p0, n0, t1, t2, max(radius / 4, 0.35 / curve))
            if small is not None:
                rms = small[0]
        pts.append(p0)
        res.append(rms)
    if len(res) < 50:
        INFO["surface"] = f"too few measurable points on the main surface ({len(res)})"
        return
    res = np.array(res)
    pts = np.array(pts)
    bad = res > tol
    share = float(bad.mean())
    INFO["surface"] = {
        "objects": sorted(BODY), "points": len(res), "dented_share": round(share, 3),
        "tolerance_mm": round(tol * 1000, 2), "worst_mm": round(float(res.max()) * 1000, 2),
        "p90_mm": round(float(np.percentile(res, 90)) * 1000, 2),
    }
    SURFACE["points"], SURFACE["residual"], SURFACE["tol"] = pts, res, tol
    if share > ARGS.fair_tol:
        spots = {}
        for p, r in zip(pts[bad], res[bad]):
            label = place_label(p)
            n, worst = spots.get(label, (0, 0.0))
            spots[label] = (n + 1, max(worst, r))
        top = sorted(spots.items(), key=lambda kv: -kv[1][0])[:5]
        where = "; ".join(f"{label} ({n} spots, up to {w * 1000:.1f} mm)" for label, (n, w) in top)
        fail("surface_fair", f"{share * 100:.0f}% of the main surface ({', '.join(sorted(BODY))}) is dented or wavy "
             f"(over {tol * 1000:.2f} mm off a smooth patch {radius * 100:.0f} cm across; allowed {ARGS.fair_tol * 100:.0f}%). "
             f"Worst: {where}. Open {os.path.abspath(os.path.join(ARGS.out, 'dents_front34.png'))} (red is dented) and the zebra images: "
             "stripes must run in smooth, even curves. Smooth the profiles the surface is built from, use fewer and evenly "
             "spaced control sections, and do not snap or push single vertices; then subdivide")


SURFACE = {}


def check_parts():
    """Lights and glass must be set into the body, not laid on it. From
    points on a part's outer surface, look straight into the body: a body
    skin within 0.6% of the length (3 cm on a car) behind most of
    the part means there is no opening or
    housing behind it, a sticker on the paint (and a source of flicker and
    bright seams at its edge). A body skin in front of the part means it
    is hidden inside the body. A light lens that is flat while the body
    under it is curved is a flat plate, not a shaped lens."""
    if not BODY:
        return
    trees = {n: BVHTree.FromBMesh(MESHES[n][1]) for n in BODY}
    length = float(SIZE.max())
    reach = 0.01 * length
    depth = 0.006 * length  # 3 cm on a 5 m car: shallower than any lamp housing.
    stuck, buried, flat = [], [], []
    detail = {}
    for name, (_, bm) in MESHES.items():
        if name in BODY:
            continue
        if name_has(name, FRAME_WORDS):
            continue
        kind = "light" if name_has(name, LIGHT_WORDS) else "glass" if name_has(name, GLASS_WORDS) else None
        if not kind:
            continue
        faces = [f for f in bm.faces if f.calc_area() > 1e-8]
        step = max(1, len(faces) // 300)
        outer, covered, hidden, normals, body_normals = 0, 0, 0, [], []
        for f in faces[::step]:
            c, n = f.calc_center_median(), f.normal
            near = None
            for t in trees.values():
                hit = t.find_nearest(c, reach)
                if hit[0] is not None and (near is None or hit[3] < near[3]):
                    near = hit
            if near is None:
                continue
            nb = near[1]
            if n.dot(nb) < 0.5:
                continue  # A back or side face of the part.
            outer += 1
            normals.append(n.copy())
            body_normals.append(nb.copy())
            behind = in_front = False
            for t in trees.values():
                # Along the part's own normal: the nearest body point of a
                # part set in an opening is the opening's rim, whose normal
                # points elsewhere.
                h = t.ray_cast(c - n * 0.0002, -n, depth)
                behind = behind or h[0] is not None
                h = t.ray_cast(c + n * 0.0002, n, 0.4 * reach)
                in_front = in_front or (h[0] is not None and h[1].dot(n) > 0)
            covered += behind
            hidden += in_front
        if outer < 5:
            continue
        cov, hid = covered / outer, hidden / outer
        spread = max(normals[0].angle(m, 0) for m in normals)
        body_spread = max(body_normals[0].angle(m, 0) for m in body_normals)
        detail[name] = {"kind": kind, "on_body_skin": round(cov, 2), "hidden": round(hid, 2),
                        "lens_curve_deg": round(math.degrees(spread), 1), "body_curve_deg": round(math.degrees(body_spread), 1)}
        if hid > 0.5:
            buried.append(name)
        elif cov > 0.6:
            stuck.append(f"{name} ({cov * 100:.0f}% of it has body skin {depth * 1000:.0f} mm or less behind it)")
        elif kind == "light" and spread < math.radians(3) and body_spread > math.radians(8):
            flat.append(f"{name} (lens {math.degrees(spread):.0f} deg, body under it {math.degrees(body_spread):.0f} deg)")
    INFO["parts"] = detail
    if stuck:
        fail("parts_seated", "lights or glass laid on the body skin with no opening or housing behind them: " + ", ".join(stuck[:12]) +
             ". Cut the opening in the body (a Boolean difference with the part's outline pushed in, or delete those faces), "
             "model a housing or frame inside it, and set the lens or glass flush or a few mm recessed")
    if buried:
        fail("parts_visible", "parts hidden under the body skin: " + ", ".join(buried[:12]))
    if flat:
        fail("lights_shaped", "flat plates standing in for curved lenses: " + ", ".join(flat[:12]) +
             ". Build the lens from the body surface around it (offset those faces outwards) so it follows the curve")


def surface_images():
    """Zebra renders (reflection stripes show every dent and kink) and a dent
    map (red where the main surface leaves a smooth patch) for the
    reviewer."""
    if ARGS.no_images or not MESHES:
        return
    length = float(SIZE.max())
    fwd = Vector((0, 0, 0))
    fwd[LEN_AXIS] = FRONT_SIGN
    side = Vector((0, 0, 0))
    side[WID_AXIS] = 1
    up = Vector((0, 0, 1))
    views = {
        "front34": -(fwd * 0.8 + side * 0.6) + up * -0.35,
        "side": -side + up * -0.12,
        "rear34": -(-fwd * 0.8 + side * 0.6) + up * -0.35,
    }
    out = []
    for label, look in views.items():
        path = os.path.abspath(os.path.join(ARGS.out, f"zebra_{label}.png"))
        try:
            workbench_render(path, look, up, distance=length * 1.5, size=(1280, 800), prepare=zebra_setup)
            out.append(path)
        except Exception as exc:  # No EEVEE (no GPU): the dent map still shows.
            INFO["zebra"] = f"zebra render failed: {type(exc).__name__}: {exc}"
            break
    if "points" in SURFACE:
        out += dent_map(views, length)
    INFO["surface_images"] = out


def zebra_setup(scene):
    """EEVEE with every model surface a chrome mirror reflecting a world of
    horizontal black and white bands: a fair surface shows smooth, evenly
    spaced stripes, a dent bends them and a kink breaks them."""
    world = bpy.data.worlds.new("atlas_qa_zebra")
    world.use_nodes = True
    nt = world.node_tree
    nt.nodes.clear()
    coord = nt.nodes.new("ShaderNodeTexCoord")
    sep = nt.nodes.new("ShaderNodeSeparateXYZ")
    wave = nt.nodes.new("ShaderNodeMath")
    wave.operation = "SINE"
    scale = nt.nodes.new("ShaderNodeMath")
    scale.operation = "MULTIPLY"
    scale.inputs[1].default_value = 40.0
    step = nt.nodes.new("ShaderNodeMath")
    step.operation = "GREATER_THAN"
    step.inputs[1].default_value = 0.0
    bg = nt.nodes.new("ShaderNodeBackground")
    out = nt.nodes.new("ShaderNodeOutputWorld")
    nt.links.new(coord.outputs["Generated"], sep.inputs[0])
    nt.links.new(sep.outputs["Z"], scale.inputs[0])
    nt.links.new(scale.outputs[0], wave.inputs[0])
    nt.links.new(wave.outputs[0], step.inputs[0])
    nt.links.new(step.outputs[0], bg.inputs["Color"])
    nt.links.new(bg.outputs[0], out.inputs[0])
    mat = bpy.data.materials.new("atlas_qa_chrome")
    mat.use_nodes = True
    bsdf = next(n for n in mat.node_tree.nodes if n.type == "BSDF_PRINCIPLED")
    bsdf.inputs["Base Color"].default_value = (0.9, 0.9, 0.9, 1)
    bsdf.inputs["Metallic"].default_value = 1.0
    bsdf.inputs["Roughness"].default_value = 0.0
    layer = bpy.context.view_layer
    saved = (scene.world, layer.material_override, scene.render.engine)
    scene.world = world
    layer.material_override = mat
    engines = [e.identifier for e in bpy.types.RenderSettings.bl_rna.properties["engine"].enum_items]
    scene.render.engine = next((e for e in ("BLENDER_EEVEE_NEXT", "BLENDER_EEVEE", "CYCLES") if e in engines), scene.render.engine)
    if hasattr(scene, "eevee") and hasattr(scene.eevee, "taa_render_samples"):
        scene.eevee.taa_render_samples = 16

    def undo():
        scene.world, layer.material_override, scene.render.engine = saved
        bpy.data.worlds.remove(world)
        bpy.data.materials.remove(mat)

    return undo


def dent_map(views, length):
    from mathutils.kdtree import KDTree
    pts, res, tol = SURFACE["points"], SURFACE["residual"], SURFACE["tol"]
    kd = KDTree(len(pts))
    for i, p in enumerate(pts):
        kd.insert(p, i)
    kd.balance()
    bm = bmesh.new()
    vmap = {}
    for name, faces in BODY.items():
        for f in faces:
            vs = []
            for v in f.verts:
                if v not in vmap:
                    vmap[v] = bm.verts.new(v.co)
                vs.append(vmap[v])
            try:
                bm.faces.new(vs)
            except ValueError:
                pass
    me = bpy.data.meshes.new("atlas_qa_dents")
    bm.to_mesh(me)
    bm.free()
    attr = me.color_attributes.new("dent", "FLOAT_COLOR", "POINT")
    for i, v in enumerate(me.vertices):
        _, j, _ = kd.find(v.co)
        t = min(1.0, float(res[j]) / (tol * 3))
        ok = res[j] <= tol
        attr.data[i].color = (0.15, 0.55, 0.25, 1) if ok else (0.9, 0.25 * (1 - t), 0.1, 1)
    for p in me.polygons:
        p.use_smooth = True
    ob = bpy.data.objects.new("atlas_qa_dents", me)
    bpy.context.scene.collection.objects.link(ob)
    paths = []
    try:
        for label in ("front34", "side"):
            path = os.path.abspath(os.path.join(ARGS.out, f"dents_{label}.png"))

            def heat(sh):
                sh.light = "STUDIO"
                sh.color_type = "VERTEX"

            workbench_render(path, views[label], Vector((0, 0, 1)), distance=length * 1.5, size=(1280, 800),
                             shown={ob.name}, shading=heat)
            paths.append(path)
    finally:
        bpy.data.objects.remove(ob)
        bpy.data.meshes.remove(me)
    return paths


# --- Silhouettes ---------------------------------------------------------

def view_axes(view):
    fwd = Vector((0, 0, 0))
    fwd[LEN_AXIS] = FRONT_SIGN  # Unit vector pointing out of the front.
    side = Vector((0, 0, 0))
    side[WID_AXIS] = 1
    up = Vector((0, 0, 1))
    if view == "front":
        return -fwd, up  # Camera looks back at the front.
    if view == "rear":
        return fwd, up
    if view == "side":
        return -side, up
    return Vector((0, 0, -1)), fwd  # Top: front of the object at the image top.


def workbench_render(path, look, up, *, ortho=None, distance=None, size=(MASK, MASK), shown=None, shading=None, prepare=None):
    """Render with Workbench from a camera looking along look, then put the
    scene back. ortho: orthographic view width; otherwise a 50 mm lens at
    distance from the model centre. shown: names of the only objects to
    render (default: the model). shading: function(scene.display.shading)
    that sets the look. prepare: function(scene) that sets up another
    render and returns a function that undoes it."""
    scene = bpy.context.scene
    center = Vector(((LO + HI) / 2).tolist())
    extent = float(SIZE.max()) * 1.2
    cam_data = bpy.data.cameras.new("atlas_qa_cam")
    if ortho:
        cam_data.type = "ORTHO"
        cam_data.ortho_scale = ortho
        dist = extent * 3
    else:
        cam_data.lens = 50
        dist = distance
    cam_data.clip_start = 0.01
    cam_data.clip_end = extent * 10
    cam = bpy.data.objects.new("atlas_qa_cam", cam_data)
    scene.collection.objects.link(cam)
    look = look.normalized()
    cam.location = center - look * dist
    # The camera looks along its -Z with +Y up and +X to the right.
    right = look.cross(up).normalized()
    true_up = right.cross(look).normalized()
    cam.rotation_euler = Matrix((right, true_up, -look)).transposed().to_euler()

    shown = set(MESHES) if shown is None else set(shown)
    sh = scene.display.shading
    saved = {
        "camera": scene.camera, "engine": scene.render.engine, "x": scene.render.resolution_x,
        "y": scene.render.resolution_y, "pct": scene.render.resolution_percentage,
        "transparent": scene.render.film_transparent, "path": scene.render.filepath,
        "format": scene.render.image_settings.file_format, "mode": scene.render.image_settings.color_mode,
        "light": sh.light, "color_type": sh.color_type, "studio_light": sh.studio_light,
        "single_color": tuple(sh.single_color), "cavity": sh.show_cavity, "specular": sh.show_specular_highlight,
    }
    hidden = []
    for ob in scene.objects:
        if ob.type in {"MESH", "CURVE", "SURFACE", "FONT", "META"} and ob.name not in shown and not ob.hide_render:
            ob.hide_render = True
            hidden.append(ob)
    scene.camera = cam
    scene.render.engine = "BLENDER_WORKBENCH"
    scene.render.resolution_x, scene.render.resolution_y = size
    scene.render.resolution_percentage = 100
    scene.render.film_transparent = True
    scene.render.image_settings.file_format = "PNG"
    scene.render.image_settings.color_mode = "RGBA"
    scene.render.filepath = path
    try:
        undo = prepare(scene) if prepare else None
        if shading:
            shading(sh)
        try:
            bpy.ops.render.render(write_still=True)
        finally:
            if undo:
                undo()
    finally:
        for ob in hidden:
            ob.hide_render = False
        scene.camera = saved["camera"]
        scene.render.engine = saved["engine"]
        scene.render.resolution_x = saved["x"]
        scene.render.resolution_y = saved["y"]
        scene.render.resolution_percentage = saved["pct"]
        scene.render.film_transparent = saved["transparent"]
        scene.render.filepath = saved["path"]
        scene.render.image_settings.file_format = saved["format"]
        scene.render.image_settings.color_mode = saved["mode"]
        sh.light, sh.color_type = saved["light"], saved["color_type"]
        if saved["studio_light"]:
            try:
                sh.studio_light = saved["studio_light"]
            except TypeError:
                pass
        sh.single_color = saved["single_color"]
        sh.show_cavity, sh.show_specular_highlight = saved["cavity"], saved["specular"]
        bpy.data.objects.remove(cam)
        bpy.data.cameras.remove(cam_data)


def render_mask(view):
    look, up = view_axes(view)
    path = os.path.abspath(os.path.join(ARGS.out, f"{view}_model.png"))
    workbench_render(path, look, up, ortho=float(SIZE.max()) * 1.2)
    rgba = load_rgba(path)
    return rgba[..., 3] > 0.5


def load_rgba(path):
    img = bpy.data.images.load(path, check_existing=False)
    w, h = img.size
    px = np.empty(w * h * 4, dtype=np.float32)
    img.pixels.foreach_get(px)
    bpy.data.images.remove(img)
    return px.reshape(h, w, 4)[::-1]  # Row 0 at the top.


def fill_holes(mask):
    """Fill everything the border cannot reach, so an outline drawing or a
    window opening counts as solid."""
    bg = np.zeros_like(mask)
    bg[0, :] = ~mask[0, :]
    bg[-1, :] = ~mask[-1, :]
    bg[:, 0] = ~mask[:, 0]
    bg[:, -1] = ~mask[:, -1]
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


def reference_mask(path):
    rgba = load_rgba(path)
    alpha = rgba[..., 3]
    if alpha.min() < 0.5 and alpha.max() > 0.5:
        mask = alpha > 0.5
    else:
        rgb = rgba[..., :3]
        border = np.concatenate([rgb[0], rgb[-1], rgb[:, 0], rgb[:, -1]])
        bgc = np.median(border, axis=0)
        mask = np.linalg.norm(rgb - bgc, axis=2) > 0.12
        # Close one-pixel gaps in line drawings before filling.
        grown = mask.copy()
        grown[1:, :] |= mask[:-1, :]
        grown[:-1, :] |= mask[1:, :]
        grown[:, 1:] |= mask[:, :-1]
        grown[:, :-1] |= mask[:, 1:]
        mask = grown
    return fill_holes(mask)


def normalise(mask):
    """Crop to the outline and scale it to CANVAS pixels wide."""
    ys, xs = np.nonzero(mask)
    if len(xs) == 0:
        return None
    crop = mask[ys.min():ys.max() + 1, xs.min():xs.max() + 1]
    h, w = crop.shape
    scale = CANVAS / w
    nh = max(1, int(round(h * scale)))
    yi = np.minimum((np.arange(nh) / scale).astype(int), h - 1)
    xi = np.minimum((np.arange(CANVAS) / scale).astype(int), w - 1)
    return crop[yi][:, xi]


def compare(model, ref):
    """Bottom-aligned overlap of two outlines of the same width."""
    h = max(model.shape[0], ref.shape[0])
    a = np.zeros((h, CANVAS), bool)
    b = np.zeros((h, CANVAS), bool)
    a[h - model.shape[0]:] = model
    b[h - ref.shape[0]:] = ref
    union = np.logical_or(a, b).sum()
    iou = float(np.logical_and(a, b).sum() / union) if union else 0.0
    return iou, a, b


def top_edges(mask):
    h = mask.shape[0]
    has = mask.any(axis=0)
    first = np.where(has, mask.argmax(axis=0), h)
    return h - first  # Height of the outline top per column, in pixels.


def save_overlay(path, a, b):
    h, w = a.shape
    img = np.zeros((h, w, 4), np.float32)
    img[..., 3] = 1
    both = a & b
    img[both] = (1, 1, 1, 1)
    img[a & ~b] = (1, 0.15, 0.15, 1)
    img[b & ~a] = (0.1, 0.85, 0.95, 1)
    out = bpy.data.images.new("atlas_qa_overlay", w, h, alpha=True)
    out.pixels.foreach_set(img[::-1].ravel())
    out.filepath_raw = path
    out.file_format = "PNG"
    out.save()
    bpy.data.images.remove(out)


def find_ref(view):
    for ext in (".png", ".jpg", ".jpeg", ".webp"):
        p = os.path.abspath(os.path.join(ARGS.refs, view + ext))
        if os.path.isfile(p):
            return p
    return None


def view_spans(view):
    """Known horizontal and vertical size of the object in a view, from
    --dims: side (length, height), front and rear (width, height), top
    (width, length)."""
    length, width, height = [float(x) for x in ARGS.dims.split(",")]
    return {"side": (length, height), "front": (width, height), "rear": (width, height), "top": (width, length)}[view]


def sample(mask, rows, cols):
    """Nearest-pixel lookup; positions outside the mask are empty."""
    h, w = mask.shape
    r = np.floor(rows + 0.5).astype(int)
    c = np.floor(cols + 0.5).astype(int)
    ok = (r >= 0) & (r < h) & (c >= 0) & (c < w)
    out = np.zeros(np.broadcast(r, c).shape, bool)
    rr, cc = np.broadcast_arrays(r, c)
    out[ok] = mask[rr[ok], cc[ok]]
    return out


def metric_canvas(view):
    """Canvas grid in metres: u across the view centred on the object, v up
    from the ground (or centred, for the top view)."""
    H, V = view_spans(view)
    px = 1.2 * H / CANVAS
    rows = int(math.ceil(1.2 * V / px))
    u = (np.arange(CANVAS) + 0.5) * px - 0.6 * H
    if view == "top":
        v = (rows / 2 - np.arange(rows) - 0.5) * px
    else:
        v = (rows - np.arange(rows) - 0.5) * px  # Height above the ground.
    return u[None, :], v[:, None], px


def place_model(mask, view):
    u, v, _ = metric_canvas(view)
    m_px = float(SIZE.max()) * 1.2 / MASK
    center_z = float((LO[2] + HI[2]) / 2)
    cols = MASK / 2 - 0.5 + u / m_px
    if view == "top":
        rows = MASK / 2 - 0.5 - v / m_px
    else:
        rows = MASK / 2 - 0.5 - (ARGS.ground + v - center_z) / m_px
    return sample(mask, rows, cols)


def place_ref(raw, view, shift=0.0):
    """shift moves the reference across the view, in metres."""
    ys, xs = np.nonzero(raw)
    if len(xs) == 0:
        return None
    crop = raw[ys.min():ys.max() + 1, xs.min():xs.max() + 1]
    h_r, w_r = crop.shape
    H, V = view_spans(view)
    # Scale by the size mirrors do not change: length in the side view,
    # height in the front and rear views, length in the plan.
    s = H / w_r if view == "side" else V / h_r
    cx = w_r / 2 * s - shift  # Centre of the outline across the view.
    u, v, _ = metric_canvas(view)
    cols = (u + cx) / s - 0.5
    rows = (h_r / 2 - 0.5 - v / s) if view == "top" else (h_r - 0.5 - v / s)
    return sample(crop, rows, cols)


def iou_of(a, b):
    union = np.logical_or(a, b).sum()
    return float(np.logical_and(a, b).sum() / union) if union else 0.0


def main_body_name():
    """The object the shape hints name: --body, else the largest mesh with
    a body-like name, else the largest mesh."""
    if not MESHES:
        return None
    parts = [w.strip().lower() for w in ARGS.body.split(",") if w.strip()]
    named = [n for n in MESHES if any(w in n.lower() for w in parts)] if parts else []
    named = named or [n for n in MESHES if name_has(n, BODY_WORDS) and not name_has(n, NOT_BODY_WORDS)]
    pool = named or list(MESHES)
    return max(pool, key=lambda n: len(MESHES[n][0]))


BODY_NAME = None


def shape_hint(view, tenth, diff_mm):
    """The regional move that closes the worst gap, in the words of the
    kit's shape(): the same region language for the error and the fix."""
    body = BODY_NAME or "body"
    t0, t1 = tenth / 10, (tenth + 1) / 10
    if view == "side":
        return (f"; to fix: kit.shape(bpy.data.objects[{body!r}], {{'t': ({t0:.1f}, {t1:.1f}), 'h': (0.5, 1.0)}}, "
                f"move=(0, 0, {-diff_mm / 1000:.3f})) and look again")
    if view == "top":
        return (f"; to fix: kit.shape(bpy.data.objects[{body!r}], {{'t': ({t0:.1f}, {t1:.1f}), 's': (0.6, 1.0)}}, "
                f"move=({-diff_mm / 2000:.3f}, 0, 0)) (both sides) and look again")
    s0, s1 = sorted((abs(2 * t0 - 1), abs(2 * t1 - 1)))
    return (f"; to fix the section: kit.shape(bpy.data.objects[{body!r}], {{'s': ({s0:.1f}, {s1:.1f}), 'h': (0.5, 1.0)}}, "
            f"move=(0, 0, {-diff_mm / 1000:.3f})), limited with 't' to where the {view} outline is set (usually the cabin), then look again")


def check_silhouettes():
    global BODY_NAME
    BODY_NAME = main_body_name()
    found = 0
    sil = {}
    metric = bool(ARGS.dims)
    for view in ("side", "front", "rear", "top"):
        ref_path = find_ref(view)
        if not ref_path or not MESHES:
            continue
        found += 1
        model_mask = fill_holes(render_mask(view))
        raw = reference_mask(ref_path)
        if not model_mask.any() or not raw.any():
            fail(f"silhouette_{view}", "empty outline in the model render or the reference image")
            continue
        # A reference may face the other way; a plan view may also lie on
        # its side. Compare in the orientation that fits best.
        turns = (0, 1, 2, 3) if view == "top" else (0,)
        best = None
        for k in turns:
            for flipped in (False, True):
                r = np.rot90(raw, k)
                r = r[:, ::-1] if flipped else r
                if metric:
                    a = place_model(model_mask, view)
                    # A front, rear or plan reference cut off on one side
                    # (a mirror or a wheel cropped away) has its outline
                    # centre off the car's centre line: try sideways shifts
                    # of up to 8% of the width and keep the best fit.
                    H = view_spans(view)[0]
                    shifts = np.linspace(-0.08 * H, 0.08 * H, 33) if view in ("front", "rear", "top") else [0.0]
                    for sh in shifts:
                        b = place_ref(r, view, float(sh))
                        iou = iou_of(a, b)
                        if best is None or iou > best[0]:
                            best = (iou, a, b, flipped or k > 0, float(sh))
                    continue
                a0, b0 = normalise(model_mask), normalise(r)
                _, a, b = compare(a0, b0)
                iou = iou_of(a, b)
                if best is None or iou > best[0]:
                    best = (iou, a, b, flipped or k > 0, 0.0)
        iou, a, b, flipped, shift = best
        overlay = os.path.abspath(os.path.join(ARGS.out, f"{view}_overlay.png"))
        save_overlay(overlay, a, b)
        if metric:
            _, _, px = metric_canvas(view)
            mm = px * 1000
        else:
            mm = float(SIZE[LEN_AXIS] if view == "side" else SIZE[WID_AXIS]) * 1000 / CANVAS
        diffs = []
        if view == "top":
            # Width difference along the length, front first.
            rows_any = np.nonzero(a.any(axis=1) | b.any(axis=1))[0]
            lo, hi = rows_any.min(), rows_any.max() + 1
            label = "width"
            for k in range(10):
                band = slice(lo + k * (hi - lo) // 10, lo + (k + 1) * (hi - lo) // 10)
                diffs.append(round(float(np.mean(a[band].sum(axis=1) - b[band].sum(axis=1))) * mm))
        else:
            cols_any = np.nonzero(a.any(axis=0) | b.any(axis=0))[0]
            lo, hi = cols_any.min(), cols_any.max() + 1
            label = "top edge"
            ta, tb = top_edges(a), top_edges(b)
            both = a.any(axis=0) & b.any(axis=0)
            for k in range(10):
                band = np.arange(lo + k * (hi - lo) // 10, lo + (k + 1) * (hi - lo) // 10)
                band = band[both[band]]  # A column only one outline has is a width difference, not a height one.
                diffs.append(round(float(np.mean(ta[band] - tb[band])) * mm) if len(band) else 0)
        sil[view] = {
            "iou": round(iou, 3), "reference": ref_path, "overlay": overlay, "reference_mirrored": flipped,
            "scaled_by": "--dims, ground to ground" if metric else "outline width (no --dims)",
            "reference_shift_mm": round(shift * 1000),
            f"{label.replace(' ', '_')}_mm_by_tenth": diffs,
        }
        # Mirrors and wheels make the outer tenths of the front and rear
        # views unreliable; the side and top views count everywhere.
        judged = range(1, 9) if view in ("front", "rear") else range(10)
        limit = round(ARGS.max_dev * float(SIZE.max()) * 1000) if metric else None
        too_far = [k for k in judged if limit is not None and abs(diffs[k]) > limit]
        if iou < ARGS.min_iou or too_far:
            worst = max(judged if too_far else range(10), key=lambda k: abs(diffs[k]))
            if view == "top":
                where = f"{worst * 10}-{worst * 10 + 10}% of the length from the front"
                sign = "wider" if diffs[worst] > 0 else "narrower"
            else:
                where = f"{worst * 10}-{worst * 10 + 10}% across the image" + (" from the front" if view == "side" else "")
                sign = "higher" if diffs[worst] > 0 else "lower"
            why = f"outline overlap {iou:.2f}" + (f" < {ARGS.min_iou:.2f}" if iou < ARGS.min_iou else f" (needs {ARGS.min_iou:.2f})")
            if too_far:
                why += f"; {len(too_far)} tenth(s) off by more than {limit} mm"
            if abs(shift) > 0.02 * view_spans(view)[0]:
                why += (f"; the reference outline is off-centre by {abs(round(shift * 1000))} mm (cut off on one side?): "
                        f"re-crop {ref_path} so the whole car is in the picture, centred")
            fix = shape_hint(view, worst, diffs[worst])
            fail(f"silhouette_{view}", f"{why}; the model's {label} is {abs(diffs[worst])} mm {sign} than the reference at {where} "
                 f"(per tenth, mm, model minus reference: {diffs}); open {overlay}: red is model only, cyan is reference only" + fix)
    INFO["silhouettes"] = sil
    if found == 0:
        msg = f"no reference images in {os.path.abspath(ARGS.refs)} (side.png, front.png, rear.png, top.png)"
        if ARGS.require_ref:
            fail("references", msg)
        else:
            INFO["references"] = msg


def trace_references():
    """Turn the reference outlines into numbers the model is built from:
    the side profile (roof and underside height along the length), the plan
    (half width along the length) and the front section (half width at each
    height). Lengths are metres from the front, heights metres above the
    ground."""
    if not ARGS.dims:
        fail("trace", "--trace needs --dims length,width,height to scale the references")
        return
    length, width, height = [float(x) for x in ARGS.dims.split(",")]
    n = max(5, ARGS.stations)
    out = {"units": "metres", "dims": [length, width, height]}

    def crop(mask):
        ys, xs = np.nonzero(mask)
        return mask[ys.min():ys.max() + 1, xs.min():xs.max() + 1] if len(xs) else None

    def columns(mask, count):
        h, w = mask.shape
        return [mask[:, min(w - 1, int(round(i * (w - 1) / (count - 1))))] for i in range(count)]

    side = find_ref("side")
    if side:
        m = crop(reference_mask(side))
        if ARGS.ref_front == "right":
            m = m[:, ::-1]
        h, w = m.shape
        scale_x, scale_z = length / w, height / h
        INFO["side_scale_mismatch"] = round((scale_z / scale_x) - 1, 3)
        rows = []
        for i, col in enumerate(columns(m, n)):
            filled = np.nonzero(col)[0]
            x = round(i * length / (n - 1), 3)
            if len(filled) == 0:
                rows.append({"x": x, "top": None, "bottom": None})
                continue
            rows.append({"x": x, "top": round((h - filled.min()) * scale_x, 3), "bottom": round((h - 1 - filled.max()) * scale_x, 3)})
        out["side_note_bottom"] = "bottom is the lowest outline point and includes the wheels"
        out["side_profile"] = rows
        if abs(INFO["side_scale_mismatch"]) > 0.03:
            out["side_note"] = (f"the side reference is {INFO['side_scale_mismatch'] * 100:+.1f}% off the given height when scaled "
                                "by length; heights use the length scale, check the reference is orthographic and cropped to the object")
    top = find_ref("top")
    if top:
        m = crop(reference_mask(top))
        if m.shape[0] > m.shape[1]:
            m = np.rot90(m, -1)  # Front at the image top becomes front on the left.
        elif ARGS.ref_front == "right":
            m = m[:, ::-1]
        h, w = m.shape
        scale = length / w
        rows = []
        for i, col in enumerate(columns(m, n)):
            filled = np.nonzero(col)[0]
            x = round(i * length / (n - 1), 3)
            rows.append({"x": x, "half_width": round(len(filled) * scale / 2, 3) if len(filled) else None})
        out["plan"] = rows
    front = find_ref("front")
    if front:
        m = crop(reference_mask(front))
        h, w = m.shape
        scale = height / h  # Mirrors widen the outline; the height does not change.
        rows = []
        levels = 21
        for j in range(levels):
            row = m[min(h - 1, int(round((levels - 1 - j) * (h - 1) / (levels - 1))))]
            filled = np.nonzero(row)[0]
            z = round(j * (h - 1) / (levels - 1) * scale, 3)
            rows.append({"z": z, "half_width": round((filled.max() - filled.min() + 1) * scale / 2, 3) if len(filled) else None})
        out["front_section"] = rows
    if not (side or top or front):
        fail("references", f"no reference images in {os.path.abspath(ARGS.refs)} (side.png, front.png, rear.png, top.png)")
    path = os.path.abspath(os.path.join(ARGS.out, "profiles.json"))
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(out, fh, indent=1)
    INFO["profiles"] = path
    print("ATLAS_REF_PROFILE " + json.dumps(out))


CHECKS = (check_dims, check_topology, check_placement, check_wheels, check_surfaces, check_parts, check_silhouettes, surface_images)
if ARGS.trace:
    FAILED.clear()
    DETAILS.clear()
    CHECKS = (trace_references,)
for check in CHECKS:
    try:
        check()
    except Exception as exc:  # A broken check must show, not pass silently.
        fail(check.__name__, f"{type(exc).__name__}: {exc}")

for _, bm in MESHES.values():
    bm.free()

if ARGS.trace:
    # A trace measures references; it is not a model check and must never
    # read as a passing QA report.
    if FAILED:
        print("ATLAS_REF_PROFILE_FAILED " + json.dumps(DETAILS))
else:
    report = {"atlas_mesh_qa": 1, "ok": not FAILED, "failed": FAILED, "details": DETAILS, "info": INFO}
    with open(os.path.join(ARGS.out, "report.json"), "w", encoding="utf-8") as fh:
        json.dump(report, fh, indent=2)
    print("ATLAS_MESH_QA " + json.dumps(report))
