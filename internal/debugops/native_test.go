package debugops

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugger"
	"github.com/stretchr/testify/require"
)

const symbolFixtureSource = `package main

import (
	"fmt"
	"reflect"
	"runtime"
)

//go:noinline
func crash() {
	panic("boom")
}

//go:noinline
func caller() {
	crash()
}

func main() {
	fmt.Printf("CRASH=0x%x CALLER=0x%x\n", reflect.ValueOf(crash).Pointer(), reflect.ValueOf(caller).Pointer())
	runtime.KeepAlive(crash)
	runtime.KeepAlive(caller)
}
`

func buildSymbolFixture(t *testing.T, dir string, env []string, out string, extra ...string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not available for native symbol test")
	}
	args := append([]string{"build"}, extra...)
	args = append(args, "-o", out, ".")
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	cmd.Env = append(cmd.Env, env...)
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, "go build failed: %s", string(data))
	return filepath.Join(dir, out)
}

func setupSymbolFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module symfixture\n\ngo 1.21\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte(symbolFixtureSource), 0o644))
	return root
}

// functionEntry returns the link-time entry address of a function from the
// symbolizer's parsed Go table or symbol table.
func functionEntry(t *testing.T, sym *BinarySymbolizer, name string) uint64 {
	t.Helper()
	addr, ok := sym.FunctionEntry(name)
	require.True(t, ok, "function %s not found in binary", name)
	return addr
}

func TestNativeSymbolizerFormats(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds fixture binaries")
	}
	root := setupSymbolFixture(t)

	// Host platform binary with DWARF.
	hostOut := "app-symbols"
	if runtime.GOOS == "windows" {
		hostOut += ".exe"
	}
	hostPath := buildSymbolFixture(t, root, nil, hostOut)
	sym, err := OpenBinarySymbolizer(hostPath)
	require.NoError(t, err)
	defer sym.Close()
	require.Equal(t, filepath.Base(hostPath), filepath.Base(sym.Path))
	require.True(t, sym.HasDWARF, "fixture should include DWARF")
	require.True(t, sym.HasGoTable(), "fixture should include Go pclntab")
	crashVA := functionEntry(t, sym, "main.crash")
	callerVA := functionEntry(t, sym, "main.caller")
	// Link-time VAs are expected to resolve via DWARF or pclntab.
	resolved, ok := sym.ResolveVA(crashVA)
	require.True(t, ok, "crash VA should resolve")
	require.Contains(t, resolved.Func, "main.crash")
	require.Contains(t, resolved.File, "main.go")
	require.Greater(t, resolved.Line, 0)
	require.True(t, resolved.Source == "dwarf" || resolved.Source == "gosym")

	// Module-offset resolution handles relocated addresses (ASLR/minidump).
	rva := crashVA - sym.ImageBase
	if crashVA < sym.ImageBase || rva > 1<<30 {
		rva = crashVA
	}
	viaOffset, ok := sym.ResolveImageOffset(rva)
	require.True(t, ok)
	require.Contains(t, viaOffset.Func, "main.crash")
	require.Equal(t, fmt.Sprintf("0x%x", rva), viaOffset.Offset)

	// Strip DWARF: the Go pclntab must still resolve symbols and lines.
	stripped := buildSymbolFixture(t, root, nil, "app-stripped", "-ldflags=-s -w")
	ssym, err := OpenBinarySymbolizer(stripped)
	require.NoError(t, err)
	defer ssym.Close()
	require.False(t, ssym.HasDWARF, "stripped binary should not expose DWARF")
	require.True(t, ssym.HasGoTable())
	crashVA = functionEntry(t, ssym, "main.crash")
	callerVA = functionEntry(t, ssym, "main.caller")
	strippedFrame, ok := ssym.ResolveVA(crashVA)
	require.True(t, ok, "stripped Go binary should resolve via pclntab")
	require.Equal(t, "gosym", strippedFrame.Source)
	require.Contains(t, strippedFrame.Func, "main.crash")
	require.Contains(t, strippedFrame.File, "main.go")
	require.Greater(t, strippedFrame.Line, 0)
	callerFrame, ok := ssym.ResolveVA(callerVA)
	require.True(t, ok)
	require.Contains(t, callerFrame.Func, "main.caller")

	// Cross-compiled ELF and Mach-O images exercise native format parsing.
	elfPath := buildSymbolFixture(t, root, []string{"GOOS=linux", "GOARCH=amd64"}, "app-linux")
	elfSym, err := OpenBinarySymbolizer(elfPath)
	require.NoError(t, err)
	defer elfSym.Close()
	require.Equal(t, "elf", elfSym.Format)
	require.Equal(t, "amd64", elfSym.Arch)
	require.True(t, elfSym.HasDWARF)
	elfVA := functionEntry(t, elfSym, "main.crash")
	elfFrame, ok := elfSym.ResolveVA(elfVA)
	require.True(t, ok, "ELF DWARF should resolve")
	require.Contains(t, elfFrame.Func, "main.crash")
	require.Contains(t, elfFrame.File, "main.go")

	machoPath := buildSymbolFixture(t, root, []string{"GOOS=darwin", "GOARCH=arm64"}, "app-darwin")
	machoSym, err := OpenBinarySymbolizer(machoPath)
	require.NoError(t, err)
	defer machoSym.Close()
	require.Equal(t, "macho", machoSym.Format)
	require.Equal(t, "arm64", machoSym.Arch)
	require.True(t, machoSym.HasDWARF)
	machoVA := functionEntry(t, machoSym, "main.crash")
	machoFrame, ok := machoSym.ResolveVA(machoVA)
	require.True(t, ok, "Mach-O DWARF should resolve")
	require.Contains(t, machoFrame.Func, "main.crash")
	require.Contains(t, machoFrame.File, "main.go")
}

