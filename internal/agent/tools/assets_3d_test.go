package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestAssets3DSearchInfoDownloadAndPathGuard(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/assets":
			_, _ = w.Write([]byte(`{
				"studio_small_09": {"name": "Studio Small 09", "type": 0, "categories": ["studio"], "tags": ["car", "softbox"], "download_count": 500},
				"limestone_wall": {"name": "Limestone Wall", "type": 1, "categories": ["stone"], "tags": ["wall"], "download_count": 300}
			}`))
		case "/files/studio_small_09":
			_, _ = w.Write([]byte(`{
				"hdri": {
					"2k": {"hdr": {"url": "` + srv.URL + `/dl/studio_2k.hdr", "size": 12}}
				}
			}`))
		case "/dl/studio_2k.hdr":
			_, _ = w.Write([]byte("RADIANCE_HDR"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	workDir := t.TempDir()
	tool := NewAssets3DTool(workDir, &Assets3DOptions{BaseURL: srv.URL, Client: srv.Client()})

	run := func(p Assets3DParams) fantasy.ToolResponse {
		b, err := json.Marshal(p)
		require.NoError(t, err)
		resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "1", Name: Assets3DToolName, Input: string(b)})
		require.NoError(t, err)
		return resp
	}

	// Search
	searchResp := run(Assets3DParams{Action: "search", Type: "hdris", Query: "studio"})
	require.False(t, searchResp.IsError)
	require.Contains(t, searchResp.Content, "studio_small_09")

	// Info
	infoResp := run(Assets3DParams{Action: "info", AssetID: "studio_small_09"})
	require.False(t, infoResp.IsError)
	require.Contains(t, infoResp.Content, "2k")

	// Download
	dlResp := run(Assets3DParams{Action: "download", AssetID: "studio_small_09", Resolution: "2k"})
	require.False(t, dlResp.IsError)
	require.Contains(t, dlResp.Content, "assets/3d/studio_small_09/env.hdr")
	got, err := os.ReadFile(filepath.Join(workDir, "assets", "3d", "studio_small_09", "env.hdr"))
	require.NoError(t, err)
	require.Equal(t, "RADIANCE_HDR", string(got))

	// Path traversal blocked
	badResp := run(Assets3DParams{Action: "download", AssetID: "studio_small_09", Dest: "../outside"})
	require.True(t, badResp.IsError)
	require.Contains(t, badResp.Content, "inside the workspace")
}
func testAssetsRun(t *testing.T, tool fantasy.AgentTool, p Assets3DParams) fantasy.ToolResponse {
	t.Helper()
	b, e := json.Marshal(p)
	require.NoError(t, e)
	r, e := tool.Run(context.Background(), fantasy.ToolCall{ID: "1", Name: Assets3DToolName, Input: string(b)})
	require.NoError(t, e)
	return r
}
func testAssetsGLB() []byte {
	j := []byte(`{"asset":{"version":"2.0"},"extensionsUsed":["KHR_draco_mesh_compression"],"nodes":[{"name":"Body","mesh":0},{"name":"Wheel_FL"},{"name":"Wheel_FR"},{"name":"Caliper_FL"},{"name":"WheelWell_FL"},{"name":"ArchFlare_FL"},{"name":"Steering_Wheel"},{"name":"Windshield_Glass"}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],"accessors":[{"min":[-1,-2,-3],"max":[1,2,3]}],"materials":[{"name":"Paint"}],"animations":[{"name":"Move"}]}`)
	for len(j)%4 != 0 {
		j = append(j, ' ')
	}
	b := new(bytes.Buffer)
	for _, x := range []uint32{0x46546c67, 2, uint32(20 + len(j) + 8), uint32(len(j)), 0x4e4f534a} {
		_ = binary.Write(b, binary.LittleEndian, x)
	}
	b.Write(j)
	_ = binary.Write(b, binary.LittleEndian, uint32(0))
	_ = binary.Write(b, binary.LittleEndian, uint32(0x004e4942))
	return b.Bytes()
}
func TestAssets3DInspectorAndThreeDownload(t *testing.T) {
	t.Parallel()
	data := testAssetsGLB()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ferrari.glb" {
			_, _ = w.Write(data)
		} else if r.URL.Path == "/ferrari_ao.png" {
			_, _ = w.Write([]byte("ao"))
		} else {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "test.glb"), data, 0o644))
	inspection, err := inspectGLTFFile(filepath.Join(dir, "test.glb"))
	require.NoError(t, err)
	require.Contains(t, inspection.DetectedRoles["wheels"], "Wheel_FL")
	for _, name := range []string{"Caliper_FL", "WheelWell_FL", "ArchFlare_FL", "Steering_Wheel"} {
		require.NotContains(t, inspection.DetectedRoles["wheels"], name)
	}
	require.Contains(t, inspection.DetectedRoles["brakes"], "Caliper_FL")
	tool := NewAssets3DTool(dir, &Assets3DOptions{BaseURL: srv.URL, ThreeJSModelsBaseURL: srv.URL, Client: srv.Client()})
	for _, p := range []Assets3DParams{{Action: "inspect", Path: "test.glb"}, {Action: "download", AssetID: "threejs:ferrari"}} {
		r := testAssetsRun(t, tool, p)
		require.False(t, r.IsError, r.Content)
		require.Contains(t, r.Content, `"needs_draco": true`)
		require.Contains(t, r.Content, `"Wheel_FL"`)
		require.Contains(t, r.Content, `"size_meters"`)
		require.Contains(t, r.Content, `DRACOLoader`)
	}
	r := testAssetsRun(t, tool, Assets3DParams{Action: "inspect", Path: "../outside.glb"})
	require.True(t, r.IsError)
}
func testAssetsZip(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range names {
		w, e := z.Create(name)
		require.NoError(t, e)
		_, e = w.Write([]byte("map"))
		require.NoError(t, e)
	}
	require.NoError(t, z.Close())
	return b.Bytes()
}
func TestAssets3DAmbientAndZipSafety(t *testing.T) {
	t.Parallel()
	archive := testAssetsZip(t, "Asphalt_Color.jpg", "Asphalt_NormalGL.jpg", "Asphalt_Roughness.jpg")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/full_json":
			fmt.Fprintf(w, `{"foundAssets":[{"assetId":"Asphalt012","dataType":"Material","downloadFolders":{"default":{"downloadFiletypeCategories":{"zip":{"downloads":[{"attribute":"2K-JPG","downloadLink":%q}]}}}}}]}`, srv.URL+"/maps.zip")
		case "/maps.zip":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	tool := NewAssets3DTool(dir, &Assets3DOptions{BaseURL: srv.URL, AmbientCGBaseURL: srv.URL, Client: srv.Client()})
	r := testAssetsRun(t, tool, Assets3DParams{Action: "search", Source: "ambientcg", Query: "Asphalt"})
	require.False(t, r.IsError, r.Content)
	r = testAssetsRun(t, tool, Assets3DParams{Action: "download", AssetID: "ambientcg:Asphalt012"})
	require.False(t, r.IsError, r.Content)
	require.Contains(t, r.Content, "normal_gl")
	require.FileExists(t, filepath.Join(dir, "assets", "3d", "Asphalt012", "ATTRIBUTION.md"))
	bad := filepath.Join(dir, "bad.zip")
	require.NoError(t, os.WriteFile(bad, testAssetsZip(t, "../evil.txt"), 0o644))
	_, _, err := assets3DExtract(bad, filepath.Join(dir, "assets"), dir)
	require.Error(t, err)
	require.NoFileExists(t, filepath.Join(dir, "evil.txt"))
}
func TestAssets3DKhronosAndSketchfab(t *testing.T) {
	t.Parallel()
	glb := testAssetsGLB()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/CarConcept/glTF/CarConcept.gltf":
			_, _ = w.Write([]byte(`{"asset":{"version":"2.0"},"buffers":[{"uri":"data.bin"}],"images":[{"uri":"textures/a.png"}]}`))
		case "/CarConcept/glTF/data.bin", "/CarConcept/glTF/textures/a.png":
			_, _ = w.Write([]byte("data"))
		case "/CarConcept/glTF-Binary/CarConcept.glb", "/model.glb":
			_, _ = w.Write(glb)
		case "/search":
			_, _ = w.Write([]byte(`{"results":[{"uid":"abc","name":"Car","license":{"slug":"by","label":"CC-BY"}}]}`))
		case "/models/abc":
			_, _ = w.Write([]byte(`{"uid":"abc","name":"Car","user":{"displayName":"Creator"},"license":{"slug":"by","label":"CC-BY"},"viewerUrl":"https://sketchfab.com/3d-models/abc"}`))
		case "/models/abc/download":
			if r.Header.Get("Authorization") != "Token test" {
				http.Error(w, "unauthorized", 401)
				return
			}
			fmt.Fprintf(w, `{"glb":{"url":%q}}`, srv.URL+"/model.glb")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	opts := &Assets3DOptions{BaseURL: srv.URL, KhronosModelsBaseURL: srv.URL, SketchfabBaseURL: srv.URL, Client: srv.Client(), DisableRemoteSources: []string{"khronos-index"}}
	tool := NewAssets3DTool(dir, opts)
	r := testAssetsRun(t, tool, Assets3DParams{Action: "search", Source: "khronos", Query: "car"})
	require.False(t, r.IsError, r.Content)
	require.Contains(t, r.Content, "CarConcept")
	r = testAssetsRun(t, tool, Assets3DParams{Action: "download", AssetID: "khronos:CarConcept", Format: "gltf"})
	require.False(t, r.IsError, r.Content)
	require.FileExists(t, filepath.Join(dir, "assets", "3d", "CarConcept", "textures", "a.png"))
	r = testAssetsRun(t, tool, Assets3DParams{Action: "download", AssetID: "khronos:CarConcept"})
	require.False(t, r.IsError, r.Content)
	r = testAssetsRun(t, tool, Assets3DParams{Action: "search", Source: "sketchfab", Query: "car"})
	require.False(t, r.IsError, r.Content)
	require.Contains(t, r.Content, "abc")
	r = testAssetsRun(t, tool, Assets3DParams{Action: "download", AssetID: "sketchfab:abc"})
	require.True(t, r.IsError)
	require.Contains(t, r.Content, "SKETCHFAB_API_TOKEN")
	opts.SketchfabToken = "test"
	tool = NewAssets3DTool(dir, opts)
	r = testAssetsRun(t, tool, Assets3DParams{Action: "download", AssetID: "sketchfab:abc"})
	require.False(t, r.IsError, r.Content)
	b, e := os.ReadFile(filepath.Join(dir, "assets", "3d", "abc", "ATTRIBUTION.md"))
	require.NoError(t, e)
	require.Contains(t, string(b), "Creator")
}

