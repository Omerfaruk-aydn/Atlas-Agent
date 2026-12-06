package model

import (
	"image"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	uv "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/key"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workspace"
	"github.com/stretchr/testify/require"
)

// headerTestWorkspace supplies just enough of workspace.Workspace for
// renderHeaderDetails: a config to read model info from and a working
// directory to render. Everything else is left nil and must not be
// called by the code under test.
type headerTestWorkspace struct {
	workspace.Workspace
	cfg *config.Config
}

func (w *headerTestWorkspace) Config() *config.Config   { return w.cfg }
func (w *headerTestWorkspace) WorkingDir() string       { return "/repo" }
func (w *headerTestWorkspace) ActiveMode(string) string { return "" }

// The only other trace of a goal used to be a status-bar toast that
// clears itself after a few seconds -- indistinguishable, once gone,
// from the goal never having been set. The header is where it has to
// stay visible instead.
func TestRenderHeaderDetailsShowsTheGoalUntilItIsCleared(t *testing.T) {
	sty := styles.AtlasPantera()
	com := &common.Common{
		Workspace: &headerTestWorkspace{cfg: &config.Config{Options: &config.Options{}}},
		Styles:    &sty,
	}

	withGoal := renderHeaderDetails(com, &session.Session{Goal: "ship the release"}, 0, false, 200, nil)
	require.Contains(t, withGoal, "ship the release")

	withoutGoal := renderHeaderDetails(com, &session.Session{}, 0, false, 200, nil)
	require.NotContains(t, withoutGoal, "🎯")
}

// A goal long enough to blow out the header is truncated to a preview
// rather than pushed off the end of the line entirely by the outer
// width truncation, so at least some of it always survives.
func TestRenderHeaderDetailsTruncatesALongGoal(t *testing.T) {
	sty := styles.AtlasPantera()
	com := &common.Common{
		Workspace: &headerTestWorkspace{cfg: &config.Config{Options: &config.Options{}}},
		Styles:    &sty,
	}

	long := "migrate every last consumer off the deprecated v1 endpoints before the freeze"
	got := renderHeaderDetails(com, &session.Session{Goal: long}, 0, false, 200, nil)
	require.Contains(t, got, "…")
	require.NotContains(t, got, long, "the full goal must not survive into the header verbatim")
}

type activeModeTestWorkspace struct {
	headerTestWorkspace
	mode string
}

func (w *activeModeTestWorkspace) ActiveMode(string) string { return w.mode }

type emptyHelpKeyMap struct{}

func (emptyHelpKeyMap) ShortHelp() []key.Binding  { return nil }
func (emptyHelpKeyMap) FullHelp() [][]key.Binding { return nil }

func TestRenderHeaderDetailsShowsActiveModeWhenPresent(t *testing.T) {
	sty := styles.AtlasPantera()
	withMode := &common.Common{
		Workspace: &activeModeTestWorkspace{
			headerTestWorkspace: headerTestWorkspace{cfg: &config.Config{Options: &config.Options{}}},
			mode:                "architect",
		},
		Styles: &sty,
	}
	got := renderHeaderDetails(withMode, &session.Session{}, 0, false, 200, nil)
	require.Contains(t, got, "Mode: architect")

	emptyMode := &common.Common{
		Workspace: &activeModeTestWorkspace{
			headerTestWorkspace: headerTestWorkspace{cfg: &config.Config{Options: &config.Options{}}},
			mode:                "",
		},
		Styles: &sty,
	}
	require.NotContains(t, renderHeaderDetails(emptyMode, &session.Session{}, 0, false, 200, nil), "Mode:")

	noProvider := &common.Common{
		Workspace: &headerTestWorkspace{cfg: &config.Config{Options: &config.Options{}}},
		Styles:    &sty,
	}
	require.NotContains(t, renderHeaderDetails(noProvider, &session.Session{}, 0, false, 200, nil), "Mode:")
}

func TestStatusDrawShowsActiveModeWhenPresent(t *testing.T) {
	sty := styles.AtlasPantera()
	com := &common.Common{
		Workspace: &activeModeTestWorkspace{
			headerTestWorkspace: headerTestWorkspace{cfg: &config.Config{Options: &config.Options{}}},
			mode:                "security",
		},
		Styles: &sty,
	}
	s := NewStatus(com, emptyHelpKeyMap{})
	s.SetWidth(80)

	scr := uv.NewScreenBuffer(80, 1)
	s.Draw(scr, image.Rect(0, 0, 80, 1))
	require.Contains(t, scr.String(), "Mode: security")

	com.Workspace = &activeModeTestWorkspace{
		headerTestWorkspace: headerTestWorkspace{cfg: &config.Config{Options: &config.Options{}}},
		mode:                "",
	}
	scrEmpty := uv.NewScreenBuffer(80, 1)
	s.Draw(scrEmpty, image.Rect(0, 0, 80, 1))
	require.NotContains(t, scrEmpty.String(), "Mode:")
}
