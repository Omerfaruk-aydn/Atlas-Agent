package debugops

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf16"
)

// MinidumpModule is one loaded module listed in a crash dump.
type MinidumpModule struct {
	Base       string `json:"base"`
	Size       uint64 `json:"size"`
	Name       string `json:"name"`
	SymbolFile string `json:"symbol_file,omitempty"`
	HasSymbols bool   `json:"has_symbols,omitempty"`
	Symbolized int    `json:"symbolized,omitempty"`
}

// MinidumpThread summarizes one thread in a crash dump.
type MinidumpThread struct {
	ID         uint32 `json:"id"`
	Crashed    bool   `json:"crashed,omitempty"`
	StackStart string `json:"stack_start,omitempty"`
	StackSize  int    `json:"stack_size,omitempty"`
	Frames     int    `json:"frames"`
}

// MinidumpResult is the natively parsed view of a minidump crash report.
type MinidumpResult struct {
	File           string           `json:"file"`
	Arch           string           `json:"arch"`
	OS             string           `json:"os,omitempty"`
	Exception      string           `json:"exception,omitempty"`
	ExceptionCode  string           `json:"exception_code,omitempty"`
	Message        string           `json:"message,omitempty"`
	CrashThread    uint32           `json:"crash_thread"`
	FaultAddress   string           `json:"fault_address,omitempty"`
	Modules        []MinidumpModule `json:"modules,omitempty"`
	Threads        []MinidumpThread `json:"threads,omitempty"`
	Frames         []ResolvedFrame  `json:"frames,omitempty"`
	Unresolved     []ResolvedFrame  `json:"unresolved_frames,omitempty"`
	Trace          string           `json:"trace"`
	Symbolized     int              `json:"symbolized"`
	TotalFrames    int              `json:"total_frames"`
	Summary        string           `json:"summary"`
	UnwindStrategy string           `json:"unwind_strategy,omitempty"`
}

const maxMinidumpBytes = 64 << 20

type mdMemory struct {
	start uint64
	data  []byte
}

type mdModuleRaw struct {
	base uint64
	size uint64
	name string
}

type mdContext struct {
	pc, sp, fp, lr uint64
	regs           map[int]uint64 // DWARF register numbers
	ok             bool
}

type mdThreadRaw struct {
	id         uint32
	stackStart uint64
	stackData  []byte
	ctx        mdContext
}

type mdExceptionRaw struct {
	code       uint32
	address    uint64
	numParams  uint32
	params     []uint64
	threadID   uint32
	ctx        mdContext
	threadCtx  bool
	hasContent bool
}

type mdDump struct {
	data     []byte
	arch     uint16
	platform uint32
	modules  []mdModuleRaw
	threads  []mdThreadRaw
	exc      mdExceptionRaw
	memory   []mdMemory
}

