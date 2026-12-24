package binsym

import (
	"encoding/binary"
	"sort"
)

// This file implements DWARF Call Frame Information (CFI) unwinding from
// ELF .eh_frame and Mach-O __eh_frame/__debug_frame sections. It supports the
// common CIE/FDE layouts emitted by GCC, Clang, Go and Rust (including
// DW_EH_PE_pcrel|sdata4 FDE pointers, zR/zPLR augmentations and the standard
// DW_CFA instruction set) and evaluates the subset of DWARF expressions used
// for CFA and register rules.

type cfiCIE struct {
	offset     uint64
	version    byte
	codeAlign  uint64
	dataAlign  int64
	raReg      int
	fdeEnc     byte
	hasZ       bool
	instr      []byte
	instrOff   uint64
	sectionVA  uint64
	textVA     uint64
	addrSize   int
	ehFrameFmt bool
}

type cfiFDE struct {
	offset     uint64
	initialLoc uint64
	addrRange  uint64
	cie        *cfiCIE
	instr      []byte
	instrOff   uint64
}

type cfiRuleKind uint8

const (
	cfiRuleUndefined cfiRuleKind = iota
	cfiRuleSame
	cfiRuleOffset
	cfiRuleValOffset
	cfiRuleRegister
	cfiRuleExpression
	cfiRuleValExpression
)

type cfiRule struct {
	kind   cfiRuleKind
	offset int64
	reg    int
	expr   []byte
}

type cfiState struct {
	cfaReg     int
	cfaOffset  int64
	cfaExpr    []byte
	cfaExprSet bool
	rules      map[int]cfiRule
	initial    map[int]cfiRule
	stack      []cfiState
}

func (st *cfiState) cloneRules() map[int]cfiRule {
	out := make(map[int]cfiRule, len(st.rules))
	for k, v := range st.rules {
		out[k] = v
	}
	return out
}

// ensureCFILocked parses the .eh_frame section once.
func (s *BinarySymbolizer) ensureCFILocked() {
	if s.cfiDone {
		return
	}
	s.cfiDone = true
	data := s.ehFrame
	if len(data) < 4 {
		return
	}
	ptrSize := 8
	if s.ptrSizeLocked() == 4 {
		ptrSize = 4
	}
	cies := map[uint64]*cfiCIE{}
	var fdes []cfiFDE
	off := uint64(0)
	for off+4 <= uint64(len(data)) {
		recStart := off
		length := uint64(binary.LittleEndian.Uint32(data[off : off+4]))
		off += 4
		if length == 0 {
			break
		}
		if length == 0xffffffff {
			if off+8 > uint64(len(data)) {
				break
			}
			length = binary.LittleEndian.Uint64(data[off : off+8])
			off += 8
		}
		recEnd := off + length
		if recEnd > uint64(len(data)) || recEnd <= off {
			break
		}
		rec := data[off:recEnd]
		nextOff := recEnd
		if len(rec) < 4 {
			off = nextOff
			continue
		}
		id := binary.LittleEndian.Uint32(rec[0:4])
		idPos := off
		bodyOff := off + 4
		body := rec[4:]
		isCIE := id == 0
		ciePointer := uint64(0)
		if !s.ehFrameFmt {
			if id == 0xffffffff {
				isCIE = true
			} else {
				ciePointer = uint64(id)
			}
		} else if !isCIE {
			if uint64(id) > idPos {
				off = nextOff
				continue
			}
			ciePointer = idPos - uint64(id)
		}
		if isCIE {
			cie := parseCFICIE(body, bodyOff, recStart, s.ehFrameVA, s.textRVA, ptrSize, s.ehFrameFmt)
			if cie != nil {
				cies[recStart] = cie
			}
		} else if cie := cies[ciePointer]; cie != nil {
			if fde, ok := parseCFIFDE(body, bodyOff, recStart, cie, s.ehFrameVA, ptrSize); ok {
				fdes = append(fdes, *fde)
			}
		}
		off = nextOff
	}
	sort.Slice(fdes, func(i, j int) bool {
		if fdes[i].initialLoc != fdes[j].initialLoc {
			return fdes[i].initialLoc < fdes[j].initialLoc
		}
		return fdes[i].addrRange < fdes[j].addrRange
	})
	s.cfiFDEs = fdes
}

func (s *BinarySymbolizer) ptrSizeLocked() int {
	switch s.Arch {
	case "386", "arm":
		return 4
	}
	return 8
}

func cfiReadULEB(data []byte, pos int) (uint64, int, bool) {
	var out uint64
	var shift uint
	for i := 0; i < 10; i++ {
		if pos >= len(data) {
			return 0, pos, false
		}
		b := data[pos]
		pos++
		out |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return out, pos, true
		}
		shift += 7
	}
	return 0, pos, false
}

