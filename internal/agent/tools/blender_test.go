package tools

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/stretchr/testify/require"
)

func TestQATrackerEscalatesARepeatedFailure(t *testing.T) {
	t.Parallel()
	var q qaTracker
	require.Empty(t, q.note([]string{"silhouette_front"}, true))
	require.Empty(t, q.note([]string{"silhouette_front", "no_z_fighting"}, true))
	third := q.note([]string{"silhouette_front"}, true)
	require.Contains(t, third, "Stalled: silhouette_front failed 3 QA runs in a row")
	require.Contains(t, third, "kit.shape")
	require.NotContains(t, third, "no_z_fighting", "a check that passed in between starts again")

	q.note([]string{"silhouette_front"}, true)
	fifth := q.note([]string{"silhouette_front"}, true)
	require.Contains(t, fifth, "action compare")
	for range 2 {
		q.note([]string{"silhouette_front"}, true)
	}
	eighth := q.note([]string{"silhouette_front"}, true)
	require.Contains(t, eighth, "report them as open")

	require.Empty(t, q.note(nil, true), "a passing run says nothing")
	require.Empty(t, q.note([]string{"silhouette_front"}, false), "no report, nothing to track")
}

func TestQATrackerSeesNoProgress(t *testing.T) {
	t.Parallel()
	var q qaTracker
	q.note([]string{"a", "b"}, true)
	q.note([]string{"c", "d"}, true)
	q.note([]string{"a", "e"}, true)
	msg := q.note([]string{"b", "f"}, true)
	require.Contains(t, msg, "No progress: 2 checks fail now, 2 did three QA runs ago")
}

