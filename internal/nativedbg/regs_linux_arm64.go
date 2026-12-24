//go:build linux && arm64

package nativedbg

import "golang.org/x/sys/unix"

type archRegs struct {
	r unix.PtraceRegs
}

func fetchRegs(tid int) (*archRegs, error) {
	var pr unix.PtraceRegs
	if err := unix.PtraceGetRegs(tid, &pr); err != nil {
		return nil, err
	}
	return &archRegs{r: pr}, nil
}

func applyRegs(tid int, r *archRegs) error {
	return unix.PtraceSetRegs(tid, &r.r)
}

func (r *archRegs) pc() uint64     { return r.r.Pc }
func (r *archRegs) setPC(v uint64) { r.r.Pc = v }
func (r *archRegs) sp() uint64     { return r.r.Sp }
func (r *archRegs) setSP(v uint64) { r.r.Sp = v }
func (r *archRegs) bp() uint64     { return r.r.Regs[29] }
func (r *archRegs) setBP(v uint64) { r.r.Regs[29] = v }
func (r *archRegs) lr() uint64     { return r.r.Regs[30] }
func (r *archRegs) setLR(v uint64) { r.r.Regs[30] = v }

func (r *archRegs) dwarfRegs() map[int]uint64 {
	out := make(map[int]uint64, 33)
	for i := 0; i < 31; i++ {
		out[i] = r.r.Regs[i]
	}
	out[31] = r.r.Sp
	out[32] = r.r.Pc
	return out
}

func (r *archRegs) pcReg() int   { return 32 }
func (r *archRegs) spReg() int   { return 31 }
func (r *archRegs) bpReg() int   { return 29 }
func (r *archRegs) raReg() int   { return 30 }
func (r *archRegs) ptrSize() int { return 8 }

func softwareBreakpoint() []byte { return []byte{0x00, 0x00, 0x20, 0xD4} } // BRK #0

// On arm64 Linux the kernel reports PC at the BRK instruction (or 4 bytes
// after depending on kernel/debug path; the engine checks both).
func pcRewindAfterTrap() int { return 0 }

func arm64Arch() bool { return true }