// ParseMinidump reads and resolves a Windows/Breakpad minidump entirely with
// Atlas's native parser and symbolizer.
func (s *Service) ParseMinidump(path string, searchDirs []string) (*MinidumpResult, *AnalysisResult, error) {
	info, statErr := os.Stat(path)
	if statErr != nil {
		return nil, nil, fmt.Errorf("reading minidump: %w", statErr)
	}
	if info.Size() > maxMinidumpBytes {
		return nil, nil, fmt.Errorf("minidump is larger than %d MiB", maxMinidumpBytes>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("reading minidump: %w", err)
	}
	if len(data) > maxMinidumpBytes {
		return nil, nil, fmt.Errorf("minidump is larger than %d MiB", maxMinidumpBytes>>20)
	}
	dump, err := parseMinidumpBytes(data)
	if err != nil {
		return nil, nil, err
	}
	root := s.Root()
	return resolveMinidump(root, path, dump, searchDirs)
}

func parseMinidumpBytes(data []byte) (*mdDump, error) {
	if len(data) < 32 {
		return nil, errors.New("minidump too small for header")
	}
	if string(data[0:4]) != "MDMP" {
		return nil, errors.New("not a minidump (missing MDMP signature)")
	}
	numStreams := binary.LittleEndian.Uint32(data[8:12])
	dirRVA := binary.LittleEndian.Uint32(data[12:16])
	if numStreams == 0 || numStreams > 256 {
		return nil, fmt.Errorf("invalid minidump stream count %d", numStreams)
	}
	dirStart := uint64(dirRVA)
	dirEnd := dirStart + uint64(numStreams)*12
	if dirEnd > uint64(len(data)) || dirStart > dirEnd {
		return nil, errors.New("minidump stream directory is out of bounds")
	}
	d := &mdDump{data: data}
	streams := map[uint32][]byte{}
	for i := uint32(0); i < numStreams; i++ {
		off := dirStart + uint64(i)*12
		typ := binary.LittleEndian.Uint32(data[off : off+4])
		size := binary.LittleEndian.Uint32(data[off+4 : off+8])
		rva := binary.LittleEndian.Uint32(data[off+8 : off+12])
		blob, ok := d.slice(rva, size)
		if !ok {
			continue
		}
		// Keep the first occurrence of each stream type.
		if _, exists := streams[typ]; !exists {
			streams[typ] = blob
		}
	}
	if blob := streams[7]; blob != nil {
		d.parseSystemInfo(blob)
	}
	if blob := streams[4]; blob != nil {
		d.parseModules(blob)
	}
	if blob := streams[3]; blob != nil {
		d.parseThreads(blob)
	}
	if blob := streams[2]; blob != nil {
		d.parseMemoryList(blob)
	}
	if blob := streams[9]; blob != nil {
		d.parseMemory64List(blob)
	}
	if blob := streams[6]; blob != nil {
		d.parseException(blob)
	}
	return d, nil
}

func (d *mdDump) slice(rva, size uint32) ([]byte, bool) {
	start := uint64(rva)
	end := start + uint64(size)
	if end < start || end > uint64(len(d.data)) {
		return nil, false
	}
	return d.data[start:end], true
}

func (d *mdDump) parseSystemInfo(b []byte) {
	if len(b) < 32 {
		return
	}
	d.arch = binary.LittleEndian.Uint16(b[0:2])
	// MINIDUMP_SYSTEM_INFO has MajorVersion at offset 8 and PlatformId at 20.
	d.platform = binary.LittleEndian.Uint32(b[20:24])
}

func (d *mdDump) parseModules(b []byte) {
	if len(b) < 4 {
		return
	}
	n := binary.LittleEndian.Uint32(b[0:4])
	if n > 4096 {
		n = 4096
	}
	for i := uint32(0); i < n; i++ {
		off := 4 + uint64(i)*108
		if off+108 > uint64(len(b)) {
			break
		}
		rec := b[off : off+108]
		base := binary.LittleEndian.Uint64(rec[0:8])
		size := binary.LittleEndian.Uint32(rec[8:12])
		nameRVA := binary.LittleEndian.Uint32(rec[20:24])
		name := d.readMinidumpString(nameRVA)
		d.modules = append(d.modules, mdModuleRaw{base: base, size: uint64(size), name: name})
	}
	sort.Slice(d.modules, func(i, j int) bool { return d.modules[i].base < d.modules[j].base })
}

func (d *mdDump) parseThreads(b []byte) {
	if len(b) < 4 {
		return
	}
	n := binary.LittleEndian.Uint32(b[0:4])
	if n > 2048 {
		n = 2048
	}
	for i := uint32(0); i < n; i++ {
		off := 4 + uint64(i)*48
		if off+48 > uint64(len(b)) {
			break
		}
		rec := b[off : off+48]
		t := mdThreadRaw{
			id:         binary.LittleEndian.Uint32(rec[0:4]),
			stackStart: binary.LittleEndian.Uint64(rec[24:32]),
		}
		stackSize := binary.LittleEndian.Uint32(rec[32:36])
		stackRVA := binary.LittleEndian.Uint32(rec[36:40])
		if stackData, ok := d.slice(stackRVA, stackSize); ok {
			t.stackData = stackData
		}
		ctxSize := binary.LittleEndian.Uint32(rec[40:44])
		ctxRVA := binary.LittleEndian.Uint32(rec[44:48])
		if ctx, ok := d.slice(ctxRVA, ctxSize); ok {
			t.ctx = parseMinidumpContext(d.arch, ctx)
		}
		if len(t.stackData) > 0 {
			d.memory = append(d.memory, mdMemory{start: t.stackStart, data: t.stackData})
		}
		d.threads = append(d.threads, t)
	}
}

func (d *mdDump) parseMemoryList(b []byte) {
	if len(b) < 4 {
		return
	}
	n := binary.LittleEndian.Uint32(b[0:4])
	if n > 4096 {
		n = 4096
	}
	for i := uint32(0); i < n; i++ {
		off := 4 + uint64(i)*16
		if off+16 > uint64(len(b)) {
			break
		}
		rec := b[off : off+16]
		start := binary.LittleEndian.Uint64(rec[0:8])
		size := binary.LittleEndian.Uint32(rec[8:12])
		rva := binary.LittleEndian.Uint32(rec[12:16])
		if blob, ok := d.slice(rva, size); ok && len(blob) > 0 {
			d.memory = append(d.memory, mdMemory{start: start, data: blob})
		}
	}
}

func (d *mdDump) parseMemory64List(b []byte) {
	if len(b) < 16 {
		return
	}
	n := binary.LittleEndian.Uint64(b[0:8])
	baseRVA := binary.LittleEndian.Uint64(b[8:16])
	if n > 4096 {
		n = 4096
	}
	descStart := uint64(16)
	if descStart+n*16 > uint64(len(b)) {
		n = (uint64(len(b)) - descStart) / 16
	}
	cursor := baseRVA
	for i := uint64(0); i < n; i++ {
		off := descStart + i*16
		rec := b[off : off+16]
		start := binary.LittleEndian.Uint64(rec[0:8])
		size := binary.LittleEndian.Uint64(rec[8:16])
		if cursor+size > uint64(len(d.data)) || cursor+size < cursor {
			break
		}
		if size > 0 {
			d.memory = append(d.memory, mdMemory{start: start, data: d.data[cursor : cursor+size]})
		}
		cursor += size
	}
}

func (d *mdDump) parseException(b []byte) {
	if len(b) < 168 {
		return
	}
	d.exc.hasContent = true
	d.exc.threadID = binary.LittleEndian.Uint32(b[0:4])
	d.exc.code = binary.LittleEndian.Uint32(b[8:12])
	d.exc.address = binary.LittleEndian.Uint64(b[24:32])
	d.exc.numParams = binary.LittleEndian.Uint32(b[32:36])
	n := d.exc.numParams
	if n > 15 {
		n = 15
	}
	for i := uint32(0); i < n; i++ {
		off := 40 + uint64(i)*8
		d.exc.params = append(d.exc.params, binary.LittleEndian.Uint64(b[off:off+8]))
	}
	ctxSize := binary.LittleEndian.Uint32(b[160:164])
	ctxRVA := binary.LittleEndian.Uint32(b[164:168])
	if ctxBlob, ok := d.slice(ctxRVA, ctxSize); ok {
		d.exc.ctx = parseMinidumpContext(d.arch, ctxBlob)
		d.exc.threadCtx = d.exc.ctx.ok
	}
}

func parseMinidumpContext(arch uint16, b []byte) mdContext {
	switch arch {
	case 9: // AMD64 (Windows CONTEXT and Breakpad MDRawContextAMD64 share layout)
		if len(b) >= 256 {
			regs := map[int]uint64{
				0:  binary.LittleEndian.Uint64(b[120:128]), // RAX
				2:  binary.LittleEndian.Uint64(b[128:136]), // RCX
				1:  binary.LittleEndian.Uint64(b[136:144]), // RDX
				3:  binary.LittleEndian.Uint64(b[144:152]), // RBX
				7:  binary.LittleEndian.Uint64(b[152:160]), // RSP
				6:  binary.LittleEndian.Uint64(b[160:168]), // RBP
				4:  binary.LittleEndian.Uint64(b[168:176]), // RSI
				5:  binary.LittleEndian.Uint64(b[176:184]), // RDI
				8:  binary.LittleEndian.Uint64(b[184:192]),
				9:  binary.LittleEndian.Uint64(b[192:200]),
				10: binary.LittleEndian.Uint64(b[200:208]),
				11: binary.LittleEndian.Uint64(b[208:216]),
				12: binary.LittleEndian.Uint64(b[216:224]),
				13: binary.LittleEndian.Uint64(b[224:232]),
				14: binary.LittleEndian.Uint64(b[232:240]),
				15: binary.LittleEndian.Uint64(b[240:248]),
				16: binary.LittleEndian.Uint64(b[248:256]), // RIP
			}
			return mdContext{
				sp: regs[7], fp: regs[6], pc: regs[16], regs: regs, ok: true,
			}
		}
	case 0: // x86
		if len(b) >= 200 {
			return mdContext{
				fp: uint64(binary.LittleEndian.Uint32(b[180:184])),
				pc: uint64(binary.LittleEndian.Uint32(b[184:188])),
				sp: uint64(binary.LittleEndian.Uint32(b[196:200])),
				ok: true,
			}
		}
	case 12, 0x8003: // ARM64 (Breakpad MDRawContextARM64/x64 old layout)
		if len(b) >= 272 {
			regs := make(map[int]uint64, 33)
			for i := 0; i < 33; i++ {
				regs[i] = binary.LittleEndian.Uint64(b[8+i*8 : 16+i*8])
			}
			return mdContext{
				fp:   regs[29],
				lr:   regs[30],
				sp:   regs[31],
				pc:   regs[32],
				regs: regs,
				ok:   true,
			}
		}
	}
	return mdContext{}
}

func (d *mdDump) readMinidumpString(rva uint32) string {
	if rva == 0 {
		return ""
	}
	raw, ok := d.slice(rva, 4)
	if !ok {
		return ""
	}
	byteLen := binary.LittleEndian.Uint32(raw[0:4])
	if byteLen == 0 || byteLen > 32<<10 || byteLen%2 != 0 {
		return ""
	}
	blob, ok := d.slice(rva+4, byteLen)
	if !ok {
		return ""
	}
	u16 := make([]uint16, 0, byteLen/2)
	for i := 0; i+1 < len(blob); i += 2 {
		u16 = append(u16, binary.LittleEndian.Uint16(blob[i:i+2]))
	}
	s := string(utf16.Decode(u16))
	s = strings.TrimRight(s, "\x00")
	return s
}

func archName(arch uint16) string {
	switch arch {
	case 0:
		return "x86"
	case 9:
		return "amd64"
	case 5:
		return "arm"
	case 12, 0x8003:
		return "arm64"
	default:
		return fmt.Sprintf("arch-0x%x", arch)
	}
}

func dumpOSName(platform uint32) string {
	switch platform {
	case 2:
		return "windows"
	case 0x8201, 0x8101, 0x8102, 0x8202, 0x8203:
		return "linux"
	default:
		if platform == 0 {
			return ""
		}
		return fmt.Sprintf("platform-0x%x", platform)
	}
}

func (d *mdDump) memoryAt(addr uint64, size int) ([]byte, bool) {
	if size <= 0 {
		return nil, false
	}
	end := addr + uint64(size)
	if end < addr {
		return nil, false
	}
	for _, m := range d.memory {
		if len(m.data) == 0 {
			continue
		}
		mEnd := m.start + uint64(len(m.data))
		if mEnd < m.start {
			continue
		}
		if addr >= m.start && end <= mEnd {
			off := addr - m.start
			return m.data[off : off+uint64(size)], true
		}
	}
	return nil, false
}

func (d *mdDump) inModule(addr uint64) bool {
	if len(d.modules) == 0 {
		return addr >= 0x10000 && addr < 0x00007fffffffffff
	}
	idx := sort.Search(len(d.modules), func(i int) bool { return d.modules[i].base > addr }) - 1
	if idx < 0 {
		return false
	}
	m := d.modules[idx]
	if m.size == 0 {
		return true
	}
	return addr >= m.base && addr < m.base+m.size
}

// moduleIndex returns the index of the loaded module containing addr, or -1.
func (d *mdDump) moduleIndex(addr uint64) int {
	idx := sort.Search(len(d.modules), func(i int) bool { return d.modules[i].base > addr }) - 1
	if idx < 0 {
		return -1
	}
	m := d.modules[idx]
	if m.size > 0 && addr >= m.base+m.size {
		return -1
	}
	return idx
}

// unwindStack returns the program counters of the crashing thread, innermost
// first. On amd64 it first applies PE exception-directory unwind metadata
// (.pdata/.xdata) from local module binaries, which handles optimized code
// without frame pointers. It falls back to the frame-pointer chain and then a
// validated bounded stack scan. Unresolved frames remain explicit evidence.
func (d *mdDump) unwindStack(t mdThreadRaw, ctx mdContext, syms []*BinarySymbolizer) ([]uint64, string) {
	if !ctx.ok {
		return nil, "no-context"
	}
	ptrSize := uint64(8)
	if d.arch == 0 {
		ptrSize = 4
	}
	readPtr := func(addr uint64) (uint64, bool) {
		b, ok := d.memoryAt(addr, int(ptrSize))
		if !ok {
			return 0, false
		}
		if ptrSize == 4 {
			return uint64(binary.LittleEndian.Uint32(b)), true
		}
		return binary.LittleEndian.Uint64(b), true
	}
	stackStart := t.stackStart
	stackEnd := stackStart + uint64(len(t.stackData))
	basePcs := []uint64{}
	if ctx.pc != 0 {
		basePcs = append(basePcs, ctx.pc)
	}
	// ARM64 link register often holds the immediate caller before the frame
	// pointer chain is walked.
	if d.arch == 12 || d.arch == 0x8003 {
		if ctx.lr != 0 && ctx.lr != ctx.pc && d.inModule(ctx.lr) {
			basePcs = append(basePcs, ctx.lr)
		}
	}

	// 1. Native unwind metadata: PE .pdata/.xdata on Windows and DWARF CFI
	// (.eh_frame/__eh_frame) on ELF and Mach-O, the authoritative unwinder
	// including optimized builds without frame pointers.
	if (d.arch == 9 || d.arch == 12 || d.arch == 0x8003) && len(t.stackData) > 0 && len(ctx.regs) > 0 {
		infoPcs, curRSP, curRBP, curPC, used := d.unwindWithInfo(ctx, syms)
		if used > 0 && len(infoPcs) >= 2 {
			seen := map[uint64]bool{}
			for _, pc := range infoPcs {
				seen[pc] = true
			}
			strategy := "unwind-info"
			if modIdx := d.moduleIndex(ctx.pc); modIdx >= 0 && modIdx < len(syms) && syms[modIdx] != nil && syms[modIdx].Format != "pe" {
				strategy = "cfi"
			}
			tail, tailKind := d.unwindTail(t, curPC, curRSP, curRBP, syms, seen, stackStart, stackEnd, ptrSize, readPtr)
			if len(tail) > 0 {
				infoPcs = append(infoPcs, tail...)
				strategy += "+" + tailKind
			}
			if len(infoPcs) > 64 {
				infoPcs = infoPcs[:64]
			}
			return infoPcs, strategy
		}
	}

	// 2. Frame-pointer chain from the context register.
	pcs := append([]uint64(nil), basePcs...)
	fp := ctx.fp
	fpOK := len(t.stackData) > 0 && fp >= stackStart && fp < stackEnd && fp%ptrSize == 0
	chain := 0
	if fpOK {
		cur := fp
		seen := map[uint64]bool{}
		for _, pc := range pcs {
			seen[pc] = true
		}
		for chain < 64 && cur >= stackStart && cur+2*ptrSize <= stackEnd && cur%ptrSize == 0 {
			next, ok1 := readPtr(cur)
			ret, ok2 := readPtr(cur + ptrSize)
			if !ok1 || !ok2 || ret == 0 || next <= cur || next >= stackEnd || next%ptrSize != 0 {
				break
			}
			if d.inModule(ret) {
				if !seen[ret] {
					seen[ret] = true
					pcs = append(pcs, ret)
				}
				chain++
			} else {
				break
			}
			cur = next
		}
	}
	if len(pcs) >= 2 && chain > 0 {
		if len(pcs) > 64 {
			pcs = pcs[:64]
		}
		return pcs, "frame-pointer"
	}

	// 3. Validated bounded stack scan. Candidates must fall in executable
	// module ranges and, when the module image is available, follow a call
	// instruction (or belong to a .pdata function range) so stack data words
	// are not mistaken for return addresses.
	if len(t.stackData) > 0 && ctx.sp >= stackStart && ctx.sp < stackEnd {
		seen := map[uint64]bool{}
		for _, pc := range pcs {
			seen[pc] = true
		}
		scanned := d.scanStack(ctx.sp, syms, seen, stackStart, stackEnd, ptrSize, readPtr)
		if len(scanned) > 0 {
			pcs = append(pcs, scanned...)
			if len(pcs) > 64 {
				pcs = pcs[:64]
			}
			return pcs, "stack-scan"
		}
	}
	if len(pcs) > 64 {
		pcs = pcs[:64]
	}
	return pcs, "context-only"
}

// unwindWithInfo walks frames using native unwind metadata (PE .pdata/.xdata
// or DWARF CFI). It returns the PCs resolved so far (including the starting
// PC) and the register state at the first frame that could not be unwound, so
// a heuristic tail can continue.
func (d *mdDump) unwindWithInfo(ctx mdContext, syms []*BinarySymbolizer) (pcs []uint64, curRSP, curRBP, curPC uint64, used int) {
	if ctx.pc == 0 || ctx.sp == 0 || len(ctx.regs) == 0 {
		return nil, 0, 0, 0, 0
	}
	regs := make(map[int]uint64, len(ctx.regs))
	for k, v := range ctx.regs {
		regs[k] = v
	}
	if d.arch == 12 || d.arch == 0x8003 {
		regs[31] = ctx.sp
		regs[32] = ctx.pc
	} else {
		regs[7] = ctx.sp
		regs[16] = ctx.pc
	}
	curRSP, curRBP, curPC = ctx.sp, ctx.fp, ctx.pc
	pcs = []uint64{ctx.pc}
	seen := map[uint64]bool{ctx.pc: true}
	for used < 64 {
		idx := d.moduleIndex(curPC)
		if idx < 0 || idx >= len(syms) || syms[idx] == nil {
			break
		}
		mod := d.modules[idx]
		if curPC < mod.base {
			break
		}
		callerRegs, ret, _, ok := syms[idx].UnwindFrame(curPC-mod.base, regs, d.memoryAt)
		if !ok || ret == 0 || !d.inModule(ret) || seen[ret] {
			break
		}
		seen[ret] = true
		pcs = append(pcs, ret)
		used++
		regs = callerRegs
		curPC = ret
		if d.arch == 12 || d.arch == 0x8003 {
			curRSP, curRBP = regs[31], regs[29]
		} else {
			curRSP, curRBP = regs[7], regs[6]
		}
	}
	return pcs, curRSP, curRBP, curPC, used
}

// unwindTail continues an unwind-info walk heuristically when the next frame
// has no local unwind metadata (for example a system DLL without symbols).
func (d *mdDump) unwindTail(t mdThreadRaw, curPC, curRSP, curRBP uint64, syms []*BinarySymbolizer, seen map[uint64]bool, stackStart, stackEnd, ptrSize uint64, readPtr func(uint64) (uint64, bool)) ([]uint64, string) {
	// Frame-pointer chain from the last trusted frame pointer.
	if len(t.stackData) > 0 && curRBP >= stackStart && curRBP < stackEnd && curRBP%ptrSize == 0 {
		var out []uint64
		cur := curRBP
		for chain := 0; chain < 32 && cur >= stackStart && cur+2*ptrSize <= stackEnd && cur%ptrSize == 0; chain++ {
			next, ok1 := readPtr(cur)
			ret, ok2 := readPtr(cur + ptrSize)
			if !ok1 || !ok2 || ret == 0 || next <= cur || next >= stackEnd || next%ptrSize != 0 || !d.inModule(ret) || seen[ret] {
				break
			}
			seen[ret] = true
			out = append(out, ret)
			cur = next
		}
		if len(out) > 0 {
			return out, "frame-pointer"
		}
	}
	// Validated stack scan from the last known stack pointer.
	if len(t.stackData) > 0 && curRSP >= stackStart && curRSP < stackEnd {
		scanned := d.scanStack(curRSP, syms, seen, stackStart, stackEnd, ptrSize, readPtr)
		if len(scanned) > 0 {
			return scanned, "stack-scan"
		}
	}
	return nil, ""
}

// scanStack scans the active stack window for plausible return addresses.
func (d *mdDump) scanStack(startSP uint64, syms []*BinarySymbolizer, seen map[uint64]bool, stackStart, stackEnd, ptrSize uint64, readPtr func(uint64) (uint64, bool)) []uint64 {
	if len(syms) != len(d.modules) {
		syms = nil
	}
	scanEnd := startSP + 65536
	if scanEnd > stackEnd || scanEnd < startSP {
		scanEnd = stackEnd
	}
	start := startSP
	if rem := start % ptrSize; rem != 0 {
		start += ptrSize - rem
	}
	var out []uint64
	for addr := start; addr+ptrSize <= scanEnd && len(out) < 63; addr += ptrSize {
		cand, ok := readPtr(addr)
		if !ok || cand == 0 || seen[cand] || !d.inModule(cand) {
			continue
		}
		idx := d.moduleIndex(cand)
		if idx < 0 {
			continue
		}
		if idx < len(syms) && syms[idx] != nil {
			if !syms[idx].ValidReturnAddress(cand - d.modules[idx].base) {
				continue
			}
		}
		seen[cand] = true
		out = append(out, cand)
	}
	return out
}

type mdExceptionInfo struct {
	name    string
	message string
}

func describeException(code uint32, params []uint64) mdExceptionInfo {
	switch code {
	case 0xC0000005:
		access := "read"
		fault := uint64(0)
		if len(params) >= 1 {
			switch params[0] {
			case 1:
				access = "write"
			case 8:
				access = "execute"
			}
		}
		if len(params) >= 2 {
			fault = params[1]
		}
		return mdExceptionInfo{"ACCESS_VIOLATION", fmt.Sprintf("access violation (%s) at address 0x%x", access, fault)}
	case 0xC00000FD:
		return mdExceptionInfo{"STACK_OVERFLOW", "stack overflow"}
	case 0xC0000094:
		return mdExceptionInfo{"INTEGER_DIVIDE_BY_ZERO", "integer divide by zero"}
	case 0xC0000095:
		return mdExceptionInfo{"INTEGER_OVERFLOW", "integer overflow"}
	case 0xC0000096:
		return mdExceptionInfo{"PRIVILEGED_INSTRUCTION", "privileged instruction"}
	case 0xC000001D:
		return mdExceptionInfo{"ILLEGAL_INSTRUCTION", "illegal instruction"}
	case 0xC0000409:
		return mdExceptionInfo{"STACK_BUFFER_OVERRUN", "stack buffer overrun / fast fail"}
	case 0x80000003:
		return mdExceptionInfo{"BREAKPOINT", "breakpoint"}
	case 0xE06D7363:
		return mdExceptionInfo{"CPP_EXCEPTION", "unhandled C++ exception"}
	case 0x4000001F:
		return mdExceptionInfo{"BREAKPOINT", "breakpoint"}
	// POSIX signals recorded by Breakpad/Crashpad on Linux/macOS.
	case 11:
		return mdExceptionInfo{"SIGSEGV", "segmentation fault (SIGSEGV)"}
	case 6:
		return mdExceptionInfo{"SIGABRT", "abort (SIGABRT)"}
	case 8:
		return mdExceptionInfo{"SIGFPE", "floating point exception (SIGFPE)"}
	case 4:
		return mdExceptionInfo{"SIGILL", "illegal instruction (SIGILL)"}
	case 7:
		return mdExceptionInfo{"SIGBUS", "bus error (SIGBUS)"}
	default:
		return mdExceptionInfo{fmt.Sprintf("EXCEPTION_0x%08X", code), fmt.Sprintf("exception code 0x%08x", code)}
	}
}

func resolveMinidump(root, path string, d *mdDump, searchDirs []string) (*MinidumpResult, *AnalysisResult, error) {
	if len(d.modules) == 0 && !d.exc.hasContent && len(d.threads) == 0 {
		return nil, nil, errors.New("minidump contains no modules, threads or exception stream")
	}
	res := &MinidumpResult{
		File:  filepath.ToSlash(shortenOneFile(path, root)),
		Arch:  archName(d.arch),
		OS:    dumpOSName(d.platform),
		Trace: "",
	}
	if d.arch == 0 && len(d.modules) == 0 && len(d.threads) > 0 {
		res.Arch = "x86"
	}
	dirs := normalizeDumpSearchDirs(root, searchDirs)
	symbolizers := map[string]*BinarySymbolizer{}
	defer func() {
		for _, s := range symbolizers {
			s.Close()
		}
	}()
	moduleIdx := make([]MinidumpModule, len(d.modules))
	moduleSyms := make([]*BinarySymbolizer, len(d.modules))
	for i, m := range d.modules {
		mm := MinidumpModule{Base: fmt.Sprintf("0x%x", m.base), Size: m.size, Name: m.name}
		absPath, display, found := locateModuleBinary(root, dirs, m.name)
		if found {
			mm.SymbolFile = display
			if sym, ok := symbolizers[absPath]; ok {
				moduleSyms[i] = sym
				mm.HasSymbols = sym.HasDWARF || sym.HasGoTable() || sym.HasSymtab() || sym.HasExports()
			} else if sym, err := OpenBinarySymbolizer(absPath); err == nil {
				sym.EnsureIndex()
				symbolizers[absPath] = sym
				moduleSyms[i] = sym
				mm.HasSymbols = sym.HasDWARF || sym.HasGoTable() || sym.HasSymtab() || sym.HasExports()
			}
		}
		moduleIdx[i] = mm
	}
	_ = moduleIdx

	excInfo := mdExceptionInfo{}
	if d.exc.hasContent {
		excInfo = describeException(d.exc.code, d.exc.params)
		res.Exception = excInfo.name
		res.ExceptionCode = fmt.Sprintf("0x%08x", d.exc.code)
		if len(d.exc.params) >= 2 && d.exc.code == 0xC0000005 {
			res.FaultAddress = fmt.Sprintf("0x%x", d.exc.params[1])
		} else if d.exc.address != 0 {
			res.FaultAddress = fmt.Sprintf("0x%x", d.exc.address)
		}
		if excInfo.name == "ACCESS_VIOLATION" && len(d.exc.params) >= 2 && d.exc.params[1] == 0 {
			res.Message = excInfo.message + " (null pointer)"
		} else {
			res.Message = excInfo.message
		}
	}
	crashID := d.exc.threadID
	if crashID == 0 && len(d.threads) > 0 {
		crashID = d.threads[0].id
	}
	res.CrashThread = crashID

	var crashThread *mdThreadRaw
	for i := range d.threads {
		if d.threads[i].id == crashID {
			crashThread = &d.threads[i]
			break
		}
	}
	if crashThread == nil && len(d.threads) > 0 {
		crashThread = &d.threads[0]
	}
	var pcs []uint64
	strategy := "context-only"
	ctx := mdContext{}
	stackStart := uint64(0)
	stackData := []byte(nil)
	if crashThread != nil {
		stackStart = crashThread.stackStart
		stackData = crashThread.stackData
		ctx = crashThread.ctx
	}
	if d.exc.threadCtx && (crashThread == nil || !ctx.ok || crashID == crashThread.id) {
		ctx = d.exc.ctx
	}
	if crashThread != nil {
		if ctx.ok || d.exc.threadCtx {
			tmp := *crashThread
			if stackStart != 0 {
				tmp.stackStart = stackStart
			}
			if len(tmp.stackData) == 0 {
				tmp.stackData = stackData
			}
			pcs, strategy = d.unwindStack(tmp, ctx, moduleSyms)
		}
	}
	if len(pcs) == 0 && ctx.pc != 0 {
		pcs = []uint64{ctx.pc}
	}
	if len(pcs) == 0 && d.exc.address != 0 {
		pcs = []uint64{d.exc.address}
	}
	res.UnwindStrategy = strategy
	res.TotalFrames = len(pcs)

	// Thread summaries: report all threads, counting only the crashing thread's
	// frames in detail to keep dumps with hundreds of threads bounded.
	for _, t := range d.threads {
		th := MinidumpThread{ID: t.id, Crashed: t.id == crashID, StackStart: fmt.Sprintf("0x%x", t.stackStart), StackSize: len(t.stackData)}
		if th.Crashed {
			th.Frames = len(pcs)
		}
		res.Threads = append(res.Threads, th)
	}

	var traceLines []string
	if res.Exception != "" {
		traceLines = append(traceLines, fmt.Sprintf("%s: %s", res.Exception, res.Message))
	} else {
		traceLines = append(traceLines, "Thread "+fmt.Sprintf("%d", crashID)+" stopped without an exception record")
	}
	if res.FaultAddress != "" {
		traceLines = append(traceLines, "Fault address: "+res.FaultAddress)
	}
	resolvedFrames := 0
	moduleProject := map[int]bool{}
	for idx, pc := range pcs {
		frame := ResolvedFrame{Address: fmt.Sprintf("0x%x", pc)}
		mod := findModuleRaw(d, pc)
		if mod != nil {
			rva := pc - mod.base
			baseName := filepath.Base(filepath.FromSlash(strings.ReplaceAll(mod.name, "\\", "/")))
			frame.Module = baseName
			frame.Offset = fmt.Sprintf("0x%x", rva)
			mIdx := -1
			for i := range d.modules {
				if &d.modules[i] == mod {
					mIdx = i
					break
				}
			}
			if mIdx >= 0 && moduleSyms[mIdx] != nil {
				if sym := moduleSyms[mIdx]; sym != nil {
					rf, ok := sym.ResolveImageOffset(rva)
					if ok {
						rf.Module = baseName
						rf.Offset = frame.Offset
						rf.Address = frame.Address
						rf.File = shortenOneFile(rf.File, root)
						rf.Project = frameIsProject(rf.File, root)
						frame = rf
						resolvedFrames++
						moduleIdx[mIdx].Symbolized++
						if rf.Project {
							moduleProject[mIdx] = true
						}
					}
				}
			}
		} else if d.exc.address != 0 && pc == d.exc.address {
			frame.Module = "<unknown>"
		}
		frame.Index = idx
		if frame.Resolved {
			res.Frames = append(res.Frames, frame)
			loc := ""
			if frame.File != "" {
				loc = fmt.Sprintf(" at %s:%d", frame.File, frame.Line)
			}
			traceLines = append(traceLines, fmt.Sprintf("#%d 0x%x in %s%s", idx, pc, frame.Func, loc))
		} else {
			frame.Func = strings.TrimSpace(frame.Module)
			if frame.Offset != "" && frame.Module != "" {
				frame.Func = frame.Module + "+" + frame.Offset
			}
			if frame.Func == "" {
				frame.Func = fmt.Sprintf("0x%x", pc)
			}
			res.Unresolved = append(res.Unresolved, frame)
			if frame.Module != "" {
				traceLines = append(traceLines, fmt.Sprintf("#%d 0x%x in %s (%s+%s)", idx, pc, frame.Func, frame.Module, frame.Offset))
			} else {
				traceLines = append(traceLines, fmt.Sprintf("#%d 0x%x in %s", idx, pc, frame.Func))
			}
		}
	}
	res.Modules = moduleIdx
	res.Symbolized = resolvedFrames
	if len(res.Frames) == 0 && len(res.Unresolved) > 0 {
		// Keep signal frames even when no symbol file was available: the
		// module and offset are still reproducible evidence.
		// Frames remains empty; Unresolved carries module+offset entries.
	}
	res.Trace = strings.Join(traceLines, "\n") + "\n"
	if res.Exception != "" {
		res.Summary = fmt.Sprintf("minidump %s: %s: %s; %d/%d frames symbolized", res.Arch, res.Exception, res.Message, resolvedFrames, len(pcs))
	} else {
		res.Summary = fmt.Sprintf("minidump %s: %d/%d frames symbolized", res.Arch, resolvedFrames, len(pcs))
	}

	analysis := buildMinidumpAnalysis(root, res, traceLines)
	return res, &analysis, nil
}

func findModuleRaw(d *mdDump, addr uint64) *mdModuleRaw {
	idx := sort.Search(len(d.modules), func(i int) bool { return d.modules[i].base > addr }) - 1
	if idx < 0 {
		return nil
	}
	m := &d.modules[idx]
	if m.size == 0 || (addr >= m.base && addr < m.base+m.size) {
		return m
	}
	return nil
}

func normalizeDumpSearchDirs(root string, dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(dir))
		if !seen[key] {
			seen[key] = true
			out = append(out, dir)
		}
	}
	for _, dir := range dirs {
		if abs, ok := resolveInsideRoot(root, dir); ok {
			add(abs)
		}
	}
	add(filepath.Join(root, ".atlas", "debug", "symbols"))
	return out
}

