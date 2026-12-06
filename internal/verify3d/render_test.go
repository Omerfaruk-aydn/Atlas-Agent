package verify3d

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func share(img image.Image) float64 {
	fg := foreground(img)
	on := 0
	for _, b := range fg.on {
		if b {
			on++
		}
	}
	return float64(on) / float64(len(fg.on))
}

func TestRenderIsDeterministicAndFramed(t *testing.T) {
	t.Parallel()
	m := unitCube()
	f := FrameOf(m)
	v, ok := ViewByName("front")
	require.True(t, ok)
	a := Render(m, v, f, RenderOptions{Size: 128})
	b := Render(m, v, f, RenderOptions{Size: 128})
	require.Equal(t, a.Pix, b.Pix)
	// A unit cube front-on is a square of side 0.9 * 128 / sqrt(3) * ... the
	// bounding-sphere frame makes it about a third of the picture.
	got := share(a)
	require.Greater(t, got, 0.2)
	require.Less(t, got, 0.4)
	// The picture is centred: the corners are background.
	require.Equal(t, Background, a.RGBAAt(2, 2))
}

func TestRenderGrowthShowsWhenFrameIsKept(t *testing.T) {
	t.Parallel()
	small := unitCube()
	f := FrameOf(small)
	big := boxMesh(Vec3{}, Vec3{1.5, 1.5, 1.5})
	// Re-centre the big cube on the same frame centre.
	for i := range big.Vertices {
		big.Vertices[i] = big.Vertices[i].Sub(Vec3{0.25, 0.25, 0.25})
	}
	v, _ := ViewByName("front")
	a := Render(small, v, f, RenderOptions{Size: 128})
	b := Render(big, v, f, RenderOptions{Size: 128})
	require.Greater(t, share(b), share(a)*2)
	require.Positive(t, DiffImages(a, b, DiffOptions{}).ChangedRatio)
}

func TestRenderViewsDifferAndFlippedFacesShowMagenta(t *testing.T) {
	t.Parallel()
	m := boxMesh(Vec3{}, Vec3{2, 1, 1})
	f := FrameOf(m)
	front, _ := ViewByName("front")
	top, _ := ViewByName("top")
	side, _ := ViewByName("side")
	fi := Render(m, front, f, RenderOptions{Size: 128})
	ti := Render(m, top, f, RenderOptions{Size: 128})
	si := Render(m, side, f, RenderOptions{Size: 128})
	// Front is 2 wide x 1 tall, top is 2 x 1, side is 1 x 1.
	require.InDelta(t, share(fi), share(ti), 0.01)
	require.Greater(t, share(fi), share(si)*1.8)

	for i := range m.Tris {
		flipTri(&m.Tris[i])
	}
	flipped := Render(m, front, f, RenderOptions{Size: 128})
	c := flipped.RGBAAt(64, 64)
	require.Greater(t, int(c.R), int(c.G)+60, "inside-out faces are painted magenta")
	ok := fi.RGBAAt(64, 64)
	require.Less(t, int(ok.R), int(ok.B), "outward faces stay steel blue")
}

func TestSheetTilesLabelledImages(t *testing.T) {
	t.Parallel()
	items := []Labelled{{"front", solid(64, 64, blue)}, {"side", solid(64, 64, red)}, {"top", solid(64, 64, blue)}}
	s := Sheet(items)
	require.Equal(t, 2*64+3*4, s.Bounds().Dx())
	require.Equal(t, 2*(64+18)+3*4, s.Bounds().Dy())
	require.Equal(t, 1, Sheet(nil).Bounds().Dx())
}

func TestSortedViewsAndNames(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"front", "top", "iso"}, SortedViews([]string{"ISO", "top", "front", "front", "nonsense"}))
	require.Contains(t, ViewNames(), "iso_back")
}

func TestIsoViewLooksFromTheFrontRightAbove(t *testing.T) {
	t.Parallel()
	f := isoForward(45, 35.264)
	require.Less(t, f[0], 0.0)
	require.Greater(t, f[1], 0.0)
	require.Less(t, f[2], 0.0)
}

func writeModel(t *testing.T, dir, name string, m *Mesh) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, binarySTL(m, false), 0o644))
	return path
}

