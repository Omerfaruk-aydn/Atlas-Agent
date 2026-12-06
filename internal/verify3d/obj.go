package verify3d

import (
	"bufio"
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// loadOBJ reads Wavefront OBJ geometry: v, vn, f (with negative indices),
// o and g names. Polygons are fan-triangulated, which is exact for convex
// faces. Materials, texture coordinates and curves are ignored.
func loadOBJ(data []byte) (*Mesh, error) {
	m := &Mesh{Format: "obj", Up: "z"}
	var normals []Vec3
	object, group := "", ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	line := 0
	var pending string
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if strings.HasSuffix(text, "\\") {
			pending += strings.TrimSuffix(text, "\\") + " "
			continue
		}
		text = pending + text
		pending = ""
		if i := strings.IndexByte(text, '#'); i >= 0 {
			text = strings.TrimSpace(text[:i])
		}
		if text == "" {
			continue
		}
		f := strings.Fields(text)
		switch f[0] {
		case "v":
			if len(f) < 4 {
				return nil, fmt.Errorf("line %d: vertex needs 3 coordinates", line)
			}
			v, err := parseVec(f[1:4])
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", line, err)
			}
			m.Vertices = append(m.Vertices, v)
		case "vn":
			if len(f) < 4 {
				return nil, fmt.Errorf("line %d: normal needs 3 components", line)
			}
			v, err := parseVec(f[1:4])
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", line, err)
			}
			normals = append(normals, v)
		case "o":
			object = strings.Join(f[1:], " ")
		case "g":
			group = strings.Join(f[1:], " ")
		case "f":
			if len(f) < 4 {
				return nil, fmt.Errorf("line %d: face with fewer than 3 vertices", line)
			}
			idx := make([]int32, 0, len(f)-1)
			nrm := make([]Vec3, 0, len(f)-1)
			haveNormals := true
			for _, ref := range f[1:] {
				vi, ni, err := parseFaceRef(ref, len(m.Vertices), len(normals))
				if err != nil {
					return nil, fmt.Errorf("line %d: %w", line, err)
				}
				idx = append(idx, vi)
				if ni < 0 {
					haveNormals = false
				} else {
					nrm = append(nrm, normals[ni])
				}
			}
			name := group
			if name == "" || strings.EqualFold(name, "default") {
				name = object
			}
			part := m.part(name)
			for k := 1; k+1 < len(idx); k++ {
				t := Tri{V: [3]int32{idx[0], idx[k], idx[k+1]}, Part: part}
				if haveNormals {
					if n := nrm[0].Add(nrm[k]).Add(nrm[k+1]); n.Finite() && n.Len() > 0 {
						t.Normal, t.HasNormal = n.Norm(), true
					}
				}
				m.Tris = append(m.Tris, t)
			}
		case "p", "l":
			m.warnf("OBJ points and lines are ignored")
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return m, nil
}

func parseVec(f []string) (Vec3, error) {
	var v Vec3
	for k := range 3 {
		x, err := strconv.ParseFloat(f[k], 64)
		if err != nil {
			return v, fmt.Errorf("bad number %q", f[k])
		}
		v[k] = x
	}
	return v, nil
}

// parseFaceRef reads "v", "v/vt", "v/vt/vn" or "v//vn" and returns zero-based
// vertex and normal indexes (normal -1 when absent).
func parseFaceRef(ref string, nv, nn int) (int32, int, error) {
	parts := strings.Split(ref, "/")
	resolve := func(s string, count int) (int, error) {
		n, err := strconv.Atoi(s)
		if err != nil || n == 0 {
			return 0, fmt.Errorf("bad index %q", s)
		}
		if n < 0 {
			n = count + n
		} else {
			n--
		}
		if n < 0 || n >= count {
			return 0, fmt.Errorf("index %q is outside the %d defined so far", s, count)
		}
		return n, nil
	}
	vi, err := resolve(parts[0], nv)
	if err != nil {
		return 0, -1, err
	}
	ni := -1
	if len(parts) >= 3 && parts[2] != "" {
		if ni, err = resolve(parts[2], nn); err != nil {
			return 0, -1, err
		}
	}
	return int32(vi), ni, nil
}
