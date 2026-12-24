package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMCPServeIsRegisteredUnderMCP(t *testing.T) {
	found, _, err := mcpCmd.Find([]string{"serve"})
	require.NoError(t, err)
	require.Equal(t, "serve", found.Name())
	require.Equal(t, "serve", mcpServeCmd.Use)

	allow := mcpServeCmd.Flags().Lookup("allow-input")
	require.NotNil(t, allow)
	require.Equal(t, "false", allow.DefValue)

	timeout := mcpServeCmd.Flags().Lookup("timeout")
	require.NotNil(t, timeout)
	require.Equal(t, "30s", timeout.DefValue)

	require.Contains(t, mcpServeCmd.Long, "read-only guide mode")
	require.Contains(t, mcpServeCmd.Long, "--allow-input")
}

func TestMCPServeRejectsNonPositiveTimeout(t *testing.T) {
	previousTimeout := mcpServeTimeout
	t.Cleanup(func() { mcpServeTimeout = previousTimeout })
	mcpServeTimeout = 0

	err := runMCPServe(mcpServeCmd, nil)
	require.ErrorContains(t, err, "--timeout must be positive")

	mcpServeTimeout = -1
	err = runMCPServe(mcpServeCmd, nil)
	require.ErrorContains(t, err, "--timeout must be positive")
}
