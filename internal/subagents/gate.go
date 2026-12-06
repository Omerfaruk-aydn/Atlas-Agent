package subagents

import "sync/atomic"

// LoadGate decides whether a discovered subagent (mode) file may be loaded.
// It returns nil to allow it or an error saying why it is held back.
type LoadGate func(*Subagent) error

var loadGate atomic.Pointer[LoadGate]

// SetLoadGate installs the gate; nil removes it. Built-in definitions never
// go through it.
func SetLoadGate(g LoadGate) {
	if g == nil {
		loadGate.Store(nil)
		return
	}
	loadGate.Store(&g)
}

func gateSubagent(s *Subagent) error {
	if g := loadGate.Load(); g != nil && !s.Builtin {
		return (*g)(s)
	}
	return nil
}