func cfiReadSLEB(data []byte, pos int) (int64, int, bool) {
	var out int64
	var shift uint
	for i := 0; i < 10; i++ {
		if pos >= len(data) {
			return 0, pos, false
		}
		b := data[pos]
		pos++
		out |= int64(b&0x7f) << shift
		shift += 7
		if b&0x80 == 0 {
			if shift < 64 && b&0x40 != 0 {
				out |= -(int64(1) << shift)
			}
			return out, pos, true
		}
	}
	return 0, pos, false
}

func cfiReadU16(data []byte, pos int) (uint16, int, bool) {
	if pos+2 > len(data) {
		return 0, pos, false
	}
	return binary.LittleEndian.Uint16(data[pos : pos+2]), pos + 2, true
}

func cfiReadU32(data []byte, pos int) (uint32, int, bool) {
	if pos+4 > len(data) {
		return 0, pos, false
	}
	return binary.LittleEndian.Uint32(data[pos : pos+4]), pos + 4, true
}

func cfiReadU64(data []byte, pos int) (uint64, int, bool) {
	if pos+8 > len(data) {
		return 0, pos, false
	}
	return binary.LittleEndian.Uint64(data[pos : pos+8]), pos + 8, true
}

// cfiReadEncoded decodes a DW_EH_PE_* pointer at data[pos]. fieldAddr is the
// virtual address of the encoded field (used for pcrel). When applyRelative
// is false only the raw encoded value (for address ranges) is returned.
func cfiReadEncoded(data []byte, pos int, enc byte, fieldAddr, sectionVA, textVA, funcrel uint64, ptrSize int, applyRelative bool) (uint64, int, bool) {
	if enc == 0xff {
		return 0, pos, false
	}
	format := enc & 0x0f
	var raw uint64
	var signed int64
	switch format {
	case 0x00: // absptr
		if ptrSize == 4 {
			v, np, ok := cfiReadU32(data, pos)
			if !ok {
				return 0, pos, false
			}
			raw = uint64(v)
			pos = np
		} else {
			v, np, ok := cfiReadU64(data, pos)
			if !ok {
				return 0, pos, false
			}
			raw = v
			pos = np
		}
	case 0x01: // uleb128
		v, np, ok := cfiReadULEB(data, pos)
		if !ok {
			return 0, pos, false
		}
		raw = v
		pos = np
	case 0x02: // udata2
		v, np, ok := cfiReadU16(data, pos)
		if !ok {
			return 0, pos, false
		}
		raw = uint64(v)
		pos = np
	case 0x03: // udata4
		v, np, ok := cfiReadU32(data, pos)
		if !ok {
			return 0, pos, false
		}
		raw = uint64(v)
		pos = np
	case 0x04: // udata8
		v, np, ok := cfiReadU64(data, pos)
		if !ok {
			return 0, pos, false
		}
		raw = v
		pos = np
	case 0x09: // sleb128
		v, np, ok := cfiReadSLEB(data, pos)
		if !ok {
			return 0, pos, false
		}
		signed = v
		raw = uint64(v)
		pos = np
	case 0x0a: // sdata2
		v, np, ok := cfiReadU16(data, pos)
		if !ok {
			return 0, pos, false
		}
		signed = int64(int16(v))
		raw = uint64(signed)
		pos = np
	case 0x0b: // sdata4
		v, np, ok := cfiReadU32(data, pos)
		if !ok {
			return 0, pos, false
		}
		signed = int64(int32(v))
		raw = uint64(signed)
		pos = np
	case 0x0c: // sdata8
		v, np, ok := cfiReadU64(data, pos)
		if !ok {
			return 0, pos, false
		}
		signed = int64(v)
		raw = v
		pos = np
	default:
		return 0, pos, false
	}
	if !applyRelative {
		_ = signed
		return raw, pos, true
	}
	_ = signed
	value := raw
	application := enc & 0x70
	switch application {
	case 0x00:
	case 0x10: // pcrel
		value = uint64(int64(fieldAddr) + int64(raw))
	case 0x20: // textrel
		value += textVA
	case 0x30: // datarel
		value += sectionVA
	case 0x40: // funcrel
		value += funcrel
	default:
		return 0, pos, false
	}
	if enc&0x80 != 0 {
		// Indirect encodings need memory access at unwind time; treat the
		// resolved pointer as the address (rare for FDE locations).
	}
	return value, pos, true
}

