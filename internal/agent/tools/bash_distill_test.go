package tools

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDistillGoTestPreservesFailuresAndShrinksPasses(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	for i := range 80 {
		fmt.Fprintf(&b, "=== RUN   TestPass%02d\n--- PASS: TestPass%02d (0.01s)\n", i, i)
	}
	b.WriteString("=== RUN   TestBroken\n    calc_test.go:42: got 10, want 20\n--- FAIL: TestBroken (0.02s)\n")
	for i := range 20 {
		fmt.Fprintf(&b, "ok  \texample.com/pkg%02d\t0.12s\n", i)
	}
	b.WriteString("FAIL\nFAIL\texample.com/broken\t0.25s\n")
	raw := b.String()

	kind, out, _, ok := distillCommandOutput(raw, "")
	require.True(t, ok)
	require.Equal(t, "go test", kind)
	require.Contains(t, out, "80 passed tests")
	require.Contains(t, out, "--- FAIL: TestBroken")
	require.Contains(t, out, "calc_test.go:42: got 10, want 20")
	require.Contains(t, out, "FAIL\texample.com/broken")
	require.NotContains(t, out, "TestPass15")
	require.Less(t, len(out)*3, len(raw))
}

func TestDistillJSTestPreservesFailures(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString(" RUN  v3.2.4 D:/Atlas/web\n\n")
	for i := range 60 {
		fmt.Fprintf(&b, " ✓ src/unit_%02d.test.ts (3 tests) 12ms\n", i)
	}
	b.WriteString(" × src/broken.test.ts > fails cleanly\n   AssertionError: expected 1 to be 2\n\n Test Files  1 failed | 60 passed (61)\n      Tests  1 failed | 180 passed (181)\n")
	raw := b.String()

	kind, out, _, ok := distillCommandOutput(raw, "")
	require.True(t, ok)
	require.Equal(t, "test runner", kind)
	require.Contains(t, out, "60 passing tests collapsed")
	require.Contains(t, out, "AssertionError: expected 1 to be 2")
	require.Contains(t, out, "Test Files  1 failed | 60 passed")
	require.NotContains(t, out, "src/unit_20.test.ts")
}

func TestDistillViteBuildAndArchiveRawLog(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString("vite v7.3.6 building client environment for production...\ntransforming...\n✓ 420 modules transformed.\n")
	for i := range 80 {
		fmt.Fprintf(&b, "dist/assets/chunk-%02d.js                                    12.34 kB │ gzip:   4.56 kB\n", i)
	}
	b.WriteString("dist/assets/main-bundle.js                                  1,892.10 kB │ gzip: 575.55 kB\n")
	b.WriteString("(!) Some chunks are larger than 500 kB.\n✓ built in 14.2s\n")

	root := t.TempDir()
	out := formatOutput(b.String(), "", nil, MaxOutputLength, root)
	require.Contains(t, out, SpilledOutputMarker)
	require.Contains(t, out, "vite assets summary: 81 emitted files collapsed")
	require.Contains(t, out, "main-bundle.js (1,892.10 kB)")
	require.Contains(t, out, "(!) Some chunks are larger than 500 kB.")
	require.Contains(t, out, "✓ built in 14.2s")
	require.Less(t, len(out), len(b.String())/2)

	logs, err := filepath.Glob(filepath.Join(root, ".atlas", "logs", "cmd-*.log"))
	require.NoError(t, err)
	require.Len(t, logs, 1)
}

func TestDistillerIgnoresGenericNoisyOutput(t *testing.T) {
	t.Parallel()

	_, _, _, ok := distillCommandOutput(noisyOutput(200, 100), "")
	require.False(t, ok)
}
