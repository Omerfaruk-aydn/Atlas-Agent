package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

const forgeToolSorter = `package sorter

// SortedCopy returns a sorted copy of xs.
func SortedCopy(xs []int) []int {
	out := make([]int, len(xs))
	copy(out, xs)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1] > out[j]; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
`

const forgeToolSorterTest = `package sorter

import "testing"

func TestSortedCopyKeepsLength(t *testing.T) {
	if len(SortedCopy([]int{1, 2, 3})) != 3 {
		t.Fatal("length")
	}
}
`

func runForgeTool(t *testing.T, root string, params InvariantForgeParams) (fantasy.ToolResponse, InvariantForgeMetadata) {
	t.Helper()
	tool := NewInvariantForgeTool(root, nil)
	require.Equal(t, InvariantForgeToolName, tool.Info().Name)
	input, err := json.Marshal(params)
	require.NoError(t, err)
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "c1", Name: InvariantForgeToolName, Input: string(input)})
	require.NoError(t, err)
	var meta InvariantForgeMetadata
	if resp.Metadata != "" {
		require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	}
	return resp, meta
}

func TestInvariantForgeToolWorkflow(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}
	root := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":                "module fixture\n\ngo 1.21\n",
		"sorter/sorter.go":      forgeToolSorter,
		"sorter/sorter_test.go": forgeToolSorterTest,
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}

	resp, meta := runForgeTool(t, root, InvariantForgeParams{Action: "analyze", Functions: []string{"SortedCopy"}})
	require.False(t, resp.IsError, resp.Content)
	require.NotEmpty(t, meta.RunID)
	require.Contains(t, resp.Content, "SortedCopy")
	require.Contains(t, resp.Content, "sorted_output")
	require.Equal(t, ".atlas/invariants/"+meta.RunID+"/report.json", meta.ReportJSON)

	resp, _ = runForgeTool(t, root, InvariantForgeParams{Action: "generate", ID: meta.RunID, Proposals: []InvariantForgeProposal{{
		Function: "SortedCopy", Name: "KeepsElements", Description: "output has the same elements",
		Code: `
func TestForgeKeepsElements(t *testing.T) {
	in := []int{4, 4, 1, 9, 2}
	out := SortedCopy(in)
	sum := 0
	for _, v := range out {
		sum += v
	}
	if sum != 20 || len(out) != len(in) || out[0] != 1 || out[4] != 9 {
		t.Fatalf("got %v", out)
	}
}
`,
	}}})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "KeepsElements")

	resp, meta = runForgeTool(t, root, InvariantForgeParams{Action: "validate", ID: meta.RunID, DryRun: true, MaxMutantsPerFunction: 12})
	require.False(t, resp.IsError, resp.Content)
	require.NotNil(t, meta.Report)
	require.Equal(t, "validated", meta.Report.Status, "%v", meta.Report.Warnings)
	fn := meta.Report.Functions[0]
	require.Greater(t, fn.MutantsTotal, 0)
	require.GreaterOrEqual(t, fn.KilledAfter, fn.KilledBefore)
	require.Contains(t, resp.Content, "Mutation score")
	require.NoFileExists(t, filepath.Join(root, "sorter", "sorter_forge_test.go"), "dry run installs nothing")

	resp, _ = runForgeTool(t, root, InvariantForgeParams{Action: "report"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, meta.RunID)
}

func TestInvariantForgeToolRejectsBadInput(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, tc := range []InvariantForgeParams{
		{Action: "nope"},
		{Action: "generate"},
		{Action: "validate"},
		{Action: "report"},
		{Action: "analyze", Functions: []string{"Missing"}},
	} {
		resp, _ := runForgeTool(t, root, tc)
		require.True(t, resp.IsError, "%+v: %s", tc, resp.Content)
	}
}
