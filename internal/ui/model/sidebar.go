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
	if len(usage) > 0 {
		lines = append(lines, strings.Join(usage, t.Section.Counter.Render(" · ")))
	}

	return rgbCard(modelCardFitWidth(width, lines), m.bannerFrame, lines...)
}

// modelCardFitWidth shrinks the card to its widest line (plus the card
// chrome), so it hugs its content instead of stretching the full width.
func modelCardFitWidth(avail int, lines []string) int {
	content := 0
	for _, line := range lines {
		content = max(content, lipgloss.Width(line))
	}
	return min(max(0, avail), content+cardChrome+2)
}

// contextMeter draws an eight-cell context-usage bar. The filled cells use
// the status colour (green, amber near the limit, red past it) and the empty
// cells stay in the separator tone, so the bar reads as a meter rather than a
// dashed line in one colour.
func contextMeter(t *uistyles.Styles, pct float64) string {
	const cells = 8
	filled := int(pct/100*float64(cells) + 0.5)
	filled = max(0, min(cells, filled))
	if pct > 0 && filled == 0 {
		filled = 1
	}
	fg := t.Resource.OnlineIcon.GetForeground()
	switch {
	case pct >= 90:
		fg = t.Resource.ErrorIcon.GetForeground()
	case pct >= 70:
		fg = t.Resource.NeedsAuthIcon.GetForeground()
	}
	bar := lipgloss.NewStyle().Foreground(fg).Render(strings.Repeat("▰", filled)) +
		t.Section.Line.Render(strings.Repeat("▱", cells-filled))
	return bar + " " + t.ModelInfo.TokenPercentage.Render(fmt.Sprintf("%.0f%%", pct))
}

// compactTokenCount formats a token count the way the model row has always
// shown it: 20.7K, 1.2M, or a bare number below a thousand.
func compactTokenCount(n int64) string {
	format := func(v float64) string {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0")
	}
	switch {
	case n >= 1_000_000:
		return format(float64(n)/1_000_000) + "M"
	case n >= 1_000:
		return format(float64(n)/1_000) + "K"
	default:
		return fmt.Sprintf("%d", n)
	}
}

// renderMasthead is the sidebar's fixed top plate: two hairlines around a
// tracked-caps ATLAS wordmark. The whole plate sweeps RGB at 60 fps.
func renderMasthead(width, frame int) string {
	var b strings.Builder
	b.WriteString(rgbRule(width, frame, 0))
	b.WriteByte('\n')

	const label = "A T L A S"
	if width > 0 {
		b.WriteString(rgbLine(label, width-2, frame))
	}
	b.WriteByte('\n')
	b.WriteString(rgbRule(width, frame, width/2))
	return b.String()
}

func rgbRule(width, frame, offset int) string {
	if width <= 0 {
		return ""
	}
	var b strings.Builder
	for i := range width {
		b.WriteString(rgbCell("─", offset+i, frame))
	}
	return b.String()
}

func rgbLine(text string, width, frame int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(text)
	if lipgloss.Width(text) > width {
		text = ansi.Truncate(text, width, "…")
		runes = []rune(text)
	}
	var b strings.Builder
	left := max(0, (width-lipgloss.Width(text))/2)
	b.WriteString(strings.Repeat(" ", left))
	for i, r := range runes {
		b.WriteString(lipgloss.NewStyle().Foreground(rgbHue(float64(i)/24, frame)).Render(string(r)))
	}
	if pad := width - left - lipgloss.Width(text); pad > 0 {
		b.WriteString(strings.Repeat(" ", pad))
	}
	return b.String()
}

