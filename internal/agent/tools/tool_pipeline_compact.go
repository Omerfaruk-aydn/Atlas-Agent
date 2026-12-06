package tools

import (
	"maps"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// The browser request type is the browser tool's own argument set, about 60
// fields. Generated from Go types, tool_pipeline carried it four times: as
// the target and the verify condition of a browser workflow step, and again
// for the steps of a saved flow, 12.6 KB of its 23.7 KB browser-scoped
// schema. The browser tool, which every request with the pipeline also
// lists, already documents each of those fields.
//
// compactPipeline advertises the pipeline with that type written out once.
// The workflow target keeps every field with its type, and leaves the field
// descriptions to the browser tool's advanced parameter; verify and a flow's
// steps point back to it. Only the advertised schema changes: calls are
// still checked against the complete contract, so a wrong type is refused
// with the same field-named error as before.
type compactPipeline struct {
	fantasy.AgentTool
	parameters func() map[string]any
}

func newCompactPipeline(tool fantasy.AgentTool) fantasy.AgentTool {
	return compactPipeline{
		AgentTool:  tool,
		parameters: sync.OnceValue(func() map[string]any { return compactPipelineParameters(tool.Info().Parameters) }),
	}
}

func (p compactPipeline) Info() fantasy.ToolInfo {
	info := p.AgentTool.Info()
	info.Parameters = p.parameters()
	return info
}

// pipelineTargetNote replaces the descriptions of the workflow target's
// fields.
const pipelineTargetNote = "Arguments of this browser action: the fields of the browser tool's advanced parameter, with the same names, types and meanings (read them there); ref, text, url, key and the other top-level step fields stay on the step."

// pipelineVerifyNote describes the verify condition, which takes the same
// fields as the target.
const pipelineVerifyNote = "Optional DOM postcondition with the same fields as target, usually condition with selector, text or expected; failure stops later steps without replaying the action."

// pipelineFlowStepNote describes a saved flow's steps, which are workflow
// steps.
const pipelineFlowStepNote = "One browser.steps[] item, the same fields; string values may use {{input}} placeholders."

// rawStepSharedControls are the control fields a raw step shares with a
// browser workflow step. Their rules are the same, so the raw step points to
// the workflow step's descriptions instead of repeating them; bindings,
// items_from, require_passed and observation_from keep their own, which name
// computer paths the workflow step does not have.
var rawStepSharedControls = []string{"when", "if_failed", "on_error", "retry_on"}

// pipelineRawControlNote describes a raw step's shared control field.
const pipelineRawControlNote = "Same rules as this field on a browser.steps[] item."

func compactPipelineParameters(params map[string]any) map[string]any {
	out := maps.Clone(params)
	if step, ok := schemaPath(out, "browser", "steps"); ok {
		props := cloneProperties(step)
		if target, ok := props["target"].(map[string]any); ok {
			props["target"] = withoutFieldDescriptions(target, pipelineTargetNote)
		}
		if _, ok := props["verify"]; ok {
			props["verify"] = map[string]any{"type": "object", "description": pipelineVerifyNote}
		}
		step["properties"] = props
	}
	if step, ok := schemaPath(out, "", "steps"); ok {
		props := cloneProperties(step)
		for _, name := range rawStepSharedControls {
			if field, ok := props[name].(map[string]any); ok {
				props[name] = withoutFieldDescriptions(field, pipelineRawControlNote)
			}
		}
		step["properties"] = props
	}
	if step, ok := schemaPath(out, "flow", "steps"); ok {
		compact := compactFlowStep(step)
		clear(step)
		maps.Copy(step, compact)
	}
	return out
}

// compactFlowStep is the advertised item schema of a saved flow's steps: a
// note pointing to browser.steps[], plus the fields the step requires, so
// every name in its required list is defined. Strict providers (Gemini)
// reject a schema whose required list names an undefined property.
func compactFlowStep(step map[string]any) map[string]any {
	out := map[string]any{"type": "object", "description": pipelineFlowStepNote}
	props, _ := step["properties"].(map[string]any)
	var required []string
	switch names := step["required"].(type) {
	case []string:
		required = names
	case []any:
		for _, name := range names {
			if s, ok := name.(string); ok {
				required = append(required, s)
			}
		}
	}
	kept := map[string]any{}
	var keptNames []string
	for _, name := range required {
		if field, ok := props[name]; ok {
			kept[name] = stripDescriptions(field)
			keptNames = append(keptNames, name)
		}
	}
	if len(keptNames) > 0 {
		out["properties"] = kept
		out["required"] = keptNames
	}
	return out
}

// schemaPath clones the objects along params[top].properties[array].items
// and returns that item schema, so the caller can change it without touching
// the tool's own parameters. An empty top names params[array] itself.
func schemaPath(params map[string]any, top, array string) (map[string]any, bool) {
	props := params
	if top != "" {
		root, ok := params[top].(map[string]any)
		if !ok {
			return nil, false
		}
		root = maps.Clone(root)
		params[top] = root
		props = cloneProperties(root)
		root["properties"] = props
	}
	list, ok := props[array].(map[string]any)
	if !ok {
		return nil, false
	}
	list = maps.Clone(list)
	props[array] = list
	item, ok := list["items"].(map[string]any)
	if !ok {
		return nil, false
	}
	item = maps.Clone(item)
	list["items"] = item
	return item, true
}

func cloneProperties(node map[string]any) map[string]any {
	props, _ := node["properties"].(map[string]any)
	return maps.Clone(props)
}

// withoutFieldDescriptions returns node with note as its description and no
// description on any field below it.
func withoutFieldDescriptions(node map[string]any, note string) map[string]any {
	out := stripDescriptions(node).(map[string]any)
	out["description"] = note
	return out
}

func stripDescriptions(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, child := range v {
			if key == "description" {
				continue
			}
			if key == "properties" {
				props, _ := child.(map[string]any)
				stripped := make(map[string]any, len(props))
				for name, prop := range props {
					stripped[name] = stripDescriptions(prop)
				}
				out[key] = stripped
				continue
			}
			out[key] = stripDescriptions(child)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = stripDescriptions(child)
		}
		return out
	}
	return value
}
