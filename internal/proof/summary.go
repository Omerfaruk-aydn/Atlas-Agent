package proof

import (
	"fmt"
	"strings"
	"time"
)

// RenderSummaryMarkdown formats a certificate (and an optional verification
// report) as a compact GitHub-flavored markdown card suitable for a pull
// request description or comment.
func RenderSummaryMarkdown(c *Certificate, rep *VerifyReport) string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Proof-Carrying Change Summary\n\n")

	statusLine := summaryBadge(c, rep)
	fmt.Fprintf(&b, "**Status:** %s\n\n", statusLine)

	b.WriteString("| Field | Value |\n")
	b.WriteString("| --- | --- |\n")
	fmt.Fprintf(&b, "| Tree | `%s` |\n", shortHash(c.Subject.Tree))
	baseLabel := shortHash(c.Subject.Base)
	if c.Subject.BaseRef != "" && c.Subject.BaseRef != c.Subject.Base {
		baseLabel = fmt.Sprintf("`%s` (`%s`)", c.Subject.BaseRef, shortHash(c.Subject.Base))
	} else {
		baseLabel = fmt.Sprintf("`%s`", baseLabel)
	}
	fmt.Fprintf(&b, "| Base | %s |\n", baseLabel)
	fmt.Fprintf(&b, "| Changed files | %d |\n", len(c.Subject.Files))
	fmt.Fprintf(&b, "| Signature | %s |\n", signatureSummary(c, rep))
	if !c.CreatedAt.IsZero() {
		fmt.Fprintf(&b, "| Certified at | `%s` |\n", c.CreatedAt.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "| Claims | %d total (%d pass, %d warn, %d fail) |\n",
		c.Summary.Claims, c.Summary.Pass, c.Summary.Warn, c.Summary.Fail)

	if len(c.Claims) > 0 {
		b.WriteString("\n### Claims\n\n")
		if rep != nil && len(rep.Claims) > 0 {
			b.WriteString("| Claim | Kind | Recorded | Verified | Statement |\n")
			b.WriteString("| --- | --- | --- | --- | --- |\n")
			verified := make(map[string]ClaimCheck, len(rep.Claims))
			for _, cc := range rep.Claims {
				verified[cc.ID] = cc
			}
			for _, cl := range c.Claims {
				vStatus := "-"
				if cc, ok := verified[cl.ID]; ok {
					vStatus = string(cc.Status)
				}
				fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s | %s |\n",
					escapeMD(cl.ID), escapeMD(string(cl.Kind)), strings.ToUpper(string(cl.Result)), vStatus, escapeMD(cl.Statement))
			}
		} else {
			b.WriteString("| Claim | Kind | Result | Statement |\n")
			b.WriteString("| --- | --- | --- | --- |\n")
			for _, cl := range c.Claims {
				fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s |\n",
					escapeMD(cl.ID), escapeMD(string(cl.Kind)), strings.ToUpper(string(cl.Result)), escapeMD(cl.Statement))
			}
		}
	}

	if rep != nil && len(rep.Problems) > 0 {
		b.WriteString("\n### Verification Problems\n\n")
		for _, p := range rep.Problems {
			fmt.Fprintf(&b, "- %s\n", p)
		}
	}

	if len(c.Notes) > 0 {
		b.WriteString("\n### Notes\n\n")
		for _, note := range c.Notes {
			fmt.Fprintf(&b, "- %s\n", note)
		}
	}

	b.WriteString("\n> Re-verify locally or in CI with `atlas-agent proof verify`.\n")
	return b.String()
}

