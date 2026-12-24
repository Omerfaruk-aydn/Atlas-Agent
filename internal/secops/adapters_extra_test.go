package secops

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGobusterAdapterBuildArgsAndParse(t *testing.T) {
	t.Parallel()
	args, err := gobusterAdapter{}.BuildArgs(Request{Target: "example.com", Wordlist: "wordlist.txt", RateLimit: 5}, t.TempDir())
	require.NoError(t, err)
	require.Equal(t, "dir", args[0])
	require.Contains(t, args, "http://example.com")
	require.Contains(t, args, "-w")
	require.Contains(t, args, "wordlist.txt")

	out := "\x1b[32m/admin\x1b[0m (Status: 301) [Size: 0]\n/login (Status: 200) [Size: 512]\nsecret/.git (Status: 200) [Size: 12]\nError: invalid wordlist\n"
	res, err := gobusterAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), []byte(out), nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 3)
	first := res.Findings[0]
	require.Equal(t, "gobuster", first.Tool)
	require.Equal(t, "gobuster:admin", first.Template)
	require.Equal(t, "https://example.com/admin", first.MatchedAt)
	require.Equal(t, SeverityInfo, first.Severity)
	require.Equal(t, StatusUnconfirmed, first.Status)
	exposure := res.Findings[2]
	require.Equal(t, SeverityLow, exposure.Severity)
	require.Equal(t, "exposure", exposure.Category)
	require.Len(t, res.Evidence, 3)

	_, err = gobusterAdapter{}.BuildArgs(Request{Target: "example.com"}, t.TempDir())
	require.ErrorContains(t, err, "wordlist was not prepared")
}

func TestWhatwebAdapterParseAndBuildArgs(t *testing.T) {
	t.Parallel()
	args, err := whatwebAdapter{}.BuildArgs(Request{Target: "example.com"}, t.TempDir())
	require.NoError(t, err)
	require.Contains(t, args, "--log-json=-")
	require.Contains(t, args, "https://example.com")

	out := `log line before
[{"target":"https://example.com","http_status":200,"plugins":{"Apache":{"version":["2.4.58"]},"PHP":{"version":["8.2"]},"jQuery":{}}}]`
	res, err := whatwebAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), []byte(out), nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 1)
	f := res.Findings[0]
	require.Equal(t, "whatweb", f.Tool)
	require.Equal(t, "asset", f.Category)
	require.Equal(t, SeverityInfo, f.Severity)
	require.Contains(t, f.Description, "Apache 2.4.58")
	require.Contains(t, f.Description, "PHP 8.2")
	require.Contains(t, f.Tags, "apache")
	require.Len(t, res.Evidence, 1)

	_, err = whatwebAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), []byte("not json"), nil)
	require.Error(t, err)
	res, err = whatwebAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), nil, nil)
	require.NoError(t, err)
	require.Empty(t, res.Findings)
}

func TestNiktoAdapterParseAndBuildArgs(t *testing.T) {
	t.Parallel()
	workDir := t.TempDir()
	args, err := niktoAdapter{}.BuildArgs(Request{Target: "https://example.com", Ports: "443"}, workDir)
	require.NoError(t, err)
	require.Contains(t, args, "-Format")
	require.Contains(t, args, "json")
	require.Contains(t, args, "-p")
	require.Contains(t, args, filepath.Join(workDir, "nikto.json"))

	doc := `{
  "host": "example.com",
  "ip": "93.184.216.34",
  "port": 443,
  "vulnerabilities": [
    {"id": "999001", "method": "GET", "url": "/.git/", "msg": ".git directory exposed (CVE-2024-12345)", "references": "https://example.com/ref"},
    {"id": "999002", "method": "GET", "url": "https://example.com/server-status", "msg": "Apache status exposed", "references": ""}
  ]
}`
	require.NoError(t, os.WriteFile(filepath.Join(workDir, "nikto.json"), []byte(doc), 0o600))
	res, err := niktoAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, workDir, nil, nil)
	require.NoError(t, err)
	require.Len(t, res.Findings, 2)
	first := res.Findings[0]
	require.Equal(t, "nikto", first.Tool)
	require.Equal(t, "nikto:999001", first.Template)
	require.Equal(t, "https://example.com/.git/", first.MatchedAt)
	require.Equal(t, SeverityMedium, first.Severity)
	require.Equal(t, []string{"CVE-2024-12345"}, first.CVE)
	require.Equal(t, "https://example.com/server-status", res.Findings[1].MatchedAt)
	require.Len(t, res.Evidence, 2)

	_, err = niktoAdapter{}.Parse(context.Background(), Request{Target: "https://example.com"}, t.TempDir(), []byte("oops"), []byte("nikto failed"))
	require.Error(t, err)
}
