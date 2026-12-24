//go:build windows

package computer

import (
	"encoding/binary"
	"sort"
	"sync"
)

// heldInput remembers which keys and mouse buttons this package has
// pressed and not yet released. Every press the package sends is a
// down-and-up pair in one SendInput batch, so nothing stays down in
// normal operation; the record exists for the failure case, where a batch
// is accepted only in part or the process is stopped mid-gesture. Only
// input this package sent is tracked, so releasing never touches a key the
// person is holding.
var heldInput heldState

type heldState struct {
	mu    sync.Mutex
	keys  map[uint16]bool
	mouse map[uint32]uint32
}

// mouseUpFor maps a mouse-down flag to the matching up flag.
var mouseUpFor = map[uint32]uint32{
	mouseLeftDown:   mouseLeftUp,
	mouseRightDown:  mouseRightUp,
	mouseMiddleDown: mouseMiddleUp,
}

// mouseDownFor maps a mouse-up flag back to its down flag.
var mouseDownFor = map[uint32]uint32{
	mouseLeftUp:   mouseLeftDown,
	mouseRightUp:  mouseRightDown,
	mouseMiddleUp: mouseMiddleDown,
}

// apply records the effect of inputs. With downsOnly only presses are
// recorded: called before a send, it keeps a key marked as held if the
// send fails before its release goes out.
func (h *heldState) apply(inputs []winInput, downsOnly bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, in := range inputs {
		switch in.Type {
		case inputKeyboard:
			vk := binary.LittleEndian.Uint16(in.Payload[0:2])
			flags := binary.LittleEndian.Uint32(in.Payload[4:8])
			if vk == 0 || flags&keyUnicode != 0 {
				continue
			}
			if flags&keyUp == 0 {
				if h.keys == nil {
					h.keys = map[uint16]bool{}
				}
				h.keys[vk] = true
			} else if !downsOnly {
				delete(h.keys, vk)
			}
		case inputMouse:
			flags := binary.LittleEndian.Uint32(in.Payload[12:16])
			for down, up := range mouseUpFor {
				if flags&down != 0 {
					if h.mouse == nil {
						h.mouse = map[uint32]uint32{}
					}
					h.mouse[down] = up
				}
			}
			if !downsOnly {
				for up, down := range mouseDownFor {
					if flags&up != 0 {
						delete(h.mouse, down)
					}
				}
			}
		}
	}
}

// releaseInputs returns the input that releases everything held, mouse
// buttons first, keys in a stable order.
func (h *heldState) releaseInputs() []winInput {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []winInput
	downs := make([]uint32, 0, len(h.mouse))
	for down := range h.mouse {
		downs = append(downs, down)
	}
	sort.Slice(downs, func(i, j int) bool { return downs[i] < downs[j] })
	for _, down := range downs {
		out = append(out, winInput{Type: inputMouse, Payload: mousePayload(0, 0, 0, h.mouse[down])})
	}
	vks := make([]int, 0, len(h.keys))
	for vk := range h.keys {
		vks = append(vks, int(vk))
	}
	sort.Ints(vks)
	for _, vk := range vks {
		out = append(out, winInput{Type: inputKeyboard, Payload: keyboardPayload(uint16(vk), 0, keyUp)})
	}
	return out
}

// ReleaseHeld releases every key and mouse button this package pressed and
// has not released, for example after a stopped gesture or an error. It is
// safe to call at any time and does nothing when nothing is held.
func (b *windowsBackend) ReleaseHeld() error {
	inputs := heldInput.releaseInputs()
	if len(inputs) == 0 {
		return nil
	}
	return sendInputs(inputs)
}
