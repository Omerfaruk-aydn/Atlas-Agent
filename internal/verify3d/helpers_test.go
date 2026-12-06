package verify3d

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// cubeTris are the 12 outward-facing (counter-clockwise) triangles of a unit
// cube whose vertex i sits at (i&1, i>>1&1, i>>2&1).
var cubeTris = [12][3]int32{
	{0, 2, 1}, {1, 2, 3}, // -z
	{4, 5, 6}, {5, 7, 6}, // +z
	{0, 1, 5}, {0, 5, 4}, // -y
	{2, 6, 7}, {2, 7, 3}, // +y
	{0, 4, 6}, {0, 6, 2}, // -x
	{1, 3, 7}, {1, 7, 5}, // +x
}

// addBox appends an axis-aligned box with outward faces.
func addBox(m *Mesh, lo, size Vec3, part int32) {
	base := int32(len(m.Vertices))
	for i := range 8 {
		m.Vertices = append(m.Vertices, Vec3{
			lo[0] + float64(i&1)*size[0],
			lo[1] + float64(i>>1&1)*size[1],
			lo[2] + float64(i>>2&1)*size[2],
		})
	}
	for _, t := range cubeTris {
		m.Tris = append(m.Tris, Tri{V: [3]int32{base + t[0], base + t[1], base + t[2]}, Part: part})
	}
}

func boxMesh(lo, size Vec3) *Mesh {
	m := &Mesh{Up: "z"}
	addBox(m, lo, size, -1)
	return m
}

func unitCube() *Mesh { return boxMesh(Vec3{}, Vec3{1, 1, 1}) }

func flipTri(t *Tri) { t.V[1], t.V[2] = t.V[2], t.V[1] }

// gltfBuffer packs a cube's positions (float32) and indices (uint16).
func gltfBuffer() []byte {
	var buf bytes.Buffer
	for i := range 8 {
		for _, c := range []float32{float32(i & 1), float32(i >> 1 & 1), float32(i >> 2 & 1)} {
			_ = binary.Write(&buf, binary.LittleEndian, c)
		}
	}
	for _, t := range cubeTris {
		for _, i := range t {
			_ = binary.Write(&buf, binary.LittleEndian, uint16(i))
		}
	}
	return buf.Bytes()
}

// gltfJSON builds a glTF whose single mesh is the unit cube; nodes is the
// raw JSON array of nodes and scene the root node indexes.
func gltfJSON(nodes string, roots string, embedded bool) []byte {
	bin := gltfBuffer()
	uri := ""
	if !embedded {
		uri = fmt.Sprintf(`"uri":"data:application/octet-stream;base64,%s",`, base64.StdEncoding.EncodeToString(bin))
	}
	doc := fmt.Sprintf(`{
 "asset":{"version":"2.0"},
 "scene":0,
 "scenes":[{"nodes":%s}],
 "nodes":%s,
 "meshes":[{"name":"CubeMesh","primitives":[{"attributes":{"POSITION":0},"indices":1}]}],
 "accessors":[
  {"bufferView":0,"componentType":5126,"count":8,"type":"VEC3"},
  {"bufferView":1,"componentType":5123,"count":36,"type":"SCALAR"}],
 "bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":96},{"buffer":0,"byteOffset":96,"byteLength":72}],
 "buffers":[{%s"byteLength":%d}]}`, roots, nodes, uri, len(bin))
	return []byte(doc)
}

func glbOf(doc []byte, bin []byte) []byte {
	pad := func(b []byte, fill byte) []byte {
		for len(b)%4 != 0 {
			b = append(b, fill)
		}
		return b
	}
	j := pad(append([]byte(nil), doc...), ' ')
	bn := pad(append([]byte(nil), bin...), 0)
	var out bytes.Buffer
	out.WriteString("glTF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, uint32(12+8+len(j)+8+len(bn)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(j)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A))
	out.Write(j)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(bn)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942))
	out.Write(bn)
	return out.Bytes()
}

// binarySTL encodes the mesh as binary STL with computed facet normals.
func binarySTL(m *Mesh, flipNormals bool) []byte {
	var buf bytes.Buffer
	header := make([]byte, 80)
	copy(header, "binary stl test")
	buf.Write(header)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(m.Tris)))
	for _, t := range m.Tris {
		p0, p1, p2 := m.Vertices[t.V[0]], m.Vertices[t.V[1]], m.Vertices[t.V[2]]
		n := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		if flipNormals {
			n = n.Scale(-1)
		}
		for _, v := range []Vec3{n, p0, p1, p2} {
			for _, c := range v {
				_ = binary.Write(&buf, binary.LittleEndian, float32(c))
			}
		}
		_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	}
	return buf.Bytes()
}

// asciiSTL encodes the mesh as ASCII STL.
func asciiSTL(m *Mesh, name string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "solid %s\n", name)
	for _, t := range m.Tris {
		p0, p1, p2 := m.Vertices[t.V[0]], m.Vertices[t.V[1]], m.Vertices[t.V[2]]
		n := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		fmt.Fprintf(&b, "  facet normal %g %g %g\n    outer loop\n", n[0], n[1], n[2])
		for _, p := range []Vec3{p0, p1, p2} {
			fmt.Fprintf(&b, "      vertex %g %g %g\n", p[0], p[1], p[2])
		}
		b.WriteString("    endloop\n  endfacet\n")
	}
	fmt.Fprintf(&b, "endsolid %s\n", name)
	return []byte(b.String())
}

func mustJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

func nan() float64 { return math.NaN() }