func TestSymbolizeRunAndMinidumpEndToEnd(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds fixture binaries")
	}
	root := setupSymbolFixture(t)
	outName := "app.exe"
	hostOut := outName
	if runtime.GOOS != "windows" {
		hostOut = "app-bin"
		outName = hostOut
	}
	binPath := buildSymbolFixture(t, root, nil, hostOut)
	sym, err := OpenBinarySymbolizer(binPath)
	require.NoError(t, err)
	crashVA := functionEntry(t, sym, "main.crash")
	callerVA := functionEntry(t, sym, "main.caller")
	imgBase := sym.ImageBase
	crashRVA := crashVA - imgBase
	callerRVA := callerVA - imgBase
	if crashVA < imgBase || crashRVA > 1<<30 {
		crashRVA = crashVA
		callerRVA = callerVA
	}
	sym.Close()

	svc := NewService(root)
	ctx := context.Background()

	// Symbolize run accepts explicit addresses and addresses embedded in text.
	symRun, err := svc.Run(ctx, RunRequest{
		Kind:      RunSymbolize,
		File:      hostOut,
		Addresses: []string{fmt.Sprintf("0x%x", crashVA)},
		Text:      fmt.Sprintf("live frame: 0x%x", callerVA),
	})
	require.NoError(t, err)
	require.NotNil(t, symRun.Run.Symbols)
	require.Len(t, symRun.Run.Symbols.Frames, 2)
	require.Contains(t, symRun.Run.Symbols.Frames[0].Func, "main.crash")
	require.Contains(t, symRun.Run.Symbols.Frames[1].Func, "main.caller")
	require.NotEmpty(t, symRun.Run.EvidenceIDs)
	require.NotNil(t, symRun.Case)
	require.Equal(t, CaseInvestigating, symRun.Case.Status)
	require.NotEmpty(t, symRun.Case.Links.Files)

	// Build a synthetic x64 minidump whose crash thread has a frame-pointer
	// chain: crash -> caller.
	const modBase = uint64(0x7ff612b60000)
	const modSize = uint64(0x200000)
	const stackStart = uint64(0x1000000)
	const stackSize = 0x1000
	stack := make([]byte, stackSize)
	fp1 := stackStart + 0x800
	fp2 := stackStart + 0x840
	writeU64LE(stack[0x800:0x808], fp2)
	writeU64LE(stack[0x808:0x810], modBase+callerRVA)
	writeU64LE(stack[0x840:0x848], 0)
	writeU64LE(stack[0x848:0x850], modBase+crashRVA)
	ctxBlob := make([]byte, 1232)
	writeU64LE(ctxBlob[152:160], fp1)              // Rsp
	writeU64LE(ctxBlob[160:168], fp1)              // Rbp
	writeU64LE(ctxBlob[248:256], modBase+crashRVA) // Rip
	dumpPath := filepath.Join(root, "crash.dmp")
	writeSyntheticMinidump(t, dumpPath, modBase, modSize, `C:\build\`+hostOut, stackStart, stack, ctxBlob, 0xC0000005, []uint64{0, 0}, 4242)

	mdRun, err := svc.Run(ctx, RunRequest{Kind: RunMinidump, File: "crash.dmp"})
	require.NoError(t, err)
	require.NotNil(t, mdRun.Run.Minidump)
	md := mdRun.Run.Minidump
	require.Equal(t, "amd64", md.Arch)
	require.Equal(t, "windows", md.OS)
	require.Equal(t, "ACCESS_VIOLATION", md.Exception)
	require.Equal(t, "0x0", md.FaultAddress)
	require.Contains(t, md.Message, "access violation")
	require.Contains(t, md.Message, "null pointer")
	require.Equal(t, uint32(4242), md.CrashThread)
	require.Equal(t, "frame-pointer", md.UnwindStrategy)
	require.GreaterOrEqual(t, md.TotalFrames, 2)
	require.GreaterOrEqual(t, md.Symbolized, 1)
	require.NotEmpty(t, md.Frames)
	require.Contains(t, md.Frames[0].Func, "main.crash")
	require.Contains(t, md.Frames[0].File, "main.go")
	require.True(t, md.Frames[0].Project)
	require.NotEmpty(t, md.Frames[1].Func)
	require.NotNil(t, mdRun.Run.Analysis)
	require.Equal(t, "bounds", mdRun.Run.Analysis.Category)
	require.NotEmpty(t, mdRun.Run.Analysis.Signature)
	require.NotEmpty(t, mdRun.Run.Signature)
	require.NotEmpty(t, mdRun.Run.EvidenceIDs)
	require.NotNil(t, mdRun.Case)
	require.Equal(t, SeverityHigh, mdRun.Case.Severity)
	require.NotEmpty(t, mdRun.Case.Runs)
	require.Len(t, mdRun.Run.Artifacts, 1)

	// Unwind-metadata path: at the function entry (prologue offset 0) the
	// PE .pdata unwinder reads the return address from RSP, even with a bogus
	// frame pointer, and resolves the caller frame without frame pointers.
	uwStack := make([]byte, stackSize)
	uwRSP := stackStart + 0x200
	writeU64LE(uwStack[0x200:0x208], modBase+callerRVA)
	writeU64LE(uwStack[0x208:0x210], 0)
	uwCtx := make([]byte, 1232)
	writeU64LE(uwCtx[152:160], uwRSP)
	writeU64LE(uwCtx[160:168], 0)                // RBP deliberately zero
	writeU64LE(uwCtx[248:256], modBase+crashRVA) // Rip at entry
	uwPath := filepath.Join(root, "unwind.dmp")
	writeSyntheticMinidump(t, uwPath, modBase, modSize, `C:\build\`+hostOut, stackStart, uwStack, uwCtx, 0xC0000005, []uint64{0, 0}, 5151)
	uwRun, err := svc.Run(ctx, RunRequest{Kind: RunMinidump, File: "unwind.dmp"})
	require.NoError(t, err)
	require.NotNil(t, uwRun.Run.Minidump)
	uw := uwRun.Run.Minidump
	require.Equal(t, "unwind-info", uw.UnwindStrategy)
	require.GreaterOrEqual(t, uw.TotalFrames, 2)
	require.NotEmpty(t, uw.Frames)
	require.Contains(t, uw.Frames[0].Func, "main.crash")
	require.Contains(t, uw.Frames[1].Func, "main.caller")

	// A dump whose module binary is missing still parses and reports the
	// module+offset frame as unresolved evidence.
	missingPath := filepath.Join(root, "missing.dmp")
	writeSyntheticMinidump(t, missingPath, modBase, modSize, `C:\other\unknown.dll`, stackStart, stack, ctxBlob, 0xC0000005, []uint64{1, 0xdeadbeef}, 77)
	mdMissing, err := svc.Run(ctx, RunRequest{Kind: RunMinidump, File: "missing.dmp"})
	require.NoError(t, err)
	require.NotNil(t, mdMissing.Run.Minidump)
	require.Zero(t, mdMissing.Run.Minidump.Symbolized)
	require.NotEmpty(t, mdMissing.Run.Minidump.Unresolved)
	require.Contains(t, mdMissing.Run.Minidump.Unresolved[0].Func, "unknown.dll+0x")
	require.Equal(t, "0xdeadbeef", mdMissing.Run.Minidump.FaultAddress)
	require.NotNil(t, mdMissing.Run.Analysis)

	// Live debugger frames that carry only an instruction pointer are
	// symbolized natively during DAP import when a binary is supplied.
	inv := &debugger.Investigation{
		ID:       "dbg-20261220-120000-abc123",
		Title:    "Live frame symbolization",
		Goal:     "Resolve address-only stack frames",
		Language: debugger.KindGo,
		Target:   hostOut,
		Dir:      root,
		Status:   debugger.StatusFinished,
		Observations: []*debugger.Observation{
			{
				ID: "o1", Seq: 1, Kind: debugger.ObsHit, Time: time.Now().UTC().Format(time.RFC3339),
				Reason: "breakpoint",
				Frames: []debugger.FrameRecord{
					{Index: 0, Name: "?", Address: fmt.Sprintf("0x%x", crashVA)},
					{Index: 1, Name: "?", Address: fmt.Sprintf("0x%x", callerVA)},
				},
			},
		},
	}
	require.NoError(t, (debugger.Store{Root: root}).Save(inv))
	dapRun, err := svc.Run(ctx, RunRequest{Kind: RunDAP, InvestigationID: inv.ID, Paths: []string{hostOut}})
	require.NoError(t, err)
	require.Contains(t, dapRun.Run.Summary, "symbolized natively")
	require.NotNil(t, dapRun.Case)
	require.NotEmpty(t, dapRun.Case.Evidence)
	require.Contains(t, dapRun.Case.Evidence[0].Excerpt, "main.go")
	require.Contains(t, dapRun.Case.Evidence[0].Excerpt, "main.crash")
}

func writeU64LE(dst []byte, v uint64) {
	binary.LittleEndian.PutUint64(dst, v)
}

func writeSyntheticMinidump(t *testing.T, path string, modBase, modSize uint64, moduleName string, stackStart uint64, stack, ctxBlob []byte, excCode uint32, params []uint64, threadID uint32) {
	t.Helper()
	var buf bytes.Buffer
	align := func() {
		for buf.Len()%4 != 0 {
			buf.WriteByte(0)
		}
	}
	alloc := func(data []byte) uint32 {
		align()
		rva := uint32(buf.Len())
		buf.Write(data)
		return rva
	}
	buf.Write(make([]byte, 32)) // header placeholder

	// Module name (UTF-16LE with byte-length prefix).
	nameU16 := utf16.Encode([]rune(moduleName))
	nameBlob := make([]byte, 4+len(nameU16)*2)
	binary.LittleEndian.PutUint32(nameBlob[0:4], uint32(len(nameU16)*2))
	for i, ch := range nameU16 {
		binary.LittleEndian.PutUint16(nameBlob[4+i*2:], ch)
	}
	nameRVA := alloc(nameBlob)
	stackRVA := alloc(stack)
	ctxRVA := alloc(ctxBlob)

	// ThreadListStream.
	thread := make([]byte, 48)
	binary.LittleEndian.PutUint32(thread[0:4], threadID)
	writeU64LE(thread[24:32], stackStart)
	binary.LittleEndian.PutUint32(thread[32:36], uint32(len(stack)))
	binary.LittleEndian.PutUint32(thread[36:40], stackRVA)
	binary.LittleEndian.PutUint32(thread[40:44], uint32(len(ctxBlob)))
	binary.LittleEndian.PutUint32(thread[44:48], ctxRVA)
	threadList := make([]byte, 4+48)
	binary.LittleEndian.PutUint32(threadList[0:4], 1)
	copy(threadList[4:], thread)
	threadListRVA := alloc(threadList)

	// ModuleListStream.
	mod := make([]byte, 108)
	writeU64LE(mod[0:8], modBase)
	binary.LittleEndian.PutUint32(mod[8:12], uint32(modSize))
	binary.LittleEndian.PutUint32(mod[20:24], nameRVA)
	modList := make([]byte, 4+108)
	binary.LittleEndian.PutUint32(modList[0:4], 1)
	copy(modList[4:], mod)
	modListRVA := alloc(modList)

	// MemoryListStream.
	memDesc := make([]byte, 16)
	writeU64LE(memDesc[0:8], stackStart)
	binary.LittleEndian.PutUint32(memDesc[8:12], uint32(len(stack)))
	binary.LittleEndian.PutUint32(memDesc[12:16], stackRVA)
	memList := make([]byte, 4+16)
	binary.LittleEndian.PutUint32(memList[0:4], 1)
	copy(memList[4:], memDesc)
	memListRVA := alloc(memList)

	// ExceptionStream.
	exc := make([]byte, 168)
	binary.LittleEndian.PutUint32(exc[0:4], threadID)
	binary.LittleEndian.PutUint32(exc[8:12], excCode)
	binary.LittleEndian.PutUint32(exc[32:36], uint32(len(params)))
	for i, p := range params {
		if i >= 15 {
			break
		}
		writeU64LE(exc[40+i*8:], p)
	}
	binary.LittleEndian.PutUint32(exc[160:164], uint32(len(ctxBlob)))
	binary.LittleEndian.PutUint32(exc[164:168], ctxRVA)
	excRVA := alloc(exc)

	// SystemInfoStream (x64, Windows NT).
	sys := make([]byte, 56)
	binary.LittleEndian.PutUint16(sys[0:2], 9)
	binary.LittleEndian.PutUint32(sys[8:12], 10)
	binary.LittleEndian.PutUint32(sys[20:24], 2)
	sysRVA := alloc(sys)

	streams := []struct {
		typ, rva uint32
		size     uint32
	}{
		{3, threadListRVA, uint32(len(threadList))},
		{4, modListRVA, uint32(len(modList))},
		{5, memListRVA, uint32(len(memList))},
		{6, excRVA, uint32(len(exc))},
		{7, sysRVA, uint32(len(sys))},
	}
	align()
	dirRVA := uint32(buf.Len())
	for _, s := range streams {
		entry := make([]byte, 12)
		binary.LittleEndian.PutUint32(entry[0:4], s.typ)
		binary.LittleEndian.PutUint32(entry[4:8], s.size)
		binary.LittleEndian.PutUint32(entry[8:12], s.rva)
		buf.Write(entry)
	}
	all := buf.Bytes()
	copy(all[0:4], "MDMP")
	binary.LittleEndian.PutUint32(all[4:8], 0xA793)
	binary.LittleEndian.PutUint32(all[8:12], uint32(len(streams)))
	binary.LittleEndian.PutUint32(all[12:16], dirRVA)
	require.NoError(t, os.WriteFile(path, all, 0o644))
}

func TestMinidumpExceptionDescriptionsAndArch(t *testing.T) {
	t.Parallel()
	info := describeException(0xC0000005, []uint64{8, 0x1234})
	require.Equal(t, "ACCESS_VIOLATION", info.name)
	require.Contains(t, info.message, "execute")
	require.Contains(t, info.message, "0x1234")
	require.Equal(t, "STACK_OVERFLOW", describeException(0xC00000FD, nil).name)
	require.Equal(t, "SIGSEGV", describeException(11, nil).name)
	require.Equal(t, "arm64", archName(12))
	require.Equal(t, "amd64", archName(9))
	require.Equal(t, "linux", dumpOSName(0x8201))
	require.Equal(t, "windows", dumpOSName(2))
	// Context parsing offsets.
	ctx := make([]byte, 272)
	writeU64LE(ctx[240:248], 0x11)
	writeU64LE(ctx[248:256], 0x22)
	writeU64LE(ctx[256:264], 0x33)
	writeU64LE(ctx[264:272], 0x44)
	parsed := parseMinidumpContext(12, ctx)
	require.True(t, parsed.ok)
	require.Equal(t, uint64(0x44), parsed.pc)
	require.Equal(t, uint64(0x33), parsed.sp)
	require.Equal(t, uint64(0x11), parsed.fp)
	require.Equal(t, uint64(0x22), parsed.lr)
	require.True(t, strings.Contains(formatSymbolizationText(&SymbolizationResult{File: "a", Format: "elf", Arch: "amd64"}), "a"))
}
