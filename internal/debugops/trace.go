package debugops

import (
	"path/filepath"
	"regexp"
	"strings"
)

// traceParse is the normalized result of one language-specific stack-trace
// parser.
type traceParse struct {
	Language  string
	Exception string
	Message   string
	Frames    []Frame
	Crash     bool
	Matched   bool
	Score     int
}

var reANSI = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func cleanTraceText(text string) string {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = reANSI.ReplaceAllString(text, "")
	return text
}

// ParseTrace detects the language of a stack trace or crash excerpt and
// parses it into a normalized form. root, when non-empty, is used to mark
// workspace frames as project frames and to shorten their paths.
func ParseTrace(text, hintLanguage, root string) traceParse {
	clean := cleanTraceText(text)
	hint := NormalizeLanguage(hintLanguage)
	parsers := []struct {
		lang string
		fn   func(string) traceParse
	}{
		{"go", parseGoTrace},
		{"javascript", parseJSTrace},
		{"python", parsePythonTrace},
		{"java", parseJavaTrace},
		{"dotnet", parseDotnetTrace},
		{"rust", parseRustTrace},
		{"c", parseCTrace},
		{"ruby", parseRubyTrace},
		{"php", parsePHPTrace},
	}
	// TypeScript shares the JavaScript engine stack format.
	if hint == "typescript" {
		hint = "javascript"
	}
	best := traceParse{}
	bestIdx := -1
	ordered := make([]int, 0, len(parsers))
	if hint != "" {
		for i, p := range parsers {
			if p.lang == hint {
				ordered = append(ordered, i)
				break
			}
		}
	}
	for i := range parsers {
		if len(ordered) == 0 || ordered[0] != i {
			ordered = append(ordered, i)
		}
	}
	for _, i := range ordered {
		p := parsers[i]
		parsed := p.fn(clean)
		if !parsed.Matched {
			continue
		}
		parsed.Language = p.lang
		if p.lang == hint {
			parsed.Score += 3
		}
		if parsed.Score > best.Score {
			best = parsed
			bestIdx = i
		}
	}
	if bestIdx >= 0 && best.Score <= 0 {
		best.Matched = false
	}
	if best.Matched {
		best.Frames = shortenFrameFiles(normalizeFrames(best.Frames, root, best.Language), root)
	}
	return best
}

func normalizeFrames(frames []Frame, root, language string) []Frame {
	out := make([]Frame, 0, len(frames))
	for i := range frames {
		f := frames[i]
		f.Index = len(out)
		f.Func = strings.TrimSpace(f.Func)
		f.File = cleanFrameFile(f.File)
		f.Project = frameIsProject(f.File, root)
		out = append(out, f)
	}
	return out
}

func cleanFrameFile(file string) string {
	file = strings.TrimSpace(file)
	file = strings.TrimPrefix(file, "file:///")
	file = strings.TrimPrefix(file, "file://")
	if idx := strings.IndexAny(file, "?#"); idx >= 0 && strings.HasPrefix(file, "http") {
		file = file[:idx]
	}
	if strings.HasPrefix(file, "/") && len(file) > 3 && file[2] == ':' {
		file = file[1:] // /C:/path from file:/// URLs on Windows
	}
	file = strings.ReplaceAll(file, "\\", "/")
	if file == "" || strings.HasPrefix(file, "node:") || strings.HasPrefix(file, "internal/") {
		return file
	}
	// Relative paths keep their shape; clean obvious ./ prefixes.
	if !strings.HasPrefix(file, "/") && !filepath.IsAbs(file) {
		file = strings.TrimPrefix(file, "./")
	}
	return file
}

func frameIsProject(file, root string) bool {
	if file == "" {
		return false
	}
	lower := strings.ToLower(file)
	for _, marker := range []string{
		"node:internal", "node_modules/", "node_modules\\", "/site-packages/", "\\site-packages\\",
		"/dist-packages/", "\\dist-packages\\", "/usr/lib/", "\\windows\\microsoft.net\\",
		"/usr/local/go/src/", "/lib/python", "\\lib\\python", "/vendor/", "\\vendor\\",
		"internal/process/", "internal/timers", "<anonymous>",
	} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return false
	}
	if root == "" {
		// Without a workspace root we still treat relative source paths as
		// project code and absolute stdlib-looking paths as external.
		if filepath.IsAbs(file) || strings.HasPrefix(file, "/") || (len(file) > 2 && file[1] == ':') {
			return false
		}
		return true
	}
	rel, ok := workspaceRelative(root, file)
	if !ok {
		return false
	}
	relSlash := strings.ToLower(rel)
	for _, marker := range []string{"node_modules/", "vendor/", "site-packages/", ".atlas/"} {
		if strings.Contains(relSlash, marker) {
			return false
		}
	}
	// Go runtime and standard library sources live under GOROOT, outside root.
	return true
}

