package verify3d

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseSpecJSONAndYAMLAgree(t *testing.T) {
	t.Parallel()
	js := `{"name":"Shelf","units":"mm","dimensions":{"x":{"target":400,"tolerance":2},"z":300},"max_triangles":5000,
	 "watertight":true,"required_parts":["Leg*",{"name":"Top","min_triangles":2}],"symmetry":{"axis":"x"}}`
	yml := `
name: Shelf
units: mm
dimensions:
  x: {target: 400, tolerance: 2}
  z: 300
max_triangles: 5000
watertight: true
required_parts:
  - Leg*
  - {name: Top, min_triangles: 2}
symmetry:
  axis: x
`
	a, err := ParseSpec([]byte(js))
	require.NoError(t, err)
	b, err := ParseSpec([]byte(yml))
	require.NoError(t, err)
	require.Equal(t, mustJSON(a), mustJSON(b))
	require.Equal(t, "Leg*", a.RequiredParts[0].Name)
	require.Equal(t, 2, a.RequiredParts[1].MinTriangles)
	require.Equal(t, 300.0, *a.Dimensions["z"].Target)

	// A stored spec parses back to itself.
	again, err := ParseSpec([]byte(mustJSON(a)))
	require.NoError(t, err)
	require.Equal(t, mustJSON(a), mustJSON(again))
}

func TestParseSpecRejectsMistakes(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"unknown field":     `{"watertigt":true}`,
		"bad unit":          `{"units":"parsec"}`,
		"bad axis":          `{"dimensions":{"w":{"target":1}}}`,
		"empty dimension":   `{"dimensions":{"x":{}}}`,
		"min above max":     `{"dimensions":{"x":{"min":5,"max":1}}}`,
		"bad symmetry axis": `{"symmetry":{"axis":"q"}}`,
		"bad view":          `{"visual":{"views":["sideways"]}}`,
		"connected clash":   `{"connected":true,"max_components":3}`,
		"unknown in range":  `{"dimensions":{"x":{"target":1,"tolrance":2}}}`,
		"empty":             ``,
		"bad size":          `{"visual":{"size":4}}`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseSpec([]byte(text))
			require.Error(t, err)
		})
	}
}

func fptr(v float64) *float64 { return &v }
func iptr(v int) *int         { return &v }
func bptr(v bool) *bool       { return &v }

func TestRangeCheck(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		r    Range
		v    float64
		want bool
	}{
		{"exact", Range{Target: fptr(10)}, 10, true},
		{"default 1 percent inside", Range{Target: fptr(100)}, 100.9, true},
		{"default 1 percent outside", Range{Target: fptr(100)}, 101.5, false},
		{"absolute tolerance", Range{Target: fptr(10), Tolerance: fptr(0.5)}, 10.4, true},
		{"absolute tolerance outside", Range{Target: fptr(10), Tolerance: fptr(0.5)}, 10.6, false},
		{"percent tolerance", Range{Target: fptr(200), TolerancePct: fptr(5)}, 191, true},
		{"percent outside", Range{Target: fptr(200), TolerancePct: fptr(5)}, 189.9, false},
		{"below min", Range{Min: fptr(5)}, 4.99, false},
		{"above max", Range{Max: fptr(5)}, 5.01, false},
		{"within bounds", Range{Min: fptr(1), Max: fptr(5)}, 3, true},
		{"boundary", Range{Max: fptr(5)}, 5, true},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, tc.r.check(tc.v), tc.name)
	}
}

// specCase is one row of the evaluation table.
type specCase struct {
	name string
	spec Spec
	mesh func() *Mesh
	want map[string]Status
}

