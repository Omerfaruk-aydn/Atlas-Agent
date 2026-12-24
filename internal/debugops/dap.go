package debugops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugger"
)

// DAPInvestigations lists the DAP investigations stored under the workspace
// debug directory by the debug_investigate tool.
func DAPInvestigations(root string) []debugger.Summary {
	return debugger.Store{Root: root}.List()
}

// LoadDAPInvestigation loads one existing debug_investigate investigation.
func LoadDAPInvestigation(root, id string) (*debugger.Investigation, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("investigation id is required")
	}
	if !debugger.ValidID(id) {
		return nil, fmt.Errorf("invalid investigation id %q", id)
	}
	inv, err := (debugger.Store{Root: root}).Load(id)
	if err != nil {
		return nil, err
	}
	return inv, nil
}

// dapLanguage maps a DAP investigation language to the debugops language set.
func dapLanguage(kind debugger.Kind) string {
	switch strings.ToLower(string(kind)) {
	case "go":
		return "go"
	case "python":
		return "python"
	case "node", "javascript", "typescript":
		return "javascript"
	default:
		return NormalizeLanguage(string(kind))
	}
}

// dapObservationExcerpt formats one DAP observation as bounded evidence text.
func dapObservationExcerpt(inv *debugger.Investigation, obs *debugger.Observation) (summary, excerpt string) {
	loc := ""
	if obs.File != "" {
		loc = fmt.Sprintf(" at %s:%d", obs.File, obs.Line)
		if obs.Func != "" {
			loc += " in " + obs.Func
		}
	}
	reason := obs.Reason
	if reason == "" {
		reason = obs.Kind
	}
	summary = fmt.Sprintf("DAP observation %s (%s)%s", obs.ID, obs.Kind, loc)
	if obs.Note != "" {
		summary += ": " + obs.Note
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Investigation: %s\n", inv.ID)
	fmt.Fprintf(&b, "Observation: %s (%s) at %s\n", obs.ID, obs.Kind, obs.Time)
	if obs.ProbeID != "" {
		fmt.Fprintf(&b, "Probe: %s\n", obs.ProbeID)
	}
	if len(obs.HypothesisIDs) > 0 {
		fmt.Fprintf(&b, "Hypotheses: %s\n", strings.Join(obs.HypothesisIDs, ", "))
	}
	if obs.Reason != "" {
		fmt.Fprintf(&b, "Reason: %s\n", obs.Reason)
	}
	if obs.Note != "" {
		fmt.Fprintf(&b, "Note: %s\n", obs.Note)
	}
	if obs.File != "" {
		fmt.Fprintf(&b, "Location: %s:%d", obs.File, obs.Line)
		if obs.Func != "" {
			fmt.Fprintf(&b, " in %s", obs.Func)
		}
		b.WriteByte('\n')
	}
	if len(obs.Frames) > 0 {
		b.WriteString("Stack:\n")
		for _, f := range obs.Frames {
			if len(b.String()) > 6000 {
				break
			}
			if f.File != "" {
				fmt.Fprintf(&b, "  %d. %s at %s:%d\n", f.Index, f.Name, f.File, f.Line)
			} else if f.Address != "" {
				fmt.Fprintf(&b, "  %d. %s [%s]\n", f.Index, f.Name, f.Address)
			} else {
				fmt.Fprintf(&b, "  %d. %s\n", f.Index, f.Name)
			}
		}
	}
	if len(obs.Locals) > 0 {
		b.WriteString("Locals:\n")
		for i, v := range obs.Locals {
			if i >= 40 {
				break
			}
			fmt.Fprintf(&b, "  %s = %s\n", v.Name, truncateRunes(v.Value, 200))
		}
	}
	if len(obs.Values) > 0 {
		b.WriteString("Expressions:\n")
		for i, v := range obs.Values {
			if i >= 40 {
				break
			}
			if v.Error != "" {
				fmt.Fprintf(&b, "  %s failed: %s\n", v.Expression, truncateRunes(v.Error, 200))
			} else {
				fmt.Fprintf(&b, "  %s = %s\n", v.Expression, truncateRunes(v.Value, 300))
			}
		}
	}
	if obs.Output != "" {
		fmt.Fprintf(&b, "Output:\n%s\n", strings.TrimRight(obs.Output, "\n"))
	}
	return summary, Excerpt(b.String(), MaxEvidenceExcerpt)
}

// dapVerdictSummary returns a compact verdict + summary text for a case.
func dapVerdictSummary(inv *debugger.Investigation) (outcome, conclusion string) {
	if inv.Verdict == nil {
		return "", ""
	}
	return inv.Verdict.Outcome, strings.TrimSpace(inv.Verdict.Conclusion)
}

func dapHypothesisStatus(status debugger.HypothesisStatus) string {
	switch status {
	case debugger.HypothesisConfirmed:
		return HypothesisSupported
	case debugger.HypothesisRefuted:
		return HypothesisRefuted
	case debugger.HypothesisInconclusive:
		return HypothesisInconclusive
	default:
		return HypothesisOpen
	}
}

// symbolizeDAPFrames enriches live-debugger stack frames that carry only an
// instruction pointer (or module+offset) using native DWARF/Go symbol lookup
// against binaries supplied via run paths, the investigation target, or the
// workspace. It returns the number of frames whose location was filled in.
func (s *Service) symbolizeDAPFrames(req RunRequest, inv *debugger.Investigation) int {
	root := s.Root()
	var binaries []string
	seen := map[string]bool{}
	addCandidate := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		abs, ok := resolveInsideRoot(root, raw)
		if !ok {
			return
		}
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() {
			return
		}
		key := strings.ToLower(filepath.Clean(abs))
		if !seen[key] {
			seen[key] = true
			binaries = append(binaries, abs)
		}
	}
	for _, p := range req.Paths {
		addCandidate(p)
	}
	addCandidate(inv.Target)
	// Common workspace build outputs.
	for _, guess := range []string{"main.exe", "app.exe", "main", "app", "a.out"} {
		addCandidate(guess)
	}
	if len(binaries) == 0 {
		return 0
	}
	symbolizers := make([]*BinarySymbolizer, 0, len(binaries))
	defer func() {
		for _, sym := range symbolizers {
			sym.Close()
		}
	}()
	for _, path := range binaries {
		sym, err := OpenBinarySymbolizer(path)
		if err != nil {
			continue
		}
		sym.EnsureIndex()
		symbolizers = append(symbolizers, sym)
	}
	if len(symbolizers) == 0 {
		return 0
	}
	resolve := func(frame *debugger.FrameRecord) bool {
		token := strings.TrimSpace(frame.Address)
		if token == "" {
			return false
		}
		addr, ok := parseAddressToken(token)
		if !ok {
			return false
		}
		// "module+0xoffset" addresses are offsets within the module; bare
		// addresses are tried both as link-time VAs and as module offsets.
		isOffset := strings.Contains(token, "+")
		for _, sym := range symbolizers {
			var rf ResolvedFrame
			var resolved bool
			if isOffset {
				rf, resolved = sym.ResolveImageOffset(addr)
			} else if req.Base > 0 {
				if addr < req.Base {
					continue
				}
				rf, resolved = sym.ResolveImageOffset(addr - req.Base)
			} else {
				rf, resolved = sym.ResolveVA(addr)
				if !resolved {
					rf, resolved = sym.ResolveImageOffset(addr)
				}
			}
			if !resolved {
				continue
			}
			if rf.Func != "" && (frame.Name == "" || frame.Name == "?" || strings.HasPrefix(frame.Name, "<unknown")) {
				frame.Name = rf.Func
			}
			if frame.File == "" && rf.File != "" {
				frame.File = shortenOneFile(rf.File, root)
				frame.Line = rf.Line
			}
			return frame.File != "" || frame.Name != ""
		}
		return false
	}
	count := 0
	for _, obs := range inv.Observations {
		if obs == nil {
			continue
		}
		for i := range obs.Frames {
			if obs.Frames[i].Address == "" {
				continue
			}
			if obs.Frames[i].File != "" && obs.Frames[i].Line > 0 {
				continue
			}
			before := obs.Frames[i]
			if resolve(&obs.Frames[i]) && (obs.Frames[i].File != before.File || obs.Frames[i].Name != before.Name) {
				count++
			}
		}
		if obs.File == "" && len(obs.Frames) > 0 {
			for _, f := range obs.Frames {
				if f.File != "" {
					obs.File = f.File
					obs.Line = f.Line
					if obs.Func == "" || obs.Func == "?" || strings.HasPrefix(obs.Func, "<unknown") {
						obs.Func = f.Name
					}
					break
				}
			}
		}
	}
	return count
}