// workspaceRelative maps a frame or stack file to a slash-separated path
// relative to root. It tolerates Windows short/long path aliases and symlinked
// prefixes by falling back to a workspace-root-basename suffix match.
func workspaceRelative(root, file string) (string, bool) {
	if root == "" || file == "" {
		return "", false
	}
	// A leading slash denotes a Unix absolute path. On Windows filepath treats
	// it as a volume-less rooted path and would otherwise fold it into the
	// workspace; never reinterpret it relative to a drive-letter workspace.
	if strings.HasPrefix(file, "/") && !strings.HasPrefix(filepath.Clean(root), string(filepath.Separator)) {
		return "", false
	}
	clean := filepath.Clean(filepath.FromSlash(file))
	rootClean := filepath.Clean(root)
	abs := clean
	if !filepath.IsAbs(abs) && !(len(abs) > 2 && abs[1] == ':') {
		abs = filepath.Join(rootClean, abs)
	}
	if rel, err := filepath.Rel(rootClean, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel), true
	}
	// Fallback: compare slash-normalized suffixes by the workspace root base
	// name, which handles 8.3 short names and symlinked parent prefixes.
	fileSlash := filepath.ToSlash(clean)
	lowerFile := strings.ToLower(fileSlash)
	rootBase := strings.ToLower(filepath.Base(rootClean))
	if rootBase == "" || rootBase == "." || rootBase == string(filepath.Separator) {
		return "", false
	}
	needle := "/" + rootBase + "/"
	idx := strings.Index(lowerFile, needle)
	if idx < 0 {
		return "", false
	}
	rel := fileSlash[idx+len(needle):]
	if rel == "" || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") {
		return "", false
	}
	return rel, true
}

func shortenFrameFiles(frames []Frame, root string) []Frame {
	if root == "" {
		return frames
	}
	out := make([]Frame, len(frames))
	for i, f := range frames {
		out[i] = f
		if f.File == "" {
			continue
		}
		if rel, ok := workspaceRelative(root, f.File); ok {
			out[i].File = rel
		}
	}
	return out
}

// --- Go ---

var (
	reGoFileLine  = regexp.MustCompile(`^\s+(.+?\.go):(\d+)(?:\s+\+0x[0-9a-fA-F]+)?\s*$`)
	reGoFileAny   = regexp.MustCompile(`^\s+(.+?):(\d+)(?:\s+\+0x[0-9a-fA-F]+)?\s*$`)
	reGoCreatedBy = regexp.MustCompile(`^created by `)
)

func parseGoTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	hasGoMarker := strings.Contains(text, "goroutine ") && strings.Contains(text, ".go:")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(line, "panic:"):
			if out.Exception == "" {
				out.Exception = "panic"
				out.Message = strings.TrimSpace(strings.TrimPrefix(line, "panic:"))
				out.Crash = true
				out.Score += 4
			}
		case strings.HasPrefix(line, "fatal error:"):
			if out.Exception == "" {
				out.Exception = "fatal error"
				out.Message = strings.TrimSpace(strings.TrimPrefix(line, "fatal error:"))
				out.Crash = true
				out.Score += 4
			}
		case strings.HasPrefix(line, "runtime error:"):
			if out.Exception == "" {
				out.Exception = "runtime error"
				out.Message = strings.TrimSpace(strings.TrimPrefix(line, "runtime error:"))
				out.Crash = true
				out.Score += 3
			}
		}
	}
	// Parse goroutine frames. Function lines are unindented and followed by a
	// tab-indented file:line line.
	inTrace := false
	for i := 0; i < len(lines)-1; i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "goroutine ") {
			inTrace = true
			continue
		}
		if strings.HasPrefix(trimmed, "[signal ") {
			continue
		}
		if !inTrace && !strings.Contains(text, "goroutine ") {
			// Still parse Go test/panic traces without a goroutine header
			// when the current or next line is a .go frame.
			if !strings.HasSuffix(strings.TrimSpace(lines[i+1]), ".go") && !strings.Contains(strings.TrimSpace(lines[i+1]), ".go:") {
				continue
			}
		}
		if reGoCreatedBy.MatchString(trimmed) {
			continue
		}
		// A function line may be indented in goroutine dumps; either way the
		// next line carries the source location.
		next := strings.TrimSpace(lines[i+1])
		fileMatch := reGoFileLine.FindStringSubmatch(lines[i+1])
		if fileMatch == nil && strings.Contains(next, ".go:") {
			fileMatch = reGoFileAny.FindStringSubmatch(lines[i+1])
		}
		if fileMatch == nil {
			continue
		}
		funcName := strings.TrimSpace(raw)
		if funcName == "" || strings.HasPrefix(funcName, "goroutine ") || strings.HasPrefix(funcName, "created by") {
			continue
		}
		// Trim optional "created by" or trailing "in goroutine N".
		if idx := strings.Index(funcName, " in goroutine "); idx > 0 {
			funcName = funcName[:idx]
		}
		lineNum := atoiSafe(fileMatch[2])
		out.Frames = append(out.Frames, Frame{
			Func: funcName,
			File: fileMatch[1],
			Line: lineNum,
		})
		i++
	}
	if len(out.Frames) > 0 {
		out.Score += min(len(out.Frames), 8)
	}
	if out.Exception != "" && hasGoMarker {
		out.Score += 2
	}
	out.Matched = out.Exception != "" || (hasGoMarker && len(out.Frames) > 0)
	if out.Exception == "" && out.Matched {
		out.Exception = "goroutine dump"
		if out.Message == "" {
			out.Message = firstNonEmptyLine(lines)
		}
	}
	return out
}

