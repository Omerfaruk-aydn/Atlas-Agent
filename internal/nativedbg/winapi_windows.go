//go:build windows && amd64

package nativedbg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	createDebugOnlyThisProcess = 0x00000002
	createNewProcessGroup      = 0x00000200

	threadAllAccess  = 0x001F03FF
	processAllAccess = 0x001F0FFF
	processQueryInfo = 0x1000

	contextAMD64 = 0x00100000
	contextAll   = contextAMD64 | 0x1F // CONTROL|INTEGER|SEGMENTS|FLOATING_POINT|DEBUG

	dbgContinue            = 0x00010002
	dbgExceptionNotHandled = 0x80010001

	exceptionBreakpoint  = 0x80000003
	exceptionSingleStep  = 0x80000004
	singleStepFlag       = 0x100
	resumeFlag           = 0x10000
	errorSemTimeout      = 121
	debugOnlyThisProcess = createDebugOnlyThisProcess
)

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procWaitForDebugEvent     = kernel32.NewProc("WaitForDebugEvent")
	procContinueDebugEvent    = kernel32.NewProc("ContinueDebugEvent")
	procReadProcessMemory     = kernel32.NewProc("ReadProcessMemory")
	procWriteProcessMemory    = kernel32.NewProc("WriteProcessMemory")
	procFlushInstructionCache = kernel32.NewProc("FlushInstructionCache")
	procGetThreadContext      = kernel32.NewProc("GetThreadContext")
	procSetThreadContext      = kernel32.NewProc("SetThreadContext")
	procOpenProcess           = kernel32.NewProc("OpenProcess")
	procOpenThread            = kernel32.NewProc("OpenThread")
	procCloseHandle           = kernel32.NewProc("CloseHandle")
	procTerminateProcess      = kernel32.NewProc("TerminateProcess")
	procDebugActiveProcess    = kernel32.NewProc("DebugActiveProcess")
	procDebugActiveStop       = kernel32.NewProc("DebugActiveProcessStop")
	procDebugSetKillOnExit    = kernel32.NewProc("DebugSetProcessKillOnExit")
	procDebugBreakProcess     = kernel32.NewProc("DebugBreakProcess")
	procQueryFullImageName    = kernel32.NewProc("QueryFullProcessImageNameW")
	procIsWow64Process        = kernel32.NewProc("IsWow64Process")
	procModule32FirstW        = kernel32.NewProc("Module32FirstW")
	procModule32NextW         = kernel32.NewProc("Module32NextW")
)

type moduleEntry32W struct {
	Size         uint32
	ModuleID     uint32
	ProcessID    uint32
	GlobalUsage  uint32
	ProcessUsage uint32
	Base         uintptr
	BaseSize     uint32
	Module       uintptr
	ModuleName   [256]uint16
	ExePath      [260]uint16
}

func listProcessModules(pid uint32) ([]nativeModule, error) {
	snap, err := syscall.CreateToolhelp32Snapshot(0x08|0x10, pid)
	if err != nil {
		snap, err = syscall.CreateToolhelp32Snapshot(0x08, pid)
		if err != nil {
			return nil, err
		}
	}
	defer syscall.CloseHandle(snap)
	var entry moduleEntry32W
	entry.Size = uint32(unsafe.Sizeof(entry))
	r1, _, e := procModule32FirstW.Call(uintptr(snap), uintptr(unsafe.Pointer(&entry)))
	runtime.KeepAlive(&entry)
	if r1 == 0 {
		return nil, lastErr(e)
	}
	var out []nativeModule
	for {
		path := syscall.UTF16ToString(entry.ExePath[:])
		if path == "" {
			path = syscall.UTF16ToString(entry.ModuleName[:])
		}
		out = append(out, nativeModule{
			base: uint64(entry.Base),
			size: uint64(entry.BaseSize),
			path: path,
		})
		entry.Size = uint32(unsafe.Sizeof(entry))
		r1, _, _ = procModule32NextW.Call(uintptr(snap), uintptr(unsafe.Pointer(&entry)))
		runtime.KeepAlive(&entry)
		if r1 == 0 {
			break
		}
	}
	return out, nil
}

// debugEvent mirrors the Windows x64 DEBUG_EVENT layout (176 bytes).
type debugEvent struct {
	Code uint32
	Pid  uint32
	Tid  uint32
	_    uint32
	U    [160]byte
}

