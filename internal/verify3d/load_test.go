package verify3d

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGLTFNodeTransformScale(t *testing.T) {
	t.Parallel()
	nodes := `[{"name":"Body","mesh":0,"scale":[2,3,4],"translation":[10,0,0]}]`
	m, err := LoadBytes("scaled.gltf", gltfJSON(nodes, "[0]", false), "")
	require.NoError(t, err)
	require.Equal(t, "gltf", m.Format)
	require.Equal(t, []string{"Body"}, m.Parts)

	lo, hi, ok := m.Bounds()
	require.True(t, ok)
	require.Equal(t, Vec3{10, 0, 0}, lo)
	require.Equal(t, Vec3{12, 3, 4}, hi)

	// Y-up to Z-up: x stays, depth (y) becomes the old z, height the old y.
	m.Reorient("y", "z")
	a := Analyze(m, Options{})
	require.Equal(t, Vec3{2, 4, 3}, a.Size)
	require.InDelta(t, 24, a.Volume, 1e-9)
	require.False(t, a.Components[0].Inverted, "a proper rotation keeps the faces outward")
}

func TestGLTFHierarchyComposesTransforms(t *testing.T) {
	t.Parallel()
	// Parent scales by 2 and moves up; the child rotates 90 degrees about z
	// and moves along x, so the box ends up 2 wide in the rotated axes.
	half := 0.7071067811865476
	nodes := `[
	  {"name":"Root","scale":[2,2,2],"translation":[0,5,0],"children":[1]},
	  {"name":"Arm","mesh":0,"rotation":[0,0,` + num(half) + `,` + num(half) + `],"scale":[1,3,1],"translation":[1,0,0]}]`
	m, err := LoadBytes("tree.gltf", gltfJSON(nodes, "[0]", false), "")
	require.NoError(t, err)
	lo, hi, _ := m.Bounds()
	// Child local box [0,1]x[0,3]x[0,1] rotated +90 about z becomes x in
	// [-3,0], y in [0,1] and is then shifted by (1,0,0) and scaled by 2.
	require.InDelta(t, -4, lo[0], 1e-6)
	require.InDelta(t, 2, hi[0], 1e-6)
	require.InDelta(t, 5, lo[1], 1e-6)
	require.InDelta(t, 7, hi[1], 1e-6)
	require.InDelta(t, 0, lo[2], 1e-6)
	require.InDelta(t, 2, hi[2], 1e-6)
	a := Analyze(m, Options{})
	require.InDelta(t, 2*2*2*3, a.Volume, 1e-5)
}

func TestGLTFMirroredNodeKeepsOutwardFaces(t *testing.T) {
	t.Parallel()
	nodes := `[{"name":"Mirror","mesh":0,"scale":[-1,1,1]}]`
	m, err := LoadBytes("mirror.gltf", gltfJSON(nodes, "[0]", false), "")
	require.NoError(t, err)
	a := Analyze(m, Options{})
	require.InDelta(t, 1, a.Volume, 1e-12)
	require.False(t, a.Components[0].Inverted)
	require.Zero(t, a.InconsistentEdges)
}

func TestGLTFMatrixNode(t *testing.T) {
	t.Parallel()
	// Column-major translation by (3,4,5).
	nodes := `[{"name":"M","mesh":0,"matrix":[1,0,0,0, 0,1,0,0, 0,0,1,0, 3,4,5,1]}]`
	m, err := LoadBytes("matrix.gltf", gltfJSON(nodes, "[0]", false), "")
	require.NoError(t, err)
	lo, _, _ := m.Bounds()
	require.Equal(t, Vec3{3, 4, 5}, lo)
}

func TestGLBMatchesGLTF(t *testing.T) {
	t.Parallel()
	nodes := `[{"name":"Body","mesh":0,"scale":[2,2,2]}]`
	doc := gltfJSON(nodes, "[0]", true)
	m, err := LoadBytes("body.glb", glbOf(doc, gltfBuffer()), "")
	require.NoError(t, err)
	require.Equal(t, "glb", m.Format)
	require.InDelta(t, 8, Analyze(m, Options{}).Volume, 1e-9)
}

func TestGLTFExternalBufferFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cube.bin"), gltfBuffer(), 0o644))
	doc := string(gltfJSON(`[{"mesh":0}]`, "[0]", false))
	doc = replaceURI(doc, "cube.bin")
	path := filepath.Join(dir, "cube.gltf")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o644))
	m, err := Load(path)
	require.NoError(t, err)
	require.Equal(t, 12, len(m.Tris))
	// Unnamed node falls back to the mesh name.
	require.Equal(t, []string{"CubeMesh"}, m.Parts)
}

func replaceURI(doc, uri string) string {
	start := indexOf(doc, `"uri":"`)
	end := start + len(`"uri":"`)
	for doc[end] != '"' {
		end++
	}
	return doc[:start] + `"uri":"` + uri + doc[end:]
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestGLTFRejectsUnsafeOrBrokenInput(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		doc  string
		want string
	}{
		"absolute uri": {replaceURI(string(gltfJSON(`[{"mesh":0}]`, "[0]", false)), "/etc/passwd"), "unsupported uri"},
		"draco":        {`{"asset":{"version":"2.0"},"extensionsRequired":["KHR_draco_mesh_compression"]}`, "KHR_draco_mesh_compression"},
		"cycle":        {string(gltfJSON(`[{"children":[1]},{"children":[0]}]`, "[0]", false)), "cycle"},
		"bad json":     {`{`, "invalid glTF JSON"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			_, err := LoadBytes("x.gltf", []byte(tc.doc), dir)
			require.ErrorContains(t, err, tc.want)
		})
	}
	_, err := LoadBytes("x.glb", []byte("not a glb file at all, really"), "")
	require.Error(t, err)
}

func TestGLTFQuantizedPositionsAndStrip(t *testing.T) {
	t.Parallel()
	// A normalized-int16 triangle strip of two triangles (a unit square).
	raw := []byte{}
	put16 := func(v int16) { raw = append(raw, byte(v), byte(uint16(v)>>8)) }
	for _, p := range [][3]int16{{0, 0, 0}, {32767, 0, 0}, {0, 32767, 0}, {32767, 32767, 0}} {
		put16(p[0])
		put16(p[1])
		put16(p[2])
		put16(0) // Pad each element to 8 bytes via byteStride.
	}
	doc := `{"asset":{"version":"2.0"},"scenes":[{"nodes":[0]}],"nodes":[{"mesh":0}],
	 "meshes":[{"primitives":[{"attributes":{"POSITION":0},"mode":5}]}],
	 "accessors":[{"bufferView":0,"componentType":5122,"normalized":true,"count":4,"type":"VEC3"}],
	 "bufferViews":[{"buffer":0,"byteLength":32,"byteStride":8}],
	 "buffers":[{"uri":"data:application/octet-stream;base64,` + base64.StdEncoding.EncodeToString(raw) + `","byteLength":32}]}`
	m, err := LoadBytes("strip.gltf", []byte(doc), "")
	require.NoError(t, err)
	require.Len(t, m.Tris, 2)
	a := Analyze(m, Options{})
	require.InDelta(t, 1, a.SurfaceArea, 1e-9)
}

func TestSTLBinaryAndASCIIAgree(t *testing.T) {
	t.Parallel()
	src := boxMesh(Vec3{-1, -1, 0}, Vec3{2, 2, 3})
	bin, err := LoadBytes("box.stl", binarySTL(src, false), "")
	require.NoError(t, err)
	txt, err := LoadBytes("box.stl", asciiSTL(src, "Bracket"), "")
	require.NoError(t, err)
	ab, at := Analyze(bin, Options{}), Analyze(txt, Options{})
	for _, a := range []*Analysis{ab, at} {
		require.Equal(t, 12, a.Triangles)
		require.True(t, a.Watertight)
		require.InDelta(t, 12, a.Volume, 1e-6)
		require.Equal(t, Vec3{2, 2, 3}, a.Size)
		require.Zero(t, a.DeclaredNormalMismatch)
		require.Equal(t, 12, a.DeclaredNormalFaces)
	}
	require.Equal(t, []string{"Bracket"}, txt.Parts)
}

