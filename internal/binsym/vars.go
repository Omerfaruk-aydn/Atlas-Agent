package binsym

import (
	"debug/dwarf"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// RegisterReader returns the value of an x86-64 DWARF register number at a
// stopped frame. Register 4 is RSP, 5 is RBP, 6 RSI, 7 RDI and 0..3 are
// RAX, RDX, RCX, RBX; 8..15 are R8..R15.
type RegisterReader func(reg int) (uint64, bool)

// MemoryReader reads n bytes at a runtime address.
type MemoryReader func(addr uint64, n int) ([]byte, bool)

type dwarfVar struct {
	name     string
	typeOff  dwarf.Offset
	param    bool
	loc      any
	addrBase uint64
	cuLow    uint64
}

type dwSubprogram struct {
	name      string
	ranges    [][2]uint64
	frameBase []byte
	vars      []dwarfVar
	addrBase  uint64
	cuLow     uint64
}

// collectVarsLocked reads variables and formal parameters from a
// subprogram's child DIEs, including nested lexical blocks.
func (s *BinarySymbolizer) collectVarsLocked(r *dwarf.Reader, addrBase, cuLow uint64) []dwarfVar {
	var out []dwarfVar
	depth := 0
	for {
		e, err := r.Next()
		if err != nil || e == nil {
			break
		}
		if e.Tag == 0 {
			if depth == 0 {
				break
			}
			depth--
			continue
		}
		switch e.Tag {
		case dwarf.TagVariable, dwarf.TagFormalParameter:
			name, _ := e.Val(dwarf.AttrName).(string)
			if name == "" || strings.HasPrefix(name, "~") || strings.HasPrefix(name, ".") {
				break
			}
			off, ok := e.Val(dwarf.AttrType).(dwarf.Offset)
			if !ok {
				break
			}
			loc := e.Val(dwarf.AttrLocation)
			if loc == nil {
				break
			}
			out = append(out, dwarfVar{
				name: name, typeOff: off,
				param: e.Tag == dwarf.TagFormalParameter, loc: loc,
				addrBase: addrBase, cuLow: cuLow,
			})
		}
		if e.Children {
			depth++
		}
	}
	return out
}

func dwarfUint(v any) uint64 {
	switch x := v.(type) {
	case uint64:
		return x
	case int64:
		return uint64(x)
	case int:
		return uint64(x)
	}
	return 0
}

// Value is one evaluated variable or expression result.
type Value struct {
	Name    string
	Type    string
	Display string

	IsBool   bool
	Bool     bool
	IsInt    bool
	Int      int64
	IsUint   bool
	Uint     uint64
	IsString bool
	String   string
	IsNil    bool
}

// NamedValue pairs a source variable name with its value.
type NamedValue struct {
	Name  string
	Value Value
}

// Text returns the value as plain text (strings unquoted, everything else
// formatted for display).
func (v Value) Text() string {
	if v.IsString {
		return v.String
	}
	if v.IsNil {
		return "<nil>"
	}
	return v.Display
}

// Truthy interprets the value as a boolean condition.
func (v Value) Truthy() bool {
	switch {
	case v.IsBool:
		return v.Bool
	case v.IsInt:
		return v.Int != 0
	case v.IsUint:
		return v.Uint != 0
	case v.IsNil:
		return false
	case v.IsString:
		return v.String != ""
	}
	return false
}

// FrameVars evaluates DWARF variables and expressions for one stopped frame.
type FrameVars struct {
	sym  *BinarySymbolizer
	sub  dwSubprogram
	pc   uint64
	cfa  uint64
	regs RegisterReader
	mem  MemoryReader
}

// FrameVariables binds the DWARF variables of the function containing pc to
// a frame context. cfa is the frame's canonical frame address; regs and mem
// read the stopped process.
func (s *BinarySymbolizer) FrameVariables(pc, cfa uint64, regs RegisterReader, mem MemoryReader) *FrameVars {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureIndexLocked()
	fv := &FrameVars{sym: s, pc: pc, cfa: cfa, regs: regs, mem: mem}
	tight := uint64(0)
	for i := range s.subs {
		sub := &s.subs[i]
		for _, rg := range sub.ranges {
			if pc >= rg[0] && pc < rg[1] {
				if tight == 0 || rg[1]-rg[0] < tight {
					fv.sub = *sub
					tight = rg[1] - rg[0]
				}
			}
		}
	}
	return fv
}

// Locals returns the readable variables and parameters in the current
// function at the frame's PC.
func (f *FrameVars) Locals() []NamedValue {
	if f.sub.name == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []NamedValue
	for i := range f.sub.vars {
		v := &f.sub.vars[i]
		if seen[v.name] {
			continue
		}
		tv, ok := f.lookup(v.name)
		if !ok {
			continue
		}
		val, ok := f.format(tv, 0)
		if !ok {
			continue
		}
		seen[v.name] = true
		out = append(out, NamedValue{Name: v.name, Value: val})
	}
	return out
}

// Eval parses and evaluates an expression against the frame's variables.
func (f *FrameVars) Eval(expr string) (Value, error) {
	p := &exprParser{src: expr, fv: f}
	p.next()
	if p.tok.kind == tokEOF {
		return Value{}, errors.New("empty expression")
	}
	v, err := p.parseBinary(0)
	if err != nil {
		return Value{}, err
	}
	if p.tok.kind != tokEOF {
		return Value{}, fmt.Errorf("unexpected %q in expression", p.tok.text)
	}
	val, ok := f.format(v, 0)
	if !ok {
		return Value{}, errors.New("value is not available at this location")
	}
	return val, nil
}

// --- DWARF location expression evaluation ---

type locStruct struct {
	addr    uint64
	reg     int // -1 when the value lives in memory
	hasReg  bool
	literal bool
}

func (f *FrameVars) locationExpr(v *dwarfVar) []byte {
	switch loc := v.loc.(type) {
	case []byte:
		return loc
	case int64:
		return f.sym.locListExpr(v.addrBase, v.cuLow, uint64(loc), f.pc)
	case uint64:
		return f.sym.locListExpr(v.addrBase, v.cuLow, loc, f.pc)
	case uint16:
		return f.sym.locListExpr(v.addrBase, v.cuLow, uint64(loc), f.pc)
	case uint32:
		return f.sym.locListExpr(v.addrBase, v.cuLow, uint64(loc), f.pc)
	case int:
		return f.sym.locListExpr(v.addrBase, v.cuLow, uint64(loc), f.pc)
	}
	return nil
}

// locListExpr resolves a DWARF5 .debug_loclists reference at pc.
func (s *BinarySymbolizer) locListExpr(addrBase, cuLow, idx, pc uint64) []byte {
	data := s.debugLoclists
	if len(data) < 12 {
		return nil
	}
	entry := idx
	offCount := binary.LittleEndian.Uint32(data[8:12])
	tableStart := uint64(12) + uint64(offCount)*4
	if offCount > 0 {
		if idx < uint64(offCount) {
			rel := uint64(binary.LittleEndian.Uint32(data[12+idx*4 : 12+idx*4+4]))
			cands := []uint64{tableStart + rel, rel + 12, rel}
			found := false
			for _, cand := range cands {
				if int(cand) < len(data) && data[cand] <= 0x08 {
					entry = cand
					found = true
					break
				}
			}
			if !found {
				entry = tableStart + rel
			}
		} else {
			entry = idx
		}
	}
	if int(entry) >= len(data) {
		return nil
	}
	addrSize := int(data[6])
	if addrSize == 0 {
		addrSize = 8
	}
	base := cuLow
	addrAt := func(index uint64) uint64 {
		off := addrBase + index*uint64(addrSize)
		if int(off)+addrSize > len(s.debugAddr) {
			return 0
		}
		return readAddr(s.debugAddr[off:int(off)+addrSize], addrSize)
	}
	off := int(entry)
	var defaultExpr []byte
	for off < len(data) {
		code := data[off]
		off++
		readULEB := func() (uint64, bool) {
			v, n := uleb128(data[off:])
			if n <= 0 {
				return 0, false
			}
			off += n
			return v, true
		}
		readBlob := func() ([]byte, bool) {
			n, ok := readULEB()
			if !ok || int(n) > len(data)-off {
				return nil, false
			}
			b := data[off : off+int(n)]
			off += int(n)
			return b, true
		}
		readAddrField := func() (uint64, bool) {
			if off+addrSize > len(data) {
				return 0, false
			}
			v := readAddr(data[off:off+addrSize], addrSize)
			off += addrSize
			return v, true
		}
		switch code {
		case 0x00:
			return defaultExpr
		case 0x01:
			idx2, ok := readULEB()
			if !ok {
				return nil
			}
			base = addrAt(idx2)
		case 0x02:
			a, ok1 := readULEB()
			b, ok2 := readULEB()
			if !ok1 || !ok2 {
				return nil
			}
			expr, ok := readBlob()
			if !ok {
				return nil
			}
			start, end := addrAt(a), addrAt(b)
			if pc >= start && pc < end {
				return expr
			}
		case 0x03:
			a, ok1 := readULEB()
			ln, ok2 := readULEB()
			if !ok1 || !ok2 {
				return nil
			}
			expr, ok := readBlob()
			if !ok {
				return nil
			}
			start := addrAt(a)
			if pc >= start && pc < start+ln {
				return expr
			}
		case 0x04:
			a, ok1 := readULEB()
			b, ok2 := readULEB()
			if !ok1 || !ok2 {
				return nil
			}
			expr, ok := readBlob()
			if !ok {
				return nil
			}
			start, end := base+a, base+b
			if pc >= start && pc < end {
				return expr
			}
		case 0x05:
			expr, ok := readBlob()
			if !ok {
				return nil
			}
			defaultExpr = expr
		case 0x06:
			a, ok := readAddrField()
			if !ok {
				return nil
			}
			base = a
		case 0x07:
			start, ok1 := readAddrField()
			end, ok2 := readAddrField()
			if !ok1 || !ok2 {
				return nil
			}
			expr, ok := readBlob()
			if !ok {
				return nil
			}
			if pc >= start && pc < end {
				return expr
			}
		case 0x08:
			start, ok1 := readAddrField()
			ln, ok2 := readULEB()
			if !ok1 || !ok2 {
				return nil
			}
			expr, ok := readBlob()
			if !ok {
				return nil
			}
			if pc >= start && pc < start+ln {
				return expr
			}
		default:
			return nil
		}
	}
	return defaultExpr
}

func readAddr(b []byte, size int) uint64 {
	switch size {
	case 4:
		if len(b) >= 4 {
			return uint64(binary.LittleEndian.Uint32(b[:4]))
		}
	case 8:
		if len(b) >= 8 {
			return binary.LittleEndian.Uint64(b[:8])
		}
	}
	var v uint64
	for i := len(b) - 1; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v
}

func uleb128(b []byte) (uint64, int) {
	var out uint64
	var shift uint
	for i := 0; i < len(b) && i < 10; i++ {
		c := b[i]
		out |= uint64(c&0x7f) << shift
		if c&0x80 == 0 {
			return out, i + 1
		}
		shift += 7
	}
	return 0, 0
}

func sleb128(b []byte) (int64, int) {
	var out int64
	var shift uint
	for i := 0; i < len(b) && i < 10; i++ {
		c := b[i]
		out |= int64(c&0x7f) << shift
		shift += 7
		if c&0x80 == 0 {
			if c&0x40 != 0 && shift < 64 {
				out |= ^int64(0) << shift
			}
			return out, i + 1
		}
	}
	return 0, 0
}

// evalLocationExpr evaluates a DWARF location expression to either a memory
// address, a register number or a literal stack value.
func (f *FrameVars) evalLocationExpr(expr []byte) (locStruct, bool) {
	if len(expr) == 0 {
		return locStruct{}, false
	}
	var stack []uint64
	cfa := f.cfa
	push := func(v uint64) { stack = append(stack, v) }
	pop := func() (uint64, bool) {
		if len(stack) == 0 {
			return 0, false
		}
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		return v, true
	}
	regResult := -1
	stackValue := false
	off := 0
	for off < len(expr) {
		op := expr[off]
		off++
		switch {
		case op == 0x03: // DW_OP_addr
			if off+8 > len(expr) {
				return locStruct{}, false
			}
			push(binary.LittleEndian.Uint64(expr[off : off+8]))
			off += 8
		case op == 0x06: // DW_OP_deref
			a, ok := pop()
			if !ok {
				return locStruct{}, false
			}
			b, mok := f.mem(a, 8)
			if !mok {
				return locStruct{}, false
			}
			push(binary.LittleEndian.Uint64(b))
		case op == 0x08 || op == 0x09:
			if off >= len(expr) {
				return locStruct{}, false
			}
			v := uint64(expr[off])
			off++
			if op == 0x09 && expr[off-1]&0x80 != 0 {
				push(uint64(int64(int8(expr[off-1]))))
			} else {
				push(v)
			}
		case op >= 0x0a && op <= 0x0f:
			size := 1 << (op - 0x0a)
			if op == 0x0b || op == 0x0d || op == 0x0f {
				size = 1 << (op - 0x0b)
			}
			if off+size > len(expr) {
				return locStruct{}, false
			}
			var v uint64
			for i := 0; i < size; i++ {
				v |= uint64(expr[off+i]) << (8 * i)
			}
			signed := op == 0x0b || op == 0x0d || op == 0x0f
			if signed && size < 8 {
				signBit := uint64(1) << (8*size - 1)
				if v&signBit != 0 {
					v |= ^((uint64(1) << (8 * size)) - 1)
				}
			}
			off += size
			push(v)
		case op == 0x10 || op == 0x11: // constu/consts uleb/sleb
			var v uint64
			var n int
			if op == 0x10 {
				v, n = uleb128(expr[off:])
			} else {
				sv, sn := sleb128(expr[off:])
				v, n = uint64(sv), sn
			}
			if n <= 0 {
				return locStruct{}, false
			}
			off += n
			push(v)
		case op == 0x1a: // drop
			_, _ = pop()
		case op == 0x23, op == 0x25, op == 0x26, op == 0x27, op == 0x28, op == 0x29, op == 0x2a, op == 0x2b, op == 0x2e, op == 0x2f, op == 0x30:
			b, ok1 := pop()
			a, ok2 := pop()
			if !ok1 || !ok2 {
				return locStruct{}, false
			}
			var r uint64
			switch op {
			case 0x23:
				r = a + b
			case 0x25:
				r = a - b
			case 0x26:
				if b != 0 {
					r = a % b
				}
			case 0x27:
				r = a * b
			case 0x28:
				if b != 0 {
					r = a / b
				}
			case 0x29:
				r = a & b
			case 0x2a:
				r = a | b
			case 0x2b:
				r = a ^ b
			case 0x2e:
				if b >= 64 {
					r = 0
				} else {
					r = a << b
				}
			case 0x2f:
				if b >= 64 {
					r = 0
				} else {
					r = a >> b
				}
			case 0x30:
				if b >= 64 {
					if int64(a) < 0 {
						r = ^uint64(0)
					}
				} else {
					r = uint64(int64(a) >> b)
				}
			}
			push(r)
		case op == 0x24: // plus_uconst
			v, n := uleb128(expr[off:])
			if n <= 0 {
				return locStruct{}, false
			}
			off += n
			a, ok := pop()
			if !ok {
				return locStruct{}, false
			}
			push(a + v)
		case op == 0x2c:
			a, ok := pop()
			if !ok {
				return locStruct{}, false
			}
			push(uint64(-int64(a)))
		case op == 0x2d:
			a, ok := pop()
			if !ok {
				return locStruct{}, false
			}
			push(^a)
		case op >= 0x50 && op <= 0x6f:
			regResult = int(op - 0x50)
		case op >= 0x70 && op <= 0x8f:
			sv, n := sleb128(expr[off:])
			if n <= 0 {
				return locStruct{}, false
			}
			off += n
			rv, ok := f.regs(int(op - 0x70))
			if !ok {
				return locStruct{}, false
			}
			push(rv + uint64(sv))
		case op == 0x90: // regx
			v, n := uleb128(expr[off:])
			if n <= 0 {
				return locStruct{}, false
			}
			off += n
			regResult = int(v)
		case op == 0x91: // fbreg
			sv, n := sleb128(expr[off:])
			if n <= 0 {
				return locStruct{}, false
			}
			off += n
			push(uint64(int64(cfa) + sv))
		case op == 0x92: // bregx
			v, n := uleb128(expr[off:])
			if n <= 0 {
				return locStruct{}, false
			}
			off += n
			sv, n2 := sleb128(expr[off:])
			if n2 <= 0 {
				return locStruct{}, false
			}
			off += n2
			rv, ok := f.regs(int(v))
			if !ok {
				return locStruct{}, false
			}
			push(rv + uint64(sv))
		case op == 0x96: // nop
		case op == 0x9c: // call_frame_cfa
			push(cfa)
		case op == 0x9f: // stack_value
			stackValue = true
		default:
			return locStruct{}, false
		}
	}
	if regResult >= 0 {
		return locStruct{reg: regResult, hasReg: true}, true
	}
	if stackValue {
		if len(stack) == 0 {
			return locStruct{}, false
		}
		return locStruct{addr: stack[len(stack)-1], literal: true}, true
	}
	if len(stack) == 0 {
		return locStruct{}, false
	}
	return locStruct{addr: stack[len(stack)-1], reg: -1}, true
}

// --- typed value handling ---

type evalVal struct {
	typ    dwarf.Type
	addr   uint64
	isAddr bool
	reg    int
	isReg  bool
	imm    *immValue
}

type immValue struct {
	signedSet bool
	signed    int64
	uintSet   bool
	uint      uint64
	floatSet  bool
	float     float64
	boolSet   bool
	boolean   bool
	strSet    bool
	str       string
	nilSet    bool
}

func synthInt() dwarf.Type {
	return &dwarf.IntType{BasicType: dwarf.BasicType{
		CommonType: dwarf.CommonType{Name: "int", ByteSize: 8}, BitSize: 64,
	}}
}

func synthUint() dwarf.Type {
	return &dwarf.UintType{BasicType: dwarf.BasicType{
		CommonType: dwarf.CommonType{Name: "uint", ByteSize: 8}, BitSize: 64,
	}}
}

func synthBool() dwarf.Type {
	return &dwarf.BoolType{BasicType: dwarf.BasicType{
		CommonType: dwarf.CommonType{Name: "bool", ByteSize: 1}, BitSize: 8,
	}}
}

func synthString() dwarf.Type {
	return &dwarf.StructType{
		CommonType: dwarf.CommonType{Name: "string", ByteSize: 16},
		StructName: "string", Kind: "struct",
		Field: []*dwarf.StructField{
			{Name: "str", Type: &dwarf.PtrType{CommonType: dwarf.CommonType{Name: "*uint8", ByteSize: 8}, Type: &dwarf.UintType{BasicType: dwarf.BasicType{CommonType: dwarf.CommonType{Name: "uint8", ByteSize: 1}, BitSize: 8}}}},
			{Name: "len", Type: synthInt()},
		},
	}
}

func synthNil() dwarf.Type {
	return &dwarf.PtrType{CommonType: dwarf.CommonType{Name: "nil", ByteSize: 8}}
}

func derefType(t dwarf.Type) dwarf.Type {
	for i := 0; i < 16 && t != nil; i++ {
		switch x := t.(type) {
		case *dwarf.TypedefType:
			t = x.Type
		case *dwarf.QualType:
			t = x.Type
		default:
			return t
		}
	}
	return t
}

func (f *FrameVars) lookup(name string) (evalVal, bool) {
	for i := len(f.sub.vars) - 1; i >= 0; i-- {
		v := &f.sub.vars[i]
		if v.name != name {
			continue
		}
		expr := f.locationExpr(v)
		loc, ok := f.evalLocationExpr(expr)
		if !ok {
			continue
		}
		t, err := f.sym.typeAt(v.typeOff)
		if err != nil || t == nil {
			continue
		}
		if loc.hasReg {
			return evalVal{typ: t, reg: loc.reg, isReg: true}, true
		}
		if loc.literal {
			return evalVal{typ: t, imm: &immValue{uintSet: true, uint: loc.addr}}, true
		}
		return evalVal{typ: t, addr: loc.addr, isAddr: true}, true
	}
	return evalVal{}, false
}

func (s *BinarySymbolizer) typeAt(off dwarf.Offset) (dwarf.Type, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dw.Type(off)
}

func (f *FrameVars) readBytes(v evalVal, size int) ([]byte, bool) {
	if size <= 0 || size > 4096 {
		return nil, false
	}
	if v.imm != nil {
		out := make([]byte, size)
		u := v.imm.uint
		if v.imm.signedSet {
			u = uint64(v.imm.signed)
		}
		for i := 0; i < size && i < 8; i++ {
			out[i] = byte(u >> (8 * i))
		}
		return out, true
	}
	if v.isReg {
		rv, ok := f.regs(v.reg)
		if !ok {
			return nil, false
		}
		out := make([]byte, size)
		for i := 0; i < size && i < 8; i++ {
			out[i] = byte(rv >> (8 * i))
		}
		return out, true
	}
	if !v.isAddr {
		return nil, false
	}
	return f.mem(v.addr, size)
}

func (f *FrameVars) readUint(v evalVal, size int) (uint64, bool) {
	if v.imm != nil {
		if v.imm.uintSet {
			return v.imm.uint, true
		}
		if v.imm.signedSet {
			return uint64(v.imm.signed), true
		}
		if v.imm.boolSet && v.imm.boolean {
			return 1, true
		}
		return 0, true
	}
	if v.isReg {
		rv, ok := f.regs(v.reg)
		if !ok {
			return 0, false
		}
		mask := uint64(1) << uint(minInt(size*8, 64))
		if size >= 8 {
			return rv, true
		}
		return rv & (mask - 1), true
	}
	b, ok := f.readBytes(v, size)
	if !ok {
		return 0, false
	}
	var u uint64
	for i := size - 1; i >= 0; i-- {
		u = u<<8 | uint64(b[i])
	}
	return u, true
}

func (f *FrameVars) readSigned(v evalVal, size int) (int64, bool) {
	u, ok := f.readUint(v, size)
	if !ok {
		return 0, false
	}
	if size < 8 {
		signBit := uint64(1) << (uint(size)*8 - 1)
		if u&signBit != 0 {
			u |= ^((uint64(1) << (uint(size) * 8)) - 1)
		}
	}
	return int64(u), true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func typeDisplayName(t dwarf.Type) string {
	if t == nil {
		return ""
	}
	if c := t.Common(); c != nil && c.Name != "" {
		return c.Name
	}
	return t.String()
}

func (f *FrameVars) format(v evalVal, depth int) (Value, bool) {
	t := v.typ
	if t == nil {
		return Value{}, false
	}
	if v.imm != nil {
		if v.imm.nilSet {
			return Value{Type: typeDisplayName(t), Display: "nil", IsNil: true}, true
		}
		if v.imm.boolSet {
			disp := "false"
			if v.imm.boolean {
				disp = "true"
			}
			return Value{Type: "bool", Display: disp, IsBool: true, Bool: v.imm.boolean}, true
		}
		if v.imm.strSet {
			return Value{Type: "string", Display: strconv.Quote(v.imm.str), IsString: true, String: v.imm.str}, true
		}
		if v.imm.floatSet {
			return Value{Type: typeDisplayName(t), Display: strconv.FormatFloat(v.imm.float, 'g', -1, 64)}, true
		}
		if v.imm.signedSet {
			return Value{Type: typeDisplayName(t), Display: strconv.FormatInt(v.imm.signed, 10), IsInt: true, Int: v.imm.signed}, true
		}
		if v.imm.uintSet {
			return Value{Type: typeDisplayName(t), Display: strconv.FormatUint(v.imm.uint, 10), IsUint: true, Uint: v.imm.uint}, true
		}
	}
	base := derefType(t)
	name := typeDisplayName(t)
	if c := base.Common(); name == "" && c != nil {
		name = c.Name
	}
	if name == "" {
		name = base.String()
	}
	// Go string: 16-byte struct with str/len fields (or already named string).
	if st, ok := base.(*dwarf.StructType); ok {
		if isGoString(st) {
			ptr, ok1 := f.structFieldUint(v, st, "str", 8)
			ln, ok2 := f.structFieldUint(v, st, "len", 8)
			if !ok1 || !ok2 {
				return Value{Type: name, Display: "<unavailable>"}, true
			}
			n := int(ln)
			if n < 0 {
				n = 0
			}
			if n > 512 {
				n = 512
			}
			var text []byte
			if n > 0 && ptr != 0 {
				if b, ok := f.mem(ptr, n); ok {
					text = b
				}
			}
			s := string(text)
			disp := strconv.Quote(s)
			if int(ln) > len(text) {
				disp += "..."
			}
			return Value{Type: "string", Display: disp, IsString: true, String: s}, true
		}
		if isGoSlice(st) {
			return f.formatSlice(v, st, name, depth), true
		}
		if depth >= 3 {
			return Value{Type: name, Display: name + "{...}"}, true
		}
		var parts []string
		for i, fld := range st.Field {
			if i >= 8 {
				parts = append(parts, "...")
				break
			}
			fv := evalVal{typ: fld.Type, addr: v.addr + uint64(fld.ByteOffset), isAddr: true}
			if v.isReg {
				// A register-held struct is unusual; read into a synthetic address is not possible.
				parts = append(parts, fld.Name+": <register>")
				continue
			}
			fval, ok := f.format(fv, depth+1)
			if !ok {
				parts = append(parts, fld.Name+": <unavailable>")
				continue
			}
			parts = append(parts, fld.Name+": "+fval.Display)
		}
		return Value{Type: name, Display: name + "{" + strings.Join(parts, ", ") + "}"}, true
	}
	if _, ok := base.(*dwarf.BoolType); ok {
		u, rok := f.readUint(v, 1)
		if !rok {
			return Value{Type: name, Display: "<unavailable>"}, true
		}
		b := u != 0
		disp := "false"
		if b {
			disp = "true"
		}
		return Value{Type: name, Display: disp, IsBool: true, Bool: b}, true
	}
	if _, ok := base.(*dwarf.IntType); ok {
		size := int(base.Size())
		if size <= 0 || size > 8 {
			size = 8
		}
		iv, rok := f.readSigned(v, size)
		if !rok {
			return Value{Type: name, Display: "<unavailable>"}, true
		}
		return Value{Type: name, Display: strconv.FormatInt(iv, 10), IsInt: true, Int: iv}, true
	}
	if _, ok := base.(*dwarf.UintType); ok {
		size := int(base.Size())
		if size <= 0 || size > 8 {
			size = 8
		}
		uv, rok := f.readUint(v, size)
		if !rok {
			return Value{Type: name, Display: "<unavailable>"}, true
		}
		return Value{Type: name, Display: strconv.FormatUint(uv, 10), IsUint: true, Uint: uv}, true
	}
	if _, ok := base.(*dwarf.CharType); ok {
		iv, rok := f.readSigned(v, 1)
		if !rok {
			return Value{Type: name, Display: "<unavailable>"}, true
		}
		return Value{Type: name, Display: strconv.FormatInt(iv, 10), IsInt: true, Int: iv}, true
	}
	if ft, ok := base.(*dwarf.FloatType); ok {
		size := int(base.Size())
		u, rok := f.readUint(v, size)
		if !rok {
			return Value{Type: name, Display: "<unavailable>"}, true
		}
		var fv float64
		switch ft.BitSize {
		case 32:
			fv = float64(math.Float32frombits(uint32(u)))
		default:
			fv = math.Float64frombits(u)
		}
		return Value{Type: name, Display: strconv.FormatFloat(fv, 'g', -1, 64)}, true
	}
	if _, ok := base.(*dwarf.PtrType); ok {
		u, rok := f.readUint(v, 8)
		if !rok {
			return Value{Type: name, Display: "<unavailable>"}, true
		}
		if u == 0 {
			return Value{Type: name, Display: "nil", IsNil: true}, true
		}
		return Value{Type: name, Display: fmt.Sprintf("0x%x", u)}, true
	}
	if at, ok := base.(*dwarf.ArrayType); ok {
		return f.formatArray(v, at, name, depth), true
	}
	// func, chan, map, interface and unknown kinds: show the first word.
	u, rok := f.readUint(v, 8)
	if !rok {
		return Value{Type: name, Display: "<unavailable>"}, true
	}
	return Value{Type: name, Display: fmt.Sprintf("%s(0x%x)", name, u)}, true
}

func isGoString(st *dwarf.StructType) bool {
	if st == nil || len(st.Field) != 2 {
		return false
	}
	a, b := st.Field[0].Name, st.Field[1].Name
	return a == "str" && b == "len"
}

func isGoSlice(st *dwarf.StructType) bool {
	if st == nil || len(st.Field) != 3 {
		return false
	}
	return st.Field[0].Name == "array" && st.Field[1].Name == "len" && st.Field[2].Name == "cap"
}

func (f *FrameVars) structFieldUint(v evalVal, st *dwarf.StructType, name string, size int) (uint64, bool) {
	for _, fld := range st.Field {
		if fld.Name != name {
			continue
		}
		fv := evalVal{typ: fld.Type, addr: v.addr + uint64(fld.ByteOffset), isAddr: true}
		return f.readUint(fv, size)
	}
	return 0, false
}

func (f *FrameVars) formatSlice(v evalVal, st *dwarf.StructType, name string, depth int) Value {
	ptr, ok1 := f.structFieldUint(v, st, "array", 8)
	ln, ok2 := f.structFieldUint(v, st, "len", 8)
	if !ok1 || !ok2 {
		return Value{Type: name, Display: "<unavailable>"}
	}
	if ln > 1<<20 {
		ln = 1 << 20
	}
	var elemType dwarf.Type
	for _, fld := range st.Field {
		if fld.Name == "array" {
			if pt, ok := derefType(fld.Type).(*dwarf.PtrType); ok {
				elemType = pt.Type
			}
		}
	}
	if elemType == nil || depth >= 2 {
		return Value{Type: name, Display: fmt.Sprintf("%s(len=%d)", name, ln)}
	}
	var parts []string
	count := int(ln)
	if count > 8 {
		count = 8
	}
	for i := 0; i < count; i++ {
		ev := evalVal{typ: elemType, addr: ptr + uint64(i)*uint64(maxInt(int(elemType.Size()), 1)), isAddr: true}
		if val, ok := f.format(ev, depth+1); ok {
			parts = append(parts, val.Display)
		} else {
			parts = append(parts, "?")
		}
	}
	if int(ln) > count {
		parts = append(parts, "...")
	}
	return Value{Type: name, Display: name + "{" + strings.Join(parts, ", ") + "}"}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (f *FrameVars) formatArray(v evalVal, at *dwarf.ArrayType, name string, depth int) Value {
	count := at.Count
	if count < 0 {
		count = 0
	}
	if count > 1<<20 {
		count = 1 << 20
	}
	if depth >= 2 {
		return Value{Type: name, Display: fmt.Sprintf("%s(len=%d)", name, count)}
	}
	var parts []string
	show := int(count)
	if show > 8 {
		show = 8
	}
	stride := int(at.Type.Size())
	if at.StrideBitSize > 0 {
		stride = int(at.StrideBitSize / 8)
	}
	if stride <= 0 {
		stride = 1
	}
	for i := 0; i < show; i++ {
		ev := evalVal{typ: at.Type, addr: v.addr + uint64(i*stride), isAddr: true}
		if val, ok := f.format(ev, depth+1); ok {
			parts = append(parts, val.Display)
		} else {
			parts = append(parts, "?")
		}
	}
	if int(count) > show {
		parts = append(parts, "...")
	}
	return Value{Type: name, Display: name + "{" + strings.Join(parts, ", ") + "}"}
}

// --- expression parser ---

type exprTokKind int

const (
	tokEOF exprTokKind = iota
	tokIdent
	tokNumber
	tokString
	tokOp
)

type exprTok struct {
	kind exprTokKind
	text string
}

type exprParser struct {
	src string
	pos int
	tok exprTok
	fv  *FrameVars
}

func (p *exprParser) next() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t' || p.src[p.pos] == '\n') {
		p.pos++
	}
	if p.pos >= len(p.src) {
		p.tok = exprTok{kind: tokEOF}
		return
	}
	c := p.src[p.pos]
	switch {
	case c == '"':
		start := p.pos
		p.pos++
		for p.pos < len(p.src) {
			if p.src[p.pos] == '\\' {
				p.pos += 2
				continue
			}
			if p.src[p.pos] == '"' {
				p.pos++
				break
			}
			p.pos++
		}
		p.tok = exprTok{kind: tokString, text: p.src[start:p.pos]}
	case unicode.IsLetter(rune(c)) || c == '_':
		start := p.pos
		for p.pos < len(p.src) {
			r := rune(p.src[p.pos])
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
				break
			}
			p.pos++
		}
		p.tok = exprTok{kind: tokIdent, text: p.src[start:p.pos]}
	case unicode.IsDigit(rune(c)):
		start := p.pos
		for p.pos < len(p.src) {
			r := rune(p.src[p.pos])
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '_' {
				break
			}
			p.pos++
		}
		p.tok = exprTok{kind: tokNumber, text: p.src[start:p.pos]}
	default:
		two := ""
		if p.pos+1 < len(p.src) {
			two = p.src[p.pos : p.pos+2]
		}
		switch two {
		case "==", "!=", "<=", ">=", "&&", "||", "<<", ">>":
			p.pos += 2
			p.tok = exprTok{kind: tokOp, text: two}
			return
		}
		p.pos++
		p.tok = exprTok{kind: tokOp, text: string(c)}
	}
}

