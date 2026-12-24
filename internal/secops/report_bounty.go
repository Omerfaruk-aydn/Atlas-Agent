package secops

import (
	"bytes"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/yuin/goldmark"
)

// bountyViews pairs each finding with its triage record from records and
// sorts them for a submission report (confirmed first, then severity).
func bountyViews(run Run, records map[string]TriageRecord) []FindingView {
	views := make([]FindingView, 0, len(run.Findings))
	for _, finding := range run.Findings {
		key := FindingKey(run.Target, finding)
		view := FindingView{Finding: finding, Key: key}
		if record, ok := records[key]; ok {
			copyRecord := record
			view.Triage = &copyRecord
		}
		views = append(views, view)
	}
	statusRank := func(status string) int {
		switch TriageStatus(status) {
		case TriageConfirmed:
			return 0
		case TriageUnconfirmed:
			return 1
		case TriageFixed:
			return 2
		case TriageDuplicate:
			return 3
		case TriageRejected:
			return 4
		}
		return 5
	}
	sort.SliceStable(views, func(i, j int) bool {
		ri, rj := statusRank(views[i].EffectiveStatus()), statusRank(views[j].EffectiveStatus())
		if ri != rj {
			return ri < rj
		}
		if views[i].EffectiveSeverity().Rank() != views[j].EffectiveSeverity().Rank() {
			return views[i].EffectiveSeverity().Rank() > views[j].EffectiveSeverity().Rank()
		}
		return views[i].Title < views[j].Title
	})
	return views
}

// BountyReportSummary holds counts used in the report header.
type BountyReportSummary struct {
	Included   int            `json:"included"`
	ByStatus   map[string]int `json:"by_status"`
	BySeverity map[string]int `json:"by_severity"`
	Excluded   int            `json:"excluded"`
}

func bountyIncluded(view FindingView) bool {
	status := TriageStatus(view.EffectiveStatus())
	return status != TriageRejected && status != TriageDuplicate && status != TriageFixed
}

