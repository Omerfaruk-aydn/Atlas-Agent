package tools

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	distillMinBytes     = 2048
	distillMinLines     = 25
	distillLogSaveBytes = 4096
	maxViteSampleAssets = 3
)

var (
	reGoTestPkgLine  = regexp.MustCompile(`^(?:ok|\?)\s+\S+\s+(?:\d+(?:\.\d+)?s|\(cached\)|\[no test files\])`)
	reGoFailPkgLine  = regexp.MustCompile(`^FAIL\s+\S+`)
	reViteHeaderLine = regexp.MustCompile(`^vite v\d+\.\d+`)
	reViteBuiltLine  = regexp.MustCompile(`^[✓✔]\s+built in\s+`)
	reViteAssetLine  = regexp.MustCompile(`^\s*(\S.*?)\s+([\d,]+\.\d+|\d+)\s+kB(?:\s+│\s+gzip:\s+[\d,]+\.\d+\s+kB)?\s*$`)
	reLintDiagLine   = regexp.MustCompile(`^\s*([^\s:]+):(\d+)(?::(\d+))?:\s+(.+)$`)
)

// distillCommandOutput summarizes noisy structured tool output (Go test,
// Vitest/Jest/Node test, Vite builds, repetitive lint diagnostics) while
// preserving 100% of failure blocks, warnings, stack traces, and summaries.
func distillCommandOutput(stdout, stderr string) (kind, outStdout, outStderr string, ok bool) {
	if len(stdout) < distillMinBytes || strings.Count(stdout, "\n") < distillMinLines {
		return "", stdout, stderr, false
	}
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")

	type distiller struct {
		name string
		fn   func([]string) (string, bool)
	}
	for _, d := range []distiller{
		{"go test", distillGoTest},
		{"test runner", distillJSTest},
		{"vite build", distillViteBuild},
		{"lint diagnostics", distillLintOutput},
	} {
		distilled, matched := d.fn(lines)
		if !matched {
			continue
		}
		// Require at least 30% compression so short/mostly-failing logs stay verbatim.
		if len(distilled)*10 > len(stdout)*7 {
			return "", stdout, stderr, false
		}
		return d.name, distilled, stderr, true
	}
	return "", stdout, stderr, false
}

// formatDistilledBashOutput calls spill-log archival cleanly without blocking on size.
func applyBashDistiller(root, stdout, stderr string) (string, string) {
	rawLines := strings.Count(stdout, "\n") + strings.Count(stderr, "\n")
	rawBytes := len(stdout) + len(stderr)
	kind, dOut, dErr, ok := distillCommandOutput(stdout, stderr)
	if !ok {
		return stdout, stderr
	}
	distilledLines := strings.Count(dOut, "\n")
	header := fmt.Sprintf("[Distilled %s output (%d -> %d lines).]\n", kind, rawLines, distilledLines)
	if root != "" && rawBytes >= distillLogSaveBytes {
		dir := filepath.Join(root, filepath.FromSlash(spillLogDir))
		if path, err := writeSpill(dir, stdout, stderr); err == nil {
			pruneSpills(dir)
			rel := filepath.ToSlash(filepath.Join(spillLogDir, filepath.Base(path)))
			header = fmt.Sprintf("%s%s (%d lines, %d KiB). Distilled %s summary (%d lines) follows.]\n",
				SpilledOutputMarker, rel, rawLines, rawBytes>>10, kind, distilledLines)
		}
	}
	return header + dOut, dErr
}

func distillGoTest(lines []string) (string, bool) {
	var (
		runCount, passTests, skipTests, failTests int
		okPkgs, noTestPkgs, failPkgs              int
		kept, runBuf                              []string
		inRun, inFail                             bool
	)
	flushBuf := func() {
		if len(runBuf) > 0 {
			kept = append(kept, runBuf...)
			runBuf = nil
		}
	}
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "=== RUN   "):
			runCount++
			inRun = true
			inFail = false
			runBuf = []string{line}
		case strings.HasPrefix(line, "=== PAUSE ") || strings.HasPrefix(line, "=== CONT  "):
			inRun = false
			inFail = false
			runBuf = nil
		case strings.HasPrefix(trim, "--- PASS:"):
			passTests++
			inRun = false
			inFail = false
			runBuf = nil
		case strings.HasPrefix(trim, "--- SKIP:"):
			skipTests++
			inRun = false
			inFail = false
			runBuf = nil
		case strings.HasPrefix(trim, "--- FAIL:"):
			failTests++
			flushBuf()
			inRun = false
			inFail = true
			kept = append(kept, line)
		case reGoTestPkgLine.MatchString(line):
			inRun = false
			inFail = false
			runBuf = nil
			if strings.HasPrefix(line, "?") {
				noTestPkgs++
			} else {
				okPkgs++
			}
		case reGoFailPkgLine.MatchString(line):
			failPkgs++
			flushBuf()
			inRun = false
			inFail = false
			kept = append(kept, line)
		case line == "PASS" || line == "FAIL":
			inRun = false
			inFail = false
			runBuf = nil
			kept = append(kept, line)
		default:
			if inFail {
				if trim != "" || (len(kept) > 0 && kept[len(kept)-1] != "") {
					kept = append(kept, line)
				}
			} else if inRun {
				runBuf = append(runBuf, line)
			} else if strings.Contains(line, "FAIL\t") ||
				strings.HasPrefix(trim, "panic:") || strings.HasPrefix(trim, "WARNING: DATA RACE") ||
				signalLine.MatchString(line) && !strings.HasPrefix(line, "ok ") {
				kept = append(kept, line)
			}
		}
	}
	if failTests > 0 || failPkgs > 0 {
		flushBuf()
	}
	if passTests+okPkgs < 3 && (runCount+passTests+okPkgs == 0) {
		return "", false
	}
	if passTests == 0 && okPkgs == 0 {
		return "", false
	}
	summary := fmt.Sprintf("go test summary: %d passed tests, %d skipped, %d failed; packages: %d ok, %d no-tests, %d failed",
		passTests, skipTests, failTests, okPkgs, noTestPkgs, failPkgs)
	out := make([]string, 0, len(kept)+1)
	out = append(out, summary)
	out = append(out, kept...)
	return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n", true
}

