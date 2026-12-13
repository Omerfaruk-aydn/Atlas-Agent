package tools

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codeintel"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secrets"
)

// SecurityGateMode controls how write, edit, and multiedit respond to newly
// introduced secrets or high/critical SAST vulnerabilities.
type SecurityGateMode string

const (
	// SecurityGateModeEnforce blocks writes that introduce high-confidence
	// secrets or critical vulnerabilities, and warns on high-severity SAST
	// findings.
	SecurityGateModeEnforce SecurityGateMode = "enforce"
	// SecurityGateModeWarn allows the write and appends a warning block.
	SecurityGateModeWarn SecurityGateMode = "warn"
	// SecurityGateModeOff disables the real-time gate.
	SecurityGateModeOff SecurityGateMode = "off"
)

type securityGateModeKey struct{}

// WithSecurityGateMode sets the real-time security gate mode on ctx.
func WithSecurityGateMode(ctx context.Context, mode SecurityGateMode) context.Context {
	return context.WithValue(ctx, securityGateModeKey{}, mode)
}

func resolveSecurityGateMode(ctx context.Context) SecurityGateMode {
	if mode, ok := ctx.Value(securityGateModeKey{}).(SecurityGateMode); ok && mode != "" {
		return mode
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ATLAS_SECURITY_GATE"))) {
	case string(SecurityGateModeOff), "false", "0":
		return SecurityGateModeOff
	case string(SecurityGateModeWarn):
		return SecurityGateModeWarn
	default:
		return SecurityGateModeEnforce
	}
}

type securityGateResult struct {
	Blocked      bool
	BlockMessage string
	WarningBlock string
}

// checkSecurityGate inspects only the lines newly added or modified between
// oldContent and newContent so pre-existing issues in untouched parts of a
// file never block unrelated edits.
func checkSecurityGate(ctx context.Context, filePath, oldContent, newContent string) securityGateResult {
	mode := resolveSecurityGateMode(ctx)
	if mode == SecurityGateModeOff || strings.TrimSpace(newContent) == "" {
		return securityGateResult{}
	}

	added := addedLineNumbers(oldContent, newContent)
	if len(added) == 0 {
		return securityGateResult{}
	}

	var blockingItems []string
	var warningItems []string

	// 1. High-confidence secrets on newly added lines.
	secretFindings := secrets.ScanText(filePath, newContent, secrets.Options{
		MinConfidence: secrets.ConfidenceHigh,
	})
	for _, sf := range secretFindings {
		if !added[sf.Line] {
			continue
		}
		item := fmt.Sprintf("- [SECRET | %s] %s:%d (%s) — remove secret or mark intentional fixture with `atlas:allow-secret`",
			sf.Rule, filePath, sf.Line, sf.Redacted)
		if mode == SecurityGateModeEnforce {
			blockingItems = append(blockingItems, item)
		} else {
			warningItems = append(warningItems, item)
		}
	}

	// 2. High and critical SAST findings on newly added lines.
	sastFindings := codeintel.SecurityScanContent(filePath, []byte(newContent), codeintel.SecurityScanOptions{
		IncludeTests: false,
		MinSeverity:  "high",
	})
	for _, vf := range sastFindings {
		if !added[vf.Line] {
			continue
		}
		meta := strings.ToUpper(vf.Severity)
		if vf.CWE != "" {
			meta += " | " + vf.CWE
		}
		item := fmt.Sprintf("- [%s | %s] %s:%d — %s", meta, vf.Kind, filePath, vf.Line, vf.Message)
		if vf.Remediation != "" {
			item += " Fix: " + vf.Remediation
		}
		if mode == SecurityGateModeEnforce && strings.EqualFold(vf.Severity, "critical") {
			blockingItems = append(blockingItems, item)
		} else {
			warningItems = append(warningItems, item)
		}
	}

	var res securityGateResult
	if len(blockingItems) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "Blocked by real-time security gate (%d critical/secret finding(s) in newly added lines of %s):\n", len(blockingItems), filePath)
		for _, item := range blockingItems {
			b.WriteString(item + "\n")
		}
		b.WriteString("Fix the issue(s) before writing, or add `atlas:ignore-security` / `atlas:allow-secret` on the exact line if this is an intentional safe fixture.")
		res.Blocked = true
		res.BlockMessage = b.String()
		return res
	}

	if len(warningItems) > 0 {
		var b strings.Builder
		b.WriteString("\n<security_gate_warning>\n")
		fmt.Fprintf(&b, "Security gate flagged %d issue(s) in newly written lines of %s:\n", len(warningItems), filePath)
		for _, item := range warningItems {
			b.WriteString(item + "\n")
		}
		b.WriteString("</security_gate_warning>")
		res.WarningBlock = b.String()
	}

	return res
}

// addedLineNumbers returns the 1-based line numbers in newContent that are not
// matched by unchanged lines from oldContent.
func addedLineNumbers(oldContent, newContent string) map[int]bool {
	newNorm := strings.ReplaceAll(newContent, "\r\n", "\n")
	newLines := strings.Split(newNorm, "\n")

	added := make(map[int]bool)
	if oldContent == "" {
		for i := range newLines {
			added[i+1] = true
		}
		return added
	}

	oldNorm := strings.ReplaceAll(oldContent, "\r\n", "\n")
	oldLines := strings.Split(oldNorm, "\n")

	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}

	oldMid := oldLines[prefix : len(oldLines)-suffix]
	newMid := newLines[prefix : len(newLines)-suffix]
	if len(newMid) == 0 {
		return added
	}
	if len(oldMid) == 0 {
		for i := range newMid {
			added[prefix+i+1] = true
		}
		return added
	}

	// Exact LCS for normal edit windows; count-based fallback for massive rewrites.
	if len(oldMid)*len(newMid) > 250000 {
		oldCounts := make(map[string]int, len(oldMid))
		for _, l := range oldMid {
			oldCounts[l]++
		}
		for i, l := range newMid {
			if oldCounts[l] > 0 {
				oldCounts[l]--
				continue
			}
			added[prefix+i+1] = true
		}
		return added
	}

	m, n := len(oldMid), len(newMid)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldMid[i] == newMid[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	matchedNew := make([]bool, n)
	i, j := 0, 0
	for i < m && j < n {
		if oldMid[i] == newMid[j] {
			matchedNew[j] = true
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			i++
		} else {
			j++
		}
	}

	for j := range newMid {
		if !matchedNew[j] {
			added[prefix+j+1] = true
		}
	}
	return added
}