// RenderBountyMarkdown renders a submission-ready bug bounty report for a
// run. Rejected, duplicate and fixed findings are omitted; every included
// finding carries its triage metadata, validation history and hashed
// evidence.
func RenderBountyMarkdown(run Run, program Program, records map[string]TriageRecord) string {
	views := bountyViews(run, records)
	title := strings.TrimSpace(program.Name)
	if title == "" {
		title = "Atlas Bug Bounty Report"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)
	b.WriteString("| Field | Value |\n| --- | --- |\n")
	row := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		fmt.Fprintf(&b, "| %s | %s |\n", label, strings.ReplaceAll(value, "|", "\\|"))
	}
	row("Program", program.Name)
	row("Platform", program.Platform)
	row("Handle", program.Handle)
	row("Program URL", program.URL)
	row("Policy", program.Policy)
	row("Target", run.Target)
	row("Run", run.ID)
	row("Adapter", run.Adapter)
	row("Generated", time.Now().UTC().Format(time.RFC3339))
	b.WriteString("\n")

	evidence := make(map[string]Evidence, len(run.Evidence))
	for _, ev := range run.Evidence {
		evidence[ev.ID] = ev
	}
	included := 0
	excluded := 0
	summary := BountyReportSummary{ByStatus: map[string]int{}, BySeverity: map[string]int{}}
	for _, view := range views {
		if !bountyIncluded(view) {
			excluded++
			continue
		}
		included++
	}
	summary.Included = included
	summary.Excluded = excluded
	for _, view := range views {
		if !bountyIncluded(view) {
			continue
		}
		summary.ByStatus[view.EffectiveStatus()]++
		summary.BySeverity[string(view.EffectiveSeverity())]++
	}
	b.WriteString("## Summary\n\n")
	fmt.Fprintf(&b, "- Findings included: %d (omitted rejected/duplicate/fixed: %d)\n", included, excluded)
	if len(summary.BySeverity) > 0 {
		parts := make([]string, 0, len(summary.BySeverity))
		for _, sev := range []Severity{SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow, SeverityInfo} {
			if count := summary.BySeverity[string(sev)]; count > 0 {
				parts = append(parts, fmt.Sprintf("%s: %d", sev, count))
			}
		}
		fmt.Fprintf(&b, "- By severity: %s\n", strings.Join(parts, ", "))
	}
	if included == 0 {
		b.WriteString("\nNo findings are ready for submission. Validate a finding first (security validate) or lower its rejection.\n")
		return b.String()
	}
	b.WriteString("\n## Findings\n")
	for index, view := range views {
		if !bountyIncluded(view) {
			continue
		}
		finding := view.Finding
		var triage TriageRecord
		if view.Triage != nil {
			triage = *view.Triage
		}
		severity := view.EffectiveSeverity()
		fmt.Fprintf(&b, "\n### %d. [%s] %s\n\n", index+1, strings.ToUpper(string(severity)), finding.Title)
		b.WriteString("| Field | Value |\n| --- | --- |\n")
		row("Status", view.EffectiveStatus())
		row("Finding key", view.Key)
		if triage.CVSS != "" {
			row("CVSS", fmt.Sprintf("%s — %.1f (%s)", triage.CVSS, triage.CVSSScore, triage.CVSSRating))
		}
		if len(triage.CWE) > 0 {
			row("CWE", strings.Join(triage.CWE, ", "))
		} else if len(finding.CWE) > 0 {
			row("CWE", strings.Join(finding.CWE, ", "))
		}
		if len(finding.CVE) > 0 {
			row("CVE", strings.Join(finding.CVE, ", "))
		}
		row("Asset", finding.MatchedAtOrTarget())
		row("Tool", finding.Tool)
		row("Template", finding.Template)
		if len(finding.Tags) > 0 {
			row("Tags", strings.Join(finding.Tags, ", "))
		}
		if finding.Severity != severity {
			row("Original severity", string(finding.Severity))
		}
		b.WriteString("\n")
		if triage.Impact != "" {
			fmt.Fprintf(&b, "#### Impact\n\n%s\n\n", triage.Impact)
		}
		description := strings.TrimSpace(finding.Description)
		if description != "" {
			fmt.Fprintf(&b, "#### Summary\n\n%s\n\n", description)
		}
		steps := strings.TrimSpace(triage.Steps)
		if steps == "" {
			steps = generateBountySteps(finding)
		}
		if steps != "" {
			fmt.Fprintf(&b, "#### Steps to Reproduce\n\n%s\n\n", steps)
		}
		if triage.ProofOfConcept != "" {
			fmt.Fprintf(&b, "#### Proof of Concept\n\n%s\n\n", triage.ProofOfConcept)
		}
		if len(triage.Validations) > 0 {
			b.WriteString("#### Validation History\n\n")
			for _, validation := range triage.Validations {
				fmt.Fprintf(&b, "- %s — **%s** (%s): %s", validation.At.UTC().Format(time.RFC3339), validation.Status, validation.Kind, validation.Summary)
				if validation.SHA256 != "" {
					fmt.Fprintf(&b, " (evidence `%s`, sha256 `%s`)", validation.EvidenceID, validation.SHA256)
				}
				b.WriteString("\n")
				if validation.Request != "" {
					fmt.Fprintf(&b, "\n  Request:\n\n  ```http\n  %s\n  ```\n", strings.ReplaceAll(strings.TrimSpace(validation.Request), "\n", "\n  "))
				}
				if validation.Response != "" {
					fmt.Fprintf(&b, "\n  Response:\n\n  ```\n  %s\n  ```\n", strings.ReplaceAll(truncateText(RedactSecrets(validation.Response), 1200), "\n", "\n  "))
				}
				b.WriteString("\n")
			}
		}
		if len(finding.EvidenceIDs) > 0 {
			b.WriteString("#### Evidence\n\n")
			for _, id := range finding.EvidenceIDs {
				ev, ok := evidence[id]
				if !ok {
					continue
				}
				fmt.Fprintf(&b, "<details><summary>Evidence %s — %s (sha256 %s)</summary>\n\n```\n%s\n```\n\n</details>\n\n", ev.ID, ev.Summary, ev.SHA256, ev.Excerpt)
			}
		}
		if finding.Remediation != "" {
			fmt.Fprintf(&b, "#### Remediation\n\n%s\n\n", finding.Remediation)
		}
		if len(finding.References) > 0 {
			b.WriteString("#### References\n\n")
			for _, ref := range finding.References {
				fmt.Fprintf(&b, "- %s\n", ref)
			}
			b.WriteString("\n")
		}
		if triage.Notes != "" {
			fmt.Fprintf(&b, "#### Internal Notes (remove before submitting)\n\n%s\n\n", triage.Notes)
		}
	}
	return b.String()
}

