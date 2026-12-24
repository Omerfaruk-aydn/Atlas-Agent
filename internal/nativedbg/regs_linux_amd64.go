//go:build linux && amd64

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

func (r *archRegs) pc() uint64     { return r.r.Rip }
func (r *archRegs) setPC(v uint64) { r.r.Rip = v }
func (r *archRegs) sp() uint64     { return r.r.Rsp }
func (r *archRegs) setSP(v uint64) { r.r.Rsp = v }
func (r *archRegs) bp() uint64     { return r.r.Rbp }
func (r *archRegs) setBP(v uint64) { r.r.Rbp = v }
func (r *archRegs) lr() uint64     { return 0 }
func (r *archRegs) setLR(v uint64) { _ = v }

func (r *archRegs) dwarfRegs() map[int]uint64 {
	return map[int]uint64{
		0: r.r.Rax, 1: r.r.Rdx, 2: r.r.Rcx, 3: r.r.Rbx,
		4: r.r.Rsi, 5: r.r.Rdi, 6: r.r.Rbp, 7: r.r.Rsp,
		8: r.r.R8, 9: r.r.R9, 10: r.r.R10, 11: r.r.R11,
		12: r.r.R12, 13: r.r.R13, 14: r.r.R14, 15: r.r.R15,
		16: r.r.Rip,
	}
}

func (r *archRegs) pcReg() int   { return 16 }
func (r *archRegs) spReg() int   { return 7 }
func (r *archRegs) bpReg() int   { return 6 }
func (r *archRegs) raReg() int   { return 16 }
func (r *archRegs) ptrSize() int { return 8 }

func softwareBreakpoint() []byte { return []byte{0xCC} }

// pcRewindAfterTrap returns the offset to subtract from PC to point back at a
// software breakpoint instruction. x86 int3 leaves RIP one byte after it.
func pcRewindAfterTrap() int { return 1 }

// arm64Arch reports whether this platform uses arm64 register/breakpoint
// conventions.
func arm64Arch() bool { return false }