func (p *exprParser) parseBinary(minPrec int) (evalVal, error) {
	left, err := p.parseUnary()
	if err != nil {
		return evalVal{}, err
	}
	for p.tok.kind == tokOp {
		prec := binaryPrec(p.tok.text)
		if prec < minPrec {
			break
		}
		op := p.tok.text
		p.next()
		right, err := p.parseBinary(prec + 1)
		if err != nil {
			return evalVal{}, err
		}
		left, err = p.fv.applyBinary(op, left, right)
		if err != nil {
			return evalVal{}, err
		}
	}
	return left, nil
}

func binaryPrec(op string) int {
	switch op {
	case "||":
		return 1
	case "&&":
		return 2
	case "==", "!=":
		return 3
	case "<", "<=", ">", ">=":
		return 4
	case "+", "-":
		return 5
	case "*", "/", "%":
		return 6
	case "<<", ">>":
		return 7
	}
	return -1
}

func (p *exprParser) parseUnary() (evalVal, error) {
	if p.tok.kind == tokOp {
		op := p.tok.text
		switch op {
		case "-", "!", "*", "&":
			p.next()
			v, err := p.parseUnary()
			if err != nil {
				return evalVal{}, err
			}
			return p.applyUnary(op, v)
		}
	}
	return p.parsePostfix()
}

