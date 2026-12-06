package verify3d

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type gltfDoc struct {
	Scene  *int `json:"scene"`
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes []struct {
		Name        string    `json:"name"`
		Mesh        *int      `json:"mesh"`
		Children    []int     `json:"children"`
		Matrix      []float64 `json:"matrix"`
		Translation []float64 `json:"translation"`
		Rotation    []float64 `json:"rotation"`
		Scale       []float64 `json:"scale"`
	} `json:"nodes"`
	Meshes []struct {
		Name       string `json:"name"`
		Primitives []struct {
			Attributes map[string]int  `json:"attributes"`
			Indices    *int            `json:"indices"`
			Mode       *int            `json:"mode"`
			Extensions json.RawMessage `json:"extensions"`
		} `json:"primitives"`
	} `json:"meshes"`
	Accessors []struct {
		BufferView    *int   `json:"bufferView"`
		ByteOffset    int    `json:"byteOffset"`
		ComponentType int    `json:"componentType"`
		Normalized    bool   `json:"normalized"`
		Count         int    `json:"count"`
		Type          string `json:"type"`
		Sparse        *struct {
			Count   int `json:"count"`
			Indices struct {
				BufferView    int `json:"bufferView"`
				ByteOffset    int `json:"byteOffset"`
				ComponentType int `json:"componentType"`
			} `json:"indices"`
			Values struct {
				BufferView int `json:"bufferView"`
				ByteOffset int `json:"byteOffset"`
			} `json:"values"`
		} `json:"sparse"`
	} `json:"accessors"`
	BufferViews []struct {
		Buffer     int             `json:"buffer"`
		ByteOffset int             `json:"byteOffset"`
		ByteLength int             `json:"byteLength"`
		ByteStride int             `json:"byteStride"`
		Extensions json.RawMessage `json:"extensions"`
	} `json:"bufferViews"`
	Buffers []struct {
		URI        string `json:"uri"`
		ByteLength int    `json:"byteLength"`
	} `json:"buffers"`
	ExtensionsRequired []string `json:"extensionsRequired"`
}

type gltfLoader struct {
	doc     gltfDoc
	buffers [][]byte
	mesh    *Mesh
	// base maps a gltf mesh index and primitive to vertex ranges already
	// appended, so a mesh instanced by several nodes is read once.
	cache map[[2]int]*primData
}

type primData struct {
	pos     []Vec3
	nrm     []Vec3
	indices []int
}

const maxGLTFDepth = 256

// loadGLTF reads glTF 2.0 JSON or binary GLB, applying node transforms.
func loadGLTF(data []byte, dir string, glb bool) (*Mesh, error) {
	var jsonData, bin []byte
	if glb || bytes.HasPrefix(data, []byte("glTF")) {
		var err error
		if jsonData, bin, err = splitGLB(data); err != nil {
			return nil, err
		}
		glb = true
	} else {
		jsonData = data
	}
	l := &gltfLoader{cache: map[[2]int]*primData{}}
	if err := json.Unmarshal(jsonData, &l.doc); err != nil {
		return nil, fmt.Errorf("invalid glTF JSON: %w", err)
	}
	for _, ext := range l.doc.ExtensionsRequired {
		switch ext {
		case "KHR_draco_mesh_compression", "EXT_meshopt_compression":
			return nil, fmt.Errorf("the model requires %s, which is not supported; decompress it first (for example gltf-transform copy in.glb out.glb)", ext)
		}
	}
	format := "gltf"
	if glb {
		format = "glb"
	}
	l.mesh = &Mesh{Format: format, Up: "y", Units: "m"}
	if err := l.loadBuffers(bin, dir); err != nil {
		return nil, err
	}
	for i := range l.doc.BufferViews {
		if len(l.doc.BufferViews[i].Extensions) > 0 && bytes.Contains(l.doc.BufferViews[i].Extensions, []byte("EXT_meshopt_compression")) {
			return nil, errors.New("the model uses EXT_meshopt_compression, which is not supported; decompress it first")
		}
	}
	roots := l.roots()
	identity := identityMat()
	visiting := map[int]bool{}
	for _, n := range roots {
		if err := l.visit(n, identity, 0, visiting); err != nil {
			return nil, err
		}
	}
	return l.mesh, nil
}

