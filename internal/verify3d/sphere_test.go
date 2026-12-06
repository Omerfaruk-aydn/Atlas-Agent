package verify3d

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// uvSphere builds a closed, outward-facing UV sphere.
func uvSphere(radius float64, rings, segs int) *Mesh {
	m := &Mesh{Up: "z"}
	m.Vertices = append(m.Vertices, Vec3{0, 0, radius}) // North pole.
	for r := 1; r < rings; r++ {
		phi := math.Pi * float64(r) / float64(rings)
		for s := range segs {
			th := 2 * math.Pi * float64(s) / float64(segs)
			m.Vertices = append(m.Vertices, Vec3{radius * math.Sin(phi) * math.Cos(th), radius * math.Sin(phi) * math.Sin(th), radius * math.Cos(phi)})
		}
	}
	m.Vertices = append(m.Vertices, Vec3{0, 0, -radius}) // South pole.
	south := int32(len(m.Vertices) - 1)
	ring := func(r, s int) int32 { return int32(1 + (r-1)*segs + s%segs) }
	add := func(a, b, c int32) { m.Tris = append(m.Tris, Tri{V: [3]int32{a, b, c}, Part: -1}) }
	for s := range segs {
		add(0, ring(1, s), ring(1, s+1))
	}
	for r := 1; r < rings-1; r++ {
		for s := range segs {
			a, b, c, d := ring(r, s), ring(r, s+1), ring(r+1, s), ring(r+1, s+1)
			add(a, c, b)
			add(b, c, d)
		}
	}
	for s := range segs {
		add(ring(rings-1, s), south, ring(rings-1, s+1))
	}
	return m
}

func TestSphereVolumeAndLargeMeshSpeed(t *testing.T) {
	t.Parallel()
	m := uvSphere(2, 200, 400)
	require.Greater(t, len(m.Tris), 150_000)
	start := time.Now()
	a := Analyze(m, Options{})
	require.True(t, a.Watertight)
	require.Zero(t, a.FlippedFaces)
	require.Len(t, a.Components, 1)
	require.InDelta(t, 4.0/3*math.Pi*8, a.Volume, 0.01*4.0/3*math.Pi*8)
	require.InDelta(t, 4*math.Pi*4, a.SurfaceArea, 0.01*4*math.Pi*4)
	require.Less(t, time.Since(start), 20*time.Second)

	matched, total := a.Symmetry(2, 0, 1e-6)
	require.Equal(t, total, matched, "a sphere is symmetric about its equator")

	v, _ := ViewByName("iso")
	img := Render(m, v, FrameOf(m), RenderOptions{Size: 256})
	require.InDelta(t, 0.212, share(img), 0.02, "the frame is the bounding sphere of the box, so the disc fills a fifth of the picture")
}
