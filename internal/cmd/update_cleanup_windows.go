//go:build windows

package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// scheduleOldBinaryCleanup starts a hidden PowerShell helper that waits for
// this process to exit and then deletes the moved executable. A failure is
// harmless: the next update's stale-binary cleanup handles the leftover.
func scheduleOldBinaryCleanup(path string) {
	if path == "" {
		return
	}
	escaped := strings.ReplaceAll(path, "'", "''")
	script := fmt.Sprintf(
		`$deadline = (Get-Date).AddMinutes(10); while ((Get-Date) -lt $deadline) { if (-not (Get-Process -Id %d -ErrorAction SilentlyContinue)) { break }; Start-Sleep -Milliseconds 500 }; Remove-Item -LiteralPath '%s' -Force -ErrorAction SilentlyContinue`,
		os.Getpid(), escaped,
	)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	if err := cmd.Start(); err != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}