func splitGLB(data []byte) (jsonChunk, bin []byte, err error) {
	if len(data) < 20 || string(data[:4]) != "glTF" {
		return nil, nil, errors.New("not a GLB file (missing glTF header)")
	}
	if v := binary.LittleEndian.Uint32(data[4:8]); v != 2 {
		return nil, nil, fmt.Errorf("unsupported GLB version %d (need 2)", v)
	}
	total := int(binary.LittleEndian.Uint32(data[8:12]))
	if total > len(data) {
		return nil, nil, fmt.Errorf("GLB header says %d bytes but the file has %d", total, len(data))
	}
	data = data[:total]
	off := 12
	for off+8 <= len(data) {
		n := int(binary.LittleEndian.Uint32(data[off : off+4]))
		kind := binary.LittleEndian.Uint32(data[off+4 : off+8])
		off += 8
		if n < 0 || off+n > len(data) {
			return nil, nil, errors.New("GLB chunk runs past the end of the file")
		}
		switch kind {
		case 0x4E4F534A:
			if jsonChunk == nil {
				jsonChunk = data[off : off+n]
			}
		case 0x004E4942:
			if bin == nil {
				bin = data[off : off+n]
			}
		}
		off += (n + 3) &^ 3
	}
	if jsonChunk == nil {
		return nil, nil, errors.New("GLB has no JSON chunk")
	}
	return jsonChunk, bin, nil
}

func (l *gltfLoader) loadBuffers(bin []byte, dir string) error {
	for i, b := range l.doc.Buffers {
		switch {
		case b.URI == "":
			if i != 0 || bin == nil {
				return fmt.Errorf("buffer %d has no uri and no GLB binary chunk", i)
			}
			l.buffers = append(l.buffers, bin)
		case strings.HasPrefix(b.URI, "data:"):
			comma := strings.IndexByte(b.URI, ',')
			if comma < 0 || !strings.HasSuffix(b.URI[:comma], ";base64") {
				return fmt.Errorf("buffer %d: only base64 data URIs are supported", i)
			}
			raw, err := base64.StdEncoding.DecodeString(b.URI[comma+1:])
			if err != nil {
				return fmt.Errorf("buffer %d: %w", i, err)
			}
			l.buffers = append(l.buffers, raw)
		default:
			if dir == "" {
				return fmt.Errorf("buffer %d is the external file %q, which cannot be read from memory", i, b.URI)
			}
			name, err := url.PathUnescape(b.URI)
			if err != nil || strings.Contains(name, "://") || filepath.IsAbs(name) || strings.HasPrefix(name, "/") {
				return fmt.Errorf("buffer %d: unsupported uri %q", i, b.URI)
			}
			raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
			if err != nil {
				return fmt.Errorf("buffer %d: %w", i, err)
			}
			l.buffers = append(l.buffers, raw)
		}
		if b.ByteLength > len(l.buffers[i]) {
			return fmt.Errorf("buffer %d is shorter (%d bytes) than its byteLength %d", i, len(l.buffers[i]), b.ByteLength)
		}
	}
	return nil
}

// roots returns the node indexes to traverse: the default scene, the first
// scene, or every node that is nobody's child.
func (l *gltfLoader) roots() []int {
	if len(l.doc.Scenes) > 0 {
		s := 0
		if l.doc.Scene != nil && *l.doc.Scene >= 0 && *l.doc.Scene < len(l.doc.Scenes) {
			s = *l.doc.Scene
		}
		return l.doc.Scenes[s].Nodes
	}
	child := make([]bool, len(l.doc.Nodes))
	for _, n := range l.doc.Nodes {
		for _, c := range n.Children {
			if c >= 0 && c < len(child) {
				child[c] = true
			}
		}
	}
	var out []int
	for i := range l.doc.Nodes {
		if !child[i] {
			out = append(out, i)
		}
	}
	return out
}

type mat4 [16]float64 // Column-major, as in glTF.

func identityMat() mat4 { return mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1} }

func (a mat4) mul(b mat4) mat4 {
	var out mat4
	for c := range 4 {
		for r := range 4 {
			var s float64
			for k := range 4 {
				s += a[k*4+r] * b[c*4+k]
			}
			out[c*4+r] = s
		}
	}
	return out
}

func (a mat4) point(v Vec3) Vec3 {
	return Vec3{
		a[0]*v[0] + a[4]*v[1] + a[8]*v[2] + a[12],
		a[1]*v[0] + a[5]*v[1] + a[9]*v[2] + a[13],
		a[2]*v[0] + a[6]*v[1] + a[10]*v[2] + a[14],
	}
}

