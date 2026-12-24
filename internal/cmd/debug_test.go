package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/stretchr/testify/require"
)

func runDebugCommand(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	command := newDebugCommand()
	command.PersistentFlags().String("cwd", "", "")
	command.PersistentFlags().String("data-dir", "", "")
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&bytes.Buffer{})
	command.SetArgs(append([]string{"--cwd", root}, args...))
	err := command.ExecuteContext(t.Context())
	return out.String(), err
}

func TestDebugCLIWorkflow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/debug\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal", "api"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "api", "load.go"), []byte("package api\n\nfunc Load(id string) int {\n\tvar user *User\n\treturn user.ID\n}\n"), 0o644))
	trace := "panic: runtime error: invalid memory address or nil pointer dereference\ngoroutine 1 [running]:\napi.Load(...)\n\t" + filepath.ToSlash(filepath.Join(root, "internal", "api", "load.go")) + ":5 +0x12\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "trace.txt"), []byte(trace), 0o644))

	out, err := runDebugCommand(t, root, "case", "new", "Nil dereference in Load", "--severity", "high", "--language", "go", "--component", "api", "--error-file", "trace.txt", "--json")
	require.NoError(t, err, out)
	var created debugops.Case
	require.NoError(t, json.Unmarshal([]byte(out), &created))
	require.True(t, strings.HasPrefix(created.ID, "case-"))
	require.Equal(t, "high", created.Severity)
	require.True(t, strings.HasPrefix(created.Signature, "B-"))

	out, err = runDebugCommand(t, root, "case", "list", "--status", "open")
	require.NoError(t, err, out)
	require.Contains(t, out, created.ID)

	out, err = runDebugCommand(t, root, "analyze", "trace.txt", "--case", created.ID, "--json")
	require.NoError(t, err, out)
	var outcome debugops.RunOutcome
	require.NoError(t, json.Unmarshal([]byte(out), &outcome))
	require.Equal(t, debugops.RunCompleted, outcome.Run.Status)
	require.NotNil(t, outcome.Run.Analysis)
	require.Equal(t, "nil-deref", outcome.Run.Analysis.Category)
	require.NotEmpty(t, outcome.Run.EvidenceIDs)
	evID := outcome.Run.EvidenceIDs[0]

	out, err = runDebugCommand(t, root, "case", "show", created.ID)
	require.NoError(t, err, out)
	require.Contains(t, out, "Nil dereference in Load")
	require.Contains(t, out, evID)

	out, err = runDebugCommand(t, root, "evidence", "add", created.ID, "--kind", "source", "--summary", "nil check missing", "--excerpt", "var user *User\ntoken=secretvalue")
	require.NoError(t, err, out)
	require.Contains(t, out, "E-")
	require.NotContains(t, out, "secretvalue")
	evidenceRegex := regexp.MustCompile(`E-[0-9a-f]{10}`)
	allEvidence := evidenceRegex.FindAllString(out, -1)
	require.NotEmpty(t, allEvidence)

	out, err = runDebugCommand(t, root, "hypothesis", "add", created.ID, "Load ignores fetch error", "--prediction", "user is nil at line 5", "--test-plan", "breakpoint at api.Load")
	require.NoError(t, err, out)
	require.Contains(t, out, "h1")

	_, err = runDebugCommand(t, root, "hypothesis", "decide", created.ID, "h1", "--status", "supported", "--summary", "no evidence")
	require.Error(t, err)

	out, err = runDebugCommand(t, root, "hypothesis", "decide", created.ID, "h1", "--status", "supported", "--confidence", "85", "--summary", "trace proves nil deref", "--evidence", evID)
	require.NoError(t, err, out)
	require.Contains(t, out, "supported")
	require.Contains(t, out, "85")

	out, err = runDebugCommand(t, root, "rootcause", "set", created.ID, "--summary", "Load dereferences nil user", "--mechanism", "fetch error ignored", "--category", "nil-deref", "--file", "internal/api/load.go", "--line", "5", "--function", "Load", "--confirmed", "--evidence", evID)
	require.NoError(t, err, out)
	require.Contains(t, out, "confirmed")

	out, err = runDebugCommand(t, root, "fix", "set", created.ID, "--summary", "Return fetch error before dereference", "--files", "internal/api/load.go", "--applied", "--regression-test", "TestLoadMissingUser")
	require.NoError(t, err, out)
	require.Contains(t, out, "applied")

	out, err = runDebugCommand(t, root, "verify", created.ID, "--shell", "echo verification-ok")
	require.NoError(t, err, out)
	require.Contains(t, out, "Verification: **passed**")

	out, err = runDebugCommand(t, root, "environment", "--case", created.ID)
	require.NoError(t, err, out)
	require.Contains(t, out, "go.mod")
	require.Contains(t, out, "Toolchain")

	out, err = runDebugCommand(t, root, "logs", "--case", created.ID, "--text", "2026-01-01T00:00:00Z ERROR connection refused\n2026-01-01T00:00:01Z ERROR connection refused\n")
	require.NoError(t, err, out)
	require.Contains(t, out, "Top error groups")

	out, err = runDebugCommand(t, root, "scan", "--case", created.ID)
	require.NoError(t, err, out)
	require.Contains(t, out, "lead(s)")

	out, err = runDebugCommand(t, root, "similar", created.ID)
	require.NoError(t, err, out)
	require.Contains(t, out, "No other cases")

	out, err = runDebugCommand(t, root, "reference", "nil-deref")
	require.NoError(t, err, out)
	require.Contains(t, out, "Nil, null and undefined")

	out, err = runDebugCommand(t, root, "dap", "list")
	require.NoError(t, err, out)

	reportPath := filepath.Join(root, "report.md")
	out, err = runDebugCommand(t, root, "report", created.ID, "--format", "md", "--output", reportPath)
	require.NoError(t, err, out)
	data, readErr := os.ReadFile(reportPath)
	require.NoError(t, readErr)
	require.Contains(t, string(data), "# Debug case: Nil dereference in Load")
	require.Contains(t, string(data), "Root cause")
	require.Contains(t, string(data), "Verification")

	out, err = runDebugCommand(t, root, "case", "update", created.ID, "--status", "verified")
	require.NoError(t, err, out)
	require.Contains(t, out, "verified")

	// Delete requires confirmation.
	_, err = runDebugCommand(t, root, "case", "delete", created.ID)
	require.Error(t, err)
	out, err = runDebugCommand(t, root, "case", "delete", created.ID, "--yes")
	require.NoError(t, err, out)
}