func generateBountySteps(finding Finding) string {
	location := strings.TrimSpace(finding.MatchedAtOrTarget())
	if location == "" {
		return ""
	}
	steps := fmt.Sprintf("1. Send a request to `%s`.\n", location)
	if finding.Template != "" {
		steps += fmt.Sprintf("2. Observe the response matching `%s`.\n", finding.Template)
	} else {
		steps += "2. Observe the recorded response described in the evidence below.\n"
	}
	if finding.EvidenceIDs != nil {
		steps += "3. Compare the response with the hashed evidence excerpt to confirm the observation.\n"
	}
	return steps
}

// RenderBountyHTML renders the bounty report as a standalone HTML document.
func RenderBountyHTML(run Run, program Program, records map[string]TriageRecord) (string, error) {
	markdown := RenderBountyMarkdown(run, program, records)
	var body bytes.Buffer
	if err := goldmark.New().Convert([]byte(markdown), &body); err != nil {
		return "", fmt.Errorf("rendering bounty report HTML: %w", err)
	}
	title := strings.TrimSpace(program.Name)
	if title == "" {
		title = "Atlas Bug Bounty Report"
	}
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	fmt.Fprintf(&b, "<title>%s</title>\n", html.EscapeString(title))
	b.WriteString(`<style>
:root { color-scheme: light dark; }
body { margin: 0; padding: 32px 20px; font: 14px/1.6 system-ui, -apple-system, "Segoe UI", sans-serif; background: #f6f7f9; color: #16181d; }
main { max-width: 960px; margin: 0 auto; background: #fff; border: 1px solid #dfe3ea; border-radius: 12px; padding: 28px 34px; }
h1 { font-size: 26px; margin-top: 0; } h2 { font-size: 20px; margin-top: 32px; border-bottom: 1px solid #e5e7eb; padding-bottom: 6px; }
h3 { font-size: 17px; margin-top: 28px; } h4 { font-size: 14px; margin: 18px 0 6px; }
table { border-collapse: collapse; width: 100%; margin: 10px 0 18px; font-size: 13px; }
th, td { border: 1px solid #dfe3ea; padding: 6px 10px; text-align: left; vertical-align: top; overflow-wrap: anywhere; }
th { background: #f2f4f7; width: 160px; }
code { background: #f2f4f7; padding: 1px 4px; border-radius: 4px; font: 12px ui-monospace, Consolas, monospace; }
pre { background: #f2f4f7; border: 1px solid #e1e5ec; border-radius: 6px; padding: 10px 12px; overflow: auto; font: 12px/1.45 ui-monospace, Consolas, monospace; white-space: pre-wrap; overflow-wrap: anywhere; }
details { margin: 8px 0; } summary { cursor: pointer; color: #374151; }
@media print { body { background: #fff; padding: 0; } main { border: 0; padding: 0; } details { display: block; } }
</style>
</head>
<body>
<main>
`)
	b.WriteString(body.String())
	b.WriteString("</main>\n</body>\n</html>\n")
	return b.String(), nil
}
