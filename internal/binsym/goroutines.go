package binsym

import (
	"debug/dwarf"
	"encoding/binary"
	"sort"
)

// GoGoroutine describes one goroutine discovered through Go runtime data
// structures and DWARF type information.
type GoGoroutine struct {
	ID      int64
	Status  uint32
	StackLo uint64
	StackHi uint64
	PC      uint64
	SP      uint64
	BP      uint64
}

const (
	goStatusIdle      = 0
	goStatusDead      = 6
	goStatusCopystack = 8
)

// GoGoroutines enumerates goroutines from runtime.allgs using DWARF for field
// offsets, so parked goroutines remain inspectable even when their OS thread
// is parked on the scheduler stack. read reads process memory at runtime
// addresses; base is the loaded module base and preferredBase is the binary's
// link-time image base.
func (s *BinarySymbolizer) GoGoroutines(base, preferredBase uint64, read MemoryReader) []GoGoroutine {
	if read == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureIndexLocked()
	if s.dw == nil {
		return nil
	}
	allgs, ok := s.globals["runtime.allgs"]
	if !ok {
		return nil
	}
	sliceType, err := s.dw.Type(allgs.typeOff)
	if err != nil {
		return nil
	}
	sliceStruct := unwrapStructType(sliceType)
	if sliceStruct == nil {
		return nil
	}
	arrayField, ok1 := structFieldByName(sliceStruct, "array")
	lenField, ok2 := structFieldByName(sliceStruct, "len")
	if !ok1 || !ok2 {
		return nil
	}
	gStruct := unwrapPointerToStruct(arrayField.Type)
	if gStruct == nil {
		return nil
	}
	reloc := func(link uint64) uint64 {
		if link >= preferredBase {
			return base + (link - preferredBase)
		}
		return base + link
	}
	headerAddr := reloc(allgs.linkAddr)
	ptrBlob, ok := read(headerAddr+uint64(arrayField.ByteOffset), 8)
	if !ok {
		return nil
	}
	arrayPtr := binary.LittleEndian.Uint64(ptrBlob)
	lenBlob, ok := read(headerAddr+uint64(lenField.ByteOffset), 8)
	if !ok {
		return nil
	}
	n := int64(binary.LittleEndian.Uint64(lenBlob))
	if arrayPtr == 0 || n <= 0 {
		return nil
	}
	if n > 4096 {
		n = 4096
	}
	stackField, okStack := structFieldByName(gStruct, "stack")
	schedField, okSched := structFieldByName(gStruct, "sched")
	goidField, okGoid := structFieldByName(gStruct, "goid")
	statusField, okStatus := structFieldByName(gStruct, "atomicstatus")
	if !okStatus {
		statusField, okStatus = structFieldByName(gStruct, "status")
	}
	if !okStack || !okSched || !okGoid || !okStatus {
		return nil
	}
	stackStruct := unwrapStructType(stackField.Type)
	schedStruct := unwrapStructType(schedField.Type)
	if stackStruct == nil || schedStruct == nil {
		return nil
	}
	loField, okLo := structFieldByName(stackStruct, "lo")
	hiField, okHi := structFieldByName(stackStruct, "hi")
	spField, okSP := structFieldByName(schedStruct, "sp")
	pcField, okPC := structFieldByName(schedStruct, "pc")
	bpField, okBP := structFieldByName(schedStruct, "bp")
	if !okLo || !okHi || !okSP || !okPC || !okBP {
		return nil
	}
	statusOff := uint64(statusField.ByteOffset)
	if st := unwrapStructType(statusField.Type); st != nil {
		if vf, ok := structFieldByName(st, "value"); ok {
			statusOff += uint64(vf.ByteOffset)
		}
	}
	readU64 := func(addr uint64) (uint64, bool) {
		b, ok := read(addr, 8)
		if !ok || len(b) < 8 {
			return 0, false
		}
		return binary.LittleEndian.Uint64(b), true
	}
	readU32 := func(addr uint64) (uint32, bool) {
		b, ok := read(addr, 4)
		if !ok || len(b) < 4 {
			return 0, false
		}
		return binary.LittleEndian.Uint32(b), true
	}
	var out []GoGoroutine
	for i := int64(0); i < n; i++ {
		gptr, ok := readU64(arrayPtr + uint64(i)*8)
		if !ok || gptr == 0 {
			continue
		}
		status, ok := readU32(gptr + statusOff)
		if !ok || status == goStatusIdle || status == goStatusDead || status == goStatusCopystack {
			continue
		}
		goid, ok := readU64(gptr + uint64(goidField.ByteOffset))
		if !ok || int64(goid) <= 0 {
			continue
		}
		lo, ok1 := readU64(gptr + uint64(stackField.ByteOffset) + uint64(loField.ByteOffset))
		hi, ok2 := readU64(gptr + uint64(stackField.ByteOffset) + uint64(hiField.ByteOffset))
		sp, ok3 := readU64(gptr + uint64(schedField.ByteOffset) + uint64(spField.ByteOffset))
		pc, ok4 := readU64(gptr + uint64(schedField.ByteOffset) + uint64(pcField.ByteOffset))
		bp, ok5 := readU64(gptr + uint64(schedField.ByteOffset) + uint64(bpField.ByteOffset))
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || pc == 0 || sp == 0 {
			continue
		}
		// A running goroutine's saved gobuf is stale; its live frames are
		// on an OS thread stack, so only parked/runnable goroutines need
		// their saved context exposed here.
		if status == 2 || status == 3 {
			continue
		}
		out = append(out, GoGoroutine{
			ID: int64(goid), Status: status,
			StackLo: lo, StackHi: hi, PC: pc, SP: sp, BP: bp,
		})
		if len(out) >= 512 {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func unwrapStructType(t dwarf.Type) *dwarf.StructType {
	for i := 0; i < 16 && t != nil; i++ {
		switch x := t.(type) {
		case *dwarf.StructType:
			return x
		case *dwarf.TypedefType:
			t = x.Type
		case *dwarf.QualType:
			t = x.Type
		default:
			return nil
		}
	}
	return nil
}

func unwrapPointerToStruct(t dwarf.Type) *dwarf.StructType {
	for i := 0; i < 8 && t != nil; i++ {
		switch x := t.(type) {
		case *dwarf.PtrType:
			t = x.Type
		case *dwarf.TypedefType:
			t = x.Type
		case *dwarf.QualType:
			t = x.Type
		case *dwarf.StructType:
			return x
		default:
			return nil
		}
	}
	return nil
}

func structFieldByName(st *dwarf.StructType, name string) (*dwarf.StructField, bool) {
	if st == nil {
		return nil, false
	}
	for _, f := range st.Field {
		if f.Name == name {
			return f, true
		}
	}
	return nil, false
}
