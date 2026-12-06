package verify3d

import (
	"image"
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"
)

func solid(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill(img, img.Bounds(), c)
	return img
}

var (
	white = color.RGBA{255, 255, 255, 255}
	blue  = color.RGBA{30, 60, 200, 255}
	red   = color.RGBA{200, 30, 30, 255}
)

func withRect(w, h int, r image.Rectangle, c color.RGBA) *image.RGBA {
	img := solid(w, h, white)
	fill(img, r, c)
	return img
}

func TestDiffIdenticalImages(t *testing.T) {
	t.Parallel()
	img := withRect(128, 128, image.Rect(20, 20, 100, 100), blue)
	d := DiffImages(img, img, DiffOptions{})
	require.Zero(t, d.ChangedRatio)
	require.Zero(t, d.MaxDeltaE)
	require.Empty(t, d.Regions)
	require.Equal(t, 1.0, d.SilhouetteIoU)
}

func TestDiffFindsMovedRegion(t *testing.T) {
	t.Parallel()
	ref := withRect(256, 256, image.Rect(20, 20, 120, 120), blue)
	cand := withRect(256, 256, image.Rect(20, 20, 120, 120), blue)
	// A new red block in the lower right.
	fill(cand, image.Rect(180, 180, 240, 240), red)
	d := DiffImages(ref, cand, DiffOptions{})
	require.InDelta(t, 3600.0/65536, d.ChangedRatio, 1e-9)
	require.Len(t, d.Regions, 1)
	r := d.Regions[0]
	require.Equal(t, "lower right", r.Where)
	require.LessOrEqual(t, r.X0, 180)
	require.GreaterOrEqual(t, r.X1, 240)
	require.InDelta(t, 3600.0/65536, r.Share, 1e-9)
	require.Equal(t, 4, len(d.Grid))
	require.Greater(t, d.Grid[3][3], 0.0)
	require.Zero(t, d.Grid[0][0])
	require.Less(t, d.SilhouetteIoU, 1.0)
}

func TestDiffIgnoresImperceptibleNoise(t *testing.T) {
	t.Parallel()
	ref := withRect(128, 128, image.Rect(20, 20, 100, 100), color.RGBA{100, 100, 100, 255})
	cand := withRect(128, 128, image.Rect(20, 20, 100, 100), color.RGBA{102, 101, 100, 255})
	d := DiffImages(ref, cand, DiffOptions{})
	require.Zero(t, d.ChangedRatio)
	require.Positive(t, d.MeanDeltaE)
	// A clearly visible change in the same place is caught.
	cand = withRect(128, 128, image.Rect(20, 20, 100, 100), color.RGBA{140, 100, 100, 255})
	require.Positive(t, DiffImages(ref, cand, DiffOptions{}).ChangedRatio)
}

func TestDiffResizesCandidate(t *testing.T) {
	t.Parallel()
	ref := withRect(100, 100, image.Rect(25, 25, 75, 75), blue)
	cand := withRect(200, 200, image.Rect(50, 50, 150, 150), blue)
	d := DiffImages(ref, cand, DiffOptions{})
	require.Equal(t, 100, d.Width)
	require.Less(t, d.ChangedRatio, 0.05)
}

func TestDiffHandlesTransparency(t *testing.T) {
	t.Parallel()
	ref := image.NewRGBA(image.Rect(0, 0, 64, 64))
	fill(ref, image.Rect(10, 10, 50, 50), blue)
	cand := image.NewRGBA(image.Rect(0, 0, 64, 64))
	fill(cand, image.Rect(10, 10, 50, 50), blue)
	d := DiffImages(ref, cand, DiffOptions{})
	require.Zero(t, d.ChangedRatio)
	require.Equal(t, 1.0, d.SilhouetteIoU)
}

func TestSilhouetteMatchIgnoresPositionAndScale(t *testing.T) {
	t.Parallel()
	small := withRect(200, 200, image.Rect(10, 10, 60, 40), blue)
	big := withRect(400, 300, image.Rect(100, 100, 300, 220), red)
	iou, aspect, ok := SilhouetteMatch(small, big)
	require.True(t, ok)
	require.InDelta(t, 1, iou, 1e-9)
	require.InDelta(t, 0, aspect, 1e-9)

	tall := withRect(200, 200, image.Rect(10, 10, 40, 150), blue)
	iou, aspect, ok = SilhouetteMatch(small, tall)
	require.True(t, ok)
	require.Greater(t, aspect, 0.5, "different proportions show in the aspect, not the stretched overlap")
	_ = iou

	_, _, ok = SilhouetteMatch(small, solid(50, 50, white))
	require.False(t, ok)
}

func TestSilhouetteDifferentShape(t *testing.T) {
	t.Parallel()
	square := withRect(200, 200, image.Rect(50, 50, 150, 150), blue)
	// An L shape inside the same bounds.
	l := withRect(200, 200, image.Rect(50, 50, 150, 150), blue)
	fill(l, image.Rect(100, 50, 150, 100), white)
	iou, _, ok := SilhouetteMatch(square, l)
	require.True(t, ok)
	require.InDelta(t, 0.75, iou, 0.02)
}
