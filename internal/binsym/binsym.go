// Package binsym inspects native binaries (ELF, PE/COFF and Mach-O) without
// external tools: address-to-symbol resolution through DWARF, Go pclntab and
// symbol tables, line-to-address lookup for live breakpoints, PE unwind
// metadata for stack unwinding, exported symbols and DWARF variable reading
// for the native debugger.
package binsym

import (
	"bytes"
	"debug/dwarf"
	"debug/elf"
	"debug/gosym"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ResolvedFrame is one natively symbolized address. Address and Offset are
// hex strings so large 64-bit values survive JSON consumers that use floats.
type ResolvedFrame struct {
	Index    int      `json:"index"`
	Address  string   `json:"address"`
	Func     string   `json:"func,omitempty"`
	File     string   `json:"file,omitempty"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Module   string   `json:"module,omitempty"`
	Offset   string   `json:"offset,omitempty"`
	Source   string   `json:"source,omitempty"`
	Inline   []string `json:"inline,omitempty"`
	Resolved bool     `json:"resolved"`
	Project  bool     `json:"project,omitempty"`
}

// SymbolizationResult is the output of a native binary symbolization run.
type SymbolizationResult struct {
	File         string          `json:"file"`
	Format       string          `json:"format"`
	Arch         string          `json:"arch"`
	ImageBase    string          `json:"image_base,omitempty"`
	Entry        string          `json:"entry,omitempty"`
	HasDWARF     bool            `json:"has_dwarf"`
	HasGoSymbols bool            `json:"has_go_symbols"`
	Frames       []ResolvedFrame `json:"frames"`
	Unresolved   []string        `json:"unresolved,omitempty"`
	Truncated    bool            `json:"truncated,omitempty"`
	Summary      string          `json:"summary"`
}

type dwRange struct {
	low, high uint64
	name      string
	file      string
	line      int
	lr        *dwarf.LineReader
	inline    bool
}

type dwCU struct {
	low, high uint64
	entry     dwarf.Entry
	lr        *dwarf.LineReader
	addrBase  uint64
}

type symEntry struct {
	addr uint64
	name string
}

// BinarySymbolizer resolves addresses against a local ELF, PE/COFF or Mach-O
// image using the standard library's DWARF and Go pclntab readers. It needs no
// external addr2line, nm, dump_syms or symbol server.
type BinarySymbolizer struct {
	Path         string
	Format       string
	Arch         string
	ImageBase    uint64
	Entry        uint64
	HasDWARF     bool
	HasGoSymbols bool

	mu        sync.Mutex
	closers   []io.Closer
	dw        *dwarf.Data
	indexed   bool
	ranges    []dwRange
	prefixMax []uint64
	cus       []dwCU
	goTables  []*gosym.Table
	symbols   []symEntry
	exports   []symEntry

	// Code bytes used to validate return-address candidates and decode
	// call instructions.
	textRVA  uint64
	textData []byte

	// PE sections mapped by RVA for exception directory and export parsing.
	peSections   []peSectionData
	pdataRVA     uint64
	pdata        []byte
	exceptionRVA uint64
	exceptionSz  uint64
	unwindDone   bool
	unwindFunc   []peUnwindFunc

	// DWARF CFI unwind data from ELF .eh_frame or Mach-O __eh_frame.
	ehFrame    []byte
	ehFrameVA  uint64
	ehFrameFmt bool
	cfiDone    bool
	cfiFDEs    []cfiFDE

	// Raw DWARF location sections used for variable reading.
	debugLoclists []byte
	debugAddr     []byte
	subs          []dwSubprogram
	globals       map[string]dwarfGlobal
}

type dwarfGlobal struct {
	typeOff  dwarf.Offset
	linkAddr uint64
}

// OpenBinarySymbolizer opens and inspects a binary image without running any
// external tool.
func OpenBinarySymbolizer(path string) (*BinarySymbolizer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("reading binary header: %w", err)
	}
	_ = f.Close()
	s := &BinarySymbolizer{Path: path}
	switch {
	case magic[0] == 0x7f && magic[1] == 'E' && magic[2] == 'L' && magic[3] == 'F':
		if err := s.openELF(); err != nil {
			s.Close()
			return nil, err
		}
	case magic[0] == 'M' && magic[1] == 'Z':
		if err := s.openPE(); err != nil {
			s.Close()
			return nil, err
		}
	case isMachOMagic(magic):
		if err := s.openMachO(); err != nil {
			s.Close()
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported binary format (expected ELF, PE or Mach-O)")
	}
	return s, nil
}

func isMachOMagic(m [4]byte) bool {
	v := binary.BigEndian.Uint32(m[:])
	switch v {
	case 0xfeedface, 0xcefaedfe, 0xfeedfacf, 0xcffaedfe, 0xcafebabe, 0xbebafeca, 0xcafebabf, 0xbfbafeca:
		return true
	}
	return false
}

// Close releases file handles held by the symbolizer.
func (s *BinarySymbolizer) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.closers {
		_ = c.Close()
	}
	s.closers = nil
}

func (s *BinarySymbolizer) openELF() error {
	f, err := elf.Open(s.Path)
	if err != nil {
		return fmt.Errorf("opening ELF: %w", err)
	}
	s.closers = append(s.closers, f)
	s.Format = "elf"
	s.Arch = elfArchName(f.Machine)
	s.Entry = f.Entry
	minVA := ^uint64(0)
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD {
			if p.Vaddr < minVA {
				minVA = p.Vaddr
			}
		}
	}
	if minVA != ^uint64(0) {
		s.ImageBase = minVA
	}
	if d, derr := f.DWARF(); derr == nil && d != nil {
		s.dw = d
		s.HasDWARF = true
	}
	var textAddr uint64
	if textSec := f.Section(".text"); textSec != nil {
		textAddr = textSec.Addr
		s.textRVA = textSec.Addr
		if data, derr := textSec.Data(); derr == nil && len(data) <= 128<<20 {
			s.textData = data
		}
	}
	for _, name := range []string{".debug_loclists", ".zdebug_loclists"} {
		if sec := f.Section(name); sec != nil {
			if data, derr := sec.Data(); derr == nil {
				s.debugLoclists = decompressZDebug(data)
			}
			if s.debugLoclists != nil {
				break
			}
		}
	}
	for _, name := range []string{".debug_addr", ".zdebug_addr"} {
		if sec := f.Section(name); sec != nil {
			if data, derr := sec.Data(); derr == nil {
				s.debugAddr = decompressZDebug(data)
			}
			if s.debugAddr != nil {
				break
			}
		}
	}
	if eh := f.Section(".eh_frame"); eh != nil {
		if data, derr := eh.Data(); derr == nil && len(data) <= 64<<20 {
			s.ehFrame = data
			s.ehFrameVA = eh.Addr
			s.ehFrameFmt = true
		}
	} else if df := f.Section(".debug_frame"); df != nil {
		if data, derr := df.Data(); derr == nil && len(data) <= 64<<20 {
			s.ehFrame = data
			s.ehFrameVA = df.Addr
			s.ehFrameFmt = false
		}
	} else if zf := f.Section(".zdebug_frame"); zf != nil {
		if data, derr := zf.Data(); derr == nil {
			if dec := decompressZDebug(data); len(dec) > 0 && len(dec) <= 64<<20 {
				s.ehFrame = dec
				s.ehFrameVA = zf.Addr
				s.ehFrameFmt = false
			}
		}
	}
	if dyn, derr := f.DynamicSymbols(); derr == nil {
		for _, sym := range dyn {
			if elf.ST_TYPE(sym.Info) == elf.STT_FUNC && sym.Value != 0 && sym.Name != "" {
				s.exports = append(s.exports, symEntry{addr: sym.Value, name: sym.Name})
			}
		}
		sort.Slice(s.exports, func(i, j int) bool { return s.exports[i].addr < s.exports[j].addr })
	}
	if pcln := f.Section(".gopclntab"); pcln != nil {
		if data, derr := pcln.Data(); derr == nil {
			s.addGoPCLNData(data, textAddr)
		}
	} else {
		for _, sec := range f.Sections {
			if sec.Size > 128<<20 || sec.Type == elf.SHT_NOBITS {
				continue
			}
			if data, derr := sec.Data(); derr == nil {
				if s.discoverGoPCLN(data, textAddr) {
					break
				}
			}
		}
	}
	if syms, serr := f.Symbols(); serr == nil {
		for _, sym := range syms {
			if elf.ST_TYPE(sym.Info) == elf.STT_FUNC && sym.Value != 0 && sym.Name != "" {
				s.symbols = append(s.symbols, symEntry{addr: sym.Value, name: sym.Name})
			}
		}
	}
	s.sortSymbols()
	return nil
}

func (s *BinarySymbolizer) openPE() error {
	f, err := pe.Open(s.Path)
	if err != nil {
		return fmt.Errorf("opening PE: %w", err)
	}
	s.closers = append(s.closers, f)
	s.Format = "pe"
	switch f.Machine {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		s.Arch = "amd64"
	case pe.IMAGE_FILE_MACHINE_I386:
		s.Arch = "386"
	case pe.IMAGE_FILE_MACHINE_ARM64:
		s.Arch = "arm64"
	case pe.IMAGE_FILE_MACHINE_ARM, pe.IMAGE_FILE_MACHINE_ARMNT:
		s.Arch = "arm"
	default:
		s.Arch = fmt.Sprintf("0x%x", f.Machine)
	}
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		s.ImageBase = h.ImageBase
		s.Entry = h.ImageBase + uint64(h.AddressOfEntryPoint)
	case *pe.OptionalHeader32:
		s.ImageBase = uint64(h.ImageBase)
		s.Entry = uint64(h.ImageBase) + uint64(h.AddressOfEntryPoint)
	}
	if d, derr := f.DWARF(); derr == nil && d != nil {
		s.dw = d
		s.HasDWARF = true
	}
	var textRVA uint64
	if textSec := f.Section(".text"); textSec != nil {
		textRVA = uint64(textSec.VirtualAddress)
		s.textRVA = textRVA
		if data, derr := textSec.Data(); derr == nil && len(data) <= 128<<20 {
			s.textData = data
		}
	}
	for _, sec := range f.Sections {
		if sec.Size > 128<<20 || sec.Size == 0 {
			continue
		}
		if data, derr := sec.Data(); derr == nil {
			s.peSections = append(s.peSections, peSectionData{
				rva: uint64(sec.VirtualAddress), size: uint64(sec.Size), data: data,
			})
		}
	}
	if pd := f.Section(".pdata"); pd != nil {
		if data, derr := pd.Data(); derr == nil {
			s.pdata = data
			s.pdataRVA = uint64(pd.VirtualAddress)
		}
	}
	if sec := f.Section(".zdebug_loclists"); sec != nil {
		if data, derr := sec.Data(); derr == nil {
			s.debugLoclists = decompressZDebug(data)
		}
	} else if sec := f.Section(".debug_loclists"); sec != nil {
		if data, derr := sec.Data(); derr == nil {
			s.debugLoclists = decompressZDebug(data)
		}
	}
	if sec := f.Section(".zdebug_addr"); sec != nil {
		if data, derr := sec.Data(); derr == nil {
			s.debugAddr = decompressZDebug(data)
		}
	} else if sec := f.Section(".debug_addr"); sec != nil {
		if data, derr := sec.Data(); derr == nil {
			s.debugAddr = decompressZDebug(data)
		}
	}
	_, _, s.exceptionRVA, s.exceptionSz = peDataDirectories(f)
	s.parsePEExports(f)
	var pclnData []byte
	for _, sec := range f.Sections {
		if sec.Name == ".gopclntab" || sec.Name == ".rdata" {
			if data, derr := sec.Data(); derr == nil {
				pclnData = data
			}
			if sec.Name == ".gopclntab" {
				break
			}
		}
	}
	if len(pclnData) > 0 {
		s.addGoPCLNData(pclnData, textRVA)
	}
	if len(s.goTables) == 0 {
		for _, sec := range f.Sections {
			if sec.Size > 128<<20 || strings.HasPrefix(sec.Name, ".debug") || strings.HasPrefix(sec.Name, ".zdebug") {
				continue
			}
			if data, derr := sec.Data(); derr == nil {
				if s.discoverGoPCLN(data, textRVA) {
					break
				}
			}
		}
	}
	for _, sym := range f.Symbols {
		if sym == nil || sym.Name == "" || sym.Value == 0 || sym.SectionNumber <= 0 {
			continue
		}
		idx := int(sym.SectionNumber) - 1
		if idx < 0 || idx >= len(f.Sections) {
			continue
		}
		addr := s.ImageBase + uint64(f.Sections[idx].VirtualAddress) + uint64(sym.Value)
		s.symbols = append(s.symbols, symEntry{addr: addr, name: sym.Name})
	}
	s.sortSymbols()
	return nil
}

func (s *BinarySymbolizer) openMachO() error {
	f, err := macho.Open(s.Path)
	if err != nil {
		ff, ferr := macho.OpenFat(s.Path)
		if ferr != nil {
			return fmt.Errorf("opening Mach-O: %w", err)
		}
		if len(ff.Arches) == 0 {
			_ = ff.Close()
			return errors.New("universal Mach-O has no architectures")
		}
		// Use the first architecture slice.
		f = ff.Arches[0].File
		s.closers = append(s.closers, ff)
	} else {
		s.closers = append(s.closers, f)
	}
	s.Format = "macho"
	s.Arch = machoArchName(f.Cpu)
	if seg := f.Segment("__TEXT"); seg != nil {
		s.ImageBase = seg.Addr
	}
	if d, derr := f.DWARF(); derr == nil && d != nil {
		s.dw = d
		s.HasDWARF = true
	}
	var textAddr uint64
	if textSec := f.Section("__text"); textSec != nil {
		textAddr = textSec.Addr
		s.textRVA = textSec.Addr
		if data, derr := textSec.Data(); derr == nil && len(data) <= 128<<20 {
			s.textData = data
		}
	}
	for _, sec := range f.Sections {
		switch sec.Name {
		case "__eh_frame":
			if s.ehFrame == nil && sec.Size <= 64<<20 {
				if data, derr := sec.Data(); derr == nil {
					s.ehFrame = data
					s.ehFrameVA = sec.Addr
					s.ehFrameFmt = true
				}
			}
		case "__debug_frame":
			if s.ehFrame == nil && sec.Size <= 64<<20 {
				if data, derr := sec.Data(); derr == nil {
					s.ehFrame = data
					s.ehFrameVA = sec.Addr
					s.ehFrameFmt = false
				}
			}
		case "__debug_loclists", "__zdebug_loclists":
			if s.debugLoclists == nil {
				if data, derr := sec.Data(); derr == nil {
					s.debugLoclists = decompressZDebug(data)
				}
			}
		case "__debug_addr", "__zdebug_addr":
			if s.debugAddr == nil {
				if data, derr := sec.Data(); derr == nil {
					s.debugAddr = decompressZDebug(data)
				}
			}
		}
	}
	if pcln := f.Section("__gopclntab"); pcln != nil {
		if data, derr := pcln.Data(); derr == nil {
			s.addGoPCLNData(data, textAddr)
		}
	} else {
		for _, sec := range f.Sections {
			if sec.Size > 128<<20 {
				continue
			}
			if data, derr := sec.Data(); derr == nil {
				if s.discoverGoPCLN(data, textAddr) {
					break
				}
			}
		}
	}
	if f.Symtab != nil {
		for _, sym := range f.Symtab.Syms {
			if sym.Value != 0 && sym.Name != "" && !strings.HasPrefix(sym.Name, "_") || strings.HasPrefix(sym.Name, "_main.") {
				s.symbols = append(s.symbols, symEntry{addr: sym.Value, name: sym.Name})
			}
		}
	}
	s.sortSymbols()
	return nil
}

func (s *BinarySymbolizer) addGoTable(data []byte, textStart uint64) {
	if tab := tryGoTable(data, textStart); tab != nil {
		s.goTables = append(s.goTables, tab)
		s.HasGoSymbols = true
	}
}

// addGoPCLNData parses a known pclntab blob, trying the link-time text bases
// used by different object formats (PE allows both preferred VAs and RVAs).
func (s *BinarySymbolizer) addGoPCLNData(data []byte, textAddr uint64) bool {
	if len(data) == 0 {
		return false
	}
	bases := []uint64{}
	if s.ImageBase != 0 {
		bases = append(bases, s.ImageBase+textAddr)
	}
	bases = append(bases, textAddr)
	if s.ImageBase != 0 {
		bases = append(bases, s.ImageBase, 0)
	}
	for _, base := range bases {
		if tab := tryGoTable(data, base); tab != nil {
			s.goTables = append(s.goTables, tab)
			s.HasGoSymbols = true
			return true
		}
	}
	return false
}

// discoverGoPCLN scans a section for Go's pclntab magic. Newer Go linkers on
// some platforms embed the table inside .rdata instead of a dedicated section.
func (s *BinarySymbolizer) discoverGoPCLN(data []byte, textAddr uint64) bool {
	if len(data) < 128 {
		return false
	}
	magics := [][]byte{{0xf1, 0xff, 0xff, 0xff}, {0xfa, 0xff, 0xff, 0xff}}
	for _, magic := range magics {
		start := 0
		for start+len(magic) <= len(data) {
			idx := bytes.Index(data[start:], magic)
			if idx < 0 {
				break
			}
			pos := start + idx
			start = pos + len(magic)
			if pos%4 != 0 || len(data)-pos < 128 {
				continue
			}
			if s.addGoPCLNData(data[pos:], textAddr) {
				return true
			}
		}
	}
	return false
}

func tryGoTable(data []byte, textStart uint64) (tab *gosym.Table) {
	defer func() {
		if recover() != nil {
			tab = nil
		}
	}()
	lt := gosym.NewLineTable(data, textStart)
	t, err := gosym.NewTable(nil, lt)
	if err != nil || t == nil || len(t.Funcs) == 0 {
		return nil
	}
	return t
}

func (s *BinarySymbolizer) sortSymbols() {
	sort.Slice(s.symbols, func(i, j int) bool { return s.symbols[i].addr < s.symbols[j].addr })
	if len(s.symbols) > 200000 {
		s.symbols = s.symbols[:200000]
	}
}

func elfArchName(m elf.Machine) string {
	switch m {
	case elf.EM_X86_64:
		return "amd64"
	case elf.EM_386:
		return "386"
	case elf.EM_AARCH64:
		return "arm64"
	case elf.EM_ARM:
		return "arm"
	case elf.EM_RISCV:
		return "riscv"
	case elf.EM_PPC64:
		return "ppc64"
	default:
		return strings.ToLower(m.String())
	}
}

func machoArchName(c macho.Cpu) string {
	switch c {
	case macho.CpuAmd64:
		return "amd64"
	case macho.Cpu386:
		return "386"
	case macho.CpuArm64:
		return "arm64"
	case macho.CpuArm:
		return "arm"
	default:
		return fmt.Sprintf("0x%x", uint32(c))
	}
}

// EnsureIndex builds the DWARF address index on first use.
func (s *BinarySymbolizer) EnsureIndex() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureIndexLocked()
}

func (s *BinarySymbolizer) ensureIndexLocked() {
	if s.indexed {
		return
	}
	s.indexed = true
	if s.globals == nil {
		s.globals = map[string]dwarfGlobal{}
	}
	if s.dw == nil {
		return
	}
	r := s.dw.Reader()
	var curLR *dwarf.LineReader
	var cuAddrBase, cuLow uint64
	const maxRanges = 600000
	count := 0
	for {
		e, err := r.Next()
		if err != nil || e == nil {
			break
		}
		if e.Tag == dwarf.TagCompileUnit {
			lr, lerr := s.dw.LineReader(e)
			if lerr == nil {
				curLR = lr
			} else {
				curLR = nil
			}
			cuAddrBase = dwarfUint(e.Val(dwarf.AttrAddrBase))
			cuLow = 0
			if rs, rerr := s.dw.Ranges(e); rerr == nil {
				for _, rg := range rs {
					if cuLow == 0 || rg[0] < cuLow {
						cuLow = rg[0]
					}
					if rg[1] > rg[0] {
						s.cus = append(s.cus, dwCU{
							low: rg[0], high: rg[1], entry: *e,
							lr: curLR, addrBase: cuAddrBase,
						})
					}
				}
			}
			continue
		}
		if e.Tag == dwarf.TagVariable {
			if name, _ := e.Val(dwarf.AttrName).(string); name != "" {
				if off, ok := e.Val(dwarf.AttrType).(dwarf.Offset); ok {
					if loc, ok := e.Val(dwarf.AttrLocation).([]byte); ok && len(loc) == 9 && loc[0] == 0x03 {
						s.globals[name] = dwarfGlobal{
							typeOff: off, linkAddr: binary.LittleEndian.Uint64(loc[1:9]),
						}
					}
				}
			}
			continue
		}
		if e.Tag != dwarf.TagSubprogram && e.Tag != dwarf.TagInlinedSubroutine {
			continue
		}
		name, _ := e.Val(dwarf.AttrName).(string)
		if name == "" {
			continue
		}
		rs, rerr := s.dw.Ranges(e)
		if rerr != nil || len(rs) == 0 {
			continue
		}
		var validRanges [][2]uint64
		for _, rg := range rs {
			if rg[1] > rg[0] {
				validRanges = append(validRanges, rg)
			}
		}
		if len(validRanges) == 0 {
			continue
		}
		if e.Tag == dwarf.TagSubprogram {
			sub := dwSubprogram{name: name, ranges: validRanges, addrBase: cuAddrBase, cuLow: cuLow}
			if fb, ok := e.Val(dwarf.AttrFrameBase).([]byte); ok {
				sub.frameBase = append([]byte(nil), fb...)
			}
			if e.Children {
				sub.vars = s.collectVarsLocked(r, cuAddrBase, cuLow)
			}
			if len(sub.vars) > 0 {
				s.subs = append(s.subs, sub)
			}
		}
		for _, rg := range validRanges {
			s.ranges = append(s.ranges, dwRange{
				low: rg[0], high: rg[1], name: name, lr: curLR,
				inline: e.Tag == dwarf.TagInlinedSubroutine,
			})
			count++
			if count >= maxRanges {
				break
			}
		}
		if e.Tag == dwarf.TagInlinedSubroutine && e.Children {
			r.SkipChildren()
		}
		if count >= maxRanges {
			break
		}
	}
	sort.SliceStable(s.ranges, func(i, j int) bool {
		if s.ranges[i].low != s.ranges[j].low {
			return s.ranges[i].low < s.ranges[j].low
		}
		return s.ranges[i].high < s.ranges[j].high
	})
	s.prefixMax = make([]uint64, len(s.ranges))
	var maxHigh uint64
	for i, rg := range s.ranges {
		if rg.high > maxHigh {
			maxHigh = rg.high
		}
		s.prefixMax[i] = maxHigh
	}
}

// HasGoSymbols reports whether a Go pclntab was loaded.
func (s *BinarySymbolizer) HasGoTable() bool { return len(s.goTables) > 0 }

// SymbolAddress returns the link-time address of a named symbol from the
// symbol table, export table or Go pclntab.
func (s *BinarySymbolizer) SymbolAddress(name string) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.symbols {
		if e.name == name {
			return e.addr, true
		}
	}
	for _, e := range s.exports {
		if e.name == name {
			return e.addr, true
		}
	}
	for _, tab := range s.goTables {
		for _, fn := range tab.Funcs {
			if fn.Name == name {
				return fn.Entry, true
			}
		}
	}
	return 0, false
}

// FunctionEntry returns the link-time entry address of a named function found
// in the Go pclntab or symbol table.
func (s *BinarySymbolizer) FunctionEntry(name string) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, tab := range s.goTables {
		for _, fn := range tab.Funcs {
			if fn.Name == name {
				return fn.Entry, true
			}
		}
	}
	for _, sym := range s.symbols {
		if sym.name == name {
			return sym.addr, true
		}
	}
	return 0, false
}

// ResolveVA resolves a link-time virtual address inside the binary.
func (s *BinarySymbolizer) ResolveVA(addr uint64) (ResolvedFrame, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveLocked(addr)
}

// ResolveImageOffset resolves an address expressed as an offset (RVA) from the
// module's load base. It accounts for the binary's preferred image base so
// dumps and live debugger addresses from relocated modules resolve correctly.
func (s *BinarySymbolizer) ResolveImageOffset(offset uint64) (ResolvedFrame, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	candidates := []uint64{s.ImageBase + offset}
	if offset != candidates[0] {
		candidates = append(candidates, offset)
	}
	for _, cand := range candidates {
		if f, ok := s.resolveLocked(cand); ok {
			f.Offset = fmt.Sprintf("0x%x", offset)
			return f, true
		}
	}
	return ResolvedFrame{Address: fmt.Sprintf("0x%x", s.ImageBase+offset), Offset: fmt.Sprintf("0x%x", offset)}, false
}

func (s *BinarySymbolizer) resolveLocked(addr uint64) (ResolvedFrame, bool) {
	s.ensureIndexLocked()
	out := ResolvedFrame{Address: fmt.Sprintf("0x%x", addr)}
	if s.dw != nil {
		if f, ok := s.lookupDWARFLocked(addr); ok {
			f.Address = out.Address
			f.Source = "dwarf"
			f.Resolved = true
			return f, true
		}
	}
	for _, tab := range s.goTables {
		if fn := tab.PCToFunc(addr); fn != nil {
			file, line, fn2 := tab.PCToLine(addr)
			name := fn.Name
			if name == "" && fn2 != nil {
				name = fn2.Name
			}
			if name != "" || file != "" {
				out.Func = name
				out.File = file
				out.Line = line
				out.Source = "gosym"
				out.Resolved = true
				return out, true
			}
		}
	}
	if f, ok := s.lookupSymtabLocked(addr); ok {
		out.Func = f
		out.Source = "symtab"
		out.Resolved = true
		return out, true
	}
	if f, ok := lookupSortedSymbols(s.exports, addr); ok {
		out.Func = f
		out.Source = "export"
		out.Resolved = true
		return out, true
	}
	return out, false
}

func lookupSortedSymbols(entries []symEntry, addr uint64) (string, bool) {
	if len(entries) == 0 {
		return "", false
	}
	idx := sort.Search(len(entries), func(i int) bool { return entries[i].addr > addr }) - 1
	if idx < 0 {
		return "", false
	}
	sym := entries[idx]
	if addr-sym.addr > 1<<20 {
		return "", false
	}
	return sym.name, true
}

func (s *BinarySymbolizer) lookupDWARFLocked(pc uint64) (ResolvedFrame, bool) {
	// Find candidate subprogram ranges containing pc using the prefix-max
	// index, then pick the tightest range (innermost inline frame).
	idx := sort.Search(len(s.ranges), func(i int) bool { return s.ranges[i].low > pc }) - 1
	var hits []dwRange
	for i := idx; i >= 0; i-- {
		if i < len(s.prefixMax) && s.prefixMax[i] <= pc {
			break
		}
		rg := s.ranges[i]
		if rg.low <= pc && pc < rg.high {
			hits = append(hits, rg)
		}
	}
	var out ResolvedFrame
	if len(hits) > 0 {
		sort.SliceStable(hits, func(i, j int) bool {
			wi, wj := hits[i].high-hits[i].low, hits[j].high-hits[j].low
			if wi != wj {
				return wi < wj
			}
			return hits[i].inline && !hits[j].inline
		})
		out.Func = hits[0].name
		seen := map[string]bool{out.Func: true}
		for _, h := range hits[1:] {
			if !seen[h.name] && len(out.Inline) < 8 {
				seen[h.name] = true
				out.Inline = append(out.Inline, h.name)
			}
		}
		if file, line, col, ok := lineInfoLocked(hits[0].lr, pc); ok {
			out.File, out.Line, out.Column = file, line, col
		}
		return out, true
	}
	// No subprogram DIE covered pc; fall back to the CU line table alone.
	if file, line, col, ok := s.lineFromCUsLocked(pc); ok {
		out.File, out.Line, out.Column = file, line, col
		return out, true
	}
	return ResolvedFrame{}, false
}

func (s *BinarySymbolizer) lineFromCUsLocked(pc uint64) (string, int, int, bool) {
	for _, cu := range s.cus {
		if pc < cu.low || pc >= cu.high || cu.lr == nil {
			continue
		}
		if file, line, col, ok := lineInfoLocked(cu.lr, pc); ok {
			return file, line, col, true
		}
	}
	return "", 0, 0, false
}

func lineInfoLocked(lr *dwarf.LineReader, pc uint64) (string, int, int, bool) {
	if lr == nil {
		return "", 0, 0, false
	}
	var le dwarf.LineEntry
	if err := lr.SeekPC(pc, &le); err != nil {
		return "", 0, 0, false
	}
	file := ""
	if le.File != nil {
		file = le.File.Name
	}
	return file, le.Line, le.Column, file != "" || le.Line > 0
}

func (s *BinarySymbolizer) lookupSymtabLocked(addr uint64) (string, bool) {
	if len(s.symbols) == 0 {
		return "", false
	}
	idx := sort.Search(len(s.symbols), func(i int) bool { return s.symbols[i].addr > addr }) - 1
	if idx < 0 {
		return "", false
	}
	sym := s.symbols[idx]
	// Reject obviously distant symbols (likely padding/data, not functions).
	if addr-sym.addr > 1<<20 {
		return "", false
	}
	return sym.name, true
}

// SymbolizeAddresses resolves address tokens against one binary. Each token
// may be 0x-prefixed hex or decimal. When base is non-zero tokens are treated
// as runtime addresses in a module loaded at base.
func SymbolizeAddresses(path string, tokens []string, base uint64) (SymbolizationResult, error) {
	sym, err := OpenBinarySymbolizer(path)
	if err != nil {
		return SymbolizationResult{}, err
	}
	defer sym.Close()
	sym.EnsureIndex()
	result := SymbolizationResult{
		File:         filepath.ToSlash(path),
		Format:       sym.Format,
		Arch:         sym.Arch,
		ImageBase:    fmt.Sprintf("0x%x", sym.ImageBase),
		Entry:        fmt.Sprintf("0x%x", sym.Entry),
		HasDWARF:     sym.HasDWARF,
		HasGoSymbols: sym.HasGoTable(),
	}
	seen := map[string]bool{}
	const maxAddresses = 256
	for _, raw := range tokens {
		token := strings.TrimSpace(raw)
		if token == "" {
			continue
		}
		if len(result.Frames)+len(result.Unresolved) >= maxAddresses {
			result.Truncated = true
			break
		}
		key := strings.ToLower(token)
		if seen[key] {
			continue
		}
		seen[key] = true
		addr, ok := ParseAddressToken(token)
		if !ok {
			result.Unresolved = append(result.Unresolved, token)
			continue
		}
		var frame ResolvedFrame
		if base > 0 {
			if addr < base {
				result.Unresolved = append(result.Unresolved, token)
				continue
			}
			offset := addr - base
			frame, ok = sym.ResolveImageOffset(offset)
			frame.Offset = fmt.Sprintf("0x%x", offset)
		} else {
			frame, ok = sym.ResolveVA(addr)
		}
		if !ok {
			frame.Address = fmt.Sprintf("0x%x", addr)
			result.Unresolved = append(result.Unresolved, fmt.Sprintf("0x%x", addr))
			continue
		}
		frame.Index = len(result.Frames)
		result.Frames = append(result.Frames, frame)
	}
	resolved := len(result.Frames)
	total := resolved + len(result.Unresolved)
	result.Summary = fmt.Sprintf("%s (%s/%s): %d/%d addresses resolved natively", filepath.Base(path), sym.Format, sym.Arch, resolved, total)
	if sym.HasDWARF {
		result.Summary += " via DWARF"
	} else if sym.HasGoTable() {
		result.Summary += " via Go pclntab"
	}
	return result, nil
}

// HasSymtab reports whether a native symbol table contributed entries.
func (s *BinarySymbolizer) HasSymtab() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.symbols) > 0
}

// HasExports reports whether exported symbols were indexed (PE exports).
func (s *BinarySymbolizer) HasExports() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.exports) > 0
}

// ParseAddressToken parses a hex/decimal address and tolerates
// "module+0x123" or "+0x123" prefixes.
func ParseAddressToken(token string) (uint64, bool) {
	t := strings.TrimSpace(token)
	if idx := strings.LastIndex(t, "+"); idx >= 0 {
		t = t[idx+1:]
	}
	t = strings.TrimSpace(t)
	if t == "" {
		return 0, false
	}
	if strings.HasPrefix(t, "0x") || strings.HasPrefix(t, "0X") {
		v, err := strconv.ParseUint(t[2:], 16, 64)
		return v, err == nil
	}
	if v, err := strconv.ParseUint(t, 10, 64); err == nil {
		return v, true
	}
	if v, err := strconv.ParseUint(t, 16, 64); err == nil {
		return v, true
	}
	return 0, false
}
