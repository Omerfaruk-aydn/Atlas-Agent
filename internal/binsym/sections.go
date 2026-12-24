package binsym

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
)

// decompressZDebug expands the GNU/LLVM legacy compressed debug section
// ("ZLIB" + big-endian uncompressed size + zlib stream) used by Go on
// Windows and older ELF/Mach-O linkers. Plain sections are returned as-is.
func decompressZDebug(raw []byte) []byte {
	if len(raw) < 12 || string(raw[:4]) != "ZLIB" {
		return raw
	}
	size := binary.BigEndian.Uint64(raw[4:12])
	if size == 0 || size > 512<<20 {
		return nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(raw[12:]))
	if err != nil {
		return nil
	}
	defer zr.Close()
	out := make([]byte, size)
	if _, err := io.ReadFull(zr, out); err != nil {
		return nil
	}
	return out
}

type peSectionData struct {
	rva  uint64
	size uint64
	data []byte
}

func (s *BinarySymbolizer) peReadRVA(rva uint64, n int) ([]byte, bool) {
	if n < 0 {
		return nil, false
	}
	for _, sec := range s.peSections {
		if rva < sec.rva {
			continue
		}
		off := rva - sec.rva
		if off > uint64(len(sec.data)) || off+uint64(n) > uint64(len(sec.data)) {
			continue
		}
		return sec.data[off : off+uint64(n)], true
	}
	return nil, false
}
