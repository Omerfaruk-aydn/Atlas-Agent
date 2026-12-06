package skills

import "sync/atomic"

// LoadGate decides whether a discovered skill may be loaded. It returns nil
// to allow the skill or an error saying why it is held back. It must be
// safe for concurrent use: discovery walks directories in parallel.
type LoadGate func(*Skill) error

var loadGate atomic.Pointer[LoadGate]

// SetLoadGate installs the gate; nil removes it. Built-in skills never go
// through it.
func SetLoadGate(g LoadGate) {
	if g == nil {
		loadGate.Store(nil)
		return
	}
	loadGate.Store(&g)
}

func gateSkill(s *Skill) error {
	if g := loadGate.Load(); g != nil && !s.Builtin {
		return (*g)(s)
	}
	return nil
}
