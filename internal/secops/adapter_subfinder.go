package secops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type subfinderAdapter struct{}

func (subfinderAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "subfinder",
		Name:        "Subfinder",
		Description: "Passive subdomain enumeration from public sources. Discovered names are informational assets and are never scanned automatically.",
		Category:    "recon",
		Binary:      "subfinder",
		InstallHint: "Install ProjectDiscovery subfinder from GitHub releases or `go install github.com/projectdiscovery/subfinder/v2/cmd/subfinder@latest`.",
		Active:      false,
	}
}

func (subfinderAdapter) BuildArgs(req Request, _ string) ([]string, error) {
	ref, err := ParseTarget(req.Target)
	if err != nil {
		return nil, err
	}
	if ref.IP != nil {
		return nil, fmt.Errorf("subfinder requires a domain name, not an IP address")
	}
	return []string{"-d", ref.Host, "-json", "-silent"}, nil
}

type subfinderLine struct {
	Host   string `json:"host"`
	Input  string `json:"input"`
	Source string `json:"source"`
}

func (subfinderAdapter) Parse(_ context.Context, req Request, _ string, stdout, stderr []byte) (Result, error) {
	var result Result
	seen := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	invalid := 0
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var item subfinderLine
		if err := json.Unmarshal(line, &item); err != nil {
			invalid++
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(item.Host), "."))
		if host == "" || seen[host] || !hostnamePattern.MatchString(host) {
			continue
		}
		seen[host] = true
		if len(result.Findings) >= MaxFindingsPerRun {
			break
		}
		source := strings.TrimSpace(item.Source)
		segments := []string{"host=" + host, "input=" + strings.TrimSpace(item.Input)}
		if source != "" {
			segments = append(segments, "source="+source)
		}
		ev := newEvidence("tool-output", "subfinder", strings.Join(segments, " "), string(line))
		desc := "Subdomain " + host + " discovered from passive public sources"
		if source != "" {
			desc += " (" + source + ")"
		}
		desc += ". It is not in the scan queue; authorize and test it separately."
		tags := []string{"subdomain"}
		if source != "" {
			tags = append(tags, strings.ToLower(source))
		}
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       "Subdomain " + host,
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "asset",
			Tool:        "subfinder",
			Template:    "subfinder:" + source,
			Target:      req.Target,
			MatchedAt:   host,
			Description: desc,
			Tags:        tags,
			EvidenceIDs: []string{ev.ID},
		})
	}
	if err := scanner.Err(); err != nil {
		return Result{}, fmt.Errorf("reading subfinder output: %w", err)
	}
	if len(result.Findings) == 0 && invalid > 0 {
		return Result{}, fmt.Errorf("subfinder output contained no parseable JSON lines")
	}
	_ = stderr
	return result, nil
}
