package tools

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/gitx"
	"github.com/stretchr/testify/require"
)

func TestOutputCompactorGitDiffCollapsesLockfiles(t *testing.T) {
	d := gitx.Diff{
		Insertions: 505,
		Deletions:  10,
		Files: []gitx.FileDiff{
			{Path: "package-lock.json", Insertions: 500, Deletions: 9, Patch: strings.Repeat("+line\n", 100)},
			{Path: "src/app.ts", Insertions: 5, Deletions: 1, Patch: "+const ok = true;\n"},
		},
	}

	out := formatDiff(d, GitDiffParams{}, false, true)
	require.Contains(t, out, "collapsed generated/lockfile patch")
	require.Contains(t, out, "+const ok = true;")

	// Explicit path still shows the full patch.
	explicit := formatDiff(d, GitDiffParams{Path: "package-lock.json"}, false, true)
	require.NotContains(t, explicit, "collapsed generated/lockfile patch")
}

func TestOutputCompactorGlobGroupsLargeLists(t *testing.T) {
	var small []string
	for i := range 10 {
		small = append(small, fmt.Sprintf("pkg/f%d.go", i))
	}
	require.NotContains(t, compactGlobPaths(small), "pkg/ (10):")

	var large []string
	for i := range 30 {
		large = append(large, fmt.Sprintf("internal/agent/file_%02d.go", i))
	}
	grouped := compactGlobPaths(large)
	require.Contains(t, grouped, "internal/agent/ (30):")
	require.Contains(t, grouped, "file_00.go, file_01.go")
}

func TestOutputCompactorWebCleanAndQueryFocus(t *testing.T) {
	raw := "Skip to main content\nAccept all cookies\n\n\n\nIntro paragraph about pricing.\n\nAuthentication uses Bearer tokens in the Authorization header.\n\nAll rights reserved."
	cleaned := cleanFetchedWebContent(raw, "Bearer Authorization", 120)
	require.NotContains(t, cleaned, "Skip to main content")
	require.NotContains(t, cleaned, "Accept all cookies")
	require.Contains(t, cleaned, "Bearer tokens")
}
