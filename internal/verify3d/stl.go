package verify3d

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const stlHeader = 84

// loadSTL reads binary or ASCII STL. STL has no units and no up axis; both
// are left to the spec (the usual convention is Z-up).
func loadSTL(data []byte) (*Mesh, error) {
	m := &Mesh{Format: "stl", Up: "z"}
	if isBinarySTL(data) {
		return m, parseBinarySTL(m, data)
	}
	return m, parseASCIISTL(m, data)
}

func isBinarySTL(data []byte) bool {
	if len(data) < stlHeader {
		return false
	}
	n := int64(binary.LittleEndian.Uint32(data[80:84]))
	if int64(len(data)) == stlHeader+n*50 {
		return true
	}
	// A header starting with "solid" and facet keywords later is ASCII even
	// when the size happens to be close; otherwise assume binary.
	head := bytes.TrimLeft(data[:min(len(data), 512)], " \t\r\n")
	if len(head) >= 5 && bytes.EqualFold(head[:5], []byte("solid")) && bytes.Contains(bytes.ToLower(data[:min(len(data), 4096)]), []byte("facet")) {
		return false
	}
	return true
}

func parseBinarySTL(m *Mesh, data []byte) error {
	n := int64(binary.LittleEndian.Uint32(data[80:84]))
	if int64(len(data)) < stlHeader+n*50 {
		return fmt.Errorf("binary STL declares %d triangles but holds only %d bytes of them", n, len(data)-stlHeader)
	}
	if n == 0 {
		return nil
	}
	name := strings.TrimRight(strings.TrimSpace(string(bytes.TrimRight(data[:80], "\x00"))), "\x00")
	part := int32(-1)
	if strings.HasPrefix(strings.ToLower(name), "solid ") && len(name) > 6 {
		part = m.part(name[6:])
	}
	m.Vertices = make([]Vec3, 0, n*3)
	m.Tris = make([]Tri, 0, n)
	f32 := func(b []byte) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))) }
	for i := range n {
		rec := data[stlHeader+i*50 : stlHeader+i*50+50]
		t := Tri{Part: part}
		t.Normal = Vec3{f32(rec[0:]), f32(rec[4:]), f32(rec[8:])}
		t.HasNormal = t.Normal.Finite() && t.Normal.Len() > 0
		base := int32(len(m.Vertices))
		for k := range 3 {
			o := 12 + k*12
			m.Vertices = append(m.Vertices, Vec3{f32(rec[o:]), f32(rec[o+4:]), f32(rec[o+8:])})
			t.V[k] = base + int32(k)
		}
		m.Tris = append(m.Tris, t)
	}
	return nil
}

func parseASCIISTL(m *Mesh, data []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	part := int32(-1)
	var (
		normal    Vec3
		hasNormal bool
		verts     []Vec3
		inFacet   bool
		line      int
	)
	num := func(s string) (float64, error) { return strconv.ParseFloat(s, 64) }
	for sc.Scan() {
		line++
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "solid":
			if len(f) > 1 {
				part = m.part(strings.Join(f[1:], " "))
			}
		case "facet":
			inFacet, verts, hasNormal = true, verts[:0], false
			if len(f) >= 5 && strings.EqualFold(f[1], "normal") {
				var n Vec3
				ok := true
				for k := range 3 {
					v, err := num(f[2+k])
					if err != nil {
						ok = false
						break
					}
					n[k] = v
				}
				if ok && n.Finite() && n.Len() > 0 {
					normal, hasNormal = n, true
				}
			}
		case "vertex":
			if !inFacet || len(f) < 4 {
				return fmt.Errorf("line %d: vertex outside a facet or with fewer than 3 coordinates", line)
			}
			var v Vec3
			for k := range 3 {
				x, err := num(f[1+k])
				if err != nil {
					return fmt.Errorf("line %d: bad vertex coordinate %q", line, f[1+k])
				}
				v[k] = x
			}
			verts = append(verts, v)
		case "endfacet":
			if len(verts) != 3 {
				return fmt.Errorf("line %d: facet with %d vertices (need 3)", line, len(verts))
			}
			base := int32(len(m.Vertices))
			m.Vertices = append(m.Vertices, verts...)
			m.Tris = append(m.Tris, Tri{V: [3]int32{base, base + 1, base + 2}, Part: part, Normal: normal, HasNormal: hasNormal})
			inFacet = false
		}
	}
	return sc.Err()
}