func TestRunEndToEndBaselineLoop(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := Store{Root: root}
	clock := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := func() time.Time { clock = clock.Add(time.Minute); return clock }
	spec := &Spec{Name: "Crate", Units: "m", Dimensions: map[string]Range{"x": {Target: fptr(1)}, "z": {Target: fptr(1)}}, Watertight: bptr(true), Visual: VisualSpec{Size: 96}}

	model := writeModel(t, root, "crate.stl", unitCube())
	rep, err := Run(Input{Store: store, ModelPath: model, Spec: spec, Now: now})
	require.NoError(t, err)
	require.Equal(t, "pass", rep.Verdict, rep.Summary())
	require.Equal(t, "crate", rep.ID)
	require.Equal(t, 1, rep.Run)
	require.Equal(t, []string{"front", "side", "top", "iso"}, rep.Views)
	require.Equal(t, "native", rep.Renderer)
	require.FileExists(t, filepath.Join(root, filepath.FromSlash(rep.Sheet)))
	require.FileExists(t, filepath.Join(root, ".atlas", "3d-verify", "crate", "report.json"))
	require.FileExists(t, filepath.Join(root, ".atlas", "3d-verify", "crate", "report.md"))
	require.FileExists(t, filepath.Join(root, ".atlas", "3d-verify", "crate", "renders", "front.png"))
	require.Equal(t, StatusInfo, statusOf(t, rep.Checks, "visual.baseline"))
	require.Contains(t, rep.Summary(), "3D VERIFY crate run 1: PASS")

	baseline, err := store.Accept("crate", false, now())
	require.NoError(t, err)
	require.Equal(t, "native", baseline.Renderer)
	require.Equal(t, 96, baseline.Size)

	// Same model again: every view matches the baseline.
	rep, err = Run(Input{Store: store, ModelPath: model, Spec: spec, Now: now})
	require.NoError(t, err)
	require.Equal(t, "pass", rep.Verdict, rep.Summary())
	require.Equal(t, StatusPass, statusOf(t, rep.Checks, "visual.front"))
	require.Equal(t, StatusInfo, statusOf(t, rep.Checks, "baseline_delta"))
	require.Equal(t, 1, rep.BaselineRun)

	// A taller model fails the dimension and the visual diff.
	taller := writeModel(t, root, "crate.stl", boxMesh(Vec3{}, Vec3{1, 1, 1.4}))
	rep, err = Run(Input{Store: store, ModelPath: taller, Spec: spec, Now: now})
	require.NoError(t, err)
	require.Equal(t, "fail", rep.Verdict)
	require.Equal(t, StatusFail, statusOf(t, rep.Checks, "dimension.z"))
	require.Equal(t, StatusFail, statusOf(t, rep.Checks, "visual.front"))
	require.FileExists(t, filepath.Join(root, ".atlas", "3d-verify", "crate", "diff", "front.png"))
	require.NotEmpty(t, rep.DiffSheet)
	var delta Check
	for _, c := range rep.Checks {
		if c.ID == "baseline_delta" {
			delta = c
		}
	}
	require.Contains(t, delta.Detail, "size z 1 -> 1.4")

	// A failing geometry check blocks accept; force overrides it.
	_, err = store.Accept("crate", false, now())
	require.ErrorContains(t, err, "dimension.z")
	_, err = store.Accept("crate", true, now())
	require.NoError(t, err)

	// A third failure of the same check triggers the stall note.
	for range 2 {
		rep, err = Run(Input{Store: store, ModelPath: taller, Spec: spec, Now: now})
		require.NoError(t, err)
	}
	require.Equal(t, 5, rep.Run)
	require.NotEmpty(t, rep.Notes)
	require.Contains(t, rep.Notes[0], "dimension.z has failed 3 runs in a row")

	loaded, err := store.LoadReport("crate")
	require.NoError(t, err)
	require.Equal(t, 5, loaded.Run)
	require.Len(t, store.History("crate"), 5)
	stored, err := store.LoadSpec("crate")
	require.NoError(t, err)
	require.Equal(t, "Crate", stored.Name)
}