// det3 is the determinant of the upper-left 3x3 block; a negative value means
// the transform mirrors, which reverses triangle winding.
func (a mat4) det3() float64 {
	return a[0]*(a[5]*a[10]-a[9]*a[6]) - a[4]*(a[1]*a[10]-a[9]*a[2]) + a[8]*(a[1]*a[6]-a[5]*a[2])
}

// normal transforms a direction by the inverse transpose of the 3x3 block,
// which is the cofactor matrix up to a positive scale (for a positive
// determinant) and so needs no inversion.
func (a mat4) normal(n Vec3) Vec3 {
	c0 := Vec3{a[0], a[1], a[2]}
	c1 := Vec3{a[4], a[5], a[6]}
	c2 := Vec3{a[8], a[9], a[10]}
	// Rows of the cofactor matrix are the cross products of the columns.
	r0, r1, r2 := c1.Cross(c2), c2.Cross(c0), c0.Cross(c1)
	out := r0.Scale(n[0]).Add(r1.Scale(n[1])).Add(r2.Scale(n[2]))
	if a.det3() < 0 {
		out = out.Scale(-1)
	}
	return out.Norm()
}

func trsMat(t, r, s []float64) mat4 {
	tx, ty, tz := 0.0, 0.0, 0.0
	if len(t) == 3 {
		tx, ty, tz = t[0], t[1], t[2]
	}
	sx, sy, sz := 1.0, 1.0, 1.0
	if len(s) == 3 {
		sx, sy, sz = s[0], s[1], s[2]
	}
	x, y, z, w := 0.0, 0.0, 0.0, 1.0
	if len(r) == 4 {
		x, y, z, w = r[0], r[1], r[2], r[3]
		if n := math.Sqrt(x*x + y*y + z*z + w*w); n > 0 {
			x, y, z, w = x/n, y/n, z/n, w/n
		}
	}
	return mat4{
		(1 - 2*(y*y+z*z)) * sx, (2 * (x*y + z*w)) * sx, (2 * (x*z - y*w)) * sx, 0,
		(2 * (x*y - z*w)) * sy, (1 - 2*(x*x+z*z)) * sy, (2 * (y*z + x*w)) * sy, 0,
		(2 * (x*z + y*w)) * sz, (2 * (y*z - x*w)) * sz, (1 - 2*(x*x+y*y)) * sz, 0,
		tx, ty, tz, 1,
	}
}

func (l *gltfLoader) visit(idx int, parent mat4, depth int, visiting map[int]bool) error {
	if idx < 0 || idx >= len(l.doc.Nodes) {
		return fmt.Errorf("node index %d is out of range", idx)
	}
	if depth > maxGLTFDepth || visiting[idx] {
		return fmt.Errorf("node %d is part of a cycle or nested deeper than %d levels", idx, maxGLTFDepth)
	}
	visiting[idx] = true
	defer delete(visiting, idx)
	n := l.doc.Nodes[idx]
	local := trsMat(n.Translation, n.Rotation, n.Scale)
	if len(n.Matrix) == 16 {
		copy(local[:], n.Matrix)
	}
	world := parent.mul(local)
	if n.Mesh != nil {
		mi := *n.Mesh
		if mi < 0 || mi >= len(l.doc.Meshes) {
			return fmt.Errorf("node %d references missing mesh %d", idx, mi)
		}
		name := n.Name
		if name == "" {
			name = l.doc.Meshes[mi].Name
		}
		if name == "" {
			name = fmt.Sprintf("node%d", idx)
		}
		if err := l.addMesh(mi, world, l.mesh.part(name)); err != nil {
			return err
		}
	}
	for _, c := range n.Children {
		if err := l.visit(c, world, depth+1, visiting); err != nil {
			return err
		}
	}
	return nil
}