func parseCFICIE(body []byte, bodyOff uint64, recStart, sectionVA, textVA uint64, ptrSize int, ehFrameFmt bool) *cfiCIE {
	if len(body) < 4 {
		return nil
	}
	cie := &cfiCIE{
		offset: recStart, version: body[0], raReg: -1,
		fdeEnc: 0x00, instrOff: bodyOff, sectionVA: sectionVA,
		textVA: textVA, addrSize: ptrSize, ehFrameFmt: ehFrameFmt,
	}
	pos := 1
	// Augmentation string.
	augStart := pos
	for pos < len(body) && body[pos] != 0 {
		pos++
	}
	if pos >= len(body) {
		return nil
	}
	aug := string(body[augStart:pos])
	pos++
	if cie.version >= 4 {
		if pos+2 > len(body) {
			return nil
		}
		addrSize := int(body[pos])
		pos += 2 // address_size, segment_selector_size
		if addrSize == 4 || addrSize == 8 {
			cie.addrSize = addrSize
		}
	}
	codeAlign, np, ok := cfiReadULEB(body, pos)
	if !ok {
		return nil
	}
	pos = np
	dataAlign, np, ok := cfiReadSLEB(body, pos)
	if !ok {
		return nil
	}
	pos = np
	if cie.version == 1 {
		if pos >= len(body) {
			return nil
		}
		cie.raReg = int(body[pos])
		pos++
	} else {
		ra, np2, ok := cfiReadULEB(body, pos)
		if !ok {
			return nil
		}
		cie.raReg = int(ra)
		pos = np2
	}
	cie.codeAlign = codeAlign
	cie.dataAlign = dataAlign
	if codeAlign == 0 {
		cie.codeAlign = 1
	}
	if len(aug) > 0 && aug[0] == 'z' {
		cie.hasZ = true
		augLen, np3, ok := cfiReadULEB(body, pos)
		if !ok {
			return nil
		}
		pos = np3
		augEnd := pos + int(augLen)
		if augEnd > len(body) {
			augEnd = len(body)
		}
		for i := 1; i < len(aug) && pos < augEnd; i++ {
			switch aug[i] {
			case 'R':
				cie.fdeEnc = body[pos]
				pos++
			case 'L':
				pos++ // LSDA pointer encoding
			case 'P':
				enc := body[pos]
				pos++
				fieldAddr := sectionVA + bodyOff + uint64(pos)
				_, np4, ok := cfiReadEncoded(body, pos, enc, fieldAddr, sectionVA, textVA, 0, cie.addrSize, true)
				if !ok {
					pos = augEnd
				} else {
					pos = np4
				}
			case 'S':
				// Signal frame; no data.
			case 'B':
				// AArch64 pointer authentication B-key; no data.
			case 'G':
				// MTE tagged pointers; no data.
			default:
				// Unknown augmentation character: stop parsing data.
				pos = augEnd
			}
		}
		pos = augEnd
	}
	if pos > len(body) {
		pos = len(body)
	}
	cie.instr = body[pos:]
	return cie
}

func parseCFIFDE(body []byte, bodyOff uint64, recStart uint64, cie *cfiCIE, sectionVA uint64, ptrSize int) (*cfiFDE, bool) {
	pos := 0
	fieldAddr := sectionVA + bodyOff
	initial, np, ok := cfiReadEncoded(body, pos, cie.fdeEnc, fieldAddr, sectionVA, cie.textVA, 0, cie.addrSize, true)
	if !ok {
		return nil, false
	}
	pos = np
	addrRange, np, ok := cfiReadEncoded(body, pos, cie.fdeEnc, sectionVA+bodyOff+uint64(pos), sectionVA, cie.textVA, initial, cie.addrSize, false)
	if !ok {
		return nil, false
	}
	pos = np
	if cie.hasZ {
		augLen, np2, ok := cfiReadULEB(body, pos)
		if !ok {
			return nil, false
		}
		pos = np2 + int(augLen)
		if pos > len(body) {
			return nil, false
		}
	}
	if addrRange == 0 {
		return nil, false
	}
	fde := &cfiFDE{
		offset: recStart, initialLoc: initial, addrRange: addrRange,
		cie: cie, instr: body[pos:], instrOff: bodyOff + uint64(pos),
	}
	return fde, true
}

func (s *BinarySymbolizer) cfiFindFDELocked(va uint64) *cfiFDE {
	fdes := s.cfiFDEs
	if len(fdes) == 0 {
		return nil
	}
	idx := sort.Search(len(fdes), func(i int) bool { return fdes[i].initialLoc > va }) - 1
	for i := idx; i >= 0 && idx-i < 8; i-- {
		if i < len(fdes) && va >= fdes[i].initialLoc && va < fdes[i].initialLoc+fdes[i].addrRange {
			return &fdes[i]
		}
	}
	return nil
}

