package verify3d

import (
	"math"
	"sort"
)

// Options tunes Analyze. The zero value picks tolerances from the model size.
type Options struct {
	// WeldTolerance merges vertices closer than this into one for topology
	// (default 1e-6 of the bounding-box diagonal).
	WeldTolerance float64
	// DegenerateArea is the area below which a triangle counts as
	// degenerate (default 1e-10 of the squared diagonal).
	DegenerateArea float64
	// OverlapBudget caps the triangle pairs tested for part overlap
	// (default 20 million); a negative value skips the overlap test.
	OverlapBudget int
}

// Component is one connected piece of the mesh (triangles linked through
// shared, welded vertices).
type Component struct {
	ID         int     `json:"id"`
	Triangles  int     `json:"triangles"`
	Vertices   int     `json:"vertices"`
	Min        Vec3    `json:"min"`
	Max        Vec3    `json:"max"`
	Size       Vec3    `json:"size"`
	Area       float64 `json:"area"`
	Volume     float64 `json:"volume"`
	Closed     bool    `json:"closed"`
	Consistent bool    `json:"consistent_winding"`
	// Inverted is a closed, consistently wound piece whose faces point
	// inward (negative signed volume) and which is not a cavity.
	Inverted bool `json:"inverted"`
	// Cavity is a closed inward-facing shell inside another piece's bounds,
	// the legitimate inner surface of a hollow solid.
	Cavity bool `json:"cavity"`
	// BBoxGap is the distance from this piece's bounding box to the nearest
	// other piece's (0 when they touch or overlap); -1 for a single piece.
	BBoxGap float64  `json:"nearest_bbox_gap"`
	Parts   []string `json:"parts,omitempty"`
}

// PartStats summarizes the triangles of one named part (glTF node, OBJ
// object or group, STL solid).
type PartStats struct {
	Name      string  `json:"name"`
	Triangles int     `json:"triangles"`
	Min       Vec3    `json:"min"`
	Max       Vec3    `json:"max"`
	Size      Vec3    `json:"size"`
	Area      float64 `json:"area"`
}

// OverlapPair is a pair of components whose surfaces cut through each other.
type OverlapPair struct {
	A     int `json:"a"`
	B     int `json:"b"`
	Pairs int `json:"intersecting_triangle_pairs"`
}

// Analysis is everything measured about a mesh. All lengths are in the
// mesh's current units, so scale the mesh to the spec's unit first.
type Analysis struct {
	Triangles      int     `json:"triangles"`
	Vertices       int     `json:"vertices"`
	WeldedVertices int     `json:"welded_vertices"`
	Min            Vec3    `json:"bbox_min"`
	Max            Vec3    `json:"bbox_max"`
	Size           Vec3    `json:"size"`
	Diagonal       float64 `json:"diagonal"`
	SurfaceArea    float64 `json:"surface_area"`
	// Volume sums the enclosed volume of closed, consistently wound
	// components (cavities subtract); VolumeKnown is false when no
	// component is closed.
	Volume      float64 `json:"volume"`
	VolumeKnown bool    `json:"volume_known"`

	NonFiniteTriangles int `json:"non_finite_triangles"`
	BoundaryEdges      int `json:"boundary_edges"`
	NonManifoldEdges   int `json:"non_manifold_edges"`
	InconsistentEdges  int `json:"inconsistent_edges"`
	DegenerateTris     int `json:"degenerate_triangles"`
	// FlippedFaces estimates the faces wound against their neighbours: in
	// each edge-connected patch, the smaller of the two orientation groups.
	FlippedFaces int `json:"flipped_faces"`
	// NonOrientablePatches counts patches whose winding cannot be made
	// consistent (a Moebius strip or crossed faces).
	NonOrientablePatches int `json:"non_orientable_patches"`
	// DeclaredNormalFaces counts faces with a normal from the file, of which
	// DeclaredNormalMismatch point against the winding.
	DeclaredNormalFaces    int `json:"declared_normal_faces"`
	DeclaredNormalMismatch int `json:"declared_normal_mismatch"`

	Watertight bool `json:"watertight"`
	Manifold   bool `json:"manifold"`

	Components []Component   `json:"components"`
	Parts      []PartStats   `json:"parts,omitempty"`
	Overlaps   []OverlapPair `json:"overlaps,omitempty"`
	// OverlapTested is false when the overlap test was skipped or ran out of
	// budget (OverlapTruncated).
	OverlapTested    bool `json:"overlap_tested"`
	OverlapTruncated bool `json:"overlap_truncated"`

	Weld           float64 `json:"weld_tolerance"`
	DegenerateArea float64 `json:"degenerate_area"`

	wpos []Vec3 // Representative position of each welded vertex.
}

