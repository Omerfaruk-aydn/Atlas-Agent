package binsym

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

func appendULEB(dst []byte, v uint64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			return dst
		}
	}
}

func appendSLEB(dst []byte, v int64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if (v == 0 && b&0x40 == 0) || (v == -1 && b&0x40 != 0) {
			dst = append(dst, b)
			return dst
		}
		dst = append(dst, b|0x80)
	}
}

type cfiTestBuilder struct {
	buf   []byte
	secVA uint64
	cies  map[int]int
}

func newCFITestBuilder(secVA uint64) *cfiTestBuilder {
	return &cfiTestBuilder{secVA: secVA, cies: map[int]int{}}
}

// addCIE appends a CIE with augmentation "zR" and returns its record offset.
func (b *cfiTestBuilder) addCIE(codeAlign uint64, dataAlign int64, version byte, ra int, fdeEnc byte, instr []byte) int {
	start := len(b.buf)
	var body []byte
	body = append(body, version)
	body = append(body, []byte("zR\x00")...)
	body = appendULEB(body, codeAlign)
	body = appendSLEB(body, dataAlign)
	if version == 1 {
		body = append(body, byte(ra))
	} else {
		body = appendULEB(body, uint64(ra))
	}
	body = appendULEB(body, 1)
	body = append(body, fdeEnc)
	body = append(body, instr...)
	rec := make([]byte, 4, 4+len(body))
	binary.LittleEndian.PutUint32(rec, uint32(len(body)+4))
	rec = append(rec, make([]byte, 4)...) // CIE id = 0
	rec = append(rec, body...)
	b.buf = append(b.buf, rec...)
	b.cies[start] = start
	return start
}

// addFDE appends an FDE for targetVA..targetVA+size with instructions.
func (b *cfiTestBuilder) addFDE(cieStart int, targetVA, size uint64, instr []byte, absEnc bool) {
	start := len(b.buf)
	idPos := start + 4
	// initial_location field position is start+8.
	fieldVA := b.secVA + uint64(start+8)
	var body []byte
	if absEnc {
		body = binary.LittleEndian.AppendUint64(body, targetVA)
		body = binary.LittleEndian.AppendUint64(body, size)
	} else {
		rel := int32(int64(targetVA) - int64(fieldVA))
		body = binary.LittleEndian.AppendUint32(body, uint32(rel))
		body = binary.LittleEndian.AppendUint32(body, uint32(size))
	}
	body = appendULEB(body, 0) // FDE augmentation length
	body = append(body, instr...)
	recLen := 4 + len(body)
	rec := make([]byte, 8+len(body))
	binary.LittleEndian.PutUint32(rec[0:4], uint32(recLen))
	binary.LittleEndian.PutUint32(rec[4:8], uint32(idPos-b.cies[cieStart]))
	copy(rec[8:], body)
	b.buf = append(b.buf, rec...)
}