// cfiRowAtLockedSlow walks the FDE instruction stream stopping before the
// first location advance past pc.
func (s *BinarySymbolizer) cfiRowAtLockedSlow(fde *cfiFDE, pc uint64) (*cfiState, bool) {
	cie := fde.cie
	st := &cfiState{cfaReg: 7, rules: map[int]cfiRule{}}
	if s.Arch == "arm64" || s.Arch == "arm" {
		st.cfaReg = 31
	}
	if !s.execCFIInitial(st, cie.instr, cie.instrOff, cie, fde) {
		return nil, false
	}
	st.initial = st.cloneRules()
	loc := fde.initialLoc
	instr := fde.instr
	pos := 0
	for pos < len(instr) {
		op := instr[pos]
		if op&0xc0 == 0x40 {
			delta := uint64(op&0x3f) * cie.codeAlign
			newLoc := loc + delta
			if pc < newLoc {
				break
			}
			loc = newLoc
			pos++
			continue
		}
		if op&0xc0 == 0x80 || op&0xc0 == 0xc0 {
			n, ok := s.execCFIOp(st, instr, pos, cie, fde, loc, nil)
			if !ok || n <= 0 {
				return nil, false
			}
			pos += n
			continue
		}
		switch op {
		case 0x01: // set_loc
			fieldAddr := cie.sectionVA + fde.instrOff + uint64(pos+1)
			nv, np, ok := cfiReadEncoded(instr, pos+1, cie.fdeEnc, fieldAddr, cie.sectionVA, cie.textVA, fde.initialLoc, cie.addrSize, true)
			if !ok {
				return nil, false
			}
			if pc < nv {
				return st, true
			}
			loc = nv
			pos = np
		case 0x02:
			if pos+1 >= len(instr) {
				return nil, false
			}
			newLoc := loc + uint64(instr[pos+1])*cie.codeAlign
			if pc < newLoc {
				return st, true
			}
			loc = newLoc
			pos += 2
		case 0x03:
			if pos+2 >= len(instr) {
				return nil, false
			}
			v := uint64(binary.LittleEndian.Uint16(instr[pos+1 : pos+3]))
			newLoc := loc + v*cie.codeAlign
			if pc < newLoc {
				return st, true
			}
			loc = newLoc
			pos += 3
		case 0x04:
			if pos+4 >= len(instr) {
				return nil, false
			}
			v := uint64(binary.LittleEndian.Uint32(instr[pos+1 : pos+5]))
			newLoc := loc + v*cie.codeAlign
			if pc < newLoc {
				return st, true
			}
			loc = newLoc
			pos += 5
		default:
			n, ok := s.execCFIOp(st, instr, pos, cie, fde, loc, nil)
			if !ok || n <= 0 {
				return nil, false
			}
			pos += n
		}
	}
	if pc < fde.initialLoc || pc >= fde.initialLoc+fde.addrRange {
		return nil, false
	}
	return st, true
}

func (s *BinarySymbolizer) execCFIInitial(st *cfiState, instr []byte, instrOff uint64, cie *cfiCIE, fde *cfiFDE) bool {
	pos := 0
	for pos < len(instr) {
		op := instr[pos]
		if op&0xc0 == 0x40 {
			pos++
			continue
		}
		if op&0xc0 == 0x80 || op&0xc0 == 0xc0 {
			n, ok := s.execCFIOp(st, instr, pos, cie, fde, fde.initialLoc, nil)
			if !ok || n <= 0 {
				return false
			}
			pos += n
			continue
		}
		switch op {
		case 0x01:
			_, np, ok := cfiReadEncoded(instr, pos+1, cie.fdeEnc, cie.sectionVA+fde.instrOff+uint64(pos+1), cie.sectionVA, cie.textVA, fde.initialLoc, cie.addrSize, true)
			if !ok {
				return false
			}
			pos = np
		case 0x02:
			pos += 2
		case 0x03:
			pos += 3
		case 0x04:
			pos += 5
		default:
			n, ok := s.execCFIOp(st, instr, pos, cie, fde, fde.initialLoc, nil)
			if !ok || n <= 0 {
				return false
			}
			pos += n
		}
	}
	return true
}

