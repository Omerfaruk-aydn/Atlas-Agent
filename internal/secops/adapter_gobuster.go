package secops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type gobusterAdapter struct{}

func (gobusterAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "gobuster",
		Name:        "Gobuster",
		Description: "Directory and path discovery for one authorized URL. Uses a small built-in wordlist unless a workspace wordlist is supplied.",
		Category:    "content",
		Binary:      "gobuster",
		InstallHint: "Install Gobuster from GitHub releases or `go install github.com/OJ/gobuster/v3@latest`.",
		Active:      true,
	}
}

func (gobusterAdapter) BuildArgs(req Request, _ string) ([]string, error) {
	base := strings.TrimSpace(req.Target)
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	if strings.Contains(base, "FUZZ") {
		base = strings.ReplaceAll(base, "FUZZ", "")
	}
	base = strings.TrimRight(base, "/")
	if base == "" {
		return nil, fmt.Errorf("invalid target")
	}
	if req.Wordlist == "" {
		return nil, fmt.Errorf("wordlist was not prepared")
	}
	args := []string{"dir", "-u", base, "-w", req.Wordlist, "-q", "--no-error"}
	if req.RateLimit > 0 {
		// Gobuster has no global rate flag; thread count stays low and the
		// runner timeout bounds the total run.
		args = append(args, "-t", "2")
	}
	return args, nil
}

var ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
var gobusterLinePattern = regexp.MustCompile(`^(.+?)\s+\(Status:\s*(\d{3})\)(?:\s+\[Size:\s*(\d+)\])?`)

func (gobusterAdapter) Parse(_ context.Context, req Request, _ string, stdout, stderr []byte) (Result, error) {
	base := strings.TrimSpace(req.Target)
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	base = strings.TrimRight(base, "/")
	var result Result
	seen := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(ansiEscapePattern.ReplaceAllString(scanner.Text(), ""))
		if line == "" {
			continue
		}
		match := gobusterLinePattern.FindStringSubmatch(line)
		if len(match) < 3 {
			continue
		}
		pathValue := strings.TrimSpace(match[1])
		if pathValue == "" || strings.HasPrefix(strings.ToLower(pathValue), "error:") {
			continue
		}
		status, _ := strconv.Atoi(match[2])
		size := 0
		if len(match) >= 4 && match[3] != "" {
			size, _ = strconv.Atoi(match[3])
		}
		urlValue := base + "/" + strings.TrimLeft(pathValue, "/")
		if parsed, err := url.Parse(urlValue); err == nil {
			urlValue = parsed.String()
		}
		key := fmt.Sprintf("%s|%d", urlValue, status)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(result.Findings) >= MaxFindingsPerRun {
			break
		}
		excerpt, _ := json.MarshalIndent(map[string]any{
			"path": pathValue, "url": urlValue, "status": status, "size": size,
		}, "", "  ")
		ev := newEvidence("http-probe", "gobuster", fmt.Sprintf("gobuster discovered %s -> HTTP %d", urlValue, status), string(excerpt))
		result.Evidence = append(result.Evidence, ev)
		severity := SeverityInfo
		category := "endpoint"
		if status >= 200 && status < 300 && looksSensitivePath(pathValue) {
			severity = SeverityLow
			category = "exposure"
		}
		result.Findings = append(result.Findings, Finding{
			Title:       fmt.Sprintf("Discovered /%s (HTTP %d)", strings.TrimLeft(pathValue, "/"), status),
			Severity:    severity,
			Status:      StatusUnconfirmed,
			Category:    category,
			Tool:        "gobuster",
			Template:    "gobuster:" + strings.TrimLeft(pathValue, "/"),
			Target:      req.Target,
			MatchedAt:   urlValue,
			Description: fmt.Sprintf("HTTP %d", status) + sizeDetail(size),
			Tags:        cleanTags([]string{"endpoint", strconv.Itoa(status)}),
			EvidenceIDs: []string{ev.ID},
		})
	}
	if err := scanner.Err(); err != nil {
		return Result{}, fmt.Errorf("reading gobuster output: %w", err)
	}
	_ = stderr
	return result, nil
}

func sizeDetail(size int) string {
	if size > 0 {
		return fmt.Sprintf(", %d bytes", size)
	}
	return ""
}
