package anim

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFrozenAnimNeverTicks pins reduced-motion: a frozen spinner
// renders its label but Start/Animate never advance it.
func TestFrozenAnimNeverTicks(t *testing.T) {
	t.Parallel()

	a := New(Settings{ID: "frozen-1", Label: "Working", Size: 5, FPS: 60, Frozen: true})
	require.True(t, a.Frozen())
	require.Nil(t, a.Start(), "frozen anim must not arm a tick chain")

	before := a.Render()
	require.Contains(t, before, "Working")

	for range 5 {
		require.Nil(t, a.Animate(StepMsg{ID: "frozen-1", Gen: a.gen.Load()}))
	}
	require.Equal(t, before, a.Render(), "frozen render must be stable")
}
