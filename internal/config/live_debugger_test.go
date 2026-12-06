package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestToolLiveDebuggerDefaults(t *testing.T) {
	t.Parallel()
	var d ToolLiveDebugger
	require.False(t, d.IsEnabled())
	require.False(t, d.AttachAllowed())
	require.True(t, d.VoiceEnabled())
	require.Equal(t, 10*time.Minute, d.GetMaxRuntime())
	require.Equal(t, time.Minute, d.GetStepWait())
	require.Equal(t, 200, d.GetMaxSteps())
	require.NoError(t, d.Validate())
}

func TestToolLiveDebuggerClampsAndValidates(t *testing.T) {
	t.Parallel()
	huge := 48 * time.Hour
	steps := 99999
	d := ToolLiveDebugger{MaxRuntime: &huge, StepWait: &huge, MaxSteps: &steps}
	require.Equal(t, time.Hour, d.GetMaxRuntime())
	require.Equal(t, 10*time.Minute, d.GetStepWait())
	require.Equal(t, 1000, d.GetMaxSteps())

	tiny := time.Millisecond
	zero := 0
	require.Error(t, ToolLiveDebugger{MaxRuntime: &tiny}.Validate())
	require.Error(t, ToolLiveDebugger{StepWait: &tiny}.Validate())
	require.Error(t, ToolLiveDebugger{MaxSteps: &zero}.Validate())
	short := 5 * time.Second
	long := time.Minute
	require.Error(t, ToolLiveDebugger{MaxRuntime: &short, StepWait: &long}.Validate())

	on := true
	require.True(t, ToolLiveDebugger{Enabled: &on, AllowAttach: &on}.IsEnabled())
	off := false
	require.False(t, ToolLiveDebugger{Voice: &off}.VoiceEnabled())
}
