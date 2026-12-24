package secops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type ffufAdapter struct{}

// defaultWordlist is a small, safe first pass for common paths. Users can
// supply a larger wordlist inside the workspace.
var defaultWordlist = []string{
	"robots.txt", "sitemap.xml", ".well-known/security.txt", ".git/HEAD", ".env",
	"admin", "administrator", "login", "logout", "signin", "signup", "register",
	"api", "api/v1", "api/docs", "swagger", "swagger-ui", "openapi.json",
	"health", "healthz", "status", "metrics", "actuator", "actuator/health",
	"backup", "backup.zip", "config", "config.json", "debug", "console",
	"uploads", "files", "static", "assets", "js", "graphql", "graphiql",
	"phpinfo.php", "server-status", "wp-admin", "wp-login.php",
	"test", "dev", "staging", "old", "private", "internal",
}

func (ffufAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "ffuf",
		Name:        "ffuf",
		Description: "Fast web content and path discovery against one authorized URL. Uses a small built-in wordlist unless a workspace wordlist is supplied.",
		Category:    "content",
		Binary:      "ffuf",
		InstallHint: "Install ffuf from https://github.com/ffuf/ffuf/releases (Windows zip) or `go install github.com/ffuf/ffuf/v2@latest`.",
		Active:      true,
	}
}

func resolveWordlist(root, value, workDir string) (string, error) {
	if strings.TrimSpace(value) == "" {
		path := filepath.Join(workDir, "wordlist.txt")
		if err := os.WriteFile(path, []byte(strings.Join(defaultWordlist, "\n")+"\n"), 0o600); err != nil {
			return "", fmt.Errorf("writing default wordlist: %w", err)
		}
		return path, nil
	}
	path := strings.TrimSpace(value)
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, filepath.FromSlash(path))
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("wordlist must live inside the workspace: %s", value)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("wordlist not found: %s", value)
	}
	if info.IsDir() {
		return "", fmt.Errorf("wordlist is a directory: %s", value)
	}
	return path, nil
}

func (ffufAdapter) BuildArgs(req Request, workDir string) ([]string, error) {
	base := strings.TrimSpace(req.Target)
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	if !strings.Contains(base, "FUZZ") {
		base = strings.TrimRight(base, "/") + "/FUZZ"
	}
	// workDir is a per-run directory; the workspace root is recovered by the
	// runner through the Request note convention below. Wordlist paths are
	// resolved in the runner before BuildArgs.
	wordlist := req.Wordlist
	if wordlist == "" {
		return nil, fmt.Errorf("wordlist was not prepared")
	}
	args := []string{
		"-u", base,
		"-w", wordlist,
		"-of", "json",
		"-o", filepath.Join(workDir, "ffuf.json"),
		"-noninteractive",
		"-s",
	}
	if req.RateLimit > 0 {
		args = append(args, "-rate", strconv.Itoa(req.RateLimit))
	}
	return args, nil
}

type ffufOutput struct {
	Results []struct {
		Input       map[string]string `json:"input"`
		Status      int               `json:"status"`
		Length      int               `json:"length"`
		Words       int               `json:"words"`
		Lines       int               `json:"lines"`
		ContentType string            `json:"content-type"`
		Redirect    string            `json:"redirectlocation"`
		URL         string            `json:"url"`
		Duration    int64             `json:"duration"`
	} `json:"results"`
}

func (ffufAdapter) Parse(_ context.Context, req Request, workDir string, stdout, stderr []byte) (Result, error) {
	path := filepath.Join(workDir, "ffuf.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if len(strings.TrimSpace(string(stdout))) > 0 {
			// Some builds write the JSON document to stdout with -s.
			data = stdout
		} else if len(strings.TrimSpace(string(stderr))) > 0 {
			return Result{}, fmt.Errorf("ffuf produced no output file: %s", truncateText(strings.TrimSpace(string(stderr)), 400))
		} else {
			return Result{}, nil
		}
	}
	var out ffufOutput
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return Result{}, nil
	}
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		if len(strings.TrimSpace(string(stderr))) > 0 {
			return Result{}, fmt.Errorf("parsing ffuf output: %v; stderr: %s", err, truncateText(strings.TrimSpace(string(stderr)), 400))
		}
		return Result{}, fmt.Errorf("parsing ffuf output: %w", err)
	}
	var result Result
	for i, item := range out.Results {
		if i >= MaxFindingsPerRun {
			break
		}
		pathValue := item.Input["FUZZ"]
		if pathValue == "" {
			for _, v := range item.Input {
				pathValue = v
				break
			}
		}
		urlValue := strings.TrimSpace(item.URL)
		if urlValue == "" {
			urlValue = strings.TrimRight(req.Target, "/") + "/" + strings.TrimLeft(pathValue, "/")
		}
		title := fmt.Sprintf("Discovered /%s (HTTP %d)", strings.TrimLeft(pathValue, "/"), item.Status)
		detail := fmt.Sprintf("HTTP %d, %d bytes, %d words, %d lines", item.Status, item.Length, item.Words, item.Lines)
		if item.ContentType != "" {
			detail += ", " + item.ContentType
		}
		if item.Redirect != "" {
			detail += ", redirects to " + item.Redirect
		}
		excerptBytes, _ := json.MarshalIndent(map[string]any{
			"url":              urlValue,
			"path":             pathValue,
			"status":           item.Status,
			"length":           item.Length,
			"words":            item.Words,
			"lines":            item.Lines,
			"content_type":     item.ContentType,
			"redirectlocation": item.Redirect,
			"duration_ms":      item.Duration,
		}, "", "  ")
		ev := newEvidence("http-probe", "ffuf", fmt.Sprintf("ffuf discovered %s -> HTTP %d", urlValue, item.Status), string(excerptBytes))
		result.Evidence = append(result.Evidence, ev)
		severity := SeverityInfo
		category := "endpoint"
		if item.Status >= 200 && item.Status < 300 && looksSensitivePath(pathValue) {
			severity = SeverityLow
			category = "exposure"
		}
		result.Findings = append(result.Findings, Finding{
			Title:       title,
			Severity:    severity,
			Status:      StatusUnconfirmed,
			Category:    category,
			Tool:        "ffuf",
			Template:    "ffuf:" + pathValue,
			Target:      req.Target,
			MatchedAt:   urlValue,
			Description: detail,
			Tags:        []string{"endpoint", strconv.Itoa(item.Status)},
			EvidenceIDs: []string{ev.ID},
		})
	}
	return result, nil
}

func looksSensitivePath(pathValue string) bool {
	lower := strings.ToLower(pathValue)
	for _, needle := range []string{".git", ".env", "admin", "backup", "config", "debug", "phpinfo", "server-status", "actuator", "graphql", "swagger", "private", "internal", "console", "metrics"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