func TestAssets3DLiveKhronosAndLicenses(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/model-index.json":
			_, _ = w.Write([]byte(`[{"name":"Fox","variants":{"glTF-Binary":"Fox-custom.glb"}},{"name":"Duck","variants":{"glTF":"Duck.gltf"}}]`))
		case "/Fox/glTF-Binary/Fox-custom.glb":
			_, _ = w.Write(testAssetsGLB())
		case "/Duck/glTF/Duck.gltf":
			_, _ = w.Write([]byte(`{"asset":{"version":"2.0"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	tool := NewAssets3DTool(dir, &Assets3DOptions{KhronosIndexURL: srv.URL + "/model-index.json", KhronosModelsBaseURL: srv.URL, Client: srv.Client()})
	r := testAssetsRun(t, tool, Assets3DParams{Action: "info", AssetID: "khronos:fox"})
	require.False(t, r.IsError, r.Content)
	require.Contains(t, r.Content, "Fox-custom.glb")
	r = testAssetsRun(t, tool, Assets3DParams{Action: "download", AssetID: "khronos:fox"})
	require.False(t, r.IsError, r.Content)
	require.FileExists(t, filepath.Join(dir, "assets", "3d", "fox", "Fox-custom.glb"))
	r = testAssetsRun(t, tool, Assets3DParams{Action: "download", AssetID: "khronos:Duck"})
	require.False(t, r.IsError, r.Content)
	require.FileExists(t, filepath.Join(dir, "assets", "3d", "Duck", "Duck.gltf"))
	r = testAssetsRun(t, tool, Assets3DParams{Action: "search", Source: "khronos", License: "cc0", Limit: 20})
	require.False(t, r.IsError, r.Content)
	require.Contains(t, r.Content, "ToyCar")
	require.Contains(t, r.Content, "CC0-1.0")
	require.NotContains(t, r.Content, "CarConcept")
}
