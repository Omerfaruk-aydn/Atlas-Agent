package verify3d

import (
	"math"
	"sort"
)

// overlaps finds components whose surfaces penetrate each other. Only
// strictly crossing triangle pairs count; coplanar contact and shared
// boundaries are not overlaps. Self-intersection inside one component is not
// tested.
func (a *Analysis) overlaps(m *Mesh, tris []int, triComp []int, budget int) {
	if budget < 0 || len(a.Components) < 2 {
		a.OverlapTested = budget >= 0
		return
	}
	if budget == 0 {
		budget = defaultOverlapBudget
	}
	a.OverlapTested = true
	byComp := make([][]int32, len(a.Components))
	for _, ti := range tris {
		if c := triComp[ti]; c >= 0 {
			byComp[c] = append(byComp[c], int32(ti))
		}
	}
	type tb struct {
		idx      int32
		min, max Vec3
	}
	box := func(ti int32) tb {
		t := m.Tris[ti]
		b := tb{idx: ti}
		p := m.Vertices[t.V[0]]
		b.min, b.max = p, p
		for _, vi := range t.V[1:] {
			v := m.Vertices[vi]
			for k := range 3 {
				b.min[k] = math.Min(b.min[k], v[k])
				b.max[k] = math.Max(b.max[k], v[k])
			}
		}
		return b
	}
	eps := a.Weld
	tests := 0
	for i := range a.Components {
		for j := i + 1; j < len(a.Components); j++ {
			ci, cj := &a.Components[i], &a.Components[j]
			if boxGap(ci.Min, ci.Max, cj.Min, cj.Max) > eps {
				continue
			}
			var lo, hi Vec3
			for k := range 3 {
				lo[k] = math.Max(ci.Min[k], cj.Min[k]) - eps
				hi[k] = math.Min(ci.Max[k], cj.Max[k]) + eps
			}
			filter := func(list []int32) []tb {
				var out []tb
				for _, ti := range list {
					b := box(ti)
					if b.max[0] < lo[0] || b.min[0] > hi[0] || b.max[1] < lo[1] || b.min[1] > hi[1] || b.max[2] < lo[2] || b.min[2] > hi[2] {
						continue
					}
					out = append(out, b)
				}
				sort.Slice(out, func(x, y int) bool { return out[x].min[0] < out[y].min[0] })
				return out
			}
			ta, tbs := filter(byComp[i]), filter(byComp[j])
			count := 0
			widthB := 0.0
			for _, y := range tbs {
				widthB = math.Max(widthB, y.max[0]-y.min[0])
			}
			for _, x := range ta {
				// Only B triangles that start within reach of x can overlap it.
				first := sort.Search(len(tbs), func(i int) bool { return tbs[i].min[0] >= x.min[0]-widthB-eps })
				for k := first; k < len(tbs); k++ {
					y := tbs[k]
					if y.min[0] > x.max[0]+eps {
						break
					}
					if y.max[0] < x.min[0]-eps || y.max[1] < x.min[1]-eps || y.min[1] > x.max[1]+eps || y.max[2] < x.min[2]-eps || y.min[2] > x.max[2]+eps {
						continue
					}
					tests++
					if tests > budget {
						a.OverlapTruncated = true
						if count > 0 {
							a.Overlaps = append(a.Overlaps, OverlapPair{A: i, B: j, Pairs: count})
						}
						return
					}
					ta0 := m.Tris[x.idx]
					tb0 := m.Tris[y.idx]
					if trianglesCross(
						m.Vertices[ta0.V[0]], m.Vertices[ta0.V[1]], m.Vertices[ta0.V[2]],
						m.Vertices[tb0.V[0]], m.Vertices[tb0.V[1]], m.Vertices[tb0.V[2]], eps) {
						count++
					}
				}
			}
			if count > 0 {
				a.Overlaps = append(a.Overlaps, OverlapPair{A: i, B: j, Pairs: count})
			}
		}
	}
}

// trianglesCross reports whether triangle p strictly crosses triangle q: each
// has vertices on both sides of the other's plane, and their intersection
// segments overlap along the common line by more than eps.
func trianglesCross(p0, p1, p2, q0, q1, q2 Vec3, eps float64) bool {
	n2 := q1.Sub(q0).Cross(q2.Sub(q0)).Norm()
	n1 := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
	if n1 == (Vec3{}) || n2 == (Vec3{}) {
		return false
	}
	dp := [3]float64{n2.Dot(p0.Sub(q0)), n2.Dot(p1.Sub(q0)), n2.Dot(p2.Sub(q0))}
	if !straddles(dp, eps) {
		return false
	}
	dq := [3]float64{n1.Dot(q0.Sub(p0)), n1.Dot(q1.Sub(p0)), n1.Dot(q2.Sub(p0))}
	if !straddles(dq, eps) {
		return false
	}
	dir := n1.Cross(n2)
	if dir.Len() < 1e-12 {
		return false
	}
	pLo, pHi, ok1 := planeInterval(p0, p1, p2, dp, eps, dir)
	qLo, qHi, ok2 := planeInterval(q0, q1, q2, dq, eps, dir)
	if !ok1 || !ok2 {
		return false
	}
	return math.Min(pHi, qHi)-math.Max(pLo, qLo) > eps*dir.Len()
}

func straddles(d [3]float64, eps float64) bool {
	return math.Max(d[0], math.Max(d[1], d[2])) > eps && math.Min(d[0], math.Min(d[1], d[2])) < -eps
}

// planeInterval returns the extent along dir of the segment where the
// triangle meets the other triangle's plane.
func planeInterval(a, b, c Vec3, d [3]float64, eps float64, dir Vec3) (lo, hi float64, ok bool) {
	v := [3]Vec3{a, b, c}
	var pts []Vec3
	for i := range 3 {
		j := (i + 1) % 3
		if math.Abs(d[i]) <= eps {
			pts = append(pts, v[i])
		}
		if (d[i] > eps && d[j] < -eps) || (d[i] < -eps && d[j] > eps) {
			t := d[i] / (d[i] - d[j])
			pts = append(pts, v[i].Add(v[j].Sub(v[i]).Scale(t)))
		}
	}
	if len(pts) < 2 {
		return 0, 0, false
	}
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, p := range pts {
		t := p.Dot(dir)
		lo, hi = math.Min(lo, t), math.Max(hi, t)
	}
	return lo, hi, true
}
