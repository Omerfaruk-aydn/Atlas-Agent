package config

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHarnessAutotuneIsOffByDefault(t *testing.T) {
	t.Parallel()
	var a *HarnessAutotune
	require.False(t, a.IsEnabled())
	require.False(t, (&HarnessAutotune{}).IsEnabled())
	on := true
	require.True(t, (&HarnessAutotune{Enabled: &on}).IsEnabled())
	require.True(t, a.AutoAdoptEnabled(), "adoption of a confirmed winner is the default once enabled")
	off := false
	require.False(t, (&HarnessAutotune{AutoAdopt: &off}).AutoAdoptEnabled())
}

func TestHarnessAutotuneResolvedDefaults(t *testing.T) {
	t.Parallel()
	r := (*HarnessAutotune)(nil).Resolved()
	require.Equal(t, DefaultAutotuneRepeats, r.Repeats)
	require.Equal(t, DefaultAutotuneMaxVariants, r.MaxVariants)
	require.Equal(t, DefaultAutotuneMaxTokens, r.MaxTokens)
	require.InDelta(t, DefaultAutotuneMaxCostUSD, r.MaxCostUSD, 0)
	require.Equal(t, DefaultAutotuneMaxMinutes, r.MaxMinutes)
	require.Equal(t, 7*24*time.Hour, (*HarnessAutotune)(nil).Interval())
	require.Equal(t, 2*24*time.Hour, (&HarnessAutotune{IntervalDays: 2}).Interval())
	custom := (&HarnessAutotune{Repeats: 5, MaxCostUSD: 1, Model: " m "}).Resolved()
	require.Equal(t, 5, custom.Repeats)
	require.InDelta(t, 1, custom.MaxCostUSD, 0)
	require.Equal(t, "m", custom.Model)
}

func TestHarnessAutotuneValidate(t *testing.T) {
	t.Parallel()
	require.NoError(t, (*HarnessAutotune)(nil).Validate())
	require.NoError(t, (&HarnessAutotune{MinTasks: 6, MaxTasks: 12}).Validate())
	for _, bad := range []HarnessAutotune{
		{IntervalDays: -1},
		{IntervalDays: 400},
		{Repeats: 11},
		{MinTasks: 20, MaxTasks: 10},
		{MaxVariants: 41},
		{MaxPairs: 11},
		{MaxCostUSD: -1},
		{MaxMinutes: 2000},
		{MinSavingsP: 101},
	} {
		require.Error(t, bad.Validate(), "%+v", bad)
	}
}

func TestHarnessAutotuneJSON(t *testing.T) {
	t.Parallel()
	var a HarnessAutotune
	require.NoError(t, json.Unmarshal([]byte(`{"enabled":true,"model":"x/y","interval_days":3,"pinned":["harness.red_green"]}`), &a))
	require.True(t, a.IsEnabled())
	require.Equal(t, []string{"harness.red_green"}, a.Resolved().Pinned)
}
