package verify3d

import (
	"fmt"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Status is the outcome of one check.
type Status string

// Check outcomes.
const (
	StatusPass Status = "pass"
	StatusFail Status = "fail"
	// StatusSkip means the check could not run (for example the overlap
	// test ran out of budget); it never fails a report but is shown.
	StatusSkip Status = "skip"
	// StatusInfo is a measurement with nothing to compare against.
	StatusInfo Status = "info"
)

// Check is one verified requirement with the measured value next to the
// expected one.
type Check struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   Status `json:"status"`
	Measured string `json:"measured"`
	Expected string `json:"expected,omitempty"`
	Detail   string `json:"detail,omitempty"`
	// Hint says what to change when the check fails.
	Hint string `json:"hint,omitempty"`
}

func num(v float64) string {
	if v == 0 {
		return "0"
	}
	s := strconv.FormatFloat(v, 'f', 4, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "0" || s == "-0" {
		return strconv.FormatFloat(v, 'g', 3, 64)
	}
	return s
}

func vecText(v Vec3, unit string) string {
	return fmt.Sprintf("%s x %s x %s%s", num(v[0]), num(v[1]), num(v[2]), unit)
}

func unitSuffix(unit string) string {
	if unit == "" {
		return ""
	}
	return " " + unit
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// Evaluate checks an analysis against a spec. The analysis must be of a mesh
// already scaled to the spec's units and reoriented to Z-up. A nil spec
// yields only the always-on hygiene checks.
func Evaluate(spec *Spec, a *Analysis) []Check {
	if spec == nil {
		spec = &Spec{}
	}
	unit := spec.Units
	if unit == "" {
		unit = "m"
	}
	us := unitSuffix(unit)
	var out []Check
	add := func(c Check) { out = append(out, c) }
	verdict := func(ok bool) Status {
		if ok {
			return StatusPass
		}
		return StatusFail
	}

	// Always on: the mesh holds usable geometry.
	valid := a.Triangles > 0 && a.NonFiniteTriangles == 0 && len(a.Components) > 0
	vc := Check{
		ID: "mesh_valid", Name: "Mesh has finite geometry", Status: verdict(valid),
		Measured: fmt.Sprintf("%d triangles, %d with non-finite coordinates", a.Triangles, a.NonFiniteTriangles), Expected: ">= 1 triangle, none non-finite",
	}
	if !valid {
		vc.Hint = "export again and make sure no vertex is NaN or infinite; an empty export usually means the objects were hidden or not selected"
		add(vc)
		return out
	}
	add(vc)

	// Dimensions.
	for _, ax := range []string{"x", "y", "z"} {
		r, ok := spec.Dimensions[ax]
		if !ok {
			continue
		}
		size := a.Size[axisIndex(ax)]
		c := Check{ID: "dimension." + ax, Name: strings.ToUpper(ax) + " size", Measured: num(size) + us, Expected: r.Describe(us), Status: verdict(r.check(size))}
		if c.Status == StatusFail {
			c.Hint = dimensionHint(r, size, ax)
		}
		add(c)
	}
	if spec.OnGround {
		tol := spec.GroundTolerance
		if tol <= 0 {
			tol = math.Max(a.Size[2]*0.001, 1e-9)
		}
		c := Check{ID: "on_ground", Name: "Sits on the ground plane", Measured: "lowest point z = " + num(a.Min[2]) + us, Expected: "z = 0 ± " + num(tol) + us, Status: verdict(abs(a.Min[2]) <= tol)}
		if c.Status == StatusFail {
			c.Hint = fmt.Sprintf("translate the model by %s along z so its lowest point is at 0", num(-a.Min[2]))
		}
		add(c)
	}

	// Budget.
	if spec.MaxTriangles != nil || spec.MinTriangles != nil {
		var exp []string
		ok := true
		if spec.MaxTriangles != nil {
			exp = append(exp, fmt.Sprintf("<= %d", *spec.MaxTriangles))
			ok = ok && a.Triangles <= *spec.MaxTriangles
		}
		if spec.MinTriangles != nil {
			exp = append(exp, fmt.Sprintf(">= %d", *spec.MinTriangles))
			ok = ok && a.Triangles >= *spec.MinTriangles
		}
		c := Check{ID: "triangles", Name: "Triangle budget", Measured: fmt.Sprintf("%d triangles", a.Triangles), Expected: strings.Join(exp, ", "), Status: verdict(ok)}
		if !ok && spec.MaxTriangles != nil && a.Triangles > *spec.MaxTriangles {
			c.Hint = fmt.Sprintf("reduce by %d triangles (%.0f%%): decimate, merge coplanar faces, or lower the segment counts of round parts", a.Triangles-*spec.MaxTriangles, 100*float64(a.Triangles-*spec.MaxTriangles)/float64(a.Triangles))
		} else if !ok {
			c.Hint = "the model has too little detail for the spec; add the missing features"
		}
		add(c)
	}

	// Topology.
	printable := boolOr(spec.Printable, false)
	if boolOr(spec.Watertight, false) || printable {
		c := Check{
			ID: "watertight", Name: "Watertight (closed surface)", Expected: "0 open edges, 0 non-manifold edges", Status: verdict(a.Watertight),
			Measured: fmt.Sprintf("%d open edges, %d non-manifold edges", a.BoundaryEdges, a.NonManifoldEdges),
		}
		if !a.Watertight {
			c.Hint = "close the holes (fill boundary loops, merge vertices by distance) and split edges shared by more than two faces"
		}
		add(c)
	}
	if boolOr(spec.Manifold, false) {
		c := Check{ID: "manifold", Name: "Manifold edges", Expected: "0 non-manifold edges", Measured: fmt.Sprintf("%d non-manifold edges", a.NonManifoldEdges), Status: verdict(a.Manifold)}
		if !a.Manifold {
			c.Hint = "an edge is shared by three or more faces: separate the touching parts or delete the internal faces"
		}
		add(c)
	}
	if printable {
		inverted := invertedCount(a)
		ok := a.Watertight && a.InconsistentEdges == 0 && inverted == 0 && a.VolumeKnown && a.Volume > 0
		c := Check{
			ID: "printable", Name: "Printable solid", Expected: "closed, consistently wound, outward faces, volume > 0", Status: verdict(ok),
			Measured: fmt.Sprintf("%d open edges, %d inconsistent edges, %d inverted shells, volume %s%s", a.BoundaryEdges, a.InconsistentEdges, inverted, num(a.Volume), cube(unit)),
		}
		if !ok {
			c.Hint = "make the surface closed and outward-facing (recalculate normals outside), then re-run"
		}
		add(c)
	}
	if spec.Volume != nil {
		c := Check{ID: "volume", Name: "Enclosed volume", Expected: spec.Volume.Describe(cube(unit))}
		switch {
		case !a.VolumeKnown:
			c.Status, c.Measured = StatusFail, "undefined: no closed shell"
			c.Hint = "volume exists only for a closed surface; close the mesh first"
		default:
			c.Measured = num(a.Volume) + cube(unit)
			c.Status = verdict(spec.Volume.check(a.Volume))
			if c.Status == StatusFail {
				c.Hint = "scale the model uniformly by " + num(math.Cbrt(volumeTarget(*spec.Volume)/a.Volume)) + " to meet the volume, or change the thickness of the parts"
			}
		}
		add(c)
	}
	if spec.SurfaceArea != nil {
		c := Check{ID: "surface_area", Name: "Surface area", Expected: spec.SurfaceArea.Describe(" " + unit + "²"), Measured: num(a.SurfaceArea) + " " + unit + "²"}
		c.Status = verdict(spec.SurfaceArea.check(a.SurfaceArea))
		add(c)
	}

	// Hygiene: degenerate faces and normals.
	maxDegenerate := 0
	if spec.MaxDegenerateFaces != nil {
		maxDegenerate = *spec.MaxDegenerateFaces
	}
	dc := Check{
		ID: "degenerate_faces", Name: "No degenerate faces", Expected: fmt.Sprintf("<= %d zero-area faces", maxDegenerate), Status: verdict(a.DegenerateTris <= maxDegenerate),
		Measured: fmt.Sprintf("%d zero-area faces", a.DegenerateTris),
	}
	if dc.Status == StatusFail {
		dc.Hint = "merge vertices by distance and dissolve degenerate faces, or rebuild the region with even segment spacing"
	}
	add(dc)
	if boolOr(spec.ConsistentNormals, true) {
		inverted := invertedCount(a)
		problems := a.InconsistentEdges + a.FlippedFaces + inverted + a.DeclaredNormalMismatch + a.NonOrientablePatches
		c := Check{ID: "consistent_normals", Name: "Normals consistent and outward", Expected: "no flipped faces, no inside-out shell, normals agree with winding", Status: verdict(problems == 0)}
		var parts []string
		parts = append(parts, fmt.Sprintf("%d flipped faces", a.FlippedFaces), fmt.Sprintf("%d inconsistent edges", a.InconsistentEdges), fmt.Sprintf("%d inside-out shells", inverted))
		if a.DeclaredNormalFaces > 0 {
			parts = append(parts, fmt.Sprintf("%d of %d file normals against the winding", a.DeclaredNormalMismatch, a.DeclaredNormalFaces))
		}
		if a.NonOrientablePatches > 0 {
			parts = append(parts, fmt.Sprintf("%d non-orientable patches", a.NonOrientablePatches))
		}
		c.Measured = strings.Join(parts, ", ")
		if problems > 0 {
			c.Hint = "recalculate normals to face outside (Blender: Mesh > Normals > Recalculate Outside), then flip any remaining faces by hand"
		}
		add(c)
	}

	// Components.
	if spec.MinComponents != nil || spec.MaxComponents != nil || boolOr(spec.Connected, false) {
		n := len(a.Components)
		var exp []string
		ok := true
		minC, maxC := spec.MinComponents, spec.MaxComponents
		if boolOr(spec.Connected, false) {
			one := 1
			maxC = &one
		}
		if minC != nil {
			exp = append(exp, fmt.Sprintf(">= %d", *minC))
			ok = ok && n >= *minC
		}
		if maxC != nil {
			exp = append(exp, fmt.Sprintf("<= %d", *maxC))
			ok = ok && n <= *maxC
		}
		c := Check{ID: "components", Name: "Connected pieces", Measured: fmt.Sprintf("%d pieces", n), Expected: strings.Join(exp, ", "), Status: verdict(ok), Detail: componentSummary(a)}
		if !ok && maxC != nil && n > *maxC {
			c.Hint = "join the loose pieces (they share no vertices): extend them until they overlap and boolean-union, or weld their touching vertices"
		}
		add(c)
	}
	if spec.NoFloatingParts {
		tol := spec.FloatTolerance
		if tol <= 0 {
			tol = a.Diagonal * 0.001
		}
		var floating []string
		for _, c := range a.Components {
			if c.BBoxGap > tol {
				floating = append(floating, fmt.Sprintf("piece %d%s is %s%s from the nearest piece", c.ID, partLabel(c), num(c.BBoxGap), us))
			}
		}
		c := Check{
			ID: "floating_parts", Name: "No floating parts", Expected: "every piece within " + num(tol) + us + " of another", Status: verdict(len(floating) == 0),
			Measured: fmt.Sprintf("%d floating pieces", len(floating)),
		}
		if len(a.Components) > 3000 {
			c.Status, c.Measured, c.Detail = StatusSkip, "not measured", "more than 3000 pieces"
		} else if len(floating) > 0 {
			c.Detail = strings.Join(limitList(floating, 8), "; ")
			c.Hint = "move each floating piece until it touches the body (bounding-box gap is measured, so a piece enclosed by another one counts as attached)"
		}
		add(c)
	}
	if spec.NoOverlappingParts {
		c := Check{ID: "overlapping_parts", Name: "No overlapping parts", Expected: fmt.Sprintf("<= %d crossing triangle pairs", spec.MaxOverlapPairs)}
		total := 0
		var lines []string
		for _, o := range a.Overlaps {
			total += o.Pairs
			lines = append(lines, fmt.Sprintf("pieces %d%s and %d%s cross in %d triangle pairs", o.A, partLabel(a.Components[o.A]), o.B, partLabel(a.Components[o.B]), o.Pairs))
		}
		c.Measured = fmt.Sprintf("%d crossing triangle pairs between %d piece pairs", total, len(a.Overlaps))
		switch {
		case !a.OverlapTested && len(a.Components) < 2:
			c.Status, c.Measured = StatusPass, "single piece, nothing to overlap"
		case !a.OverlapTested:
			c.Status, c.Detail = StatusSkip, "the overlap test was disabled"
		case total > spec.MaxOverlapPairs:
			c.Status = StatusFail
			c.Detail = strings.Join(limitList(lines, 8), "; ")
			c.Hint = "separate the intersecting parts, or boolean-union them if they should be one solid"
		case a.OverlapTruncated:
			c.Status, c.Detail = StatusSkip, "the triangle-pair budget ran out before every piece pair was tested"
		default:
			c.Status = StatusPass
		}
		add(c)
	}

	// Required parts.
	for _, req := range spec.RequiredParts {
		add(checkPart(req, a, unit))
	}

	// Symmetry.
	if sym := spec.Symmetry; sym != nil {
		axis := axisIndex(sym.Axis)
		plane := (a.Min[axis] + a.Max[axis]) / 2
		where := "bounding-box centre"
		if sym.About == "origin" {
			plane, where = 0, "origin"
		}
		tol := sym.Tolerance
		if tol <= 0 {
			tol = math.Max(a.Diagonal*1e-4, 1e-9)
		}
		minRatio := sym.MinRatio
		if minRatio == 0 {
			minRatio = 0.98
		}
		matched, total := a.Symmetry(axis, plane, tol)
		ratio := float64(matched) / float64(max(total, 1))
		c := Check{
			ID: "symmetry." + strings.ToLower(sym.Axis), Name: strings.ToUpper(sym.Axis) + " mirror symmetry",
			Expected: fmt.Sprintf(">= %.1f%% of vertices mirrored within %s%s about the %s", minRatio*100, num(tol), us, where),
			Measured: fmt.Sprintf("%.1f%% (%d of %d vertices)", ratio*100, matched, total), Status: verdict(ratio >= minRatio-1e-12),
		}
		if c.Status == StatusFail {
			c.Hint = "build one half and mirror it (Mirror modifier, applied), or check that the model is centred on the mirror plane"
		}
		add(c)
	}
	return out
}

func invertedCount(a *Analysis) int {
	n := 0
	for _, c := range a.Components {
		if c.Inverted {
			n++
		}
	}
	return n
}

func cube(unit string) string { return " " + unit + "³" }

func volumeTarget(r Range) float64 {
	switch {
	case r.Target != nil:
		return *r.Target
	case r.Min != nil && r.Max != nil:
		return (*r.Min + *r.Max) / 2
	case r.Min != nil:
		return *r.Min
	case r.Max != nil:
		return *r.Max
	}
	return 0
}

func dimensionHint(r Range, size float64, axis string) string {
	goal := 0.0
	switch {
	case r.Target != nil:
		goal = *r.Target
	case r.Min != nil && size < *r.Min:
		goal = *r.Min
	case r.Max != nil && size > *r.Max:
		goal = *r.Max
	default:
		return ""
	}
	if size <= 0 {
		return "the model has no extent along " + axis + "; build it with that dimension"
	}
	return fmt.Sprintf("scale the model along %s by %s (from %s to %s), or resize the parts that define that extent", axis, num(goal/size), num(size), num(goal))
}

func partLabel(c Component) string {
	if len(c.Parts) == 0 {
		return ""
	}
	return " (" + strings.Join(limitList(c.Parts, 3), ", ") + ")"
}

func limitList(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	out := append([]string(nil), list[:n]...)
	return append(out, fmt.Sprintf("... and %d more", len(list)-n))
}

func componentSummary(a *Analysis) string {
	if len(a.Components) <= 1 {
		return ""
	}
	order := make([]int, len(a.Components))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return a.Components[order[i]].Triangles > a.Components[order[j]].Triangles })
	var lines []string
	for _, i := range order {
		c := a.Components[i]
		lines = append(lines, fmt.Sprintf("piece %d%s: %d triangles", c.ID, partLabel(c), c.Triangles))
	}
	return strings.Join(limitList(lines, 6), "; ")
}