func (p *exprParser) parsePostfix() (evalVal, error) {
	v, err := p.parsePrimary()
	if err != nil {
		return evalVal{}, err
	}
	for p.tok.kind == tokOp && (p.tok.text == "." || p.tok.text == "[") {
		if p.tok.text == "." {
			p.next()
			if p.tok.kind != tokIdent {
				return evalVal{}, errors.New("expected field name after '.'")
			}
			name := p.tok.text
			p.next()
			v, err = p.field(v, name)
			if err != nil {
				return evalVal{}, err
			}
			continue
		}
		p.next()
		idx, err := p.parseBinary(0)
		if err != nil {
			return evalVal{}, err
		}
		if p.tok.kind != tokOp || p.tok.text != "]" {
			return evalVal{}, errors.New("expected ']'")
		}
		p.next()
		v, err = p.index(v, idx)
		if err != nil {
			return evalVal{}, err
		}
	}
	return v, nil
}

func (p *exprParser) parsePrimary() (evalVal, error) {
	switch p.tok.kind {
	case tokEOF:
		return evalVal{}, errors.New("unexpected end of expression")
	case tokNumber:
		text := strings.ReplaceAll(p.tok.text, "_", "")
		p.next()
		if strings.ContainsAny(text, ".eE") && !strings.HasPrefix(strings.ToLower(text), "0x") {
			fv, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return evalVal{}, fmt.Errorf("invalid number %q", text)
			}
			return evalVal{typ: synthFloat(), imm: &immValue{floatSet: true, float: fv}}, nil
		}
		u, err := strconv.ParseUint(text, 0, 64)
		if err != nil {
			return evalVal{}, fmt.Errorf("invalid number %q", text)
		}
		return evalVal{typ: synthInt(), imm: &immValue{signedSet: true, signed: int64(u), uintSet: true, uint: u}}, nil
	case tokString:
		raw := p.tok.text
		p.next()
		s, err := strconv.Unquote(raw)
		if err != nil {
			return evalVal{}, fmt.Errorf("invalid string literal")
		}
		return evalVal{typ: synthString(), imm: &immValue{strSet: true, str: s}}, nil
	case tokIdent:
		name := p.tok.text
		p.next()
		switch name {
		case "true", "false":
			return evalVal{typ: synthBool(), imm: &immValue{boolSet: true, boolean: name == "true"}}, nil
		case "nil":
			return evalVal{typ: synthNil(), imm: &immValue{nilSet: true, uintSet: true, uint: 0}}, nil
		case "len":
			if p.tok.kind == tokOp && p.tok.text == "(" {
				p.next()
				arg, err := p.parseBinary(0)
				if err != nil {
					return evalVal{}, err
				}
				if p.tok.kind != tokOp || p.tok.text != ")" {
					return evalVal{}, errors.New("expected ')' after len argument")
				}
				p.next()
				return p.length(arg)
			}
		}
		tv, ok := p.fv.lookup(name)
		if !ok {
			return evalVal{}, fmt.Errorf("variable %q is not available at this location", name)
		}
		return tv, nil
	case tokOp:
		if p.tok.text == "(" {
			p.next()
			v, err := p.parseBinary(0)
			if err != nil {
				return evalVal{}, err
			}
			if p.tok.kind != tokOp || p.tok.text != ")" {
				return evalVal{}, errors.New("expected ')'")
			}
			p.next()
			return v, nil
		}
	}
	return evalVal{}, fmt.Errorf("unexpected %q in expression", p.tok.text)
}

