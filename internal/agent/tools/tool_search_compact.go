package tools

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/schema"
)

const (
	// megaToolCompactThreshold is the serialized instruction byte threshold
	// above which inline tool_search responses return an action directory
	// instead of dumping 20-50 KB schemas into conversation history.
	megaToolCompactThreshold = 10_000
	maxActionScopedDescBytes = 1800
)

var actionParamKeys = []string{"action", "operation", "mode", "command"}

var sharedCoreParamKeys = map[string]bool{
	"id": true, "session_id": true, "path": true, "file_path": true,
	"url": true, "target": true, "timeout": true, "wait": true,
}

func buildCompactToolInstructions(info fantasy.ToolInfo, action string, forceCompact bool, protocol func(string) string) (map[string]any, error) {
	fullEntry, err := toolInstructions(info, protocol)
	if err != nil {
		return nil, err
	}
	encodedFull, err := json.Marshal(fullEntry)
	if err != nil {
		return nil, err
	}

	actionKey, actions := extractToolActions(info)
	trimmedAction := strings.TrimSpace(action)

	if trimmedAction != "" {
		return buildActionScopedEntry(info, fullEntry, actionKey, actions, trimmedAction), nil
	}

	if forceCompact || len(encodedFull) > megaToolCompactThreshold {
		paramNames := slices.Sorted(maps.Keys(info.Parameters))
		entry := map[string]any{
			"summary":           toolSummary(info.Description),
			"required":          info.Required,
			"parameters":        paramNames,
			"full_schema_bytes": len(encodedFull),
			"schema_scope":      "compact_directory",
		}
		if len(actions) > 0 {
			entry["action_parameter"] = actionKey
			entry["actions"] = actions
			entry["hint"] = "Mega-tool schema summarized to save context. Call tool_search with {\"names\":[\"" + info.Name + "\"],\"action\":\"<action>\"} for one action's parameters, or {\"names\":[\"" + info.Name + "\"],\"detail\":\"schema\"} for the full schema."
		} else {
			entry["hint"] = "Large tool schema summarized to save context. Call tool_search with {\"names\":[\"" + info.Name + "\"],\"detail\":\"schema\"} if you need the full property schema."
		}
		return entry, nil
	}

	return fullEntry, nil
}

func buildActionScopedEntry(info fantasy.ToolInfo, fullEntry map[string]any, actionKey string, actions []string, action string) map[string]any {
	actionLower := strings.ToLower(action)
	scopedProps := map[string]any{}

	def, _ := fullEntry["input_schema"].(map[string]any)
	rawProps, _ := def["properties"].(map[string]any)
	for name, rawProp := range rawProps {
		if name == actionKey {
			scopedProps[name] = map[string]any{
				"type": "string",
				"enum": []string{action},
			}
			continue
		}
		if slices.Contains(info.Required, name) || sharedCoreParamKeys[name] {
			scopedProps[name] = rawProp
			continue
		}
		propBytes, _ := json.Marshal(rawProp)
		if strings.Contains(strings.ToLower(name), actionLower) || strings.Contains(strings.ToLower(string(propBytes)), actionLower) {
			scopedProps[name] = rawProp
		}
	}

	scopedSchema := map[string]any{
		"type":       "object",
		"properties": scopedProps,
		"required":   info.Required,
	}
	schema.Normalize(scopedSchema)

	entry := map[string]any{
		"description":   extractActionDescription(info.Description, action),
		"input_schema":  scopedSchema,
		"scoped_action": action,
		"schema_scope":  "action_scoped",
	}
	if len(actions) > 0 {
		entry["available_actions"] = actions
	}
	if proto, ok := fullEntry["protocol"].(string); ok && proto != "" {
		entry["protocol"] = proto
	}
	return entry
}

func extractToolActions(info fantasy.ToolInfo) (string, []string) {
	for _, key := range actionParamKeys {
		raw, ok := info.Parameters[key]
		if !ok {
			continue
		}
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		var actions []string
		switch ev := m["enum"].(type) {
		case []string:
			actions = append(actions, ev...)
		case []any:
			for _, item := range ev {
				if s, ok := item.(string); ok && s != "" {
					actions = append(actions, s)
				}
			}
		}
		if len(actions) > 0 {
			return key, actions
		}
	}
	return "", nil
}

func extractActionDescription(desc, action string) string {
	actionLower := strings.ToLower(action)
	paras := strings.Split(desc, "\n\n")
	var kept []string
	if len(paras) > 0 && strings.TrimSpace(paras[0]) != "" {
		kept = append(kept, strings.TrimSpace(paras[0]))
	}
	for _, p := range paras[1:] {
		if strings.Contains(strings.ToLower(p), actionLower) {
			kept = append(kept, strings.TrimSpace(p))
		}
	}
	if len(kept) == 1 {
		for _, line := range strings.Split(desc, "\n") {
			if strings.Contains(strings.ToLower(line), actionLower) {
				kept = append(kept, strings.TrimSpace(line))
			}
		}
	}
	joined := strings.Join(kept, "\n\n")
	if len(joined) > maxActionScopedDescBytes {
		return validUTF8Prefix(joined, maxActionScopedDescBytes) + "…"
	}
	return joined
}
