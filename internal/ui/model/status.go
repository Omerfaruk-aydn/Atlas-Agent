package model

import (
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	uv "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/help"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/util"
)

// DefaultStatusTTL is the default time-to-live for status messages.
const DefaultStatusTTL = 5 * time.Second

// Status is the status bar and help model.
type Status struct {
	com      *common.Common
	hideHelp bool
	help     help.Model
	helpKm   help.KeyMap
	msg      util.InfoMsg
	// right is the steady status cluster (model · branch · context · cost
	// · lines) rendered flush right of the help line. The UI refreshes it
	// each frame from cached state; it is never probed here.
	right string
}

// NewStatus creates a new status bar and help model.
func NewStatus(com *common.Common, km help.KeyMap) *Status {
	s := new(Status)
	s.com = com
	s.help = help.New()
	s.help.Styles = com.Styles.Help
	s.helpKm = km
	return s
}

// SetInfoMsg sets the status info message.
func (s *Status) SetInfoMsg(msg util.InfoMsg) {
	s.msg = msg
}

// SetRight sets the steady status cluster shown flush right of the help
// line. Pass "" to hide it.
func (s *Status) SetRight(right string) {
	s.right = right
}

// workspaceSageOn reports whether Sage mode is enabled in the workspace's
// saved configuration.
func workspaceSageOn(com *common.Common) bool {
	if com == nil || com.Workspace == nil {
		return false
	}
	cfg := com.Workspace.Config()
	return cfg != nil && cfg.Sage.Enabled
}

// ClearInfoMsg clears the status info message.
func (s *Status) ClearInfoMsg() {
	s.msg = util.InfoMsg{}
}

// SetWidth sets the width of the status bar and help view.
func (s *Status) SetWidth(width int) {
	helpStyle := s.com.Styles.Status.Help
	horizontalPadding := helpStyle.GetPaddingLeft() + helpStyle.GetPaddingRight()
	s.help.SetWidth(width - horizontalPadding)
}

// ShowingAll returns whether the full help view is shown.
func (s *Status) ShowingAll() bool {
	return s.help.ShowAll
}

// ToggleHelp toggles the full help view.
func (s *Status) ToggleHelp() {
	s.help.ShowAll = !s.help.ShowAll
}

// SetHideHelp sets whether the app is on the onboarding flow.
func (s *Status) SetHideHelp(hideHelp bool) {
	s.hideHelp = hideHelp
}

// Draw draws the status bar onto the screen.
func (s *Status) Draw(scr uv.Screen, area uv.Rectangle) {
	w := area.Dx()

	// The right side is either the transient info chip (it must win so the
	// result is impossible to miss) or the steady status cluster plus the
	// mode badge. The help keys on the left stay visible either way, which
	// is the point of splitting the bar in two regions.
	var right string
	if !s.msg.IsEmpty() {
		right = s.renderInfo(s.msg, w)
	} else {
		right = s.right
		if mode := workspaceActiveMode(s.com, ""); mode != "" {
			badge := s.com.Styles.Status.Mode.Render(s.com.Text("Mode: ") + mode)
			if right != "" {
				right += "  " + badge
			} else {
				right = badge
			}
		}
		if workspaceSageOn(s.com) {
			badge := s.com.Styles.Status.Mode.Render(s.com.Text("Sage"))
			if right != "" {
				right += "  " + badge
			} else {
				right = badge
			}
		}
	}
	if rightW := lipgloss.Width(right); rightW > w {
		right = ansi.Truncate(right, w, "…")
	}
	rightW := lipgloss.Width(right)

	left := ""
	if !s.hideHelp {
		left = s.com.Styles.Status.Help.Render(s.help.View(s.helpKm))
	}

	if right == "" {
		if left != "" {
			uv.NewStyledString(left).Draw(scr, area)
		}
		return
	}

	availLeft := w - rightW - 1
	if availLeft < 0 {
		availLeft = 0
	}
	left = ansi.Truncate(left, availLeft, "…")
	leftW := lipgloss.Width(left)
	gap := max(1, w-leftW-rightW)
	uv.NewStyledString(left+strings.Repeat(" ", gap)+right).Draw(scr, area)
}

// renderInfo renders the transient info chip and its message, truncated to
// the available width. It no longer pads the message to full width because
// the help keys now own the left half of the bar.
func (s *Status) renderInfo(info util.InfoMsg, width int) string {
	var indStyle lipgloss.Style
	var msgStyle lipgloss.Style
	switch info.Type {
	case util.InfoTypeError:
		indStyle, msgStyle = s.com.Styles.Status.ErrorIndicator, s.com.Styles.Status.ErrorMessage
	case util.InfoTypeWarn:
		indStyle, msgStyle = s.com.Styles.Status.WarnIndicator, s.com.Styles.Status.WarnMessage
	case util.InfoTypeUpdate:
		indStyle, msgStyle = s.com.Styles.Status.UpdateIndicator, s.com.Styles.Status.UpdateMessage
	case util.InfoTypeInfo:
		indStyle, msgStyle = s.com.Styles.Status.InfoIndicator, s.com.Styles.Status.InfoMessage
	case util.InfoTypeSuccess:
		indStyle, msgStyle = s.com.Styles.Status.SuccessIndicator, s.com.Styles.Status.SuccessMessage
	}

	ind := indStyle.String()
	indWidth := lipgloss.Width(ind)
	msgPad := msgStyle.GetPaddingLeft() + msgStyle.GetPaddingRight()
	avail := max(0, width-indWidth-msgPad)
	text := strings.Join(strings.Split(info.Msg, "\n"), " ")
	text = ansi.Truncate(text, avail, "…")
	return ind + msgStyle.Render(text)
}

// clearInfoMsgCmd returns a command that clears the info message after the
// given TTL.
func clearInfoMsgCmd(ttl time.Duration) tea.Cmd {
	return tea.Tick(ttl, func(time.Time) tea.Msg {
		return util.ClearStatusMsg{}
	})
}
