package speccore

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// StatusSummary is the compact machine-readable view of a specification.
type StatusSummary struct {
	ID               string    `json:"id"`
	Version          int       `json:"version"`
	Status           Status    `json:"status"`
	Title            string    `json:"title"`
	Digest           string    `json:"digest"`
	Requirements     int       `json:"requirements"`
	Must             int       `json:"must"`
	Should           int       `json:"should"`
	May              int       `json:"may"`
	Decisions        int       `json:"decisions"`
	Approved         bool      `json:"approved"`
	ApprovedBy       string    `json:"approved_by,omitempty"`
	ApprovedMode     string    `json:"approved_mode,omitempty"`
	ReviewVerdict    string    `json:"review_verdict,omitempty"`
	Verified         bool      `json:"verified"`
	VerifiedAt       int64     `json:"verified_at,omitempty"`
	VerifiedBy       string    `json:"verified_by,omitempty"`
	Supersedes       string    `json:"supersedes,omitempty"`
	SupersededBy     string    `json:"superseded_by,omitempty"`
	LinkedPaths      int       `json:"linked_paths"`
	RevisionCount    int       `json:"revision_count,omitempty"`
	VerificationRuns int       `json:"verification_runs,omitempty"`
	Problems         []Problem `json:"problems,omitempty"`
}

// Summary builds the compact view used by tools, CLI and harness output.
func Summary(s *Spec) StatusSummary {
	if s == nil {
		return StatusSummary{}
	}
	sum := StatusSummary{
		ID: s.ID, Version: s.Version, Status: s.Status, Title: s.Title, Digest: s.Digest,
		Requirements: len(s.Requirements), Decisions: len(s.Decisions),
		Supersedes: s.Supersedes, SupersededBy: s.SupersededBy,
		RevisionCount: len(s.Revisions), VerificationRuns: len(s.Verifications),
	}
	paths := map[string]bool{}
	for _, r := range s.Requirements {
		switch r.Priority {
		case PriorityMust:
			sum.Must++
		case PriorityShould:
			sum.Should++
		case PriorityMay:
			sum.May++
		}
		for _, p := range r.Paths {
			paths[p] = true
		}
	}
	sum.LinkedPaths = len(paths)
	if a, ok := s.Approved(s.Digest); ok {
		sum.Approved, sum.ApprovedBy, sum.ApprovedMode = true, a.By, a.Mode
	}
	if r, ok := s.LatestReview(s.Digest); ok {
		sum.ReviewVerdict = r.Verdict
	}
	if v, ok := s.LatestVerification(s.Digest); ok {
		sum.Verified, sum.VerifiedAt, sum.VerifiedBy = true, v.At, v.By
	}
	sum.Problems = Lint(s)
	return sum
}

// RenderMarkdown renders the human-readable specification view.
func RenderMarkdown(s *Spec) string {
	if s == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", s.Title)
	fmt.Fprintf(&b, "- ID: `%s`\n- Version: %d\n- Status: **%s**\n- Digest: `%s`\n", s.ID, s.Version, s.Status, ShortDigest(s.Digest))
	if len(s.Owners) > 0 {
		fmt.Fprintf(&b, "- Owners: %s\n", strings.Join(s.Owners, ", "))
	}
	if len(s.Tags) > 0 {
		fmt.Fprintf(&b, "- Tags: %s\n", strings.Join(s.Tags, ", "))
	}
	if s.Supersedes != "" {
		fmt.Fprintf(&b, "- Supersedes: `%s`\n", s.Supersedes)
	}
	if s.SupersededBy != "" {
		fmt.Fprintf(&b, "- Superseded by: `%s`\n", s.SupersededBy)
	}
	if s.ClosureNote != "" {
		fmt.Fprintf(&b, "- Closure note: %s\n", s.ClosureNote)
	}
	b.WriteString("\n## Goal\n\n")
	b.WriteString(s.Goal + "\n")
	if s.Summary != "" {
		b.WriteString("\n" + s.Summary + "\n")
	}
	if len(s.NonGoals) > 0 {
		b.WriteString("\n## Non-goals\n\n")
		for _, ng := range s.NonGoals {
			fmt.Fprintf(&b, "- %s\n", ng)
		}
	}
	if len(s.Constraints) > 0 {
		b.WriteString("\n## Constraints\n\n")
		for _, c := range s.Constraints {
			fmt.Fprintf(&b, "- %s\n", c)
		}
	}
	b.WriteString("\n## Requirements\n")
	for _, r := range s.Requirements {
		writeRequirementMarkdown(&b, r)
	}
	if len(s.Decisions) > 0 {
		b.WriteString("\n## Decisions\n\n")
		for _, d := range s.Decisions {
			fmt.Fprintf(&b, "### %s: %s [%s]\n\n", d.ID, d.Title, d.Status)
			if d.Context != "" {
				fmt.Fprintf(&b, "- Context: %s\n", d.Context)
			}
			fmt.Fprintf(&b, "- Choice: %s\n", d.Choice)
			fmt.Fprintf(&b, "- Rationale: %s\n", d.Rationale)
			if len(d.Alternatives) > 0 {
				fmt.Fprintf(&b, "- Alternatives: %s\n", strings.Join(d.Alternatives, "; "))
			}
			if d.SupersededBy != "" {
				fmt.Fprintf(&b, "- Superseded by: %s\n", d.SupersededBy)
			}
			b.WriteString("\n")
		}
	}
	if len(s.Verify) > 0 {
		b.WriteString("\n## Contract verification\n\n")
		for _, cmd := range s.Verify {
			fmt.Fprintf(&b, "- `%s`\n", cmd)
		}
	}
	if len(s.Verifications) > 0 {
		b.WriteString("\n## Verification history\n\n")
		for _, v := range s.Verifications {
			fmt.Fprintf(&b, "- %s by %s (digest `%s`, %d evidence, %d files snapshotted)\n",
				formatUnix(v.At), fallback(v.By, "unknown"), ShortDigest(v.Digest), len(v.Evidence), len(v.Fingerprints))
			if v.Note != "" {
				fmt.Fprintf(&b, "  - Note: %s\n", v.Note)
			}
		}
	}
	if len(s.Reviews) > 0 {
		b.WriteString("\n## Reviews\n\n")
		for _, r := range s.Reviews {
			fmt.Fprintf(&b, "- %s by %s (digest `%s`)\n", r.Verdict, fallback(r.Reviewer, "unknown"), ShortDigest(r.Digest))
			for _, f := range r.Findings {
				fmt.Fprintf(&b, "  - %s\n", f)
			}
		}
	}
	if len(s.Approvals) > 0 {
		b.WriteString("\n## Approvals\n\n")
		for _, a := range s.Approvals {
			fmt.Fprintf(&b, "- by %s, mode %s (digest `%s`, %s)\n", a.By, fallback(a.Mode, ApprovalAlways), ShortDigest(a.Digest), formatUnix(a.At))
			if a.Note != "" {
				fmt.Fprintf(&b, "  - Note: %s\n", a.Note)
			}
		}
	}
	if len(s.Revisions) > 0 {
		b.WriteString("\n## Revisions\n\n")
		for _, r := range s.Revisions {
			fmt.Fprintf(&b, "- v%d (%s): %s\n", r.Version, formatUnix(r.At), r.Reason)
		}
	}
	return b.String()
}