// execCFIOp executes one non-advance CFA instruction and returns the number
// of bytes consumed. skipTarget is used only to keep signature simple.
func (s *BinarySymbolizer) execCFIOp(st *cfiState, instr []byte, pos int, cie *cfiCIE, fde *cfiFDE, loc uint64, _ any) (int, bool) {
	op := instr[pos]
	if op&0xc0 == 0x40 || op&0xc0 == 0x80 || op&0xc0 == 0xc0 {
		if op&0xc0 == 0x80 {
			reg := int(op & 0x3f)
			off, np, ok := cfiReadULEB(instr, pos+1)
			if !ok {
				return 0, false
			}
			st.rules[reg] = cfiRule{kind: cfiRuleOffset, offset: int64(off) * cie.dataAlign}
			return np - pos, true
		}
		if op&0xc0 == 0xc0 {
			reg := int(op & 0x3f)
			if r, ok := st.initial[reg]; ok {
				st.rules[reg] = r
			} else {
				delete(st.rules, reg)
			}
			return 1, true
		}
		return 1, true
	}
	switch op {
	case 0x00: // nop
		return 1, true
	case 0x05: // offset_extended
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		off, np2, ok := cfiReadULEB(instr, np)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleOffset, offset: int64(off) * cie.dataAlign}
		return np2 - pos, true
	case 0x06: // restore_extended
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		if r, ok := st.initial[int(reg)]; ok {
			st.rules[int(reg)] = r
		} else {
			delete(st.rules, int(reg))
		}
		return np - pos, true
	case 0x07: // undefined
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleUndefined}
		return np - pos, true
	case 0x08: // same_value
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleSame}
		return np - pos, true
	case 0x09: // register
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		reg2, np2, ok := cfiReadULEB(instr, np)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleRegister, reg: int(reg2)}
		return np2 - pos, true
	case 0x0a: // remember_state
		cp := *st
		cp.rules = st.cloneRules()
		st.stack = append(st.stack, cp)
		return 1, true
	case 0x0b: // restore_state
		if len(st.stack) == 0 {
			return 0, false
		}
		top := st.stack[len(st.stack)-1]
		st.stack = st.stack[:len(st.stack)-1]
		st.cfaReg, st.cfaOffset, st.cfaExpr, st.cfaExprSet = top.cfaReg, top.cfaOffset, top.cfaExpr, top.cfaExprSet
		st.rules = top.rules
		return 1, true
	case 0x0c: // def_cfa
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		off, np2, ok := cfiReadULEB(instr, np)
		if !ok {
			return 0, false
		}
		st.cfaReg = int(reg)
		st.cfaOffset = int64(off)
		st.cfaExprSet = false
		st.cfaExpr = nil
		return np2 - pos, true
	case 0x0d: // def_cfa_register
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		st.cfaReg = int(reg)
		st.cfaExprSet = false
		st.cfaExpr = nil
		return np - pos, true
	case 0x0e: // def_cfa_offset
		off, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		st.cfaOffset = int64(off)
		return np - pos, true
	case 0x0f: // def_cfa_expression
		n, np, ok := cfiReadULEB(instr, pos+1)
		if !ok || np+int(n) > len(instr) {
			return 0, false
		}
		st.cfaExpr = append([]byte(nil), instr[np:np+int(n)]...)
		st.cfaExprSet = true
		return np + int(n) - pos, true
	case 0x10: // expression
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		n, np2, ok := cfiReadULEB(instr, np)
		if !ok || np2+int(n) > len(instr) {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleExpression, expr: append([]byte(nil), instr[np2:np2+int(n)]...)}
		return np2 + int(n) - pos, true
	case 0x11: // offset_extended_sf
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		off, np2, ok := cfiReadSLEB(instr, np)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleOffset, offset: off * cie.dataAlign}
		return np2 - pos, true
	case 0x12: // def_cfa_sf
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		off, np2, ok := cfiReadSLEB(instr, np)
		if !ok {
			return 0, false
		}
		st.cfaReg = int(reg)
		st.cfaOffset = off * cie.dataAlign
		st.cfaExprSet = false
		st.cfaExpr = nil
		return np2 - pos, true
	case 0x13: // def_cfa_offset_sf
		off, np, ok := cfiReadSLEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		st.cfaOffset = off * cie.dataAlign
		return np - pos, true
	case 0x14: // val_offset
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		off, np2, ok := cfiReadULEB(instr, np)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleValOffset, offset: int64(off) * cie.dataAlign}
		return np2 - pos, true
	case 0x15: // val_offset_sf
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		off, np2, ok := cfiReadSLEB(instr, np)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleValOffset, offset: off * cie.dataAlign}
		return np2 - pos, true
	case 0x16: // val_expression
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		n, np2, ok := cfiReadULEB(instr, np)
		if !ok || np2+int(n) > len(instr) {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleValExpression, expr: append([]byte(nil), instr[np2:np2+int(n)]...)}
		return np2 + int(n) - pos, true
	case 0x2d:
		// DW_CFA_AARCH64_negate_ra_state / GNU_window_save: no effect on
		// the unwind tables we consume.
		return 1, true
	case 0x2e: // GNU_args_size
		_, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		return np - pos, true
	case 0x2f: // GNU_negative_offset_extended
		reg, np, ok := cfiReadULEB(instr, pos+1)
		if !ok {
			return 0, false
		}
		off, np2, ok := cfiReadULEB(instr, np)
		if !ok {
			return 0, false
		}
		st.rules[int(reg)] = cfiRule{kind: cfiRuleOffset, offset: -int64(off) * cie.dataAlign}
		return np2 - pos, true
	}
	return 0, false
}

