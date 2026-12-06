package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skillcompiler"
)

const skillRepairSystemPrompt = `You repair a single drifted step in a deterministic compiled workflow during replay.
Inspect the recorded step intent, action, error, failed_selector or failed_desktop, URL, title, DOM excerpt, and screenshot (when provided).
Identify the updated target element or assertion in the current UI and return ONLY a single valid JSON object matching this schema:
{
  "selector": {
    "test_id": "",
    "role": "",
    "accessible_name": "",
    "aria_label": "",
    "id": "",
    "name": "",
    "text": "",
    "css": "",
    "tag": "",
    "input_type": "",
    "placeholder": ""
  },
  "desktop": {
    "application": "",
    "window_title": "",
    "automation_id": "",
    "role": "",
    "name": "",
    "element_path": ""
  },
  "assert_expected": "",
  "reason": "brief explanation of what changed"
}
Rules:
- Return JSON only, with no prose before or after.
- Omit "desktop" for browser steps, omit "selector" for desktop steps, and omit "assert_expected" unless repairing an assertion.
- Only use attributes and selectors actually observed in the DOM excerpt or screenshot.
- Prefer resilient attributes in order: test_id (data-testid), aria_label, id, name, role + accessible_name, visible text, and a specific css selector fallback.
- For test_id, return the raw attribute value (e.g. "submit-btn"), NOT a CSS bracket expression.`

type llmSkillRepairAgent struct {
	resolveModel func(ctx context.Context) (Model, error)
}

// newSkillRepairAgent constructs a RepairAgent backed by an Atlas LLM model.
func newSkillRepairAgent(resolveModel func(ctx context.Context) (Model, error)) skillcompiler.RepairAgent {
	return &llmSkillRepairAgent{resolveModel: resolveModel}
}

// RepairStep asks the configured LLM to locate the updated selector, desktop
// target, or assertion value for a single failed workflow step.
func (a *llmSkillRepairAgent) RepairStep(ctx context.Context, drift skillcompiler.DriftContext) (skillcompiler.RepairResult, error) {
	if a == nil || a.resolveModel == nil {
		return skillcompiler.RepairResult{}, errors.New("skill repair agent model resolver is not configured")
	}
	model, err := a.resolveModel(ctx)
	if err != nil {
		return skillcompiler.RepairResult{}, fmt.Errorf("resolve repair model: %w", err)
	}
	if model.Model == nil {
		return skillcompiler.RepairResult{}, errors.New("repair model is unavailable")
	}

	payload, err := json.MarshalIndent(drift, "", "  ")
	if err != nil {
		return skillcompiler.RepairResult{}, fmt.Errorf("marshal drift context: %w", err)
	}

	userText := "Repair this failed workflow step using the current UI context below and return ONLY the JSON repair object:\n\n" + string(payload)
	var files []fantasy.FilePart
	if len(drift.ScreenshotPNG) > 0 && model.CatwalkCfg.SupportsImages {
		files = append(files, fantasy.FilePart{
			Filename:  "drift.png",
			Data:      drift.ScreenshotPNG,
			MediaType: "image/png",
		})
	}

	var maxTokens *int64
	if model.CatwalkCfg.DefaultMaxTokens > 0 {
		t := model.CatwalkCfg.DefaultMaxTokens
		maxTokens = &t
	}
	resp, err := model.Model.Generate(ctx, fantasy.Call{
		Prompt: fantasy.Prompt{
			fantasy.NewSystemMessage(skillRepairSystemPrompt),
			fantasy.NewUserMessage(userText, files...),
		},
		MaxOutputTokens: maxTokens,
	})
	if err != nil {
		return skillcompiler.RepairResult{}, fmt.Errorf("generate step repair: %w", err)
	}
	if resp == nil {
		return skillcompiler.RepairResult{}, errors.New("repair model returned empty response")
	}

	result, err := parseRepairResultJSON(joinResponseText(resp.Content))
	if err != nil {
		return skillcompiler.RepairResult{}, err
	}
	if (result.Selector == nil || result.Selector.IsEmpty()) &&
		(result.Desktop == nil || result.Desktop.IsEmpty()) &&
		strings.TrimSpace(result.AssertExpected) == "" {
		return skillcompiler.RepairResult{}, errors.New("repair model returned empty repair result")
	}
	return result, nil
}

func joinResponseText(content fantasy.ResponseContent) string {
	var b strings.Builder
	for _, c := range content {
		if c.GetType() == fantasy.ContentTypeText {
			if tc, ok := fantasy.AsContentType[fantasy.TextContent](c); ok {
				b.WriteString(tc.Text)
			}
		}
	}
	return b.String()
}

func parseRepairResultJSON(raw string) (skillcompiler.RepairResult, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return skillcompiler.RepairResult{}, errors.New("repair model returned empty text")
	}
	var res skillcompiler.RepairResult
	if err := json.Unmarshal([]byte(trimmed), &res); err == nil {
		return res, nil
	}
	// Strip markdown code fence if present anywhere in the response.
	if fence := strings.Index(trimmed, "```"); fence >= 0 {
		rest := trimmed[fence+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			candidate := strings.TrimSpace(rest[:end])
			if err := json.Unmarshal([]byte(candidate), &res); err == nil {
				return res, nil
			}
		}
	}
	// Scan balanced JSON objects in case prose surrounds the object.
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != '{' {
			continue
		}
		depth := 0
		inString := false
		escaped := false
	inner:
		for j := i; j < len(trimmed); j++ {
			ch := trimmed[j]
			if inString {
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == '"' {
					inString = false
				}
				continue
			}
			switch ch {
			case '"':
				inString = true
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					if err := json.Unmarshal([]byte(trimmed[i:j+1]), &res); err == nil {
						return res, nil
					}
					i = j
					break inner
				}
			}
		}
	}
	preview := trimmed
	if len(preview) > 240 {
		preview = preview[:240] + "..."
	}
	return skillcompiler.RepairResult{}, fmt.Errorf("failed to parse repair JSON from model output: %q", preview)
}