type edgeRec struct {
	fwd, bwd int32
	t0, t1   int32
	dir0     bool
}

const defaultOverlapBudget = 20_000_000

// Analyze measures the mesh: bounds, area, volume, topology and components.
func Analyze(m *Mesh, opt Options) *Analysis {
	a := &Analysis{Vertices: len(m.Vertices)}
	// Drop triangles with non-finite coordinates up front.
	tris := make([]int, 0, len(m.Tris))
	for i, t := range m.Tris {
		if m.Vertices[t.V[0]].Finite() && m.Vertices[t.V[1]].Finite() && m.Vertices[t.V[2]].Finite() {
			tris = append(tris, i)
		} else {
			a.NonFiniteTriangles++
		}
	}
	a.Triangles = len(m.Tris)
	if len(tris) == 0 {
		a.Components = []Component{}
		return a
	}
	a.Min, a.Max, _ = m.Bounds()
	for k := range 3 {
		a.Size[k] = a.Max[k] - a.Min[k]
	}
	a.Diagonal = a.Size.Len()
	a.Weld = opt.WeldTolerance
	if a.Weld <= 0 {
		a.Weld = math.Max(1e-6*a.Diagonal, 1e-12)
	}
	a.DegenerateArea = opt.DegenerateArea
	if a.DegenerateArea <= 0 {
		a.DegenerateArea = math.Max(1e-10*a.Diagonal*a.Diagonal, 1e-24)
	}
	center := a.Min.Add(a.Max).Scale(0.5)

	// Weld vertices.
	weld := newWelder(a.Weld)
	wid := make(map[int32]int32, len(m.Vertices))
	wt := make([][3]int32, len(m.Tris))
	for _, ti := range tris {
		for k, vi := range m.Tris[ti].V {
			id, ok := wid[vi]
			if !ok {
				id = weld.add(m.Vertices[vi])
				wid[vi] = id
			}
			wt[ti][k] = id
		}
	}
	a.wpos = weld.pos
	a.WeldedVertices = len(weld.pos)

	// Per-triangle measures.
	type triInfo struct {
		area      float64
		collapsed bool
		degen     bool
		vol       float64
	}
	info := make([]triInfo, len(m.Tris))
	for _, ti := range tris {
		t := m.Tris[ti]
		p0, p1, p2 := m.Vertices[t.V[0]].Sub(center), m.Vertices[t.V[1]].Sub(center), m.Vertices[t.V[2]].Sub(center)
		cross := p1.Sub(p0).Cross(p2.Sub(p0))
		in := &info[ti]
		in.area = 0.5 * cross.Len()
		in.vol = p0.Dot(p1.Cross(p2)) / 6
		w := wt[ti]
		in.collapsed = w[0] == w[1] || w[1] == w[2] || w[0] == w[2]
		in.degen = in.collapsed || in.area < a.DegenerateArea
		a.SurfaceArea += in.area
		if in.degen {
			a.DegenerateTris++
		}
		if t.HasNormal && !in.degen {
			a.DeclaredNormalFaces++
			if cross.Dot(t.Normal) < 0 {
				a.DeclaredNormalMismatch++
			}
		}
	}

	// Edge topology.
	edges := make(map[uint64]*edgeRec, len(tris)*3/2)
	var order []uint64
	for _, ti := range tris {
		if info[ti].collapsed {
			continue
		}
		w := wt[ti]
		for k := range 3 {
			u, v := w[k], w[(k+1)%3]
			lo, hi, dir := u, v, true
			if u > v {
				lo, hi, dir = v, u, false
			}
			key := uint64(lo)<<32 | uint64(hi)
			e, ok := edges[key]
			if !ok {
				e = &edgeRec{t0: int32(ti), t1: -1, dir0: dir}
				edges[key] = e
				order = append(order, key)
			} else if e.t1 < 0 {
				e.t1 = int32(ti)
			}
			if dir {
				e.fwd++
			} else {
				e.bwd++
			}
		}
	}

	// Components by union-find over welded vertices.
	uf := newUnionFind(len(weld.pos))
	for _, ti := range tris {
		if info[ti].collapsed {
			continue
		}
		w := wt[ti]
		uf.union(int(w[0]), int(w[1]))
		uf.union(int(w[1]), int(w[2]))
	}
	compOf := map[int]int{}
	var comps []Component
	triComp := make([]int, len(m.Tris))
	for i := range triComp {
		triComp[i] = -1
	}
	compVerts := []map[int32]struct{}{}
	compParts := []map[int32]struct{}{}
	for _, ti := range tris {
		if info[ti].collapsed {
			continue
		}
		root := uf.find(int(wt[ti][0]))
		ci, ok := compOf[root]
		if !ok {
			ci = len(comps)
			compOf[root] = ci
			comps = append(comps, Component{ID: ci, Min: Vec3{math.Inf(1), math.Inf(1), math.Inf(1)}, Max: Vec3{math.Inf(-1), math.Inf(-1), math.Inf(-1)}, Closed: true, Consistent: true})
			compVerts = append(compVerts, map[int32]struct{}{})
			compParts = append(compParts, map[int32]struct{}{})
		}
		triComp[ti] = ci
		c := &comps[ci]
		c.Triangles++
		c.Area += info[ti].area
		c.Volume += info[ti].vol
		for k, vi := range m.Tris[ti].V {
			v := m.Vertices[vi]
			for ax := range 3 {
				c.Min[ax] = math.Min(c.Min[ax], v[ax])
				c.Max[ax] = math.Max(c.Max[ax], v[ax])
			}
			compVerts[ci][wt[ti][k]] = struct{}{}
		}
		if p := m.Tris[ti].Part; p >= 0 {
			compParts[ci][p] = struct{}{}
		}
	}
	// Degenerate-only components never form; keep the list non-nil.
	if comps == nil {
		comps = []Component{}
	}

	for _, key := range order {
		e := edges[key]
		n := e.fwd + e.bwd
		ci := triComp[e.t0]
		switch {
		case n == 1:
			a.BoundaryEdges++
			comps[ci].Closed = false
		case n > 2:
			a.NonManifoldEdges++
			comps[ci].Closed = false
		case e.fwd == 2 || e.bwd == 2:
			a.InconsistentEdges++
			comps[ci].Consistent = false
		}
	}
	a.Manifold = a.NonManifoldEdges == 0
	a.Watertight = len(comps) > 0 && a.BoundaryEdges == 0 && a.NonManifoldEdges == 0

	a.flipped(tris, func(i int) bool { return info[i].collapsed }, edges, order)

	// Finish components.
	for i := range comps {
		c := &comps[i]
		c.Vertices = len(compVerts[i])
		for k := range 3 {
			c.Size[k] = c.Max[k] - c.Min[k]
		}
		for p := range compParts[i] {
			c.Parts = append(c.Parts, m.Parts[p])
		}
		sort.Strings(c.Parts)
		c.BBoxGap = -1
	}
	for i := range comps {
		c := &comps[i]
		if !c.Closed || !c.Consistent {
			continue
		}
		if c.Volume < 0 {
			for j := range comps {
				o := &comps[j]
				if j != i && o.Closed && o.Consistent && o.Volume > 0 && boxInside(c.Min, c.Max, o.Min, o.Max, a.Weld) {
					c.Cavity = true
					break
				}
			}
			c.Inverted = !c.Cavity
		}
		a.VolumeKnown = true
		if c.Inverted {
			a.Volume -= c.Volume
		} else {
			a.Volume += c.Volume
		}
	}
	// Report volumes as plain magnitudes for inverted pieces too.
	for i := range comps {
		if comps[i].Inverted {
			comps[i].Volume = -comps[i].Volume
		}
	}
	a.Components = comps
	a.gaps()
	a.partStats(m, tris)
	a.overlaps(m, tris, triComp, opt.OverlapBudget)
	return a
}