func (e *debugEvent) exceptionCode() uint32 { return binary.LittleEndian.Uint32(e.U[0:4]) }
func (e *debugEvent) exceptionAddr() uint64 { return binary.LittleEndian.Uint64(e.U[16:24]) }
func (e *debugEvent) exceptionParams() []uint64 {
	n := binary.LittleEndian.Uint32(e.U[24:28])
	if n > 15 {
		n = 15
	}
	out := make([]uint64, 0, n)
	for i := uint32(0); i < n; i++ {
		off := 32 + int(i)*8
		out = append(out, binary.LittleEndian.Uint64(e.U[off:off+8]))
	}
	return out
}
func (e *debugEvent) firstChance() bool { return binary.LittleEndian.Uint32(e.U[152:156]) != 0 }

func (e *debugEvent) createProcess() (file, process, thread, base uint64) {
	return binary.LittleEndian.Uint64(e.U[0:8]),
		binary.LittleEndian.Uint64(e.U[8:16]),
		binary.LittleEndian.Uint64(e.U[16:24]),
		binary.LittleEndian.Uint64(e.U[24:32])
}

func (e *debugEvent) createThread() (thread uint64) {
	return binary.LittleEndian.Uint64(e.U[0:8])
}

func (e *debugEvent) loadDLL() (file, base uint64) {
	return binary.LittleEndian.Uint64(e.U[0:8]), binary.LittleEndian.Uint64(e.U[8:16])
}
func (e *debugEvent) exitProcessCode() uint32 { return binary.LittleEndian.Uint32(e.U[0:4]) }
func (e *debugEvent) outputDebugString() (addr uint64, unicode bool, length int) {
	return binary.LittleEndian.Uint64(e.U[0:8]), binary.LittleEndian.Uint16(e.U[8:10]) != 0, int(binary.LittleEndian.Uint16(e.U[10:12]))
}

func lastErr(err error) error {
	if err == nil || err == syscall.Errno(0) {
		return errors.New("windows api call failed")
	}
	return err
}

func waitForDebugEvent(ev *debugEvent, timeoutMS uint32) (bool, error) {
	r1, _, err := procWaitForDebugEvent.Call(uintptr(unsafe.Pointer(ev)), uintptr(timeoutMS))
	if r1 == 0 {
		if errno, ok := err.(syscall.Errno); ok && errno == errorSemTimeout {
			return false, nil
		}
		return false, lastErr(err)
	}
	return true, nil
}

func continueDebugEvent(pid, tid uint32, status uint32) error {
	r1, _, err := procContinueDebugEvent.Call(uintptr(pid), uintptr(tid), uintptr(status))
	if r1 == 0 {
		return lastErr(err)
	}
	return nil
}