// evalCFIExpr evaluates a DWARF location/CFA expression.
func evalCFIExpr(expr []byte, regs map[int]uint64, cfa uint64, read func(uint64, int) ([]byte, bool), ptrSize int) (uint64, bool, bool) {
	var stack []uint64
	pos := 0
	pop := func() (uint64, bool) {
		if len(stack) == 0 {
			return 0, false
		}
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		return v, true
	}
	readMem := func(addr uint64) (uint64, bool) {
		if read == nil {
			return 0, false
		}
		b, ok := read(addr, ptrSize)
		if !ok || len(b) < ptrSize {
			return 0, false
		}
		if ptrSize == 4 {
			return uint64(binary.LittleEndian.Uint32(b)), true
		}
		return binary.LittleEndian.Uint64(b), true
	}
	for pos < len(expr) {
		op := expr[pos]
		pos++
		switch {
		case op >= 0x30 && op <= 0x4f: // lit0..31
			stack = append(stack, uint64(op-0x30))
		case op >= 0x50 && op <= 0x6f: // reg0..31
			reg := int(op - 0x50)
			if v, ok := regs[reg]; ok {
				stack = append(stack, v)
			} else {
				stack = append(stack, 0)
			}
		case op >= 0x70 && op <= 0x8f: // breg0..31
			reg := int(op - 0x70)
			off, np, ok := cfiReadSLEB(expr, pos)
			if !ok {
				return 0, false, false
			}
			pos = np
			if v, ok := regs[reg]; ok {
				stack = append(stack, uint64(int64(v)+off))
			} else {
				stack = append(stack, uint64(off))
			}
		default:
			switch op {
			case 0x03: // addr
				sz := ptrSize
				if pos+sz > len(expr) {
					return 0, false, false
				}
				if sz == 4 {
					stack = append(stack, uint64(binary.LittleEndian.Uint32(expr[pos:pos+4])))
				} else {
					stack = append(stack, binary.LittleEndian.Uint64(expr[pos:pos+8]))
				}
				pos += sz
			case 0x06: // deref
				addr, ok := pop()
				if !ok {
					return 0, false, false
				}
				v, ok := readMem(addr)
				if !ok {
					return 0, false, false
				}
				stack = append(stack, v)
			case 0x08: // const1u
				if pos >= len(expr) {
					return 0, false, false
				}
				stack = append(stack, uint64(expr[pos]))
				pos++
			case 0x09: // const1s
				if pos >= len(expr) {
					return 0, false, false
				}
				stack = append(stack, uint64(int64(int8(expr[pos]))))
				pos++
			case 0x0a: // const2u
				if pos+2 > len(expr) {
					return 0, false, false
				}
				stack = append(stack, uint64(binary.LittleEndian.Uint16(expr[pos:pos+2])))
				pos += 2
			case 0x0b: // const2s
				if pos+2 > len(expr) {
					return 0, false, false
				}
				stack = append(stack, uint64(int64(int16(binary.LittleEndian.Uint16(expr[pos:pos+2])))))
				pos += 2
			case 0x0c: // const4u
				if pos+4 > len(expr) {
					return 0, false, false
				}
				stack = append(stack, uint64(binary.LittleEndian.Uint32(expr[pos:pos+4])))
				pos += 4
			case 0x0d: // const4s
				if pos+4 > len(expr) {
					return 0, false, false
				}
				stack = append(stack, uint64(int64(int32(binary.LittleEndian.Uint32(expr[pos:pos+4])))))
				pos += 4
			case 0x0e: // const8u
				if pos+8 > len(expr) {
					return 0, false, false
				}
				stack = append(stack, binary.LittleEndian.Uint64(expr[pos:pos+8]))
				pos += 8
			case 0x0f: // const8s
				if pos+8 > len(expr) {
					return 0, false, false
				}
				stack = append(stack, binary.LittleEndian.Uint64(expr[pos:pos+8]))
				pos += 8
			case 0x10: // constu
				v, np, ok := cfiReadULEB(expr, pos)
				if !ok {
					return 0, false, false
				}
				pos = np
				stack = append(stack, v)
			case 0x11: // consts
				v, np, ok := cfiReadSLEB(expr, pos)
				if !ok {
					return 0, false, false
				}
				pos = np
				stack = append(stack, uint64(v))
			case 0x12: // dup
				if len(stack) == 0 {
					return 0, false, false
				}
				stack = append(stack, stack[len(stack)-1])
			case 0x13: // drop
				if _, ok := pop(); !ok {
					return 0, false, false
				}
			case 0x14: // over
				if len(stack) < 2 {
					return 0, false, false
				}
				stack = append(stack, stack[len(stack)-2])
			case 0x15: // pick
				n, np, ok := cfiReadULEB(expr, pos)
				if !ok {
					return 0, false, false
				}
				pos = np
				if int(n) >= len(stack) {
					return 0, false, false
				}
				stack = append(stack, stack[len(stack)-1-int(n)])
			case 0x16: // swap
				if len(stack) < 2 {
					return 0, false, false
				}
				stack[len(stack)-1], stack[len(stack)-2] = stack[len(stack)-2], stack[len(stack)-1]
			case 0x17: // rot
				if len(stack) < 3 {
					return 0, false, false
				}
				n := len(stack)
				stack[n-1], stack[n-2], stack[n-3] = stack[n-2], stack[n-3], stack[n-1]
			case 0x19: // abs
				v, ok := pop()
				if !ok {
					return 0, false, false
				}
				if int64(v) < 0 {
					v = uint64(-int64(v))
				}
				stack = append(stack, v)
			case 0x1a: // and
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a&b)
			case 0x1b: // div
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 || b == 0 {
					return 0, false, false
				}
				stack = append(stack, a/b)
			case 0x1c: // minus
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a-b)
			case 0x1d: // mod
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 || b == 0 {
					return 0, false, false
				}
				stack = append(stack, a%b)
			case 0x1e: // mul
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a*b)
			case 0x1f: // neg
				a, ok := pop()
				if !ok {
					return 0, false, false
				}
				stack = append(stack, uint64(-int64(a)))
			case 0x20: // not
				a, ok := pop()
				if !ok {
					return 0, false, false
				}
				stack = append(stack, ^a)
			case 0x21: // or
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a|b)
			case 0x22: // plus
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a+b)
			case 0x23: // plus_uconst
				v, np, ok := cfiReadULEB(expr, pos)
				if !ok {
					return 0, false, false
				}
				pos = np
				a, ok := pop()
				if !ok {
					return 0, false, false
				}
				stack = append(stack, a+v)
			case 0x24: // shl
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a<<b)
			case 0x25: // shr
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a>>b)
			case 0x26: // shra
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, uint64(int64(a)>>b))
			case 0x27: // xor
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				stack = append(stack, a^b)
			case 0x28: // bra
				if pos+2 > len(expr) {
					return 0, false, false
				}
				off := int(int16(binary.LittleEndian.Uint16(expr[pos : pos+2])))
				pos += 2
				cond, ok := pop()
				if !ok {
					return 0, false, false
				}
				if cond != 0 {
					pos += off
				}
			case 0x29: // eq
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				if a == b {
					stack = append(stack, 1)
				} else {
					stack = append(stack, 0)
				}
			case 0x2a: // ge
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				if int64(a) >= int64(b) {
					stack = append(stack, 1)
				} else {
					stack = append(stack, 0)
				}
			case 0x2b: // gt
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				if int64(a) > int64(b) {
					stack = append(stack, 1)
				} else {
					stack = append(stack, 0)
				}
			case 0x2c: // le
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				if int64(a) <= int64(b) {
					stack = append(stack, 1)
				} else {
					stack = append(stack, 0)
				}
			case 0x2d: // lt
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				if int64(a) < int64(b) {
					stack = append(stack, 1)
				} else {
					stack = append(stack, 0)
				}
			case 0x2e: // ne
				b, ok1 := pop()
				a, ok2 := pop()
				if !ok1 || !ok2 {
					return 0, false, false
				}
				if a != b {
					stack = append(stack, 1)
				} else {
					stack = append(stack, 0)
				}
			case 0x2f: // skip
				if pos+2 > len(expr) {
					return 0, false, false
				}
				off := int(int16(binary.LittleEndian.Uint16(expr[pos : pos+2])))
				pos += 2
				pos += off
			case 0x90: // regx
				reg, np, ok := cfiReadULEB(expr, pos)
				if !ok {
					return 0, false, false
				}
				pos = np
				if v, ok := regs[int(reg)]; ok {
					stack = append(stack, v)
				} else {
					stack = append(stack, 0)
				}
			case 0x92: // bregx
				reg, np, ok := cfiReadULEB(expr, pos)
				if !ok {
					return 0, false, false
				}
				off, np2, ok := cfiReadSLEB(expr, np)
				if !ok {
					return 0, false, false
				}
				pos = np2
				if v, ok := regs[int(reg)]; ok {
					stack = append(stack, uint64(int64(v)+off))
				} else {
					stack = append(stack, uint64(off))
				}
			case 0x94: // deref_size
				if pos >= len(expr) {
					return 0, false, false
				}
				sz := int(expr[pos])
				pos++
				addr, ok := pop()
				if !ok || read == nil {
					return 0, false, false
				}
				b, ok := read(addr, sz)
				if !ok || len(b) < sz {
					return 0, false, false
				}
				var v uint64
				for i := sz - 1; i >= 0; i-- {
					v = v<<8 | uint64(b[i])
				}
				stack = append(stack, v)
			case 0x96: // call_frame_cfa
				stack = append(stack, cfa)
			case 0x99: // stack_value
				// Top of stack is already the value.
			case 0x9c: // constx
				v, np, ok := cfiReadULEB(expr, pos)
				if !ok {
					return 0, false, false
				}
				pos = np
				stack = append(stack, v)
			default:
				return 0, false, false
			}
		}
	}
	if len(stack) == 0 {
		return 0, false, false
	}
	return stack[len(stack)-1], false, true
}

