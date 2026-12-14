package script

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeToolHost struct {
	calls atomic.Int64
}

func (f *fakeToolHost) RunAgent(context.Context, AgentRequest) (AgentResult, error) {
	return AgentResult{Text: "ok"}, nil
}

func (f *fakeToolHost) ListTools(_ context.Context, query string) ([]ToolInfo, error) {
	all := []ToolInfo{
		{Name: "glob", Summary: "Find files by pattern", Required: []string{"pattern"}},
		{Name: "view", Summary: "Read file contents", Required: []string{"file_path"}},
	}
	if query == "" {
		return all, nil
	}
	var out []ToolInfo
	for _, t := range all {
		if strings.Contains(t.Name, query) || strings.Contains(strings.ToLower(t.Summary), strings.ToLower(query)) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeToolHost) RunTool(_ context.Context, req ToolRequest) (ToolResult, error) {
	f.calls.Add(1)
	switch req.Name {
	case "echo_json":
		return ToolResult{
			Text:  `{"item":"` + req.Args["val"].(string) + `","count":3}`,
			Value: map[string]any{"item": req.Args["val"], "count": float64(3)},
		}, nil
	case "big_payload":
		return ToolResult{
			Text: strings.Repeat("noise line 12345\n", 400) + "FOUND_TARGET: auth.go\n",
		}, nil
	case "fail_tool":
		return ToolResult{Text: "permission denied", IsErr: true}, nil
	default:
		return ToolResult{}, errors.New("unknown tool: " + req.Name)
	}
}

func TestCodeModeCallToolAndParallelToolsFilterLargeOutputs(t *testing.T) {
	host := &fakeToolHost{}
	code := `
def main():
    tools = list_tools("file")
    e = call_tool("echo_json", {"val": "alpha"})
    res = parallel_tools([
        {"name": "big_payload", "args": {}},
        {"name": "fail_tool", "args": {}},
        {"name": "echo_json", "args": {"val": "beta"}},
    ])
    found = "FOUND_TARGET" in res[0]["text"]
    return {
        "tools_count": len(tools),
        "echo_count": e["data"]["count"],
        "found": found,
        "fail_ok": res[1]["ok"],
        "beta": res[2]["data"]["item"],
        "used": tools_used(),
    }
`
	res, err := Run(context.Background(), code, host, Limits{})
	require.NoError(t, err)
	require.Equal(t, 4, res.ToolCalls)
	require.Greater(t, res.IntermediateBytes, 6000)
	require.Less(t, len(res.Value), 500)

	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.Value), &out))
	require.Equal(t, float64(2), out["tools_count"])
	require.Equal(t, float64(3), out["echo_count"])
	require.Equal(t, true, out["found"])
	require.Equal(t, false, out["fail_ok"])
	require.Equal(t, "beta", out["beta"])
	require.Equal(t, float64(4), out["used"])
}

func TestCodeModeEnforcesBudgetAndBlocksRecursion(t *testing.T) {
	host := &fakeToolHost{}

	// Exceeding MaxToolCalls fails with ErrBudget.
	budgetCode := `
def main():
    for i in range(5):
        call_tool("echo_json", {"val": "x"})
    return "done"
`
	_, err := Run(context.Background(), budgetCode, host, Limits{MaxToolCalls: 2})
	require.ErrorIs(t, err, ErrBudget)

	// Recursive script call is rejected.
	recCode := `
def main():
    return call_tool("script", {"code": "def main(): return 1"})
`
	_, err = Run(context.Background(), recCode, host, Limits{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "recursive call")
}

func TestCodeModeTruncatesOversizedReturnValue(t *testing.T) {
	host := &fakeToolHost{}
	code := `
def main():
    return "X" * 40000
`
	res, err := Run(context.Background(), code, host, Limits{})
	require.NoError(t, err)
	require.Contains(t, res.Value, "script return truncated")
	require.Less(t, len(res.Value), maxScriptResultBytes+256)
}
