package secops

import (
	"fmt"
	"strings"
)

// RunDiff compares two persisted runs by finding identity so retests and
// repeat scans show what is new, resolved or unchanged.
type RunDiff struct {
	BaseRunID     string    `json:"base_run_id"`
	TargetRunID   string    `json:"target_run_id"`
	BaseAdapter   string    `json:"base_adapter,omitempty"`
	TargetAdapter string    `json:"target_adapter,omitempty"`
	BaseTarget    string    `json:"base_target,omitempty"`
	TargetTarget  string    `json:"target_target,omitempty"`
	Added         []Finding `json:"added"`
	Removed       []Finding `json:"removed"`
	Unchanged     []Finding `json:"unchanged"`
}

// DiffRuns computes the finding delta from base to target.
func DiffRuns(base, target Run) RunDiff {
	diff := RunDiff{
		BaseRunID:     base.ID,
		TargetRunID:   target.ID,
		BaseAdapter:   base.Adapter,
		TargetAdapter: target.Adapter,
		BaseTarget:    base.Target,
		TargetTarget:  target.Target,
		Added:         []Finding{},
		Removed:       []Finding{},
		Unchanged:     []Finding{},
	}
	baseKeys := make(map[string]bool, len(base.Findings))
	for _, f := range base.Findings {
		baseKeys[findingIdentity(f)] = true
	}
	targetKeys := make(map[string]bool, len(target.Findings))
	for _, f := range target.Findings {
		key := findingIdentity(f)
		targetKeys[key] = true
		if baseKeys[key] {
			diff.Unchanged = append(diff.Unchanged, f)
		} else {
			diff.Added = append(diff.Added, f)
		}
	}
	for _, f := range base.Findings {
		if !targetKeys[findingIdentity(f)] {
			diff.Removed = append(diff.Removed, f)
		}
	}
	return diff
}

func findingIdentity(f Finding) string {
	parts := []string{
		strings.ToLower(strings.TrimSpace(f.Tool)),
		strings.ToLower(strings.TrimSpace(f.Template)),
		strings.ToLower(strings.TrimSpace(f.Title)),
		strings.ToLower(strings.TrimSpace(f.MatchedAtOrTarget())),
	}
	return strings.Join(parts, "|")
}

// RenderDiffMarkdown renders a compact retest comparison.
func RenderDiffMarkdown(diff RunDiff) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Security run diff\n\n")
	fmt.Fprintf(&b, "- **Base:** %s (%s against %s)\n", diff.BaseRunID, diff.BaseAdapter, diff.BaseTarget)
	fmt.Fprintf(&b, "- **Target:** %s (%s against %s)\n", diff.TargetRunID, diff.TargetAdapter, diff.TargetTarget)
	fmt.Fprintf(&b, "- **Added:** %d\n- **Removed:** %d\n- **Unchanged:** %d\n\n", len(diff.Added), len(diff.Removed), len(diff.Unchanged))
	writeDiffSection := func(title string, findings []Finding) {
		fmt.Fprintf(&b, "## %s (%d)\n\n", title, len(findings))
		if len(findings) == 0 {
			b.WriteString("None.\n\n")
			return
		}
		for _, f := range findings {
			fmt.Fprintf(&b, "- [%s] %s (%s) — %s\n", strings.ToUpper(string(f.Severity)), f.Title, f.Status, f.MatchedAtOrTarget())
		}
		b.WriteString("\n")
	}
	writeDiffSection("Added", diff.Added)
	writeDiffSection("Removed", diff.Removed)
	writeDiffSection("Unchanged", diff.Unchanged)
	return b.String()
}
