package secops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type nucleiAdapter struct{}

func (nucleiAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "nuclei",
		Name:        "Nuclei",
		Description: "Template-driven vulnerability scanner. Sends community or local YAML checks to an authorized target and streams structured findings.",
		Category:    "vulnerability",
		Binary:      "nuclei",
		InstallHint: "Install ProjectDiscovery nuclei from GitHub releases (or `go install github.com/projectdiscovery/nuclei/v3/cmd/nuclei@latest`) and run `nuclei -update-templates`.",
		Active:      true,
	}
}

func (nucleiAdapter) BuildArgs(req Request, _ string) ([]string, error) {
	args := []string{"-u", req.Target, "-jsonl", "-silent", "-no-color", "-duc"}
	if len(req.Severity) > 0 {
		severities, err := ValidateSeverities(req.Severity)
		if err != nil {
			return nil, err
		}
		if len(severities) > 0 {
			parts := make([]string, 0, len(severities))
			for _, sev := range severities {
				parts = append(parts, string(sev))
			}
			args = append(args, "-severity", strings.Join(parts, ","))
		}
	}
	if len(req.Tags) > 0 {
		tags, err := ValidateTags(req.Tags)
		if err != nil {
			return nil, err
		}
		if len(tags) > 0 {
			args = append(args, "-tags", strings.Join(tags, ","))
		}
	}
	if len(req.Templates) > 16 {
		return nil, fmt.Errorf("at most 16 template paths are allowed")
	}
	for _, template := range req.Templates {
		t := strings.TrimSpace(template)
		if t == "" {
			continue
		}
		if len(t) > 512 || strings.ContainsAny(t, "\x00\r\n") {
			return nil, fmt.Errorf("invalid template path %q", template)
		}
		args = append(args, "-t", t)
	}
	if req.RateLimit > 0 {
		args = append(args, "-rate-limit", strconv.Itoa(req.RateLimit))
	}
	return args, nil
}

type stringList []string

func (s *stringList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return nil
	}
	if data[0] == '"' {
		var one string
		if err := json.Unmarshal(data, &one); err != nil {
			return err
		}
		if one != "" {
			*s = append(*s, one)
		}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*s = append(*s, many...)
	return nil
}

type nucleiLine struct {
	TemplateID string     `json:"template-id"`
	Matcher    string     `json:"matcher-name"`
	Type       string     `json:"type"`
	Host       string     `json:"host"`
	MatchedAt  string     `json:"matched-at"`
	IP         string     `json:"ip"`
	Timestamp  string     `json:"timestamp"`
	Curl       string     `json:"curl-command"`
	Request    string     `json:"request"`
	Response   string     `json:"response"`
	Extracted  stringList `json:"extracted-results"`
	Info       struct {
		Name           string     `json:"name"`
		Severity       string     `json:"severity"`
		Description    string     `json:"description"`
		Remediation    string     `json:"remediation"`
		Tags           stringList `json:"tags"`
		Reference      stringList `json:"reference"`
		Classification struct {
			CVEID stringList `json:"cve-id"`
			CWEID stringList `json:"cwe-id"`
		} `json:"classification"`
	} `json:"info"`
}

func severityFromNuclei(v string) Severity {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "critical":
		return SeverityCritical
	case "high":
		return SeverityHigh
	case "medium":
		return SeverityMedium
	case "low":
		return SeverityLow
	default:
		return SeverityInfo
	}
}

func (nucleiAdapter) Parse(_ context.Context, req Request, _ string, stdout, stderr []byte) (Result, error) {
	var result Result
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	// Responses and requests embedded in JSONL lines can be large.
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	invalid := 0
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var item nucleiLine
		if err := json.Unmarshal(line, &item); err != nil {
			invalid++
			continue
		}
		if item.TemplateID == "" && item.Info.Name == "" {
			continue
		}
		title := strings.TrimSpace(item.Info.Name)
		if title == "" {
			title = item.TemplateID
		}
		matchedAt := strings.TrimSpace(item.MatchedAt)
		if matchedAt == "" {
			matchedAt = strings.TrimSpace(item.Host)
		}
		if matchedAt == "" {
			matchedAt = req.Target
		}
		segments := []string{
			"template=" + item.TemplateID,
			"matcher=" + item.Matcher,
			"matched=" + matchedAt,
		}
		if len(item.Extracted) > 0 {
			segments = append(segments, "extracted="+strings.Join([]string(item.Extracted), ", "))
		}
		excerptParts := []string{}
		if item.Curl != "" {
			excerptParts = append(excerptParts, "curl: "+item.Curl)
		}
		if item.Request != "" {
			excerptParts = append(excerptParts, "request:\n"+item.Request)
		}
		if item.Response != "" {
			excerptParts = append(excerptParts, "response:\n"+item.Response)
		}
		if len(excerptParts) == 0 {
			excerptParts = append(excerptParts, string(line))
		}
		ev := newEvidence("http-exchange", "nuclei", strings.Join(segments, " "), strings.Join(excerptParts, "\n\n"))
		result.Evidence = append(result.Evidence, ev)

		cwe := cleanIdentifiers(item.Info.Classification.CWEID)
		cve := cleanIdentifiers(item.Info.Classification.CVEID)
		matched := strings.TrimSpace(item.MatchedAt)
		if matched == "" {
			matched = matchedAt
		}
		finding := Finding{
			Title:       title,
			Severity:    severityFromNuclei(item.Info.Severity),
			Status:      StatusUnconfirmed,
			Category:    "vulnerability",
			Tool:        "nuclei",
			Template:    strings.TrimSpace(item.TemplateID),
			Target:      req.Target,
			MatchedAt:   matched,
			Description: strings.TrimSpace(item.Info.Description),
			Remediation: strings.TrimSpace(item.Info.Remediation),
			CWE:         cwe,
			CVE:         cve,
			References:  cleanURLs(item.Info.Reference),
			Tags:        cleanTags(item.Info.Tags),
			EvidenceIDs: []string{ev.ID},
		}
		result.Findings = append(result.Findings, finding)
	}
	if err := scanner.Err(); err != nil {
		return Result{}, fmt.Errorf("reading nuclei output: %w", err)
	}
	if len(result.Findings) == 0 && invalid > 0 {
		return Result{}, fmt.Errorf("nuclei output contained no parseable JSON lines")
	}
	_ = stderr
	return result, nil
}

func cleanIdentifiers(values []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.ToUpper(strings.TrimSpace(v))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func cleanTags(values []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func cleanURLs(values []string) []string {
	var out []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
			out = append(out, v)
		}
	}
	return out
}