func synthFloat() dwarf.Type {
	return &dwarf.FloatType{BasicType: dwarf.BasicType{
		CommonType: dwarf.CommonType{Name: "float64", ByteSize: 8}, BitSize: 64,
	}}
}

func (p *exprParser) field(v evalVal, name string) (evalVal, error) {
	t := derefType(v.typ)
	if pt, ok := t.(*dwarf.PtrType); ok {
		addr, ok := p.fv.readUint(v, 8)
		if !ok {
			return evalVal{}, errors.New("pointer value is not available")
		}
		if addr == 0 {
			return evalVal{}, errors.New("nil pointer dereference in expression")
		}
		v = evalVal{typ: pt.Type, addr: addr, isAddr: true}
		t = derefType(pt.Type)
	}
	st, ok := t.(*dwarf.StructType)
	if !ok {
		return evalVal{}, fmt.Errorf("value of type %s has no fields", typeDisplayName(v.typ))
	}
	for _, fld := range st.Field {
		if fld.Name != name {
			continue
		}
		if !v.isAddr {
			return evalVal{}, errors.New("struct value is not in memory")
		}
		return evalVal{typ: fld.Type, addr: v.addr + uint64(fld.ByteOffset), isAddr: true}, nil
	}
	return evalVal{}, fmt.Errorf("type %s has no field %q", typeDisplayName(v.typ), name)
}

