package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/prompt"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/script"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
)

//go:embed templates/script_tool.md
var scriptToolDescription string

// ScriptToolName is the tool that runs an orchestration program.
const ScriptToolName = "script"

// maxScriptAgents is the most agents one script run may start, however high
// the caller sets max_agents.
const maxScriptAgents = 64

// maxScriptToolCalls is the hard cap for programmatic tool calls in one script.
const maxScriptToolCalls = 200

type ScriptParams struct {
	Code           string `json:"code" description:"Starlark program. It must define main(), which returns the result. Top-level code only defines things. Builtins: call_tool(name, args={}, check=True), parallel_tools([{\"name\": ..., \"args\": ...}]), list_tools(query=\"\"), tools_used(), agent(prompt, agent_name=\"\", schema=None), parallel([lambda: agent(...), ...]), log(...), phase(name), agents_used(), json, struct."`
	MaxAgents      int    `json:"max_agents,omitempty" description:"Most agents the script may start (default 16, max 64). Reaching it stops the script with an error."`
	MaxToolCalls   int    `json:"max_tool_calls,omitempty" description:"Most programmatic tool calls (call_tool / parallel_tools) the script may run (default 64, max 200)."`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" description:"Wall-clock limit for the whole script in seconds (default 1800)."`
}

type ScriptResponseMetadata struct {
	Agents            int `json:"agents"`
	ToolCalls         int `json:"tool_calls,omitempty"`
	IntermediateBytes int `json:"intermediate_bytes,omitempty"`
}

// scriptHost serves a script's agent() calls with this coordinator's
// sub-agent machinery, and its call_tool()/list_tools() calls with the
// coordinator's live authorized tool palette (preserving permissions, hooks,
// and security gates).
type scriptHost struct {
	c                 *coordinator
	agentCfg          config.Agent
	discovered        []*subagents.Subagent
	subagentInstances *csync.Map[string, SessionAgent]
	limiter           *concurrencyLimiter
	defaultAgent      func(context.Context) (SessionAgent, error)
	palette           func(context.Context) []fantasy.AgentTool
	sessionID         string
	agentMessageID    string
	callID            string
	count             atomic.Int64
	toolCount         atomic.Int64
}

func (h *scriptHost) RunAgent(ctx context.Context, req script.AgentRequest) (script.AgentResult, error) {
	var runAgent SessionAgent
	var err error
	name := req.Agent
	if name != "" {
		runAgent, err = h.c.resolveSubagent(ctx, h.agentCfg, h.discovered, h.subagentInstances, name)
	} else {
		runAgent, err = h.defaultAgent(ctx)
		name = "agent"
	}
	if err != nil {
		return script.AgentResult{}, err
	}
	var schema *resultSchema
	if req.Schema != nil {
		if schema, err = compileResultSchema(req.Schema); err != nil {
			return script.AgentResult{}, err
		}
	}
	if err := h.limiter.acquire(ctx); err != nil {
		return script.AgentResult{}, err
	}
	defer h.limiter.release()

	n := h.count.Add(1)
	resp, err := h.c.runSubAgent(ctx, subAgentParams{
		Agent:          runAgent,
		SessionID:      h.sessionID,
		AgentMessageID: h.agentMessageID,
		ToolCallID:     fmt.Sprintf("%s-script-%d", h.callID, n),
		Prompt:         req.Prompt,
		SessionTitle:   fmt.Sprintf("%s agent session", name),
		BoardName:      name,
		ResultSchema:   schema,
	})
	if err != nil {
		return script.AgentResult{}, err
	}
	if resp.IsError {
		return script.AgentResult{}, errors.New(resp.Content)
	}
	out := script.AgentResult{Text: resp.Content}
	if schema != nil {
		if err := json.Unmarshal([]byte(resp.Content), &out.Value); err != nil {
			return script.AgentResult{}, fmt.Errorf("validated reply is not JSON: %w", err)
		}
	}
	return out, nil
}

func (h *scriptHost) RunTool(ctx context.Context, req script.ToolRequest) (script.ToolResult, error) {
	if h.palette == nil {
		return script.ToolResult{}, errors.New("tool palette is not available")
	}
	if strings.EqualFold(req.Name, ScriptToolName) || strings.EqualFold(req.Name, "tool_pipeline") {
		return script.ToolResult{}, fmt.Errorf("recursive call to %q is not allowed inside a script", req.Name)
	}

	var target fantasy.AgentTool
	for _, tool := range tools.ScopeToolsForDesktop(ctx, h.palette(ctx)) {
		if tool.Info().Name == req.Name {
			target = tool
			break
		}
	}
	if target == nil {
		return script.ToolResult{}, fmt.Errorf("tool %q is not enabled or authorized for this agent", req.Name)
	}

	argsMap := req.Args
	if argsMap == nil {
		argsMap = map[string]any{}
	}
	inputBytes, err := json.Marshal(argsMap)
	if err != nil {
		return script.ToolResult{}, fmt.Errorf("encode args for %s: %w", req.Name, err)
	}

	n := h.toolCount.Add(1)
	resp, err := target.Run(ctx, fantasy.ToolCall{
		ID:    fmt.Sprintf("%s-tool-%d", h.callID, n),
		Name:  req.Name,
		Input: string(inputBytes),
	})
	if err != nil {
		return script.ToolResult{}, err
	}

	out := script.ToolResult{
		Text:  resp.Content,
		IsErr: resp.IsError,
	}
	if !resp.IsError {
		trimmed := strings.TrimSpace(resp.Content)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var decoded any
			if json.Unmarshal([]byte(trimmed), &decoded) == nil {
				out.Value = decoded
			}
		}
	}
	return out, nil
}

