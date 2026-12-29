package tools

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type GLTFInspection struct {
	Format             string                `json:"format"`
	FileSizeBytes      int64                 `json:"file_size_bytes"`
	AssetVersion       string                `json:"asset_version"`
	Generator          string                `json:"generator,omitempty"`
	Copyright          string                `json:"copyright,omitempty"`
	ExtensionsUsed     []string              `json:"extensions_used,omitempty"`
	ExtensionsRequired []string              `json:"extensions_required,omitempty"`
	NeedsDraco         bool                  `json:"needs_draco"`
	NeedsMeshopt       bool                  `json:"needs_meshopt"`
	NeedsKTX2          bool                  `json:"needs_ktx2"`
	ThreeJSLoaderHint  string                `json:"threejs_loader_hint,omitempty"`
	SceneCount         int                   `json:"scene_count"`
	NodeCount          int                   `json:"node_count"`
	MeshCount          int                   `json:"mesh_count"`
	PrimitiveCount     int                   `json:"primitive_count"`
	MaterialCount      int                   `json:"material_count"`
	TextureCount       int                   `json:"texture_count"`
	AnimationCount     int                   `json:"animation_count"`
	SkinCount          int                   `json:"skin_count"`
	Nodes              []gltfNodeSummary     `json:"nodes"`
	DetectedRoles      map[string][]string   `json:"detected_roles"`
	Materials          []gltfMaterialSummary `json:"materials"`
	Animations         []string              `json:"animations"`
	PositionBounds     *gltfBounds           `json:"position_bounds,omitempty"`
	SizeMeters         []float64             `json:"size_meters,omitempty"`
}
type gltfNodeSummary struct {
	Name          string    `json:"name"`
	Index         int       `json:"index"`
	HasMesh       bool      `json:"has_mesh"`
	MeshName      string    `json:"mesh_name,omitempty"`
	ChildrenCount int       `json:"children_count"`
	Translation   []float64 `json:"translation,omitempty"`
	Scale         []float64 `json:"scale,omitempty"`
}
type gltfMaterialSummary struct {
	Name            string   `json:"name"`
	AlphaMode       string   `json:"alpha_mode"`
	DoubleSided     bool     `json:"double_sided"`
	MetallicFactor  float64  `json:"metallic_factor"`
	RoughnessFactor float64  `json:"roughness_factor"`
	Extensions      []string `json:"extensions,omitempty"`
}
type gltfBounds struct {
	Min []float64 `json:"min"`
	Max []float64 `json:"max"`
}

