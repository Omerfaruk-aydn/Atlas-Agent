package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSkillCompilerOptionsDefaultsAndValidation(t *testing.T) {
	t.Parallel()

	def := DefaultSkillCompilerOptions()
	require.True(t, def.IsEnabled())
	require.True(t, def.ShouldAutoRepair())
	require.False(t, def.AllowTerminalReplay)
	require.NoError(t, def.Validate())

	var zero SkillCompilerOptions
	require.True(t, zero.IsEnabled())
	require.True(t, zero.ShouldAutoRepair())
	require.NoError(t, zero.Validate())

	disabled := false
	off := SkillCompilerOptions{Enabled: &disabled, AutoRepairOnDrift: &disabled}
	require.False(t, off.IsEnabled())
	require.False(t, off.ShouldAutoRepair())

	badRel := SkillCompilerOptions{StorageDir: "../escape"}
	require.Error(t, badRel.Validate())

	badAbs := SkillCompilerOptions{SkillsDir: filepath.Join(t.TempDir(), "abs")}
	require.Error(t, badAbs.Validate())

	badSteps := SkillCompilerOptions{MaxStepsPerWorkflow: 999}
	require.Error(t, badSteps.Validate())

	badTimeout := SkillCompilerOptions{StepTimeoutMS: 100}
	require.Error(t, badTimeout.Validate())
}