func distillJSTest(lines []string) (string, bool) {
	var (
		passedCount int
		kept        []string
		hasRunner   bool
		inFail      bool
	)
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		isSummaryLine := strings.HasPrefix(trim, "Test Files") ||
			strings.HasPrefix(trim, "Tests ") ||
			strings.HasPrefix(trim, "Duration ") ||
			strings.HasPrefix(trim, "ℹ tests ") ||
			strings.HasPrefix(trim, "ℹ pass ") ||
			strings.HasPrefix(trim, "ℹ fail ") ||
			strings.HasPrefix(trim, "ℹ duration_ms ") ||
			strings.HasPrefix(trim, "Snapshots ")

		if strings.HasPrefix(trim, "Test Files") || strings.HasPrefix(trim, "ℹ tests ") || strings.HasPrefix(trim, "RUN  v") {
			hasRunner = true
		}

		switch {
		case isSummaryLine:
			inFail = false
			kept = append(kept, line)
		case strings.HasPrefix(trim, "✓ ") || strings.HasPrefix(trim, "✔ "):
			hasRunner = true
			passedCount++
			inFail = false
		case strings.HasPrefix(trim, "× ") || strings.HasPrefix(trim, "✖ ") ||
			strings.HasPrefix(trim, "FAIL ") || strings.HasPrefix(trim, "FAIL\t") ||
			strings.Contains(trim, "AssertionError") || strings.HasPrefix(trim, "⎯⎯⎯"):
			hasRunner = true
			inFail = true
			kept = append(kept, line)
		case inFail:
			kept = append(kept, line)
		case signalLine.MatchString(line) || strings.HasPrefix(trim, "RUN ") || strings.HasPrefix(trim, "stdout |") || strings.HasPrefix(trim, "stderr |"):
			kept = append(kept, line)
		}
	}
	if !hasRunner || passedCount < 10 {
		return "", false
	}
	summary := fmt.Sprintf("test runner summary: %d passing tests collapsed", passedCount)
	out := make([]string, 0, len(kept)+1)
	out = append(out, summary)
	out = append(out, kept...)
	return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n", true
}

func distillViteBuild(lines []string) (string, bool) {
	type asset struct {
		name string
		kb   string
		raw  string
	}
	var (
		hasViteHeader bool
		assets        []asset
		kept          []string
	)
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if reViteHeaderLine.MatchString(trim) {
			hasViteHeader = true
			kept = append(kept, line)
			continue
		}
		if reViteBuiltLine.MatchString(trim) {
			kept = append(kept, line)
			continue
		}
		if m := reViteAssetLine.FindStringSubmatch(line); len(m) == 3 {
			assets = append(assets, asset{name: m[1], kb: m[2] + " kB", raw: trim})
			continue
		}
		if trim != "" {
			kept = append(kept, line)
		}
	}
	if !hasViteHeader || len(assets) < 15 {
		return "", false
	}
	// Surface the largest tail assets (Vite sorts chunks ascending by size).
	start := max(0, len(assets)-maxViteSampleAssets)
	largest := make([]string, 0, len(assets)-start)
	for _, a := range assets[start:] {
		largest = append(largest, a.name+" ("+a.kb+")")
	}
	summary := fmt.Sprintf("vite assets summary: %d emitted files collapsed; largest: %s", len(assets), strings.Join(largest, ", "))
	kept = append(kept, summary)
	return strings.Join(kept, "\n") + "\n", true
}

func distillLintOutput(lines []string) (string, bool) {
	counts := map[string]int{}
	order := []string{}
	firstLoc := map[string]string{}
	var nonDiag []string
	totalDiags := 0

	for _, line := range lines {
		if m := reLintDiagLine.FindStringSubmatch(line); len(m) == 5 {
			totalDiags++
			msg := strings.TrimSpace(m[4])
			if counts[msg] == 0 {
				order = append(order, msg)
				firstLoc[msg] = m[1] + ":" + m[2]
			}
			counts[msg]++
			continue
		}
		if strings.TrimSpace(line) != "" {
			nonDiag = append(nonDiag, line)
		}
	}
	// Only summarize repetitive diagnostics (lots of instances of fewer distinct rules).
	if totalDiags < 25 || len(order)*2 > totalDiags {
		return "", false
	}
	sort.SliceStable(order, func(i, j int) bool {
		return counts[order[i]] > counts[order[j]]
	})
	var out []string
	out = append(out, fmt.Sprintf("lint summary: %d diagnostics grouped into %d unique messages", totalDiags, len(order)))
	for _, msg := range order[:min(len(order), 40)] {
		if counts[msg] > 1 {
			out = append(out, fmt.Sprintf("- [%dx] %s (first at %s)", counts[msg], msg, firstLoc[msg]))
		} else {
			out = append(out, fmt.Sprintf("- %s: %s", firstLoc[msg], msg))
		}
	}
	if len(order) > 40 {
		out = append(out, fmt.Sprintf("... (%d more unique diagnostics omitted)", len(order)-40))
	}
	out = append(out, nonDiag...)
	return strings.Join(out, "\n") + "\n", true
}
