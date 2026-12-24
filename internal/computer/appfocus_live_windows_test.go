//go:build windows

package computer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestLiveLaunchBringsTheWindowForward starts Notepad through the real
// launcher, checks that its window ends up in front, and stops the process
// it started by PID. It clicks and types nothing. It runs only with
// ATLAS_LIVE_INPUT=1.
func TestLiveLaunchBringsTheWindowForward(t *testing.T) {
	if os.Getenv("ATLAS_LIVE_INPUT") != "1" {
		t.Skip("Set ATLAS_LIVE_INPUT=1 to launch Notepad on the real desktop.")
	}
	b := &windowsBackend{}
	ops, ok := NewAppFocusOps(b)
	require.True(t, ok)
	path := filepath.Join(os.Getenv("WINDIR"), "System32", "notepad.exe")
	entry := AppEntry{Name: "Notepad", Launch: AppLauncher{Method: LaunchExecutable, Path: path}}
	plan, err := PlanLaunch(entry, nil, "")
	require.NoError(t, err)

	before, err := ops.Windows(t.Context())
	require.NoError(t, err)
	pid, err := b.LaunchApp(t.Context(), plan)
	require.NoError(t, err)
	require.Positive(t, pid)
	t.Cleanup(func() {
		// Only the process this test started.
		_ = exec.Command("powershell.exe", "-NoProfile", "-Command", "Stop-Process -Id "+strconv.Itoa(pid)+" -Force -ErrorAction SilentlyContinue").Run()
	})

	tgt := FocusTargetFor(entry, pid)
	tgt.Before = WindowIDsOf(before)
	start := time.Now()
	res, err := FocusAppWindow(t.Context(), ops, tgt, AppFocusWait, AppFocusPoll)
	require.NoError(t, err)
	t.Logf("focused=%v window=%s note=%q after %v", res.Focused, res.WindowID, res.Note, time.Since(start))
	require.True(t, res.Focused, res.Note)
	require.Equal(t, res.WindowID, b.ForegroundWindow())
}
