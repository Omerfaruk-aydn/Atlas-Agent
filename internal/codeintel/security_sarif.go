package codeintel

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

const sarifSchemaURL = "https://raw.githubusercontent.com/oasis-tcs/sarif-spec/main/sarif-2.1/schema/sarif-schema-2.1.0.json"

type sarifReport struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules,omitempty"`
}

type sarifRule struct {
	ID               string                 `json:"id"`
	Name             string                 `json:"name"`
	ShortDescription sarifMessage           `json:"shortDescription"`
	Help             *sarifMessage          `json:"help,omitempty"`
	Properties       map[string]interface{} `json:"properties,omitempty"`
}

type sarifResult struct {
	RuleID     string                 `json:"ruleId"`
	Level      string                 `json:"level"`
	Message    sarifMessage           `json:"message"`
	Locations  []sarifLocation        `json:"locations,omitempty"`
	Properties map[string]interface{} `json:"properties,omitempty"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           sarifRegion           `json:"region"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

// FormatSARIF converts a SecurityScanResult into SARIF 2.1.0 JSON suitable for
// GitHub Code Scanning, GitLab SAST, and IDE security viewers.
func FormatSARIF(res SecurityScanResult, root string) ([]byte, error) {
	rulesByID := make(map[string]sarifRule)
	results := make([]sarifResult, 0, len(res.Findings))

	for _, f := range res.Findings {
		ruleID := "atlas/" + f.Kind
		if _, exists := rulesByID[ruleID]; !exists {
			props := map[string]interface{}{}
			var tags []string
			if f.CWE != "" {
				tags = append(tags, "external/cwe/"+strings.ToLower(f.CWE))
				props["cwe"] = f.CWE
			}
			if f.OWASP != "" {
				props["owasp"] = f.OWASP
			}
			if len(tags) > 0 {
				props["tags"] = tags
			}
			var help *sarifMessage
			if f.Remediation != "" {
				help = &sarifMessage{Text: f.Remediation}
			}
			rulesByID[ruleID] = sarifRule{
				ID:               ruleID,
				Name:             f.Kind,
				ShortDescription: sarifMessage{Text: fmt.Sprintf("%s (%s)", f.Kind, f.CWE)},
				Help:             help,
				Properties:       props,
			}
		}

		uri := filepath.ToSlash(f.File)
		if root != "" {
			if rel, err := filepath.Rel(root, f.File); err == nil && !strings.HasPrefix(rel, "..") {
				uri = filepath.ToSlash(rel)
			}
		}

		line := f.Line
		if line < 1 {
			line = 1
		}

		msg := f.Message
		if f.TaintFlow != "" {
			msg += " [taint: " + f.TaintFlow + "]"
		}

		props := map[string]interface{}{
			"severity": f.Severity,
			"language": f.Language,
		}
		if f.Confidence != "" {
			props["confidence"] = f.Confidence
		}
		if f.CWE != "" {
			props["cwe"] = f.CWE
		}

		results = append(results, sarifResult{
			RuleID:  ruleID,
			Level:   sarifLevel(f.Severity),
			Message: sarifMessage{Text: msg},
			Locations: []sarifLocation{{
				PhysicalLocation: sarifPhysicalLocation{
					ArtifactLocation: sarifArtifactLocation{URI: uri},
					Region:           sarifRegion{StartLine: line},
				},
			}},
			Properties: props,
		})
	}

	rules := make([]sarifRule, 0, len(rulesByID))
	for _, r := range rulesByID {
		rules = append(rules, r)
	}
	sort.Slice(rules, func(i, j int) bool {
		return rules[i].ID < rules[j].ID
	})

	report := sarifReport{
		Schema:  sarifSchemaURL,
		Version: "2.1.0",
		Runs: []sarifRun{{
			Tool: sarifTool{
				Driver: sarifDriver{
					Name:           "ATLAS-AGENT SAST",
					InformationURI: "https://github.com/Omerfaruk-aydn/Atlas-Agent",
					Rules:          rules,
				},
			},
			Results: results,
		}},
	}
	return json.MarshalIndent(report, "", "  ")
}

func sarifLevel(severity string) string {
	switch normalizeSeverity(severity) {
	case "critical", "high":
		return "error"
	case "medium":
		return "warning"
	default:
		return "note"
	}
}
