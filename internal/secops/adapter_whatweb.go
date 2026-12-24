package secops

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type whatwebAdapter struct{}

func (whatwebAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "whatweb",
		Name:        "WhatWeb",
		Description: "Web technology fingerprinting: server, framework, CMS, JavaScript libraries and versions as informational asset findings.",
		Category:    "web",
		Binary:      "whatweb",
		InstallHint: "Install WhatWeb from https://github.com/urbanadventurer/WhatWeb (Ruby gem or distribution package).",
		Active:      true,
	}
}

func (whatwebAdapter) BuildArgs(req Request, _ string) ([]string, error) {
	target := strings.TrimSpace(req.Target)
	if !strings.Contains(target, "://") {
		target = "https://" + target
	}
	return []string{"--color=never", "--no-errors", "--log-json=-", "--user-agent=Atlas-SecOps/1.0", target}, nil
}

type whatwebResult struct {
	Target     string         `json:"target"`
	HTTPStatus int            `json:"http_status"`
	Plugins    map[string]any `json:"plugins"`
}

func (whatwebAdapter) Parse(_ context.Context, req Request, _ string, stdout, stderr []byte) (Result, error) {
	trimmed := strings.TrimSpace(string(stdout))
	if trimmed == "" {
		if len(strings.TrimSpace(string(stderr))) > 0 {
			return Result{}, fmt.Errorf("whatweb produced no output: %s", truncateText(strings.TrimSpace(string(stderr)), 400))
		}
		return Result{}, nil
	}
	start := strings.Index(trimmed, "[")
	end := strings.LastIndex(trimmed, "]")
	if start < 0 || end < start {
		return Result{}, fmt.Errorf("whatweb output did not contain JSON")
	}
	var rows []whatwebResult
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &rows); err != nil {
		return Result{}, fmt.Errorf("parsing whatweb JSON: %w", err)
	}
	var result Result
	for i, row := range rows {
		if i >= MaxFindingsPerRun {
			break
		}
		target := strings.TrimSpace(row.Target)
		if target == "" {
			target = req.Target
		}
		names := make([]string, 0, len(row.Plugins))
		for name := range row.Plugins {
			names = append(names, name)
		}
		sort.Strings(names)
		details := make([]string, 0, len(names))
		tags := make([]string, 0, len(names)+2)
		tags = append(tags, "whatweb", "technology")
		pluginValues := map[string]any{}
		for _, name := range names {
			detail := name
			value := row.Plugins[name]
			pluginValues[name] = value
			if extra := whatwebPluginDetail(value); extra != "" {
				detail += " " + extra
			}
			details = append(details, detail)
			if tag := strings.ToLower(strings.TrimSpace(name)); tag != "" {
				tags = append(tags, tag)
			}
		}
		if len(details) == 0 {
			details = append(details, "No plugins matched")
		}
		description := "Detected technologies: " + strings.Join(details, ", ") + "."
		if row.HTTPStatus > 0 {
			description = fmt.Sprintf("HTTP %d. %s", row.HTTPStatus, description)
		}
		excerpt, _ := json.MarshalIndent(map[string]any{
			"target": target, "http_status": row.HTTPStatus, "plugins": pluginValues,
		}, "", "  ")
		ev := newEvidence("fingerprint", "whatweb", fmt.Sprintf("whatweb fingerprinted %s", target), string(excerpt))
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       "Technology fingerprint " + target,
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "asset",
			Tool:        "whatweb",
			Template:    "whatweb",
			Target:      req.Target,
			MatchedAt:   target,
			Description: description,
			Tags:        cleanTags(tags),
			EvidenceIDs: []string{ev.ID},
		})
	}
	return result, nil
}

func whatwebPluginDetail(value any) string {
	info, ok := value.(map[string]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, 2)
	for _, key := range []string{"version", "string", "account", "model", "modules"} {
		raw, ok := info[key]
		if !ok {
			continue
		}
		switch typed := raw.(type) {
		case string:
			if key == "version" && typed != "" {
				parts = append(parts, typed)
			}
		case []any:
			for _, item := range typed {
				if text, ok := item.(string); ok && text != "" && key == "version" {
					parts = append(parts, text)
					break
				}
			}
		}
		if len(parts) > 0 {
			break
		}
	}
	return strings.Join(parts, " ")
}
