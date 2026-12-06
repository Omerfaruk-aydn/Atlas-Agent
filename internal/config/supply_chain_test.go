package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSupplyChainDefaults(t *testing.T) {
	t.Parallel()
	var nilCfg *SupplyChain
	got := nilCfg.Resolved()
	require.True(t, got.Enabled)
	require.Equal(t, "pin", got.Unpinned)
	require.Equal(t, "high", got.BlockSeverity)
	require.True(t, got.ScanResults)
	require.Equal(t, "medium", got.ResultTagSeverity)
	require.False(t, got.TrustProjectAcks)
	require.NoError(t, nilCfg.Validate())
}

func TestSupplyChainOverridesAndValidation(t *testing.T) {
	t.Parallel()
	off := false
	c := &SupplyChain{Enabled: &off, Unpinned: " Prompt ", BlockSeverity: "MEDIUM", ScanResults: &off, ResultTagSeverity: "off"}
	got := c.Resolved()
	require.False(t, got.Enabled)
	require.Equal(t, "prompt", got.Unpinned)
	require.Equal(t, "medium", got.BlockSeverity)
	require.False(t, got.ScanResults)
	require.Equal(t, "off", got.ResultTagSeverity)
	require.NoError(t, c.Validate())

	require.Error(t, (&SupplyChain{Unpinned: "maybe"}).Validate())
	require.Error(t, (&SupplyChain{BlockSeverity: "severe"}).Validate())
	require.Error(t, (&SupplyChain{ResultTagSeverity: "x"}).Validate())
}
