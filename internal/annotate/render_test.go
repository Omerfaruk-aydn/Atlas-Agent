package annotate

import (
	"image"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderCanvasDrawsAllShapes(t *testing.T) {
	t.Parallel()

	ex, ey := 160, 90
	bounds := Rect{X: -200, Y: 50, Width: 400, Height: 300}
	annotations := []Annotation{
		{Type: ShapeArrow, X: 10, Y: 10, EndX: &ex, EndY: &ey, StrokeWidth: 6, Color: "#ff3b30"},
		{Type: ShapeLine, X: 20, Y: 40, EndX: &ex, EndY: &ey, StrokeWidth: 4},
		{Type: ShapeUnderline, X: 30, Y: 60, EndX: &ex, EndY: &ey, StrokeWidth: 8},
		{Type: ShapeCircle, X: 120, Y: 120, Radius: 40, StrokeWidth: 5, Fill: "#0a84ff40"},
		{Type: ShapeRect, X: 40, Y: 160, Width: 120, Height: 60, StrokeWidth: 4, Fill: "yellow"},
		{Type: ShapeText, X: 10, Y: 200, Text: "guide\nline 2", FontSize: 24},
	}
	img := renderCanvas(bounds, annotations)
	require.Equal(t, image.Rect(0, 0, 400, 300), img.Bounds())

	drawn := 0
	for _, alpha := range img.Pix[3:] {
		if alpha != 0 {
			drawn++
		}
	}
	require.Greater(t, drawn, 1000, "expected visible annotation pixels")

	// Arrow tip lands at its screen-relative position.
	tip := img.RGBAAt(ex+200, ey-50)
	require.Greater(t, tip.A, uint8(100))
}

func TestRenderCanvasSpotlightAndBadge(t *testing.T) {
	t.Parallel()

	bounds := Rect{Width: 320, Height: 200}
	img := renderCanvas(bounds, []Annotation{
		{Type: ShapeSpotlight, X: 80, Y: 50, Width: 120, Height: 80, CornerRadius: 16, Fill: "#00000080"},
		{Type: ShapeBadge, X: 250, Y: 100, Radius: 20, Color: "blue", Text: "2"},
	})

	// The dim layer covers everything outside the cutout.
	dim := img.RGBAAt(10, 10)
	require.Greater(t, dim.A, uint8(120))
	require.Less(t, dim.R, dim.A)
	// The cutout center is fully transparent.
	require.Zero(t, img.RGBAAt(140, 90).A)
	// The feather softly transitions between dim and cutout.
	feather := img.RGBAAt(70, 90)
	require.Greater(t, dim.A, feather.A)
	require.Greater(t, feather.A, uint8(0))
	// The badge body is opaque and keeps its accent hue.
	body := img.RGBAAt(260, 100)
	require.Equal(t, uint8(0xff), body.A)
	require.Greater(t, body.B, body.R)
	// The centered badge label draws bright near-white glyph pixels.
	bright := uint8(0)
	for y := 84; y <= 116; y++ {
		for x := 236; x <= 264; x++ {
			if r := img.RGBAAt(x, y).R; r > bright {
				bright = r
			}
		}
	}
	require.Greater(t, bright, uint8(180))
}

func TestRenderCanvasEmpty(t *testing.T) {
	t.Parallel()

	bounds := Rect{Width: 64, Height: 32}
	img := renderCanvas(bounds, nil)
	require.Equal(t, image.Rect(0, 0, 64, 32), img.Bounds())
	for i, v := range img.Pix {
		require.Zero(t, v, "pixel byte %d", i)
	}
}
