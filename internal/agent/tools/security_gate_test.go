package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSecurityGateBlocksCriticalAndSecretsOnNewLines(t *testing.T) {
	ctx := context.Background()

	// Newly added AWS key in Python file is blocked.
	secretCode := "AWS_KEY = \"AKIA9X7M4Q2W8Z5K3P6L\"\n"
	res := checkSecurityGate(ctx, "app.py", "", secretCode)
	require.True(t, res.Blocked)
	require.Contains(t, res.BlockMessage, "SECRET")
	require.NotContains(t, res.BlockMessage, "AKIA9X7M4Q2W8Z5K3P6L")

	// Newly added critical SAST vulnerability (eval) is blocked.
	evalCode := "def run(x):\n    return eval(x)\n"
	res = checkSecurityGate(ctx, "app.py", "", evalCode)
	require.True(t, res.Blocked)
	require.Contains(t, res.BlockMessage, "CRITICAL")
	require.Contains(t, res.BlockMessage, "code-injection-risk")

	// High-severity SAST finding (InsecureSkipVerify) produces a warning, not a block.
	tlsCode := "package main\nimport \"crypto/tls\"\nvar _ = &tls.Config{InsecureSkipVerify: true}\n"
	res = checkSecurityGate(ctx, "tls.go", "", tlsCode)
	require.False(t, res.Blocked)
	require.Contains(t, res.WarningBlock, "<security_gate_warning>")
	require.Contains(t, res.WarningBlock, "insecure-tls")
}

func TestSecurityGateOnlyChecksNewlyAddedLines(t *testing.T) {
	ctx := context.Background()

	// Legacy file already contains eval(x) on line 2; editing line 4 must pass cleanly.
	oldCode := "def run(x):\n    eval(x)\n\ndef ok():\n    return 1\n"
	newCode := "def run(x):\n    eval(x)\n\ndef ok():\n    return 2\n"

	res := checkSecurityGate(ctx, "legacy.py", oldCode, newCode)
	require.False(t, res.Blocked)
	require.Empty(t, res.WarningBlock)
}

func TestSecurityGateRespectsSuppressionAndModes(t *testing.T) {
	suppressed := "def run(x):\n    return eval(x) # atlas:ignore-security\n"
	res := checkSecurityGate(context.Background(), "app.py", "", suppressed)
	require.False(t, res.Blocked)
	require.Empty(t, res.WarningBlock)

	evalCode := "def run(x):\n    return eval(x)\n"
	warnRes := checkSecurityGate(WithSecurityGateMode(context.Background(), SecurityGateModeWarn), "app.py", "", evalCode)
	require.False(t, warnRes.Blocked)
	require.Contains(t, warnRes.WarningBlock, "code-injection-risk")

	offRes := checkSecurityGate(WithSecurityGateMode(context.Background(), SecurityGateModeOff), "app.py", "", evalCode)
	require.False(t, offRes.Blocked)
	require.Empty(t, offRes.WarningBlock)
}

func TestAddedLineNumbersTracksInsertionsAccurately(t *testing.T) {
	oldText := "line1\nline2\nline3"
	newText := "line1\ninserted\nline2\nline3"
	added := addedLineNumbers(oldText, newText)
	require.Equal(t, map[int]bool{2: true}, added)

	// Sanity check that no temp file is created by checkSecurityGate itself.
	tmp := filepath.Join(t.TempDir(), "x.py")
	gate := checkSecurityGate(context.Background(), tmp, "", "eval(user_input)\n")
	require.True(t, gate.Blocked)
	_, err := os.Stat(tmp)
	require.True(t, os.IsNotExist(err))
}
