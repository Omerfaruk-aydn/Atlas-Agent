package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugger"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/stretchr/testify/require"
)

// TestDebugToolHelperProcess is the child process used by debug_run command,
// repro and verify tests.
func TestDebugToolHelperProcess(t *testing.T) {
	if os.Getenv("ATLAS_DEBUG_TOOL_HELPER") != "1" {
		return
	}
	fmt.Print(os.Getenv("ATLAS_DEBUG_TOOL_OUTPUT"))
	code, _ := strconv.Atoi(os.Getenv("ATLAS_DEBUG_TOOL_EXIT"))
	os.Exit(code)
}

func debugRunHelper(action string, caseID, text string, extra map[string]any) fantasy.ToolCall {
	payload := map[string]any{"action": action}
	if caseID != "" {
		payload["case_id"] = caseID
	}
	if text != "" {
		payload["text"] = text
	}
	for k, v := range extra {
		payload[k] = v
	}
	data, _ := json.Marshal(payload)
	return fantasy.ToolCall{ID: "debug-" + action, Name: DebugRunToolName, Input: string(data)}
}

func TestDebugToolsFullWorkflow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal", "api"), 0o755))
	source := "package api\n\nfunc Load(id string) int {\n\tvar user *User\n\treturn user.ID\n}\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "api", "load.go"), []byte(source), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n"), 0o644))

	caseTool := NewDebugCaseTool(&mockPermissionService{}, root)
	runTool := NewDebugRunTool(&mockPermissionService{}, root)
	resultsTool := NewDebugResultsTool(root)

	// Create a case with a real Go panic trace.
	trace := fmt.Sprintf("panic: runtime error: invalid memory address or nil pointer dereference\ngoroutine 1 [running]:\napi.Load(...)\n\t%s/internal/api/load.go:5 +0x12\n", filepath.ToSlash(root))
	createInput, _ := json.Marshal(map[string]any{
		"action": "new", "title": "Nil dereference in Load", "severity": "high", "language": "go",
		"component": "api", "error": trace, "tags": []string{"api"}, "repro_command": "go test ./internal/api",
	})
	resp, err := caseTool.Run(context.Background(), fantasy.ToolCall{ID: "c1", Name: DebugCaseToolName, Input: string(createInput)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "case:")
	var meta DebugCaseResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	caseID := meta.CaseID
	require.True(t, strings.HasPrefix(caseID, "case-"))
	require.True(t, strings.HasPrefix(meta.Signature, "B-"))

	// Analyze via debug_run attaches evidence and source context.
	resp, err = runTool.Run(context.Background(), debugRunHelper("analyze", caseID, trace, nil))
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "nil-deref")
	require.Contains(t, resp.Content, "Source")
	require.Contains(t, resp.Content, "Suggested hypotheses")

	// Results show exposes the case and its evidence id.
	resp, err = resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "r1", Name: DebugResultsToolName, Input: `{"action":"show","case_id":"` + caseID + `"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Nil dereference in Load")
	evMatch := regexp.MustCompile(`E-[0-9a-f]{10}`).FindString(resp.Content)
	require.NotEmpty(t, evMatch, resp.Content)

	// Reference lookup works without a permission service.
	resp, err = resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "ref1", Name: DebugResultsToolName, Input: `{"action":"reference","topic":"nil-deref"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "Nil, null and undefined dereference")
	resp, err = resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "ref2", Name: DebugResultsToolName, Input: `{"action":"reference","query":"deadlock"}`})
	require.NoError(t, err)
	require.Contains(t, resp.Content, "deadlock")

	// Hypothesis add/decide requires evidence.
	addHyp, _ := json.Marshal(map[string]any{
		"action": "hypothesis_add", "case_id": caseID,
		"hypothesis": map[string]any{"statement": "Load dereferences user without checking fetchUser error", "prediction": "breakpoint at line 5 shows nil user", "test_plan": "inspect locals at api.Load"},
	})
	resp, err = caseTool.Run(context.Background(), fantasy.ToolCall{ID: "h1", Name: DebugCaseToolName, Input: string(addHyp)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "h1")
	badDecision, _ := json.Marshal(map[string]any{
		"action": "hypothesis_decide", "case_id": caseID, "hypothesis_id": "h1",
		"decision": map[string]any{"status": "supported", "summary": "no evidence"},
	})
	resp, err = caseTool.Run(context.Background(), fantasy.ToolCall{ID: "h2", Name: DebugCaseToolName, Input: string(badDecision)})
	require.NoError(t, err)
	require.True(t, resp.IsError, "supported verdict without evidence must be refused")
	goodDecision, _ := json.Marshal(map[string]any{
		"action": "hypothesis_decide", "case_id": caseID, "hypothesis_id": "h1",
		"decision": map[string]any{"status": "supported", "summary": "panic trace shows nil dereference in Load", "evidence_ids": []string{evMatch}, "confidence": 82},
	})
	resp, err = caseTool.Run(context.Background(), fantasy.ToolCall{ID: "h3", Name: DebugCaseToolName, Input: string(goodDecision)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "supported")

	// Repro with helper process captures failure and redacts output.
	executable, err := os.Executable()
	require.NoError(t, err)
	resp, err = runTool.Run(context.Background(), debugRunHelper("repro", caseID, "", map[string]any{
		"argv":           []string{executable, "-test.run=TestDebugToolHelperProcess", "--"},
		"env":            map[string]string{"ATLAS_DEBUG_TOOL_HELPER": "1", "ATLAS_DEBUG_TOOL_OUTPUT": "panic: runtime error: invalid memory address or nil pointer dereference\ntoken=supersecret\n", "ATLAS_DEBUG_TOOL_EXIT": "2"},
		"expected_exit":  2,
		"failure_marker": "nil pointer dereference",
	}))
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Reproduced")
	require.NotContains(t, resp.Content, "supersecret")
	require.Contains(t, resp.Content, "token=[redacted]")

	// Root cause and fix.
	rcInput, _ := json.Marshal(map[string]any{
		"action": "rootcause_set", "case_id": caseID,
		"root_cause": map[string]any{
			"summary": "Load dereferences user before checking fetchUser's error.", "mechanism": "fetchUser returns nil and error; caller ignores the error.",
			"category": "nil-deref", "file": "internal/api/load.go", "line": 5, "function": "Load",
			"confirmed": true, "evidence_ids": []string{evMatch},
		},
	})
	resp, err = caseTool.Run(context.Background(), fantasy.ToolCall{ID: "rc1", Name: DebugCaseToolName, Input: string(rcInput)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "confirmed")
	fixInput, _ := json.Marshal(map[string]any{
		"action": "fix_set", "case_id": caseID,
		"fix": map[string]any{"summary": "Return the fetch error before dereferencing", "files": []string{"internal/api/load.go"}, "applied": true, "regression_test": "TestLoadMissingUser"},
	})
	resp, err = caseTool.Run(context.Background(), fantasy.ToolCall{ID: "fx1", Name: DebugCaseToolName, Input: string(fixInput)})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)

	// Verify fails while signature reappears, passes when fixed.
	resp, err = runTool.Run(context.Background(), debugRunHelper("verify", caseID, "", map[string]any{
		"argv": []string{executable, "-test.run=TestDebugToolHelperProcess", "--"},
		"env":  map[string]string{"ATLAS_DEBUG_TOOL_HELPER": "1", "ATLAS_DEBUG_TOOL_OUTPUT": "panic: runtime error: invalid memory address or nil pointer dereference\n", "ATLAS_DEBUG_TOOL_EXIT": "1"},
	}))
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Verification: **failed**")
	resp, err = runTool.Run(context.Background(), debugRunHelper("verify", caseID, "", map[string]any{
		"argv": []string{executable, "-test.run=TestDebugToolHelperProcess", "--"},
		"env":  map[string]string{"ATLAS_DEBUG_TOOL_HELPER": "1", "ATLAS_DEBUG_TOOL_OUTPUT": "ok: tests pass\n", "ATLAS_DEBUG_TOOL_EXIT": "0"},
	}))
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Verification: **passed**")

	// Scan and environment runs.
	resp, err = runTool.Run(context.Background(), debugRunHelper("scan", caseID, "", nil))
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "lead(s)")
	resp, err = runTool.Run(context.Background(), debugRunHelper("environment", caseID, "", nil))
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "go.mod")

	// Results: list, runs, report, similar.
	for _, input := range []string{
		`{"action":"list"}`,
		`{"action":"runs","case_id":"` + caseID + `"}`,
		`{"action":"report","case_id":"` + caseID + `","format":"md"}`,
		`{"action":"report","case_id":"` + caseID + `","format":"html"}`,
		`{"action":"similar","case_id":"` + caseID + `"}`,
	} {
		resp, err = resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "res", Name: DebugResultsToolName, Input: input})
		require.NoError(t, err)
		require.False(t, resp.IsError, resp.Content)
	}
	resp, err = resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "rep", Name: DebugResultsToolName, Input: `{"action":"report","case_id":"` + caseID + `","format":"md"}`})
	require.Contains(t, resp.Content, "Nil dereference in Load")
	require.Contains(t, resp.Content, "Root cause")
	require.Contains(t, resp.Content, "Verification")

	// Unknown action and missing fields return tool errors, not crashes.
	resp, err = caseTool.Run(context.Background(), fantasy.ToolCall{ID: "bad1", Name: DebugCaseToolName, Input: `{"action":"nope"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "bad2", Name: DebugRunToolName, Input: `{"action":"analyze"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	resp, err = resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "bad3", Name: DebugResultsToolName, Input: `{"action":"nope"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
}

func TestDebugToolsDAPImportAndLogs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	inv := &debugger.Investigation{
		ID:       "dbg-20261220-130000-abcdef",
		Title:    "Nil map write",
		Language: debugger.KindGo,
		Target:   "go test ./...",
		Dir:      root,
		Status:   debugger.StatusFinished,
		Hypotheses: []*debugger.Hypothesis{
			{ID: "h1", Statement: "map is nil", Status: debugger.HypothesisConfirmed, Evidence: []string{"o1"}, Summary: "nil map seen", CreatedAt: time.Now().UTC().Format(time.RFC3339)},
		},
		Observations: []*debugger.Observation{
			{ID: "o1", Seq: 1, Kind: debugger.ObsHit, Time: time.Now().UTC().Format(time.RFC3339), File: "store.go", Line: 9, Func: "New", HypothesisIDs: []string{"h1"}},
		},
		Verdict: &debugger.Verdict{Outcome: debugger.OutcomeRootCause, Conclusion: "store map is nil", Evidence: []string{"o1"}, Time: time.Now().UTC().Format(time.RFC3339)},
	}
	require.NoError(t, (&debugger.Store{Root: root}).Save(inv))

	runTool := NewDebugRunTool(&mockPermissionService{}, root)
	resultsTool := NewDebugResultsTool(root)
	resp, err := resultsTool.Run(context.Background(), fantasy.ToolCall{ID: "d0", Name: DebugResultsToolName, Input: `{"action":"dap_list"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, inv.ID)

	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "d1", Name: DebugRunToolName, Input: `{"action":"dap","investigation_id":"` + inv.ID + `"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Imported 1 observation")
	var meta DebugRunResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.NotEmpty(t, meta.CaseID)
	c, err := debugops.NewService(root).Store().LoadCase(meta.CaseID)
	require.NoError(t, err)
	require.Len(t, c.Hypotheses, 1)
	require.Equal(t, debugops.HypothesisSupported, c.Hypotheses[0].Status)
	require.NotNil(t, c.RootCause)
	require.True(t, c.RootCause.Confirmed)

	// Logs auto-create a case and mention detected signals.
	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "l1", Name: DebugRunToolName, Input: `{"action":"logs","text":"2026-01-01T00:00:00Z ERROR dial tcp 10.0.0.1:5432: connect: connection refused\n2026-01-01T00:00:01Z ERROR dial tcp 10.0.0.1:5432: connect: connection refused\n"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "connection refused")
	require.Contains(t, resp.Content, "Top error groups")
}

type denyDebugPermission struct{ *mockPermissionService }

func (d *denyDebugPermission) Request(context.Context, permission.CreatePermissionRequest) (bool, error) {
	return false, nil
}

func TestDebugRunRequiresPermission(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	denying := &denyDebugPermission{&mockPermissionService{}}
	tool := NewDebugCaseTool(denying, root)
	resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "p1", Name: DebugCaseToolName, Input: `{"action":"new","title":"Denied case"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	cases, loadErr := debugops.NewStore(root).ListCases(10)
	require.NoError(t, loadErr)
	require.Empty(t, cases)
}
