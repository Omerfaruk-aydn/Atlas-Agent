package model

import (
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

// statusRightContent builds the steady status cluster shown flush right of
// the help line: model, git branch, context fill, cost, and net line changes.
// It is computed from state the UI already caches (no IO), so it is safe to
// call on every frame. Missing pieces are omitted in priority order:
// context fill > model > branch > cost > lines.
func (m *UI) statusRightContent() string {
	t := m.com.Styles
	var parts []string

	model := m.selectedLargeModel()

	// Model name.
	if model != nil && model.CatwalkCfg.Name != "" {
		parts = append(parts, t.ModelInfo.Icon.Render(styles.ModelIcon)+" "+t.ModelInfo.Name.Render(model.CatwalkCfg.Name))
	}

	// Git branch with ahead/behind markers.
	if st := m.gitStatus; st.isRepo && st.branch != "" {
		branch := st.branch
		if st.ahead > 0 {
			branch += fmt.Sprintf(" ↑%d", st.ahead)
		}
		if st.behind > 0 {
			branch += fmt.Sprintf(" ↓%d", st.behind)
		}
		parts = append(parts, t.Sidebar.WorkingDir.Render(branch))
	}

	// Net line changes across the session's tracked files.
	var add, del int
	for _, f := range m.sessionFiles {
		add += f.Additions
		del += f.Deletions
	}
	if add > 0 || del > 0 {
		var b strings.Builder
		if add > 0 {
			b.WriteString(t.Files.Additions.Render(fmt.Sprintf("+%d", add)))
		}
		if del > 0 {
			if b.Len() > 0 {
				b.WriteString(" ")
			}
			b.WriteString(t.Files.Deletions.Render(fmt.Sprintf("-%d", del)))
		}
		parts = append(parts, b.String())
	}

	// Context fill, colored by how close the window is to full.
	if model != nil && m.session != nil && model.CatwalkCfg.ContextWindow > 0 {
		used := m.session.CompletionTokens + m.session.PromptTokens
		pct := int(float64(used) / float64(model.CatwalkCfg.ContextWindow) * 100)
		if pct < 0 {
			pct = 0
		}
		label := fmt.Sprintf("%d%%", pct)
		if m.session.EstimatedUsage {
			label = "~" + label
		}
		style := t.Status.ContextOK
		switch {
		case pct >= 90:
			style = t.Status.ContextHigh
		case pct >= 70:
			style = t.Status.ContextWarn
		}
		parts = append(parts, style.Render(label))
	}

	// Cost, once there is something to show.
	if m.session != nil && m.session.Cost > 0 {
		parts = append(parts, t.ModelInfo.Cost.Render(fmt.Sprintf("$%.2f", m.session.Cost)))
	}

	if m.swarmActive {
		label := "⇄ Swarm"
		if m.swarmWorkers > 0 {
			word := "workers"
			if m.swarmWorkers == 1 {
				word = "worker"
			}
			label = fmt.Sprintf("⇄ Swarm · %d %s", m.swarmWorkers, word)
		}
		glyph := "●"
		if m.todoIsSpinning {
			if frame := strings.TrimSpace(m.todoSpinner.View()); frame != "" {
				glyph = frame
			}
		}
		dot := t.Status.ContextOK.Render(glyph)
		badge := t.Status.Mode.Render(label)
		parts = append(parts, dot+" "+badge)
	}

	return strings.Join(parts, t.Status.ClusterSeparator.Render(" · "))
}
