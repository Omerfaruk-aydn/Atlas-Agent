package secops

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// RenderJSON returns the indented JSON report for one run.
func RenderJSON(run Run) ([]byte, error) {
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding security report: %w", err)
	}
	return data, nil
}

// RenderMarkdown renders a human-readable report with findings and evidence.
func RenderMarkdown(run Run) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Security run %s\n\n", run.ID)
	fmt.Fprintf(&b, "- **Adapter:** %s\n", run.Adapter)
	fmt.Fprintf(&b, "- **Target:** %s\n", run.Target)
	fmt.Fprintf(&b, "- **Status:** %s\n", run.Status)
	fmt.Fprintf(&b, "- **Active:** %t\n", run.Active)
	if !run.StartedAt.IsZero() {
		fmt.Fprintf(&b, "- **Started:** %s\n", run.StartedAt.UTC().Format(time.RFC3339))
	}
	if run.DurationMS > 0 {
		fmt.Fprintf(&b, "- **Duration:** %dms\n", run.DurationMS)
	}
	if run.Summary != "" {
		fmt.Fprintf(&b, "- **Summary:** %s\n", run.Summary)
	}
	if run.Error != "" {
		fmt.Fprintf(&b, "- **Error:** %s\n", run.Error)
	}
	fmt.Fprintf(&b, "\n## Findings (%d)\n\n", len(run.Findings))
	if len(run.Findings) == 0 {
		b.WriteString("No findings were recorded.\n")
	}

	evidence := make(map[string]Evidence, len(run.Evidence))
	for _, ev := range run.Evidence {
		evidence[ev.ID] = ev
	}
	for _, f := range run.Findings {
		fmt.Fprintf(&b, "### [%s] %s\n\n", strings.ToUpper(string(f.Severity)), f.Title)
		fmt.Fprintf(&b, "- **Status:** %s\n", f.Status)
		if f.Template != "" {
			fmt.Fprintf(&b, "- **Template:** `%s`\n", f.Template)
		}
		fmt.Fprintf(&b, "- **Target:** %s\n", f.MatchedAtOrTarget())
		if len(f.CWE) > 0 {
			fmt.Fprintf(&b, "- **CWE:** %s\n", strings.Join(f.CWE, ", "))
		}
		if len(f.CVE) > 0 {
			fmt.Fprintf(&b, "- **CVE:** %s\n", strings.Join(f.CVE, ", "))
		}
		if f.Description != "" {
			fmt.Fprintf(&b, "\n%s\n", f.Description)
		}
		if f.Remediation != "" {
			fmt.Fprintf(&b, "\n**Remediation:** %s\n", f.Remediation)
		}
		if len(f.References) > 0 {
			b.WriteString("\n**References:**\n")
			for _, ref := range f.References {
				fmt.Fprintf(&b, "- %s\n", ref)
			}
		}
		for _, id := range f.EvidenceIDs {
			if ev, ok := evidence[id]; ok {
				fmt.Fprintf(&b, "\n<details><summary>Evidence %s: %s</summary>\n\n```\n%s\n```\n\n</details>\n", ev.ID, ev.Summary, ev.Excerpt)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// MatchedAtOrTarget returns the most specific location available.
func (f Finding) MatchedAtOrTarget() string {
	if strings.TrimSpace(f.MatchedAt) != "" {
		return f.MatchedAt
	}
	return f.Target
}

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool        sarifTool         `json:"tool"`
	Invocations []sarifInvocation `json:"invocations,omitempty"`
	Results     []sarifResult     `json:"results"`
	Properties  map[string]any    `json:"properties,omitempty"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID               string         `json:"id"`
	Name             string         `json:"name,omitempty"`
	ShortDescription sarifMessage   `json:"shortDescription"`
	FullDescription  *sarifMessage  `json:"fullDescription,omitempty"`
	HelpURI          string         `json:"helpUri,omitempty"`
	DefaultConfig    map[string]any `json:"defaultConfiguration,omitempty"`
	Properties       map[string]any `json:"properties,omitempty"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifInvocation struct {
	ExecutionSuccessful bool   `json:"executionSuccessful"`
	StartTimeUtc        string `json:"startTimeUtc,omitempty"`
	EndTimeUtc          string `json:"endTimeUtc,omitempty"`
	CommandLine         string `json:"commandLine,omitempty"`
}

type sarifResult struct {
	RuleID     string          `json:"ruleId"`
	Level      string          `json:"level"`
	Message    sarifMessage    `json:"message"`
	Locations  []sarifLocation `json:"locations,omitempty"`
	Properties map[string]any  `json:"properties,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

// RenderSARIF renders the run as SARIF 2.1.0 for CI and code scanning. Every
// finding becomes its own rule so consumers see a stable identity, message,
// severity level and location.
func RenderSARIF(run Run) ([]byte, error) {
	rules := make([]sarifRule, 0, len(run.Findings))
	results := make([]sarifResult, 0, len(run.Findings))
	for i, f := range run.Findings {
		ruleID := fmt.Sprintf("AS-%s", ShortHash(f.Tool+"|"+f.TemplateOrTitle()+"|"+f.Title, 10))
		// Disambiguate identical rule identities without losing stability.
		if i > 0 {
			ruleID = fmt.Sprintf("%s-%d", ruleID, i)
		}
		level := sarifLevel(f.Severity)
		tags := append([]string{"security", "atlas", f.Tool}, f.Tags...)
		tags = append(tags, "status:"+string(f.Status))
		rule := sarifRule{
			ID:               ruleID,
			Name:             f.Title,
			ShortDescription: sarifMessage{Text: f.Title},
			DefaultConfig:    map[string]any{"level": level},
			Properties: map[string]any{
				"severity": string(f.Severity),
				"tool":     f.Tool,
				"tags":     uniqueStrings(tags),
			},
		}
		if f.Description != "" {
			rule.FullDescription = &sarifMessage{Text: f.Description}
		}
		if len(f.References) > 0 {
			rule.HelpURI = f.References[0]
		}
		if len(f.CWE) > 0 || len(f.CVE) > 0 {
			if rule.Properties == nil {
				rule.Properties = map[string]any{}
			}
			if len(f.CWE) > 0 {
				rule.Properties["cwe"] = f.CWE
			}
			if len(f.CVE) > 0 {
				rule.Properties["cve"] = f.CVE
			}
		}
		rules = append(rules, rule)
		message := f.Description
		if message == "" {
			message = f.Title
		}
		result := sarifResult{
			RuleID:  ruleID,
			Level:   level,
			Message: sarifMessage{Text: message},
			Properties: map[string]any{
				"severity":     string(f.Severity),
				"status":       string(f.Status),
				"tool":         f.Tool,
				"template":     f.Template,
				"evidence_ids": f.EvidenceIDs,
			},
		}
		if location := strings.TrimSpace(f.MatchedAtOrTarget()); location != "" {
			result.Locations = []sarifLocation{{
				PhysicalLocation: sarifPhysicalLocation{
					ArtifactLocation: sarifArtifactLocation{URI: location},
				},
			}}
		}
		results = append(results, result)
	}
	invocation := sarifInvocation{ExecutionSuccessful: run.Status == RunCompleted}
	if !run.StartedAt.IsZero() {
		invocation.StartTimeUtc = run.StartedAt.UTC().Format(time.RFC3339)
	}
	if !run.FinishedAt.IsZero() {
		invocation.EndTimeUtc = run.FinishedAt.UTC().Format(time.RFC3339)
	}
	if len(run.Command) > 0 {
		invocation.CommandLine = strings.Join(run.Command, " ")
	}
	log := sarifLog{
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Version: "2.1.0",
		Runs: []sarifRun{{
			Tool: sarifTool{Driver: sarifDriver{
				Name:           "Atlas Security",
				Version:        "1.0.0",
				InformationURI: "https://github.com/Omerfaruk-aydn/Atlas-Agent",
				Rules:          rules,
			}},
			Invocations: []sarifInvocation{invocation},
			Results:     results,
			Properties: map[string]any{
				"run_id":  run.ID,
				"adapter": run.Adapter,
				"target":  run.Target,
				"active":  run.Active,
				"status":  run.Status,
			},
		}},
	}
	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding SARIF report: %w", err)
	}
	return data, nil
}

func sarifLevel(severity Severity) string {
	switch severity {
	case SeverityCritical, SeverityHigh:
		return "error"
	case SeverityMedium:
		return "warning"
	default:
		return "note"
	}
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
