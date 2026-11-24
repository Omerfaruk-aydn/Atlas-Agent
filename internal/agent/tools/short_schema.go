package tools

import (
	"context"
	"fmt"
	"slices"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// A tool list that changes in the middle of a turn costs the whole prompt
// cache: providers cache the request as one prefix that starts with the
// tool definitions, so a schema loaded by tool_search makes every later
// part of the request, the history included, uncached again. Measured on
// Grok, twelve such loads in one turn re-sent about 1.7M tokens. With a
// stable tool list every allowed tool is advertised from the first step:
// tools not yet loaded are listed by name and required arguments, and
// tool_search returns their full instructions as an ordinary result instead
// of changing the list.

// ShortSchemaTool advertises tool by name, the names of its required
// arguments, and a pointer to tool_search. A per-tool schema, even without its
// descriptions, made the stable list about 130 KB for 100 tools; all
// argument names still added about 30 KB, required names alone keep each
// entry small. Input is still checked against the complete
// definition before the tool runs, and a refusal says where the schema is.
func ShortSchemaTool(tool fantasy.AgentTool) fantasy.AgentTool {
	return shortSchemaTool{tool}
}

// shortSchemaDescription describes a listed tool that has no hint of its
// own.
const shortSchemaDescription = "Schema not listed: call tool_search with this name first."

type shortSchemaTool struct {
	fantasy.AgentTool
}

func (t shortSchemaTool) Info() fantasy.ToolInfo {
	info := t.AgentTool.Info()
	// The description is the tool's one-line hint, so the list says what each
	// tool is for and the capability index only groups the names; the index
	// says once that a listed tool's arguments come from tool_search. The
	// same sentence on 88 tools cost about 5 KB, and the hints repeated in
	// the index about 3 KB more.
	description := ToolHint(info.Name, info.Description)
	if description == "" {
		description = shortSchemaDescription
	}
	// Required stays empty: Run checks the complete definition and its
	// refusal points to tool_search, which the generic check would not.
	return fantasy.ToolInfo{
		Name:        info.Name,
		Description: description,
		Parameters:  requiredArguments(info),
		Required:    []string{},
		Parallel:    info.Parallel,
	}
}

// requiredArguments lists the arguments a call cannot do without, by name
// only. A tool listed with no properties at all is taken as one that takes
// none: Grok called such a fetch with {} five times in a row, even after
// tool_search had returned its schema. Optional arguments, types, nested
// schemas and descriptions stay in tool_search, which keeps the list small.
func requiredArguments(info fantasy.ToolInfo) map[string]any {
	out := make(map[string]any, len(info.Required))
	for _, name := range info.Required {
		if _, ok := info.Parameters[name]; ok {
			out[name] = map[string]any{}
		}
	}
	return out
}

func (t shortSchemaTool) Run(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	if err := fantasy.ValidateToolInput(t.AgentTool.Info(), call.Input); err != nil {
		name := t.AgentTool.Info().Name
		return fantasy.NewTextErrorResponse(fmt.Sprintf("%s was NOT run: %v. Its arguments are not in your tool list; read them with tool_search {\"names\":[%q]} and call it again.", name, err, name)), nil
	}
	return t.AgentTool.Run(ctx, call)
}

// Unwrap returns the advertised tool.
func (t shortSchemaTool) Unwrap() fantasy.AgentTool { return t.AgentTool }

type fullSchemasKey struct{}

// WithFullSchemas records, for one step, which tools the request advertises
// with their full schemas while the tool list is kept stable. tool_search
// then returns the complete instructions of any other tool it loads.
func WithFullSchemas(ctx context.Context, names []string) context.Context {
	return context.WithValue(ctx, fullSchemasKey{}, slices.Clone(names))
}

// fullSchemas returns the names recorded by WithFullSchemas and whether the
// tool list is stable in this step.
func fullSchemas(ctx context.Context) ([]string, bool) {
	names, ok := ctx.Value(fullSchemasKey{}).([]string)
	return names, ok
}
