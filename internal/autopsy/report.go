package autopsy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/errmemory"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ruleevidence"
)

const (
	autopsyDirName = "autopsy"
	reportJSONFile = "report.json"
	reportMDFile   = "report.md"
)

var autopsyIDPattern = regexp.MustCompile(`^autopsy-[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// ReportDir returns the directory for an autopsy report under
// <repoRoot>/.atlas/autopsy/<id>/.
func ReportDir(repoRoot, id string) (string, error) {
	if !autopsyIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid autopsy id %q", id)
	}
	return filepath.Join(repoRoot, ".atlas", autopsyDirName, id), nil
}

// SaveReport writes both report.json and report.md atomically under
// <repoRoot>/.atlas/autopsy/<id>/ and updates the report's path fields.
func SaveReport(repoRoot string, rep *Report) error {
	if rep == nil {
		return errors.New("report is nil")
	}
	dir, err := ReportDir(repoRoot, rep.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create autopsy report directory: %w", err)
	}
	jsonPath := filepath.Join(dir, reportJSONFile)
	mdPath := filepath.Join(dir, reportMDFile)
	rep.ReportJSONPath = jsonPath
	rep.ReportMDPath = mdPath

	jsonBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal autopsy report json: %w", err)
	}
	if err := writeAtomic(jsonPath, jsonBytes); err != nil {
		return fmt.Errorf("write autopsy report json: %w", err)
	}
	md := RenderMarkdown(*rep)
	if err := writeAtomic(mdPath, []byte(md)); err != nil {
		return fmt.Errorf("write autopsy report markdown: %w", err)
	}
	return nil
}

// LoadReport reads a persisted report from <repoRoot>/.atlas/autopsy/<id>/.
func LoadReport(repoRoot, id string) (*Report, error) {
	dir, err := ReportDir(repoRoot, id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, reportJSONFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("autopsy %s not found", id)
	}
	if err != nil {
		return nil, fmt.Errorf("read autopsy report: %w", err)
	}
	var rep Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("autopsy %s report is corrupt: %w", id, err)
	}
	return &rep, nil
}

// StoreLessons records the verified incident signature and root-cause fix to
// .atlas/errors.json via errmemory.Learn so future turns recognize the error.
func StoreLessons(repoRoot string, rep *Report) error {
	if rep == nil || repoRoot == "" {
		return nil
	}
	sig := rep.Incident.Signature.Canonical
	if sig == "" {
		return nil
	}
	example := strings.TrimSpace(rep.Incident.ErrorType + ": " + rep.Incident.Message)
	if example == ":" || example == "" {
		example = sig
	}
	var fixes []string
	if strings.TrimSpace(rep.RootCause.Summary) != "" {
		fixes = append(fixes, "Root cause: "+strings.TrimSpace(rep.RootCause.Summary))
	}
	if rep.RegressionTest.Path != "" {
		fixes = append(fixes, "Regression test: "+rep.RegressionTest.Path)
	}
	if len(fixes) == 0 && len(rep.ChangedFiles) > 0 {
		fixes = append(fixes, "Fixed in: "+strings.Join(rep.ChangedFiles, ", "))
	}
	if len(fixes) == 0 {
		return nil
	}

	sessionID := rep.SessionID
	if sessionID == "" {
		sessionID = rep.ID
	}
	origin := ruleevidence.Origin{
		Session:   sessionID,
		Sequence:  max(1, len(rep.Timeline)),
		Signature: sig,
		At:        time.Now().UTC().UnixMilli(),
	}
	if err := errmemory.Learn(repoRoot, sig, example, rep.Reproduction.Command, fixes, rep.ChangedFiles, origin); err != nil {
		return err
	}
	rep.LessonsStored = true
	return nil
}

// RenderMarkdown formats a complete, human-readable Markdown autopsy report.
func RenderMarkdown(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Incident Autopsy: %s\n\n", r.ID)
	fmt.Fprintf(&b, "- **Status:** %s\n", r.Status)
	fmt.Fprintf(&b, "- **Created:** %s\n", r.CreatedAt.UTC().Format(time.RFC3339))
	if r.CompletedAt != nil {
		fmt.Fprintf(&b, "- **Completed:** %s\n", r.CompletedAt.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "- **Incident Format:** %s", r.Incident.Format)
	if r.Incident.Flagged {
		b.WriteString(" (FLAGGED: unrecognized or partial format)")
	}
	b.WriteString("\n")
	if r.Incident.Signature.Canonical != "" {
		fmt.Fprintf(&b, "- **Error Signature:** `%s`\n", r.Incident.Signature.Canonical)
	}
	if r.SwarmSessionID != "" {
		fmt.Fprintf(&b, "- **Swarm Session:** `%s`\n", r.SwarmSessionID)
	}
	fmt.Fprintf(&b, "- **Lessons Stored to errmemory:** %t\n", r.LessonsStored)
	if r.Error != "" {
		fmt.Fprintf(&b, "- **Error:** %s\n", r.Error)
	}

	// Incident summary.
	b.WriteString("\n## Incident\n\n")
	if r.Incident.ErrorType != "" {
		fmt.Fprintf(&b, "- **Error Type:** `%s`\n", r.Incident.ErrorType)
	}
	if r.Incident.Message != "" {
		fmt.Fprintf(&b, "- **Message:** %s\n", r.Incident.Message)
	}
	if len(r.Incident.ParseWarnings) > 0 {
		b.WriteString("- **Parse Warnings:**\n")
		for _, w := range r.Incident.ParseWarnings {
			fmt.Fprintf(&b, "  - %s\n", w)
		}
	}
	if len(r.Incident.Frames) > 0 {
		b.WriteString("\n### Stack Frames\n\n")
		for _, f := range r.Incident.Frames {
			tag := "external"
			path := f.File
			if f.InRepo {
				tag = "in-repo"
				path = f.RepoPath
			}
			sym := firstNonEmpty(f.Symbol, f.Function)
			fmt.Fprintf(&b, "- `[%s]` `%s:%d` %s\n", tag, path, f.Line, sym)
		}
	}

	// Timeline.
	b.WriteString("\n## Timeline\n\n")
	if len(r.Timeline) == 0 {
		b.WriteString("_No timeline events recorded._\n")
	} else {
		for _, ev := range r.Timeline {
			fmt.Fprintf(&b, "- `%s` **[%s]** %s", ev.Timestamp.UTC().Format(time.RFC3339), ev.Phase, ev.Summary)
			if ev.Details != "" {
				fmt.Fprintf(&b, " — %s", ev.Details)
			}
			b.WriteString("\n")
		}
	}

	// Reproduction.
	b.WriteString("\n## Reproduction\n\n")
	fmt.Fprintf(&b, "- **Verified:** %t\n", r.Reproduction.Verified)
	fmt.Fprintf(&b, "- **Attempts:** %d / %d\n", len(r.Reproduction.Attempts), r.Reproduction.MaxAttempts)
	if r.Reproduction.ReproFilePath != "" {
		fmt.Fprintf(&b, "- **Repro File:** `%s`\n", r.Reproduction.ReproFilePath)
	}
	if r.Reproduction.Command != "" {
		fmt.Fprintf(&b, "- **Command:** `%s`\n", r.Reproduction.Command)
	}
	for _, a := range r.Reproduction.Attempts {
		status := "unverified"
		if a.Verified {
			status = "VERIFIED"
		}
		fmt.Fprintf(&b, "- Attempt %d (%s, exit %d): %s\n", a.Attempt, status, a.ExitCode, a.SignatureMatch.Reason)
	}

	// Hypotheses.
	b.WriteString("\n## Hypotheses\n\n")
	if len(r.Hypotheses) == 0 {
		b.WriteString("_No hypotheses recorded._\n")
	} else {
		for _, h := range r.Hypotheses {
			fmt.Fprintf(&b, "### %s — %s (%s)\n\n", h.ID, h.Statement, h.Verdict)
			if h.Owner != "" {
				fmt.Fprintf(&b, "- **Owner:** %s\n", h.Owner)
			}
			if len(h.Evidence) > 0 {
				b.WriteString("- **Evidence:**\n")
				for _, ev := range h.Evidence {
					fmt.Fprintf(&b, "  - %s\n", ev)
				}
			}
			b.WriteString("\n")
		}
	}

	// Root cause.
	b.WriteString("## Root Cause\n\n")
	if r.RootCause.Summary == "" && r.RootCause.Explanation == "" {
		b.WriteString("_Root cause not yet confirmed._\n")
	} else {
		if r.RootCause.Summary != "" {
			fmt.Fprintf(&b, "%s\n\n", r.RootCause.Summary)
		}
		if r.RootCause.File != "" {
			fmt.Fprintf(&b, "- **Location:** `%s:%d`", r.RootCause.File, r.RootCause.Line)
			if r.RootCause.Symbol != "" {
				fmt.Fprintf(&b, " (`%s`)", r.RootCause.Symbol)
			}
			b.WriteString("\n")
		}
		if r.RootCause.Explanation != "" && r.RootCause.Explanation != r.RootCause.Summary {
			fmt.Fprintf(&b, "\n%s\n", r.RootCause.Explanation)
		}
	}

	// Fix diff.
	b.WriteString("\n## Fix Diff\n\n")
	if len(r.ChangedFiles) > 0 {
		fmt.Fprintf(&b, "Changed files: `%s`\n\n", strings.Join(r.ChangedFiles, "`, `"))
	}
	if strings.TrimSpace(r.FixDiff) == "" {
		b.WriteString("_No fix diff recorded._\n")
	} else {
		b.WriteString("```diff\n")
		b.WriteString(strings.TrimRight(r.FixDiff, "\n"))
		b.WriteString("\n```\n")
	}

	// Regression test & gate.
	b.WriteString("\n## Regression Test & Completion Gate\n\n")
	fmt.Fprintf(&b, "- **Regression Test Path:** `%s`\n", r.RegressionTest.Path)
	fmt.Fprintf(&b, "- **Regression Command:** `%s`\n", r.RegressionTest.Command)
	fmt.Fprintf(&b, "- **Regression Passed:** %t\n", r.RegressionTest.Passed)
	fmt.Fprintf(&b, "- **Gate Passed:** %t (repro=%t, existing_tests=%t, no_unrelated_changes=%t, verifier=%t)\n",
		r.Gate.Passed, r.Gate.ReproPassed, r.Gate.ExistingTestsPassed, r.Gate.NoUnrelatedChanges, r.Gate.VerifierPassed)
	for _, reason := range r.Gate.Reasons {
		fmt.Fprintf(&b, "  - Gate failure: %s\n", reason)
	}

	// Residual risk.
	b.WriteString("\n## Residual Risk\n\n")
	if len(r.ResidualRisk) == 0 {
		b.WriteString("- None identified.\n")
	} else {
		for _, risk := range r.ResidualRisk {
			fmt.Fprintf(&b, "- %s\n", risk)
		}
	}

	return b.String()
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