func (s *BinarySymbolizer) cfiEvalRuleLocked(rule cfiRule, reg int, regs map[int]uint64, cfa uint64, read func(uint64, int) ([]byte, bool), ptrSize int) (uint64, bool) {
	switch rule.kind {
	case cfiRuleSame:
		v, ok := regs[reg]
		return v, ok
	case cfiRuleOffset:
		if read == nil {
			return 0, false
		}
		addr := uint64(int64(cfa) + rule.offset)
		b, ok := read(addr, ptrSize)
		if !ok || len(b) < ptrSize {
			return 0, false
		}
		if ptrSize == 4 {
			return uint64(binary.LittleEndian.Uint32(b)), true
		}
		return binary.LittleEndian.Uint64(b), true
	case cfiRuleValOffset:
		return uint64(int64(cfa) + rule.offset), true
	case cfiRuleRegister:
		v, ok := regs[rule.reg]
		return v, ok
	case cfiRuleExpression, cfiRuleValExpression:
		v, isValue, ok := evalCFIExpr(rule.expr, regs, cfa, read, ptrSize)
		if !ok {
			return 0, false
		}
		if rule.kind == cfiRuleValExpression || isValue {
			return v, true
		}
		if read == nil {
			return 0, false
		}
		b, ok := read(v, ptrSize)
		if !ok || len(b) < ptrSize {
			return 0, false
		}
		if ptrSize == 4 {
			return uint64(binary.LittleEndian.Uint32(b)), true
		}
		return binary.LittleEndian.Uint64(b), true
	}
	return 0, false
}

