package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	subagentDistillThresholdBytes = 6000
	subagentDistillHeadBytes      = 1600
	subagentDistillMiddleBytes    = 1600
	subagentDistillTailBytes      = 1600
)

// distillSubagentReport condenses oversized (> 6 KB) subagent reports into a
// high-signal envelope (opening conclusion, extracted file/error/PASS/FAIL lines,
// closing summary) while archiving the full raw report under .atlas/logs/.
func distillSubagentReport(workingDir, agentName, report string) string {
	if len(report) <= subagentDistillThresholdBytes {
		return report
	}

	archivePath := archiveSubagentReport(workingDir, agentName, report)
	head := safeUTF8Prefix(report, subagentDistillHeadBytes)
	tail := safeUTF8Suffix(report, subagentDistillTailBytes)

	midStart := len(head)
	midEnd := len(report) - len(tail)
	var signalLines []string
	if midEnd > midStart {
		middle := report[midStart:midEnd]
		used := 0
		for _, line := range strings.Split(middle, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || !isSubagentSignalLine(trimmed) {
				continue
			}
			if used+len(trimmed)+1 > subagentDistillMiddleBytes {
				break
			}
			signalLines = append(signalLines, trimmed)
			used += len(trimmed) + 1
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<subagent_summary agent=%q original_bytes=%d>\n", agentName, len(report))
	b.WriteString(strings.TrimSpace(head))
	if len(signalLines) > 0 {
		b.WriteString("\n\n[Key findings / files / checks]\n")
		b.WriteString(strings.Join(signalLines, "\n"))
	}
	b.WriteString("\n\n[Conclusion]\n")
	b.WriteString(strings.TrimSpace(tail))
	if archivePath != "" {
		fmt.Fprintf(&b, "\n\nFull subagent report (%d bytes) archived at: %s (use view if you need verbatim details).", len(report), filepath.ToSlash(archivePath))
	} else {
		fmt.Fprintf(&b, "\n\n[%d bytes condensed]", len(report))
	}
	b.WriteString("\n</subagent_summary>")
	return b.String()
}

func archiveSubagentReport(workingDir, agentName, report string) string {
	if strings.TrimSpace(workingDir) == "" {
		return ""
	}
	dir := filepath.Join(workingDir, ".atlas", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, strings.TrimSpace(agentName))
	if safeName == "" {
		safeName = "worker"
	}
	path := filepath.Join(dir, fmt.Sprintf("subagent-%s-%d.md", safeName, time.Now().UTC().UnixNano()))
	if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
		return ""
	}
	return path
}

func isSubagentSignalLine(line string) bool {
	lower := strings.ToLower(line)
	for _, kw := range []string{
		"error", "fail", "panic", "warn", "pass", "ok ", "cwe-",
		".go:", ".ts:", ".tsx:", ".py:", ".rs:", "file://",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "##")
}

func safeUTF8Prefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}

func safeUTF8Suffix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && (s[start]&0xC0) == 0x80 {
		start++
	}
	return s[start:]
}