func (l *gltfLoader) addMesh(mi int, world mat4, part int32) error {
	mirrored := world.det3() < 0
	for pi, prim := range l.doc.Meshes[mi].Primitives {
		for ext := range rawKeys(prim.Extensions) {
			if ext == "KHR_draco_mesh_compression" {
				return errors.New("a primitive uses KHR_draco_mesh_compression, which is not supported; decompress the model first")
			}
		}
		mode := 4
		if prim.Mode != nil {
			mode = *prim.Mode
		}
		if mode < 4 || mode > 6 {
			l.mesh.warnf("glTF points and lines (primitive mode %d) are ignored", mode)
			continue
		}
		pd, err := l.primitive(mi, pi)
		if err != nil {
			return fmt.Errorf("mesh %d primitive %d: %w", mi, pi, err)
		}
		if pd == nil {
			continue
		}
		base := int32(len(l.mesh.Vertices))
		for _, p := range pd.pos {
			l.mesh.Vertices = append(l.mesh.Vertices, world.point(p))
		}
		var tris [][3]int
		idx := pd.indices
		switch mode {
		case 4:
			for i := 0; i+2 < len(idx); i += 3 {
				tris = append(tris, [3]int{idx[i], idx[i+1], idx[i+2]})
			}
		case 5:
			for i := 0; i+2 < len(idx); i++ {
				if i%2 == 0 {
					tris = append(tris, [3]int{idx[i], idx[i+1], idx[i+2]})
				} else {
					tris = append(tris, [3]int{idx[i+1], idx[i], idx[i+2]})
				}
			}
		case 6:
			for i := 1; i+1 < len(idx); i++ {
				tris = append(tris, [3]int{idx[0], idx[i], idx[i+1]})
			}
		}
		for _, t := range tris {
			tri := Tri{Part: part}
			for k := range 3 {
				tri.V[k] = base + int32(t[k])
			}
			if mirrored {
				tri.V[1], tri.V[2] = tri.V[2], tri.V[1]
			}
			if len(pd.nrm) == len(pd.pos) {
				sum := world.normal(pd.nrm[t[0]]).Add(world.normal(pd.nrm[t[1]])).Add(world.normal(pd.nrm[t[2]]))
				if sum.Finite() && sum.Len() > 0 {
					tri.Normal, tri.HasNormal = sum.Norm(), true
				}
			}
			l.mesh.Tris = append(l.mesh.Tris, tri)
		}
	}
	return nil
}

func rawKeys(raw json.RawMessage) map[string]struct{} {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	out := make(map[string]struct{}, len(m))
	for k := range m {
		out[k] = struct{}{}
	}
	return out
}

func (l *gltfLoader) primitive(mi, pi int) (*primData, error) {
	key := [2]int{mi, pi}
	if pd, ok := l.cache[key]; ok {
		return pd, nil
	}
	prim := l.doc.Meshes[mi].Primitives[pi]
	posAcc, ok := prim.Attributes["POSITION"]
	if !ok {
		return nil, nil
	}
	flat, comps, err := l.readAccessor(posAcc)
	if err != nil {
		return nil, err
	}
	if comps != 3 {
		return nil, fmt.Errorf("POSITION must be VEC3, accessor %d has %d components", posAcc, comps)
	}
	pd := &primData{pos: make([]Vec3, len(flat)/3)}
	for i := range pd.pos {
		pd.pos[i] = Vec3{flat[i*3], flat[i*3+1], flat[i*3+2]}
	}
	if na, ok := prim.Attributes["NORMAL"]; ok {
		nf, nc, err := l.readAccessor(na)
		if err == nil && nc == 3 && len(nf)/3 == len(pd.pos) {
			pd.nrm = make([]Vec3, len(pd.pos))
			for i := range pd.nrm {
				pd.nrm[i] = Vec3{nf[i*3], nf[i*3+1], nf[i*3+2]}
			}
		}
	}
	if prim.Indices != nil {
		raw, c, err := l.readAccessor(*prim.Indices)
		if err != nil {
			return nil, err
		}
		if c != 1 {
			return nil, errors.New("indices must be SCALAR")
		}
		pd.indices = make([]int, len(raw))
		for i, v := range raw {
			pd.indices[i] = int(v)
			if pd.indices[i] < 0 || pd.indices[i] >= len(pd.pos) {
				return nil, fmt.Errorf("index %d is outside the %d vertices", pd.indices[i], len(pd.pos))
			}
		}
	} else {
		pd.indices = make([]int, len(pd.pos))
		for i := range pd.indices {
			pd.indices[i] = i
		}
	}
	l.cache[key] = pd
	return pd, nil
}

var componentSize = map[int]int{5120: 1, 5121: 1, 5122: 2, 5123: 2, 5125: 4, 5126: 4}

var typeComponents = map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4, "MAT2": 4, "MAT3": 9, "MAT4": 16}

