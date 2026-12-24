//go:build windows

package annotate

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWindowsServiceShowHide(t *testing.T) {
	bounds, err := platformBounds()
	require.NoError(t, err)
	require.Greater(t, bounds.Width, 0)
	require.Greater(t, bounds.Height, 0)

	svc, err := NewService()
	if err != nil {
		t.Skipf("annotation overlay unavailable in this session: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	state := svc.State()
	require.False(t, state.Visible)
	require.Equal(t, bounds, state.Bounds)

	ex, ey := bounds.X+bounds.Width/2, bounds.Y+bounds.Height/2
	bx, by := bounds.X+bounds.Width/5, bounds.Y+bounds.Height/5
	state, err = svc.Show(Request{
		AutoHideMS: 60_000,
		Annotations: []Annotation{
			{
				Type: ShapeArrow,
				X:    bounds.X + 10,
				Y:    bounds.Y + 10,
				EndX: &ex,
				EndY: &ey,
			},
			{
				Type:         ShapeSpotlight,
				X:            bx,
				Y:            by,
				Width:        bounds.Width / 3,
				Height:       bounds.Height / 3,
				CornerRadius: 24,
			},
			{Type: ShapeBadge, X: bounds.X + bounds.Width/8, Y: bounds.Y + bounds.Height/8, Text: "1"},
			{Type: ShapeRect, X: bx, Y: by, Width: bounds.Width / 6, Height: bounds.Height / 6, CornerRadius: 18},
			{Type: ShapeText, X: bounds.X + bounds.Width/4, Y: bounds.Y + bounds.Height/4, Text: "guide step 1"},
		},
	})
	require.NoError(t, err)
	require.True(t, state.Visible)
	require.Equal(t, 5, state.Count)
	require.Equal(t, 60_000, state.AutoHideMS)

	state, err = svc.Show(Request{})
	require.NoError(t, err)
	require.False(t, state.Visible)
	require.Zero(t, state.Count)
	require.NoError(t, svc.Hide())

	state, err = svc.Show(Request{
		AutoHideMS: 20,
		Annotations: []Annotation{{
			Type:     ShapeText,
			X:        bounds.X + 20,
			Y:        bounds.Y + 20,
			Text:     "auto hide",
			FontSize: 20,
		}},
	})
	require.NoError(t, err)
	require.True(t, state.Visible)
	require.Eventually(t, func() bool { return !svc.State().Visible }, 2*time.Second, 10*time.Millisecond)
}

func TestWindowsServiceRejectsOutOfBounds(t *testing.T) {
	t.Parallel()

	svc, err := NewService()
	if err != nil {
		t.Skipf("annotation overlay unavailable in this session: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	bounds, err := platformBounds()
	require.NoError(t, err)
	_, err = svc.Show(Request{Annotations: []Annotation{{
		Type:   ShapeCircle,
		X:      bounds.X - 10,
		Y:      bounds.Y + 10,
		Radius: 5,
	}}})
	require.ErrorContains(t, err, "does not fit the virtual screen")
	require.False(t, svc.State().Visible)
}
