package agent

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const maxAddedFunctionLines = 140

var (
	reSwallowedJSCatch    = regexp.MustCompile(`\bcatch\s*(?:\([^)]*\))?\s*\{\s*\}`)
	reSwallowedPyExcept   = regexp.MustCompile(`(?i)^\s*except(?:\s+[A-Za-z0-9_.,\s()]+)?:\s*pass\s*(?:#.*)?$`)
	reSwallowedGoErr      = regexp.MustCompile(`\bif\s+err\s*!=\s*nil\s*\{\s*\}`)
	reGoTimeSleep         = regexp.MustCompile(`\btime\.Sleep\s*\(`)
	reGoPanic             = regexp.MustCompile(`\bpanic\s*\(`)
	reFuncStartGo         = regexp.MustCompile(`^\s*func\s+`)
	reFuncStartTS         = regexp.MustCompile(`^\s*(?:export\s+)?(?:async\s+)?function\s+[A-Za-z0-9_]+\s*\(`)
	reFuncStartPy         = regexp.MustCompile(`^\s*(?:async\s+)?def\s+[A-Za-z0-9_]+\s*\(`)
	reFuncStartRust       = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?fn\s+[A-Za-z0-9_]+\s*[(<]`)
	reVerifyGoTestCmd     = regexp.MustCompile(`(?i)\bgo\s+(?:test|vet|build)\b`)
	reVerifyJSTestCmd     = regexp.MustCompile(`(?i)\b(?:tsc|vitest|jest|playwright|eslint|npm\s+(?:test|run\s+(?:test|build|typecheck|lint))|pnpm\s+(?:test|build|typecheck|lint)|bun\s+test)\b`)
	reVerifyPythonTestCmd = regexp.MustCompile(`(?i)\b(?:pytest|unittest|mypy|ruff|flake8|python\s+-m\s+(?:pytest|unittest|py_compile))\b`)
	reVerifyRustTestCmd   = regexp.MustCompile(`(?i)\bcargo\s+(?:test|check|clippy|build)\b`)
)

// craftsmanshipFindings checks newly added lines in non-test source files for
// engineering anti-patterns: swallowed errors, blocking sleeps/panics in
// library code, and oversized newly added single functions.
func craftsmanshipFindings(c fileChange) []string {
	if !c.exists || strings.IndexByte(c.after[:min(len(c.after), 8192)], 0) >= 0 {
		return nil
	}
	ext := strings.ToLower(path.Ext(c.path))
	if ext == ".md" || ext == ".txt" || ext == ".rst" || ext == ".adoc" || ext == ".json" || ext == ".yaml" || ext == ".yml" {
		return nil
	}
	if isTestFile(c.path, c.before) {
		return nil
	}

	added := addedLines(c.before, c.after)
	if len(added) == 0 {
		return nil
	}

	var out []string
	isGo := ext == ".go"
	isGoMain := isGo && strings.Contains(c.after, "package main")
	isJS := ext == ".js" || ext == ".jsx" || ext == ".ts" || ext == ".tsx" || ext == ".mjs" || ext == ".cjs"
	isPy := ext == ".py"

	funcStartLine := 0
	funcAddedCount := 0
	lastAddedLine := 0
	flushFunc := func() {
		if funcStartLine > 0 && funcAddedCount > maxAddedFunctionLines {
			out = append(out, fmt.Sprintf("%s:%d: newly added function spans %d lines (> %d); decompose into smaller single-purpose helpers",
				c.path, funcStartLine, funcAddedCount, maxAddedFunctionLines))
		}
		funcStartLine = 0
		funcAddedCount = 0
	}

	for _, line := range added {
		text := line.text
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || strings.Contains(strings.ToLower(text), "atlas:ignore-craft") {
			if line.n == lastAddedLine+1 && funcStartLine > 0 {
				funcAddedCount++
			}
			lastAddedLine = line.n
			continue
		}
		// Markers inside string literals (assertions that quote upstream
		// source text, for example) are data, not code patterns.
		code := stripQuotedLiterals(text)

		if isJS && reSwallowedJSCatch.MatchString(code) {
			out = append(out, fmt.Sprintf("%s:%d: swallowed error in empty catch block; handle, log, or rethrow with context", c.path, line.n))
		}
		if isPy && reSwallowedPyExcept.MatchString(code) {
			out = append(out, fmt.Sprintf("%s:%d: swallowed exception in `except: pass`; handle or re-raise explicitly", c.path, line.n))
		}
		if isGo && reSwallowedGoErr.MatchString(code) {
			out = append(out, fmt.Sprintf("%s:%d: empty `if err != nil {}` swallows error without handling or comment", c.path, line.n))
		}
		if isGo && reGoTimeSleep.MatchString(code) {
			out = append(out, fmt.Sprintf("%s:%d: `time.Sleep` in non-test Go code; prefer context/timer synchronization or ticker with cancellation", c.path, line.n))
		}
		if isGo && !isGoMain && reGoPanic.MatchString(code) {
			out = append(out, fmt.Sprintf("%s:%d: raw `panic(...)` in non-main Go package; return an explicit error instead", c.path, line.n))
		}

		if isAddedFuncStart(ext, text) {
			flushFunc()
			funcStartLine = line.n
			funcAddedCount = 1
		} else if funcStartLine > 0 && line.n == lastAddedLine+1 {
			funcAddedCount++
		} else if funcStartLine > 0 && line.n > lastAddedLine+1 {
			flushFunc()
		}
		lastAddedLine = line.n
	}
	flushFunc()
	return out
}

func isAddedFuncStart(ext, line string) bool {
	switch ext {
	case ".go":
		return reFuncStartGo.MatchString(line)
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return reFuncStartTS.MatchString(line)
	case ".py":
		return reFuncStartPy.MatchString(line)
	case ".rs":
		return reFuncStartRust.MatchString(line)
	default:
		return false
	}
}

// targetedVerifyFindings checks whether modified code files have a matching
// passing verification command (test/typecheck/build) run after the last edit.
func targetedVerifyFindings(workingDir string, changes []fileChange, postEditPassingCmds []string) []string {
	if len(changes) == 0 {
		return nil
	}

	goPkgs := map[string]bool{}
	hasJS, hasPy, hasRust := false, false, false

	for _, c := range changes {
		if !c.exists {
			continue
		}
		ext := strings.ToLower(path.Ext(c.path))
		switch ext {
		case ".go":
			dir := filepath.ToSlash(path.Dir(c.path))
			if dir == "." || dir == "" {
				goPkgs["."] = true
			} else {
				goPkgs["./"+strings.TrimPrefix(dir, "./")] = true
			}
		case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
			hasJS = true
		case ".py":
			hasPy = true
		case ".rs":
			hasRust = true
		}
	}

	if len(goPkgs) == 0 && !hasJS && !hasPy && !hasRust {
		return nil
	}

	var suggestions []string
	if len(goPkgs) > 0 && !anyCmdMatches(postEditPassingCmds, reVerifyGoTestCmd) {
		pkgs := make([]string, 0, len(goPkgs))
		for p := range goPkgs {
			pkgs = append(pkgs, p)
		}
		sort.Strings(pkgs)
		if len(pkgs) > 4 {
			pkgs = append(pkgs[:4], "...")
		}
		suggestions = append(suggestions, "go test "+strings.Join(pkgs, " "))
	}
	if hasJS && !anyCmdMatches(postEditPassingCmds, reVerifyJSTestCmd) {
		suggestions = append(suggestions, "npm test / tsc --noEmit")
	}
	if hasPy && !anyCmdMatches(postEditPassingCmds, reVerifyPythonTestCmd) {
		suggestions = append(suggestions, "pytest")
	}
	if hasRust && !anyCmdMatches(postEditPassingCmds, reVerifyRustTestCmd) {
		suggestions = append(suggestions, "cargo check / cargo test")
	}

	if len(suggestions) == 0 {
		return nil
	}
	_ = workingDir
	return []string{fmt.Sprintf("No passing verification command ran after your latest code edit; run targeted verification (%s) before finishing", strings.Join(suggestions, "; "))}
}

func anyCmdMatches(cmds []string, re *regexp.Regexp) bool {
	for _, cmd := range cmds {
		if re.MatchString(cmd) {
			return true
		}
	}
	return false
}