// FormatCertificate formats a certificate for terminal or tool output.
func FormatCertificate(c *Certificate) string {
	if c == nil {
		return "No certificate."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Certificate: %s v%d\n", c.Schema, c.Version)
	if !c.CreatedAt.IsZero() {
		fmt.Fprintf(&b, "Created:     %s (%s %s)\n", c.CreatedAt.UTC().Format(time.RFC3339), c.Generator.Name, c.Generator.Version)
	}
	fmt.Fprintf(&b, "Tree:        %s\n", c.Subject.Tree)
	if c.Subject.BaseRef != "" && c.Subject.BaseRef != c.Subject.Base {
		fmt.Fprintf(&b, "Base:        %s (%s)\n", c.Subject.Base, c.Subject.BaseRef)
	} else {
		fmt.Fprintf(&b, "Base:        %s\n", c.Subject.Base)
	}
	fmt.Fprintf(&b, "Files:       %d changed\n", len(c.Subject.Files))
	fmt.Fprintf(&b, "Signature:   %s\n", signatureSummary(c, nil))
	fmt.Fprintf(&b, "Summary:     %d claims (%d pass, %d warn, %d fail)\n",
		c.Summary.Claims, c.Summary.Pass, c.Summary.Warn, c.Summary.Fail)

	if len(c.Claims) > 0 {
		b.WriteString("\nClaims:\n")
		for _, cl := range c.Claims {
			fmt.Fprintf(&b, "  [%s] %s (%s): %s\n",
				strings.ToUpper(string(cl.Result)), cl.ID, cl.Kind, cl.Statement)
			for _, note := range cl.Notes {
				fmt.Fprintf(&b, "      note: %s\n", note)
			}
		}
	}
	if len(c.Notes) > 0 {
		b.WriteString("\nNotes:\n")
		for _, note := range c.Notes {
			fmt.Fprintf(&b, "  - %s\n", note)
		}
	}
	return b.String()
}

// FormatVerifyReport formats a verification report for terminal or tool output.
func FormatVerifyReport(rep *VerifyReport) string {
	if rep == nil {
		return "No verification report."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Verdict:     %s (exit %d)\n", rep.Verdict, rep.ExitCode)
	fmt.Fprintf(&b, "Certificate: %s\n", rep.Certificate)
	sigLine := string(rep.Signature.Status)
	if rep.Signature.Fingerprint != "" {
		sigLine += " (" + rep.Signature.Fingerprint + ")"
	}
	if rep.Signature.Pinned {
		if rep.Signature.Trusted {
			sigLine += " [trusted]"
		} else {
			sigLine += " [untrusted]"
		}
	}
	fmt.Fprintf(&b, "Signature:   %s\n", sigLine)
	if rep.Signature.Detail != "" {
		fmt.Fprintf(&b, "             %s\n", rep.Signature.Detail)
	}
	if rep.Tree.Bound {
		fmt.Fprintf(&b, "Tree:        BOUND (%s)\n", shortHash(rep.Tree.Current))
	} else {
		fmt.Fprintf(&b, "Tree:        DRIFTED (certified %s, current %s)\n",
			shortHash(rep.Tree.Certified), shortHash(rep.Tree.Current))
		for _, d := range rep.Tree.Drift {
			fmt.Fprintf(&b, "             drift: %s\n", d.Path)
		}
	}
	fmt.Fprintf(&b, "Claims:      %d pass, %d stale, %d fail\n", rep.Pass, rep.Stale, rep.Fail)

	if len(rep.Problems) > 0 {
		b.WriteString("\nProblems:\n")
		for _, p := range rep.Problems {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}
	if len(rep.Claims) > 0 {
		b.WriteString("\nClaims:\n")
		for _, cl := range rep.Claims {
			tag := string(cl.Status)
			if cl.Reran {
				tag += ", re-ran"
			}
			fmt.Fprintf(&b, "  [%s] %s (%s): %s\n", tag, cl.ID, cl.Kind, cl.Statement)
			for _, note := range cl.Notes {
				fmt.Fprintf(&b, "      note: %s\n", note)
			}
		}
	}
	return b.String()
}

func summaryBadge(c *Certificate, rep *VerifyReport) string {
	if rep != nil {
		return fmt.Sprintf("`%s` (%d pass, %d stale, %d fail)", rep.Verdict, rep.Pass, rep.Stale, rep.Fail)
	}
	switch {
	case c.Summary.Fail > 0:
		return fmt.Sprintf("`FAIL` (%d fail, %d warn, %d pass)", c.Summary.Fail, c.Summary.Warn, c.Summary.Pass)
	case c.Summary.Warn > 0:
		return fmt.Sprintf("`WARN` (%d warn, %d pass)", c.Summary.Warn, c.Summary.Pass)
	default:
		return fmt.Sprintf("`PASS` (%d pass)", c.Summary.Pass)
	}
}

func signatureSummary(c *Certificate, rep *VerifyReport) string {
	if rep != nil {
		if rep.Signature.Fingerprint != "" {
			return fmt.Sprintf("`%s` (`%s`)", rep.Signature.Status, shortFingerprint(rep.Signature.Fingerprint))
		}
		return fmt.Sprintf("`%s`", rep.Signature.Status)
	}
	if c.Unsigned() {
		return "unsigned (`algorithm: none`)"
	}
	return fmt.Sprintf("`ed25519` (`%s`)", shortFingerprint(c.Signature.KeyFingerprint))
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func shortFingerprint(fp string) string {
	if len(fp) > 23 {
		return fp[:23] + "..."
	}
	return fp
}

func escapeMD(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}
