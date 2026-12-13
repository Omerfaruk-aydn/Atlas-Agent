package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestViewDeduplicatesUnchangedRereadAndInvalidatesOnEditOrForce(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "sample.go")
	large := "package sample\n\n" + strings.Repeat("// comment line keeping payload well over 1KB threshold\n", 30)
	require.NoError(t, os.WriteFile(target, []byte(large), 0o644))

	tool := newViewToolForTest(dir)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "dedup-session")

	first := runViewTool(t, tool, ctx, ViewParams{FilePath: target})
	require.False(t, first.IsError)
	require.Contains(t, first.Content, "// comment line")

	second := runViewTool(t, tool, ctx, ViewParams{FilePath: target})
	require.False(t, second.IsError)
	require.Contains(t, second.Content, `unchanged="true"`)
	require.Contains(t, second.Content, "omitted to save context")
	require.Less(t, len(second.Content), len(first.Content)/3)

	// Force:true returns full content even when unchanged.
	forced := runViewTool(t, tool, ctx, ViewParams{FilePath: target, Force: true})
	require.False(t, forced.IsError)
	require.Contains(t, forced.Content, "// comment line")
	require.NotContains(t, forced.Content, `unchanged="true"`)

	// Different session does not deduplicate.
	otherCtx := context.WithValue(t.Context(), SessionIDContextKey, "other-session")
	other := runViewTool(t, tool, otherCtx, ViewParams{FilePath: target})
	require.Contains(t, other.Content, "// comment line")

	// Modifying disk content invalidates hash and returns full updated file.
	updated := strings.Replace(large, "well over", "strictly updated over", 1)
	require.NoError(t, os.WriteFile(target, []byte(updated), 0o644))
	third := runViewTool(t, tool, ctx, ViewParams{FilePath: target})
	require.Contains(t, third.Content, "strictly updated over")
	require.NotContains(t, third.Content, `unchanged="true"`)
}

var _ = fantasy.AgentTool(nil)
