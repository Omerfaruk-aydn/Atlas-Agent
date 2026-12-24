package binsym

import (
	"debug/dwarf"
	"encoding/binary"
	"io"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// LineToPCs returns link-time addresses whose source location is file:line.
// It scans DWARF line tables and Go pclntab so live debuggers can translate
// source breakpoints without a symbol server.
func (s *BinarySymbolizer) LineToPCs(file string, line int) []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureIndexLocked()
	if line <= 0 || file == "" {
		return nil
	}
	var stmtPCs, allPCs []uint64
	seenStmt := map[uint64]bool{}
	seenAll := map[uint64]bool{}
	appendPC := func(dst *[]uint64, seen map[uint64]bool, pc uint64) {
		if pc != 0 && !seen[pc] && len(*dst) < 64 {
			seen[pc] = true
			*dst = append(*dst, pc)
		}
	}
	if s.dw != nil {
		for i := range s.cus {
			lr, err := s.dw.LineReader(&s.cus[i].entry)
			if err != nil || lr == nil {
				continue
			}
			var le dwarf.LineEntry
			for {
				if err := lr.Next(&le); err != nil {
					if err == io.EOF {
						break
					}
					break
				}
				if le.EndSequence {
					continue
				}
				if le.Line != line || le.File == nil {
					continue
				}
				if !sourcePathMatches(le.File.Name, file) {
					continue
				}
				appendPC(&allPCs, seenAll, le.Address)
				if le.IsStmt && !le.PrologueEnd {
					appendPC(&stmtPCs, seenStmt, le.Address)
				}
			}
		}
	}
	out := stmtPCs
	if len(out) == 0 {
		out = allPCs
	}
	if len(out) == 0 {
		for _, tab := range s.goTables {
			for fname := range tab.Files {
				if !sourcePathMatches(fname, file) {
					continue
				}
				if pc, _, err := tab.LineToPC(fname, line); err == nil {
					appendPC(&out, seenStmt, pc)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// ChooseBreakpointPC finds the best runtime statement address for a source
// line, sliding forward when the exact line has no statement. For loop header
// lines with several statement entries (initializer, condition, increment) it
// prefers the entry targeted by a backward branch so the breakpoint fires on
// every iteration instead of only during loop setup.
func (s *BinarySymbolizer) ChooseBreakpointPC(file string, line int) (linkPC uint64, actualLine int, ok bool) {
	if line <= 0 {
		return 0, 0, false
	}
	for l := line; l <= line+10; l++ {
		pcs := s.LineToPCs(file, l)
		if len(pcs) == 0 {
			continue
		}
		if len(pcs) == 1 {
			return pcs[0], l, true
		}
		s.mu.Lock()
		head := uint64(0)
		for _, pc := range pcs {
			if s.isBackwardBranchTargetLocked(pc) {
				head = pc
				break
			}
		}
		s.mu.Unlock()
		if head != 0 {
			return head, l, true
		}
		return pcs[0], l, true
	}
	return 0, 0, false
}

// isBackwardBranchTargetLocked scans the code shortly before pc for a
// backward jump whose destination is pc.
func (s *BinarySymbolizer) isBackwardBranchTargetLocked(pc uint64) bool {
	// Convert the link-time VA to the addressing scheme readCodeRVA uses.
	toRVA := func(va uint64) (uint64, bool) {
		if s.Format == "pe" {
			if va < s.ImageBase {
				return 0, false
			}
			return va - s.ImageBase, true
		}
		return va, true
	}
	scanEnd := pc + 1024
	if s.Format == "pe" {
		if rva, ok := toRVA(pc); ok {
			if fn := s.functionAtLocked(rva); fn != nil && fn.end > fn.begin {
				scanEnd = s.ImageBase + fn.end
				if scanEnd <= pc || scanEnd-pc > 16384 {
					scanEnd = pc + 1024
				}
			}
		}
	}
	startRVA, ok := toRVA(pc)
	if !ok {
		return false
	}
	endRVA, ok := toRVA(scanEnd)
	if !ok || endRVA <= startRVA {
		return false
	}
	code, ok := s.readCodeRVA(startRVA, int(endRVA-startRVA))
	if !ok {
		return false
	}
	for i := 0; i < len(code); i++ {
		va := pc + uint64(i)
		var target uint64
		matched := false
		b := code[i]
		switch {
		case b == 0xEB && i+2 <= len(code):
			target = va + 2 + uint64(int64(int8(code[i+1])))
			matched = true
		case b == 0xE9 && i+5 <= len(code):
			rel := int32(binary.LittleEndian.Uint32(code[i+1 : i+5]))
			target = va + 5 + uint64(int64(rel))
			matched = true
		case b >= 0x70 && b <= 0x7F && i+2 <= len(code):
			target = va + 2 + uint64(int64(int8(code[i+1])))
			matched = true
		case b == 0x0F && i+6 <= len(code) && code[i+1] >= 0x80 && code[i+1] <= 0x8F:
			rel := int32(binary.LittleEndian.Uint32(code[i+2 : i+6]))
			target = va + 6 + uint64(int64(rel))
			matched = true
		}
		if matched && target == pc && target < va {
			return true
		}
	}
	return false
}

// sourcePathMatches compares a path recorded in debug information with a
// breakpoint path supplied by a client, tolerating slash style, Windows case
// and absolute-vs-relative prefixes.
func sourcePathMatches(recorded, requested string) bool {
	norm := func(p string) string {
		p = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(p)), "./")
		if idx := strings.Index(p, "://"); idx >= 0 {
			p = p[idx+3:]
		}
		p = strings.ReplaceAll(p, "\\", "/")
		if runtime.GOOS == "windows" {
			p = strings.ToLower(p)
		}
		return p
	}
	a, b := norm(recorded), norm(requested)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	// Strip drive letters when one side is rooted differently.
	stripDrive := func(p string) string {
		if len(p) > 2 && p[1] == ':' && p[2] == '/' {
			return p[2:]
		}
		if strings.HasPrefix(p, "/") {
			return p[1:]
		}
		return p
	}
	if stripDrive(a) == stripDrive(b) {
		return true
	}
	if filepath.IsAbs(filepath.FromSlash(recorded)) && filepath.IsAbs(filepath.FromSlash(requested)) {
		return false
	}
	// Relative debug paths are usually relative to the package directory:
	// accept a path suffix on a segment boundary.
	if strings.HasSuffix(a, "/"+b) || strings.HasSuffix(b, "/"+a) {
		return true
	}
	return false
}

func (s *BinarySymbolizer) readCodeRVA(rva uint64, n int) ([]byte, bool) {
	if len(s.textData) == 0 || n <= 0 || rva < s.textRVA {
		return nil, false
	}
	off := rva - s.textRVA
	if off+uint64(n) > uint64(len(s.textData)) {
		return nil, false
	}
	return s.textData[off : off+uint64(n)], true
}

// IsCodeRVA reports whether an RVA lies in executable code of the image.
func (s *BinarySymbolizer) IsCodeRVA(rva uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Format != "pe" && s.ImageBase != 0 {
		rva += s.ImageBase
	}
	return s.isCodeLocked(rva)
}

func (s *BinarySymbolizer) isCodeLocked(rva uint64) bool {
	s.ensureUnwindLocked()
	if len(s.unwindFunc) > 0 {
		for _, fn := range s.unwindFunc {
			if rva >= fn.begin && rva < fn.end {
				return true
			}
		}
		// Some linkers leave runtime stubs out of .pdata; fall through to
		// the text bounds check but still reject non-code holes.
	}
	if len(s.textData) > 0 && rva >= s.textRVA && rva < s.textRVA+uint64(len(s.textData)) {
		return true
	}
	return false
}

// PrecededByCall reports whether the bytes before a candidate return address
// form a call instruction. Real return addresses on the stack always follow a
// call, so this filters data words in heuristic stack scans.
func (s *BinarySymbolizer) PrecededByCall(rva uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Format != "pe" && s.ImageBase != 0 {
		rva += s.ImageBase
	}
	return s.precededByCallLocked(rva)
}

func (s *BinarySymbolizer) precededByCallLocked(rva uint64) bool {
	switch s.Arch {
	case "amd64":
		if b, ok := s.readCodeRVA(rva-5, 5); ok && b[0] == 0xE8 {
			return true
		}
		if b, ok := s.readCodeRVA(rva-6, 6); ok && b[0] == 0xFF && b[1] == 0x15 {
			return true
		}
		if b, ok := s.readCodeRVA(rva-2, 2); ok && b[0] == 0xFF && b[1] >= 0xD0 && b[1] <= 0xD7 {
			return true
		}
		if b, ok := s.readCodeRVA(rva-3, 3); ok && (b[0] == 0x41 || b[0] == 0x49) && b[1] == 0xFF && b[2] >= 0xD0 && b[2] <= 0xD7 {
			return true
		}
		// call qword ptr [rip+disp32] with a REX.B prefix.
		if b, ok := s.readCodeRVA(rva-7, 7); ok && (b[0] == 0x41 || b[0] == 0x49) && b[1] == 0xFF && b[2] == 0x15 {
			return true
		}
	case "386":
		if b, ok := s.readCodeRVA(rva-5, 5); ok && b[0] == 0xE8 {
			return true
		}
		if b, ok := s.readCodeRVA(rva-6, 6); ok && b[0] == 0xFF && (b[1]>>3)&7 == 2 && (b[1]>>6)&3 != 3 {
			return true
		}
		if b, ok := s.readCodeRVA(rva-2, 2); ok && b[0] == 0xFF && (b[1]>>3)&7 == 2 && (b[1]>>6)&3 == 3 {
			return true
		}
	case "arm64":
		if b, ok := s.readCodeRVA(rva-4, 4); ok {
			ins := binary.LittleEndian.Uint32(b)
			if ins&0xFC000000 == 0x94000000 { // BL
				return true
			}
			if ins&0xFFFFFC1F == 0xD63F0000 { // BLR
				return true
			}
		}
	}
	return false
}

// ValidReturnAddress applies executable-range and call-site checks to a stack
// word, used by heuristic unwinding when unwind metadata is unavailable.
func (s *BinarySymbolizer) ValidReturnAddress(rva uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureUnwindLocked()
	// For ELF and Mach-O, readCodeRVA and textRVA use link-time virtual
	// addresses while callers (minidump scan) pass module-relative offsets.
	if s.Format != "pe" && s.ImageBase != 0 {
		rva += s.ImageBase
	}
	if len(s.unwindFunc) > 0 {
		in := false
		for _, fn := range s.unwindFunc {
			if rva >= fn.begin && rva < fn.end {
				in = true
				break
			}
		}
		if !in {
			return false
		}
	} else if len(s.textData) > 0 {
		if rva < s.textRVA || rva >= s.textRVA+uint64(len(s.textData)) {
			return false
		}
	}
	if len(s.textData) > 0 {
		return s.precededByCallLocked(rva)
	}
	return true
}

// functionRangeAt returns the RUNTIME_FUNCTION containing rva, if any.
func (s *BinarySymbolizer) functionAtLocked(rva uint64) *peUnwindFunc {
	s.ensureUnwindLocked()
	for i := range s.unwindFunc {
		if rva >= s.unwindFunc[i].begin && rva < s.unwindFunc[i].end {
			return &s.unwindFunc[i]
		}
	}
	return nil
}
