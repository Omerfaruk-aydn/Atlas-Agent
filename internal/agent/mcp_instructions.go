package agent

import (
	"maps"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools/mcp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// connectedMCPInstructions returns the instructions of every connected MCP
// server that has any, keyed by server name.
func connectedMCPInstructions() map[string]string {
	out := map[string]string{}
	for _, server := range mcp.GetStates() {
		if server.State != mcp.StateConnected || server.Client == nil {
			continue
		}
		if s := strings.TrimSpace(server.Client.InitializeResult().Instructions); s != "" {
			out[server.Name] = s
		}
	}
	return out
}

// joinMCPInstructions concatenates instructions in server-name order, so the
// system prompt stays byte-identical between turns.
func joinMCPInstructions(instructions map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(instructions)) {
		b.WriteString(instructions[name])
		b.WriteString("\n\n")
	}
	return b.String()
}

// mcpInstructionsFor keeps the instructions of servers with at least one
// tool among advertised. MCP tools are named mcp_<server>_<tool>.
func mcpInstructionsFor(instructions map[string]string, advertised []string) map[string]string {
	if len(instructions) == 0 {
		return nil
	}
	out := map[string]string{}
	for server, text := range instructions {
		prefix := "mcp_" + server + "_"
		if slices.ContainsFunc(advertised, func(name string) bool { return strings.HasPrefix(name, prefix) }) {
			out[server] = text
		}
	}
	return out
}

// withMCPInstructions adds the instructions of loaded MCP servers as a system
// message after the leading system messages, next to the tool protocols. The
// set changes only when a server's first tool is loaded, so it stays in the
// cached prefix between those points.
func withMCPInstructions(messages []fantasy.Message, instructions map[string]string) []fantasy.Message {
	text := joinMCPInstructions(instructions)
	if text == "" {
		return messages
	}
	at := 0
	for at < len(messages) && messages[at].Role == fantasy.MessageRoleSystem {
		at++
	}
	return slices.Insert(slices.Clone(messages), at, fantasy.NewSystemMessage("<mcp-instructions>\n"+text+"</mcp-instructions>"))
}
