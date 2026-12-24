package computer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeDesk lists windows from a script: step n of the polling sees
// frames[min(n, len-1)].
type fakeDesk struct {
	frames     [][]AppWindowObservation
	listCalls  int
	focused    []string
	focusErr   error
	focusMoves string // Window id that becomes foreground after Focus.
	slept      time.Duration
	startFront bool
}

func (d *fakeDesk) front() string {
	if len(d.focused) > 0 || d.startFront {
		return d.focusMoves
	}
	return ""
}

func (d *fakeDesk) ops() AppFocusOps {
	return AppFocusOps{
		Windows: func(context.Context) ([]AppWindowObservation, error) {
			i := min(d.listCalls, len(d.frames)-1)
			d.listCalls++
			out := append([]AppWindowObservation(nil), d.frames[i]...)
			for j := range out {
				out[j].Foreground = out[j].ID == d.front()
			}
			return out, nil
		},
		Focus: func(_ context.Context, id string) error {
			d.focused = append(d.focused, id)
			return d.focusErr
		},
		Sleep: func(_ context.Context, dur time.Duration) error { d.slept += dur; return nil },
	}
}

func win(id, name, proc string, pid uint32) AppWindowObservation {
	return AppWindowObservation{ID: id, Name: name, ProcessName: proc, ProcessID: pid}
}

func TestFocusAppWindowWaitsForTheNewWindowAndFocusesIt(t *testing.T) {
	t.Parallel()
	calc := win("1", "Calculator", "ApplicationFrameHost.exe", 9)
	d := &fakeDesk{frames: [][]AppWindowObservation{
		{calc},
		{calc},
		{calc},
		{calc, win("2", "Untitled - Notepad", "notepad.exe", 50)},
	}, focusMoves: "2"}
	tgt := AppFocusTarget{ProcessName: "notepad", Names: []string{"Notepad"}, Before: map[string]bool{"1": true}}
	res, err := FocusAppWindow(t.Context(), d.ops(), tgt, time.Second, 50*time.Millisecond)
	require.NoError(t, err)
	require.True(t, res.Focused, res.Note)
	require.Equal(t, []string{"2"}, d.focused)
	require.Positive(t, d.slept)
}

func TestFocusAppWindowMatchesPackagedAppByTitle(t *testing.T) {
	t.Parallel()
	d := &fakeDesk{frames: [][]AppWindowObservation{
		{win("1", "Terminal", "wt.exe", 3)},
		{win("1", "Terminal", "wt.exe", 3), win("7", "Calculator", "ApplicationFrameHost.exe", 12)},
	}, focusMoves: "7"}
	tgt := AppFocusTarget{Names: []string{"Calculator"}, Before: map[string]bool{"1": true}}
	res, err := FocusAppWindow(t.Context(), d.ops(), tgt, time.Second, 50*time.Millisecond)
	require.NoError(t, err)
	require.True(t, res.Focused, res.Note)
	require.Equal(t, []string{"7"}, d.focused)
}

func TestFocusAppWindowReportsSoftlyWhenFocusIsRefused(t *testing.T) {
	t.Parallel()
	d := &fakeDesk{frames: [][]AppWindowObservation{{win("2", "x - Notepad", "notepad.exe", 5)}}, focusErr: errors.New("focus_denied: Windows did not activate; ask the person")}
	tgt := AppFocusTarget{ProcessName: "notepad.exe"}
	res, err := FocusAppWindow(t.Context(), d.ops(), tgt, time.Second, 50*time.Millisecond)
	require.NoError(t, err)
	require.False(t, res.Focused)
	require.Contains(t, res.Note, "could not focus")
	require.NotContains(t, res.Note, "ask the person")
}

func TestFocusAppWindowFailsSoftlyWhenAnotherWindowStaysInFront(t *testing.T) {
	t.Parallel()
	d := &fakeDesk{frames: [][]AppWindowObservation{{win("2", "x - Notepad", "notepad.exe", 5), win("1", "Calculator", "ApplicationFrameHost.exe", 9)}}, focusMoves: "1"}
	res, err := FocusAppWindow(t.Context(), d.ops(), AppFocusTarget{ProcessName: "notepad"}, time.Second, 50*time.Millisecond)
	require.NoError(t, err)
	require.False(t, res.Focused)
	require.Contains(t, res.Note, "could not focus")
}

