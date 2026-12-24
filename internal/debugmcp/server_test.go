package debugmcp

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func startTestServer(t *testing.T, opts Options) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := New(opts)
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "debugmcp-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = session.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Error("MCP debug server did not stop after the client closed")
		}
		cancel()
	})
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	return res
}

func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func TestDebugMCPCaseAndRunTools(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	readOnly := startTestServer(t, Options{Root: root})
	res := callTool(t, readOnly, "debug_case", map[string]any{"action": "list"})
	require.False(t, res.IsError, resultText(res))
	res = callTool(t, readOnly, "debug_case", map[string]any{"action": "reference", "topic": "concurrency"})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), "Data races")
	res = callTool(t, readOnly, "debug_case", map[string]any{"action": "new", "title": "blocked"})
	require.True(t, res.IsError)
	require.Contains(t, resultText(res), "allow-write")
	res = callTool(t, readOnly, "debug_run", map[string]any{"action": "analyze", "text": "panic: x"})
	require.True(t, res.IsError)
	require.Contains(t, resultText(res), "allow-write")

	writable := startTestServer(t, Options{Root: root, AllowWrite: true})
	trace := "panic: runtime error: index out of range [3] with length 2\ngoroutine 1 [running]:\nmain.run()\n\t/srv/app/main.go:12 +0x10\n"
	res = callTool(t, writable, "debug_case", map[string]any{
		"action": "new", "title": "Index out of range in run", "severity": "high", "language": "go", "error": trace, "component": "worker",
	})
	require.False(t, res.IsError, resultText(res))
	var caseObj debugops.Case
	require.NoError(t, json.Unmarshal([]byte(resultText(res)), &caseObj))
	require.True(t, strings.HasPrefix(caseObj.ID, "case-"))
	require.True(t, strings.HasPrefix(caseObj.Signature, "B-"))

	res = callTool(t, writable, "debug_run", map[string]any{"action": "analyze", "case_id": caseObj.ID, "text": trace})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), "bounds")
	require.Contains(t, resultText(res), "Suggested hypotheses")

	res = callTool(t, writable, "debug_case", map[string]any{"action": "show", "case_id": caseObj.ID})
	require.False(t, res.IsError, resultText(res))
	evID := regexp.MustCompile(`E-[0-9a-f]{10}`).FindString(resultText(res))
	require.NotEmpty(t, evID)

	res = callTool(t, writable, "debug_case", map[string]any{
		"action": "hypothesis_add", "case_id": caseObj.ID,
		"hypothesis": map[string]any{"statement": "len check is off by one", "prediction": "index == len at line 12", "test_plan": "break at main.go:12"},
	})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), "h1")
	res = callTool(t, writable, "debug_case", map[string]any{
		"action": "hypothesis_decide", "case_id": caseObj.ID, "hypothesis_id": "h1",
		"decision": map[string]any{"status": "supported", "summary": "trace shows out of range at index 3", "evidence_ids": []string{evID}},
	})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), `"status":"supported"`)

	res = callTool(t, writable, "debug_case", map[string]any{
		"action": "rootcause_set", "case_id": caseObj.ID,
		"root_cause": map[string]any{"summary": "loop checks <= len instead of < len", "mechanism": "final iteration indexes past the slice", "category": "bounds", "file": "main.go", "line": 12, "confirmed": true, "evidence_ids": []string{evID}},
	})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), `"status":"root_cause_found"`)

	res = callTool(t, writable, "debug_case", map[string]any{
		"action": "fix_set", "case_id": caseObj.ID,
		"fix": map[string]any{"summary": "use i < len(values)", "files": []string{"main.go"}, "applied": true},
	})
	require.False(t, res.IsError, resultText(res))

	res = callTool(t, writable, "debug_run", map[string]any{"action": "verify", "case_id": caseObj.ID, "shell": "echo verification-ok"})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), "Verification: **passed**")

	res = callTool(t, writable, "debug_case", map[string]any{"action": "report", "case_id": caseObj.ID, "format": "md"})
	require.False(t, res.IsError, resultText(res))
	require.Contains(t, resultText(res), "# Debug case: Index out of range in run")
	require.Contains(t, resultText(res), "Root cause")
	require.Contains(t, resultText(res), "Verification")

	res = callTool(t, writable, "debug_case", map[string]any{"action": "nope"})
	require.True(t, res.IsError)
	res = callTool(t, writable, "debug_run", map[string]any{"action": "nope"})
	require.True(t, res.IsError)
}
