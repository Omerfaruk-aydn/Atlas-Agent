package binsym

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

const binsymFixtureSource = `package main

import "fmt"

//go:noinline
func compute(n int) int {
	total := 0
	for i := 0; i < n; i++ {
		total += i
	}
	return total
}

func main() {
	fmt.Println(compute(4))
}
`

func buildBinsymFixture(t *testing.T) (string, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("builds fixture binary")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not available")
	}
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module binsymfixture\n\ngo 1.21\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte(binsymFixtureSource), 0o644))
	out := filepath.Join(root, "app")
	if runtime.GOOS == "windows" {
		out += ".exe"
	}
	cmd := exec.Command(goBin, "build", "-gcflags=all=-N -l", "-o", out, ".")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, "go build failed: %s", data)
	return root, out
}

func TestLineLookupUnwindAndVariables(t *testing.T) {
	t.Parallel()
	root, bin := buildBinsymFixture(t)
	_ = root
	sym, err := OpenBinarySymbolizer(bin)
	require.NoError(t, err)
	defer sym.Close()
	sym.EnsureIndex()

	// Source line 9 is "total += i".
	mainFile := filepath.Join(filepath.Dir(bin), "main.go")
	pcs := sym.LineToPCs(mainFile, 9)
	require.NotEmpty(t, pcs, "line lookup should find a PC for total += i")
	found := false
	for _, pc := range pcs {
		if frame, ok := sym.ResolveVA(pc); ok && frame.Line == 9 && filepath.Base(frame.File) == "main.go" {
			found = true
			break
		}
	}
	require.True(t, found, "at least one line PC should resolve back to line 9")

	if sym.Format == "pe" && sym.Arch == "amd64" {
		require.True(t, sym.HasUnwindInfo(), "PE x64 binaries should expose .pdata unwind info")
		entry, ok := sym.FunctionEntry("main.compute")
		require.True(t, ok)
		// Synthetic stack at runtime addresses. Place a saved RBP at 0x1100
		// and a caller return address at 0x1108, with the frame pointer chain
		// matching the Go prologue (push rbp; mov rsp, rbp; sub rsp, 0x10).
		mem := map[uint64][]byte{}
		put := func(addr, val uint64) {
			b := make([]byte, 8)
			binary.LittleEndian.PutUint64(b, val)
			mem[addr] = b
		}
		put(0x1100, 0x2200) // saved RBP
		put(0x1108, 0xdeadbeef1234)
		read := func(addr uint64, n int) ([]byte, bool) {
			if b, ok := mem[addr]; ok && n <= len(b) {
				return b[:n], true
			}
			return nil, false
		}
		// PC inside the function body, after the prologue.
		bodyPC := entry + 0x20
		if len(pcs) > 0 && pcs[0] >= entry {
			bodyPC = pcs[0]
		}
		for _, pc := range pcs {
			t.Logf("line9 pc=%x offset=%x", pc, pc-entry)
		}
		begin, end, okr := sym.FunctionRangeForRVA(entry - sym.ImageBase)
		t.Logf("compute entry=%x range=%x..%x ok=%v rva=%x body=%x", entry, begin, end, okr, bodyPC-sym.ImageBase, bodyPC)
		if fn := sym.functionAtLocked(bodyPC - sym.ImageBase); fn != nil {
			if ui, uok := sym.parseUnwindInfoLocked(fn.info, 0); uok {
				blob, _ := sym.peReadRVA(ui.infoRVA, ui.codesEnd)
				t.Logf("unwind prolog=%d flags=%d count=%d frameReg=%d frameOff=%d info=%x codes=% x", ui.prologSize, ui.flags, ui.count, ui.frameReg, ui.frameOffset, ui.infoRVA, blob)
			}
		}
		ret, callerRSP, callerRBP, cfa, ok := sym.UnwindX64RVA(bodyPC-sym.ImageBase, 0x10f0, 0x1100, read)
		require.True(t, ok)
		require.Equal(t, uint64(0xdeadbeef1234), ret)
		require.Equal(t, uint64(0x1110), callerRSP)
		require.Equal(t, uint64(0x2200), callerRBP)
		require.Equal(t, uint64(0x1110), cfa)
	}

	// Heuristic stack-scan validation accepts a call-return site and rejects
	// non-call addresses.
	if len(sym.textData) > 64 {
		foundCall := false
		for i := 16; i+5 < len(sym.textData) && i < 4096; i++ {
			if sym.textData[i] == 0xE8 {
				cand := sym.textRVA + uint64(i) + 5
				if sym.ValidReturnAddress(cand) {
					foundCall = true
					require.False(t, sym.ValidReturnAddress(sym.textRVA+1))
					break
				}
			}
		}
		require.True(t, foundCall, "expected at least one call return address in .text")
	}

	// PE export parsing resolves exported functions in stripped DLLs.
	if runtime.GOOS == "windows" {
		sysRoot := os.Getenv("SystemRoot")
		if sysRoot == "" {
			sysRoot = os.Getenv("WINDIR")
		}
		kernel32 := filepath.Join(sysRoot, "System32", "kernel32.dll")
		if _, err := os.Stat(kernel32); err == nil {
			ksym, kerr := OpenBinarySymbolizer(kernel32)
			if kerr == nil {
				defer ksym.Close()
				require.True(t, ksym.HasExports())
				if addr, ok := ksym.SymbolAddress("CreateFileW"); ok {
					frame, rok := ksym.ResolveVA(addr)
					require.True(t, rok)
					require.Equal(t, "export", frame.Source)
					require.Contains(t, frame.Func, "CreateFileW")
				}
			}
		}
	}

	// DWARF variables must be indexed for functions with -N -l.
	entry, ok := sym.FunctionEntry("main.compute")
	require.True(t, ok)
	regs := func(reg int) (uint64, bool) { return 0, false }
	read := func(addr uint64, n int) ([]byte, bool) { return make([]byte, n), true }
	fv := sym.FrameVariables(entry+0x20, 0x2000, regs, read)
	require.NotNil(t, fv)
	require.NotEmpty(t, fv.sub.vars, "DWARF variable DIEs should be collected")
	var names []string
	for _, v := range fv.sub.vars {
		names = append(names, v.name)
	}
	require.Contains(t, names, "total")
	require.Contains(t, names, "i")
	require.Contains(t, names, "n")
}
