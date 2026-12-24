package computer

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

// Bounds for bringing a launched application's window to the front.
const (
	// AppFocusWait bounds how long a launch waits for the window to show.
	AppFocusWait = 1500 * time.Millisecond
	// AppFocusPoll is the window listing interval while waiting.
	AppFocusPoll = 50 * time.Millisecond
	// appFocusExistingGrace is how long a launch of an app that already has
	// a window waits for a new one before it settles for the old one.
	appFocusExistingGrace = 400 * time.Millisecond
)

// AppFocusTarget names the window of an application to bring forward.
type AppFocusTarget struct {
	// ProcessName is the executable base name, with or without .exe.
	ProcessName string
	// PID is the launched process id, 0 when the shell started it.
	PID int
	// Names are display names; packaged apps run in another process
	// (ApplicationFrameHost), so their window is matched by title.
	Names []string
	// Before holds the ids of windows that existed before the launch.
	Before map[string]bool
}

// AppFocusOps are the window calls focusing uses; tests replace them.
type AppFocusOps struct {
	Windows func(ctx context.Context) ([]AppWindowObservation, error)
	Focus   func(ctx context.Context, windowID string) error
	// Sleep waits d or until ctx ends; nil uses a timer.
	Sleep func(ctx context.Context, d time.Duration) error
}

// AppFocusResult reports one focus attempt.
type AppFocusResult struct {
	Focused  bool
	WindowID string
	// Note says why the window was not focused; empty when it was.
	Note string
}

// NewAppFocusOps builds AppFocusOps from a backend that lists windows and
// serves the "focus" automation action. ok is false for other backends.
func NewAppFocusOps(b any) (AppFocusOps, bool) {
	lister, ok := b.(interface {
		VisibleWindows(ctx context.Context) ([]AppWindowObservation, error)
	})
	auto, ok2 := b.(interface {
		Automation(ctx context.Context, p AutomationRequest) (json.RawMessage, error)
	})
	if !ok || !ok2 {
		return AppFocusOps{}, false
	}
	return AppFocusOps{
		Windows: lister.VisibleWindows,
		Focus: func(ctx context.Context, id string) error {
			_, err := auto.Automation(ctx, AutomationRequest{Action: "focus", WindowID: id})
			return err
		},
	}, true
}