// --- JavaScript / TypeScript ---

var (
	reJSException  = regexp.MustCompile(`^\s*(?:Uncaught\s*(?:\(in promise\)\s*)?)?([A-Za-z_$][\w$]*(?:Error|Exception))(?: \[[^\]]+\])?\s*:\s*(.*)$`)
	reJSFrameParen = regexp.MustCompile(`^\s*at\s+(?:(?:async|new|static)\s+)*(.+?)\s+\((.+?):(\d+):(\d+)\)\s*$`)
	reJSFrameBare  = regexp.MustCompile(`^\s*at\s+(?:(?:async|new|static)\s+)*(.+?):(\d+):(\d+)\s*$`)
	reJSUncaught   = regexp.MustCompile(`(?i)^\s*Uncaught\s+(\S+)?\s*(.*)$`)
)

func parseJSTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	for idx, line := range lines {
		if out.Exception == "" {
			if m := reJSException.FindStringSubmatch(line); m != nil {
				// Avoid matching prose lines like "error: ..." with lower case;
				// the regex already requires an Error/Exception suffix.
				out.Exception = m[1]
				out.Message = strings.TrimSpace(m[2])
				out.Score += 3
				continue
			}
			if m := reJSUncaught.FindStringSubmatch(strings.TrimSpace(line)); m != nil && out.Exception == "" {
				rest := strings.TrimSpace(m[2])
				if m[1] != "" && strings.Contains(m[1], "Error") {
					out.Exception = m[1]
					out.Message = rest
					out.Score += 2
					continue
				}
			}
		}
		if m := reJSFrameParen.FindStringSubmatch(line); m != nil {
			out.Frames = append(out.Frames, Frame{Func: strings.TrimSpace(m[1]), File: m[2], Line: atoiSafe(m[3]), Column: atoiSafe(m[4])})
			out.Score++
			continue
		}
		if m := reJSFrameBare.FindStringSubmatch(line); m != nil {
			// A bare frame like "at /path/file.js:10:5" has no function name.
			if strings.HasPrefix(m[1], "node:") || strings.Contains(m[1], "/") || strings.Contains(m[1], "\\") || strings.Contains(m[1], ".") {
				funcName := "<anonymous>"
				file := m[1]
				// Bare frames can include "async foo (/path" only rarely; keep
				// the entire prefix as function when it does not look like a path.
				out.Frames = append(out.Frames, Frame{Func: funcName, File: file, Line: atoiSafe(m[2]), Column: atoiSafe(m[3])})
				out.Score++
				_ = idx
			}
		}
	}
	if out.Exception == "" && len(out.Frames) > 0 {
		if m := reJSUncaught.FindStringSubmatch(strings.TrimSpace(firstNonEmptyLine(lines))); m != nil {
			out.Message = strings.TrimSpace(m[2])
		}
	}
	out.Matched = out.Exception != "" || len(out.Frames) > 0
	return out
}

// --- Python ---