// locateModuleBinary finds a local copy of a dump module inside the
// workspace, the explicit symbol search directories, or (on Windows) the
// system directory for OS DLLs. It returns the absolute path used to open the
// image and a display path for the report.
func locateModuleBinary(root string, dirs []string, moduleName string) (absPath string, display string, ok bool) {
	if strings.TrimSpace(moduleName) == "" {
		return "", "", false
	}
	base := filepath.Base(filepath.FromSlash(strings.ReplaceAll(moduleName, "\\", "/")))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "", "", false
	}
	accept := func(p string) (string, string, bool) {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			return "", "", false
		}
		clean := filepath.Clean(p)
		if rel, rerr := filepath.Rel(filepath.Clean(root), clean); rerr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return clean, filepath.ToSlash(rel), true
		}
		return clean, filepath.ToSlash(clean), true
	}
	// A module path inside the workspace can be used directly.
	if abs, ok := resolveInsideRoot(root, moduleName); ok {
		if a, disp, ok := accept(abs); ok {
			return a, disp, true
		}
	}
	candidates := append([]string{root}, dirs...)
	if runtime.GOOS == "windows" {
		sysRoot := os.Getenv("SystemRoot")
		if sysRoot == "" {
			sysRoot = os.Getenv("WINDIR")
		}
		if sysRoot != "" {
			candidates = append(candidates, filepath.Join(sysRoot, "System32"))
			if strings.EqualFold(filepath.Ext(base), ".dll") || strings.EqualFold(filepath.Ext(base), ".exe") {
				candidates = append(candidates, filepath.Join(sysRoot, "SysWOW64"))
			}
		}
	}
	for _, dir := range candidates {
		p := filepath.Join(dir, base)
		if a, disp, ok := accept(p); ok {
			return a, disp, true
		}
	}
	return "", "", false
}

