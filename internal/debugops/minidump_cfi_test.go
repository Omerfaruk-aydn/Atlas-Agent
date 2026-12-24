package debugops

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func testULEB(dst []byte, v uint64) []byte {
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

func testSLEB(dst []byte, v int64) []byte {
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

// buildTestEHFrame creates a minimal x86_64 .eh_frame: CIE defines
// CFA=rsp+8 with RBP saved at CFA-16 and RIP at CFA-8; the FDE covers
// [0x1000,0x1100) and advances CFA to rsp+16 after 4 bytes.
func buildTestEHFrame(secVA uint64) []byte {
	// CIE
	cieBody := []byte{1}
	cieBody = append(cieBody, []byte("zR\x00")...)
	cieBody = testULEB(cieBody, 1)
	cieBody = testSLEB(cieBody, -8)
	cieBody = append(cieBody, 16) // RA register
	cieBody = testULEB(cieBody, 1)
	cieBody = append(cieBody, 0x1b) // pcrel|sdata4
	cieBody = append(cieBody, 0x0c, 7, 8, 0x86, 2, 0x90, 1)
	cie := make([]byte, 8+len(cieBody))
	binary.LittleEndian.PutUint32(cie[0:4], uint32(4+len(cieBody)))
	// CIE id at [4:8] stays zero
	copy(cie[8:], cieBody)

	// FDE
	start := len(cie)
	fieldVA := secVA + uint64(start+8)
	const targetVA = uint64(0x1000)
	var fdeBody []byte
	fdeBody = binary.LittleEndian.AppendUint32(fdeBody, uint32(int32(int64(targetVA)-int64(fieldVA))))
	fdeBody = binary.LittleEndian.AppendUint32(fdeBody, 0x100)
	fdeBody = testULEB(fdeBody, 0)
	fdeBody = append(fdeBody, 0x44, 0x0e, 16) // advance_loc 4; def_cfa_offset 16
	fde := make([]byte, 8+len(fdeBody))
	binary.LittleEndian.PutUint32(fde[0:4], uint32(4+len(fdeBody)))
	binary.LittleEndian.PutUint32(fde[4:8], uint32((start+4)-0)) // CIE pointer relative to id field
	copy(fde[8:], fdeBody)
	return append(cie, fde...)
}

// buildMinimalELF writes an ELF64 executable image containing .text and
// .eh_frame sections without program headers; enough for the native
// symbolizer to parse CFI unwind metadata.
func buildMinimalELF(t *testing.T, path string, textVA uint64, text []byte, ehVA uint64, eh []byte) {
	t.Helper()
	const (
		headerSize = 64
		textOff    = 0x100
		ehOff      = 0x200
		strOff     = 0x300
		shOff      = 0x380
	)
	shstr := []byte("\x00.text\x00.eh_frame\x00.shstrtab\x00")
	size := shOff + 4*64
	buf := make([]byte, size)
	copy(buf[0:4], "\x7fELF")
	buf[4] = 2                                    // class 64
	buf[5] = 1                                    // little endian
	buf[6] = 1                                    // version
	binary.LittleEndian.PutUint16(buf[16:18], 2)  // ET_EXEC
	binary.LittleEndian.PutUint16(buf[18:20], 62) // EM_X86_64
	binary.LittleEndian.PutUint32(buf[20:24], 1)
	binary.LittleEndian.PutUint64(buf[24:32], textVA)
	binary.LittleEndian.PutUint64(buf[40:48], shOff)
	binary.LittleEndian.PutUint16(buf[52:54], headerSize)
	binary.LittleEndian.PutUint16(buf[58:60], 64)
	binary.LittleEndian.PutUint16(buf[60:62], 4)
	binary.LittleEndian.PutUint16(buf[62:64], 3)
	copy(buf[textOff:], text)
	copy(buf[ehOff:], eh)
	copy(buf[strOff:], shstr)

	writeSh := func(idx int, name uint32, typ uint32, flags uint64, addr uint64, off uint64, sz uint64, align uint64) {
		base := shOff + idx*64
		binary.LittleEndian.PutUint32(buf[base:base+4], name)
		binary.LittleEndian.PutUint32(buf[base+4:base+8], typ)
		binary.LittleEndian.PutUint64(buf[base+8:base+16], flags)
		binary.LittleEndian.PutUint64(buf[base+16:base+24], addr)
		binary.LittleEndian.PutUint64(buf[base+24:base+32], off)
		binary.LittleEndian.PutUint64(buf[base+32:base+40], sz)
		binary.LittleEndian.PutUint64(buf[base+40:base+48], align)
	}
	writeSh(1, 1, 1, 0x6, textVA, textOff, uint64(len(text)), 16)
	writeSh(2, 7, 1, 0x2, ehVA, ehOff, uint64(len(eh)), 8)
	writeSh(3, 17, 3, 0, 0, strOff, uint64(len(shstr)), 1)
	require.NoError(t, os.WriteFile(path, buf, 0o644))
}

func TestMinidumpCFIUnwindELF(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const (
		textVA = uint64(0x1000)
		ehVA   = uint64(0x2000)
	)
	text := make([]byte, 0x200)
	eh := buildTestEHFrame(ehVA)
	buildMinimalELF(t, filepath.Join(root, "app-elf"), textVA, text, ehVA, eh)

	const (
		modBase    = uint64(0x7ff612b60000)
		modSize    = uint64(0x200000)
		stackStart = uint64(0x1000000)
		stackSize  = 0x1000
	)
	stack := make([]byte, stackSize)
	rsp := stackStart + 0x200
	writeU64LE(stack[0x200:0x208], 0x4000)         // saved RBP at CFA-16
	writeU64LE(stack[0x208:0x210], modBase+0x1050) // return address at CFA-8
	ctxBlob := make([]byte, 1232)
	writeU64LE(ctxBlob[152:160], rsp)            // RSP
	writeU64LE(ctxBlob[160:168], 0)              // RBP
	writeU64LE(ctxBlob[248:256], modBase+0x1030) // RIP inside FDE body
	dumpPath := filepath.Join(root, "elfcrash.dmp")
	writeSyntheticMinidump(t, dumpPath, modBase, modSize, "app-elf", stackStart, stack, ctxBlob, 0xC0000005, []uint64{0, 0}, 8080)

	svc := NewService(root)
	run, err := svc.Run(context.Background(), RunRequest{Kind: RunMinidump, File: "elfcrash.dmp"})
	require.NoError(t, err)
	require.NotNil(t, run.Run.Minidump)
	md := run.Run.Minidump
	require.Equal(t, "amd64", md.Arch)
	require.Equal(t, "cfi", md.UnwindStrategy)
	require.Equal(t, 2, md.TotalFrames)
	require.Len(t, md.Unresolved, 2)
	require.Equal(t, "0x7ff612b61030", md.Unresolved[0].Address)
	require.Equal(t, "0x7ff612b61050", md.Unresolved[1].Address)
}
