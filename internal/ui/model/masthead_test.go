package model

import (
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	"github.com/stretchr/testify/require"
)

// The masthead is fixed-width header art: every line must stay inside the
// sidebar width at every frame, or the content below it shifts sideways.
func TestMastheadStaysWithinWidth(t *testing.T) {
	t.Parallel()

	for _, width := range []int{1, 2, 3, 5, 9, 34} {
		for _, frame := range []int{0, 1, 30, 60, 600} {
			out := renderMasthead(width, frame)
			for _, line := range strings.Split(out, "\n") {
				require.LessOrEqual(t, lipgloss.Width(line), width, "width %d frame %d: %q", width, frame, line)
			}
		}
	}
}

func TestMastheadSweepsRGB(t *testing.T) {
	t.Parallel()

	first := renderMasthead(34, 0)
	second := renderMasthead(34, 30)
	require.NotEqual(t, first, second)
	require.Equal(t, first, renderMasthead(34, 0))
}