func buildMinidumpAnalysis(root string, res *MinidumpResult, traceLines []string) AnalysisResult {
	frames := make([]Frame, 0, len(res.Frames)+len(res.Unresolved))
	projectFrames := []Frame{}
	lang := "c"
	// Determine Go binaries from resolved sources in module symbolizers? The
	// resolved frame source is enough for reporting; keep "go" only when a
	// frame came from the Go pclntab.
	for _, f := range res.Frames {
		if f.Source == "gosym" {
			lang = "go"
		}
		fr := Frame{Index: f.Index, Func: f.Func, File: f.File, Line: f.Line, Column: f.Column, Module: f.Module, Project: f.Project}
		frames = append(frames, fr)
		if f.Project {
			projectFrames = append(projectFrames, fr)
		}
	}
	for _, f := range res.Unresolved {
		fr := Frame{Index: f.Index, Func: f.Func, Module: f.Module, Project: false}
		frames = append(frames, fr)
	}
	result := AnalysisResult{
		Language:      lang,
		Exception:     res.Exception,
		Message:       res.Message,
		Crash:         res.Exception != "",
		Frames:        frames,
		ProjectFrames: projectFrames,
	}
	lines := append([]string{}, traceLines...)
	if res.FaultAddress != "" {
		lines = append(lines, "Fault address "+res.FaultAddress)
	}
	if len(lines) == 0 {
		lines = []string{"minidump with no frames"}
	}
	result = finishAnalysis(root, result, lines)
	if result.Category == "" {
		result.Category = "unknown"
	}
	return result
}
