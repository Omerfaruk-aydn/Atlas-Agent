package model

import (
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	uv "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/fsext"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

const (
	minHeaderGap    = 3
	leftPadding     = 1
	rightPadding    = 1
	gapToDetailsPad = 1 // space between the gap and the details section
)

type header struct {
	// cached logo and compact logo
	logo        string
	compactLogo string

	com     *common.Common
	width   int
	frame   int
	compact bool
}

// newHeader creates a new header model.
func newHeader(com *common.Common) *header {
	h := &header{
		com: com,
	}
	h.refresh()
	return h
}

// refresh rebuilds cached logo strings using the current styles. Call
// after the theme changes.
func (h *header) refresh() {
	t := h.com.Styles
	isHyper := h.com.IsHyper()
	Atlas := "Atlas™"
	if !isHyper {
		Atlas = " " + Atlas
	}
	name := "ATLAS-AGENT"
	if isHyper {
		name = "HYPER ATLAS-AGENT"
	}
	h.compactLogo = t.Header.Atlas.Render(Atlas) + " " +
		styles.ApplyBoldForegroundGrad(t.Header.LogoGradCanvas, name, t.Header.LogoGradFromColor, t.Header.LogoGradToColor) + " "
	// Force drawHeader to re-render the wide logo on the next frame.
	h.width = 0
	h.logo = ""
}

// drawHeader draws the header for the given session. lspErrorCount comes
// from the UI's memoized LSP state: drawing runs on every frame and must not
// probe the workspace (a synchronous HTTP round-trip in client/server mode).
func (h *header) drawHeader(
	scr uv.Screen,
	area uv.Rectangle,
	session *session.Session,
	compact bool,
	detailsOpen bool,
	width int,
	lspErrorCount int,
	hyperCredits *int,
	frame int,
) {
	t := h.com.Styles
	// The wide logo animates, so it also has to be re-rendered whenever the
	// frame advances. The compact logo is static, so frame changes are
	// ignored there.
	if width != h.width || compact != h.compact || (!compact && frame != h.frame) {
		h.logo = renderLogo(h.com.Styles, compact, h.com.IsHyper(), width, frame)
	}

	h.width = width
	h.frame = frame
	h.compact = compact

	if !compact || session == nil {
		uv.NewStyledString(h.logo).Draw(scr, area)
		return
	}

	if session.ID == "" {
		return
	}

	var b strings.Builder
	b.WriteString(h.compactLogo)

	availDetailWidth := width - leftPadding - rightPadding - lipgloss.Width(b.String()) - minHeaderGap - gapToDetailsPad
	details := renderHeaderDetails(
		h.com,
		session,
		lspErrorCount,
		detailsOpen,
		availDetailWidth,
		hyperCredits,
	)

	remainingWidth := width -
		lipgloss.Width(b.String()) -
		lipgloss.Width(details) -
		leftPadding -
		rightPadding -
		gapToDetailsPad

	// The space between the logo and the session details is left empty
	// rather than filled: the bar is a line of type, and a rule drawn
	// across it competes with the type for no gain.
	if remainingWidth > 0 {
		b.WriteString(strings.Repeat(" ", remainingWidth))
		b.WriteString(" ")
	}

	b.WriteString(details)

	view := uv.NewStyledString(
		t.Header.Wrapper.Padding(0, rightPadding, 0, leftPadding).Render(b.String()),
	)
	view.Draw(scr, area)
}

type sessionActiveModeProvider interface {
	ActiveMode(sessionID string) string
}

// workspaceActiveMode reads the workspace's active mode for sessionID via an
// optional interface so the UI stays decoupled from the workspace package's
// concrete method set.
func workspaceActiveMode(com *common.Common, sessionID string) string {
	if com == nil || com.Workspace == nil {
		return ""
	}
	var ws any = com.Workspace
	if provider, ok := ws.(sessionActiveModeProvider); ok {
		return strings.TrimSpace(provider.ActiveMode(sessionID))
	}
	return ""
}

// renderHeaderDetails renders the details section of the header.
func renderHeaderDetails(
	com *common.Common,
	session *session.Session,
	lspErrorCount int,
	detailsOpen bool,
	availWidth int,
	hyperCredits *int,
) string {
	t := com.Styles

	var parts []string

	if cfg := com.Config(); cfg != nil && cfg.Options != nil && cfg.Options.SafeMode {
		parts = append(parts, t.LSP.ErrorDiagnostic.Render(com.Text("SAFE MODE — customizations disabled")))
	}
	if lspErrorCount > 0 {
		parts = append(parts, t.LSP.ErrorDiagnostic.Render(fmt.Sprintf("%s%d", styles.LSPErrorIcon, lspErrorCount)))
	}
	sessionID := ""
	if session != nil {
		sessionID = session.ID
	}
	if mode := workspaceActiveMode(com, sessionID); mode != "" {
		parts = append(parts, t.Header.Mode.Render(com.Text("Mode: ")+mode))
	}

	// The only other trace of a goal is a status-bar message that clears
	// itself after a few seconds, which is indistinguishable from the
	// goal never having been set once it is gone. This is placed early
	// among the header's parts, ahead of the context percentage, so a
	// tight terminal width trims it last rather than first.
	if goal := strings.TrimSpace(session.Goal); goal != "" {
		const goalPreviewWidth = 24
		preview := ansi.Truncate(goal, goalPreviewWidth, "…")
		parts = append(parts, t.Header.Percentage.Render("🎯 "+preview))
	}

	agentCfg := com.Config().Agents[config.AgentCoder]
	model := com.Config().GetModelByType(agentCfg.Model)
	if model != nil && model.ContextWindow > 0 {
		percentage := (float64(session.CompletionTokens+session.PromptTokens) / float64(model.ContextWindow)) * 100
		percentageText := fmt.Sprintf("%d%%", int(percentage))
		if session.EstimatedUsage {
			percentageText = "~" + percentageText
		}
		formattedPercentage := t.Header.Percentage.Render(percentageText)
		parts = append(parts, formattedPercentage)
	}

	if com.IsHyper() && hyperCredits != nil {
		hc := t.Header.HypercreditIcon.Render(styles.HypercreditIcon) + " " + t.Header.Percentage.Render(common.FormatCredits(*hyperCredits))
		parts = append(parts, hc)
	}

	const keystroke = "ctrl+d"
	if detailsOpen {
		parts = append(parts, t.Header.Keystroke.Render(keystroke)+t.Header.KeystrokeTip.Render(com.Text(" close")))
	} else {
		parts = append(parts, t.Header.Keystroke.Render(keystroke)+t.Header.KeystrokeTip.Render(com.Text(" open ")))
	}

	dot := t.Header.Separator.Render(" • ")
	metadata := strings.Join(parts, dot)
	metadata = dot + metadata

	const dirTrimLimit = 4
	cwd := fsext.DirTrim(fsext.PrettyPath(com.Workspace.WorkingDir()), dirTrimLimit)
	cwd = t.Header.WorkingDir.Render(cwd)

	result := cwd + metadata
	return ansi.Truncate(result, max(0, availWidth), "…")
}
