package verify3d

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUnitCubeIsWatertightWithExactVolume(t *testing.T) {
	t.Parallel()
	a := Analyze(unitCube(), Options{})
	require.Equal(t, 12, a.Triangles)
	require.Equal(t, 8, a.WeldedVertices)
	require.Equal(t, 1.0, a.Volume)
	require.Equal(t, 6.0, a.SurfaceArea)
	require.True(t, a.VolumeKnown)
	require.True(t, a.Watertight)
	require.True(t, a.Manifold)
	require.Equal(t, Vec3{1, 1, 1}, a.Size)
	require.Zero(t, a.BoundaryEdges+a.NonManifoldEdges+a.InconsistentEdges+a.DegenerateTris+a.FlippedFaces)
	require.Len(t, a.Components, 1)
	require.True(t, a.Components[0].Closed)
	require.False(t, a.Components[0].Inverted)
}

func TestVolumeOfOffsetBox(t *testing.T) {
	t.Parallel()
	a := Analyze(boxMesh(Vec3{100, -50, 7}, Vec3{2, 3, 4}), Options{})
	require.InDelta(t, 24, a.Volume, 1e-9)
	require.InDelta(t, 52, a.SurfaceArea, 1e-9)
}

func TestOpenBoxReportsBoundaryEdges(t *testing.T) {
	t.Parallel()
	m := unitCube()
	// Remove the two +z triangles, leaving a square hole of four edges.
	m.Tris = append(m.Tris[:2], m.Tris[4:]...)
	a := Analyze(m, Options{})
	require.Equal(t, 4, a.BoundaryEdges)
	require.False(t, a.Watertight)
	require.True(t, a.Manifold)
	require.False(t, a.VolumeKnown)
	require.False(t, a.Components[0].Closed)
}

func TestNonManifoldEdgeDetected(t *testing.T) {
	t.Parallel()
	m := unitCube()
	// A fin sharing the cube edge v0-v1 makes that edge touch three faces.
	m.Vertices = append(m.Vertices, Vec3{0.5, -1, -1})
	m.Tris = append(m.Tris, Tri{V: [3]int32{0, 1, 8}, Part: -1})
	a := Analyze(m, Options{})
	require.Equal(t, 1, a.NonManifoldEdges)
	require.False(t, a.Manifold)
	require.False(t, a.Watertight)
}

func TestFlippedFaceIsFoundAndCounted(t *testing.T) {
	t.Parallel()
	m := unitCube()
	flipTri(&m.Tris[0])
	a := Analyze(m, Options{})
	require.Equal(t, 3, a.InconsistentEdges)
	require.Equal(t, 1, a.FlippedFaces)
	require.Zero(t, a.NonOrientablePatches)
	require.True(t, a.Watertight, "the surface is still closed")
	checks := Evaluate(&Spec{}, a)
	require.Equal(t, StatusFail, statusOf(t, checks, "consistent_normals"))
}

func TestInsideOutCubeIsInverted(t *testing.T) {
	t.Parallel()
	m := unitCube()
	for i := range m.Tris {
		flipTri(&m.Tris[i])
	}
	a := Analyze(m, Options{})
	require.Zero(t, a.InconsistentEdges)
	require.True(t, a.Components[0].Inverted)
	require.InDelta(t, 1, a.Volume, 1e-12, "volume is the magnitude")
	require.Equal(t, StatusFail, statusOf(t, Evaluate(&Spec{}, a), "consistent_normals"))
}

func TestHollowBoxCavityIsNotInverted(t *testing.T) {
	t.Parallel()
	m := boxMesh(Vec3{}, Vec3{4, 4, 4})
	addBox(m, Vec3{1, 1, 1}, Vec3{2, 2, 2}, -1)
	for i := 12; i < 24; i++ {
		flipTri(&m.Tris[i])
	}
	a := Analyze(m, Options{})
	require.Len(t, a.Components, 2)
	require.True(t, a.Components[1].Cavity)
	require.False(t, a.Components[1].Inverted)
	require.InDelta(t, 64-8, a.Volume, 1e-9)
	require.Equal(t, StatusPass, statusOf(t, Evaluate(&Spec{}, a), "consistent_normals"))
}

func TestDegenerateTrianglesAreCounted(t *testing.T) {
	t.Parallel()
	m := unitCube()
	m.Vertices = append(m.Vertices, Vec3{0.25, 0, 0}, Vec3{0.75, 0, 0})
	// Three collinear, distinct vertices on a cube edge: zero area.
	m.Tris = append(m.Tris, Tri{V: [3]int32{0, 8, 9}, Part: -1})
	// A triangle that names the same corner twice.
	m.Tris = append(m.Tris, Tri{V: [3]int32{1, 1, 3}, Part: -1})
	a := Analyze(m, Options{})
	require.Equal(t, 2, a.DegenerateTris)
	require.Equal(t, StatusFail, statusOf(t, Evaluate(&Spec{}, a), "degenerate_faces"))
	maxTwo := 2
	require.Equal(t, StatusPass, statusOf(t, Evaluate(&Spec{MaxDegenerateFaces: &maxTwo}, a), "degenerate_faces"))
}