var (
	rePyFile      = regexp.MustCompile(`^\s*File "([^"]+)", line (\d+), in (.+)$`)
	rePyPytestIn  = regexp.MustCompile(`^\s*(\S+\.py):(\d+): in (.+)$`)
	rePyException = regexp.MustCompile(`^([A-Za-z_][\w.]*(?:Error|Exception|Interrupt|Exit|Iteration))(?:\[[^\]]*\])?(?::\s*(.*))?$`)
	rePyPytestErr = regexp.MustCompile(`^\s*E\s+([A-Za-z_][\w.]*(?:Error|Exception))(?::\s*(.*))?$`)
)

func parsePythonTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	var block []Frame
	var blocks [][]Frame
	hasTraceback := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Traceback (most recent call last)") {
			hasTraceback = true
			block = nil
			out.Score += 2
			continue
		}
		if strings.HasPrefix(trimmed, "During handling of the above exception") || strings.HasPrefix(trimmed, "The above exception was the direct cause") {
			if len(block) > 0 {
				blocks = append(blocks, block)
				block = nil
			}
			continue
		}
		if m := rePyFile.FindStringSubmatch(line); m != nil {
			block = append(block, Frame{Func: strings.TrimSpace(m[3]), File: m[1], Line: atoiSafe(m[2])})
			out.Score++
			continue
		}
		if m := rePyPytestIn.FindStringSubmatch(line); m != nil {
			block = append(block, Frame{Func: strings.TrimSpace(m[3]), File: m[1], Line: atoiSafe(m[2])})
			out.Score++
			continue
		}
		if m := rePyPytestErr.FindStringSubmatch(line); m != nil {
			out.Exception = lastSegmentDot(m[1])
			out.Message = strings.TrimSpace(m[2])
			out.Score += 2
			if len(block) > 0 {
				blocks = append(blocks, block)
				block = nil
			}
			continue
		}
		if m := rePyException.FindStringSubmatch(trimmed); m != nil {
			// Exclude ordinary words like "Error" lines without a traceback
			// unless the type has a dotted/module shape or is a known name.
			if strings.Contains(m[1], ".") || strings.HasSuffix(m[1], "Error") || strings.HasSuffix(m[1], "Exception") || strings.HasSuffix(m[1], "Interrupt") {
				out.Exception = lastSegmentDot(m[1])
				out.Message = strings.TrimSpace(m[2])
				out.Score += 2
				if len(block) > 0 && hasTraceback {
					blocks = append(blocks, block)
					block = nil
				}
			}
		}
	}
	if len(block) > 0 {
		blocks = append(blocks, block)
	}
	if len(blocks) > 0 {
		// The final traceback block is the one that actually failed.
		out.Frames = blocks[len(blocks)-1]
	}
	out.Matched = (hasTraceback && (out.Exception != "" || len(out.Frames) > 0)) || (out.Exception != "" && len(out.Frames) > 0)
	return out
}

// --- Java / Kotlin ---

var (
	reJavaException = regexp.MustCompile(`^(?:Exception in thread "[^"]+"\s+)?(?:Caused by:\s+)?([A-Za-z_][\w.$]*(?:Exception|Error|Throwable))(?::\s*(.*))?$`)
	reJavaFrame     = regexp.MustCompile(`^\s*at\s+([\w.$<>]+)\(([^()]*)\)\s*$`)
)

func parseJavaTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	hasAt := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := reJavaFrame.FindStringSubmatch(line); m != nil {
			hasAt = true
			loc := m[2]
			file, lineNum := "", 0
			if idx := strings.LastIndex(loc, ":"); idx > 0 {
				file = loc[:idx]
				lineNum = atoiSafe(loc[idx+1:])
			} else if strings.HasSuffix(loc, ".java") || strings.HasSuffix(loc, ".kt") {
				file = loc
			}
			funcName := m[1]
			if file != "" {
				// Many JVM frames include the method name in the location as
				// (File.java:123); use the class.method form for the function.
				funcName = m[1]
			}
			out.Frames = append(out.Frames, Frame{Func: funcName, File: file, Line: lineNum})
			out.Score++
			continue
		}
		if m := reJavaException.FindStringSubmatch(trimmed); m != nil {
			// A Caused by line is the more specific root cause.
			if strings.HasPrefix(trimmed, "Caused by:") || out.Exception == "" {
				out.Exception = lastSegmentDot(m[1])
				out.Message = strings.TrimSpace(m[2])
				out.Score += 3
			}
		}
	}
	if hasAt {
		out.Score++
	}
	out.Matched = out.Exception != "" && (hasAt || strings.Contains(out.Exception, "Exception") || strings.Contains(out.Exception, "Error"))
	return out
}