func (p *exprParser) index(v evalVal, idx evalVal) (evalVal, error) {
	iv, ok := p.fv.readSigned(idx, 8)
	if !ok {
		return evalVal{}, errors.New("index is not available")
	}
	if iv < 0 {
		return evalVal{}, errors.New("negative index")
	}
	t := derefType(v.typ)
	st, ok := t.(*dwarf.StructType)
	if ok && isGoSlice(st) {
		ptr, ok1 := p.fv.structFieldUint(v, st, "array", 8)
		ln, ok2 := p.fv.structFieldUint(v, st, "len", 8)
		if !ok1 || !ok2 || uint64(iv) >= ln {
			return evalVal{}, errors.New("index out of range")
		}
		var elemType dwarf.Type
		for _, fld := range st.Field {
			if fld.Name == "array" {
				if pt, ok := derefType(fld.Type).(*dwarf.PtrType); ok {
					elemType = pt.Type
				}
			}
		}
		if elemType == nil {
			return evalVal{}, errors.New("slice element type is unknown")
		}
		return evalVal{typ: elemType, addr: ptr + uint64(iv)*uint64(maxInt(int(elemType.Size()), 1)), isAddr: true}, nil
	}
	if at, ok := t.(*dwarf.ArrayType); ok {
		if iv >= at.Count && at.Count >= 0 {
			return evalVal{}, errors.New("index out of range")
		}
		return evalVal{typ: at.Type, addr: v.addr + uint64(iv)*uint64(maxInt(int(at.Type.Size()), 1)), isAddr: true}, nil
	}
	if _, ok := t.(*dwarf.PtrType); ok {
		base, rok := p.fv.readUint(v, 8)
		if !rok || base == 0 {
			return evalVal{}, errors.New("nil pointer dereference in expression")
		}
		pt := t.(*dwarf.PtrType)
		return evalVal{typ: pt.Type, addr: base + uint64(iv)*uint64(maxInt(int(pt.Type.Size()), 1)), isAddr: true}, nil
	}
	return evalVal{}, fmt.Errorf("cannot index value of type %s", typeDisplayName(v.typ))
}

