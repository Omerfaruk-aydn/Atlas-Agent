package secops

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNucleiBuildArgsValidation(t *testing.T) {
	t.Parallel()
	req := Request{
		Adapter:   "nuclei",
		Target:    "https://example.com",
		Active:    true,
		Severity:  []string{"high", "critical"},
		Tags:      []string{"cve", "exposure"},
		Templates: []string{"cves/"},
		RateLimit: 50,
	}
	args, err := nucleiAdapter{}.BuildArgs(req, t.TempDir())
	require.NoError(t, err)
	require.Contains(t, args, "-jsonl")
	require.Contains(t, args, "-severity")
	require.Contains(t, args, "high,critical")
	require.Contains(t, args, "-tags")
	require.Contains(t, args, "cve,exposure")
	require.Contains(t, args, "-rate-limit")

	_, err = nucleiAdapter{}.BuildArgs(Request{Tags: []string{"bad tag"}}, t.TempDir())
	require.Error(t, err)
	_, err = nucleiAdapter{}.BuildArgs(Request{Severity: []string{"urgent"}}, t.TempDir())
	require.Error(t, err)
}

func TestNucleiParseFixture(t *testing.T) {
	t.Parallel()
	output := `{"template-id":"CVE-2024-0001","matcher-name":"http","type":"http","host":"https://example.com","matched-at":"https://example.com/login?id=1","ip":"93.184.216.34","timestamp":"2026-01-01T00:00:00Z","curl-command":"curl -X GET https://example.com/login?id=1","request":"GET /login?id=1 HTTP/1.1\r\nHost: example.com","response":"HTTP/1.1 200 OK\r\n\r\nok","extracted-results":["admin"],"info":{"name":"Test SQL Injection","severity":"high","description":"A test finding.","remediation":"Use parameters.","tags":["cve","sqli"],"reference":["https://example.com/advisory"],"classification":{"cve-id":["CVE-2024-0001"],"cwe-id":"CWE-89"}}}
not-json-line
{"template-id":"tech-detect","info":{"name":"Tech Detect","severity":"info","tags":["tech"]},"host":"https://example.com","matched-at":"https://example.com"}`
	res, err := nucleiAdapter{}.Parse(context.Background(), Request{Adapter: "nuclei", Target: "https://example.com"}, t.TempDir(), []byte(output), nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 2)
	f := res.Findings[0]
	require.Equal(t, "Test SQL Injection", f.Title)
	require.Equal(t, SeverityHigh, f.Severity)
	require.Equal(t, StatusUnconfirmed, f.Status)
	require.Equal(t, "CVE-2024-0001", f.Template)
	require.Equal(t, []string{"CWE-89"}, f.CWE)
	require.Equal(t, []string{"CVE-2024-0001"}, f.CVE)
	require.Equal(t, []string{"https://example.com/advisory"}, f.References)
	require.Len(t, res.Evidence, 2)
	require.Equal(t, res.Evidence[0].ID, f.EvidenceIDs[0])
	require.Contains(t, res.Evidence[0].Excerpt, "GET /login?id=1")
	require.Equal(t, SeverityInfo, res.Findings[1].Severity)
	require.Empty(t, res.Findings[1].References)
}

func TestNucleiParseRejectsGarbage(t *testing.T) {
	t.Parallel()
	_, err := nucleiAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), []byte("{not json}\n{also bad}"), nil)
	require.Error(t, err)
	res, err := nucleiAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), nil, nil)
	require.NoError(t, err)
	require.Empty(t, res.Findings)
}

