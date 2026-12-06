package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProofDefaultsAndValidate(t *testing.T) {
	t.Parallel()

	var nilCfg *Proof
	require.True(t, nilCfg.ShouldSign())
	require.Equal(t, ".atlas-proof.json", nilCfg.OutputPath())
	require.NoError(t, nilCfg.Validate())

	signFalse := false
	cfg := &Proof{
		Sign:                  &signFalse,
		Output:                "custom-proof.json",
		TrustedKeys:           []string{"sha256:" + strings.Repeat("a", 64)},
		CommandTimeoutSeconds: 120,
	}
	require.False(t, cfg.ShouldSign())
	require.Equal(t, "custom-proof.json", cfg.OutputPath())
	require.NoError(t, cfg.Validate())

	badTimeout := &Proof{CommandTimeoutSeconds: -1}
	require.Error(t, badTimeout.Validate())

	badFP := &Proof{TrustedKeys: []string{"sha256:short"}}
	require.Error(t, badFP.Validate())

	badHex := &Proof{TrustedKeys: []string{"sha256:" + strings.Repeat("z", 64)}}
	require.Error(t, badHex.Validate())
}
