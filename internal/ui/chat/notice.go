package chat

import (
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/list"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

// NoticeItem is a transient, muted transcript row used to mark a prompt that
// was queued or steered instead of starting its own turn. It is UI-only and
// not persisted; the real user message still arrives from the server.
type NoticeItem struct {
	*list.Versioned
	id    string
	label string
	text  string
	sty   *styles.Styles
}

// NewNoticeItem creates a muted notice row.
func NewNoticeItem(sty *styles.Styles, id, label, text string) *NoticeItem {
	return &NoticeItem{
		Versioned: list.NewVersioned(),
		id:        id,
		label:     label,
		text:      text,
		sty:       sty,
	}
}

// ID implements [MessageItem].
func (n *NoticeItem) ID() string { return n.id }

// Finished reports that a notice never animates or streams.
func (n *NoticeItem) Finished() bool { return true }

// Render implements [list.Item].
func (n *NoticeItem) Render(width int) string { return n.render(width) }

// RawRender implements [list.RawRenderable].
func (n *NoticeItem) RawRender(width int) string { return n.render(width) }

func (n *NoticeItem) render(width int) string {
	first := strings.TrimSpace(n.text)
	if idx := strings.IndexByte(first, '\n'); idx >= 0 {
		first = first[:idx]
	}
	if r := []rune(first); len(r) > 100 {
		first = string(r[:100]) + "…"
	}
	line := n.label
	if first != "" {
		line += " · " + first
	}
	return lipgloss.NewStyle().Width(max(0, width)).Render(
		n.sty.Resource.AdditionalText.Render(line),
	)
}
