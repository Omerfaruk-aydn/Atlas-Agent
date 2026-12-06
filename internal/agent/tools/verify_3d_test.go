package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/verify3d"
)

// asciiBoxSTL writes an axis-aligned box as ASCII STL.
func asciiBoxSTL(sx, sy, sz float64) string {
	v := func(i int) [3]float64 {
		return [3]float64{float64(i&1) * sx, float64(i>>1&1) * sy, float64(i>>2&1) * sz}
	}
	tris := [12][3]int{
		{0, 2, 1},
		{1, 2, 3},
		{4, 5, 6},
		{5, 7, 6},
		{0, 1, 5},
		{0, 5, 4},
		{2, 6, 7},
		{2, 7, 3},
		{0, 4, 6},
		{0, 6, 2},
		{1, 3, 7},
		{1, 7, 5},
	}
	var b strings.Builder
	b.WriteString("solid box\n")
	for _, t := range tris {
		b.WriteString("facet normal 0 0 0\nouter loop\n")
		for _, i := range t {
			p := v(i)
			fmt.Fprintf(&b, "vertex %g %g %g\n", p[0], p[1], p[2])
		}
		b.WriteString("endloop\nendfacet\n")
	}
	b.WriteString("endsolid box\n")
	return b.String()
}

func TestVerify3DToolCheckAcceptReport(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "box.stl"), []byte(asciiBoxSTL(2, 1, 1)), 0o644))
	spec := `{"name":"Box","dimensions":{"x":2,"z":1},"watertight":true,"visual":{"size":64,"views":["front","top"]}}`

	resp, err := runVerify3D(t.Context(), root, Verify3DParams{Action: "check", Model: "box.stl", Spec: spec})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "3D VERIFY box run 1: PASS")
	require.Equal(t, "image/png", resp.MediaType, "the contact sheet comes back as an image")
	require.NotEmpty(t, resp.Data)
	require.Contains(t, resp.Content, ".atlas/3d-verify/box/sheet.png")

	// The failing spec reports measured and expected values and a fix.
	resp, err = runVerify3D(t.Context(), root, Verify3DParams{
		Action: "check", Model: "box.stl", ID: "box", Visual: new(false),
		Spec: `{"dimensions":{"z":{"target":3,"tolerance":0.1}}}`,
	})
	require.NoError(t, err)
	require.False(t, resp.IsError, "a failed verification is a result, not a tool error")
	require.Contains(t, resp.Content, "FAIL dimension.z: measured 1 m; expected 3 ± 0.1 m")
	require.Contains(t, resp.Content, "fix: scale the model along z by 3")

	// Accept needs passing geometry.
	_, err = runVerify3D(t.Context(), root, Verify3DParams{Action: "accept", ID: "box"})
	require.ErrorContains(t, err, "dimension.z")

	// The stored spec of an id is reused when none is passed.
	resp, err = runVerify3D(t.Context(), root, Verify3DParams{Action: "check", Model: "box.stl", ID: "box", Visual: new(false)})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "FAIL dimension.z")

	resp, err = runVerify3D(t.Context(), root, Verify3DParams{Action: "check", Model: "box.stl", Spec: spec})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "PASS")
	resp, err = runVerify3D(t.Context(), root, Verify3DParams{Action: "accept"})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "Accepted run")

	resp, err = runVerify3D(t.Context(), root, Verify3DParams{Action: "report", ID: "box", Format: "json"})
	require.NoError(t, err)
	require.Contains(t, resp.Content, `"verdict": "pass"`)
	resp, err = runVerify3D(t.Context(), root, Verify3DParams{Action: "report"})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "- box: run")
}

func TestVerify3DToolErrors(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cases := []struct {
		name string
		p    Verify3DParams
		want string
	}{
		{"unknown action", Verify3DParams{Action: "bake"}, "unknown action"},
		{"no model", Verify3DParams{Action: "check"}, "model is required"},
		{"wrong extension", Verify3DParams{Action: "check", Model: "scene.blend"}, "use source blender"},
		{"missing file", Verify3DParams{Action: "check", Model: "nothing.stl"}, "nothing.stl"},
		{"bad spec", Verify3DParams{Action: "check", Model: "nothing.stl", Spec: `{"nonsense":1}`}, "unknown field"},
		{"bad size", Verify3DParams{Action: "check", Model: "nothing.stl", Size: 8}, "size must be"},
		{"bad source", Verify3DParams{Action: "check", Source: "cloud"}, "unknown source"},
		{"accept without runs", Verify3DParams{Action: "accept"}, "no verification runs"},
	}
	for _, tc := range cases {
		_, err := runVerify3D(t.Context(), root, tc.p)
		require.ErrorContains(t, err, tc.want, tc.name)
	}
	resp, err := runVerify3D(t.Context(), root, Verify3DParams{Action: "report"})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "no verification runs")
}

func TestVerify3DBlenderViewsCoverEveryCanonicalView(t *testing.T) {
	t.Parallel()
	for _, name := range verify3d.ViewNames() {
		require.Contains(t, blenderViews, name)
	}
}

func TestVerify3DBlenderMissingFileFailsWithoutDefaultCube(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	_, err := runVerify3D(t.Context(), root, Verify3DParams{
		Action: "check",
		Source: "blender",
		Model:  "models/missing.blend",
		ID:     "blender_missing",
	})
	require.ErrorContains(t, err, "does not exist")
	_, statErr := os.Stat(filepath.Join(root, "models", "missing.blend"))
	require.ErrorIs(t, statErr, os.ErrNotExist, "missing .blend must not be created from default Cube")
	_, exportErr := os.Stat(filepath.Join(root, ".atlas", "3d-verify", "blender_missing", "blender_export.glb"))
	require.ErrorIs(t, exportErr, os.ErrNotExist, "default Cube must not be exported")

	_, err = runVerify3D(t.Context(), root, Verify3DParams{
		Action: "check",
		Source: "blender",
		ID:     "blender_empty",
	})
	require.ErrorContains(t, err, "no active Blender scene")

	_, err = runVerify3D(t.Context(), root, Verify3DParams{
		Action: "check",
		Source: "blender",
		Model:  "models/part.stl",
		ID:     "blender_wrong_ext",
	})
	require.ErrorContains(t, err, "not a .blend file")
}