func boxInside(lo, hi, outerLo, outerHi Vec3, eps float64) bool {
	for k := range 3 {
		if lo[k] < outerLo[k]-eps || hi[k] > outerHi[k]+eps {
			return false
		}
	}
	return true
}

// flipped runs orientation propagation over each edge-connected patch.
func (a *Analysis) flipped(tris []int, collapsed func(int) bool, edges map[uint64]*edgeRec, order []uint64) {
	type nb struct {
		to      int32
		sameDir bool
	}
	adj := map[int32][]nb{}
	for _, key := range order {
		e := edges[key]
		if e.fwd+e.bwd != 2 || e.t1 < 0 {
			continue
		}
		same := e.fwd == 2 || e.bwd == 2
		adj[e.t0] = append(adj[e.t0], nb{e.t1, same})
		adj[e.t1] = append(adj[e.t1], nb{e.t0, same})
	}
	label := map[int32]int8{}
	for _, ti := range tris {
		t := int32(ti)
		if collapsed(ti) {
			continue
		}
		if _, ok := label[t]; ok {
			continue
		}
		label[t] = 1
		queue := []int32{t}
		counts := [2]int{1, 0}
		conflict := false
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, n := range adj[cur] {
				want := label[cur]
				if n.sameDir {
					want = -want
				}
				if got, ok := label[n.to]; ok {
					if got != want {
						conflict = true
					}
					continue
				}
				label[n.to] = want
				if want == 1 {
					counts[0]++
				} else {
					counts[1]++
				}
				queue = append(queue, n.to)
			}
		}
		switch {
		case conflict:
			a.NonOrientablePatches++
		case counts[1] > 0:
			a.FlippedFaces += min(counts[0], counts[1])
		}
	}
}

