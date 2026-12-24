//go:build windows && amd64

package nativedbg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/binsym"
)

var (
	procVirtualAllocEx      = kernel32.NewProc("VirtualAllocEx")
	procVirtualFreeEx       = kernel32.NewProc("VirtualFreeEx")
	procCreateRemoteThread  = kernel32.NewProc("CreateRemoteThread")
	procWaitForSingleObject = kernel32.NewProc("WaitForSingleObject")
	procGetExitCodeThread   = kernel32.NewProc("GetExitCodeThread")
)

const (
	memCommit            = 0x1000
	memReserve           = 0x2000
	pageExecuteReadWrite = 0x40
	memRelease           = 0x8000
	waitObject0          = 0
	waitTimeout          = 0x102
)

func pythonAttachSupported() bool { return true }

func injectPythonAttach(pid int, tempDir, host string, port int) error {
	h, err := openProcess(uint32(pid), processAllAccess)
	if err != nil {
		return fmt.Errorf("opening process %d: %w", pid, err)
	}
	defer closeHandle(h)
	mods, err := listProcessModules(uint32(pid))
	if err != nil {
		return fmt.Errorf("listing modules: %w", err)
	}
	var pyMod *nativeModule
	for i := range mods {
		base := strings.ToLower(filepath.Base(mods[i].path))
		if strings.HasPrefix(base, "python") && strings.HasSuffix(base, ".dll") && base != "python3.dll" && !strings.HasPrefix(base, "pythonw") {
			pyMod = &mods[i]
			break
		}
	}
	if pyMod == nil {
		for i := range mods {
			base := strings.ToLower(filepath.Base(mods[i].path))
			if base == "python3.dll" {
				pyMod = &mods[i]
				break
			}
		}
	}
	if pyMod == nil {
		return errors.New("no Python runtime DLL (python3*.dll) found in the target process")
	}
	sym, err := binsym.OpenBinarySymbolizer(pyMod.path)
	if err != nil {
		return fmt.Errorf("reading Python runtime exports from %s: %w", pyMod.path, err)
	}
	defer sym.Close()
	resolve := func(name string) (uint64, error) {
		addr, ok := sym.SymbolAddress(name)
		if !ok {
			return 0, fmt.Errorf("Python runtime export %s not found", name)
		}
		if addr >= sym.ImageBase {
			return pyMod.base + (addr - sym.ImageBase), nil
		}
		return pyMod.base + addr, nil
	}
	ensureAddr, err := resolve("PyGILState_Ensure")
	if err != nil {
		return err
	}
	releaseAddr, err := resolve("PyGILState_Release")
	if err != nil {
		return err
	}
	runAddr, err := resolve("PyRun_SimpleString")
	if err != nil {
		if runFlags, ferr := resolve("PyRun_SimpleStringFlags"); ferr == nil {
			// PyRun_SimpleStringFlags(code, NULL) has the same calling
			// convention plus a NULL flags pointer in RDX.
			runAddr = runFlags
		} else {
			return err
		}
	}
	logPath := filepath.Join(tempDir, "attach_error.log")
	script := fmt.Sprintf(
		"import sys, traceback\r\n"+
			"try:\r\n"+
			"    sys.path.insert(0, %s)\r\n"+
			"    import atlas_pyagent\r\n"+
			"    atlas_pyagent.prepare_attach(%s, %d)\r\n"+
			"except BaseException:\r\n"+
			"    open(%s, 'w').write(traceback.format_exc())\r\n",
		pyStringLiteral(tempDir), pyStringLiteral(host), port, pyStringLiteral(logPath),
	)
	code := append([]byte(script), 0)
	const headerAlign = 16
	codeSize := (len(code) + headerAlign - 1) &^ (headerAlign - 1)
	// Use a non-zero placeholder so the pre-allocated size includes the
	// mov rcx, imm64 instruction whose immediate is patched below.
	shell := buildInjectShellcode(ensureAddr, runAddr, releaseAddr, 1)
	total := codeSize + len(shell)
	remote, err := virtualAllocEx(h, total)
	if err != nil {
		return fmt.Errorf("allocating remote memory: %w", err)
	}
	codeAddr := remote
	shellAddr := remote + uint64(codeSize)
	shell = buildInjectShellcode(ensureAddr, runAddr, releaseAddr, codeAddr)
	payload := make([]byte, total)
	copy(payload, code)
	copy(payload[codeSize:], shell)
	if err := writeProcessMemory(h, remote, payload); err != nil {
		_, _, _ = procVirtualFreeEx.Call(h, uintptr(remote), 0, memRelease)
		return fmt.Errorf("writing remote bootstrap: %w", err)
	}
	tid, err := createRemoteThread(h, shellAddr)
	if err != nil {
		_, _, _ = procVirtualFreeEx.Call(h, uintptr(remote), 0, memRelease)
		return fmt.Errorf("creating remote thread: %w", err)
	}
	defer closeHandle(tid)
	r1, _, werr := procWaitForSingleObject.Call(tid, 15000)
	if r1 == waitTimeout {
		// The remote thread may still be touching the bootstrap memory.
		return errors.New("timed out waiting for Python bootstrap injection (the GIL may be held indefinitely)")
	}
	if r1 != waitObject0 {
		_, _, _ = procVirtualFreeEx.Call(h, uintptr(remote), 0, memRelease)
		return fmt.Errorf("waiting for remote thread: %w", lastErr(werr))
	}
	var exitCode uint32
	r1, _, cerr := procGetExitCodeThread.Call(tid, uintptr(unsafe.Pointer(&exitCode)))
	if r1 == 0 {
		_, _, _ = procVirtualFreeEx.Call(h, uintptr(remote), 0, memRelease)
		return fmt.Errorf("reading remote thread exit code: %w", lastErr(cerr))
	}
	_, _, _ = procVirtualFreeEx.Call(h, uintptr(remote), 0, memRelease)
	if exitCode != 0 {
		if detail := readAttachErrorLog(tempDir); detail != "" {
			return fmt.Errorf("remote Python bootstrap exited with code %d: %s", exitCode, detail)
		}
		return fmt.Errorf("remote Python bootstrap exited with code %d", exitCode)
	}
	return nil
}