// UnwindFrame unwinds one frame using the binary's native unwind metadata:
// PE .pdata/.xdata for Windows x64 images and DWARF CFI (.eh_frame) for ELF
// and Mach-O images. rva is the image offset; regs maps DWARF register
// numbers to runtime values; read reads target memory. It returns the caller
// register state, the caller return address (PC), the current frame's CFA and
// whether metadata resolved the frame.
func (s *BinarySymbolizer) UnwindFrame(rva uint64, regs map[int]uint64, read func(uint64, int) ([]byte, bool)) (caller map[int]uint64, retAddr, cfa uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Format == "pe" {
		if s.Arch != "amd64" {
			return nil, 0, 0, false
		}
		rsp := regs[7]
		rbp := regs[6]
		ret, callerRSP, callerRBP, uCFA, uok := s.unwindX64Locked(rva, rsp, rbp, read)
		if !uok {
			return nil, 0, 0, false
		}
		out := make(map[int]uint64, len(regs)+3)
		for k, v := range regs {
			out[k] = v
		}
		out[6] = callerRBP
		out[7] = callerRSP
		out[16] = ret
		return out, ret, uCFA, true
	}
	s.ensureCFILocked()
	if len(s.cfiFDEs) == 0 {
		return nil, 0, 0, false
	}
	va := s.ImageBase + rva
	fde := s.cfiFindFDELocked(va)
	if fde == nil {
		return nil, 0, 0, false
	}
	st, ok := s.cfiRowAtLockedSlow(fde, va)
	if !ok {
		return nil, 0, 0, false
	}
	ptrSize := s.ptrSizeLocked()
	var cfaVal uint64
	if st.cfaExprSet {
		v, _, eok := evalCFIExpr(st.cfaExpr, regs, 0, read, ptrSize)
		if !eok {
			return nil, 0, 0, false
		}
		cfaVal = v
	} else {
		base, has := regs[st.cfaReg]
		if !has {
			return nil, 0, 0, false
		}
		cfaVal = uint64(int64(base) + st.cfaOffset)
	}
	out := make(map[int]uint64, len(regs)+4)
	for k, v := range regs {
		out[k] = v
	}
	for reg, rule := range st.rules {
		if rule.kind == cfiRuleUndefined {
			delete(out, reg)
			continue
		}
		if v, vok := s.cfiEvalRuleLocked(rule, reg, regs, cfaVal, read, ptrSize); vok {
			out[reg] = v
		}
	}
	raReg := fde.cie.raReg
	if raReg < 0 {
		if s.Arch == "arm64" || s.Arch == "arm" {
			raReg = 30
		} else if s.Arch == "amd64" {
			raReg = 16
		} else {
			raReg = 8
		}
	}
	ret := uint64(0)
	if rule, has := st.rules[raReg]; has && rule.kind != cfiRuleUndefined {
		if v, vok := s.cfiEvalRuleLocked(rule, raReg, regs, cfaVal, read, ptrSize); vok {
			ret = v
		}
	}
	if ret == 0 {
		switch s.Arch {
		case "arm64", "arm":
			// Leaf function: the link register still holds the return address.
			if v, vok := regs[raReg]; vok {
				ret = v
			}
		default:
			// Default rule: return address at CFA-ptrSize.
			if read != nil {
				if b, rok := read(cfaVal-uint64(ptrSize), ptrSize); rok && len(b) >= ptrSize {
					if ptrSize == 4 {
						ret = uint64(binary.LittleEndian.Uint32(b))
					} else {
						ret = binary.LittleEndian.Uint64(b)
					}
				}
			}
		}
	}
	if ret == 0 {
		return nil, 0, 0, false
	}
	switch s.Arch {
	case "arm64":
		out[31] = cfaVal
		out[30] = ret
	case "arm":
		out[13] = cfaVal // SP
		out[14] = ret    // LR
	case "386":
		out[4] = cfaVal // ESP
		out[8] = ret    // EIP
	case "amd64":
		out[7] = cfaVal
		out[16] = ret
		if rule, has := st.rules[6]; !has || rule.kind == cfiRuleUndefined {
			// Leave RBP as-is if CFI does not restore it.
			if v, vok := regs[6]; vok {
				out[6] = v
			}
		}
	}
	return out, ret, cfaVal, true
}

// HasCFIUnwind reports whether DWARF CFI unwind metadata was loaded.
func (s *BinarySymbolizer) HasCFIUnwind() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureCFILocked()
	return len(s.cfiFDEs) > 0
}
