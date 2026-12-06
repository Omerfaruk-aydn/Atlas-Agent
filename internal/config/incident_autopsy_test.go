package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIncidentAutopsyOptionsDefaultsAndBounds(t *testing.T) {
	t.Parallel()

	var zero IncidentAutopsyOptions
	require.Equal(t, DefaultIncidentAutopsyMaxReproAttempts, zero.EffectiveMaxReproAttempts())
	require.Equal(t, DefaultIncidentAutopsyHypothesisWorkers, zero.EffectiveHypothesisWorkers())
	require.Equal(t, time.Duration(DefaultIncidentAutopsyCommandTimeoutSeconds)*time.Second, zero.EffectiveCommandTimeout())
	require.True(t, zero.EffectiveStoreLessons())

	disabled := false
	custom := IncidentAutopsyOptions{
		MaxReproAttempts:        50,
		HypothesisWorkers:       20,
		CommandTimeoutSeconds:   45,
		StoreLessonsToErrMemory: &disabled,
	}
	require.Equal(t, MaxIncidentAutopsyReproAttempts, custom.EffectiveMaxReproAttempts())
	require.Equal(t, MaxIncidentAutopsyHypothesisWorkers, custom.EffectiveHypothesisWorkers())
	require.Equal(t, 45*time.Second, custom.EffectiveCommandTimeout())
	require.False(t, custom.EffectiveStoreLessons())
}