func readAttachErrorLog(tempDir string) string {
	b, err := os.ReadFile(filepath.Join(tempDir, "attach_error.log"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func virtualAllocEx(h uintptr, size int) (uint64, error) {
	r1, _, err := procVirtualAllocEx.Call(h, 0, uintptr(size), memCommit|memReserve, pageExecuteReadWrite)
	if r1 == 0 {
		return 0, lastErr(err)
	}
	return uint64(r1), nil
}

func createRemoteThread(h uintptr, start uint64) (uintptr, error) {
	var tid uint32
	r1, _, err := procCreateRemoteThread.Call(h, 0, 0, uintptr(start), 0, 0, uintptr(unsafe.Pointer(&tid)))
	if r1 == 0 {
		return 0, lastErr(err)
	}
	return r1, nil
}

// buildInjectShellcode builds x64 code that calls
// PyGILState_Ensure -> PyRun_SimpleString(codeAddr) -> PyGILState_Release.
func buildInjectShellcode(ensureAddr, runAddr, releaseAddr, codeAddr uint64) []byte {
	var b []byte
	b = append(b, 0x55)                   // push rbp
	b = append(b, 0x48, 0x89, 0xE5)       // mov rbp, rsp
	b = append(b, 0x48, 0x83, 0xE4, 0xF0) // and rsp, -16
	b = append(b, 0x48, 0x83, 0xEC, 0x30) // sub rsp, 0x30 (shadow + slot)
	b = appendMovImm64(b, 0xB8, ensureAddr)
	b = append(b, 0xFF, 0xD0)                   // call rax
	b = append(b, 0x48, 0x89, 0x44, 0x24, 0x20) // mov [rsp+0x20], rax
	if codeAddr != 0 {
		b = appendMovImm64(b, 0xB9, codeAddr) // mov rcx, imm64
	}
	b = append(b, 0x31, 0xD2) // xor edx, edx (NULL compiler flags)
	b = appendMovImm64(b, 0xB8, runAddr)
	b = append(b, 0xFF, 0xD0)                   // call rax
	b = append(b, 0x48, 0x8B, 0x4C, 0x24, 0x20) // mov rcx, [rsp+0x20]
	b = appendMovImm64(b, 0xB8, releaseAddr)
	b = append(b, 0xFF, 0xD0)       // call rax
	b = append(b, 0x31, 0xC0)       // xor eax, eax
	b = append(b, 0x48, 0x89, 0xEC) // mov rsp, rbp
	b = append(b, 0x5D)             // pop rbp
	b = append(b, 0xC3)             // ret
	return b
}

func appendMovImm64(dst []byte, opcode byte, value uint64) []byte {
	dst = append(dst, 0x48, opcode)
	var raw [8]byte
	binary.LittleEndian.PutUint64(raw[:], value)
	return append(dst, raw[:]...)
}