// MatchPart reports whether a part name matches a requirement pattern
// (case-insensitive, * and ? wildcards).
func MatchPart(pattern, name string) bool {
	ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(name))
	return err == nil && ok
}

func checkPart(req PartSpec, a *Analysis, unit string) Check {
	us := unitSuffix(unit)
	c := Check{ID: "part:" + req.Name, Name: "Part " + req.Name}
	var found []PartStats
	for _, p := range a.Parts {
		if MatchPart(req.Name, p.Name) {
			found = append(found, p)
		}
	}
	if len(found) == 0 {
		var have []string
		for _, p := range a.Parts {
			have = append(have, p.Name)
		}
		c.Status, c.Measured, c.Expected = StatusFail, "missing", "a part named "+req.Name
		if len(have) > 0 {
			c.Detail = "parts present: " + strings.Join(limitList(have, 12), ", ")
		} else {
			c.Detail = "the file carries no part names (glTF nodes, OBJ objects/groups or STL solids)"
		}
		c.Hint = "name the object or node " + req.Name + " in the model so it exports with that name"
		return c
	}
	tris := 0
	lo, hi := found[0].Min, found[0].Max
	for _, p := range found {
		tris += p.Triangles
		for k := range 3 {
			lo[k], hi[k] = math.Min(lo[k], p.Min[k]), math.Max(hi[k], p.Max[k])
		}
	}
	size := hi.Sub(lo)
	ok := tris >= max(req.MinTriangles, 1)
	var exp, miss []string
	exp = append(exp, fmt.Sprintf(">= %d triangles", max(req.MinTriangles, 1)))
	for _, ax := range []string{"x", "y", "z"} {
		r, has := req.Dimensions[ax]
		if !has {
			continue
		}
		exp = append(exp, ax+" "+r.Describe(us))
		if !r.check(size[axisIndex(ax)]) {
			ok = false
			miss = append(miss, fmt.Sprintf("%s is %s%s", ax, num(size[axisIndex(ax)]), us))
		}
	}
	c.Measured = fmt.Sprintf("%d match(es), %d triangles, %s", len(found), tris, vecText(size, us))
	c.Expected = strings.Join(exp, "; ")
	c.Status = StatusPass
	if !ok {
		c.Status = StatusFail
		if len(miss) > 0 {
			c.Detail = strings.Join(miss, ", ")
		}
		c.Hint = "fix the part's size or detail, or merge in the geometry it is missing"
	}
	return c
}

// Verdict summarises a list of checks: pass when none failed.
func Verdict(checks []Check) (pass bool, failed, passed int) {
	for _, c := range checks {
		switch c.Status {
		case StatusFail:
			failed++
		case StatusPass:
			passed++
		}
	}
	return failed == 0, failed, passed
}