// --- .NET ---

var (
	reDotnetException = regexp.MustCompile(`^(?:Unhandled exception\.\s+)?(?:--->\s+)?([A-Za-z_][\w.` + "`" + `]*Exception)(?::\s*(.*))?$`)
	reDotnetFrame     = regexp.MustCompile(`^\s*at\s+([\w.<>` + "`" + `]+)\(([^)]*)\)(?:\s+in\s+(.+?):line\s+(\d+))?\s*$`)
)

func parseDotnetTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	hasFrame := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := reDotnetFrame.FindStringSubmatch(line); m != nil {
			hasFrame = true
			file, lineNum := "", 0
			if m[3] != "" {
				file = m[3]
				lineNum = atoiSafe(m[4])
			}
			out.Frames = append(out.Frames, Frame{Func: m[1], File: file, Line: lineNum})
			out.Score++
			continue
		}
		if m := reDotnetException.FindStringSubmatch(trimmed); m != nil {
			if strings.HasPrefix(trimmed, "--->") || out.Exception == "" {
				out.Exception = lastSegmentDot(m[1])
				out.Message = strings.TrimSpace(m[2])
				out.Score += 3
			}
		}
	}
	if hasFrame {
		out.Score++
	}
	out.Matched = out.Exception != "" && (hasFrame || strings.HasSuffix(out.Exception, "Exception"))
	return out
}

// --- Rust ---

var (
	// Old pre-1.73 panic format: message first, then file:line:column.
	reRustPanicOld = regexp.MustCompile(`^thread '([^']*)' panicked at '(.+?)',\s*(.+?):(\d+):(\d+)\s*$`)
	// New panic format: location first, message on the next line or after the
	// trailing colon.
	reRustPanicNew  = regexp.MustCompile(`^thread '([^']*)' panicked at (.+?):(\d+):(\d+):?\s*(.*)$`)
	reRustFrameNum  = regexp.MustCompile(`^\s*(\d+):\s+(?:0x[0-9a-fA-F]+\s+-\s+)?(.+?)\s*$`)
	reRustFrameAt   = regexp.MustCompile(`^\s+at\s+(.+?):(\d+)(?::(\d+))?\s*$`)
	reRustBacktrace = regexp.MustCompile(`^stack backtrace:\s*$`)
	reRustNote      = regexp.MustCompile(`^(?:note|help):\s`)
	// Legacy Rust symbol mangling appends a per-build hash that changes across
	// compilations; strip it so frames remain comparable.
	reRustSymHash = regexp.MustCompile(`::h[0-9a-f]{16}$`)
)

func parseRustTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	hasBacktrace := false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if m := reRustPanicOld.FindStringSubmatch(trimmed); m != nil {
			out.Exception = "panic"
			out.Message = strings.TrimSpace(m[2])
			out.Frames = append(out.Frames, Frame{Func: "panic", File: strings.TrimSpace(m[3]), Line: atoiSafe(m[4]), Column: atoiSafe(m[5])})
			out.Crash = true
			out.Score += 5
			continue
		}
		if m := reRustPanicNew.FindStringSubmatch(trimmed); m != nil && !strings.HasPrefix(m[2], "'") {
			out.Exception = "panic"
			message := strings.TrimSpace(m[5])
			if message == "" {
				// The message is normally the first non-empty line after the
				// location, unless the backtrace starts immediately.
				for j := i + 1; j < len(lines); j++ {
					next := strings.TrimSpace(lines[j])
					if next == "" {
						continue
					}
					if reRustBacktrace.MatchString(next) || reRustNote.MatchString(next) {
						break
					}
					message = next
					break
				}
			}
			out.Message = message
			out.Frames = append(out.Frames, Frame{Func: "panic", File: strings.TrimSpace(m[2]), Line: atoiSafe(m[3]), Column: atoiSafe(m[4])})
			out.Crash = true
			out.Score += 5
			continue
		}
		if reRustBacktrace.MatchString(trimmed) {
			hasBacktrace = true
			out.Score += 2
			continue
		}
		if m := reRustFrameNum.FindStringSubmatch(line); m != nil {
			if i+1 < len(lines) {
				if at := reRustFrameAt.FindStringSubmatch(lines[i+1]); at != nil {
					lineNum := atoiSafe(at[2])
					col := atoiSafe(at[3])
					funcName := cleanRustSymbol(m[2])
					if funcName != "" && funcName != "<unknown>" && len(out.Frames) < 256 {
						out.Frames = append(out.Frames, Frame{Func: funcName, File: strings.TrimSpace(at[1]), Line: lineNum, Column: col})
						out.Score++
					}
					i++
					continue
				}
			}
			funcName := cleanRustSymbol(m[2])
			if hasBacktrace && funcName != "" && funcName != "<unknown>" && len(out.Frames) < 256 {
				out.Frames = append(out.Frames, Frame{Func: funcName})
				out.Score++
			}
		}
	}
	out.Matched = out.Exception != "" || (len(out.Frames) > 0 && (hasBacktrace || strings.Contains(text, "panicked at")))
	return out
}