func (p *exprParser) length(v evalVal) (evalVal, error) {
	t := derefType(v.typ)
	if st, ok := t.(*dwarf.StructType); ok {
		if isGoString(st) {
			ln, ok := p.fv.structFieldUint(v, st, "len", 8)
			if !ok {
				return evalVal{}, errors.New("length is not available")
			}
			return immInt(int64(ln)), nil
		}
		if isGoSlice(st) {
			ln, ok := p.fv.structFieldUint(v, st, "len", 8)
			if !ok {
				return evalVal{}, errors.New("length is not available")
			}
			return immInt(int64(ln)), nil
		}
	}
	if at, ok := t.(*dwarf.ArrayType); ok {
		return immInt(at.Count), nil
	}
	return evalVal{}, fmt.Errorf("len is not defined for %s", typeDisplayName(v.typ))
}

func immInt(v int64) evalVal {
	return evalVal{typ: synthInt(), imm: &immValue{signedSet: true, signed: v, uintSet: true, uint: uint64(v)}}
}

func immBool(v bool) evalVal {
	return evalVal{typ: synthBool(), imm: &immValue{boolSet: true, boolean: v}}
}

func immString(v string) evalVal {
	return evalVal{typ: synthString(), imm: &immValue{strSet: true, str: v}}
}

