package config

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// An evaluator block configures the reviewer; whether it runs automatically
// is decided by audit_mode.
func TestEvaluatorBlockConfiguresTheReviewer(t *testing.T) {
	t.Parallel()
	var none *Options
	require.False(t, none.EvaluatorSettings().Enabled)
	require.False(t, (&Options{}).EvaluatorSettings().Enabled)

	decode := func(raw string) Evaluator {
		var opts Options
		require.NoError(t, json.Unmarshal([]byte(raw), &opts))
		return opts.EvaluatorSettings()
	}
	require.True(t, decode(`{"evaluator":{"max_rounds":3}}`).Enabled, "configuring the evaluator block opts into the automatic review")
	require.Equal(t, 3, decode(`{"evaluator":{"max_rounds":3}}`).Rounds())
	require.False(t, decode(`{"evaluator":{"enabled":false}}`).Enabled)
	require.True(t, decode(`{"evaluator":{"enabled":true}}`).Enabled)
	require.False(t, decode(`{}`).Enabled)
}

func TestAuditModeDefaultsToNormalAndControlsAutomaticReview(t *testing.T) {
	t.Parallel()
	var none *Options
	require.Equal(t, AuditModeNormal, none.AuditModeValue())
	require.True(t, none.AuditEnabled())
	require.False(t, none.EvaluatorAutoEnabled())

	off := &Options{AuditMode: AuditModeOff, Evaluator: &Evaluator{Enabled: true}}
	require.Equal(t, AuditModeOff, off.AuditModeValue())
	require.False(t, off.AuditEnabled())
	require.False(t, off.EvaluatorAutoEnabled())

	normal := &Options{AuditMode: AuditModeNormal}
	require.False(t, normal.EvaluatorAutoEnabled())

	strict := &Options{AuditMode: AuditModeStrict}
	require.True(t, strict.EvaluatorAutoEnabled())

	explicit := &Options{Evaluator: &Evaluator{Enabled: true}}
	require.False(t, explicit.EvaluatorAutoEnabled(), "normal mode leaves the reviewer to the model even with an evaluator block")

	require.Equal(t, AuditModeNormal, (&Options{AuditMode: "nonsense"}).AuditModeValue())
}
