package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDefinedRequiredDropsUndefinedNamesAtEveryLevel(t *testing.T) {
	t.Parallel()
	input := map[string]any{
		"type":     "object",
		"required": []string{"flow", "ghost"},
		"properties": map[string]any{
			"flow": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"steps": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":        "object",
							"description": "One step.",
							"required":    []any{"id", "action"},
						},
					},
				},
			},
			"pick": map[string]any{
				"anyOf": []any{
					map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}, "required": []any{"a", "b"}},
				},
			},
		},
	}
	out := definedRequired(input)

	require.Equal(t, []any{"flow"}, out["required"])
	props := out["properties"].(map[string]any)
	item := props["flow"].(map[string]any)["properties"].(map[string]any)["steps"].(map[string]any)["items"].(map[string]any)
	require.NotContains(t, item, "required", "an item with no properties keeps no required list")
	require.Equal(t, "One step.", item["description"])
	branch := props["pick"].(map[string]any)["anyOf"].([]any)[0].(map[string]any)
	require.Equal(t, []any{"a"}, branch["required"])

	// The caller's schema is untouched.
	require.Equal(t, []string{"flow", "ghost"}, input["required"])
	original := input["properties"].(map[string]any)["flow"].(map[string]any)["properties"].(map[string]any)["steps"].(map[string]any)["items"].(map[string]any)
	require.Equal(t, []any{"id", "action"}, original["required"])
}

func TestDefinedRequiredKeepsValidSchemasEqual(t *testing.T) {
	t.Parallel()
	input := map[string]any{
		"type":       "object",
		"properties": map[string]any{"value": map[string]any{"type": "string"}},
		"required":   []any{"value"},
	}
	require.Equal(t, input, definedRequired(input))
	require.Nil(t, definedRequired(nil))
}
