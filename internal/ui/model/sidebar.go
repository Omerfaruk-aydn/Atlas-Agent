package model

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	mcp "github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools/mcp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	uv "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	uistyles "github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

// gitStatusLine renders the branch/ahead-behind/changed-file readout shown
// under the working directory path. Returns "" when the workspace isn't a
// git repo (or the probe hasn't landed yet), so the sidebar layout simply
// omits the line rather than showing an empty one.
func (m *UI) gitStatusLine(width int) string {
	st := m.gitStatus
	if !st.isRepo || st.branch == "" {
		return ""
	}
	t := m.com.Styles
	var b strings.Builder
	b.WriteString(st.branch)
	if st.ahead > 0 {
		fmt.Fprintf(&b, " ↑%d", st.ahead)
	}
	if st.behind > 0 {
		fmt.Fprintf(&b, " ↓%d", st.behind)
	}
	line := t.Sidebar.WorkingDir.Render(b.String())
	if st.changed > 0 {
		line += " " + t.Files.Additions.Render(fmt.Sprintf("+%d", st.changed))
	}
	return lipgloss.NewStyle().Width(width).Render(line)
}

// modelInfo renders the current model as a compact card: name and provider
// on the first lines, then one metrics row with the reasoning mode, a small
// context meter and the cost readout. The card is a single visual block so
// the eye lands on the model before the resource lists below it.
func (m *UI) modelInfo(width int) string {
	t := m.com.Styles
	model := m.selectedLargeModel()

	name := m.com.Text("No model")
	provider := ""
	reasoning := ""
	if model != nil {
		name = model.CatwalkCfg.Name
		if providerConfig, ok := m.com.Config().Providers.Get(model.ModelCfg.Provider); ok {
			provider = providerConfig.Name
		}
		if model.CatwalkCfg.CanReason {
			if len(model.CatwalkCfg.ReasoningLevels) == 0 {
				if model.ModelCfg.Think {
					reasoning = m.com.Text("On")
				} else {
					reasoning = m.com.Text("Off")
				}
			} else {
				effort := cmp.Or(model.ModelCfg.ReasoningEffort, model.CatwalkCfg.DefaultReasoningEffort)
				reasoning = common.FormatReasoningEffort(effort)
			}
		}
	}

	lines := []string{
		t.ModelInfo.Icon.Foreground(t.Section.Bar.GetForeground()).Render(uistyles.ModelIcon) + " " +
			t.ModelInfo.Name.Bold(true).Render(name),
	}

	// The provider and reasoning share a line. The bare provider name and
	// the short effort label fit where "via … · Reasoning …" would truncate
	// the cost below.
	var meta []string
	if provider != "" {
		meta = append(meta, t.ModelInfo.Provider.Render(provider))
	}
	if reasoning != "" {
		meta = append(meta, t.ModelInfo.Reasoning.PaddingLeft(0).Render(reasoning))
	}
	if len(meta) > 0 {
		lines = append(lines, strings.Join(meta, t.Section.Counter.Render(" · ")))
	}

	var usage []string
	if model != nil && m.session != nil {
		used := m.session.CompletionTokens + m.session.PromptTokens
		var pct float64
		if model.CatwalkCfg.ContextWindow > 0 {
			pct = float64(used) / float64(model.CatwalkCfg.ContextWindow) * 100
		}
		usage = append(usage, contextMeter(t, pct))
		if used > 0 || m.session.Cost > 0 {
			usage = append(usage,
				t.ModelInfo.TokenCount.Render(compactTokenCount(used)),
				t.ModelInfo.Cost.Render(fmt.Sprintf("$%.2f", m.session.Cost)),
			)
		}
	}
	var modelName string
	if model != nil {
		modelName = model.CatwalkCfg.Name
	}
	return common.ModelInfo(m.com.Styles, modelName, providerName, reasoningInfo, modelContext, width, nil)
}

