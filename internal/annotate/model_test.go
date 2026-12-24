package annotate

import (
	"image/color"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseColor(t *testing.T) {
	t.Parallel()

	red, err := ParseColor("RED", DefaultColor())
	require.NoError(t, err)
	require.Equal(t, color.RGBA{R: 0xff, G: 0x3b, B: 0x30, A: 0xff}, red)

	short, err := ParseColor("#0f8", color.RGBA{})
	require.NoError(t, err)
	require.Equal(t, color.RGBA{R: 0x00, G: 0xff, B: 0x88, A: 0xff}, short)

	alpha, err := ParseColor("#ff000080", color.RGBA{})
	require.NoError(t, err)
	require.Equal(t, uint8(0x80), alpha.A)
	require.Equal(t, uint8(0x80), alpha.R)
	require.Zero(t, alpha.G)
	require.Zero(t, alpha.B)

	def, err := ParseColor("", DefaultColor())
	require.NoError(t, err)
	require.Equal(t, DefaultColor(), def)

	for _, bad := range []string{"#12", "#gggggg", "#1234567", "chartreuse"} {
		_, err := ParseColor(bad, color.RGBA{})
		require.Error(t, err, bad)
	}
}

func TestNormalizeValidation(t *testing.T) {
	t.Parallel()

	ex, ey := 100, 100

	valid := Request{
		AutoHideMS: 1500,
		Annotations: []Annotation{
			{Type: ShapeArrow, X: 10, Y: 10, EndX: &ex, EndY: &ey, Color: "yellow"},
			{Type: ShapeCircle, X: 50, Y: 50, Radius: 20, Fill: "#ff000080"},
			{Type: ShapeRect, X: 10, Y: 10, Width: 40, Height: 30},
			{Type: ShapeText, X: 5, Y: 5, Text: "hello\nworld", FontSize: 18},
			{Type: ShapeUnderline, X: 1, Y: 1, EndX: &ex, EndY: &ey},
			{Type: ShapeBadge, X: 80, Y: 80, Text: "2", Color: "blue"},
			{Type: ShapeRect, X: 10, Y: 10, Width: 40, Height: 30, CornerRadius: 12},
			{Type: ShapeSpotlight, X: 10, Y: 10, Width: 60, Height: 40},
			{Type: ShapeSpotlight, X: 10, Y: 10, Width: 60, Height: 40, CornerRadius: 10, Fill: "#00000066"},
		},
	}
	got, err := Normalize(valid)
	require.NoError(t, err)
	require.Equal(t, DefaultStroke, got.Annotations[0].StrokeWidth)
	require.Equal(t, DefaultUnderline, got.Annotations[4].StrokeWidth)
	require.Equal(t, DefaultFontSize, got.Annotations[2].FontSize)
	require.Equal(t, DefaultBadgeRadius, got.Annotations[5].Radius)
	require.Equal(t, 12, got.Annotations[6].CornerRadius)
	require.Equal(t, DefaultSpotlightCorner, got.Annotations[7].CornerRadius)
	require.Equal(t, 10, got.Annotations[8].CornerRadius)

	// Bounds are only enforced when supplied.
	bounds := Rect{X: 0, Y: 0, Width: 500, Height: 400}
	_, err = normalizeRequest(Request{Annotations: []Annotation{
		{Type: ShapeCircle, X: 100, Y: 100, Radius: 20},
	}}, &bounds)
	require.NoError(t, err)

	_, err = normalizeRequest(Request{Annotations: []Annotation{
		{Type: ShapeCircle, X: 10, Y: 100, Radius: 20},
	}}, &bounds)
	require.ErrorContains(t, err, "does not fit the virtual screen")

	_, err = normalizeRequest(Request{Annotations: []Annotation{
		{Type: ShapeBadge, X: 10, Y: 100, Radius: 20, Text: "1"},
	}}, &bounds)
	require.ErrorContains(t, err, "does not fit the virtual screen")

	_, err = normalizeRequest(Request{Annotations: []Annotation{
		{Type: ShapeSpotlight, X: 400, Y: 100, Width: 200, Height: 40},
	}}, &bounds)
	require.ErrorContains(t, err, "does not fit the virtual screen")

	_, err = normalizeRequest(Request{Annotations: []Annotation{
		{Type: ShapeBadge, X: 100, Y: 100, Text: "3"},
		{Type: ShapeSpotlight, X: 50, Y: 50, Width: 100, Height: 60},
	}}, &bounds)
	require.NoError(t, err)

	same := 5
	cases := map[string]Request{
		"arrow without end": {Annotations: []Annotation{{Type: ShapeArrow, X: 0, Y: 0}}},
		"arrow same point":  {Annotations: []Annotation{{Type: ShapeArrow, X: 5, Y: 5, EndX: &same, EndY: &same}}},
		"circle radius":     {Annotations: []Annotation{{Type: ShapeCircle, X: 10, Y: 10, Radius: 1}}},
		"rect size":         {Annotations: []Annotation{{Type: ShapeRect, X: 10, Y: 10, Width: 0, Height: 5}}},
		"text empty":        {Annotations: []Annotation{{Type: ShapeText, X: 10, Y: 10, Text: "  "}}},
		"text too long":     {Annotations: []Annotation{{Type: ShapeText, X: 10, Y: 10, Text: strings.Repeat("a", MaxTextRunes+1)}}},
		"unknown type":      {Annotations: []Annotation{{Type: "ellipse", X: 10, Y: 10}}},
		"bad fill":          {Annotations: []Annotation{{Type: ShapeArrow, X: 0, Y: 0, EndX: &ex, EndY: &ey, Fill: "red"}}},
		"stroke width":      {Annotations: []Annotation{{Type: ShapeLine, X: 0, Y: 0, EndX: &ex, EndY: &ey, StrokeWidth: 200}}},
		"font size":         {Annotations: []Annotation{{Type: ShapeText, X: 0, Y: 0, Text: "x", FontSize: 4}}},
		"badge no text":     {Annotations: []Annotation{{Type: ShapeBadge, X: 10, Y: 10, Text: " "}}},
		"badge text long":   {Annotations: []Annotation{{Type: ShapeBadge, X: 10, Y: 10, Text: strings.Repeat("a", MaxBadgeRunes+1)}}},
		"badge tiny":        {Annotations: []Annotation{{Type: ShapeBadge, X: 10, Y: 10, Text: "1", Radius: MinBadgeRadius - 1}}},
		"badge huge":        {Annotations: []Annotation{{Type: ShapeBadge, X: 10, Y: 10, Text: "1", Radius: MaxBadgeRadius + 1}}},
		"badge fill":        {Annotations: []Annotation{{Type: ShapeBadge, X: 10, Y: 10, Text: "1", Fill: "red"}}},
		"spotlight zero":    {Annotations: []Annotation{{Type: ShapeSpotlight, X: 10, Y: 10, Width: 0, Height: 20}}},
		"spotlight corner":  {Annotations: []Annotation{{Type: ShapeSpotlight, X: 10, Y: 10, Width: 20, Height: 20, CornerRadius: MaxCornerRadius + 1}}},
		"rect corner":       {Annotations: []Annotation{{Type: ShapeRect, X: 10, Y: 10, Width: 20, Height: 20, CornerRadius: -1}}},
		"auto hide":         {AutoHideMS: MaxAutoHideMS + 1},
	}
	for name, req := range cases {
		_, err := Normalize(req)
		require.Error(t, err, name)
	}

	tooMany := Request{Annotations: make([]Annotation, MaxAnnotations+1)}
	_, err = Normalize(tooMany)
	require.ErrorContains(t, err, "too many annotations")
}