// ExeName returns the lower-case executable base name without ".exe" for a
// path or a Start menu app id such as `{GUID}\notepad.exe`, or "" when the
// text names no executable.
func ExeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if !strings.HasSuffix(s, ".exe") {
		return ""
	}
	return strings.TrimSuffix(filepath.Base(strings.ReplaceAll(s, `\`, "/")), ".exe")
}

// FocusTargetFor builds the target for a launch plan.
func FocusTargetFor(entry AppEntry, pid int) AppFocusTarget {
	t := AppFocusTarget{PID: pid, Names: []string{entry.Name}}
	t.Names = append(t.Names, entry.Aliases...)
	switch entry.Launch.Method {
	case LaunchExecutable:
		t.ProcessName = ExeName(entry.Launch.Path)
	case LaunchAppsFolder:
		t.ProcessName = ExeName(entry.Launch.AppID)
	}
	return t
}

func (t AppFocusTarget) processMatch(w AppWindowObservation) bool {
	if t.PID > 0 && int(w.ProcessID) == t.PID {
		return true
	}
	if t.ProcessName != "" && strings.TrimSuffix(strings.ToLower(w.ProcessName), ".exe") == t.ProcessName {
		return true
	}
	return false
}

// titleMatch matches a packaged app's window by title. strict accepts only
// "Name" or "... - Name", loose accepts any title containing the name.
func (t AppFocusTarget) titleMatch(w AppWindowObservation, strict bool) bool {
	title := strings.ToLower(strings.TrimSpace(w.Name))
	if title == "" {
		return false
	}
	for _, n := range t.Names {
		n = strings.ToLower(strings.TrimSpace(n))
		if len(n) < 3 {
			continue
		}
		if title == n || strings.HasSuffix(title, " - "+n) {
			return true
		}
		if !strict && strings.Contains(title, n) {
			return true
		}
	}
	return false
}

// HasWindow reports whether ws already holds a window of the target. It is
// strict, so an unrelated page titled with the app's name does not count.
func (t AppFocusTarget) HasWindow(ws []AppWindowObservation) (AppWindowObservation, bool) {
	for _, w := range ws {
		if t.processMatch(w) || t.titleMatch(w, true) {
			return w, true
		}
	}
	return AppWindowObservation{}, false
}

func (t AppFocusTarget) pick(ws []AppWindowObservation, fresh bool) (AppWindowObservation, bool) {
	var best *AppWindowObservation
	for i, w := range ws {
		if fresh && t.Before[w.ID] {
			continue
		}
		switch {
		case t.processMatch(w):
			if w.Foreground {
				return w, true
			}
			if best == nil {
				best = &ws[i]
			}
		case t.titleMatch(w, false):
			if best == nil {
				best = &ws[i]
			}
		}
	}
	if best != nil {
		return *best, true
	}
	return AppWindowObservation{}, false
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// FocusAppWindow waits up to wait for the target's top-level window, brings
// it to the foreground and verifies that the foreground window is it or
// belongs to the same process. A failure is reported in the result, not as
// an error; only a cancelled ctx returns one.
func FocusAppWindow(ctx context.Context, ops AppFocusOps, t AppFocusTarget, wait, poll time.Duration) (AppFocusResult, error) {
	sleep := ops.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	if wait <= 0 {
		wait = AppFocusWait
	}
	if poll <= 0 {
		poll = AppFocusPoll
	}
	// An app that already has a window may simply reuse it (a browser
	// opening a tab), so a new window is awaited only briefly.
	freshWait := wait
	if ws, err := ops.Windows(ctx); err == nil {
		if _, ok := t.HasWindow(ws); ok && len(t.Before) > 0 {
			freshWait = min(wait, appFocusExistingGrace)
		}
	}
	var waited time.Duration
	var target AppWindowObservation
	found := false
	for {
		ws, err := ops.Windows(ctx)
		if err == nil {
			if w, ok := t.pick(ws, true); ok {
				target, found = w, true
				break
			}
			if waited >= freshWait {
				if w, ok := t.pick(ws, false); ok {
					target, found = w, true
				}
				if found || waited >= wait {
					break
				}
			}
		} else if waited >= wait {
			break
		}
		if err := sleep(ctx, poll); err != nil {
			return AppFocusResult{Note: "could not focus"}, err
		}
		waited += poll
	}
	if !found {
		return AppFocusResult{Note: "could not focus: no window found"}, nil
	}
	return FocusObserved(ctx, ops, target)
}

// FocusObserved brings one listed window to the foreground and verifies it.
func FocusObserved(ctx context.Context, ops AppFocusOps, target AppWindowObservation) (AppFocusResult, error) {
	res := AppFocusResult{WindowID: target.ID}
	if target.Foreground {
		res.Focused = true
		return res, nil
	}
	if err := ops.Focus(ctx, target.ID); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return res, cerr
		}
		res.Note = "could not focus: " + shortReason(err)
		return res, nil
	}
	if ws, err := ops.Windows(ctx); err == nil {
		for _, w := range ws {
			if w.Foreground && (w.ID == target.ID || w.ProcessID == target.ProcessID && target.ProcessID != 0) {
				res.Focused = true
				return res, nil
			}
		}
		res.Note = "could not focus: another window stayed in front"
		return res, nil
	}
	res.Focused = true
	return res, nil
}

// shortReason keeps the error code of a failed focus, not its advice text.
func shortReason(err error) string {
	s := err.Error()
	if i := strings.IndexAny(s, ":;"); i > 0 {
		s = s[:i]
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// WindowIDsOf lists the ids of ws as a set.
func WindowIDsOf(ws []AppWindowObservation) map[string]bool {
	m := make(map[string]bool, len(ws))
	for _, w := range ws {
		m[w.ID] = true
	}
	return m
}
