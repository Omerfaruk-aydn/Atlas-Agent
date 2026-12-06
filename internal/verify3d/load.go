package verify3d

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MaxModelBytes is the largest model file Load reads.
const MaxModelBytes = 512 << 20

// Load reads a glTF (.gltf/.glb), STL or OBJ file. External glTF buffers are
// resolved relative to the file.
func Load(path string) (*Mesh, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a folder, not a model file", path)
	}
	if info.Size() > MaxModelBytes {
		return nil, fmt.Errorf("%s is %d MiB; models over %d MiB are not loaded", path, info.Size()>>20, MaxModelBytes>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m, err := LoadBytes(filepath.Base(path), data, filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return m, nil
}

// LoadBytes parses a model from memory. The format comes from the extension
// of name; dir is where relative glTF buffer files are looked up ("" refuses
// them).
func LoadBytes(name string, data []byte, dir string) (*Mesh, error) {
	var (
		m   *Mesh
		err error
	)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".gltf":
		m, err = loadGLTF(data, dir, false)
	case ".glb":
		m, err = loadGLTF(data, dir, true)
	case ".stl":
		m, err = loadSTL(data)
	case ".obj":
		m, err = loadOBJ(data)
	default:
		return nil, fmt.Errorf("unsupported model format %q (use .gltf, .glb, .stl or .obj)", filepath.Ext(name))
	}
	if err != nil {
		return nil, err
	}
	m.Name = name
	if len(m.Tris) == 0 {
		return nil, errors.New("the file contains no triangles")
	}
	return m, nil
}

// SupportedExt reports whether Load understands the file extension.
func SupportedExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".gltf", ".glb", ".stl", ".obj":
		return true
	}
	return false
}
