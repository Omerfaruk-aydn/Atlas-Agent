//go:build windows

package computer

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

func keyInput(vk uint16, flags uint32) winInput {
	return winInput{Type: inputKeyboard, Payload: keyboardPayload(vk, 0, flags)}
}

func mouseInput(flags uint32) winInput {
	return winInput{Type: inputMouse, Payload: mousePayload(0, 0, 0, flags)}
}

func TestHeldStateTracksPressesUntilReleased(t *testing.T) {
	t.Parallel()
	var h heldState
	h.apply([]winInput{keyInput(0x11, 0), keyInput(0x41, 0)}, true)
	h.apply([]winInput{keyInput(0x11, 0), keyInput(0x41, 0), keyInput(0x41, keyUp)}, false)
	out := h.releaseInputs()
	require.Len(t, out, 1)
	require.Equal(t, uint16(0x11), binary.LittleEndian.Uint16(out[0].Payload[0:2]))
	require.Equal(t, uint32(keyUp), binary.LittleEndian.Uint32(out[0].Payload[4:8]))
}

func TestHeldStateIgnoresUnicodeAndWheel(t *testing.T) {
	t.Parallel()
	var h heldState
	h.apply([]winInput{
		{Type: inputKeyboard, Payload: keyboardPayload(0, 'x', keyUnicode)},
		mouseInput(mouseWheel), mouseInput(mouseMove),
	}, true)
	require.Empty(t, h.releaseInputs())
}

func TestHeldStateMouseButtonsAndOrder(t *testing.T) {
	t.Parallel()
	var h heldState
	h.apply([]winInput{mouseInput(mouseLeftDown), keyInput(0x10, 0)}, true)
	out := h.releaseInputs()
	require.Len(t, out, 2)
	require.Equal(t, uint32(inputMouse), out[0].Type)
	require.Equal(t, uint32(mouseLeftUp), binary.LittleEndian.Uint32(out[0].Payload[12:16]))
	require.Equal(t, uint32(inputKeyboard), out[1].Type)

	// A completed click leaves nothing held.
	var clean heldState
	in := mouseClick(ButtonRight)
	clean.apply(in, true)
	clean.apply(in, false)
	require.Empty(t, clean.releaseInputs())
}

func TestReleasedInputCarriesInjectedTag(t *testing.T) {
	t.Parallel()
	var h heldState
	h.apply([]winInput{keyInput(0x5B, 0), mouseInput(mouseRightDown)}, true)
	for _, in := range h.releaseInputs() {
		off := 24
		if in.Type == inputKeyboard {
			off = 16
		}
		require.Equal(t, InjectedTag, binary.LittleEndian.Uint64(in.Payload[off:off+8]))
	}
}
