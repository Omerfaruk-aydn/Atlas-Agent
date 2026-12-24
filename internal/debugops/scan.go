package debugops

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type scanRule struct {
	id        string
	category  string
	topic     string
	severity  string
	languages []string
	message   string
	re        *regexp.Regexp
}

var scanRules = []scanRule{
	{
		id: "go-errors-new-sprintf", category: "error-handling", topic: "error-handling", severity: SeverityInfo,
		languages: []string{"go"},
		message:   "errors.New(fmt.Sprintf(...)) loses structure; prefer fmt.Errorf or a typed error.",
		re:        regexp.MustCompile(`errors\.New\s*\(\s*fmt\.Sprintf\s*\(`),
	},
	{
		id: "go-errorf-v", category: "error-handling", topic: "error-handling", severity: SeverityInfo,
		languages: []string{"go"},
		message:   "fmt.Errorf with %v flattens the wrapped error; use %w when callers rely on errors.Is/As.",
		re:        regexp.MustCompile(`fmt\.Errorf\([^)]*%v[^)]*\berr\b`),
	},
	{
		id: "go-empty-error-branch", category: "error-handling", topic: "error-handling", severity: SeverityHigh,
		languages: []string{"go"},
		message:   "Empty error branch swallows the error; return, log with context or handle it explicitly.",
		re:        regexp.MustCompile(`if\s+err\s*!=\s*nil\s*\{\s*\}`),
	},
	{
		id: "go-panic", category: "error-handling", topic: "error-handling", severity: SeverityLow,
		languages: []string{"go"},
		message:   "panic in ordinary code can crash the process; return an error unless this is a fatal invariant.",
		re:        regexp.MustCompile(`\bpanic\s*\(`),
	},
	{
		id: "go-test-sleep", category: "flaky", topic: "flaky", severity: SeverityMedium,
		languages: []string{"go"},
		message:   "time.Sleep in a test can mask ordering/race issues; use a channel, condition or barrier.",
		re:        regexp.MustCompile(`\btime\.Sleep\s*\(`),
	},
	{
		id: "js-async-foreach", category: "concurrency", topic: "concurrency", severity: SeverityMedium,
		languages: []string{"javascript", "typescript"},
		message:   "async callback in forEach is not awaited; use for...of or Promise.all.",
		re:        regexp.MustCompile(`\.forEach\s*\(\s*(?:async\b|\(\s*async\b)`),
	},
	{
		id: "js-loose-null", category: "nil-deref", topic: "nil-deref", severity: SeverityLow,
		languages: []string{"javascript", "typescript"},
		message:   "Loose equality with null also matches undefined; be explicit about which absence you handle.",
		re:        regexp.MustCompile(`(?:[=!]=\s*null\b|\bnull\s*[=!]=)`),
	},
	{
		id: "js-string-timeout", category: "frontend", topic: "frontend", severity: SeverityMedium,
		languages: []string{"javascript", "typescript"},
		message:   "setTimeout/setInterval with a string evaluates code and loses stack/context; pass a function.",
		re:        regexp.MustCompile("\\bset(?:Timeout|Interval)\\s*\\(\\s*[\"'`]"),
	},
	{
		id: "js-debugger-stmt", category: "frontend", topic: "frontend", severity: SeverityLow,
		languages: []string{"javascript", "typescript"},
		message:   "debugger statement left in source pauses browser devtools when open.",
		re:        regexp.MustCompile(`^\s*debugger\s*;?\s*$`),
	},
	{
		id: "py-mutable-default", category: "input-validation", topic: "input-validation", severity: SeverityMedium,
		languages: []string{"python"},
		message:   "Mutable default argument is shared across calls; use None and create a fresh value inside.",
		re:        regexp.MustCompile(`def\s+\w+\s*\([^)]*=\s*(?:\[\]|\{\}|set\(\s*\))`),
	},
	{
		id: "py-bare-except", category: "error-handling", topic: "error-handling", severity: SeverityMedium,
		languages: []string{"python"},
		message:   "Bare except catches KeyboardInterrupt/SystemExit and hides the cause; catch a specific exception.",
		re:        regexp.MustCompile(`^\s*except\s*:\s*$`),
	},
	{
		id: "py-none-equality", category: "nil-deref", topic: "nil-deref", severity: SeverityLow,
		languages: []string{"python"},
		message:   "Compare to None with 'is'/'is not' so overloaded equality does not change behavior.",
		re:        regexp.MustCompile(`(?:==\s*None\b|!=\s*None\b)`),
	},
	{
		id: "java-empty-catch", category: "error-handling", topic: "error-handling", severity: SeverityHigh,
		languages: []string{"java", "kotlin", "dotnet"},
		message:   "Empty catch block discards the exception; handle, wrap with cause or rethrow.",
		re:        regexp.MustCompile(`catch\s*\([^)]*\)\s*\{\s*\}`),
	},
	{
		id: "java-print-stacktrace", category: "error-handling", topic: "error-handling", severity: SeverityLow,
		languages: []string{"java", "kotlin"},
		message:   "printStackTrace writes to stderr without context; use the application logger and propagate.",
		re:        regexp.MustCompile(`\.printStackTrace\s*\(`),
	},
	{
		id: "dotnet-sync-over-async", category: "deadlock", topic: "deadlock", severity: SeverityMedium,
		languages: []string{"dotnet"},
		message:   "Blocking on a Task (.Result/.Wait/.GetAwaiter().GetResult()) can deadlock in sync contexts; await it.",
		re:        regexp.MustCompile(`\.(?:Result|Wait)\s*\(\s*\)|\.GetAwaiter\s*\(\s*\)\.GetResult\s*\(\s*\)`),
	},
	{
		id: "rust-unwrap", category: "error-handling", topic: "error-handling", severity: SeverityLow,
		languages: []string{"rust"},
		message:   ".unwrap()/.expect() panics on error/None; propagate with ? or handle the error explicitly.",
		re:        regexp.MustCompile(`\.(?:unwrap|expect)\s*\(`),
	},
	{
		id: "rust-panic-todo", category: "error-handling", topic: "error-handling", severity: SeverityMedium,
		languages: []string{"rust"},
		message:   "panic!/todo!/unimplemented! aborts the path; confirm this cannot be reached in production.",
		re:        regexp.MustCompile(`\b(?:panic|todo|unimplemented)!\s*\(`),
	},
	{
		id: "c-unsafe-string", category: "bounds", topic: "bounds", severity: SeverityHigh,
		languages: []string{"c", "cpp"},
		message:   "Unbounded string function can overflow the destination; use a bounded variant and check the length.",
		re:        regexp.MustCompile(`\b(?:strcpy|strcat|sprintf|vsprintf|gets)\s*\(`),
	},
	{
		id: "ruby-broad-rescue", category: "error-handling", topic: "error-handling", severity: SeverityMedium,
		languages: []string{"ruby"},
		message:   "Rescuing Exception/StandardError broadly hides the cause; rescue the specific error class.",
		re:        regexp.MustCompile(`\brescue\s*(?:Exception|StandardError)\b|^\s*rescue\s*$`),
	},
	{
		id: "php-error-suppression", category: "error-handling", topic: "error-handling", severity: SeverityMedium,
		languages: []string{"php"},
		message:   "The @ operator suppresses errors and hides failures; check the return value instead.",
		re:        regexp.MustCompile(`@[A-Za-z_]\w*\s*\(`),
	},
	{
		id: "marker-fixme", category: "input-validation", topic: "test-failure", severity: SeverityInfo,
		languages: nil,
		message:   "FIXME/HACK/BUG marker points to a known suspicious or unfinished behavior.",
		re:        regexp.MustCompile(`(?i)\b(?:FIXME|HACK|BUG)\b\s*[:\-]?`),
	},
}