func (p *exprParser) applyUnary(op string, v evalVal) (evalVal, error) {
	switch op {
	case "!":
		val, ok := p.fv.format(v, 0)
		if !ok {
			return immBool(!val.Truthy()), nil
		}
		if val.IsBool {
			return immBool(!val.Bool), nil
		}
		if val.IsInt {
			return immBool(val.Int == 0), nil
		}
		if val.IsUint {
			return immBool(val.Uint == 0), nil
		}
		if val.IsNil {
			return immBool(true), nil
		}
		return evalVal{}, fmt.Errorf("cannot negate %s", val.Type)
	case "-":
		if iv, ok := p.fv.asInt(v); ok {
			return immInt(-iv), nil
		}
		return evalVal{}, errors.New("unary '-' needs a numeric operand")
	case "*":
		t := derefType(v.typ)
		pt, ok := t.(*dwarf.PtrType)
		if !ok {
			// Auto-deref Go pointer typedefs are already unwrapped.
			return evalVal{}, fmt.Errorf("cannot dereference %s", typeDisplayName(v.typ))
		}
		addr, rok := p.fv.readUint(v, 8)
		if !rok {
			return evalVal{}, errors.New("pointer value is not available")
		}
		if addr == 0 {
			return evalVal{}, errors.New("nil pointer dereference in expression")
		}
		return evalVal{typ: pt.Type, addr: addr, isAddr: true}, nil
	case "&":
		if !v.isAddr {
			return evalVal{}, errors.New("cannot take the address of a value without a memory location")
		}
		return evalVal{typ: &dwarf.PtrType{CommonType: dwarf.CommonType{Name: "*" + typeDisplayName(v.typ), ByteSize: 8}, Type: v.typ}, imm: &immValue{uintSet: true, uint: v.addr}}, nil
	}
	return evalVal{}, fmt.Errorf("unsupported unary operator %q", op)
}