// rgbCard frames the model block in a full-width rounded card whose border
// sweeps a rainbow at the banner frame rate. The content keeps its theme
// colours; the sweep is on the frame so the block reads as a live status
// readout rather than another static list.
func rgbCard(width, frame int, lines ...string) string {
	inner := max(1, width-2)
	contentWidth := max(1, width-4)
	rows := make([]string, 0, len(lines)+2)
	rows = append(rows, rgbEdge("╭", "─", "╮", inner, frame, 0))
	for i, line := range lines {
		edge := lipgloss.NewStyle().
			Foreground(rgbHue(float64(i)/float64(max(1, len(lines))), frame)).
			Render("│")
		line = ansi.Truncate(line, contentWidth, "…")
		rows = append(rows, edge+" "+lipgloss.NewStyle().Width(contentWidth).Render(line)+" "+edge)
	}
	rows = append(rows, rgbEdge("╰", "─", "╯", inner, frame, inner/2))
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// rgbEdge draws one horizontal edge with a hue that changes per cell and
// travels with the frame.
func rgbEdge(left, fill, right string, inner, frame, offset int) string {
	var b strings.Builder
	b.WriteString(rgbCell(left, offset, frame))
	for i := range inner {
		b.WriteString(rgbCell(fill, offset+1+i, frame))
	}
	b.WriteString(rgbCell(right, offset+1+inner, frame))
	return b.String()
}

func rgbCell(glyph string, pos, frame int) string {
	return lipgloss.NewStyle().Foreground(rgbHue(float64(pos)/24, frame)).Render(glyph)
}

// rgbHue maps a position and frame to a vivid hue. The position term spreads
// the colours across the border; the frame term makes the pattern travel, a
// full cycle taking a little under two seconds at 60fps.
func rgbHue(pos float64, frame int) color.RGBA {
	return hslColor(pos+float64(frame)/120, 0.85, 0.62)
}

func hslColor(hue, saturation, lightness float64) color.RGBA {
	hue = math.Mod(hue, 1)
	if hue < 0 {
		hue++
	}
	c := (1 - math.Abs(2*lightness-1)) * saturation
	x := c * (1 - math.Abs(math.Mod(hue*6, 2)-1))
	m := lightness - c/2
	var r, g, b float64
	switch {
	case hue < 1.0/6:
		r, g, b = c, x, 0
	case hue < 2.0/6:
		r, g, b = x, c, 0
	case hue < 3.0/6:
		r, g, b = 0, c, x
	case hue < 4.0/6:
		r, g, b = 0, x, c
	case hue < 5.0/6:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return color.RGBA{
		R: uint8(math.Round((r + m) * 255)),
		G: uint8(math.Round((g + m) * 255)),
		B: uint8(math.Round((b + m) * 255)),
		A: 255,
	}
}

// updateSidebarScrollState renders the sidebar content and computes scroll
// state (scrollability, max offset, clamp) before drawing. This keeps all
// state mutation in the update path rather than in the draw function.
func (m *UI) updateSidebarScrollState() {
	if m.session == nil || m.isCompact {
		return
	}

	t := m.com.Styles
	width := m.layout.sidebar.Dx()

	contentWidth := max(width-2, 1)

	masthead := renderMasthead(contentWidth, m.bannerFrame)
	title := t.Sidebar.SessionTitle.Bold(true).Width(contentWidth).MaxHeight(2).Render(m.session.Title)
	cwd := common.PrettyPath(t, m.com.Workspace.WorkingDir(), contentWidth)
	gitLine := m.gitStatusLine(contentWidth)

	contentHeight := m.layout.sidebar.Dy()

	const (
		sidebarFilesMax  = 3
		sidebarJobsMax   = 3
		sidebarLSPMax    = 4
		sidebarMCPMax    = 3
		sidebarSkillsMax = 12
	)

	// Render all items without truncation; virtual scrolling handles overflow.
	lspSection := m.lspInfo(contentWidth, sidebarLSPMax, true)
	mcpSection := m.mcpInfo(contentWidth, sidebarMCPMax, true)
	skillsSection := m.skillsInfo(contentWidth, sidebarSkillsMax, true)
	filesSection := m.filesInfo(m.com.Workspace.WorkingDir(), contentWidth, sidebarFilesMax, true)
	jobsSection := m.jobsInfo(contentWidth, sidebarJobsMax, true)
	goalSection := m.goalInfo(contentWidth, true)

	pathBlock := cwd
	if gitLine != "" {
		pathBlock = lipgloss.JoinVertical(lipgloss.Left, cwd, gitLine)
	}

	// A section that has nothing to say is omitted entirely: an empty
	// "None" row costs as much vertical space as real information and
	// turns the column into a stack of rules.
	sections := []string{"", masthead, "", title, "", pathBlock, "", m.modelInfo(contentWidth)}
	appendSection := func(section string) {
		if strings.TrimSpace(section) != "" {
			sections = append(sections, "", section)
		}
	}
	appendSection(goalSection)
	appendSection(filesSection)
	appendSection(jobsSection)
	appendSection(lspSection)
	appendSection(mcpSection)
	appendSection(skillsSection)

	content := lipgloss.JoinVertical(lipgloss.Left, sections...)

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
