package model

import (
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools/mcp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

// mcpInfo renders the MCP status section showing active MCP clients and their
// tool/prompt counts.
func (m *UI) mcpInfo(width, maxItems int, isSection bool) string {
	t := m.com.Styles
	count := mcpCount(m.com.Config().MCP.Sorted(), m.mcpStates)
	if count == 0 && isSection {
		return ""
	}
	title := t.Resource.Heading.Render("MCPs")
	if isSection {
		title = common.SectionHeading(t, "MCPs", width, count)
	}
	return lipgloss.NewStyle().Width(width).
		Render(fmt.Sprintf("%s\n\n%s", title, m.mcpListing(width, maxItems)))
}

// mcpListing renders the MCP list on its own, without the section heading.
// See lspListing.
func (m *UI) mcpListing(width, maxItems int) string {
	var mcps []mcp.ClientInfo
	t := m.com.Styles

	for _, mcp := range m.com.Config().MCP.Sorted() {
		if state, ok := m.mcpStates[mcp.Name]; ok {
			mcps = append(mcps, state)
		}
	}

	if len(mcps) == 0 {
		return t.Resource.AdditionalText.Render(m.com.Text("None"))
	}
	return mcpList(t, mcps, width, maxItems)
}

// mcpCounts formats tool, prompt, and resource counts for display.
func mcpCounts(t *styles.Styles, counts mcp.Counts) string {
	var parts []string
	if counts.Tools > 0 {
		parts = append(parts, t.Resource.CapabilityCount.Render(fmt.Sprintf(t.Text("%d tools"), counts.Tools)))
	}
	if counts.Prompts > 0 {
		parts = append(parts, t.Resource.CapabilityCount.Render(fmt.Sprintf(t.Text("%d prompts"), counts.Prompts)))
	}
	if counts.Resources > 0 {
		parts = append(parts, t.Resource.CapabilityCount.Render(fmt.Sprintf(t.Text("%d resources"), counts.Resources)))
	}
	return strings.Join(parts, " ")
}

// mcpList renders a list of MCP clients with their status and counts,
// truncating to maxItems if needed.
func mcpList(t *styles.Styles, mcps []mcp.ClientInfo, width, maxItems int) string {
	if maxItems <= 0 {
		return ""
	}
	var renderedMcps []string

	for _, m := range mcps {
		var icon string
		title := m.Name
		// Show "Docker MCP" instead of the config name for Docker MCP.
		if m.Name == config.DockerMCPName {
			title = "Docker MCP"
		}
		title = t.Resource.Name.Render(title)
		var description string
		var extraContent string

		switch m.State {
		case mcp.StateStarting:
			icon = t.Resource.BusyIcon.String()
			description = t.Resource.StatusText.Render("starting...")
		case mcp.StateConnected:
			icon = t.Resource.OnlineIcon.String()
			extraContent = mcpCounts(t, m.Counts)
		case mcp.StateError:
			icon = t.Resource.ErrorIcon.String()
			description = t.Resource.StatusText.Render("error")
			if m.Error != nil {
				description = t.Resource.StatusText.Render("↻ " + mcpErrorSummary(m.Error.Error(), max(8, width-8)))
			}
		case mcp.StateNeedsAuth:
			icon = t.Resource.NeedsAuthIcon.String()
			description = t.Resource.StatusText.Render(t.Text("needs authentication"))
		case mcp.StateDisabled:
			icon = t.Resource.DisabledIcon.String()
			description = t.Resource.StatusText.Render("disabled")
		default:
			icon = t.Resource.OfflineIcon.String()
		}

		renderedMcps = append(renderedMcps, common.Status(t, common.StatusOpts{
			Icon:         icon,
			Title:        title,
			Description:  description,
			ExtraContent: extraContent,
		}, width))
	}

	if len(renderedMcps) > maxItems {
		visibleItems := renderedMcps[:maxItems-1]
		remaining := len(renderedMcps) - (maxItems - 1)
		visibleItems = append(visibleItems, t.Resource.AdditionalText.Render(fmt.Sprintf(t.Text("… and %d more"), remaining)))
		return lipgloss.JoinVertical(lipgloss.Left, visibleItems...)
	}
	return lipgloss.JoinVertical(lipgloss.Left, renderedMcps...)
}

// mcpErrorSummary shortens a connection error to the row's width at a word
// boundary, so the sidebar reads as a sentence instead of a cut word.
func mcpErrorSummary(message string, width int) string {
	// Prefer the reason after the last colon ("connection refused") over a
	// long URL or address that would only be cut mid-token.
	if i := strings.LastIndex(message, ": "); i >= 0 && i+2 < len(message) {
		message = message[i+2:]
	}
	if width <= 4 || lipgloss.Width(message) <= width {
		return message
	}
	cut := ansi.Truncate(message, width-1, "")
	if i := strings.LastIndexByte(cut, ' '); i > width/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}