func cleanRustSymbol(raw string) string {
	name := strings.TrimSpace(raw)
	name = reRustSymHash.ReplaceAllString(name, "")
	if idx := strings.Index(name, "::{{closure}}"); idx > 0 {
		name = name[:idx] + "::{{closure}}"
	}
	return strings.TrimSpace(name)
}

// --- C / C++ ---

var (
	reSanitizer = regexp.MustCompile(`^(?:==\d+==)?ERROR:\s*(AddressSanitizer|UndefinedBehaviorSanitizer|ThreadSanitizer|LeakSanitizer|MemorySanitizer):\s*(.+)$`)
	reCFrame1   = regexp.MustCompile(`^\s*#(\d+)\s+0x[0-9a-fA-F]+\s+in\s+([^\s(]+)\s*(?:\([^)]*\))?\s+(?:at\s+)?([^\s:]+):(\d+)`)
	reCFrame2   = regexp.MustCompile(`^\s*#(\d+)\s+0x[0-9a-fA-F]+\s+in\s+([^\s(]+)\s*(?:\([^)]*\))?\s*$`)
	reGDBFrame  = regexp.MustCompile(`^\s*#(\d+)\s+(?:0x[0-9a-fA-F]+\s+in\s+)?([\w:~<>]+)\s+\([^)]*\)\s+at\s+(.+?):(\d+)`)
	reCrashLine = regexp.MustCompile(`(?i)(Segmentation fault|stack smashing detected|double free or corruption|free\(\): invalid pointer|corrupted size vs\. prev_size|Aborted \(core dumped\)|Illegal instruction|Bus error|terminate called after throwing an instance of .+)`)
)

func parseCTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if out.Exception == "" {
			if m := reSanitizer.FindStringSubmatch(trimmed); m != nil {
				out.Exception = m[1] + ": " + firstWord(m[2])
				out.Message = strings.TrimSpace(m[2])
				out.Crash = true
				out.Score += 5
				continue
			}
		}
		if m := reCFrame1.FindStringSubmatch(line); m != nil {
			out.Frames = append(out.Frames, Frame{Func: m[2], File: m[3], Line: atoiSafe(m[4])})
			out.Score += 2
			continue
		}
		if m := reGDBFrame.FindStringSubmatch(line); m != nil {
			out.Frames = append(out.Frames, Frame{Func: m[2], File: m[3], Line: atoiSafe(m[4])})
			out.Score += 2
			continue
		}
		if m := reCFrame2.FindStringSubmatch(line); m != nil {
			out.Frames = append(out.Frames, Frame{Func: m[2]})
			out.Score++
			continue
		}
		if out.Exception == "" {
			if m := reCrashLine.FindStringSubmatch(line); m != nil {
				out.Exception = "crash"
				out.Message = strings.TrimSpace(m[1])
				out.Crash = true
				out.Score += 3
			}
		}
	}
	out.Matched = out.Exception != "" || (len(out.Frames) > 0 && out.Crash)
	return out
}

// --- Ruby ---

var (
	// One MRI backtrace line, with optional "from " prefix, legacy backtick
	// quoting (`method') or Ruby 3.4+ single-quote quoting ('method'), and an
	// optional headline ": message (ExceptionClass)" on the raising frame.
	reRubyFrame = regexp.MustCompile("^\\s*(from\\s+)?(.+?):(\\d+):in\\s+(?:`([^']+)'|'([^']+)')(?::\\s*(.*?))?\\s*(?:\\(([A-Z][\\w:]*)\\))?\\s*$")
	// Syntax errors put the message directly after the location:
	// app.rb:3: syntax error, unexpected ... (SyntaxError).
	reRubySyntax = regexp.MustCompile(`^(.+?):(\d+):\s*(.+?syntax error.*?)(?:\s*\(([A-Z][\w:]*)\))?\s*$`)
	reRubyError  = regexp.MustCompile(`^([A-Z][\w:]*?(?:Error|Exception))(?::\s*(.*))?$`)
)

func parseRubyTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	hasTop := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := reRubyFrame.FindStringSubmatch(trimmed); m != nil {
			funcName := m[4]
			if funcName == "" {
				funcName = m[5]
			}
			isFrom := strings.TrimSpace(m[1]) != ""
			message := strings.TrimSpace(m[6])
			class := strings.TrimSpace(m[7])
			if !isFrom && (message != "" || class != "") {
				// A non-"from" line with a message starts a new exception
				// block; keep only the latest complete trace when output
				// contains several failures.
				if hasTop {
					out.Frames = nil
				}
				hasTop = true
				if message != "" {
					out.Message = message
				}
				if class != "" {
					out.Exception = lastSegmentColon(class)
				} else if out.Exception == "" {
					out.Exception = "RuntimeError"
				}
				out.Score += 4
			} else {
				out.Score++
			}
			out.Frames = append(out.Frames, Frame{Func: strings.TrimSpace(funcName), File: m[2], Line: atoiSafe(m[3])})
			continue
		}
		if m := reRubySyntax.FindStringSubmatch(trimmed); m != nil {
			message := strings.TrimSpace(m[3])
			class := strings.TrimSpace(m[4])
			if hasTop {
				out.Frames = nil
			}
			hasTop = true
			out.Message = message
			if class != "" {
				out.Exception = lastSegmentColon(class)
			} else {
				out.Exception = "SyntaxError"
			}
			out.Frames = append(out.Frames, Frame{Func: "<main>", File: m[1], Line: atoiSafe(m[2])})
			out.Score += 4
			continue
		}
		if out.Exception == "" {
			if m := reRubyError.FindStringSubmatch(trimmed); m != nil {
				out.Exception = lastSegmentColon(m[1])
				out.Message = strings.TrimSpace(m[2])
				out.Score += 1
			}
		}
	}
	out.Matched = out.Exception != "" || len(out.Frames) > 0
	return out
}

// --- PHP ---

var (
	rePHPErrorLine = regexp.MustCompile(`^(PHP\s+)?(Fatal error|Parse error|Recoverable fatal error|Warning|Notice|Deprecated):\s*(.*)$`)
	rePHPUncaught  = regexp.MustCompile(`^Uncaught\s+([A-Za-z_\\][\w\\]*)(?::\s*(.*))?$`)
	// "in /path/file.php:21" or "in /path/file.php on line 21" suffix.
	rePHPLocation = regexp.MustCompile(`^(.*)\s+in\s+(.+?)(?::(\d+)| on line (\d+))\s*$`)
	rePHPThrown   = regexp.MustCompile(`^thrown in\s+(.+?)(?::(\d+)| on line (\d+))\s*$`)
	rePHPFrame    = regexp.MustCompile(`^#(\d+)\s+(.+)\((\d+)\):\s*(.+)$`)
	rePHPInternal = regexp.MustCompile(`^#(\d+)\s+\[internal function\]:\s*(.+)$`)
	rePHPMain     = regexp.MustCompile(`^#(\d+)\s+\{main\}\s*$`)
)

