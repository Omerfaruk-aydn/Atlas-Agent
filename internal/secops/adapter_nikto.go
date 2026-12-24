package secops

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type niktoAdapter struct{}

func (niktoAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "nikto",
		Name:        "Nikto",
		Description: "Web server misconfiguration and exposed file scanner. Reports server issues, dangerous files, outdated components and missing headers as findings.",
		Category:    "web",
		Binary:      "nikto",
		InstallHint: "Install Nikto from https://github.com/sullo/nikto (Perl is required; available in Kali and many package managers).",
		Active:      true,
	}
}

func (niktoAdapter) BuildArgs(req Request, workDir string) ([]string, error) {
	target := strings.TrimSpace(req.Target)
	if target == "" {
		return nil, fmt.Errorf("target is required")
	}
	args := []string{
		"-h", target,
		"-Format", "json",
		"-output", filepath.Join(workDir, "nikto.json"),
		"-nointeractive",
		"-useragent", "Atlas-SecOps/1.0",
	}
	if req.Ports != "" {
		args = append(args, "-p", req.Ports)
	}
	return args, nil
}

type niktoOutput struct {
	Host            string `json:"host"`
	IP              string `json:"ip"`
	Port            int    `json:"port"`
	Vulnerabilities []struct {
		ID         string `json:"id"`
		OSVDBID    any    `json:"osvdbid"`
		Method     string `json:"method"`
		URL        string `json:"url"`
		Msg        string `json:"msg"`
		References string `json:"references"`
	} `json:"vulnerabilities"`
}

var cvePattern = regexp.MustCompile(`CVE-\d{4}-\d{4,7}`)

func (niktoAdapter) Parse(_ context.Context, req Request, workDir string, stdout, stderr []byte) (Result, error) {
	data, err := os.ReadFile(filepath.Join(workDir, "nikto.json"))
	if err != nil {
		trimmed := strings.TrimSpace(string(stdout))
		if strings.HasPrefix(trimmed, "{") {
			data = []byte(trimmed)
		} else if len(strings.TrimSpace(string(stderr))) > 0 {
			return Result{}, fmt.Errorf("nikto produced no output file: %s", truncateText(strings.TrimSpace(string(stderr)), 400))
		} else {
			return Result{}, nil
		}
	}
	trimmed := strings.TrimSpace(string(data))
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start < 0 || end < start {
		return Result{}, fmt.Errorf("nikto output did not contain JSON")
	}
	var out niktoOutput
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &out); err != nil {
		return Result{}, fmt.Errorf("parsing nikto JSON: %w", err)
	}
	base := strings.TrimSpace(req.Target)
	if !strings.Contains(base, "://") {
		scheme := "https"
		if out.Port == 80 || out.Port == 8080 || out.Port == 8000 {
			scheme = "http"
		}
		base = scheme + "://" + base
	}
	var result Result
	seen := map[string]bool{}
	for i, vuln := range out.Vulnerabilities {
		if i >= MaxFindingsPerRun {
			break
		}
		matchedAt := strings.TrimSpace(vuln.URL)
		if matchedAt != "" && !strings.Contains(matchedAt, "://") {
			if parsedBase, parseErr := url.Parse(base); parseErr == nil && parsedBase.Host != "" {
				if parsedVuln, vulnErr := url.Parse(matchedAt); vulnErr == nil {
					matchedAt = parsedBase.ResolveReference(parsedVuln).String()
				}
			}
		}
		if matchedAt == "" {
			matchedAt = req.Target
		}
		msg := strings.TrimSpace(vuln.Msg)
		if msg == "" {
			msg = "Nikto reported an issue"
		}
		key := vuln.ID + "|" + matchedAt + "|" + msg
		if seen[key] {
			continue
		}
		seen[key] = true
		template := "nikto:" + strings.TrimSpace(vuln.ID)
		if strings.TrimSpace(vuln.ID) == "" {
			template = "nikto"
		}
		excerpt, _ := json.MarshalIndent(map[string]any{
			"id": vuln.ID, "method": vuln.Method, "url": matchedAt, "msg": msg, "references": vuln.References,
			"host": out.Host, "ip": out.IP, "port": out.Port,
		}, "", "  ")
		ev := newEvidence("tool-output", "nikto", fmt.Sprintf("nikto reported %s at %s", template, matchedAt), string(excerpt))
		result.Evidence = append(result.Evidence, ev)
		title := "Nikto: " + truncateText(msg, 120)
		cves := cleanStrings(cvePattern.FindAllString(vuln.References+" "+msg, -1))
		result.Findings = append(result.Findings, Finding{
			Title:       title,
			Severity:    SeverityMedium,
			Status:      StatusUnconfirmed,
			Category:    "web",
			Tool:        "nikto",
			Template:    template,
			Target:      req.Target,
			MatchedAt:   matchedAt,
			Description: msg,
			CVE:         cves,
			Tags:        []string{"nikto", "web"},
			EvidenceIDs: []string{ev.ID},
		})
	}
	return result, nil
}
