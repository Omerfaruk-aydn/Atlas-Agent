package antigravity

// definedRequired returns a copy of a tool's JSON schema in which every
// "required" list names only properties that schema node defines. The Gemini
// backend rejects the whole request ("property is not defined") when one
// tool lists a required property it does not describe, which a compacted or
// third-party (MCP) schema can do; Anthropic and OpenAI accept such a
// schema. The input is not modified.
func definedRequired(node map[string]any) map[string]any {
	if node == nil {
		return nil
	}
	out := make(map[string]any, len(node))
	for key, value := range node {
		out[key] = value
	}
	props, _ := node["properties"].(map[string]any)
	if props != nil {
		cleaned := make(map[string]any, len(props))
		for name, prop := range props {
			cleaned[name] = definedRequiredValue(prop)
		}
		out["properties"] = cleaned
	}
	if required, ok := requiredNames(node["required"]); ok {
		kept := make([]any, 0, len(required))
		for _, name := range required {
			if _, defined := props[name]; defined {
				kept = append(kept, name)
			}
		}
		if len(kept) == 0 {
			delete(out, "required")
		} else {
			out["required"] = kept
		}
	}
	for _, key := range []string{"items", "additionalProperties", "not"} {
		if child, ok := node[key]; ok {
			out[key] = definedRequiredValue(child)
		}
	}
	for _, key := range []string{"anyOf", "oneOf", "allOf", "prefixItems"} {
		if list, ok := node[key].([]any); ok {
			cleaned := make([]any, len(list))
			for i, child := range list {
				cleaned[i] = definedRequiredValue(child)
			}
			out[key] = cleaned
		}
	}
	return out
}

func definedRequiredValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return definedRequired(v)
	case []any:
		cleaned := make([]any, len(v))
		for i, child := range v {
			cleaned[i] = definedRequiredValue(child)
		}
		return cleaned
	default:
		return value
	}
}

// requiredNames reads a "required" list in either of the shapes a schema
// built in Go ([]string) or decoded from JSON ([]any) has.
func requiredNames(value any) ([]string, bool) {
	switch v := value.(type) {
	case []string:
		return v, true
	case []any:
		names := make([]string, 0, len(v))
		for _, item := range v {
			if name, ok := item.(string); ok {
				names = append(names, name)
			}
		}
		return names, true
	default:
		return nil, false
	}
}