// updateSidebarScrollState renders the sidebar content and computes scroll
// state (scrollability, max offset, clamp) before drawing. This keeps all
// state mutation in the update path rather than in the draw function.
func (m *UI) updateSidebarScrollState() {
	if m.session == nil || m.isCompact {
		return
	}

	const logoHeightBreakpoint = 30

	t := m.com.Styles
	width := m.layout.sidebar.Dx()
	height := m.layout.sidebar.Dy()

	contentWidth := max(width-2, 1)

	title := t.Sidebar.SessionTitle.Width(contentWidth).MaxHeight(2).Render(m.session.Title)
	cwd := common.PrettyPath(t, m.com.Workspace.WorkingDir(), contentWidth)
	gitLine := m.gitStatusLine(contentWidth)
	sidebarLogo := m.sidebarLogo
	if height < logoHeightBreakpoint {
		sidebarLogo = lipgloss.JoinVertical(lipgloss.Left, logo.SmallRender(m.com.Styles, contentWidth, logo.Opts{
			Hyper: m.com.IsHyper(),
		}), "")
	}

	var logoRect, contentRect image.Rectangle
	layout.Vertical(
		layout.Len(lipgloss.Height(sidebarLogo)),
		layout.Fill(1),
	).Split(m.layout.sidebar).Assign(&logoRect, &contentRect)

	contentHeight := contentRect.Dy()

	// Render all items without truncation; virtual scrolling handles overflow.
	lspSection := m.lspInfo(contentWidth, len(m.lspStates), true)
	mcpSection := m.mcpInfo(contentWidth, mcpCount(m.com.Config().MCP.Sorted(), m.mcpStates), true)
	skillsSection := m.skillsInfo(contentWidth, len(m.skillStatusItems()), true)
	filesSection := m.filesInfo(m.com.Workspace.WorkingDir(), contentWidth, fileChangeCount(m.sessionFiles), true)
	jobsSection := m.jobsInfo(contentWidth, m.runningJobsCount(), true)
	goalSection := m.goalInfo(contentWidth, true)

	pathBlock := cwd
	if gitLine != "" {
		pathBlock = lipgloss.JoinVertical(lipgloss.Left, cwd, gitLine)
	}

	// Build the scrollable content.
	content := lipgloss.JoinVertical(
		lipgloss.Left,
		title,
		"",
		pathBlock,
		"",
		m.modelInfo(contentWidth),
		"",
		goalSection,
		"",
		filesSection,
		"",
		jobsSection,
		"",
		lspSection,
		"",
		mcpSection,
		"",
		skillsSection,
	)

	totalLines := strings.Count(content, "\n") + 1
	m.sidebarContent = content
	m.sidebarTotalLines = totalLines
	m.sidebarContentWidth = contentWidth
	m.sidebarContentHeight = contentHeight
	m.sidebarDrawLogo = sidebarLogo
	m.sidebarScrollable = totalLines > contentHeight
	m.sidebarMaxOffsetVal = max(0, totalLines-contentHeight)

	// If the sidebar is focused but no longer scrollable (e.g. after a
	// resize), return focus to the chat.
	if m.focus == uiFocusSidebar && !m.sidebarScrollable {
		m.focus = uiFocusMain
		m.chat.Focus()
	}

	// Clamp sidebarOffset.
	if m.sidebarOffset > m.sidebarMaxOffsetVal {
		m.sidebarOffset = m.sidebarMaxOffsetVal
	}
}

