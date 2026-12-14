package opencodecli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestManagedBinaryPathShape(t *testing.T) {
	path, err := managedBinaryPath()
	require.NoError(t, err)
	if runtime.GOOS == "windows" {
		require.Equal(t, "opencode.exe", filepath.Base(path))
	} else {
		require.Equal(t, "opencode", filepath.Base(path))
	}
	require.Contains(t, filepath.ToSlash(path), "atlas/opencode-cli/"+pinnedVersion+"/")
}

func TestEnsureCLIAlreadyInstalled(t *testing.T) {
	// This machine has a real opencode on PATH; ensureCLI must return
	// it (or the managed cache) without downloading.
	got, err := ensureCLI("")
	require.NoError(t, err)
	info, err := os.Stat(got)
	require.NoError(t, err)
	require.False(t, info.IsDir())
}