// gaps fills each component's nearest bounding-box gap.
func (a *Analysis) gaps() {
	const maxPairwise = 3000
	n := len(a.Components)
	if n < 2 || n > maxPairwise {
		return
	}
	for i := range a.Components {
		best := math.Inf(1)
		for j := range a.Components {
			if i == j {
				continue
			}
			best = math.Min(best, boxGap(a.Components[i].Min, a.Components[i].Max, a.Components[j].Min, a.Components[j].Max))
		}
		a.Components[i].BBoxGap = best
	}
}

func boxGap(alo, ahi, blo, bhi Vec3) float64 {
	var sq float64
	for k := range 3 {
		d := math.Max(blo[k]-ahi[k], alo[k]-bhi[k])
		if d > 0 {
			sq += d * d
		}
	}
	return math.Sqrt(sq)
}

func (a *Analysis) partStats(m *Mesh, tris []int) {
	if len(m.Parts) == 0 {
		return
	}
	stats := make([]PartStats, len(m.Parts))
	for i := range stats {
		stats[i] = PartStats{Name: m.Parts[i], Min: Vec3{math.Inf(1), math.Inf(1), math.Inf(1)}, Max: Vec3{math.Inf(-1), math.Inf(-1), math.Inf(-1)}}
	}
	for _, ti := range tris {
		t := m.Tris[ti]
		if t.Part < 0 {
			continue
		}
		p := &stats[t.Part]
		p.Triangles++
		p0, p1, p2 := m.Vertices[t.V[0]], m.Vertices[t.V[1]], m.Vertices[t.V[2]]
		p.Area += 0.5 * p1.Sub(p0).Cross(p2.Sub(p0)).Len()
		for _, v := range [3]Vec3{p0, p1, p2} {
			for k := range 3 {
				p.Min[k] = math.Min(p.Min[k], v[k])
				p.Max[k] = math.Max(p.Max[k], v[k])
			}
		}
	}
	for i := range stats {
		p := &stats[i]
		if p.Triangles == 0 {
			continue
		}
		for k := range 3 {
			p.Size[k] = p.Max[k] - p.Min[k]
		}
		a.Parts = append(a.Parts, *p)
	}
}