func inspectGLTFFile(path string) (*GLTFInspection, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open glTF: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() > maxAssets3DDownloadSize {
		return nil, fmt.Errorf("glTF exceeds size limit")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	format := strings.ToLower(filepath.Ext(path))
	var raw []byte
	switch format {
	case ".glb":
		if len(data) < 20 || binary.LittleEndian.Uint32(data[:4]) != 0x46546c67 || binary.LittleEndian.Uint32(data[4:8]) != 2 || int64(binary.LittleEndian.Uint32(data[8:12])) != int64(len(data)) {
			return nil, fmt.Errorf("invalid GLB 2.0 header")
		}
		n := uint64(binary.LittleEndian.Uint32(data[12:16]))
		if binary.LittleEndian.Uint32(data[16:20]) != 0x4e4f534a || n > uint64(len(data)-20) || n%4 != 0 {
			return nil, fmt.Errorf("invalid GLB JSON chunk")
		}
		raw = data[20 : 20+int(n)]
	case ".gltf":
		raw = data
	default:
		return nil, fmt.Errorf("file must be .glb or .gltf")
	}
	var doc struct {
		Asset struct {
			Version   string `json:"version"`
			Generator string `json:"generator"`
			Copyright string `json:"copyright"`
		} `json:"asset"`
		ExtensionsUsed     []string          `json:"extensionsUsed"`
		ExtensionsRequired []string          `json:"extensionsRequired"`
		Scenes             []json.RawMessage `json:"scenes"`
		Nodes              []struct {
			Name        string    `json:"name"`
			Mesh        *int      `json:"mesh"`
			Children    []int     `json:"children"`
			Translation []float64 `json:"translation"`
			Scale       []float64 `json:"scale"`
		} `json:"nodes"`
		Meshes []struct {
			Name       string `json:"name"`
			Primitives []struct {
				Attributes map[string]int `json:"attributes"`
			} `json:"primitives"`
		} `json:"meshes"`
		Accessors []struct {
			Min []float64 `json:"min"`
			Max []float64 `json:"max"`
		} `json:"accessors"`
		Materials []struct {
			Name        string `json:"name"`
			AlphaMode   string `json:"alphaMode"`
			DoubleSided bool   `json:"doubleSided"`
			PBR         struct {
				Metallic  *float64 `json:"metallicFactor"`
				Roughness *float64 `json:"roughnessFactor"`
			} `json:"pbrMetallicRoughness"`
			Extensions map[string]json.RawMessage `json:"extensions"`
		} `json:"materials"`
		Textures   []json.RawMessage `json:"textures"`
		Animations []struct {
			Name string `json:"name"`
		} `json:"animations"`
		Skins []json.RawMessage `json:"skins"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse glTF JSON: %w", err)
	}
	if doc.Asset.Version != "2.0" {
		return nil, fmt.Errorf("unsupported glTF asset version %q", doc.Asset.Version)
	}
	out := &GLTFInspection{Format: strings.TrimPrefix(format, "."), FileSizeBytes: st.Size(), AssetVersion: doc.Asset.Version, Generator: doc.Asset.Generator, Copyright: doc.Asset.Copyright, ExtensionsUsed: doc.ExtensionsUsed, ExtensionsRequired: doc.ExtensionsRequired, SceneCount: len(doc.Scenes), NodeCount: len(doc.Nodes), MeshCount: len(doc.Meshes), MaterialCount: len(doc.Materials), TextureCount: len(doc.Textures), AnimationCount: len(doc.Animations), SkinCount: len(doc.Skins), Nodes: []gltfNodeSummary{}, DetectedRoles: map[string][]string{}, Materials: []gltfMaterialSummary{}, Animations: []string{}}
	for _, e := range append(append([]string{}, doc.ExtensionsUsed...), doc.ExtensionsRequired...) {
		switch e {
		case "KHR_draco_mesh_compression":
			out.NeedsDraco = true
		case "EXT_meshopt_compression":
			out.NeedsMeshopt = true
		case "KHR_texture_basisu":
			out.NeedsKTX2 = true
		}
	}
	if out.NeedsDraco {
		out.ThreeJSLoaderHint = "Configure DRACOLoader with decoder path https://cdn.jsdelivr.net/npm/three@0.187.0/examples/jsm/libs/draco/gltf/"
	}
	roles := map[string][]string{"wheels": {"wheel", "tire", "tyre", "rim", "whl"}, "brakes": {"caliper", "brake", "rotor", "disc"}, "steering": {"steer", "volant"}, "body": {"body", "chassis", "paint"}, "glass": {"glass", "window", "windshield"}, "lights": {"light", "lamp"}, "doors": {"door"}, "interior": {"interior", "seat", "dashboard"}}
	for i, n := range doc.Nodes {
		if n.Name == "" {
			continue
		}
		l := strings.ToLower(n.Name)
		for role, words := range roles {
			if role == "wheels" && (strings.Contains(l, "caliper") || strings.Contains(l, "brake") || strings.Contains(l, "rotor") || strings.Contains(l, "disc") || strings.Contains(l, "well") || strings.Contains(l, "arch") || strings.Contains(l, "fender") || strings.Contains(l, "steer") || strings.Contains(l, "volant")) {
				continue
			}
			for _, w := range words {
				if strings.Contains(l, w) {
					out.DetectedRoles[role] = append(out.DetectedRoles[role], n.Name)
					break
				}
			}
		}
		if len(out.Nodes) < 80 {
			x := gltfNodeSummary{Name: n.Name, Index: i, HasMesh: n.Mesh != nil, ChildrenCount: len(n.Children), Translation: n.Translation, Scale: n.Scale}
			if n.Mesh != nil && *n.Mesh >= 0 && *n.Mesh < len(doc.Meshes) {
				x.MeshName = doc.Meshes[*n.Mesh].Name
			}
			out.Nodes = append(out.Nodes, x)
		}
	}
	for _, m := range doc.Meshes {
		out.PrimitiveCount += len(m.Primitives)
		for _, p := range m.Primitives {
			idx, ok := p.Attributes["POSITION"]
			if !ok || idx < 0 || idx >= len(doc.Accessors) {
				continue
			}
			a := doc.Accessors[idx]
			if len(a.Min) != 3 || len(a.Max) != 3 {
				continue
			}
			if out.PositionBounds == nil {
				out.PositionBounds = &gltfBounds{Min: append([]float64{}, a.Min...), Max: append([]float64{}, a.Max...)}
			} else {
				for i := 0; i < 3; i++ {
					if a.Min[i] < out.PositionBounds.Min[i] {
						out.PositionBounds.Min[i] = a.Min[i]
					}
					if a.Max[i] > out.PositionBounds.Max[i] {
						out.PositionBounds.Max[i] = a.Max[i]
					}
				}
			}
		}
	}
	if out.PositionBounds != nil {
		for i := 0; i < 3; i++ {
			out.SizeMeters = append(out.SizeMeters, out.PositionBounds.Max[i]-out.PositionBounds.Min[i])
		}
	}
	for _, m := range doc.Materials {
		x := gltfMaterialSummary{Name: m.Name, AlphaMode: m.AlphaMode, DoubleSided: m.DoubleSided, MetallicFactor: 1, RoughnessFactor: 1}
		if x.AlphaMode == "" {
			x.AlphaMode = "OPAQUE"
		}
		if m.PBR.Metallic != nil {
			x.MetallicFactor = *m.PBR.Metallic
		}
		if m.PBR.Roughness != nil {
			x.RoughnessFactor = *m.PBR.Roughness
		}
		for k := range m.Extensions {
			x.Extensions = append(x.Extensions, k)
		}
		out.Materials = append(out.Materials, x)
	}
	for _, a := range doc.Animations {
		out.Animations = append(out.Animations, a.Name)
	}
	return out, nil
}