func TestReportFailed(t *testing.T) {
	t.Parallel()
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"report":{"ok":false,"failed":["dimensions","surface_fair"]}}`), &data))
	failed, ok := reportFailed(data)
	require.True(t, ok)
	require.Equal(t, []string{"dimensions", "surface_fair"}, failed)
	_, ok = reportFailed(map[string]any{"report": map[string]any{"units": "m"}})
	require.False(t, ok, "a reference trace is not a QA report")
}

func TestInstallBlenderAssets(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, InstallBlenderAssets(root))
	require.Contains(t, blenderAssets, "atlas_pro_vehicles.py")
	for _, f := range blenderAssets {
		data, err := os.ReadFile(filepath.Join(root, ".atlas", "blender", f))
		require.NoError(t, err, f)
		require.NotEmpty(t, data)
	}
	require.NoError(t, InstallCADAssets(root))
	_, err := os.Stat(filepath.Join(root, ".atlas", "cad", "atlas_cad_check.py"))
	require.NoError(t, err)
}

func TestFindBlenderDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	exe := filepath.Join(root, "blender.exe")
	require.NoError(t, os.WriteFile(exe, []byte("x"), 0o755))
	got, err := resolveEnvBlender(root)
	require.NoError(t, err)
	require.Equal(t, exe, got)
	got, err = resolveEnvBlender(exe)
	require.NoError(t, err)
	require.Equal(t, exe, got)
}

func TestFindBlenderSemanticVersions(t *testing.T) {
	t.Parallel()
	paths := []string{"Blender 4.2/blender", "Blender 4.3.2/blender", "Blender 4.10/blender", "Blender 5.3.1/blender"}
	for i := len(paths) - 1; i >= 0; i-- {
		require.Equal(t, paths[i], pickBestBlenderCandidate(paths[:i+1]))
	}
}

func TestFindBlenderHonoursTheEnvironment(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "blender.exe")
	require.NoError(t, os.WriteFile(exe, []byte("x"), 0o755))
	t.Setenv("ATLAS_BLENDER", exe)
	got, err := FindBlender()
	require.NoError(t, err)
	require.Equal(t, exe, got)

	t.Setenv("ATLAS_BLENDER", filepath.Join(t.TempDir(), "missing"))
	_, err = FindBlender()
	require.ErrorContains(t, err, "does not exist")
}

func TestBlenderToolRejectsBadInput(t *testing.T) {
	t.Parallel()
	tool := NewBlenderTool(permission.NewPermissionService(t.TempDir(), true, nil), t.TempDir())
	for input, want := range map[string]string{
		`{"action":"exec"}`:   "exec needs code or path",
		`{"action":"render"}`: "unknown action",
	} {
		resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "1", Name: BlenderToolName, Input: input})
		require.NoError(t, err)
		require.True(t, resp.IsError, input)
		require.Contains(t, resp.Content, want)
	}
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "2", Name: BlenderToolName, Input: `{"action":"status"}`})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "No Blender session is running")
}

func TestBlenderToolRejectsMissingBlendAndDefaultScene(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tool := NewBlenderTool(permission.NewPermissionService(root, true, nil), root)

	// Missing .blend on save fails before starting Blender and never exports a default Cube.
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{
		ID:    "missing-save",
		Name:  BlenderToolName,
		Input: `{"action":"save","file":"models/missing.blend","glb":"out.glb"}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "does not exist")
	_, statErr := os.Stat(filepath.Join(root, "out.glb"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Cold look with no .blend file fails instead of rendering the factory default Cube.
	resp, err = tool.Run(t.Context(), fantasy.ToolCall{
		ID:    "cold-look",
		Name:  BlenderToolName,
		Input: `{"action":"look"}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "no Blender scene is loaded")

	// A running session whose scene is still the untouched factory default refuses save/export.
	sess := &blenderSession{
		root:     root,
		cmd:      &exec.Cmd{},
		done:     make(chan struct{}),
		hasScene: false,
		logs:     newLineRing(blenderLogLines),
	}
	resp, err = sess.run(t.Context(), BlenderParams{Action: "save", File: "models/new.blend", GLB: "out.glb"})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "untouched factory default scene")
}

// TestBlenderToolLiveSession drives a real Blender. It runs only when
// ATLAS_BLENDER_LIVE_TEST is set, because it needs Blender installed and
// takes about half a minute.
func TestBlenderToolLiveSession(t *testing.T) {
	if os.Getenv("ATLAS_BLENDER_LIVE_TEST") == "" {
		t.Skip("set ATLAS_BLENDER_LIVE_TEST=1 to run against a real Blender")
	}
	if _, err := FindBlender(); err != nil {
		t.Skip(err.Error())
	}
	root := t.TempDir()
	tool := NewBlenderTool(permission.NewPermissionService(root, true, nil), root)
	run := func(input string) fantasy.ToolResponse {
		t.Helper()
		resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "x", Name: BlenderToolName, Input: input})
		require.NoError(t, err)
		return resp
	}
	t.Cleanup(func() { run(`{"action":"stop"}`) })

	resp := run(`{"action":"exec","file":"model.blend","reset":true,"code":"bpy.ops.mesh.primitive_uv_sphere_add(radius=0.5, location=(0,0,0.5))\nob = bpy.context.active_object\nob.name = 'Body'\nkit.subsurf(ob, 1)\nkit.shade_smooth(ob)\nprint('built')"}`)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Started Blender")
	require.Contains(t, resp.Content, "added: Body")

	resp = run(`{"action":"exec","code":"body = bpy.data.objects['Body']\nprint(len(body.data.vertices))"}`)
	require.False(t, resp.IsError, resp.Content)

	resp = run(`{"action":"exec","code":"1/0"}`)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "ZeroDivisionError")

	resp = run(`{"action":"look","views":["front34","side"],"mode":"zebra"}`)
	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, "image", resp.Type)
	require.NotEmpty(t, resp.Data)

	resp = run(`{"action":"qa","args":"--no-images"}`)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "ATLAS_MESH_QA")
	_, err := os.Stat(filepath.Join(root, "model.blend"))
	require.NoError(t, err)

	resp = run(`{"action":"checkpoint","name":"one"}`)
	require.Contains(t, resp.Content, "Checkpoint 'one' saved")
	run(`{"action":"exec","code":"bpy.data.objects.remove(bpy.data.objects['Body'])"}`)
	resp = run(`{"action":"restore","name":"one"}`)
	require.False(t, resp.IsError, resp.Content)
	resp = run(`{"action":"stats"}`)
	require.Contains(t, resp.Content, "Body: mesh")

	journal, err := os.ReadFile(filepath.Join(root, ".atlas", "blender", "live", "journal.py"))
	require.NoError(t, err)
	require.True(t, strings.Contains(string(journal), "primitive_uv_sphere_add"))

	// A hung request stops Blender and the next call recovers.
	resp = run(`{"action":"exec","code":"import time\ntime.sleep(30)","timeout_seconds":3}`)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "did not answer")
	resp = run(`{"action":"stats"}`)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Started Blender")
}