func (f *FrameVars) asInt(v evalVal) (int64, bool) {
	if v.imm != nil {
		switch {
		case v.imm.signedSet:
			return v.imm.signed, true
		case v.imm.boolSet:
			if v.imm.boolean {
				return 1, true
			}
			return 0, true
		case v.imm.uintSet:
			return int64(v.imm.uint), true
		}
		return 0, false
	}
	t := derefType(v.typ)
	switch t.(type) {
	case *dwarf.IntType, *dwarf.CharType:
		size := int(t.Size())
		if size <= 0 || size > 8 {
			size = 8
		}
		return f.readSigned(v, size)
	case *dwarf.UintType:
		size := int(t.Size())
		if size <= 0 || size > 8 {
			size = 8
		}
		u, ok := f.readUint(v, size)
		return int64(u), ok
	case *dwarf.BoolType:
		u, ok := f.readUint(v, 1)
		if !ok {
			return 0, false
		}
		if u != 0 {
			return 1, true
		}
		return 0, true
	case *dwarf.PtrType:
		u, ok := f.readUint(v, 8)
		return int64(u), ok
	}
	if v.imm != nil && v.imm.nilSet {
		return 0, true
	}
	return 0, false
}

func (f *FrameVars) asFloat(v evalVal) (float64, bool) {
	if v.imm != nil && v.imm.floatSet {
		return v.imm.float, true
	}
	if t := derefType(v.typ); t != nil {
		if ft, ok := t.(*dwarf.FloatType); ok {
			u, rok := f.readUint(v, int(t.Size()))
			if !rok {
				return 0, false
			}
			if ft.BitSize == 32 {
				return float64(math.Float32frombits(uint32(u))), true
			}
			return math.Float64frombits(u), true
		}
	}
	return 0, false
}

func (f *FrameVars) applyBinary(op string, l, r evalVal) (evalVal, error) {
	switch op {
	case "&&", "||":
		lv, lok := f.format(l, 0)
		rv, rok := f.format(r, 0)
		if !lok || !rok {
			return evalVal{}, errors.New("logical operand is not available")
		}
		if op == "&&" {
			return immBool(lv.Truthy() && rv.Truthy()), nil
		}
		return immBool(lv.Truthy() || rv.Truthy()), nil
	case "==", "!=":
		eq, err := f.equal(l, r)
		if err != nil {
			return evalVal{}, err
		}
		if op == "!=" {
			eq = !eq
		}
		return immBool(eq), nil
	case "<", "<=", ">", ">=":
		li, lok := f.asInt(l)
		ri, rok := f.asInt(r)
		if lok && rok {
			return immBool(cmpInt(op, li, ri)), nil
		}
		lf, lok2 := f.asFloat(l)
		rf, rok2 := f.asFloat(r)
		if lok2 && rok2 {
			var b bool
			switch op {
			case "<":
				b = lf < rf
			case "<=":
				b = lf <= rf
			case ">":
				b = lf > rf
			case ">=":
				b = lf >= rf
			}
			return immBool(b), nil
		}
		return evalVal{}, errors.New("comparison needs numeric operands")
	case "+":
		ls, lsok := immStringOf(l)
		rs, rsok := immStringOf(r)
		if lsok && rsok {
			return immString(ls + rs), nil
		}
	}
	li, lok := f.asInt(l)
	ri, rok := f.asInt(r)
	if !lok || !rok {
		lf, lok2 := f.asFloat(l)
		rf, rok2 := f.asFloat(r)
		if !lok2 || !rok2 {
			return evalVal{}, fmt.Errorf("operator %s needs numeric operands", op)
		}
		switch op {
		case "+":
			return evalVal{typ: synthFloat(), imm: &immValue{floatSet: true, float: lf + rf}}, nil
		case "-":
			return evalVal{typ: synthFloat(), imm: &immValue{floatSet: true, float: lf - rf}}, nil
		case "*":
			return evalVal{typ: synthFloat(), imm: &immValue{floatSet: true, float: lf * rf}}, nil
		case "/":
			if rf == 0 {
				return evalVal{}, errors.New("division by zero")
			}
			return evalVal{typ: synthFloat(), imm: &immValue{floatSet: true, float: lf / rf}}, nil
		}
		return evalVal{}, fmt.Errorf("operator %s is not supported for floats", op)
	}
	switch op {
	case "+":
		return immInt(li + ri), nil
	case "-":
		return immInt(li - ri), nil
	case "*":
		return immInt(li * ri), nil
	case "/":
		if ri == 0 {
			return evalVal{}, errors.New("division by zero")
		}
		return immInt(li / ri), nil
	case "%":
		if ri == 0 {
			return evalVal{}, errors.New("division by zero")
		}
		return immInt(li % ri), nil
	case "<<":
		return immInt(li << uint(ri)), nil
	case ">>":
		return immInt(li >> uint(ri)), nil
	}
	return evalVal{}, fmt.Errorf("unsupported operator %q", op)
}

func immStringOf(v evalVal) (string, bool) {
	if v.imm != nil && v.imm.strSet {
		return v.imm.str, true
	}
	return "", false
}

func cmpInt(op string, l, r int64) bool {
	switch op {
	case "<":
		return l < r
	case "<=":
		return l <= r
	case ">":
		return l > r
	case ">=":
		return l >= r
	}
	return false
}

func (f *FrameVars) equal(l, r evalVal) (bool, error) {
	if l.imm != nil && l.imm.nilSet {
		return isZeroVal(f, r), nil
	}
	if r.imm != nil && r.imm.nilSet {
		return isZeroVal(f, l), nil
	}
	if l.imm != nil && l.imm.strSet && r.imm != nil && r.imm.strSet {
		return l.imm.str == r.imm.str, nil
	}
	if l.imm != nil && l.imm.boolSet && r.imm != nil && r.imm.boolSet {
		return l.imm.boolean == r.imm.boolean, nil
	}
	li, lok := f.asInt(l)
	ri, rok := f.asInt(r)
	if lok && rok {
		return li == ri, nil
	}
	lf, lok2 := f.asFloat(l)
	rf, rok2 := f.asFloat(r)
	if lok2 && rok2 {
		return lf == rf, nil
	}
	lv, lvok := f.format(l, 0)
	rv, rvok := f.format(r, 0)
	if lvok && rvok {
		if lv.IsNil && rv.IsNil {
			return true, nil
		}
	}
	return false, nil
}

func isZeroVal(f *FrameVars, v evalVal) bool {
	if v.imm != nil {
		if v.imm.nilSet {
			return true
		}
		if v.imm.boolSet {
			return !v.imm.boolean
		}
		if v.imm.signedSet {
			return v.imm.signed == 0
		}
		if v.imm.uintSet {
			return v.imm.uint == 0
		}
	}
	if t := derefType(v.typ); t != nil {
		if _, ok := t.(*dwarf.PtrType); ok {
			u, rok := f.readUint(v, 8)
			return rok && u == 0
		}
	}
	if iv, ok := f.asInt(v); ok {
		return iv == 0
	}
	return false
}