// readAccessor returns the accessor's values flattened, and the number of
// components per element.
func (l *gltfLoader) readAccessor(i int) ([]float64, int, error) {
	if i < 0 || i >= len(l.doc.Accessors) {
		return nil, 0, fmt.Errorf("accessor %d does not exist", i)
	}
	a := l.doc.Accessors[i]
	comps, ok := typeComponents[a.Type]
	if !ok {
		return nil, 0, fmt.Errorf("accessor %d has unknown type %q", i, a.Type)
	}
	size, ok := componentSize[a.ComponentType]
	if !ok {
		return nil, 0, fmt.Errorf("accessor %d has unknown component type %d", i, a.ComponentType)
	}
	if a.Count < 0 || a.Count > 1<<28 {
		return nil, 0, fmt.Errorf("accessor %d has an unreasonable count %d", i, a.Count)
	}
	out := make([]float64, a.Count*comps)
	if a.BufferView != nil {
		view, stride, err := l.view(*a.BufferView)
		if err != nil {
			return nil, 0, err
		}
		elem := comps * size
		if stride == 0 {
			stride = elem
		}
		if stride < elem {
			return nil, 0, fmt.Errorf("accessor %d: byteStride %d is smaller than one element (%d)", i, stride, elem)
		}
		if a.Count > 0 && a.ByteOffset+(a.Count-1)*stride+elem > len(view) {
			return nil, 0, fmt.Errorf("accessor %d reads past its buffer view", i)
		}
		for e := range a.Count {
			base := a.ByteOffset + e*stride
			for c := range comps {
				out[e*comps+c] = decodeComponent(view[base+c*size:], a.ComponentType, a.Normalized)
			}
		}
	}
	if a.Sparse != nil && a.Sparse.Count > 0 {
		sp := a.Sparse
		iv, _, err := l.view(sp.Indices.BufferView)
		if err != nil {
			return nil, 0, err
		}
		vv, _, err := l.view(sp.Values.BufferView)
		if err != nil {
			return nil, 0, err
		}
		isz, ok := componentSize[sp.Indices.ComponentType]
		if !ok || sp.Indices.ComponentType == 5126 {
			return nil, 0, fmt.Errorf("accessor %d: bad sparse index type %d", i, sp.Indices.ComponentType)
		}
		if sp.Indices.ByteOffset+sp.Count*isz > len(iv) || sp.Values.ByteOffset+sp.Count*comps*size > len(vv) {
			return nil, 0, fmt.Errorf("accessor %d: sparse data runs past its buffer view", i)
		}
		for s := range sp.Count {
			at := int(decodeComponent(iv[sp.Indices.ByteOffset+s*isz:], sp.Indices.ComponentType, false))
			if at < 0 || at >= a.Count {
				return nil, 0, fmt.Errorf("accessor %d: sparse index %d is out of range", i, at)
			}
			for c := range comps {
				out[at*comps+c] = decodeComponent(vv[sp.Values.ByteOffset+(s*comps+c)*size:], a.ComponentType, a.Normalized)
			}
		}
	}
	return out, comps, nil
}

func (l *gltfLoader) view(i int) ([]byte, int, error) {
	if i < 0 || i >= len(l.doc.BufferViews) {
		return nil, 0, fmt.Errorf("buffer view %d does not exist", i)
	}
	bv := l.doc.BufferViews[i]
	if bv.Buffer < 0 || bv.Buffer >= len(l.buffers) {
		return nil, 0, fmt.Errorf("buffer view %d references missing buffer %d", i, bv.Buffer)
	}
	buf := l.buffers[bv.Buffer]
	if bv.ByteOffset < 0 || bv.ByteLength < 0 || bv.ByteOffset+bv.ByteLength > len(buf) {
		return nil, 0, fmt.Errorf("buffer view %d runs past its buffer", i)
	}
	return buf[bv.ByteOffset : bv.ByteOffset+bv.ByteLength], bv.ByteStride, nil
}

func decodeComponent(b []byte, ct int, normalized bool) float64 {
	switch ct {
	case 5126:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	case 5125:
		return float64(binary.LittleEndian.Uint32(b))
	case 5123:
		v := float64(binary.LittleEndian.Uint16(b))
		if normalized {
			return v / 65535
		}
		return v
	case 5122:
		v := float64(int16(binary.LittleEndian.Uint16(b)))
		if normalized {
			return math.Max(v/32767, -1)
		}
		return v
	case 5121:
		v := float64(b[0])
		if normalized {
			return v / 255
		}
		return v
	case 5120:
		v := float64(int8(b[0]))
		if normalized {
			return math.Max(v/127, -1)
		}
		return v
	}
	return 0
}
