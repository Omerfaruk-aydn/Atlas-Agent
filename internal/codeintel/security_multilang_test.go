package codeintel

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGoIntraFunctionTaintAnalysis(t *testing.T) {
	dir := t.TempDir()
	writeSecurityFile(t, dir, "handler.go", `package app

import (
	"database/sql"
	"html/template"
	"net/http"
	"os"
	"os/exec"
)

func handler(w http.ResponseWriter, r *http.Request, db *sql.DB) {
	user := r.URL.Query().Get("user")
	query := "SELECT * FROM users WHERE name = '" + user + "'"
	_, _ = db.Query(query)

	fileArg := r.FormValue("file")
	_, _ = os.ReadFile(fileArg)

	targetURL := r.Header.Get("X-Target")
	_, _ = http.Get(targetURL)

	cmdArg := r.PathValue("cmd")
	_ = exec.Command("sh", "-c", cmdArg)

	_ = template.HTML(user)
}
`)

	res, err := SecurityScan(dir, SecurityScanOptions{})
	require.NoError(t, err)
	require.Equal(t, 1, res.FilesScanned)

	sqli := findSecurityKind(t, res.Findings, "sql-injection-risk")
	require.NotNil(t, sqli)
	require.Equal(t, "critical", sqli.Severity)
	require.Equal(t, "CWE-89", sqli.CWE)
	require.Contains(t, sqli.TaintFlow, "db.Query")

	pt := findSecurityKind(t, res.Findings, "path-traversal-risk")
	require.NotNil(t, pt)
	require.Equal(t, "CWE-22", pt.CWE)
	require.Contains(t, pt.TaintFlow, "os.ReadFile")

	ssrf := findSecurityKind(t, res.Findings, "ssrf-risk")
	require.NotNil(t, ssrf)
	require.Equal(t, "CWE-918", ssrf.CWE)
	require.Contains(t, ssrf.TaintFlow, "http.Get")

	cmdi := findSecurityKind(t, res.Findings, "command-injection-risk")
	require.NotNil(t, cmdi)
	require.Equal(t, "critical", cmdi.Severity)
	require.Equal(t, "CWE-78", cmdi.CWE)

	xss := findSecurityKind(t, res.Findings, "xss-risk")
	require.NotNil(t, xss)
	require.Equal(t, "CWE-79", xss.CWE)
}

func TestMultiLanguageSecurityRulesAndSuppression(t *testing.T) {
	dir := t.TempDir()

	writeSecurityFile(t, dir, "web/app.ts", `
import { exec } from "child_process";
export async function handle(req: any, db: any) {
  const target = req.query.url;
  await fetch(target);
  exec("ls " + req.params.dir);
  await db.query("SELECT * FROM items WHERE id = " + req.params.id);
  eval(req.body.expr);
  const safeEval = eval("1+1"); // atlas:ignore-security
  return "<div dangerouslySetInnerHTML={{ __html: req.body.html }} />";
}
`)

	writeSecurityFile(t, dir, "api/worker.py", `
import pickle, subprocess, requests, hashlib
def run(user_data):
    pickle.loads(user_data)
    subprocess.run("echo " + user_data, shell=True)
    requests.get("https://example.com", verify=False)
    return hashlib.md5(b"x").hexdigest()
`)

	writeSecurityFile(t, dir, "native/client.rs", `
fn fetch(client: reqwest::ClientBuilder) {
    let _ = client.danger_accept_invalid_certs(true);
}
`)

	writeSecurityFile(t, dir, "Dockerfile", `
FROM ubuntu:latest
RUN curl -sSL https://example.com/install.sh | bash
USER root
`)

	writeSecurityFile(t, dir, ".github/workflows/ci.yml", `
permissions: write-all
jobs:
  build:
    steps:
      - uses: actions/checkout@main
      - run: echo "${{ github.event.issue.title }}"
`)

	res, err := SecurityScan(dir, SecurityScanOptions{})
	require.NoError(t, err)
	require.Equal(t, 5, res.FilesScanned)

	// Suppression on line 8 of app.ts leaves only the unsuppressed eval on line 7.
	evalCount := 0
	for _, f := range res.Findings {
		if f.Kind == "code-injection-risk" && f.Language == "typescript" {
			evalCount++
		}
	}
	require.Equal(t, 1, evalCount)

	require.Greater(t, res.ByLanguage["typescript"], 0)
	require.Greater(t, res.ByLanguage["python"], 0)
	require.Greater(t, res.ByLanguage["rust"], 0)
	require.Greater(t, res.ByLanguage["dockerfile"], 0)
	require.Greater(t, res.ByLanguage["github-actions"], 0)

	require.NotNil(t, findSecurityKind(t, res.Findings, "insecure-deserialization"))
	require.NotNil(t, findSecurityKind(t, res.Findings, "pipe-to-shell"))
	require.NotNil(t, findSecurityKind(t, res.Findings, "container-root-user"))
	require.NotNil(t, findSecurityKind(t, res.Findings, "ci-script-injection"))
	require.NotNil(t, findSecurityKind(t, res.Findings, "overprivileged-workflow"))
	require.NotNil(t, findSecurityKind(t, res.Findings, "ssrf-risk"))

	// Severity and language filters.
	critOnly, err := SecurityScan(dir, SecurityScanOptions{MinSeverity: "critical"})
	require.NoError(t, err)
	require.NotEmpty(t, critOnly.Findings)
	for _, f := range critOnly.Findings {
		require.Equal(t, "critical", f.Severity)
	}

	pyOnly, err := SecurityScan(dir, SecurityScanOptions{Languages: []string{"python"}})
	require.NoError(t, err)
	require.NotEmpty(t, pyOnly.Findings)
	for _, f := range pyOnly.Findings {
		require.Equal(t, "python", f.Language)
	}

	// Valid SARIF 2.1.0 output.
	sarifBytes, err := FormatSARIF(res, dir)
	require.NoError(t, err)
	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal(sarifBytes, &parsed))
	require.Equal(t, "2.1.0", parsed["version"])
	runs, ok := parsed["runs"].([]interface{})
	require.True(t, ok)
	require.Len(t, runs, 1)
}
