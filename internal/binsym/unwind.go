package binsym

import (
	"encoding/binary"
	"sort"
)

// peUnwindFunc is one RUNTIME_FUNCTION entry from the PE exception directory.
type peUnwindFunc struct {
	begin uint64
	end   uint64
	info  uint64 // unwind info RVA
}

type peUnwindInfo struct {
	version     byte
	flags       byte
	prologSize  byte
	count       byte
	frameReg    byte
	frameOffset byte
	infoRVA     uint64
	codesStart  int
	codesEnd    int
	chained     *peUnwindFunc
}

// ensureUnwindLocked loads the PE exception directory (.pdata) once.
func (s *BinarySymbolizer) ensureUnwindLocked() {
	if s.unwindDone {
		return
	}
	s.unwindDone = true
	if s.Format != "pe" || s.Arch != "amd64" {
		return
	}
	raw := s.pdata
	rva := s.pdataRVA
	if len(raw) == 0 && s.exceptionRVA != 0 && s.exceptionSz != 0 {
		if blob, ok := s.peReadRVA(s.exceptionRVA, int(minU64(s.exceptionSz, 16<<20))); ok {
			raw = blob
			rva = s.exceptionRVA
		}
	}
	if len(raw) < 12 {
		return
	}
	n := len(raw) / 12
	funcs := make([]peUnwindFunc, 0, n)
	for i := 0; i < n; i++ {
		off := i * 12
		begin := uint64(binary.LittleEndian.Uint32(raw[off : off+4]))
		end := uint64(binary.LittleEndian.Uint32(raw[off+4 : off+8]))
		info := uint64(binary.LittleEndian.Uint32(raw[off+8 : off+12]))
		if begin == 0 || end <= begin || info == 0 {
			continue
		}
		// Unwind info RVAs are image-relative even when the table lives at a
		// non-zero RVA; some producers leave the base implicit.
		_ = rva
		funcs = append(funcs, peUnwindFunc{begin: begin, end: end, info: info})
	}
	sort.Slice(funcs, func(i, j int) bool {
		if funcs[i].begin != funcs[j].begin {
			return funcs[i].begin < funcs[j].begin
		}
		return funcs[i].end < funcs[j].end
	})
	s.unwindFunc = funcs
}

func minU64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

func (s *BinarySymbolizer) parseUnwindInfoLocked(rva uint64, depth int) (*peUnwindInfo, bool) {
	if depth > 4 {
		return nil, false
	}
	// Header is 4 bytes; codes follow.
	hdr, ok := s.peReadRVA(rva, 4)
	if !ok {
		return nil, false
	}
	ver := hdr[0] & 7
	flags := hdr[0] >> 3
	count := hdr[2]
	frameReg := hdr[3] & 0x0F
	frameOffset := hdr[3] >> 4
	codesStart := 4
	codesBytes := int(count) * 2
	codesEnd := codesStart + codesBytes
	alignedEnd := (codesEnd + 3) &^ 3
	need := alignedEnd
	if flags&4 != 0 { // UNW_FLAG_CHAININFO
		need += 12
	}
	blob, ok := s.peReadRVA(rva, need)
	if !ok {
		return nil, false
	}
	ui := &peUnwindInfo{
		version: ver, flags: flags, prologSize: hdr[1], count: count,
		frameReg: frameReg, frameOffset: frameOffset, infoRVA: rva,
		codesStart: codesStart, codesEnd: codesEnd,
	}
	if flags&4 != 0 {
		off := alignedEnd
		begin := uint64(binary.LittleEndian.Uint32(blob[off : off+4]))
		end := uint64(binary.LittleEndian.Uint32(blob[off+4 : off+8]))
		info := uint64(binary.LittleEndian.Uint32(blob[off+8 : off+12]))
		if begin != 0 && end > begin && info != 0 {
			ui.chained = &peUnwindFunc{begin: begin, end: end, info: info}
		}
	}
	return ui, true
}

// UnwindX64RVA unwinds one x64 frame using the PE exception directory. rva is
// the instruction's offset inside the module; rsp/rbp are runtime register
// values; read reads process/dump memory at runtime addresses (little-endian).
// It returns the caller's return address, caller RSP, caller RBP, the current
// frame's CFA (caller RSP) and whether unwind metadata resolved the frame.
func (s *BinarySymbolizer) UnwindX64RVA(rva, rsp, rbp uint64, read func(addr uint64, n int) ([]byte, bool)) (retAddr, callerRSP, callerRBP, cfa uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unwindX64Locked(rva, rsp, rbp, read)
}

func (s *BinarySymbolizer) unwindX64Locked(rva, rsp, rbp uint64, read func(addr uint64, n int) ([]byte, bool)) (retAddr, callerRSP, callerRBP, cfa uint64, ok bool) {
	if s.Format != "pe" || s.Arch != "amd64" {
		return 0, 0, 0, 0, false
	}
	s.ensureUnwindLocked()
	fn := s.functionAtLocked(rva)
	if fn == nil {
		return 0, 0, 0, 0, false
	}
	ui, ok := s.parseUnwindInfoLocked(fn.info, 0)
	if !ok {
		return 0, 0, 0, 0, false
	}
	regs := map[int]uint64{4: rsp, 5: rbp}
	codeOffset := rva - fn.begin
	if ui.frameReg != 0 && ui.frameReg != 4 && (ui.prologSize == 0 || codeOffset >= uint64(ui.prologSize)) {
		if fp, has := regs[int(ui.frameReg)]; has {
			regs[4] = fp - uint64(ui.frameOffset)*16
		}
	}
	if err := s.applyUnwindLocked(ui, codeOffset, regs, read, false, 0); err != nil {
		return 0, 0, 0, 0, false
	}
	curRSP := regs[4]
	ptr, ok := readU64(read, curRSP)
	if !ok {
		return 0, 0, 0, 0, false
	}
	callerRSP = curRSP + 8
	callerRBP = regs[5]
	return ptr, callerRSP, callerRBP, callerRSP, true
}