func parsePHPTrace(text string) traceParse {
	var out traceParse
	lines := strings.Split(text, "\n")
	pendingFile := ""
	pendingLine := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := rePHPFrame.FindStringSubmatch(trimmed); m != nil {
			out.Frames = append(out.Frames, Frame{
				Func: phpFrameFunc(m[4]),
				File: strings.TrimSpace(m[2]),
				Line: atoiSafe(m[3]),
			})
			out.Score++
			continue
		}
		if m := rePHPInternal.FindStringSubmatch(trimmed); m != nil {
			out.Frames = append(out.Frames, Frame{Func: phpFrameFunc(m[2])})
			out.Score++
			continue
		}
		if m := rePHPMain.FindStringSubmatch(trimmed); m != nil {
			out.Frames = append(out.Frames, Frame{Func: "{main}"})
			out.Score++
			continue
		}
		if trimmed == "Stack trace:" {
			out.Score += 1
			continue
		}
		if m := rePHPThrown.FindStringSubmatch(trimmed); m != nil {
			pendingFile = strings.TrimSpace(m[1])
			pendingLine = atoiSafe(firstNonBlank(m[2], m[3]))
			out.Score += 1
			continue
		}
		if m := rePHPErrorLine.FindStringSubmatch(trimmed); m != nil {
			hasPrefix := strings.TrimSpace(m[1]) != ""
			kind := m[2]
			if !hasPrefix && kind != "Fatal error" && kind != "Parse error" && kind != "Recoverable fatal error" {
				continue
			}
			message := strings.TrimSpace(m[3])
			typeName := ""
			if um := rePHPUncaught.FindStringSubmatch(message); um != nil {
				typeName = lastSegmentBackslash(um[1])
				message = strings.TrimSpace(um[2])
			}
			file, lineNum := "", 0
			if lm := rePHPLocation.FindStringSubmatch(message); lm != nil {
				message = strings.TrimSpace(lm[1])
				file = strings.TrimSpace(lm[2])
				lineNum = atoiSafe(firstNonBlank(lm[3], lm[4]))
			}
			if file != "" {
				pendingFile = file
				pendingLine = lineNum
			}
			if typeName == "" {
				typeName = phpErrorKind(kind)
			}
			if out.Exception == "" || phpErrorPriority(kind) > 0 || strings.Contains(trimmed, "Uncaught ") {
				out.Exception = typeName
				out.Message = message
			}
			if kind == "Fatal error" || kind == "Parse error" || kind == "Recoverable fatal error" || strings.Contains(trimmed, "Uncaught ") {
				out.Crash = true
			}
			out.Score += 3
			continue
		}
		// A bare "Uncaught Foo\BarException: msg in file:line" can appear
		// without the PHP prefix (for example in web server logs).
		if strings.HasPrefix(trimmed, "Uncaught ") {
			um := rePHPUncaught.FindStringSubmatch(trimmed)
			if um == nil {
				continue
			}
			message := strings.TrimSpace(um[2])
			file, lineNum := "", 0
			if lm := rePHPLocation.FindStringSubmatch(message); lm != nil {
				message = strings.TrimSpace(lm[1])
				file = strings.TrimSpace(lm[2])
				lineNum = atoiSafe(firstNonBlank(lm[3], lm[4]))
			}
			if file != "" {
				pendingFile = file
				pendingLine = lineNum
			}
			out.Exception = lastSegmentBackslash(um[1])
			out.Message = message
			out.Crash = true
			out.Score += 3
		}
	}
	if pendingFile != "" && pendingLine > 0 {
		duplicate := false
		for _, f := range out.Frames {
			if f.File == pendingFile && f.Line == pendingLine {
				duplicate = true
				break
			}
		}
		if !duplicate {
			// Drop the location-less #{main} sentinel; the throw site below
			// is the more useful top frame.
			kept := out.Frames[:0]
			for _, f := range out.Frames {
				if f.Func == "{main}" && f.File == "" {
					continue
				}
				kept = append(kept, f)
			}
			// The throw site is the first project frame; older PHP runtimes
			// sometimes omit it from the numbered stack.
			out.Frames = append([]Frame{{Index: 0, Func: "{main}", File: pendingFile, Line: pendingLine}}, kept...)
		}
	}
	out.Matched = out.Exception != "" || len(out.Frames) > 0
	return out
}

func phpErrorKind(kind string) string {
	switch kind {
	case "Fatal error":
		return "FatalError"
	case "Parse error":
		return "ParseError"
	case "Recoverable fatal error":
		return "RecoverableFatalError"
	case "Warning":
		return "Warning"
	case "Notice":
		return "Notice"
	case "Deprecated":
		return "Deprecated"
	default:
		return "PHP error"
	}
}

// phpErrorPriority ranks an uncaught/fatal line above warnings so a log with
// warnings followed by a fatal error keeps the fatal error as the headline.
func phpErrorPriority(kind string) int {
	switch kind {
	case "Fatal error", "Parse error", "Recoverable fatal error":
		return 2
	case "Warning":
		return 1
	default:
		return 0
	}
}

func phpFrameFunc(call string) string {
	call = strings.TrimSpace(call)
	if idx := strings.Index(call, "("); idx > 0 && strings.HasSuffix(call, ")") {
		return strings.TrimSpace(call[:idx])
	}
	return call
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// --- small helpers ---

func atoiSafe(s string) int {
	n := 0
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return n
		}
		n = n*10 + int(r-'0')
		if n > 1_000_000_000 {
			return 0
		}
	}
	return n
}

func firstWord(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, " \t"); idx > 0 {
		return s[:idx]
	}
	return s
}

func firstNonEmptyLine(lines []string) string {
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func lastSegmentDot(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.LastIndex(s, "."); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return s
}

func lastSegmentColon(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.LastIndex(s, "::"); idx >= 0 {
		return s[idx+2:]
	}
	return s
}

func lastSegmentBackslash(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.LastIndex(s, "\\"); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return s
}