var scanExtensions = map[string]string{
	".go": "go", ".js": "javascript", ".jsx": "javascript", ".mjs": "javascript", ".cjs": "javascript",
	".ts": "typescript", ".tsx": "typescript", ".mts": "typescript", ".cts": "typescript",
	".py": "python", ".java": "java", ".kt": "kotlin", ".kts": "kotlin",
	".cs": "dotnet", ".rs": "rust", ".c": "c", ".h": "c",
	".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp",
	".rb": "ruby", ".php": "php",
}

var scanSkipDirs = map[string]bool{
	".git": true, ".atlas": true, "node_modules": true, "vendor": true, "dist": true, "build": true,
	"out": true, "target": true, "coverage": true, "__pycache__": true, ".venv": true, "venv": true,
	".idea": true, ".vscode": true, ".next": true, ".nuxt": true, ".cache": true, "bin": true, "obj": true,
	"testdata": false, "third_party": true, "third-party": true, "site-packages": true,
}

const (
	maxScanFiles     = 1500
	maxScanFileBytes = 512 << 10
	maxScanFindings  = 120
)

// ScanSource performs a bounded, deterministic scan for high-signal bug
// patterns. Results are advisory leads, not confirmed defects.
func ScanSource(ctx context.Context, root string, categories []string, language string) (ScanResult, error) {
	filter := map[string]bool{}
	for _, raw := range categories {
		for _, part := range strings.Split(raw, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part != "" {
				filter[part] = true
			}
		}
	}
	result := ScanResult{}
	var findings []RunFinding
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() {
			if path == root {
				return nil
			}
			name := entry.Name()
			if scanSkipDirs[name] || strings.HasPrefix(name, ".") && name != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if result.FilesScanned >= maxScanFiles {
			result.Truncated = true
			return fs.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		fileLang, ok := scanExtensions[ext]
		if !ok {
			result.FilesSkipped++
			return nil
		}
		if language != "" && fileLang != language {
			result.FilesSkipped++
			return nil
		}
		info, statErr := entry.Info()
		if statErr != nil || info.Size() > maxScanFileBytes {
			result.FilesSkipped++
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			result.FilesSkipped++
			return nil
		}
		if isBinaryData(data) {
			result.FilesSkipped++
			return nil
		}
		result.FilesScanned++
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		fileFindings := scanFile(rel, fileLang, string(data), filter)
		for _, f := range fileFindings {
			if len(findings) >= maxScanFindings {
				result.Truncated = true
				break
			}
			findings = append(findings, f)
		}
		return nil
	})
	if walkErr != nil && walkErr != fs.SkipAll && walkErr != context.Canceled {
		return result, walkErr
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].File == findings[j].File {
			return findings[i].Line < findings[j].Line
		}
		return findings[i].File < findings[j].File
	})
	result.Findings = findings
	result.Summary = fmt.Sprintf("%d lead(s) across %d scanned file(s), %d skipped", len(findings), result.FilesScanned, result.FilesSkipped)
	return result, nil
}

