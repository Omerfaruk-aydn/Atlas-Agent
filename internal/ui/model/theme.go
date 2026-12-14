package model

import (
	"fmt"
	"strings"

	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/util"
)

// interceptThemeCommand handles "/theme" and "/theme <name>". It reports
// whether it consumed the input, so sendMessage does not start a turn.
func (m *UI) interceptThemeCommand(content string) (tea.Cmd, bool) {
	trimmed := strings.TrimSpace(content)
	if trimmed != "/theme" && !strings.HasPrefix(trimmed, "/theme ") {
		return nil, false
	}
	arg := strings.TrimSpace(strings.TrimPrefix(trimmed, "/theme"))
	if arg == "" {
		return m.cycleTheme(), true
	}
	return m.setTheme(arg), true
}

// cycleTheme advances to the next built-in theme.
func (m *UI) cycleTheme() tea.Cmd {
	names := styles.ThemeNames()
	current := m.themeName
	if current == "" {
		current = "atlas"
	}
	next := names[0]
	for i, name := range names {
		if name == current {
			next = names[(i+1)%len(names)]
			break
		}
	}
	return m.setTheme(next)
}

// setTheme applies a built-in theme by name and reports the result.
func (m *UI) setTheme(name string) tea.Cmd {
	theme, ok := styles.ThemeByName(name)
	if !ok {
		return util.ReportWarn(fmt.Sprintf(m.com.Text("Unknown theme: %s"), name))
	}
	m.themeName = strings.ToLower(name)
	m.themeManual = true
	m.themeKey = "theme:" + m.themeName
	m.applyTheme(theme)
	m.renderPills()
	m.updateLayoutAndSize()
	return util.ReportInfo(fmt.Sprintf(m.com.Text("Theme: %s"), m.themeName))
}