func TestTwoComponentsAndGap(t *testing.T) {
	t.Parallel()
	m := unitCube()
	addBox(m, Vec3{3, 0, 0}, Vec3{1, 1, 1}, -1)
	a := Analyze(m, Options{})
	require.Len(t, a.Components, 2)
	require.InDelta(t, 2, a.Components[0].BBoxGap, 1e-12)
	require.InDelta(t, 2, a.Components[1].BBoxGap, 1e-12)
	require.Equal(t, 2.0, a.Volume)
	require.Empty(t, a.Overlaps)

	one := true
	checks := Evaluate(&Spec{Connected: &one, NoFloatingParts: true}, a)
	require.Equal(t, StatusFail, statusOf(t, checks, "components"))
	require.Equal(t, StatusFail, statusOf(t, checks, "floating_parts"))
}

func TestTouchingBoxesAreOneComponentWhenWelded(t *testing.T) {
	t.Parallel()
	// Two boxes whose bounding boxes touch but whose vertices differ stay
	// separate pieces without floating.
	m := unitCube()
	addBox(m, Vec3{1, 0, 0}, Vec3{1, 1, 1}, -1)
	a := Analyze(m, Options{})
	require.Len(t, a.Components, 1, "coincident corner vertices weld the boxes into one piece")
}

func TestOverlappingBoxesIntersect(t *testing.T) {
	t.Parallel()
	m := unitCube()
	addBox(m, Vec3{0.5, 0.5, 0.5}, Vec3{1, 1, 1}, -1)
	a := Analyze(m, Options{})
	require.Len(t, a.Components, 2)
	require.NotEmpty(t, a.Overlaps)
	require.True(t, a.OverlapTested)
	require.False(t, a.OverlapTruncated)
	checks := Evaluate(&Spec{NoOverlappingParts: true}, a)
	require.Equal(t, StatusFail, statusOf(t, checks, "overlapping_parts"))
}

func TestSeparatedAndNestedBoxesDoNotCross(t *testing.T) {
	t.Parallel()
	m := boxMesh(Vec3{}, Vec3{4, 4, 4})
	addBox(m, Vec3{1, 1, 1}, Vec3{2, 2, 2}, -1)
	a := Analyze(m, Options{})
	require.Empty(t, a.Overlaps, "a box fully inside another does not cut its surface")
	checks := Evaluate(&Spec{NoOverlappingParts: true}, a)
	require.Equal(t, StatusPass, statusOf(t, checks, "overlapping_parts"))
}

func TestOverlapBudgetTruncates(t *testing.T) {
	t.Parallel()
	m := unitCube()
	addBox(m, Vec3{0.5, 0.5, 0.5}, Vec3{1, 1, 1}, -1)
	a := Analyze(m, Options{OverlapBudget: 3})
	require.True(t, a.OverlapTruncated)
	require.Equal(t, StatusSkip, statusOf(t, Evaluate(&Spec{NoOverlappingParts: true}, a), "overlapping_parts"))
}

func TestSymmetry(t *testing.T) {
	t.Parallel()
	sym := Analyze(boxMesh(Vec3{-1, -2, 0}, Vec3{2, 4, 3}), Options{})
	matched, total := sym.Symmetry(0, 0, 1e-9)
	require.Equal(t, total, matched)

	// An extra vertex on one side only breaks the mirror.
	m := boxMesh(Vec3{-1, -2, 0}, Vec3{2, 4, 3})
	m.Vertices = append(m.Vertices, Vec3{0.7, 0, 1})
	m.Tris = append(m.Tris, Tri{V: [3]int32{0, 1, 8}, Part: -1})
	a := Analyze(m, Options{})
	matched, total = a.Symmetry(0, 0, 1e-9)
	require.Less(t, matched, total)

	spec := &Spec{Symmetry: &SymmetrySpec{Axis: "x", About: "origin"}}
	require.Equal(t, StatusPass, statusOf(t, Evaluate(spec, sym), "symmetry.x"))
	require.Equal(t, StatusFail, statusOf(t, Evaluate(spec, a), "symmetry.x"))
}

func TestNonFiniteGeometryFailsValidity(t *testing.T) {
	t.Parallel()
	m := unitCube()
	m.Vertices[3][1] = nan()
	a := Analyze(m, Options{})
	require.Positive(t, a.NonFiniteTriangles)
	require.Equal(t, StatusFail, statusOf(t, Evaluate(&Spec{}, a), "mesh_valid"))
}

func TestAnalysisIsDeterministic(t *testing.T) {
	t.Parallel()
	build := func() *Mesh {
		m := unitCube()
		addBox(m, Vec3{0.5, 0.5, 0.5}, Vec3{1, 1, 1}, -1)
		addBox(m, Vec3{5, 5, 5}, Vec3{2, 1, 1}, -1)
		return m
	}
	require.Equal(t, mustJSON(Analyze(build(), Options{})), mustJSON(Analyze(build(), Options{})))
}

func statusOf(t *testing.T, checks []Check, id string) Status {
	t.Helper()
	for _, c := range checks {
		if c.ID == id {
			return c.Status
		}
	}
	t.Fatalf("no check %q in %v", id, checkIDs(checks))
	return ""
}

func checkIDs(checks []Check) []string {
	var ids []string
	for _, c := range checks {
		ids = append(ids, c.ID)
	}
	return ids
}
