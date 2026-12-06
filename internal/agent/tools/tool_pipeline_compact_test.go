package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func nopPipeline() fantasy.AgentTool {
	return NewToolPipeline(func(context.Context, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.ToolResponse{}, nil
	})
}

func stepProperties(t *testing.T, params map[string]any, top string) map[string]any {
	t.Helper()
	root := params[top].(map[string]any)
	steps := root["properties"].(map[string]any)["steps"].(map[string]any)
	return steps["items"].(map[string]any)
}

// The browser request is written out once: the workflow target keeps every
// field and its type, verify and a flow's steps refer back to it.
func TestPipelineSchemaWritesTheBrowserRequestOnce(t *testing.T) {
	t.Parallel()
	info := nopPipeline().Info()

	step := stepProperties(t, info.Parameters, "browser")["properties"].(map[string]any)
	target := step["target"].(map[string]any)
	fields := target["properties"].(map[string]any)
	require.Equal(t, map[string]any{"type": "string"}, fields["selector"], "a target field keeps its type")
	require.Contains(t, fields, "within")
	data, err := json.Marshal(fields)
	require.NoError(t, err)
	require.NotContains(t, string(data), `"description"`, "field descriptions live in the browser tool")
	require.Contains(t, target["description"], "browser tool's advanced parameter")

	verify := step["verify"].(map[string]any)
	require.NotContains(t, verify, "properties")
	require.Contains(t, verify["description"], "same fields as target")

	flowStep := stepProperties(t, info.Parameters, "flow")
	require.Contains(t, flowStep["description"], "browser.steps[] item")
	require.ElementsMatch(t, []string{"id", "action"}, flowStep["required"], "a flow step keeps its required list")
	flowFields := flowStep["properties"].(map[string]any)
	require.Len(t, flowFields, 2, "a flow step writes out only the fields it requires")
	require.Equal(t, map[string]any{"type": "string"}, flowFields["id"])

	raw := info.Parameters["steps"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	when := raw["when"].(map[string]any)
	require.Contains(t, when["description"], "browser.steps[] item")
	data, err = json.Marshal(when["properties"])
	require.NoError(t, err)
	require.NotContains(t, string(data), `"description"`, "a raw step's condition fields are described on the workflow step")
	require.Contains(t, raw["items_from"].(map[string]any)["description"], "transform", "fields only a raw step has keep their description")

	// The pipeline's own schema is not changed by advertising it.
	again := stepProperties(t, nopPipeline().Info().Parameters, "browser")["properties"].(map[string]any)
	require.Equal(t, step, again)
}

// A target or verify condition with a field the browser request does not
// have is refused by name before anything runs, for both the full and the
// browser-scoped pipeline: the request type checks its own fields when it is
// decoded, so writing it out once changes nothing the runtime accepts.
func TestCompactPipelineStillRefusesUnknownRequestFields(t *testing.T) {
	t.Parallel()
	calls := map[string]string{
		"target": `{"browser":{"steps":[{"id":"a","action":"click","target":{"css":"#go"}}]}}`,
		"verify": `{"browser":{"steps":[{"id":"a","action":"click","ref":"e1","verify":{"css":"#done"}}]}}`,
	}
	for _, tool := range []fantasy.AgentTool{nopPipeline(), ScopePipelineForBrowser([]fantasy.AgentTool{nopPipeline()})[0]} {
		for name, input := range calls {
			resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "c", Name: ToolPipelineName, Input: input})
			require.NoError(t, err)
			require.True(t, resp.IsError, name)
			require.Contains(t, resp.Content, "css", name)
		}
	}
}

// A pipeline listed short keeps its short description: wrapping it in the
// browser scope would bring the whole browser description back.
func TestShortPipelineIsNotScopedForBrowser(t *testing.T) {
	t.Parallel()
	short := ShortSchemaTool(nopPipeline())
	out := ScopePipelineForBrowser([]fantasy.AgentTool{short})
	require.Equal(t, short.Info().Description, out[0].Info().Description)
	require.Less(t, len(out[0].Info().Description), 300)
}

// Every required list in the advertised schema names a property defined
// next to it: Gemini rejects a whole request otherwise.
func TestPipelineSchemaRequiresOnlyDefinedProperties(t *testing.T) {
	t.Parallel()
	for _, params := range []map[string]any{nopPipeline().Info().Parameters} {
		root := map[string]any{"type": "object", "properties": params}
		require.Empty(t, undefinedRequired("", root))
	}
}

func undefinedRequired(path string, node any) []string {
	m, ok := node.(map[string]any)
	if !ok {
		if list, ok := node.([]any); ok {
			var out []string
			for i, child := range list {
				out = append(out, undefinedRequired(fmt.Sprintf("%s[%d]", path, i), child)...)
			}
			return out
		}
		return nil
	}
	var out []string
	props, _ := m["properties"].(map[string]any)
	var names []string
	switch v := m["required"].(type) {
	case []string:
		names = v
	case []any:
		for _, name := range v {
			names = append(names, name.(string))
		}
	}
	for _, name := range names {
		if _, ok := props[name]; !ok {
			out = append(out, path+".required."+name)
		}
	}
	for name, child := range props {
		out = append(out, undefinedRequired(path+"."+name, child)...)
	}
	for _, key := range []string{"items", "anyOf", "oneOf", "allOf"} {
		if child, ok := m[key]; ok {
			out = append(out, undefinedRequired(path+"."+key, child)...)
		}
	}
	return out
}