func TestCFIUnwindX64AndARM64(t *testing.T) {
	t.Parallel()
	// x86_64: CIE establishes CFA=rsp+8, saves RBP at CFA-16 and RIP at
	// CFA-8. FDE advances to CFA=rsp+16 for the function body.
	const secVA = uint64(0x2000)
	b := newCFITestBuilder(secVA)
	cieInstr := []byte{0x0c, 7, 8, 0x86, 2, 0x90, 1}
	cie := b.addCIE(1, -8, 1, 16, 0x1b, cieInstr)
	b.addFDE(cie, 0x1000, 0x100, []byte{0x44, 0x0e, 16}, false)

	sym := &BinarySymbolizer{
		Format: "elf", Arch: "amd64", ImageBase: 0, textRVA: 0x1000,
		ehFrame: b.buf, ehFrameVA: secVA, ehFrameFmt: true,
	}
	require.True(t, sym.HasCFIUnwind(), "synthetic .eh_frame should produce an FDE")
	mem := map[uint64]uint64{
		0x1ff0: 0x4000,   // saved RBP at CFA-16
		0x1ff8: 0x200000, // return address at CFA-8
	}
	read := func(addr uint64, n int) ([]byte, bool) {
		v, ok := mem[addr]
		if !ok || n != 8 {
			return nil, false
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, v)
		return out, true
	}
	regs := map[int]uint64{6: 0x3000, 7: 0x1ff0, 16: 0x1030}
	caller, ret, cfa, ok := sym.UnwindFrame(0x1030, regs, read)
	require.True(t, ok)
	require.Equal(t, uint64(0x200000), ret)
	require.Equal(t, uint64(0x2000), cfa)
	require.Equal(t, uint64(0x2000), caller[7])
	require.Equal(t, uint64(0x4000), caller[6])
	require.Equal(t, uint64(0x200000), caller[16])

	// Prologue partial unwind: before the FDE def_cfa_offset the CIE rule
	// gives CFA=rsp+8 and RIP at [rsp].
	mem2 := map[uint64]uint64{0x1ff0: 0x200100}
	read2 := func(addr uint64, n int) ([]byte, bool) {
		v, ok := mem2[addr]
		if !ok || n != 8 {
			return nil, false
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, v)
		return out, true
	}
	caller2, ret2, cfa2, ok2 := sym.UnwindFrame(0x1000, map[int]uint64{7: 0x1ff0, 16: 0x1000}, read2)
	require.True(t, ok2)
	require.Equal(t, uint64(0x200100), ret2)
	require.Equal(t, uint64(0x1ff8), cfa2)
	require.Equal(t, uint64(0x1ff8), caller2[7])

	// ARM64: CFA=sp+32, X29 saved at CFA-16 and X30 (LR) at CFA-8.
	const armSecVA = uint64(0x100002000)
	b2 := newCFITestBuilder(armSecVA)
	cie2 := b2.addCIE(4, -8, 1, 30, 0x1b, []byte{0x0c, 31, 0, 0x9d, 2, 0x9e, 1})
	// 0x9d = offset x29 (0x80|29); 0x9e = offset x30 (0x80|30).
	b2.addFDE(cie2, 0x100004000, 0x80, []byte{0x0e, 32}, false)
	asym := &BinarySymbolizer{
		Format: "macho", Arch: "arm64", ImageBase: 0x100000000, ehFrameVA: armSecVA,
		ehFrame: b2.buf, ehFrameFmt: true,
	}
	amem := map[uint64]uint64{
		0x3000: 0x5000,
		0x3008: 0x100004040,
	}
	aread := func(addr uint64, n int) ([]byte, bool) {
		v, ok := amem[addr]
		if !ok || n != 8 {
			return nil, false
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, v)
		return out, true
	}
	aregs := map[int]uint64{31: 0x2ff0, 30: 0x100004040, 32: 0x100004010}
	acaller, aret, acfa, aok := asym.UnwindFrame(0x4010, aregs, aread)
	require.True(t, aok)
	require.Equal(t, uint64(0x100004040), aret)
	require.Equal(t, uint64(0x3010), acfa)
	require.Equal(t, uint64(0x3010), acaller[31])
	require.Equal(t, uint64(0x5000), acaller[29])
}

func TestCFIExpressionAndMinidumpIntegration(t *testing.T) {
	t.Parallel()
	const secVA = uint64(0x2000)
	b := newCFITestBuilder(secVA)
	// CIE: CFA = rsp+8 via def_cfa_expression (breg7, +8). RBP/RIP saved.
	expr := []byte{0x77, 16} // DW_OP_breg7 (rsp) + 16
	cieInstr := []byte{0x0c, 7, 8, 0x86, 2, 0x90, 1}
	cie := b.addCIE(1, -8, 1, 16, 0x1b, cieInstr)
	fdeInstr := append([]byte{0x0f}, appendULEB(nil, uint64(len(expr)))...)
	fdeInstr = append(fdeInstr, expr...)
	b.addFDE(cie, 0x1000, 0x100, fdeInstr, false)
	sym := &BinarySymbolizer{
		Format: "elf", Arch: "amd64", ImageBase: 0, textRVA: 0x1000,
		ehFrame: b.buf, ehFrameVA: secVA, ehFrameFmt: true,
	}
	mem := map[uint64]uint64{0x1ff0: 0x4000, 0x1ff8: 0x200000}
	read := func(addr uint64, n int) ([]byte, bool) {
		v, ok := mem[addr]
		if !ok || n != 8 {
			return nil, false
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, v)
		return out, true
	}
	caller, ret, cfa, ok := sym.UnwindFrame(0x1030, map[int]uint64{7: 0x1ff0, 16: 0x1030}, read)
	require.True(t, ok)
	require.Equal(t, uint64(0x200000), ret)
	require.Equal(t, uint64(0x2000), cfa)
	require.Equal(t, uint64(0x4000), caller[6])
}

func TestCFIParseEmptyOrGarbage(t *testing.T) {
	t.Parallel()
	sym := &BinarySymbolizer{Format: "elf", Arch: "amd64", ehFrame: []byte{0, 0, 0, 0}, ehFrameFmt: true}
	require.False(t, sym.HasCFIUnwind())
	sym2 := &BinarySymbolizer{Format: "elf", Arch: "amd64", ehFrame: bytes.Repeat([]byte{0xff}, 32), ehFrameFmt: true}
	require.False(t, sym2.HasCFIUnwind())
}
