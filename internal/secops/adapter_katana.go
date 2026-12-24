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

type katanaAdapter struct{}

func (katanaAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "katana",
		Name:        "Katana",
		Description: "Depth-bounded web crawler that reports discovered endpoints and URLs for an authorized target. Findings are informational assets.",
		Category:    "content",
		Binary:      "katana",
		InstallHint: "Install ProjectDiscovery katana from GitHub releases or `go install github.com/projectdiscovery/katana/cmd/katana@latest`.",
		Active:      true,
	}
}

func (katanaAdapter) BuildArgs(req Request, _ string) ([]string, error) {
	target := strings.TrimSpace(req.Target)
	if !strings.Contains(target, "://") {
		target = "https://" + target
	}
	args := []string{"-u", target, "-jsonl", "-silent", "-no-color", "-d", "2"}
	if req.RateLimit > 0 {
		args = append(args, "-rate-limit", strconv.Itoa(req.RateLimit))
	}
	return args, nil
}

type katanaLine struct {
	Timestamp     string `json:"timestamp"`
	URL           string `json:"url"`
	Path          string `json:"path"`
	Method        string `json:"method"`
	StatusCode    int    `json:"status_code"`
	ContentLength int    `json:"content_length"`
	ContentType   string `json:"content_type"`
	Tag           string `json:"tag"`
}

func (katanaAdapter) Parse(_ context.Context, req Request, _ string, stdout, stderr []byte) (Result, error) {
	var result Result
	seen := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	invalid := 0
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var item katanaLine
		if err := json.Unmarshal(line, &item); err != nil {
			invalid++
			continue
		}
		urlValue := strings.TrimSpace(item.URL)
		if !strings.HasPrefix(urlValue, "http://") && !strings.HasPrefix(urlValue, "https://") {
			continue
		}
		method := strings.ToUpper(strings.TrimSpace(item.Method))
		if method == "" {
			method = "GET"
		}
		key := method + " " + urlValue
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(result.Findings) >= MaxFindingsPerRun {
			break
		}
		excerpt, _ := json.MarshalIndent(map[string]any{
			"url":            urlValue,
			"path":           item.Path,
			"method":         method,
			"status_code":    item.StatusCode,
			"content_length": item.ContentLength,
			"content_type":   item.ContentType,
			"tag":            item.Tag,
		}, "", "  ")
		ev := newEvidence("http-probe", "katana", fmt.Sprintf("katana discovered %s %s -> HTTP %d", method, urlValue, item.StatusCode), string(excerpt))
		details := []string{fmt.Sprintf("HTTP %d", item.StatusCode)}
		if item.ContentLength > 0 {
			details = append(details, fmt.Sprintf("%d bytes", item.ContentLength))
		}
		if item.ContentType != "" {
			details = append(details, item.ContentType)
		}
		if item.Tag != "" {
			details = append(details, "tag: "+item.Tag)
		}
		tags := cleanTags([]string{"endpoint", strings.ToLower(method), strconv.Itoa(item.StatusCode)})
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       "Endpoint " + method + " " + urlValue,
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "endpoint",
			Tool:        "katana",
			Template:    "katana:" + strings.ToLower(method),
			Target:      req.Target,
			MatchedAt:   urlValue,
			Description: "Discovered by crawling: " + strings.Join(details, ", ") + ".",
			Tags:        tags,
			EvidenceIDs: []string{ev.ID},
		})
	}
	if err := scanner.Err(); err != nil {
		return Result{}, fmt.Errorf("reading katana output: %w", err)
	}
	if len(result.Findings) == 0 && invalid > 0 {
		return Result{}, fmt.Errorf("katana output contained no parseable JSON lines")
	}
	_ = stderr
	return result, nil
}