func writeRequirementMarkdown(b *strings.Builder, r Requirement) {
	fmt.Fprintf(b, "\n### %s: %s (%s)\n\n", r.ID, fallback(r.Title, "Requirement"), r.Priority)
	b.WriteString(r.Text + "\n")
	if len(r.Acceptance) > 0 {
		b.WriteString("\nAcceptance criteria:\n")
		for _, a := range r.Acceptance {
			fmt.Fprintf(b, "- %s\n", a)
		}
	}
	if len(r.Verify) > 0 {
		b.WriteString("\nVerify:\n")
		for _, cmd := range r.Verify {
			fmt.Fprintf(b, "- `%s`\n", cmd)
		}
	}
	if len(r.Inspect) > 0 {
		b.WriteString("\nInspect:\n")
		for _, c := range r.Inspect {
			fmt.Fprintf(b, "- %s\n", c)
		}
	}
	if len(r.Paths) > 0 {
		fmt.Fprintf(b, "\nPaths: %s\n", strings.Join(r.Paths, ", "))
	}
	if len(r.DependsOn) > 0 {
		fmt.Fprintf(b, "\nDepends on: %s\n", strings.Join(r.DependsOn, ", "))
	}
	if r.Notes != "" {
		fmt.Fprintf(b, "\nNotes: %s\n", r.Notes)
	}
}

func fallback(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// PromptBlock renders a compact index of the project's active specifications
// for injection into the agent's dynamic context. It stays cheap: no drift
// hashing here; drift is computed on demand through the spec tool.
func PromptBlock(root string) string {
	specs, err := List(root)
	if err != nil || len(specs) == 0 {
		return ""
	}
	active := make([]*Spec, 0, len(specs))
	for _, s := range specs {
		if s.Status.Active() {
			active = append(active, s)
		}
	}
	if len(active) == 0 {
		return ""
	}
	sort.SliceStable(active, func(i, j int) bool { return active[i].UpdatedAt > active[j].UpdatedAt })
	if len(active) > 8 {
		active = active[:8]
	}
	var b strings.Builder
	b.WriteString("\n\n## Project specifications\n\n")
	b.WriteString("Living specifications live under .atlas/specs and outlive individual plans. Use the spec tool for details (show, lint, drift, trace); plan requirements should reuse the specification requirement IDs.\n")
	for _, s := range active {
		verified := ""
		if _, ok := s.LatestVerification(s.Digest); ok {
			verified = ", verified"
		}
		fmt.Fprintf(&b, "- %s v%d [%s] %s - %d requirements%s\n", s.ID, s.Version, s.Status, clipText(s.Title, 80), len(s.Requirements), verified)
	}
	return b.String()
}

func clipText(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "..."
}

// formatUnix renders a unix timestamp in UTC for deterministic Markdown.
func formatUnix(ts int64) string {
	if ts <= 0 {
		return "unknown time"
	}
	return time.Unix(ts, 0).UTC().Format(time.RFC3339)
}
