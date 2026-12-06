package supplychain

import (
	"fmt"
	"sort"
	"strings"
)

// maxFindingsShown limits findings printed per item.
const maxFindingsShown = 12

// FormatPlan renders what an approval would pin, for the confirmation shown
// to the user and for the agent's own reading.
func FormatPlan(p *Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Approve %s (pin in the %s ledger)\n", p.Target, p.Scope)
	for _, it := range p.Items {
		b.WriteString("\n")
		b.WriteString(formatItem(it, true))
	}
	if len(p.Removed) > 0 {
		fmt.Fprintf(&b, "\nPinned tools the server no longer offers (dropped from the pin): %s\n", strings.Join(p.Removed, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatItem(it ItemState, detail bool) string {
	var b strings.Builder
	label := it.Key
	state := string(it.Status)
	if it.Blocked {
		state += ", BLOCKED"
	}
	fmt.Fprintf(&b, "%s [%s]", label, state)
	if it.PinScope != "" {
		fmt.Fprintf(&b, " pin: %s", it.PinScope)
	}
	b.WriteString("\n")
	for _, r := range it.Reasons {
		fmt.Fprintf(&b, "  reason: %s\n", r)
	}
	if detail && len(it.Changes) > 0 {
		b.WriteString(indent(FormatChanges(it.Changes), "  "))
		b.WriteString("\n")
	}
	if len(it.Findings) > 0 {
		shown := it.Findings
		if detail && len(shown) > maxFindingsShown {
			shown = shown[:maxFindingsShown]
		}
		if !detail {
			shown = AtLeast(it.Findings, SeverityMedium)
		}
		if len(shown) > 0 {
			b.WriteString(indent("Findings:\n"+FormatFindings(shown), "  "))
			b.WriteString("\n")
		}
		if detail && len(it.Findings) > len(shown) {
			fmt.Fprintf(&b, "  ... and %d more finding(s)\n", len(it.Findings)-len(shown))
		}
	}
	return b.String()
}

// FormatStatus renders the state of every known item for the status action.
func FormatStatus(items []ItemState, st Settings) string {
	var b strings.Builder
	if !st.Enabled {
		b.WriteString("Supply-chain shield: DISABLED. Nothing is pinned, scanned or blocked.\n")
	} else {
		fmt.Fprintf(&b, "Supply-chain shield: on. Unpinned items: %s. Blocks findings of %s severity or higher.\n", st.Unpinned, st.BlockSeverity)
	}
	if len(items) == 0 {
		b.WriteString("No MCP servers, skills or modes have been checked yet.")
		return b.String()
	}
	counts := map[Status]int{}
	blocked := 0
	for _, it := range items {
		counts[it.Status]++
		if it.Blocked {
			blocked++
		}
	}
	var parts []string
	for _, s := range []Status{StatusPinned, StatusUnpinned, StatusChanged, StatusRenamed, StatusServerChanged, StatusRemoved} {
		if counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	fmt.Fprintf(&b, "%d item(s): %s; %d blocked.\n\n", len(items), strings.Join(parts, ", "), blocked)
	sorted := append([]ItemState(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Blocked != sorted[j].Blocked {
			return sorted[i].Blocked
		}
		return sorted[i].Key < sorted[j].Key
	})
	for _, it := range sorted {
		b.WriteString(formatItem(it, false))
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatDiff renders the precise differences of the given items.
func FormatDiff(items []ItemState) string {
	var b strings.Builder
	any := false
	for _, it := range items {
		if len(it.Changes) == 0 && len(it.Blocking) == 0 && !it.Blocked {
			continue
		}
		any = true
		b.WriteString(formatItem(it, true))
		b.WriteString("\n")
	}
	if !any {
		return "No differences from the pins and nothing blocked."
	}
	return strings.TrimRight(b.String(), "\n")
}
