// Package verify3d checks 3D assets objectively: it loads glTF, STL and OBJ
// meshes natively, measures them (bounds, area, volume, topology), evaluates
// them against a declarative spec, renders canonical views with a
// deterministic software rasterizer and compares renders against an accepted
// baseline. Nothing here needs CGO, a GPU or a network connection.
package verify3d

import (
	"fmt"
	"math"
	"strings"
)

// Vec3 is a point or direction in world space.
type Vec3 [3]float64

// Add returns a+b.
func (a Vec3) Add(b Vec3) Vec3 { return Vec3{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }

// Sub returns a-b.
func (a Vec3) Sub(b Vec3) Vec3 { return Vec3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

// Scale returns a*s.
func (a Vec3) Scale(s float64) Vec3 { return Vec3{a[0] * s, a[1] * s, a[2] * s} }

// Dot returns the dot product.
func (a Vec3) Dot(b Vec3) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

// Cross returns the cross product.
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// Len returns the Euclidean length.
func (a Vec3) Len() float64 { return math.Sqrt(a.Dot(a)) }

// Norm returns the unit vector, or the zero vector for a zero input.
func (a Vec3) Norm() Vec3 {
	l := a.Len()
	if l == 0 {
		return Vec3{}
	}
	return a.Scale(1 / l)
}

// Finite reports whether every component is a finite number.
func (a Vec3) Finite() bool {
	for _, v := range a {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// Tri is one triangle of a mesh.
type Tri struct {
	// V indexes Mesh.Vertices.
	V [3]int32
	// Part indexes Mesh.Parts, or is -1 for an unnamed triangle.
	Part int32
	// Normal is the normal the file declared for this face (STL facet
	// normal, averaged glTF or OBJ vertex normals); valid when HasNormal.
	Normal    Vec3
	HasNormal bool
}

// Mesh is an indexed triangle soup in a single coordinate system.
type Mesh struct {
	// Name is the file the mesh came from, for reports.
	Name string
	// Format is gltf, glb, stl or obj.
	Format string
	// Up is the up axis of the file's own convention ("y" or "z").
	Up string
	// Units is the unit the file format defines ("m" for glTF) or "" when
	// the format leaves the unit open (STL, OBJ).
	Units    string
	Vertices []Vec3
	Tris     []Tri
	// Parts are the names of nodes, objects or solids, in first-use order.
	Parts []string
	// Warnings lists input that was skipped (points, lines, unsupported
	// extensions) rather than failing the whole load.
	Warnings []string

	partIndex map[string]int32
}

// part returns the index of a named part, adding it when new.
func (m *Mesh) part(name string) int32 {
	name = strings.TrimSpace(name)
	if name == "" {
		return -1
	}
	if m.partIndex == nil {
		m.partIndex = map[string]int32{}
	}
	if i, ok := m.partIndex[name]; ok {
		return i
	}
	i := int32(len(m.Parts))
	m.Parts = append(m.Parts, name)
	m.partIndex[name] = i
	return i
}

func (m *Mesh) warnf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	for _, w := range m.Warnings {
		if w == msg {
			return
		}
	}
	m.Warnings = append(m.Warnings, msg)
}

// Bounds returns the axis-aligned bounds of the vertices used by triangles.
// The boolean is false when no triangle exists.
func (m *Mesh) Bounds() (lo, hi Vec3, ok bool) {
	first := true
	for _, t := range m.Tris {
		for _, vi := range t.V {
			v := m.Vertices[vi]
			if !v.Finite() {
				continue
			}
			if first {
				lo, hi, first = v, v, false
				continue
			}
			for k := range 3 {
				lo[k] = math.Min(lo[k], v[k])
				hi[k] = math.Max(hi[k], v[k])
			}
		}
	}
	return lo, hi, !first
}

// Transform applies f to every vertex and declared normal. When flip is true
// the triangle winding is reversed, which a mirroring transform needs to keep
// faces pointing outward.
func (m *Mesh) transform(f func(Vec3) Vec3, normal func(Vec3) Vec3, flip bool) {
	for i, v := range m.Vertices {
		m.Vertices[i] = f(v)
	}
	for i := range m.Tris {
		t := &m.Tris[i]
		if flip {
			t.V[1], t.V[2] = t.V[2], t.V[1]
		}
		if t.HasNormal {
			t.Normal = normal(t.Normal)
		}
	}
}

// Scale multiplies every coordinate by s.
func (m *Mesh) Scale(s float64) {
	if s == 1 {
		return
	}
	m.transform(func(v Vec3) Vec3 { return v.Scale(s) }, func(n Vec3) Vec3 { return n }, s < 0)
}

// Reorient rotates the mesh from one up-axis convention to another ("y" to
// "z" maps glTF's Y-up to the Z-up space the verifier reports in). It is a
// proper rotation, so winding and volume are preserved.
func (m *Mesh) Reorient(from, to string) {
	from, to = strings.ToLower(from), strings.ToLower(to)
	if from == to || (from != "y" && from != "z") || (to != "y" && to != "z") {
		return
	}
	var rot func(Vec3) Vec3
	if from == "y" {
		// (x, y, z) -> (x, -z, y).
		rot = func(v Vec3) Vec3 { return Vec3{v[0], -v[2], v[1]} }
	} else {
		// (x, y, z) -> (x, z, -y).
		rot = func(v Vec3) Vec3 { return Vec3{v[0], v[2], -v[1]} }
	}
	m.transform(rot, rot, false)
	m.Up = to
}

// unitMeters is the length of each supported unit in meters.
var unitMeters = map[string]float64{
	"mm": 0.001, "cm": 0.01, "m": 1, "km": 1000,
	"in": 0.0254, "ft": 0.3048, "yd": 0.9144,
}

// UnitFactor returns the multiplier that converts a length in from-units to
// to-units.
func UnitFactor(from, to string) (float64, error) {
	f, ok := unitMeters[strings.ToLower(strings.TrimSpace(from))]
	if !ok {
		return 0, fmt.Errorf("unknown unit %q (use mm, cm, m, km, in, ft or yd)", from)
	}
	t, ok := unitMeters[strings.ToLower(strings.TrimSpace(to))]
	if !ok {
		return 0, fmt.Errorf("unknown unit %q (use mm, cm, m, km, in, ft or yd)", to)
	}
	return f / t, nil
}
