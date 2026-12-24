package binsym

import (
	"debug/pe"
	"encoding/binary"
	"sort"
)

// peDataDirectory returns the export and exception directory RVAs/sizes.
func peDataDirectories(f *pe.File) (exportRVA, exportSize, excRVA, excSize uint64) {
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		if len(h.DataDirectory) > 3 {
			exportRVA = uint64(h.DataDirectory[0].VirtualAddress)
			exportSize = uint64(h.DataDirectory[0].Size)
			excRVA = uint64(h.DataDirectory[3].VirtualAddress)
			excSize = uint64(h.DataDirectory[3].Size)
		}
	case *pe.OptionalHeader32:
		if len(h.DataDirectory) > 3 {
			exportRVA = uint64(h.DataDirectory[0].VirtualAddress)
			exportSize = uint64(h.DataDirectory[0].Size)
			excRVA = uint64(h.DataDirectory[3].VirtualAddress)
			excSize = uint64(h.DataDirectory[3].Size)
		}
	}
	return
}

// parsePEExports indexes the PE export table so stripped DLLs without DWARF
// or a symbol table still resolve to their nearest exported function.
func (s *BinarySymbolizer) parsePEExports(f *pe.File) {
	exportRVA, exportSize, _, _ := peDataDirectories(f)
	if exportRVA == 0 || exportSize == 0 {
		return
	}
	dir, ok := s.peReadRVA(exportRVA, 40)
	if !ok {
		return
	}
	numFuncs := binary.LittleEndian.Uint32(dir[20:24])
	numNames := binary.LittleEndian.Uint32(dir[24:28])
	funcsRVA := uint64(binary.LittleEndian.Uint32(dir[28:32]))
	namesRVA := uint64(binary.LittleEndian.Uint32(dir[32:36]))
	ordinalsRVA := uint64(binary.LittleEndian.Uint32(dir[36:40]))
	if numFuncs == 0 || numNames == 0 || numNames > 100000 || numFuncs > 200000 {
		return
	}
	funcs, ok := s.peReadRVA(funcsRVA, int(numFuncs)*4)
	if !ok {
		return
	}
	names, ok := s.peReadRVA(namesRVA, int(numNames)*4)
	if !ok {
		return
	}
	ordinals, ok := s.peReadRVA(ordinalsRVA, int(numNames)*2)
	if !ok {
		return
	}
	for i := uint32(0); i < numNames; i++ {
		namePtr := uint64(binary.LittleEndian.Uint32(names[i*4 : i*4+4]))
		ord := uint32(binary.LittleEndian.Uint16(ordinals[i*2 : i*2+2]))
		if ord >= numFuncs {
			continue
		}
		fnRVA := uint64(binary.LittleEndian.Uint32(funcs[ord*4 : ord*4+4]))
		if fnRVA == 0 {
			continue
		}
		// Ignore forwarded exports (RVA inside the export directory).
		if exportRVA <= fnRVA && fnRVA < exportRVA+exportSize {
			continue
		}
		name, ok := s.peReadCString(namePtr, 512)
		if !ok || name == "" {
			continue
		}
		s.exports = append(s.exports, symEntry{addr: s.ImageBase + fnRVA, name: name})
	}
	sort.Slice(s.exports, func(i, j int) bool { return s.exports[i].addr < s.exports[j].addr })
}

func (s *BinarySymbolizer) peReadCString(rva uint64, maxLen int) (string, bool) {
	var out []byte
	for off := 0; off < maxLen; off++ {
		b, ok := s.peReadRVA(rva+uint64(off), 1)
		if !ok {
			return "", false
		}
		if b[0] == 0 {
			return string(out), true
		}
		out = append(out, b[0])
	}
	return "", false
}