func TestSTLDeclaredNormalsAgainstWinding(t *testing.T) {
	t.Parallel()
	m, err := LoadBytes("flipped.stl", binarySTL(unitCube(), true), "")
	require.NoError(t, err)
	a := Analyze(m, Options{})
	require.Equal(t, 12, a.DeclaredNormalMismatch)
	require.Equal(t, StatusFail, statusOf(t, Evaluate(&Spec{}, a), "consistent_normals"))
}

func TestSTLErrors(t *testing.T) {
	t.Parallel()
	good := binarySTL(unitCube(), false)
	_, err := LoadBytes("cut.stl", good[:len(good)-100], "")
	require.ErrorContains(t, err, "declares 12 triangles")
	_, err = LoadBytes("bad.stl", []byte("solid x\nfacet normal 0 0 1\nvertex a b c\n"), "")
	require.ErrorContains(t, err, "bad vertex")
}

func TestOBJQuadsNegativeIndicesAndParts(t *testing.T) {
	t.Parallel()
	obj := `# a cube made of quads
o Crate
v 0 0 0
v 1 0 0
v 0 1 0
v 1 1 0
v 0 0 1
v 1 0 1
v 0 1 1
v 1 1 1
f 1 3 4 2
f 5 6 8 7
f 1 2 6 5
f 3 7 8 4
f 1 5 7 3
f 2 4 8 6
g Lid
v 0 0 2
v 1 0 2
v 0 1 2
f -3 -2 -1
`
	m, err := LoadBytes("crate.obj", []byte(obj), "")
	require.NoError(t, err)
	require.Len(t, m.Tris, 13, "six quads fan into twelve triangles plus the lid")
	require.Equal(t, []string{"Crate", "Lid"}, m.Parts)
	a := Analyze(m, Options{})
	require.Len(t, a.Parts, 2)
	require.Equal(t, 12, a.Parts[0].Triangles)
}

func TestOBJVertexNormalsFeedDeclaredNormals(t *testing.T) {
	t.Parallel()
	obj := "v 0 0 0\nv 1 0 0\nv 0 1 0\nvn 0 0 -1\nf 1//1 2//1 3//1\n"
	m, err := LoadBytes("tri.obj", []byte(obj), "")
	require.NoError(t, err)
	a := Analyze(m, Options{})
	require.Equal(t, 1, a.DeclaredNormalFaces)
	require.Equal(t, 1, a.DeclaredNormalMismatch)
}

func TestOBJErrorsNameTheLine(t *testing.T) {
	t.Parallel()
	_, err := LoadBytes("bad.obj", []byte("v 0 0 0\nf 1 2 9\n"), "")
	require.ErrorContains(t, err, "line 2")
}

func TestUnsupportedFormatAndEmptyFile(t *testing.T) {
	t.Parallel()
	_, err := LoadBytes("model.fbx", []byte("x"), "")
	require.ErrorContains(t, err, "unsupported model format")
	_, err = LoadBytes("empty.obj", []byte("v 0 0 0\n"), "")
	require.ErrorContains(t, err, "no triangles")
}

func TestUnitFactorAndFileSetup(t *testing.T) {
	t.Parallel()
	f, err := UnitFactor("m", "mm")
	require.NoError(t, err)
	require.InDelta(t, 1000, f, 1e-9)
	_, err = UnitFactor("parsec", "m")
	require.Error(t, err)

	// STL in millimetres checked against a spec in millimetres: no scaling.
	stl, _ := LoadBytes("p.stl", binarySTL(unitCube(), false), "")
	scale, up, err := (&Spec{Units: "mm"}).FileSetup(stl)
	require.NoError(t, err)
	require.Equal(t, 1.0, scale)
	require.Equal(t, "z", up)

	// glTF is metres; a millimetre spec scales by 1000 and converts Y-up.
	g, _ := LoadBytes("g.gltf", gltfJSON(`[{"mesh":0}]`, "[0]", false), "")
	scale, up, err = (&Spec{Units: "mm"}).FileSetup(g)
	require.NoError(t, err)
	require.InDelta(t, 1000, scale, 1e-9)
	require.Equal(t, "y", up)
	_, _, err = (&Spec{FileUnits: "mm"}).FileSetup(g)
	require.ErrorContains(t, err, "always uses m")
}
