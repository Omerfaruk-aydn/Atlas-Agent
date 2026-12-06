package proof

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/invariantforge"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/securityaudit"
)

// SecurityData summarizes a security audit report.
type SecurityData struct {
	Scope       string            `json:"scope,omitempty"`
	GeneratedAt time.Time         `json:"generated_at"`
	Confirmed   int               `json:"confirmed"`
	Fixed       int               `json:"fixed"`
	FixFailed   int               `json:"fix_failed"`
	Unconfirmed int               `json:"unconfirmed"`
	Open        []SecurityFinding `json:"open"`
	Regressions []string          `json:"regressions,omitempty"`
	Limits      []string          `json:"limits,omitempty"`
}

// SecurityFinding is a confirmed finding that is still open.
type SecurityFinding struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	CWE      string `json:"cwe"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Status   string `json:"status"`
}

func (c *collector) collectSecurity() error {
	choice := strings.TrimSpace(c.opts.SecurityReport)
	if choice == "none" {
		return nil
	}
	path := choice
	explicit := path != ""
	if !explicit {
		path = filepath.Join(securityaudit.DefaultStateDir(c.snap.root), "report.json")
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(c.snap.root, filepath.FromSlash(path))
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read security report: %w", err)
	}
	var report securityaudit.Report
	if err := json.Unmarshal(raw, &report); err != nil {
		return fmt.Errorf("security report %s is not valid JSON: %w", path, err)
	}
	data := SecurityData{
		Scope: report.Scope, GeneratedAt: report.GeneratedAt.UTC().Truncate(time.Second),
		Confirmed: report.Count(securityaudit.StatusConfirmed), Fixed: report.Count(securityaudit.StatusFixed),
		FixFailed: report.Count(securityaudit.StatusFixFailed), Unconfirmed: report.Count(securityaudit.StatusUnconfirmed),
		Open: []SecurityFinding{}, Regressions: report.Regressions,
	}
	for _, f := range report.Blocking(securityaudit.SeverityInfo) {
		data.Open = append(data.Open, SecurityFinding{ID: f.ID, Title: f.Title, Severity: string(f.Severity), CWE: f.CWE, File: f.File, Line: f.Line, Status: string(f.Status)})
	}
	for i, note := range report.Notes {
		if i == 5 {
			break
		}
		data.Limits = append(data.Limits, note)
	}
	result := ResultPass
	var notes []string
	switch {
	case len(data.Open) > 0 || len(data.Regressions) > 0:
		result = ResultFail
		notes = append(notes, fmt.Sprintf("%d confirmed finding(s) are open and %d regression(s) followed a fix", len(data.Open), len(data.Regressions)))
	case data.Unconfirmed > 0:
		result = ResultWarn
		notes = append(notes, fmt.Sprintf("%d unconfirmed lead(s) were not demonstrated by a failing proof test", data.Unconfirmed))
	}
	if newest := c.newestChange(); !newest.IsZero() && report.GeneratedAt.Before(newest) {
		if result == ResultPass {
			result = ResultWarn
		}
		notes = append(notes, "the audit report is older than the newest changed file; run the audit again")
	}
	rel := relToRoot(c.snap.root, path)
	c.add(Claim{
		ID:        "security-audit",
		Kind:      KindSecurity,
		Statement: fmt.Sprintf("No confirmed security finding is open (%d confirmed, %d fixed, %d unconfirmed)", data.Confirmed+data.FixFailed, data.Fixed, data.Unconfirmed),
		Result:    result,
		Data:      mustJSON(data),
		Evidence:  []Evidence{{Type: EvidenceArtifact, Path: rel, Source: "security audit report", Digest: DigestBytes(raw)}},
		Notes:     notes,
	})
	return nil
}

// InvariantData summarizes an invariant forge run (consumed read-only from
// the forge's stable report, schema version 1).
type InvariantData struct {
	RunID         string              `json:"run_id"`
	Status        string              `json:"status"`
	SchemaVersion int                 `json:"schema_version"`
	Functions     []InvariantFunction `json:"functions"`
	Invariants    int                 `json:"invariants"`
	TestsAdded    int                 `json:"tests_added"`
	MutantsTotal  int                 `json:"mutants_total"`
	KilledBefore  int                 `json:"killed_before"`
	KilledAfter   int                 `json:"killed_after"`
	Findings      []InvariantFinding  `json:"findings"`
	Warnings      int                 `json:"warnings"`
}

// InvariantFunction is one function's mutation result.
type InvariantFunction struct {
	Function     string `json:"function"`
	File         string `json:"file"`
	MutantsTotal int    `json:"mutants_total"`
	KilledBefore int    `json:"killed_before"`
	KilledAfter  int    `json:"killed_after"`
	Survived     int    `json:"survived"`
	TestsAdded   int    `json:"tests_added"`
}

// InvariantFinding is an invariant that failed on the original code.
type InvariantFinding struct {
	Function    string `json:"function"`
	InvariantID string `json:"invariant_id"`
	Description string `json:"description"`
}

func (c *collector) collectInvariants() error {
	choice := strings.TrimSpace(c.opts.Invariants)
	if choice == "none" {
		return nil
	}
	var report *invariantforge.Report
	if choice != "" {
		rep, err := invariantforge.LoadReport(c.snap.root, choice)
		if err != nil {
			return fmt.Errorf("load invariant forge run %s: %w", choice, err)
		}
		report = rep
	} else {
		for _, id := range invariantforge.ListRuns(c.snap.root) {
			rep, err := invariantforge.LoadReport(c.snap.root, id)
			if err != nil {
				continue
			}
			if slices.ContainsFunc(rep.Functions, func(fn invariantforge.FunctionResult) bool { return c.changed(filepath.ToSlash(fn.File)) }) {
				report = rep
			}
			break // Only the newest run is considered; an older one describes older code.
		}
		if report == nil {
			return nil
		}
	}
	reportPath := filepath.Join(c.snap.root, AtlasDir, "invariants", report.ID, "report.json")
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		return fmt.Errorf("read invariant forge report: %w", err)
	}
	data := InvariantData{
		RunID: report.ID, Status: report.Status, SchemaVersion: report.SchemaVersion,
		Functions: []InvariantFunction{}, Findings: []InvariantFinding{},
		Invariants: report.Summary.Invariants, TestsAdded: report.Summary.TestsAdded,
		MutantsTotal: report.Summary.MutantsTotal, KilledBefore: report.Summary.KilledBefore, KilledAfter: report.Summary.KilledAfter,
		Warnings: len(report.Warnings),
	}
	subjects := map[string]bool{}
	survived := 0
	for _, fn := range report.Functions {
		file := filepath.ToSlash(fn.File)
		data.Functions = append(data.Functions, InvariantFunction{
			Function: fn.Function, File: file, MutantsTotal: fn.MutantsTotal, KilledBefore: fn.KilledBefore,
			KilledAfter: fn.KilledAfter, Survived: len(fn.Survived), TestsAdded: len(fn.TestsAdded),
		})
		survived += len(fn.Survived)
		if c.changed(file) {
			subjects[file] = true
		}
	}
	for _, f := range report.Findings {
		data.Findings = append(data.Findings, InvariantFinding{Function: f.Function, InvariantID: f.InvariantID, Description: f.Description})
	}
	result := ResultPass
	var notes []string
	switch {
	case len(data.Findings) > 0:
		result = ResultFail
		notes = append(notes, fmt.Sprintf("%d invariant(s) fail on the changed code: a bug or a wrong invariant", len(data.Findings)))
	case report.Status != "validated":
		result = ResultWarn
		notes = append(notes, "the forge run is "+report.Status+", not validated")
	case survived > 0:
		result = ResultWarn
		notes = append(notes, fmt.Sprintf("%d mutant(s) survived every test", survived))
	}
	finished := report.StartedAt.Add(time.Duration(report.DurationMS) * time.Millisecond)
	for _, file := range sortedKeys(subjects) {
		if info, err := os.Stat(filepath.Join(c.snap.root, filepath.FromSlash(file))); err == nil && info.ModTime().After(finished) {
			if result == ResultPass {
				result = ResultWarn
			}
			notes = append(notes, file+" changed after the forge run")
		}
	}
	c.add(Claim{
		ID:   "invariants:" + report.ID,
		Kind: KindInvariants,
		Statement: fmt.Sprintf("Derived invariants hold for %d changed function(s); mutants killed %d -> %d of %d",
			len(data.Functions), data.KilledBefore, data.KilledAfter, data.MutantsTotal),
		Result:   result,
		Subjects: sortedKeys(subjects),
		Data:     mustJSON(data),
		Evidence: []Evidence{{Type: EvidenceArtifact, Path: relToRoot(c.snap.root, reportPath), Source: "invariant forge report", Digest: DigestBytes(raw)}},
		Notes:    notes,
	})
	return nil
}

// newestChange returns the newest modification time of a changed file on
// disk. File times are a heuristic used only to warn about reports that
// predate the change; they never decide a pass.
func (c *collector) newestChange() time.Time {
	var newest time.Time
	for _, f := range c.snap.present() {
		info, err := os.Stat(filepath.Join(c.snap.root, filepath.FromSlash(f.Path)))
		if err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

func relToRoot(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
