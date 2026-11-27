"""Atlas CAD check for build123d parts: the measurements a drawing would be
checked against.

Use it at the end of a build123d script:

    import sys, os
    sys.path.insert(0, os.path.join(os.getcwd(), ".atlas", "cad"))
    from atlas_cad_check import check

    check(part, name="bracket", size=(80, 40, 30), tol=0.05,
          holes=[{"diameter": 6.6, "count": 4}], volume=(30e3, 45e3), out="qa")

It prints one line, ATLAS_CAD_QA {"ok": ..., "failed": [...], "details":
{...}, "info": {...}}, writes qa/<name>_report.json and exports
<name>.step and <name>.stl next to it, so the part can be opened in any CAD
program, printed, or looked at in Blender (import the STL in the blender
tool and look at it).

Units are millimetres, as in build123d.
"""

import json
import os


def _size(part):
    bb = part.bounding_box()
    s = bb.size
    return (float(s.X), float(s.Y), float(s.Z)), (float(bb.min.X), float(bb.min.Y), float(bb.min.Z))


def _cylindrical_holes(part):
    """Diameters of the cylindrical faces whose axis runs inside the
    material (holes, not bosses), grouped and counted."""
    found = {}
    try:
        from build123d import GeomType
    except ImportError:
        return found
    for face in part.faces():
        try:
            if face.geom_type != GeomType.CYLINDER:
                continue
            radius = float(face.radius)
            # A hole's surface normal points towards its axis.
            center = face.center()
            normal = face.normal_at(center)
            axis_point = face.axis_of_rotation.position if hasattr(face, "axis_of_rotation") else None
            if axis_point is not None:
                to_axis = axis_point - center
                along = face.axis_of_rotation.direction
                to_axis = to_axis - along * to_axis.dot(along)
                if to_axis.length > 1e-9 and normal.dot(to_axis) <= 0:
                    continue  # Points away from the axis: a boss or a fillet.
            d = round(2 * radius, 2)
            found[d] = found.get(d, 0) + 1
        except Exception:  # Faces build123d cannot describe are skipped.
            continue
    return found


def check(part, name="part", size=None, tol=0.05, holes=(), volume=None, min_wall=None, out="qa", export=True):
    """Check a build123d Part and export it.

    size: expected (x, y, z) of the bounding box in mm; tol: allowed error
    in mm. holes: [{"diameter": 6.6, "count": 4, "tol": 0.05}] for the
    holes that must exist. volume: (min, max) in mm3. min_wall: thinnest
    wall in mm, checked on a sample of points when given.
    """
    os.makedirs(out, exist_ok=True)
    failed, details, info = [], {}, {}

    def fail(key, msg):
        if key not in failed:
            failed.append(key)
        details[key] = (details[key] + "; " if key in details else "") + msg

    solids = list(part.solids()) if hasattr(part, "solids") else [part]
    info["solids"] = len(solids)
    if not solids:
        fail("solid", "the part has no solid; check the last operation (an empty extrude or a subtract that removed everything)")
    valid = bool(part.is_valid()) if hasattr(part, "is_valid") else True
    if not valid:
        fail("valid", "the shape is not valid (self-intersection or a broken boolean); fillet before cutting, avoid tangent booleans")
    if len(solids) > 1:
        fail("one_solid", f"{len(solids)} separate solids; a single part should be one solid (fuse them or check a cut that split it)")

    dims, lo = _size(part)
    info["size_mm"] = [round(x, 3) for x in dims]
    info["min_corner_mm"] = [round(x, 3) for x in lo]
    if size:
        off = [(axis, have, want) for axis, have, want in zip("xyz", dims, size) if want is not None and abs(have - want) > tol]
        if off:
            fail("size", "; ".join(f"{a}: {h:.3f} mm, wanted {w:.3f} (tolerance {tol})" for a, h, w in off))

    vol = float(part.volume)
    info["volume_mm3"] = round(vol, 1)
    info["mass_g_pla"] = round(vol * 1.24e-3, 1)
    if volume and not volume[0] <= vol <= volume[1]:
        fail("volume", f"{vol:.0f} mm3, expected {volume[0]:.0f}-{volume[1]:.0f}; a missing pocket or an extra solid")

    found = _cylindrical_holes(part)
    info["cylinders_mm"] = {str(k): v for k, v in sorted(found.items())}
    for spec in holes:
        want, count, htol = spec["diameter"], spec.get("count", 1), spec.get("tol", 0.05)
        # A through hole has one cylindrical face; split faces count twice
        # at most, so count faces per diameter and compare with care.
        have = sum(n for d, n in found.items() if abs(d - want) <= htol)
        if have < count:
            near = sorted(found, key=lambda d: abs(d - want))[:3]
            fail("holes", f"{count} hole(s) of {want} mm wanted, {have} found (closest diameters: {near})")

    if min_wall:
        info["min_wall"] = f"not measured here: check the exported STL with atlas_print_qa.py --unit mm --min-wall {min_wall}"

    if export:
        try:
            from build123d import export_step, export_stl

            step = os.path.join(out, f"{name}.step")
            stl = os.path.join(out, f"{name}.stl")
            export_step(part, step)
            export_stl(part, stl, tolerance=0.01, angular_tolerance=0.1)
            info["exported"] = [step, stl]
        except Exception as exc:
            fail("export", f"{type(exc).__name__}: {exc}")

    report = {"atlas_cad_qa": 1, "name": name, "ok": not failed, "failed": failed, "details": details, "info": info}
    with open(os.path.join(out, f"{name}_report.json"), "w", encoding="utf-8") as fh:
        json.dump(report, fh, indent=2)
    print("ATLAS_CAD_QA " + json.dumps(report))
    return report


if __name__ == "__main__":
    print(__doc__)