// applyUnwindLocked executes unwind codes in reverse-prologue order. When
// partial is true only codes whose prologue offset has already executed are
// applied (used when the PC is still inside the function prologue).
func (s *BinarySymbolizer) applyUnwindLocked(ui *peUnwindInfo, codeOffset uint64, regs map[int]uint64, read func(uint64, int) ([]byte, bool), allAfterProlog bool, depth int) error {
	if depth > 4 {
		return errUnwindDepth
	}
	blob, ok := s.peReadRVA(ui.infoRVA, ui.codesEnd)
	if !ok {
		return errUnwindData
	}
	inProlog := uint64(ui.prologSize) > 0 && codeOffset < uint64(ui.prologSize)
	// Walk codes in their listed order (last prologue operation first).
	i := 0
	for i < int(ui.count) {
		slotOff := ui.codesStart + i*2
		if slotOff+2 > len(blob) {
			break
		}
		codeOff := uint64(blob[slotOff])
		op := blob[slotOff+1] & 0x0F
		opInfo := blob[slotOff+1] >> 4
		slots := 1
		switch op {
		case 1: // UWOP_ALLOC_LARGE
			if opInfo == 0 {
				slots = 2
			} else {
				slots = 3
			}
		case 4, 8: // UWOP_SAVE_NONVOL / SAVE_XMM128
			slots = 2
		case 5, 9: // _FAR variants
			slots = 3
		case 6, 7: // UWOP_EPILOG / SPARE_CODE (version 2)
			if ui.version >= 2 {
				slots = 2
			}
		}
		skip := inProlog && !allAfterProlog && codeOff > uint64(codeOffset)
		// UWOP_SET_FPREG needs no RSP adjustment when the context already has
		// the final frame pointer; in a partial prologue it is a no-op too.
		if !skip {
			switch op {
			case 0: // PUSH_NONVOL
				val, rok := readU64(read, regs[4])
				if !rok {
					return errUnwindData
				}
				regs[int(opInfo)] = val
				regs[4] += 8
			case 1: // ALLOC_LARGE
				if opInfo == 0 {
					next := int(binary.LittleEndian.Uint16(blob[slotOff+2 : slotOff+4]))
					regs[4] += uint64(next) * 8
				} else {
					size := uint64(binary.LittleEndian.Uint32(blob[slotOff+2 : slotOff+6]))
					regs[4] += size
				}
			case 2: // ALLOC_SMALL
				regs[4] += uint64(opInfo)*8 + 8
			case 3: // SET_FPREG
				// Frame pointer already holds the value; nothing to undo.
			case 4: // SAVE_NONVOL
				off := uint64(binary.LittleEndian.Uint16(blob[slotOff+2:slotOff+4])) * 8
				if val, rok := readU64(read, regs[4]+off); rok {
					regs[int(opInfo)] = val
				}
			case 5: // SAVE_NONVOL_FAR
				off := uint64(binary.LittleEndian.Uint32(blob[slotOff+2 : slotOff+6]))
				if val, rok := readU64(read, regs[4]+off); rok {
					regs[int(opInfo)] = val
				}
			case 10: // PUSH_MACHFRAME
				extra := uint64(0)
				if opInfo != 0 {
					extra = 8
				}
				// Machine frame: [RIP, CS, EFLAGS, RSP, SS]
				rip, rok := readU64(read, regs[4]+extra)
				if !rok {
					return errUnwindData
				}
				rsp, rok2 := readU64(read, regs[4]+extra+24)
				if !rok2 {
					return errUnwindData
				}
				regs[4] = rsp
				// Store the machine-frame RIP as if it were popped by the
				// caller: caller's return slot would be at rsp-8 for our
				// caller logic, so emulate by writing to a sentinel through
				// the chained path below.
				_ = rip
				return errUnwindData
			}
		}
		i += slots
	}
	if ui.chained != nil {
		parent, pok := s.parseUnwindInfoLocked(ui.chained.info, depth+1)
		if !pok {
			return errUnwindData
		}
		if err := s.applyUnwindLocked(parent, ^uint64(0), regs, read, true, depth+1); err != nil {
			return err
		}
	}
	return nil
}

var (
	errUnwindDepth = unwindError("unwind chain too deep")
	errUnwindData  = unwindError("unwind information could not be applied")
)

type unwindError string

func (e unwindError) Error() string { return string(e) }

func readU64(read func(uint64, int) ([]byte, bool), addr uint64) (uint64, bool) {
	b, ok := read(addr, 8)
	if !ok || len(b) < 8 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(b), true
}

// HasUnwindInfo reports whether usable native unwind metadata was loaded:
// PE x64 .pdata/.xdata for Windows images or DWARF CFI from ELF/Mach-O
// .eh_frame/__eh_frame sections.
func (s *BinarySymbolizer) HasUnwindInfo() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Format == "pe" {
		if s.Arch != "amd64" {
			return false
		}
		s.ensureUnwindLocked()
		return len(s.unwindFunc) > 0
	}
	s.ensureCFILocked()
	return len(s.cfiFDEs) > 0
}

// FunctionRangeForRVA returns the function bounds containing rva.
func (s *BinarySymbolizer) FunctionRangeForRVA(rva uint64) (begin, end uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureUnwindLocked()
	for _, fn := range s.unwindFunc {
		if rva >= fn.begin && rva < fn.end {
			return fn.begin, fn.end, true
		}
	}
	return 0, 0, false
}