// drawSidebar renders the chat sidebar with a fixed logo and a
// virtual-scrolling content area with an auto-hiding scrollbar. While the
// sidebar is focused, the scrollbar stays visible.
func (m *UI) drawSidebar(scr uv.Screen, area uv.Rectangle) {
	if m.session == nil {
		return
	}

	sidebarLogo := m.sidebarDrawLogo
	contentWidth := m.sidebarContentWidth
	contentHeight := m.sidebarContentHeight
	totalLines := m.sidebarTotalLines

	var logoRect, contentRect image.Rectangle
	layout.Vertical(
		layout.Len(lipgloss.Height(sidebarLogo)),
		layout.Fill(1),
	).Split(area).Assign(&logoRect, &contentRect)

	// Slice visible lines.
	end := min(m.sidebarOffset+contentHeight, totalLines)
	lines := strings.Split(m.sidebarContent, "\n")
	visibleLines := lines[m.sidebarOffset:end]
	visibleStr := strings.Join(visibleLines, "\n")

	// Determine scrollbar visibility: always visible when focused, otherwise
	// auto-hide.
	scrollbarVisible := totalLines > contentHeight && (m.sidebarScrollbarVisible || m.focus == uiFocusSidebar)

	// Draw the fixed logo.
	uv.NewStyledString(
		lipgloss.NewStyle().
			MaxWidth(contentWidth).
			MaxHeight(lipgloss.Height(sidebarLogo)).
			Render(sidebarLogo),
	).Draw(scr, logoRect)

	// Draw the visible content in the scrollable area.
	uv.NewStyledString(
		lipgloss.NewStyle().
			MaxWidth(contentWidth).
			MaxHeight(contentHeight).
			Render(visibleStr),
	).Draw(scr, contentRect)

	// Record where the scrollbar is before deciding whether to paint it: the
	// column stays grabbable while the bar is auto-hidden, the same as the
	// chat's. See the scrollbarHit type for why hover cannot reveal it.
	m.sidebarScrollbarRect = image.Rectangle{
		Min: image.Point{X: area.Max.X - 1, Y: contentRect.Min.Y},
		Max: image.Point{X: area.Max.X, Y: contentRect.Min.Y + contentHeight},
	}
	m.sidebarScrollbarGeom, m.sidebarScrollbarOK = common.ScrollbarLayout(
		contentHeight, totalLines, contentHeight, m.sidebarOffset)

	// Draw scrollbar in the reserved column.
	if scrollbarVisible && m.sidebarScrollbarOK {
		scrollbar := common.ScrollbarFromLayout(m.com.Styles, contentHeight, m.sidebarScrollbarGeom)
		if scrollbar != "" {
			uv.NewStyledString(scrollbar).Draw(scr, m.sidebarScrollbarRect)
		}
	}
}

// sidebarScrollbarDown starts a sidebar scrollbar drag when the press landed
// in its column, mirroring [Chat.HandleScrollbarDown]: the thumb is grabbed
// where it was pressed, and a press on the bare track jumps the thumb to the
// cursor rather than paging towards it.
func (m *UI) sidebarScrollbarDown(x, y int) tea.Cmd {
	// Widened to the left by the same slack as the chat's; a one-cell target
	// cannot be aimed at. See scrollbarGrabSlack.
	grab := m.sidebarScrollbarRect
	grab.Min.X -= scrollbarGrabSlack
	if !m.sidebarScrollbarOK || !image.Pt(x, y).In(grab) {
		return nil
	}

	row := y - m.sidebarScrollbarRect.Min.Y
	g := m.sidebarScrollbarGeom
	m.sidebarScrollbarDrag = true
	if row >= g.ThumbPos && row < g.ThumbPos+g.ThumbSize {
		m.sidebarScrollbarGrab = row - g.ThumbPos
	} else {
		m.sidebarScrollbarGrab = g.ThumbSize / 2
	}
	return m.sidebarScrollbarMove(y)
}

// sidebarScrollbarMove moves the sidebar thumb to follow the cursor. Rows
// outside the track are clamped, so dragging past either end pins the sidebar
// to its top or bottom.
func (m *UI) sidebarScrollbarMove(y int) tea.Cmd {
	if !m.sidebarScrollbarDrag || !m.sidebarScrollbarOK {
		return nil
	}

	row := y - m.sidebarScrollbarRect.Min.Y - m.sidebarScrollbarGrab
	offset := m.sidebarScrollbarGeom.OffsetForThumbPos(row)
	offset = max(0, min(offset, m.sidebarMaxOffsetVal))
	if offset == m.sidebarOffset {
		return nil
	}

	m.sidebarOffset = offset
	m.sidebarScrollbarSeq++
	m.sidebarScrollbarVisible = true
	return sidebarScrollbarHideCmd(m.sidebarScrollbarSeq)
}

// fileChangeCount returns the number of session files with non-zero additions
// or deletions.
func fileChangeCount(files []SessionFile) int {
	count := 0
	for _, f := range files {
		if f.Additions == 0 && f.Deletions == 0 {
			continue
		}
		count++
	}
	return count
}

// mcpCount returns the number of MCP servers that have a state entry.
func mcpCount(mcpCfgs []config.MCP, states map[string]mcp.ClientInfo) int {
	count := 0
	for _, cfg := range mcpCfgs {
		if _, ok := states[cfg.Name]; ok {
			count++
		}
	}
	return count
}