func scanFile(rel, language, content string, filter map[string]bool) []RunFinding {
	var out []RunFinding
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64<<10), 512<<10)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		if len(line) > 2000 {
			line = line[:2000]
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		isComment := strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") && language != "c" && language != "cpp" || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*")
		for _, rule := range scanRules {
			if len(rule.languages) > 0 && !containsString(rule.languages, language) {
				continue
			}
			if filter != nil && len(filter) > 0 && !filter[rule.category] && !filter[rule.topic] && !filter[rule.id] {
				continue
			}
			if rule.id != "marker-fixme" && isComment {
				continue
			}
			if rule.id == "go-test-sleep" && !strings.HasSuffix(rel, "_test.go") {
				continue
			}
			if !rule.re.MatchString(line) {
				continue
			}
			out = append(out, RunFinding{
				File:     rel,
				Line:     lineNo,
				Severity: rule.severity,
				Category: rule.category,
				Rule:     rule.id,
				Message:  rule.message,
				Excerpt:  redactOneLine(truncateRunes(trimmed, 220)),
				Topic:    rule.topic,
			})
			break
		}
	}
	return out
}

func isBinaryData(data []byte) bool {
	limit := len(data)
	if limit > 512 {
		limit = 512
	}
	for _, b := range data[:limit] {
		if b == 0 {
			return true
		}
	}
	return false
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
