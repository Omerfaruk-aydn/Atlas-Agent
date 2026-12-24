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

type httpxAdapter struct{}

func (httpxAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "httpx",
		Name:        "httpx",
		Description: "HTTP probing and technology fingerprinting for one authorized target. Records live URLs, status codes, titles, web servers and detected technologies as assets.",
		Category:    "web",
		Binary:      "httpx",
		InstallHint: "Install ProjectDiscovery httpx from GitHub releases or `go install github.com/projectdiscovery/httpx/cmd/httpx@latest`.",
		Active:      true,
	}
}

func (httpxAdapter) BuildArgs(req Request, _ string) ([]string, error) {
	target := strings.TrimSpace(req.Target)
	if !strings.Contains(target, "://") {
		target = "https://" + target
	}
	args := []string{"-u", target, "-json", "-silent", "-no-color", "-status-code", "-title", "-tech-detect", "-web-server"}
	if req.RateLimit > 0 {
		args = append(args, "-rate-limit", strconv.Itoa(req.RateLimit))
	}
	return args, nil
}

type httpxLine struct {
	Timestamp   string   `json:"timestamp"`
	Port        int      `json:"port"`
	URL         string   `json:"url"`
	Input       string   `json:"input"`
	Title       string   `json:"title"`
	Scheme      string   `json:"scheme"`
	WebServer   string   `json:"webserver"`
	ContentType string   `json:"content_type"`
	Host        string   `json:"host"`
	IP          string   `json:"ip"`
	StatusCode  int      `json:"status_code"`
	Tech        []string `json:"tech"`
	CDNName     string   `json:"cdn_name"`
}

func (httpxAdapter) Parse(_ context.Context, req Request, _ string, stdout, stderr []byte) (Result, error) {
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
		var item httpxLine
		if err := json.Unmarshal(line, &item); err != nil {
			invalid++
			continue
		}
		urlValue := strings.TrimSpace(item.URL)
		if urlValue == "" {
			urlValue = strings.TrimSpace(item.Input)
		}
		if urlValue == "" {
			continue
		}
		if seen[urlValue] {
			continue
		}
		seen[urlValue] = true
		if len(result.Findings) >= MaxFindingsPerRun {
			break
		}
		excerpt, _ := json.MarshalIndent(map[string]any{
			"url":          urlValue,
			"status_code":  item.StatusCode,
			"title":        item.Title,
			"webserver":    item.WebServer,
			"technologies": item.Tech,
			"scheme":       item.Scheme,
			"host":         item.Host,
			"ip":           item.IP,
			"cdn_name":     item.CDNName,
			"content_type": item.ContentType,
		}, "", "  ")
		ev := newEvidence("http-probe", "httpx", fmt.Sprintf("httpx probed %s -> HTTP %d", urlValue, item.StatusCode), string(excerpt))
		details := []string{fmt.Sprintf("HTTP %d", item.StatusCode)}
		if item.Title != "" {
			details = append(details, "title: "+item.Title)
		}
		if item.WebServer != "" {
			details = append(details, "server: "+item.WebServer)
		}
		if len(item.Tech) > 0 {
			details = append(details, "technologies: "+strings.Join(item.Tech, ", "))
		}
		if item.CDNName != "" {
			details = append(details, "CDN: "+item.CDNName)
		}
		tags := []string{"http", strconv.Itoa(item.StatusCode)}
		if item.Scheme != "" {
			tags = append(tags, strings.ToLower(item.Scheme))
		}
		for _, tech := range item.Tech {
			if tech = strings.ToLower(strings.TrimSpace(tech)); tech != "" {
				tags = append(tags, tech)
			}
		}
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       "Live endpoint " + urlValue,
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "asset",
			Tool:        "httpx",
			Template:    "httpx",
			Target:      req.Target,
			MatchedAt:   urlValue,
			Description: strings.Join(details, "; "),
			Tags:        cleanTags(tags),
			EvidenceIDs: []string{ev.ID},
		})
	}
	if err := scanner.Err(); err != nil {
		return Result{}, fmt.Errorf("reading httpx output: %w", err)
	}
	if len(result.Findings) == 0 && invalid > 0 {
		return Result{}, fmt.Errorf("httpx output contained no parseable JSON lines")
	}
	_ = stderr
	return result, nil
}
