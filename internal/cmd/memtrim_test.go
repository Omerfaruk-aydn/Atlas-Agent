package cmd

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemTrimDisabled(t *testing.T) {
	t.Setenv("ATLAS_APP_MEMTRIM", "0")
	require.True(t, memTrimDisabled())

	t.Setenv("ATLAS_APP_MEMTRIM", "off")
	require.True(t, memTrimDisabled())

	t.Setenv("ATLAS_APP_MEMTRIM", "false")
	require.True(t, memTrimDisabled())

	t.Setenv("ATLAS_APP_MEMTRIM", "")
	require.False(t, memTrimDisabled())

	t.Setenv("ATLAS_APP_MEMTRIM", "1")
	require.False(t, memTrimDisabled())
}

func TestHeapDrift(t *testing.T) {
	require.Equal(t, uint64(0), heapDrift(10, 10))
	require.Equal(t, uint64(5), heapDrift(10, 15))
	require.Equal(t, uint64(5), heapDrift(15, 10))
}

func TestStartMemTrimHonorsDisable(t *testing.T) {
	t.Setenv("ATLAS_APP_MEMTRIM", "0")
	// Must return without starting anything or panicking.
	startMemTrim(context.Background(), slog.Default())
}
