//go:build windows

package cmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMoveRunningBinaryAsideFreesPackagePath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "atlas-agent-windows-x64.exe")
	require.NoError(t, os.WriteFile(exe, []byte("binary"), 0o755))

	moved, err := moveRunningBinaryAside(exe)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(moved) })
	require.NoFileExists(t, exe)
	require.FileExists(t, moved)
	require.Contains(t, filepath.Base(moved), "atlas-agent-old-")
	require.NotEqual(t, filepath.Dir(exe), filepath.Dir(moved))
}

func TestCleanupStaleNPMLeftovers(t *testing.T) {
	root := t.TempDir()
	scope := filepath.Join(root, "@atlas-coder")
	retired := filepath.Join(scope, ".atlas-agent-abc123")
	active := filepath.Join(scope, "atlas-agent")
	require.NoError(t, os.MkdirAll(filepath.Join(retired, "bin"), 0o755))
	require.NoError(t, os.MkdirAll(active, 0o755))

	cleanupStaleNPMLeftovers(root)
	require.NoDirExists(t, retired)
	require.DirExists(t, active)
}

func TestNpmCommandWindowsRunsNodeWithoutShellQuoting(t *testing.T) {
	if _, err := exec.LookPath("node.exe"); err != nil {
		t.Skip("A directly executable node.exe is required for the npm update integration fixture")
	}
	dir := filepath.Join(t.TempDir(), "Ömer&Ceylin npm fixture")
	cli := filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")
	require.NoError(t, os.MkdirAll(filepath.Dir(cli), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "npm.cmd"), []byte("@echo off\r\nexit /b 99\r\n"), 0o644))
	require.NoError(t, os.WriteFile(cli, []byte("process.stdout.write(JSON.stringify(process.argv.slice(2)));"), 0o644))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	args := []string{"root", "-g", "value with spaces & Unicode: şğ"}
	command, err := npmCommand(t.Context(), args...)
	require.NoError(t, err)
	require.Equal(t, cli, command.Args[1])
	require.Equal(t, "node.exe", strings.ToLower(filepath.Base(command.Path)))
	output, err := command.Output()
	require.NoError(t, err)
	var received []string
	require.NoError(t, json.Unmarshal(output, &received))
	require.Equal(t, args, received)
	require.NoError(t, os.Remove(cli))
	_, err = npmCommand(t.Context(), "root", "-g")
	require.ErrorContains(t, err, "npm JavaScript entry point is unavailable")
}
