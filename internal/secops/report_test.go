package secops

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testRunForReport() Run {
	return Run{
		ID: "run-report", Adapter: "templates", Target: "https://example.com", Active: true,
		Status: RunCompleted, Summary: "Done", StartedAt: time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC),
		DurationMS: 1200,
		Findings: []Finding{{
			ID: "F-1", Title: "Exposed <script>alert(1)</script>", Severity: SeverityHigh, Status: StatusUnconfirmed,
			Tool: "templates", Template: "template:exposed-env", Target: "https://example.com",
			MatchedAt: "https://example.com/.env", Description: "Body contains <b>markup</b> & secrets.",
			Remediation: "Block .env.", CWE: []string{"CWE-538"}, References: []string{"https://example.com/ref?a=1&b=2"},
			EvidenceIDs: []string{"E-1"},
		}},
		Evidence: []Evidence{{ID: "E-1", Kind: "template:exposed-env", Summary: "Template matched", Excerpt: "body <tag> & data", SHA256: HashString("body <tag> & data")}},
	}
}

func TestRenderHTMLReportEscapesAndIncludesEvidence(t *testing.T) {
	t.Parallel()
	out := RenderHTML(testRunForReport())
	require.True(t, strings.HasPrefix(out, "<!doctype html>"))
	require.NotContains(t, out, "<script>alert(1)</script>")
	require.Contains(t, out, "&lt;script&gt;alert(1)&lt;/script&gt;")
	require.NotContains(t, out, "<b>markup</b>")
	require.Contains(t, out, "&lt;b&gt;markup&lt;/b&gt;")
	require.Contains(t, out, "href=\"https://example.com/ref?a=1&amp;b=2\"")
	require.Contains(t, out, "sha256: "+HashString("body <tag> & data"))
	require.Contains(t, out, "data-severity=\"high\"")
	require.Contains(t, out, "unconfirmed")
}

func TestRenderPDFReportStructure(t *testing.T) {
	t.Parallel()
	run := testRunForReport()
	// Add enough findings to force at least a second page.
	for i := 0; i < 40; i++ {
		f := run.Findings[0]
		f.Title = strings.Repeat("Long finding title ", 3)
		f.Description = strings.Repeat("Description with Turkish characters ğüşıöç and symbols (paren) \\ slash. ", 4)
		run.Findings = append(run.Findings, f)
	}
	data, err := RenderPDF(run)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(data, []byte("%PDF-1.4\n")))
	require.Contains(t, string(data), "/Type /Catalog")
	require.Contains(t, string(data), "/Type /Pages")
	require.Contains(t, string(data), "/BaseFont /Helvetica")
	require.Contains(t, string(data), "xref")
	require.Contains(t, string(data), "startxref")
	require.True(t, bytes.HasSuffix(data, []byte("%%EOF\n")))
	// Parentheses in content must be escaped inside PDF strings.
	require.Contains(t, string(data), `\(paren\)`)
	// Page count should exceed one for the long content.
	require.Greater(t, bytes.Count(data, []byte("/Type /Page ")), 1)
}