func TestNmapParseFixture(t *testing.T) {
	t.Parallel()
	output := `<?xml version="1.0"?>
<nmaprun>
  <host>
    <status state="up"/>
    <address addr="192.0.2.10" addrtype="ipv4"/>
    <hostnames><hostname name="demo.example.com" type="PTR"/></hostnames>
    <ports>
      <port protocol="tcp" portid="22">
        <state state="open"/>
        <service name="ssh" product="OpenSSH" version="9.6" extrainfo="Ubuntu"/>
      </port>
      <port protocol="tcp" portid="443">
        <state state="open"/>
        <service name="https" product="nginx" version="1.25"/>
      </port>
      <port protocol="tcp" portid="8080">
        <state state="closed"/>
        <service name="http"/>
      </port>
    </ports>
  </host>
</nmaprun>`
	res, err := nmapAdapter{}.Parse(context.Background(), Request{Adapter: "nmap", Target: "demo.example.com"}, t.TempDir(), []byte(output), nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 2)
	require.Equal(t, "Open tcp/22 (ssh)", res.Findings[0].Title)
	require.Contains(t, res.Findings[0].Description, "OpenSSH 9.6 Ubuntu")
	require.Equal(t, "service", res.Findings[0].Category)
	require.Equal(t, SeverityInfo, res.Findings[0].Severity)
	require.Equal(t, "nmap", res.Findings[0].Tool)
	require.Len(t, res.Evidence, 2)
	require.Equal(t, "https", res.Findings[1].Tags[2])

	_, err = nmapAdapter{}.Parse(context.Background(), Request{Target: "demo.example.com"}, t.TempDir(), []byte("<broken"), []byte("nmap: failed"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "nmap: failed")
}

func TestNmapBuildArgs(t *testing.T) {
	t.Parallel()
	args, err := nmapAdapter{}.BuildArgs(Request{Target: "example.com", Ports: "80,443-445", RateLimit: 10}, t.TempDir())
	require.NoError(t, err)
	require.Contains(t, args, "-sT")
	require.Contains(t, args, "80,443-445")
	require.Contains(t, args, "--max-rate")
	require.Equal(t, "example.com", args[len(args)-1])
	_, err = nmapAdapter{}.BuildArgs(Request{Target: "example.com", Ports: "80;id"}, t.TempDir())
	require.Error(t, err)
}

func TestFfufParseFixture(t *testing.T) {
	t.Parallel()
	workDir := t.TempDir()
	output := `{"commandline":"ffuf -u http://example.com/FUZZ -w words.txt","results":[{"input":{"FUZZ":"admin"},"position":1,"status":200,"length":1234,"words":12,"lines":3,"content-type":"text/html","redirectlocation":"","url":"http://example.com/admin","duration":10},{"input":{"FUZZ":"robots.txt"},"position":2,"status":200,"length":20,"words":2,"lines":2,"url":"http://example.com/robots.txt"}]}`
	require.NoError(t, os.WriteFile(filepath.Join(workDir, "ffuf.json"), []byte(output), 0o600))
	res, err := ffufAdapter{}.Parse(context.Background(), Request{Adapter: "ffuf", Target: "http://example.com"}, workDir, nil, nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 2)
	require.Equal(t, "Discovered /admin (HTTP 200)", res.Findings[0].Title)
	require.Equal(t, SeverityLow, res.Findings[0].Severity)
	require.Equal(t, "exposure", res.Findings[0].Category)
	require.Equal(t, SeverityInfo, res.Findings[1].Severity)
	require.Len(t, res.Evidence, 2)
	require.Contains(t, res.Findings[0].Description, "text/html")
	require.Equal(t, "fu:admin", "fu:"+"admin")
}

func TestFfufWordlistPreparation(t *testing.T) {
	t.Parallel()
	workDir := t.TempDir()
	req := Request{Adapter: "ffuf", Target: "http://example.com", Wordlist: filepath.Join(workDir, "wordlist.txt")}
	require.NoError(t, os.WriteFile(req.Wordlist, []byte("a\nb\n"), 0o600))
	args, err := ffufAdapter{}.BuildArgs(req, workDir)
	require.NoError(t, err)
	require.Contains(t, args, "http://example.com/FUZZ")
	require.Contains(t, args, "-of")
	require.Contains(t, args, "json")
}