// Symmetry measures mirror symmetry of the welded vertices across the plane
// axis=plane (axis is 0, 1 or 2): matched counts the vertices whose mirror
// image has a vertex within tol, out of total.
func (a *Analysis) Symmetry(axis int, plane, tol float64) (matched, total int) {
	total = len(a.wpos)
	if total == 0 || tol <= 0 {
		return 0, total
	}
	w := newWelder(tol)
	// Build the hash without merging: reuse its grid on raw positions.
	grid := map[[3]int64][]int32{}
	for i, p := range a.wpos {
		grid[w.cell(p)] = append(grid[w.cell(p)], int32(i))
	}
	for _, p := range a.wpos {
		q := p
		q[axis] = 2*plane - p[axis]
		if gridHas(grid, w, a.wpos, q, tol) {
			matched++
		}
	}
	return matched, total
}

func gridHas(grid map[[3]int64][]int32, w *welder, pos []Vec3, q Vec3, tol float64) bool {
	c := w.cell(q)
	for dx := int64(-1); dx <= 1; dx++ {
		for dy := int64(-1); dy <= 1; dy++ {
			for dz := int64(-1); dz <= 1; dz++ {
				for _, i := range grid[[3]int64{c[0] + dx, c[1] + dy, c[2] + dz}] {
					if pos[i].Sub(q).Len() <= tol {
						return true
					}
				}
			}
		}
	}
	return false
}

// welder merges nearby points deterministically (first point wins).
type welder struct {
	tol  float64
	grid map[[3]int64][]int32
	pos  []Vec3
}

func newWelder(tol float64) *welder {
	return &welder{tol: tol, grid: map[[3]int64][]int32{}}
}

func (w *welder) cell(p Vec3) [3]int64 {
	return [3]int64{int64(math.Floor(p[0] / w.tol)), int64(math.Floor(p[1] / w.tol)), int64(math.Floor(p[2] / w.tol))}
}

func (w *welder) add(p Vec3) int32 {
	c := w.cell(p)
	for dx := int64(-1); dx <= 1; dx++ {
		for dy := int64(-1); dy <= 1; dy++ {
			for dz := int64(-1); dz <= 1; dz++ {
				for _, i := range w.grid[[3]int64{c[0] + dx, c[1] + dy, c[2] + dz}] {
					if w.pos[i].Sub(p).Len() <= w.tol {
						return i
					}
				}
			}
		}
	}
	id := int32(len(w.pos))
	w.pos = append(w.pos, p)
	w.grid[c] = append(w.grid[c], id)
	return id
}

type unionFind struct{ parent []int32 }

func newUnionFind(n int) *unionFind {
	u := &unionFind{parent: make([]int32, n)}
	for i := range u.parent {
		u.parent[i] = int32(i)
	}
	return u
}

func (u *unionFind) find(x int) int {
	for int(u.parent[x]) != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = int(u.parent[x])
	}
	return x
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	if ra > rb {
		ra, rb = rb, ra
	}
	u.parent[rb] = int32(ra)
}
