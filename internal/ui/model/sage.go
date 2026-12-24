package model

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/home"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/util"
)

// A Sage mode gives a session its deepest thinking: each turn selects the
// expert personas the work calls for and applies a rigorous reasoning,
// evidence and decision-record protocol.
//
// Usage:
//   - "/sage" or "/sage status" reports the saved settings.
//   - "/sage on" and "/sage off" toggle the saved default (also in Ctrl+P).
//   - "/sage list" lists the available personas.
//   - "/sage pin design,security" pins personas; "/sage reset" clears them.

const sageCommand = "/sage"

var sageOnWords = []string{"on", "enable", "aç", "ac"}
var sageOffWords = []string{"off", "disable", "kapat"}

// parseSageCommand returns the argument after "/sage" and whether the line is
// the Sage command. A bare "/sage" returns ("", true); "/sagex" is not it.
func parseSageCommand(content string) (string, bool) {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, sageCommand) {
		return "", false
	}
	after := trimmed[len(sageCommand):]
	if after != "" && !isSpace(after[0]) {
		return "", false
	}
	return strings.TrimSpace(after), true
}

func containsWord(words []string, word string) bool {
	for _, candidate := range words {
		if strings.EqualFold(candidate, word) {
			return true
		}
	}
	return false
}

// sageStatusText summarizes the saved Sage settings for the terminal.
func (m *UI) sageStatusText() string {
	cfg := m.com.Config()
	if cfg == nil {
		return "Sage settings are unavailable."
	}
	s := cfg.Sage.Normalized()
	status := "OFF"
	if s.Enabled {
		status = "ON"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Sage: %s\n", status)
	fmt.Fprintf(&b, "Quality gates: %s · Decision record: %s · Reasoning boost: %s",
		onOffText(s.EvidenceGatesEnabled()), onOffText(s.DecisionRecordEnabled()), onOffText(s.ReasoningBoostEnabled()))
	if len(s.PinnedPersonas) > 0 {
		b.WriteString("\nPinned personas: " + strings.Join(s.PinnedPersonas, ", "))
	}
	if len(s.DisabledPersonas) > 0 {
		b.WriteString("\nDisabled personas: " + strings.Join(s.DisabledPersonas, ", "))
	}
	return b.String()
}

func onOffText(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

// interceptSageCommand handles "/sage ..." typed straight into the editor.
// Reports whether it consumed the prompt.
func (m *UI) interceptSageCommand(content string) (tea.Cmd, bool) {
	arg, ok := parseSageCommand(content)
	if !ok {
		return nil, false
	}
	prevHeight := m.textarea.Height()
	m.textarea.SetValue("")
	heightCmd := m.handleTextareaHeightChange(prevHeight)
	return tea.Batch(heightCmd, m.handleSageArg(arg)), true
}

func (m *UI) handleSageArg(arg string) tea.Cmd {
	fields := strings.Fields(strings.TrimSpace(arg))
	verb := ""
	if len(fields) > 0 {
		verb = strings.ToLower(fields[0])
	}
	ws := m.com.Workspace
	switch {
	case verb == "" || verb == "status" || verb == "durum":
		return util.ReportInfo(m.sageStatusText())
	case containsWord(sageOnWords, verb) || verb == "toggle":
		return m.setSageEnabled(true)
	case containsWord(sageOffWords, verb):
		return m.setSageEnabled(false)
	case verb == "list" || verb == "personas":
		return util.ReportInfo(m.sagePersonaListText())
	case verb == "pin":
		names := strings.Fields(strings.NewReplacer(",", " ", ";", " ").Replace(strings.Join(fields[1:], " ")))
		if len(names) == 0 {
			return util.ReportError(fmt.Errorf("usage: %s pin design,security", sageCommand))
		}
		catalog := m.sageCatalog()
		valid := make([]string, 0, len(names))
		for _, raw := range names {
			name := strings.ToLower(strings.TrimSpace(raw))
			if _, ok := sage.Find(catalog, name); !ok {
				return util.ReportError(fmt.Errorf("unknown Sage persona %q", raw))
			}
			valid = append(valid, name)
		}
		return m.setSageConfig("sage.pinned_personas", valid,
			"Sage personas pinned: "+strings.Join(valid, ", "))
	case verb == "reset":
		if err := ws.SetConfigField(config.ScopeGlobal, "sage.pinned_personas", []string{}); err != nil {
			return util.ReportError(err)
		}
		if err := ws.SetConfigField(config.ScopeGlobal, "sage.disabled_personas", []string{}); err != nil {
			return util.ReportError(err)
		}
		return util.ReportInfo("Sage persona pins and disabled personas cleared.")
	default:
		return util.ReportError(fmt.Errorf("usage: %s [on|off|status|list|pin <personas>|reset]", sageCommand))
	}
}

func (m *UI) setSageEnabled(enabled bool) tea.Cmd {
	ws := m.com.Workspace
	cfg := m.com.Config()
	// With no argument, the palette command toggles the saved default.
	if cfg == nil {
		return util.ReportError(fmt.Errorf("configuration not found"))
	}
	if err := ws.SetConfigField(config.ScopeGlobal, "sage.enabled", enabled); err != nil {
		return util.ReportError(err)
	}
	if enabled {
		return util.ReportInfo("Sage mode on. Each turn will think with the expert personas the work calls for.")
	}
	return util.ReportInfo("Sage mode off.")
}

func (m *UI) setSageConfig(key string, value any, message string) tea.Cmd {
	if err := m.com.Workspace.SetConfigField(config.ScopeGlobal, key, value); err != nil {
		return util.ReportError(err)
	}
	return util.ReportInfo(message)
}

func (m *UI) sageCatalog() []*sage.Persona {
	var dirs []string
	if cfgDir := strings.TrimSpace(home.Config()); cfgDir != "" {
		dirs = append(dirs, filepath.Join(cfgDir, "atlas", "sage"))
	}
	if cfg := m.com.Config(); cfg != nil {
		if wd := m.com.Workspace.WorkingDir(); wd != "" {
			dirs = append(dirs, filepath.Join(wd, ".atlas", "sage"))
		}
	}
	return sage.Discover(dirs)
}

func (m *UI) sagePersonaListText() string {
	catalog := m.sageCatalog()
	var b strings.Builder
	b.WriteString("Sage personas: ")
	for i, p := range catalog {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(p.Name)
	}
	return b.String()
}
