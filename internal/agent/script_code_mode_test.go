package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/script"
	"github.com/stretchr/testify/require"
)

func TestScriptHostCodeModeExecutesAuthorizedPalette(t *testing.T) {
	viewStub := fantasy.NewParallelAgentTool("fake_view", "Read a file", func(_ context.Context, in struct {
		FilePath string `json:"file_path"`
	}, _ fantasy.ToolCall,
	) (fantasy.ToolResponse, error) {
		if in.FilePath == "target.go" {
			return fantasy.NewTextResponse(strings.Repeat("line\n", 300) + "NEEDLE_FOUND\n"), nil
		}
		return fantasy.NewTextResponse(strings.Repeat("other\n", 300)), nil
	})
	globStub := fantasy.NewParallelAgentTool("fake_glob", "Find files", func(_ context.Context, _ struct{}, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(`["a.go","target.go","b.go"]`), nil
	})
	scriptStub := fantasy.NewAgentTool(ScriptToolName, "Run script", func(_ context.Context, _ struct{}, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse("should not run"), nil
	})

	host := &scriptHost{
		callID: "call-cm",
		palette: func(context.Context) []fantasy.AgentTool {
			return []fantasy.AgentTool{viewStub, globStub, scriptStub}
		},
	}

	// ListTools excludes script and respects query filter.
	listed, err := host.ListTools(context.Background(), "file")
	require.NoError(t, err)
	require.Len(t, listed, 2)
	for _, info := range listed {
		require.NotEqual(t, ScriptToolName, info.Name)
	}

	// Run Starlark program that filters ~6KB of tool outputs down to <100B summary.
	program := `
def main():
    files = call_tool("fake_glob", {})["data"]
    reads = parallel_tools([{"name": "fake_view", "args": {"file_path": f}} for f in files])
    hits = [f for f, r in zip(files, reads) if r["ok"] and "NEEDLE_FOUND" in r["text"]]
    return {"hits": hits, "scanned": len(files)}
`
	res, err := script.Run(context.Background(), program, host, script.Limits{})
	require.NoError(t, err)
	require.Equal(t, 4, res.ToolCalls)
	require.Greater(t, res.IntermediateBytes, 4500)
	require.Less(t, len(res.Value), 200)

	var parsed struct {
		Hits    []string `json:"hits"`
		Scanned int      `json:"scanned"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.Value), &parsed))
	require.Equal(t, []string{"target.go"}, parsed.Hits)
	require.Equal(t, 3, parsed.Scanned)

	// Unauthorized tool is refused cleanly.
	_, err = host.RunTool(context.Background(), script.ToolRequest{Name: "unauthorized_tool"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "not enabled or authorized")
}
