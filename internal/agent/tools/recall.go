package tools

import (
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
)

//go:embed recall.md
var recallDescription string

// RecallToolName is the tool that returns an earlier call's stored output.
const RecallToolName = "recall"

const (
	// recallDefaultLines and recallMaxLines bound one page of text.
	recallDefaultLines = 400
	recallMaxLines     = 2000
)

type RecallParams struct {
	CallID string `json:"call_id" description:"The call_id of the earlier tool call, as listed in a condensed record or masked marker."`
	Offset int    `json:"offset,omitempty" description:"First line to return (0-based) for long text output."`
	Limit  int    `json:"limit,omitempty" description:"Lines to return. Defaults to 400, at most 2000."`
}

// NewRecallTool returns the stored output of an earlier tool call of the
// current session. The agent condenses or masks old output in the requests
// it sends to save context; the session store keeps every result whole, so
// nothing the model saw is lost for good.
func NewRecallTool(messages message.Service, currentSession func(context.Context) string) fantasy.AgentTool {
	return fantasy.NewParallelAgentTool(
		RecallToolName,
		recallDescription,
		func(ctx context.Context, params RecallParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			id := strings.TrimSpace(params.CallID)
			if id == "" {
				return fantasy.NewTextErrorResponse("call_id is required"), nil
			}
			msgs, err := messages.List(ctx, currentSession(ctx))
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("reading session: %w", err)
			}
			result, call, ok := findToolResult(msgs, id)
			if !ok {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("No stored result for call_id %q in this session. Use the exact id from the condensed record.", id)), nil
			}
			if result.Data != "" && strings.HasPrefix(result.MIMEType, "image/") {
				data, err := base64.StdEncoding.DecodeString(result.Data)
				if err != nil {
					return fantasy.NewTextErrorResponse("the stored image could not be decoded"), nil
				}
				response := fantasy.NewImageResponse(data, result.MIMEType)
				response.Content = recallHeader(call, result) + strings.TrimSpace(result.Content)
				return response, nil
			}
			page := recallPage(result.Content, params.Offset, params.Limit)
			text := recallHeader(call, result) + page
			if result.IsError {
				return fantasy.NewTextErrorResponse(text), nil
			}
			return fantasy.NewTextResponse(text), nil
		},
	)
}

func recallHeader(call message.ToolCall, result message.ToolResult) string {
	name := result.Name
	if name == "" {
		name = call.Name
	}
	return fmt.Sprintf("[Stored output of %s call %s, as returned then.]\n", name, result.ToolCallID)
}

// findToolResult returns the result stored for a call id and its call.
func findToolResult(msgs []message.Message, id string) (message.ToolResult, message.ToolCall, bool) {
	var call message.ToolCall
	for _, m := range msgs {
		for _, c := range m.ToolCalls() {
			if c.ID == id {
				call = c
			}
		}
		for _, r := range m.ToolResults() {
			if r.ToolCallID == id {
				return r, call, true
			}
		}
	}
	return message.ToolResult{}, call, false
}

// recallPage returns lines [offset, offset+limit) of text with a footer
// that says how to continue.
func recallPage(text string, offset, limit int) string {
	if limit <= 0 {
		limit = recallDefaultLines
	}
	limit = min(limit, recallMaxLines)
	offset = max(offset, 0)
	lines := strings.Split(text, "\n")
	if offset >= len(lines) {
		return fmt.Sprintf("(The output has %d lines; offset %d is past the end.)", len(lines), offset)
	}
	end := min(offset+limit, len(lines))
	page := strings.Join(lines[offset:end], "\n")
	if offset > 0 || end < len(lines) {
		page += fmt.Sprintf("\n[Lines %d-%d of %d.", offset, end-1, len(lines))
		if end < len(lines) {
			page += fmt.Sprintf(" Continue with offset %d.", end)
		}
		page += "]"
	}
	return page
}