func TestRunRenderOnlyAndAcceptRules(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := Store{Root: root}
	model := writeModel(t, root, "part.stl", unitCube())
	rep, err := Run(Input{Store: store, ModelPath: model, Mode: ModeRender, Views: []string{"front", "iso"}, Size: 64})
	require.NoError(t, err)
	require.False(t, rep.Geometry)
	require.Nil(t, rep.Stats)
	require.Equal(t, []string{"front", "iso"}, rep.Views)
	_, err = store.Accept("part", false, time.Now())
	require.ErrorContains(t, err, "render-only")
	_, err = Run(Input{Store: store, ModelPath: model, Views: []string{"nope"}})
	require.ErrorContains(t, err, "unknown view")
	_, err = store.Accept("missing", false, time.Now())
	require.ErrorContains(t, err, "run check first")
}

func TestRunWithExternalRendererAndReference(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := Store{Root: root}
	model := writeModel(t, root, "part.stl", unitCube())
	// The reference is a plain-background square, like a cut-out photo.
	ref, err := EncodePNG(withRect(120, 120, image.Rect(30, 30, 90, 90), blue))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "front.png"), ref, 0o644))
	spec := &Spec{Visual: VisualSpec{Views: []string{"front"}, References: map[string]string{"front": "front.png"}}}
	calls := 0
	rep, err := Run(Input{
		Store: store, ModelPath: model, Spec: spec, RendererName: "blender", Size: 100,
		ExternalRender: func(view string, size int) (image.Image, error) {
			calls++
			return withRect(size, size, image.Rect(20, 20, 80, 80), red), nil
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, "blender", rep.Renderer)
	require.Equal(t, StatusPass, statusOf(t, rep.Checks, "visual.front.reference"))
	require.Equal(t, StatusPass, statusOf(t, rep.Checks, "visual.front.visible"))

	// A wrong-proportioned render fails the reference check.
	rep, err = Run(Input{
		Store: store, ModelPath: model, Spec: spec, RendererName: "blender", Size: 100,
		ExternalRender: func(view string, size int) (image.Image, error) {
			return withRect(size, size, image.Rect(10, 40, 90, 60), red), nil
		},
	})
	require.NoError(t, err)
	require.Equal(t, StatusFail, statusOf(t, rep.Checks, "visual.front.reference"))

	// An empty picture fails the visibility check.
	rep, err = Run(Input{
		Store: store, ModelPath: model, Spec: &Spec{Visual: VisualSpec{Views: []string{"front"}}}, RendererName: "blender", Size: 100,
		ExternalRender: func(view string, size int) (image.Image, error) { return solid(size, size, white), nil },
	})
	require.NoError(t, err)
	require.Equal(t, StatusFail, statusOf(t, rep.Checks, "visual.front.visible"))
}

func TestBaselineFromAnotherRendererIsNotCompared(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := Store{Root: root}
	model := writeModel(t, root, "part.stl", unitCube())
	spec := &Spec{Visual: VisualSpec{Views: []string{"front"}, Size: 64}}
	_, err := Run(Input{Store: store, ModelPath: model, Spec: spec})
	require.NoError(t, err)
	_, err = store.Accept("part", false, time.Now())
	require.NoError(t, err)
	rep, err := Run(Input{
		Store: store, ModelPath: model, Spec: spec, RendererName: "blender",
		ExternalRender: func(view string, size int) (image.Image, error) {
			return withRect(size, size, image.Rect(5, 5, 50, 50), blue), nil
		},
	})
	require.NoError(t, err)
	require.Equal(t, StatusInfo, statusOf(t, rep.Checks, "visual.baseline"))
	require.Equal(t, "pass", rep.Verdict, rep.Summary())
}

func TestUnitConversionInRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// A 10 x 20 x 30 cube in a glTF (metres) checked against a spec in mm
	// and Z-up: x 10 m = 10000 mm, depth from the file's z, height from y.
	nodes := `[{"name":"Body","mesh":0,"scale":[10,30,20]}]`
	path := filepath.Join(root, "body.gltf")
	require.NoError(t, os.WriteFile(path, gltfJSON(nodes, "[0]", false), 0o644))
	spec := &Spec{Units: "mm", Dimensions: map[string]Range{"x": {Target: fptr(10000)}, "y": {Target: fptr(20000)}, "z": {Target: fptr(30000)}}, Visual: VisualSpec{Disabled: true}}
	rep, err := Run(Input{Store: Store{Root: root}, ModelPath: path, Spec: spec})
	require.NoError(t, err)
	require.Equal(t, "pass", rep.Verdict, rep.Summary())
	require.Empty(t, rep.Views)
}
