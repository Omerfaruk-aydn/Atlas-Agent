package dialog

import (
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	uv "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/help"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/key"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

// SwarmID is the identifier for the "/swarm" board status dialog.
const SwarmID = "swarm"

const (
	swarmMaxWidth  = dialogMaxWidthL
	swarmMaxHeight = 30
)

// SwarmBoard displays the formatted multi-line status of a session's swarm
// board in a scrollable overlay dialog.
type SwarmBoard struct {
	com       *common.Common
	titleInfo string
	content   string
	yOffset   int

	rendered      []string
	renderedWidth int
	renderedFor   *styles.Styles

	help   help.Model
	keyMap struct {
		Up       key.Binding
		Down     key.Binding
		PageUp   key.Binding
		PageDown key.Binding
		Close    key.Binding
	}
}

var _ Dialog = (*SwarmBoard)(nil)

// NewSwarmBoard creates a scrollable dialog displaying the swarm board.
func NewSwarmBoard(com *common.Common, titleInfo, content string) *SwarmBoard {
	d := &SwarmBoard{
		com:       com,
		titleInfo: titleInfo,
		content:   content,
	}
	h := help.New()
	h.Styles = com.Styles.DialogHelpStyles()
	d.help = h

	d.keyMap.Up = key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", com.Text("scroll up")))
	d.keyMap.Down = key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", com.Text("scroll down")))
	d.keyMap.PageUp = key.NewBinding(key.WithKeys("pgup", "b"), key.WithHelp("pgup", com.Text("page up")))
	d.keyMap.PageDown = key.NewBinding(key.WithKeys("pgdown", "f", " "), key.WithHelp("pgdn", com.Text("page down")))
	d.keyMap.Close = key.NewBinding(key.WithKeys("esc", "alt+esc", "q", "enter"), key.WithHelp("esc", com.Text("dismiss")))
	return d
}

// ID implements Dialog.
func (d *SwarmBoard) ID() string {
	return SwarmID
}

// HandleMsg implements Dialog.
func (d *SwarmBoard) HandleMsg(msg tea.Msg) Action {
	keyMsg, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	switch {
	case key.Matches(keyMsg, d.keyMap.Close):
		return ActionClose{}
	case key.Matches(keyMsg, d.keyMap.Up):
		d.scroll(-1)
	case key.Matches(keyMsg, d.keyMap.Down):
		d.scroll(1)
	case key.Matches(keyMsg, d.keyMap.PageUp):
		d.scroll(-10)
	case key.Matches(keyMsg, d.keyMap.PageDown):
		d.scroll(10)
	}
	return nil
}

func (d *SwarmBoard) scroll(delta int) {
	d.yOffset = max(0, d.yOffset+delta)
}

func (d *SwarmBoard) body(width int) []string {
	t := d.com.Styles
	if d.rendered != nil && d.renderedWidth == width && d.renderedFor == t {
		return d.rendered
	}

	wrap := lipgloss.NewStyle().Width(width)
	rawLines := strings.Split(d.content, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, raw := range rawLines {
		if raw == "" {
			lines = append(lines, "")
			continue
		}
		lines = append(lines, strings.Split(wrap.Render(raw), "\n")...)
	}

	d.rendered, d.renderedWidth, d.renderedFor = lines, width, t
	return lines
}

// Cursor implements Dialog. The swarm board has no text input.
func (d *SwarmBoard) Cursor() *tea.Cursor {
	return nil
}

// Draw implements Dialog.
func (d *SwarmBoard) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := d.com.Styles
	width := max(0, min(swarmMaxWidth, area.Dx()-t.Dialog.View.GetHorizontalBorderSize()))
	height := max(0, min(swarmMaxHeight, area.Dy()-t.Dialog.View.GetVerticalBorderSize()))
	innerWidth := max(1, width-t.Dialog.View.GetHorizontalFrameSize())

	helpView := renderDialogHelp(t, &d.help, d, innerWidth)
	bodyHeight := max(1, height-t.Dialog.View.GetVerticalFrameSize()-lipgloss.Height(helpView)-2)

	lines := d.body(innerWidth)
	d.yOffset = min(d.yOffset, max(0, len(lines)-bodyHeight))
	visible := lines[d.yOffset:min(len(lines), d.yOffset+bodyHeight)]

	rc := NewRenderContext(t, width)
	rc.Title = "/swarm"
	if d.titleInfo != "" {
		rc.TitleInfo = t.Resource.AdditionalText.Render(d.titleInfo)
	}
	rc.Help = helpView
	rc.AddPart(strings.Join(visible, "\n"))

	DrawCenter(scr, area, rc.Render())
	return nil
}

// ShortHelp implements help.KeyMap.
func (d *SwarmBoard) ShortHelp() []key.Binding {
	return []key.Binding{d.keyMap.Up, d.keyMap.Down, d.keyMap.Close}
}

// FullHelp implements help.KeyMap.
func (d *SwarmBoard) FullHelp() [][]key.Binding {
	return [][]key.Binding{d.ShortHelp()}
}