func TestEvaluateTable(t *testing.T) {
	t.Parallel()
	cube := unitCube
	open := func() *Mesh {
		m := unitCube()
		m.Tris = m.Tris[:10]
		return m
	}
	named := func() *Mesh {
		m := &Mesh{Up: "z"}
		leg := m.part("Leg_L")
		addBox(m, Vec3{0, 0, 0}, Vec3{1, 1, 3}, leg)
		top := m.part("Top")
		addBox(m, Vec3{-1, -1, 3}, Vec3{3, 3, 0.5}, top)
		return m
	}
	cases := []specCase{
		{"empty spec passes hygiene", Spec{}, cube, map[string]Status{"mesh_valid": StatusPass, "degenerate_faces": StatusPass, "consistent_normals": StatusPass}},
		{
			"dimension target ok",
			Spec{Dimensions: map[string]Range{"x": {Target: fptr(1)}, "y": {Target: fptr(1)}, "z": {Target: fptr(1)}}},
			cube,
			map[string]Status{"dimension.x": StatusPass, "dimension.y": StatusPass, "dimension.z": StatusPass},
		},
		{"dimension too tall", Spec{Dimensions: map[string]Range{"z": {Target: fptr(1.5), Tolerance: fptr(0.1)}}}, cube, map[string]Status{"dimension.z": StatusFail}},
		{"dimension max", Spec{Dimensions: map[string]Range{"x": {Max: fptr(0.9)}}}, cube, map[string]Status{"dimension.x": StatusFail}},
		{"on ground ok", Spec{OnGround: true}, cube, map[string]Status{"on_ground": StatusPass}},
		{"on ground floating", Spec{OnGround: true}, func() *Mesh { return boxMesh(Vec3{0, 0, 2}, Vec3{1, 1, 1}) }, map[string]Status{"on_ground": StatusFail}},
		{"triangle budget ok", Spec{MaxTriangles: iptr(12)}, cube, map[string]Status{"triangles": StatusPass}},
		{"triangle budget exceeded", Spec{MaxTriangles: iptr(11)}, cube, map[string]Status{"triangles": StatusFail}},
		{"min triangles", Spec{MinTriangles: iptr(100)}, cube, map[string]Status{"triangles": StatusFail}},
		{"watertight cube", Spec{Watertight: bptr(true)}, cube, map[string]Status{"watertight": StatusPass}},
		{"watertight open", Spec{Watertight: bptr(true)}, open, map[string]Status{"watertight": StatusFail}},
		{"manifold open", Spec{Manifold: bptr(true)}, open, map[string]Status{"manifold": StatusPass}},
		{"printable cube", Spec{Printable: bptr(true)}, cube, map[string]Status{"printable": StatusPass, "watertight": StatusPass}},
		{"printable open", Spec{Printable: bptr(true)}, open, map[string]Status{"printable": StatusFail}},
		{"volume ok", Spec{Volume: &Range{Target: fptr(1), Tolerance: fptr(0.01)}}, cube, map[string]Status{"volume": StatusPass}},
		{"volume wrong", Spec{Volume: &Range{Min: fptr(2)}}, cube, map[string]Status{"volume": StatusFail}},
		{"volume undefined when open", Spec{Volume: &Range{Min: fptr(0.1)}}, open, map[string]Status{"volume": StatusFail}},
		{"surface area", Spec{SurfaceArea: &Range{Target: fptr(6)}}, cube, map[string]Status{"surface_area": StatusPass}},
		{"single component", Spec{Connected: bptr(true)}, cube, map[string]Status{"components": StatusPass}},
		{"component count window", Spec{MinComponents: iptr(2), MaxComponents: iptr(3)}, cube, map[string]Status{"components": StatusFail}},
		{"required part present", Spec{RequiredParts: []PartSpec{{Name: "leg*"}}}, named, map[string]Status{"part:leg*": StatusPass}},
		{"required part missing", Spec{RequiredParts: []PartSpec{{Name: "Shelf_Back"}}}, named, map[string]Status{"part:Shelf_Back": StatusFail}},
		{"required part size", Spec{RequiredParts: []PartSpec{{Name: "Top", Dimensions: map[string]Range{"z": {Target: fptr(0.5)}}}}}, named, map[string]Status{"part:Top": StatusPass}},
		{"required part wrong size", Spec{RequiredParts: []PartSpec{{Name: "Top", Dimensions: map[string]Range{"z": {Target: fptr(2)}}}}}, named, map[string]Status{"part:Top": StatusFail}},
		{"required part on unnamed file", Spec{RequiredParts: []PartSpec{{Name: "Top"}}}, cube, map[string]Status{"part:Top": StatusFail}},
		{"floating parts none", Spec{NoFloatingParts: true}, named, map[string]Status{"floating_parts": StatusPass}},
		{"symmetry centre", Spec{Symmetry: &SymmetrySpec{Axis: "y"}}, cube, map[string]Status{"symmetry.y": StatusPass}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checks := Evaluate(&tc.spec, Analyze(tc.mesh(), Options{}))
			for id, want := range tc.want {
				require.Equal(t, want, statusOf(t, checks, id), "check %s in %v", id, checkIDs(checks))
			}
		})
	}
}

func TestFailingChecksCarryMeasuredExpectedAndHint(t *testing.T) {
	t.Parallel()
	spec := &Spec{Units: "mm", Dimensions: map[string]Range{"z": {Target: fptr(2), Tolerance: fptr(0.01)}}}
	checks := Evaluate(spec, Analyze(unitCube(), Options{}))
	var c Check
	for _, x := range checks {
		if x.ID == "dimension.z" {
			c = x
		}
	}
	require.Equal(t, StatusFail, c.Status)
	require.Equal(t, "1 mm", c.Measured)
	require.Equal(t, "2 ± 0.01 mm", c.Expected)
	require.Contains(t, c.Hint, "scale the model along z by 2")
}

func TestVerdictCounts(t *testing.T) {
	t.Parallel()
	pass, failed, passed := Verdict([]Check{{Status: StatusPass}, {Status: StatusInfo}, {Status: StatusSkip}})
	require.True(t, pass)
	require.Equal(t, 0, failed)
	require.Equal(t, 1, passed)
	pass, failed, _ = Verdict([]Check{{Status: StatusPass}, {Status: StatusFail}})
	require.False(t, pass)
	require.Equal(t, 1, failed)
}