func (h *scriptHost) ListTools(ctx context.Context, query string) ([]script.ToolInfo, error) {
	if h.palette == nil {
		return nil, nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	palette := tools.ScopeToolsForDesktop(ctx, h.palette(ctx))
	out := make([]script.ToolInfo, 0, len(palette))
	for _, tool := range palette {
		info := tool.Info()
		if info.Name == ScriptToolName {
			continue
		}
		summary := tools.ToolHint(info.Name, info.Description)
		if summary == "" {
			if firstLine, _, _ := strings.Cut(info.Description, "\n"); firstLine != "" {
				summary = strings.TrimSpace(firstLine)
			}
		}
		if q != "" && !strings.Contains(strings.ToLower(info.Name), q) && !strings.Contains(strings.ToLower(summary), q) {
			continue
		}
		out = append(out, script.ToolInfo{
			Name:     info.Name,
			Summary:  summary,
			Required: slices.Clone(info.Required),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	if len(out) > 40 {
		out = out[:40]
	}
	return out, nil
}

// scriptTool lets a model write one program instead of many tool calls or
// sub-agents (ATLAS Code Mode). Each call_tool() runs against the live
// authorized palette with full permissions/hooks/security gates, and agent()
// runs an ordinary sub-agent.
func (c *coordinator) scriptTool(ctx context.Context, palette func(context.Context) []fantasy.AgentTool) (fantasy.AgentTool, error) {
	agentCfg, ok := c.cfg.Config().Agents[config.AgentTask]
	if !ok {
		return nil, errors.New("task agent not configured")
	}
	taskPromptTemplate, err := taskPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}
	opts := c.cfg.Config().Options
	if opts == nil {
		opts = &config.Options{}
	}
	discovered := subagents.Discover(opts.SubagentsPaths)
	subagentInstances := csync.NewMap[string, SessionAgent]()
	limiter := c.sharedSubagentLimiter(opts.MaxConcurrentSubAgents)

	// The default agent is built on first use, not when the tool is
	// assembled: most scripts name specialists and never need it.
	var built SessionAgent
	var buildErr error
	var built1 atomic.Bool
	defaultAgent := func(ctx context.Context) (SessionAgent, error) {
		if built1.CompareAndSwap(false, true) {
			built, buildErr = c.buildAgent(ctx, taskPromptTemplate, agentCfg, true)
		}
		return built, buildErr
	}

	return fantasy.NewAgentTool(
		ScriptToolName,
		scriptToolDescription+describeConfiguredSubagents(discovered),
		func(ctx context.Context, params ScriptParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if strings.TrimSpace(params.Code) == "" {
				return fantasy.NewTextErrorResponse("code is required"), nil
			}
			sessionID := tools.GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, errors.New("session id missing from context")
			}
			agentMessageID := tools.GetMessageFromContext(ctx)
			if agentMessageID == "" {
				return fantasy.ToolResponse{}, errors.New("agent message id missing from context")
			}
			host := &scriptHost{
				c: c, agentCfg: agentCfg, discovered: discovered, subagentInstances: subagentInstances,
				limiter: limiter, defaultAgent: defaultAgent, palette: palette,
				sessionID: sessionID, agentMessageID: agentMessageID, callID: call.ID,
			}
			limits := script.Limits{
				MaxAgents:    min(params.MaxAgents, maxScriptAgents),
				MaxToolCalls: min(params.MaxToolCalls, maxScriptToolCalls),
			}
			if params.TimeoutSeconds > 0 {
				limits.Timeout = time.Duration(params.TimeoutSeconds) * time.Second
			}
			res, err := script.Run(ctx, params.Code, host, limits)
			meta := ScriptResponseMetadata{
				Agents:            res.Agents,
				ToolCalls:         res.ToolCalls,
				IntermediateBytes: res.IntermediateBytes,
			}
			if err != nil {
				if ctx.Err() != nil {
					return fantasy.ToolResponse{}, ctx.Err()
				}
				return fantasy.WithResponseMetadata(fantasy.NewTextErrorResponse(scriptFailure(err, res)), meta), nil
			}
			return fantasy.WithResponseMetadata(fantasy.NewTextResponse(scriptReport(res)), meta), nil
		},
	), nil
}

// scriptReport is the answer a model reads: the result first, then how it was
// reached.
func scriptReport(res script.Result) string {
	var b strings.Builder
	b.WriteString(res.Value)
	if res.Log != "" {
		b.WriteString("\n\n--- script log ---\n" + res.Log)
	}
	if res.ToolCalls > 0 {
		fmt.Fprintf(&b, "\n\n[%d agent(s), %d tool call(s) ran inside sandbox; %d bytes filtered locally]", res.Agents, res.ToolCalls, res.IntermediateBytes)
	} else {
		fmt.Fprintf(&b, "\n\n[%d agent(s) ran]", res.Agents)
	}
	return b.String()
}

func scriptFailure(err error, res script.Result) string {
	var b strings.Builder
	b.WriteString("The script failed: " + err.Error())
	if errors.Is(err, script.ErrBudget) {
		b.WriteString("\nRaise max_agents, max_tool_calls, or timeout_seconds, or split the work.")
	}
	if res.Log != "" {
		b.WriteString("\n\n--- script log ---\n" + res.Log)
	}
	if res.ToolCalls > 0 {
		fmt.Fprintf(&b, "\n\n[%d agent(s), %d tool call(s) ran before it stopped; their work is not lost]", res.Agents, res.ToolCalls)
	} else {
		fmt.Fprintf(&b, "\n\n[%d agent(s) ran before it stopped; their work is not lost]", res.Agents)
	}
	return b.String()
}