func TestFocusAppWindowTimesOutWithoutAWindow(t *testing.T) {
	t.Parallel()
	d := &fakeDesk{frames: [][]AppWindowObservation{{win("1", "Calculator", "x.exe", 1)}}}
	res, err := FocusAppWindow(t.Context(), d.ops(), AppFocusTarget{ProcessName: "notepad"}, 200*time.Millisecond, 50*time.Millisecond)
	require.NoError(t, err)
	require.False(t, res.Focused)
	require.Contains(t, res.Note, "no window found")
	require.Empty(t, d.focused)
	require.LessOrEqual(t, d.slept, 250*time.Millisecond, "the wait is bounded")
}

func TestFocusAppWindowReusesAnExistingWindowAfterAShortGrace(t *testing.T) {
	t.Parallel()
	chrome := win("4", "Google - Chrome", "chrome.exe", 77)
	d := &fakeDesk{frames: [][]AppWindowObservation{{chrome}}, focusMoves: "4"}
	tgt := AppFocusTarget{ProcessName: "chrome", Before: map[string]bool{"4": true}}
	res, err := FocusAppWindow(t.Context(), d.ops(), tgt, AppFocusWait, AppFocusPoll)
	require.NoError(t, err)
	require.True(t, res.Focused, res.Note)
	require.Equal(t, []string{"4"}, d.focused)
	require.Less(t, d.slept, AppFocusWait, "a running app does not cost the whole wait")
}

func TestFocusAppWindowStopsWhenCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	d := &fakeDesk{frames: [][]AppWindowObservation{{}}}
	ops := d.ops()
	ops.Sleep = func(context.Context, time.Duration) error { cancel(); return ctx.Err() }
	_, err := FocusAppWindow(ctx, ops, AppFocusTarget{ProcessName: "notepad"}, time.Second, 50*time.Millisecond)
	require.ErrorIs(t, err, context.Canceled)
}

func TestFocusAlreadyForegroundSkipsTheCall(t *testing.T) {
	t.Parallel()
	d := &fakeDesk{frames: [][]AppWindowObservation{{win("2", "Untitled - Notepad", "notepad.exe", 5)}}, focusMoves: "2", startFront: true}
	res, err := FocusAppWindow(t.Context(), d.ops(), AppFocusTarget{ProcessName: "notepad"}, time.Second, 50*time.Millisecond)
	require.NoError(t, err)
	require.True(t, res.Focused)
	require.Empty(t, d.focused)
}

func TestFocusTargetForAndStrictMatching(t *testing.T) {
	t.Parallel()
	e := AppEntry{Name: "Not Defteri", Launch: AppLauncher{Method: LaunchAppsFolder, AppID: `{1AC14E77}\notepad.exe`}}
	tgt := FocusTargetFor(e, 0)
	require.Equal(t, "notepad", tgt.ProcessName)
	_, ok := tgt.HasWindow([]AppWindowObservation{win("1", "Notepad tips - Google Chrome", "chrome.exe", 1)})
	require.False(t, ok, "a page about the app is not the app")
	_, ok = tgt.HasWindow([]AppWindowObservation{win("2", "a - Notepad", "Notepad.exe", 2)})
	require.True(t, ok)
	calc := FocusTargetFor(AppEntry{Name: "Calculator", Launch: AppLauncher{Method: LaunchAppsFolder, AppID: "Microsoft.WindowsCalculator_8wekyb3d8bbwe!App"}}, 0)
	_, ok = calc.HasWindow([]AppWindowObservation{win("3", "Calculator", "ApplicationFrameHost.exe", 4)})
	require.True(t, ok)
	require.Equal(t, "chrome", ExeName(`C:\Program Files\Google\Chrome\chrome.exe`))
}