func readProcessMemory(handle uintptr, addr uint64, size int) ([]byte, error) {
	if size <= 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	var n uintptr
	r1, _, err := procReadProcessMemory.Call(handle, uintptr(addr), uintptr(unsafe.Pointer(&buf[0])), uintptr(size), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(buf)
	if r1 == 0 {
		return nil, lastErr(err)
	}
	return buf[:n], nil
}

func writeProcessMemory(handle uintptr, addr uint64, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	var n uintptr
	r1, _, err := procWriteProcessMemory.Call(handle, uintptr(addr), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(data)
	if r1 == 0 {
		return lastErr(err)
	}
	if int(n) != len(data) {
		return fmt.Errorf("wrote %d of %d bytes at 0x%x", n, len(data), addr)
	}
	return nil
}

func flushInstructionCache(handle uintptr, addr uint64, size uintptr) {
	_, _, _ = procFlushInstructionCache.Call(handle, uintptr(addr), size)
}

// winContext owns a 16-byte aligned CONTEXT buffer for Get/SetThreadContext.
type winContext struct {
	raw []byte
	ptr uintptr
}

func newWinContext() *winContext {
	raw := make([]byte, 1232+32)
	base := uintptr(unsafe.Pointer(&raw[0]))
	aligned := (base + 15) &^ uintptr(15)
	return &winContext{raw: raw, ptr: aligned}
}

func (c *winContext) data() []byte {
	off := int(c.ptr - uintptr(unsafe.Pointer(&c.raw[0])))
	return c.raw[off : off+1232]
}

func (c *winContext) prepare() {
	d := c.data()
	for i := range d[48:52] {
		d[48+i] = 0
	}
	binary.LittleEndian.PutUint32(d[48:52], contextAll)
}

func (c *winContext) getThreadContext(thread uintptr) error {
	c.prepare()
	r1, _, err := procGetThreadContext.Call(thread, c.ptr)
	if r1 == 0 {
		return lastErr(err)
	}
	return nil
}

func (c *winContext) setThreadContext(thread uintptr) error {
	binary.LittleEndian.PutUint32(c.data()[48:52], contextAll)
	r1, _, err := procSetThreadContext.Call(thread, c.ptr)
	if r1 == 0 {
		return lastErr(err)
	}
	return nil
}

func (c *winContext) u64(off int) uint64 {
	return binary.LittleEndian.Uint64(c.data()[off : off+8])
}

func (c *winContext) setU64(off int, v uint64) {
	binary.LittleEndian.PutUint64(c.data()[off:off+8], v)
}

func (c *winContext) eflags() uint32 {
	return binary.LittleEndian.Uint32(c.data()[68:72])
}

func (c *winContext) setEflags(v uint32) {
	binary.LittleEndian.PutUint32(c.data()[68:72], v)
}

// Register offsets in the AMD64 CONTEXT.
const (
	ctxRax = 120
	ctxRcx = 128
	ctxRdx = 136
	ctxRbx = 144
	ctxRsp = 152
	ctxRbp = 160
	ctxRsi = 168
	ctxRdi = 176
	ctxR8  = 184
	ctxR9  = 192
	ctxR10 = 200
	ctxR11 = 208
	ctxR12 = 216
	ctxR13 = 224
	ctxR14 = 232
	ctxR15 = 240
	ctxRip = 248
)

func openProcess(pid uint32, access uint32) (uintptr, error) {
	r1, _, err := procOpenProcess.Call(uintptr(access), 0, uintptr(pid))
	if r1 == 0 {
		return 0, lastErr(err)
	}
	return r1, nil
}

func openThread(tid uint32, access uint32) (uintptr, error) {
	r1, _, err := procOpenThread.Call(uintptr(access), 0, uintptr(tid))
	if r1 == 0 {
		return 0, lastErr(err)
	}
	return r1, nil
}

func closeHandle(h uintptr) {
	if h != 0 {
		_, _, _ = procCloseHandle.Call(h)
	}
}

func terminateProcess(h uintptr, code uint32) error {
	r1, _, err := procTerminateProcess.Call(h, uintptr(code))
	if r1 == 0 {
		return lastErr(err)
	}
	return nil
}

func debugActiveProcess(pid uint32) error {
	r1, _, err := procDebugActiveProcess.Call(uintptr(pid))
	if r1 == 0 {
		return lastErr(err)
	}
	return nil
}

func debugActiveProcessStop(pid uint32) error {
	r1, _, err := procDebugActiveStop.Call(uintptr(pid))
	if r1 == 0 {
		return lastErr(err)
	}
	return nil
}

func debugSetKillOnExit(kill bool) {
	v := uintptr(0)
	if kill {
		v = 1
	}
	_, _, _ = procDebugSetKillOnExit.Call(v)
}

func debugBreakProcess(handle uintptr) error {
	r1, _, err := procDebugBreakProcess.Call(handle)
	if r1 == 0 {
		return lastErr(err)
	}
	return nil
}

func nativeProcessImage(pid int) (string, error) {
	h, err := openProcess(uint32(pid), processQueryInfo)
	if err != nil {
		return "", err
	}
	defer closeHandle(h)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r1, _, e := procQueryFullImageName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	runtime.KeepAlive(buf)
	if r1 == 0 {
		return "", lastErr(e)
	}
	return syscall.UTF16ToString(buf[:size]), nil
}

func isWow64(handle uintptr) bool {
	var wow int32
	r1, _, _ := procIsWow64Process.Call(handle, uintptr(unsafe.Pointer(&wow)))
	return r1 != 0 && wow != 0
}

func decodeUTF16(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, binary.LittleEndian.Uint16(b[i:i+2]))
	}
	return string(utf16.Decode(u))
}
