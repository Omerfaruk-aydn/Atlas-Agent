package debugops

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type signalRule struct {
	category string
	topic    string
	strength string
	title    string
	advice   string
	re       *regexp.Regexp
}

var signalRules = []signalRule{
	{
		category: "nil-deref", topic: "nil-deref", strength: "strong",
		title:  "Nil/null dereference pattern",
		advice: "Trace the invalid value backward to its last correct assignment and check the error branch that produced a zero value.",
		re:     regexp.MustCompile(`(?i)(nil pointer dereference|invalid memory address|NullPointerException|null reference|undefined is not an object|cannot read propert(?:y|ies) of (?:undefined|null)|NoneType.*has no attribute|attempt to index a nil value|nil map|interface conversion: interface \{\} is nil|Object reference not set to an instance|nil dereference|panic: nil|undefined method .{0,80} for nil|for an instance of NilClass|Call to a member function .{0,80} on null|Attempt to read property .{0,80} on null|called .{0,60}on a .{0,4}None.{0,4} value|must be of type .{0,80}, null given)`),
	},
	{
		category: "bounds", topic: "bounds", strength: "strong",
		title:  "Index or buffer bounds violation",
		advice: "Compare index, length and capacity at the boundary; test empty, single and one-past-limit inputs.",
		re:     regexp.MustCompile(`(?i)(index out of range|slice bounds out of range|ArrayIndexOutOfBounds|IndexError|list index out of range|string index out of range|out of bounds|heap-buffer-overflow|stack-buffer-overflow|global-buffer-overflow|use-after-free|Segmentation fault|segfault|stack smashing|double free|invalid pointer|access violation|ACCESS_VIOLATION|0xC0000005|SIGSEGV|bus error \(SIGBUS\))`),
	},
	{
		category: "concurrency", topic: "concurrency", strength: "strong",
		title:  "Data race or concurrent map access",
		advice: "Run the narrow reproducer under the race detector and inspect ownership of every shared object.",
		re:     regexp.MustCompile(`(?i)(concurrent map (?:read and map write|writes|iteration and map write)|data race|WARNING: DATA RACE|ThreadSanitizer|fatal error: concurrent map|race detected)`),
	},
	{
		category: "deadlock", topic: "deadlock", strength: "strong",
		title:  "Deadlock or stuck wait",
		advice: "Capture goroutine/thread stacks while stuck and compare waiters with lock and pool owners.",
		re:     regexp.MustCompile(`(?i)(deadlock|all goroutines are asleep|database is locked|lock wait timeout|unlock of unlocked|acquire lock.*timeout|mutex.*locked)`),
	},
	{
		category: "resource-leak", topic: "resource-leak", strength: "strong",
		title:  "Resource exhaustion",
		advice: "Inspect acquire/release paths on every error branch and measure descriptors, connections and goroutines across iterations.",
		re:     regexp.MustCompile(`(?i)(too many open files|out of memory|OOMKilled|heap out of memory|ENOMEM|memory limit exceeded|connection pool exhausted|too many connections|resource temporarily unavailable|max file descriptors|goroutine leak|resource leak)`),
	},
	{
		category: "memory", topic: "memory", strength: "medium",
		title:  "Memory growth or retention",
		advice: "Profile heap allocations before and after repeated load and check unbounded caches, slices and closures.",
		re:     regexp.MustCompile(`(?i)(memory leak|heap usage|rss.{0,12}(?:grow|increase)|live heap|retained size)`),
	},
	{
		category: "serialization", topic: "serialization", strength: "medium",
		title:  "Serialization or parsing failure",
		advice: "Capture the raw bytes, content type and length before decoding; replay the exact payload offline.",
		re:     regexp.MustCompile(`(?i)(unexpected end of JSON|invalid character .{0,30}looking for|json: cannot unmarshal|cannot unmarshal|UnmarshalTypeError|JSONDecodeError|invalid wire type|proto: .*unmarshal|pickle\.UnpicklingError|yaml: .*unmarshal|xml: .*syntax)`),
	},
	{
		category: "encoding", topic: "encoding", strength: "medium",
		title:  "Encoding or charset mismatch",
		advice: "Inspect raw bytes in hex and decode with explicit charset; find the first boundary that changes bytes.",
		re:     regexp.MustCompile(`(?i)(invalid UTF-8|invalid byte sequence|UnicodeDecodeError|UnicodeEncodeError|illegal byte sequence|mojibake|codec can't (?:decode|encode)|invalid base64)`),
	},
	{
		category: "time", topic: "time", strength: "medium",
		title:  "Time, timezone or deadline issue",
		advice: "Identify the deadline owner and compare monotonic elapsed time with wall-clock/timezone values.",
		re:     regexp.MustCompile(`(?i)(timezone|zoneinfo|daylight saving|\bDST\b|clock skew|monotonic clock|context deadline exceeded|deadline exceeded|timeout after|timed out after|timer .*expired)`),
	},
	{
		category: "network", topic: "network", strength: "strong",
		title:  "Network, DNS or TLS failure",
		advice: "Compare resolver, proxy and trust store between failing and working environments; verify listener and protocol.",
		re:     regexp.MustCompile(`(?i)(connection refused|ECONNREFUSED|no such host|getaddrinfo|Temporary failure in name resolution|network is unreachable|i/o timeout|TLS handshake|certificate verify failed|x509:|broken pipe|connection reset by peer|dial tcp .*connect)`),
	},
	{
		category: "database", topic: "database", strength: "strong",
		title:  "Database or query failure",
		advice: "Capture SQL, bound values, schema/migration version and transaction boundaries; reproduce on a data copy.",
		re:     regexp.MustCompile(`(?i)(SQLSTATE|sql: no rows in result set|no such table|table .{0,60}does not exist|UNIQUE constraint|FOREIGN KEY constraint|constraint failed|deadlock found when trying to get lock|syntax error at or near|column .{0,60}does not exist)`),
	},
	{
		category: "environment", topic: "environment", strength: "medium",
		title:  "Missing command, module, path or config",
		advice: "Compare PATH, working directory, env vars and package versions with the working environment; print resolved paths.",
		re:     regexp.MustCompile(`(?i)(executable file not found|command not found|not recognized as an internal or external command|ModuleNotFoundError|ImportError: No module named|Cannot find module|MODULE_NOT_FOUND|ClassNotFoundException|NoClassDefFoundError|cannot find package|ENOENT|no such file or directory)`),
	},
	{
		category: "auth-permission", topic: "auth-permission", strength: "medium",
		title:  "Permission or authentication rejection",
		advice: "Identify the enforcing boundary, principal, token claims and filesystem/process identity being evaluated.",
		re:     regexp.MustCompile(`(?i)(permission denied|EACCES|EPERM|access is denied|operation not permitted|401 Unauthorized|403 Forbidden|invalid token|token (?:has )?expired|invalid signature|CSRF)`),
	},
	{
		category: "frontend", topic: "frontend", strength: "medium",
		title:  "Browser or reactive UI failure",
		advice: "Capture DOM snapshot, console errors and network traffic; trace the failing value from state producer to render.",
		re:     regexp.MustCompile(`(?i)(Minified React error|Maximum update depth exceeded|Hydration failed|hydration mismatch|Cannot update a component while rendering|Uncaught \(in promise\)|Refused to execute inline script|Content Security Policy|Invalid hook call|is not defined)`),
	},
	{
		category: "build", topic: "build", strength: "medium",
		title:  "Build or type error",
		advice: "Read the first compiler/type error and confirm tool versions, build tags, generated files and interface signatures.",
		re:     regexp.MustCompile(`(?i)(error TS\d{4}|TS\d{4}:|syntax error|undefined: |cannot use .{0,60} as .{0,60} in|does not implement|compilation failed|Build failed|compile error|cannot find symbol|expected declaration)`),
	},
	{
		category: "test-failure", topic: "test-failure", strength: "medium",
		title:  "Test assertion failure",
		advice: "Quote exact expected/actual values and check fixtures, ordering and the product contract before changing assertions.",
		re:     regexp.MustCompile(`(?i)(^--- FAIL:|^FAIL\b|AssertionError|assertion failed|expected .{0,80}(?:to equal|but got|got)|want .{0,40}got|expect\(.+\)\.)`),
	},
	{
		category: "filesystem", topic: "filesystem", strength: "medium",
		title:  "Filesystem or IO failure",
		advice: "Print the fully resolved path and test the smallest file operation in a temporary directory.",
		re:     regexp.MustCompile(`(?i)(no space left on device|disk full|read-only file system|path too long|too many symbolic links|file name too long|is a directory|not a directory|sharing violation|file is locked)`),
	},
	{
		category: "flaky", topic: "flaky", strength: "weak",
		title:  "Intermittent or order-dependent behavior",
		advice: "Measure failure rate, preserve seeds/order and force the suspected interleaving with barriers instead of sleeps.",
		re:     regexp.MustCompile(`(?i)(flaky|intermittent|occasionally|sometimes fails|nondeterministic|non-deterministic|only fails when|passes on rerun)`),
	},
	{
		category: "cache", topic: "cache", strength: "weak",
		title:  "Cache or invalidation suspicion",
		advice: "List cache key fields and invalidation order; compare behavior after restart or with cache disabled.",
		re:     regexp.MustCompile(`(?i)(stale cache|cache miss|invalid cache entry|cache key|negative cache|ttl expired|cache expired)`),
	},
	{
		category: "error-handling", topic: "error-handling", strength: "weak",
		title:  "Error chain or cleanup suspicion",
		advice: "Verify that wrapping preserves cause identity and cleanup does not overwrite the original error.",
		re:     regexp.MustCompile(`(?i)(errors\.Is|errors\.As|failed to close|error while closing|suppressed error|ignored error|defer .*Close|wrapped error lost)`),
	},
	{
		category: "input-validation", topic: "input-validation", strength: "weak",
		title:  "Input validation mismatch",
		advice: "Replay boundary inputs against the entry point and compare validation rules with assumptions deeper in the code.",
		re:     regexp.MustCompile(`(?i)(invalid input|validation failed|missing required (?:field|parameter)|unexpected (?:field|null)|bad request|400 Bad Request)`),
	},
	{
		category: "overflow", topic: "bounds", strength: "strong",
		title:  "Overflow or recursion exhaustion",
		advice: "Check arithmetic width/conversions and recursion termination conditions.",
		re:     regexp.MustCompile(`(?i)(integer overflow|arithmetic overflow|stack overflow|Maximum call stack size exceeded|RecursionError|too many open files)`),
	},
}

var reErrorLine = regexp.MustCompile(`(?i)(^\s*(panic|fatal error|runtime error|error|exception|caused by|traceback|uncaught|--- fail|fail\b|assertionerror|valueerror|typeerror|referenceerror|syntaxerror|indexerror|keyerror|attributeerror|modulenotfounderror|oserror)|error:|exception in thread|panic at|segmentation fault|addresssanitizer|^\s*at\s+\S+\(|^\s*file ".+", line \d+|^[A-Za-z_][\w.]*(?:Error|Exception)\b)`)

// Analyze inspects error or stack-trace text, extracts normalized frames and
// signals, attaches bounded project source context when root is known, and
// proposes hypotheses and next experiments. Suggestions are candidates, not
// conclusions.
func Analyze(root, language, text string) AnalysisResult {
	clean := cleanTraceText(text)
	if len(clean) > MaxAnalysisInput {
		clean = clean[:MaxAnalysisInput]
	}
	parsed := ParseTrace(clean, language, root)
	result := AnalysisResult{
		Language:  parsed.Language,
		Exception: parsed.Exception,
		Message:   strings.TrimSpace(redactOneLine(parsed.Message)),
		Crash:     parsed.Crash,
		Frames:    parsed.Frames,
	}
	if result.Language == "" {
		result.Language = NormalizeLanguage(language)
	}
	for _, frame := range parsed.Frames {
		if frame.Project {
			result.ProjectFrames = append(result.ProjectFrames, frame)
		}
	}
	lines := strings.Split(clean, "\n")
	if len(lines) > 4000 {
		lines = lines[:4000]
	}
	return finishAnalysis(root, result, lines)
}

// finishAnalysis computes signals, signature, suspects, source context,
// hypotheses and next steps for an already parsed AnalysisResult. It is shared
// by text analysis and native minidump/binary analysis.
func finishAnalysis(root string, result AnalysisResult, lines []string) AnalysisResult {
	if len(lines) > 4000 {
		lines = lines[:4000]
	}
	result.Signals = detectSignals(lines)
	result.ErrorLines = extractErrorLines(lines, 12)
	if result.Category == "" && len(result.Signals) > 0 {
		result.Category = result.Signals[0].Category
	}
	if result.Signals == nil && result.Exception == "" && result.Message == "" {
		// Fall back to a plain error line for plain-text failures.
		if line := firstErrorLine(strings.Join(lines, "\n")); line != "" {
			result.Message = redactOneLine(line)
			result.Signals = append(result.Signals, Signal{
				Category: "error", Strength: "weak", Title: "Error text", Matched: redactOneLine(line),
				Advice: "Capture the failing command, exit status and surrounding log lines; reproduce the smallest case.",
				Topic:  "test-failure",
			})
			result.Category = "error"
		}
	}
	result.Signature = ComputeSignature(result)
	result.Suspects = rankSuspects(result)
	result.SourceContext = collectSourceContext(root, result.ProjectFrames, 3)
	result.Hypotheses = suggestHypotheses(result)
	result.NextSteps = suggestNextSteps(result)
	return result
}

// AnalyzeFile reads a text file within a size bound and analyzes it.
func AnalyzeFile(root, language, path string) (AnalysisResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return AnalysisResult{}, err
	}
	if len(data) > MaxAnalysisInput {
		data = data[:MaxAnalysisInput]
	}
	if language == "" {
		language = LanguageFromFile(path)
	}
	if language == "log" {
		language = ""
	}
	return Analyze(root, language, string(data)), nil
}

func detectSignals(lines []string) []Signal {
	var out []Signal
	seen := map[string]bool{}
	for idx, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		for _, rule := range signalRules {
			if len(out) >= 20 {
				return sortSignals(out)
			}
			if !rule.re.MatchString(line) {
				continue
			}
			key := rule.category + "|" + rule.title
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Signal{
				Category: rule.category,
				Strength: rule.strength,
				Title:    rule.title,
				Matched:  redactOneLine(truncateRunes(strings.TrimSpace(line), 240)),
				Line:     idx + 1,
				Advice:   rule.advice,
				Topic:    rule.topic,
			})
		}
	}
	return sortSignals(out)
}

func sortSignals(signals []Signal) []Signal {
	// Stable insertion sort by strength: strong, medium, weak.
	weight := func(strength string) int {
		switch strength {
		case "strong":
			return 3
		case "medium":
			return 2
		default:
			return 1
		}
	}
	for i := 1; i < len(signals); i++ {
		for j := i; j > 0 && weight(signals[j].Strength) > weight(signals[j-1].Strength); j-- {
			signals[j], signals[j-1] = signals[j-1], signals[j]
		}
	}
	return signals
}

func extractErrorLines(lines []string, limit int) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || len(line) > 2000 {
			continue
		}
		if !reErrorLine.MatchString(line) {
			continue
		}
		clean := redactOneLine(truncateRunes(line, 300))
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func rankSuspects(a AnalysisResult) []Suspect {
	var suspects []Suspect
	seen := map[string]bool{}
	add := func(file string, line int, fn, reason string, score int) {
		key := file + ":" + fn
		if file == "" && fn == "" || seen[key] {
			return
		}
		seen[key] = true
		suspects = append(suspects, Suspect{File: file, Line: line, Function: fn, Reason: reason, Score: score})
	}
	for i, frame := range a.ProjectFrames {
		if i >= 6 {
			break
		}
		score := 95 - i*10
		if score < 35 {
			score = 35
		}
		add(frame.File, frame.Line, frame.Func, "project frame in the failure stack", score)
	}
	if len(suspects) == 0 {
		for i, frame := range a.Frames {
			if i >= 3 {
				break
			}
			add(frame.File, frame.Line, frame.Func, "stack frame (no workspace source match)", 50-i*10)
		}
	}
	if len(suspects) < 4 && a.Category != "" {
		if topic, ok := FindTopic(a.Category); ok {
			for _, check := range topic.Checks {
				if len(suspects) >= 6 {
					break
				}
				// Checks are guidance, not code locations; only add a generic
				// category suspect once so ranking stays location-oriented.
				_ = check
			}
		}
	}
	return suspects
}

func collectSourceContext(root string, frames []Frame, limit int) []SourceSnippet {
	if root == "" || limit <= 0 {
		return nil
	}
	var out []SourceSnippet
	total := 0
	for _, frame := range frames {
		if len(out) >= limit || frame.Line <= 0 {
			continue
		}
		path, ok := resolveInsideRoot(root, frame.File)
		if !ok {
			continue
		}
		snippet, start, err := readSourceSnippet(path, frame.Line, 6, 1600)
		if err != nil || strings.TrimSpace(snippet) == "" {
			continue
		}
		if total+len(snippet) > 6000 {
			break
		}
		total += len(snippet)
		out = append(out, SourceSnippet{
			File:      filepath.ToSlash(frame.File),
			StartLine: start,
			Line:      frame.Line,
			Function:  frame.Func,
			Excerpt:   snippet,
		})
	}
	return out
}

func resolveInsideRoot(root, file string) (string, bool) {
	if root == "" || file == "" {
		return "", false
	}
	rel, ok := workspaceRelative(root, file)
	if !ok {
		return "", false
	}
	abs := filepath.Join(filepath.Clean(root), filepath.FromSlash(rel))
	// Re-check containment after joining.
	check, err := filepath.Rel(filepath.Clean(root), abs)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return "", false
	}
	return abs, true
}

func readSourceSnippet(path string, line, radius, maxBytes int) (string, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	start := line - radius
	if start < 1 {
		start = 1
	}
	end := line + radius
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64<<10), 256<<10)
	var b strings.Builder
	current := 0
	firstIncluded := 0
	for scanner.Scan() {
		current++
		if current < start {
			continue
		}
		if current > end {
			break
		}
		if firstIncluded == 0 {
			firstIncluded = current
		}
		text := strings.TrimRight(scanner.Text(), " \t")
		text = redactLinePreservingCode(text)
		if len(text) > 400 {
			text = text[:400]
		}
		lineText := text
		if len(lineText) > 0 {
			b.WriteString(lineText)
		}
		b.WriteByte('\n')
		if b.Len() >= maxBytes {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return "", 0, err
	}
	excerpt := b.String()
	if len(excerpt) > maxBytes {
		excerpt = excerpt[:maxBytes]
	}
	return strings.TrimRight(excerpt, "\n"), firstIncluded, nil
}

func suggestHypotheses(a AnalysisResult) []SuggestedHypothesis {
	var out []SuggestedHypothesis
	add := func(s SuggestedHypothesis) {
		if len(out) >= 6 || strings.TrimSpace(s.Statement) == "" {
			return
		}
		for _, existing := range out {
			if existing.Statement == s.Statement {
				return
			}
		}
		out = append(out, s)
	}
	cat := a.Category
	switch cat {
	case "nil-deref":
		add(SuggestedHypothesis{
			Statement:  "The value is never initialized on this path (zero value or absent response), and the error branch that should stop execution continues.",
			Prediction: "Inspecting the value and the error just before the dereference shows a zero/nil value with a missing initialization or swallowed error.",
			TestPlan:   "Place a breakpoint or logpoint before the failing dereference, print the value/type and the error returned by the producer, and find the last assignment.",
			Category:   cat, Topic: "nil-deref",
		})
		add(SuggestedHypothesis{
			Statement:  "A guard or optional field is checked on a different value/copy than the one actually dereferenced (typed nil, shadowed variable, aliasing).",
			Prediction: "The guard sees a non-nil/different value while the dereferenced variable is nil or stale.",
			TestPlan:   "Break at the guard and at the dereference; compare identities/types. Simplify by removing the guard change and confirming the failure returns.",
			Category:   cat, Topic: "nil-deref",
		})
	case "bounds":
		add(SuggestedHypothesis{
			Statement:  "An index or length check is off by one or uses the wrong unit/length for the data at this boundary.",
			Prediction: "At the failing boundary the index equals len/size (or length is stale) while empty/single-element inputs show the same mismatch.",
			TestPlan:   "Print index, length, capacity/offset before the access and run empty, one-element and one-past-limit inputs.",
			Category:   cat, Topic: "bounds",
		})
	case "concurrency":
		add(SuggestedHypothesis{
			Statement:  "Shared state is read/written by more than one goroutine/thread without a happens-before edge, or ownership outlives the request.",
			Prediction: "The race detector reports two conflicting accesses and the failure disappears or changes when access is serialized.",
			TestPlan:   "Run the smallest reproducer under the race detector several times and capture the conflicting stack pair; identify every owner.",
			Category:   cat, Topic: "concurrency",
		})
		add(SuggestedHypothesis{
			Statement:  "A goroutine or async task captures a loop variable, response object or context that is reused/mutated after it starts.",
			Prediction: "Adding an explicit copy or waiting for completion before mutation removes the failure, and the captured value is visibly changed.",
			TestPlan:   "Log the captured value in the worker and the value after the loop/handler returns; compare with a serial execution.",
			Category:   cat, Topic: "concurrency",
		})
	case "deadlock":
		add(SuggestedHypothesis{
			Statement:  "A lock, transaction or bounded pool is held while waiting for another resource or callback that needs it, creating a cycle.",
			Prediction: "A goroutine/thread dump shows waiters blocked on locks or pool while an owner is blocked in I/O or another lock.",
			TestPlan:   "Capture the stuck stacks, list lock order per path, and force two concurrent operations with a barrier and strict timeout.",
			Category:   cat, Topic: "deadlock",
		})
	case "resource-leak", "memory":
		add(SuggestedHypothesis{
			Statement:  "A resource (file/socket/body/connection/timer/goroutine/large object) is not released on an error or early-return path.",
			Prediction: "Descriptors, pool waiters, goroutines or live heap grow with each iteration and match the acquire/release mismatch.",
			TestPlan:   "Run the reproducer in a loop and record counts/profiles before and after; audit every acquire's cleanup path.",
			Category:   cat, Topic: cat,
		})
	case "serialization":
		add(SuggestedHypothesis{
			Statement:  "The payload bytes, content type or field types differ from what the decoder expects (empty/truncated body, wrong type, consumed stream).",
			Prediction: "Logging the bounded raw payload and decoding it offline reproduces the error at the exact field or byte offset.",
			TestPlan:   "Capture raw bytes and length at the boundary; decode into a permissive map/raw structure to locate the mismatched field.",
			Category:   cat, Topic: "serialization",
		})
	case "time":
		add(SuggestedHypothesis{
			Statement:  "A wall-clock, timezone or unit (seconds vs milliseconds) assumption disagrees with the deadline/comparison owner.",
			Prediction: "With a controlled clock or explicit timezone the decision flips, and logging deadline/start/elapsed shows the mismatch.",
			TestPlan:   "Inject a fake clock or fixed timezone, log deadline and elapsed time at each boundary, and compare UTC with the failing zone.",
			Category:   cat, Topic: "time",
		})
	case "network":
		add(SuggestedHypothesis{
			Statement:  "The peer is unreachable or rejected at the DNS/proxy/TLS/protocol layer because the failing environment resolves a different host, trust store or listener.",
			Prediction: "Testing the exact host/port from the failing process shows resolution/connect/TLS failure, while a direct test from another environment succeeds.",
			TestPlan:   "Resolve the host from the failing environment, check listeners/proxy/CA variables, and test against a local listener to see whether the request arrives.",
			Category:   cat, Topic: "network",
		})
	case "environment":
		add(SuggestedHypothesis{
			Statement:  "The failing runtime resolves a different executable, module, config file or working directory than the working environment.",
			Prediction: "The resolved path/version/effective config differs between the two environments and overriding it reproduces or fixes the failure.",
			TestPlan:   "Print resolved executable/module paths, versions, cwd and effective config (redacted) in both environments; run from another directory.",
			Category:   cat, Topic: "environment",
		})
	case "database":
		add(SuggestedHypothesis{
			Statement:  "The query's bound values, schema/migration state or transaction boundary disagree with the data the code assumes.",
			Prediction: "Running the query on a copy of the failing data shows zero/conflicting rows, a missing column/table or lock wait matching the error.",
			TestPlan:   "Capture SQL and bound values, inspect actual schema and migration version, and reproduce with two concurrent transactions if locking is suspected.",
			Category:   cat, Topic: "database",
		})
	case "auth-permission":
		add(SuggestedHypothesis{
			Statement:  "The caller's identity, token claims, role, tenant or filesystem permission does not satisfy the enforcing boundary.",
			Prediction: "The policy decision logs the principal and claims; using a fresh known-valid credential or correct process identity changes the decision.",
			TestPlan:   "Decode token claims (audience/issuer/scope/expiry), check the enforcing boundary and file/process identity, and replay with a known-valid credential.",
			Category:   cat, Topic: "auth-permission",
		})
	case "frontend":
		add(SuggestedHypothesis{
			Statement:  "A client state value is undefined/stale when rendering or an effect loop re-triggers itself because of unstable dependencies.",
			Prediction: "Capturing the DOM, console and network at failure time shows the missing/undefined value or repeated effect renders.",
			TestPlan:   "Capture console/network/DOM snapshot, stub one API response shape (loading/empty/error), and toggle effects one at a time.",
			Category:   cat, Topic: "frontend",
		})
	case "build":
		add(SuggestedHypothesis{
			Statement:  "The first compiler/type error is caused by a version/build-tag/generated-code mismatch or interface signature drift.",
			Prediction: "The narrowest compile command reports the same first error, and cleaning caches or reverting the newest signature change removes it.",
			TestPlan:   "Run the narrowest compile/typecheck command, confirm tool version and generated files, and isolate the newest change.",
			Category:   cat, Topic: "build",
		})
	case "test-failure":
		add(SuggestedHypothesis{
			Statement:  "The test's expected contract, fixture or shared state differs from actual behavior, or the implementation violates the contract.",
			Prediction: "Running only the failing test with fixed seed/time shows a deterministic expected/actual mismatch, and inspecting both sides identifies which side is wrong.",
			TestPlan:   "Quote exact expected/actual values, run alone then with package/full suite, inspect fixtures/mocks and the contract before changing code.",
			Category:   cat, Topic: "test-failure",
		})
	case "flaky":
		add(SuggestedHypothesis{
			Statement:  "The failure depends on ordering, timing or leaked state between runs rather than a deterministic input defect.",
			Prediction: "Repeated runs with matched conditions show a measurable failure rate and the failing seed/order reproduces the same failure.",
			TestPlan:   "Record seeds/order, run alone vs shuffled vs parallel, preserve a failing seed, and force the suspected order with a barrier.",
			Category:   cat, Topic: "flaky",
		})
	case "cache":
		add(SuggestedHypothesis{
			Statement:  "A cached value survives invalidation or its key omits a dimension (tenant/version/query) that changes the answer.",
			Prediction: "Restarting/clearing the cache or disabling it makes the behavior correct, and logging key/hit/miss shows a stale or colliding entry.",
			TestPlan:   "Disable the cache, update twice with different tenants/versions, and log cache key, hit/miss and source version.",
			Category:   cat, Topic: "cache",
		})
	case "error-handling":
		add(SuggestedHypothesis{
			Statement:  "An error is ignored, overwritten by cleanup, or wrapped without preserving identity, so the caller continues or reports the wrong cause.",
			Prediction: "Returning a synthetic error at the boundary reveals where it is replaced/ignored, and preserving the original cause changes the decision.",
			TestPlan:   "Trace every return/wrap/close branch, log error chains, and remove one fallback to expose the original failure.",
			Category:   cat, Topic: "error-handling",
		})
	case "filesystem":
		add(SuggestedHypothesis{
			Statement:  "The resolved path, permissions, disk space or file locking differs from what the code expects.",
			Prediction: "Printing the resolved path and opening/writing a file in a short temporary directory isolates the failing filesystem operation.",
			TestPlan:   "Print cwd + resolved path, create the smallest file reproducer in a temp directory, and check metadata/permissions/handles.",
			Category:   cat, Topic: "filesystem",
		})
	case "input-validation":
		add(SuggestedHypothesis{
			Statement:  "An input shape (empty, null, oversized, malformed, duplicate) bypasses or contradicts validation at a deeper layer.",
			Prediction: "Replaying boundary inputs against the entry point shows which value is accepted and which invariant is violated first.",
			TestPlan:   "Replay empty/whitespace/null/max-length/Unicode cases against the entry point and add an assertion at the deepest function.",
			Category:   cat, Topic: "input-validation",
		})
	}
	if len(a.ProjectFrames) > 0 {
		top := a.ProjectFrames[0]
		loc := frameLocation(top)
		add(SuggestedHypothesis{
			Statement:  "The defect originates at or immediately before " + top.Func + " in " + loc + ", where an assumed value or invariant is violated.",
			Prediction: "Inspecting arguments/locals at that frame on a failing run shows the invalid value that is not present on a passing run.",
			TestPlan:   "Set a breakpoint or logpoint at " + loc + ", print arguments and the values used by the failing operation, and compare with a passing input.",
		})
	} else if len(a.Frames) > 0 {
		top := a.Frames[0]
		add(SuggestedHypothesis{
			Statement:  "The failure is triggered at " + top.Func + " (" + frameLocation(top) + ") before external/library frames unwind it.",
			Prediction: "Inspecting the frame's inputs shows the invalid state that leads to the error.",
			TestPlan:   "Capture a full symbolicated stack and inspect the arguments at the innermost application frame.",
		})
	} else if a.Message != "" {
		add(SuggestedHypothesis{
			Statement:  "The reported error directly identifies the violated operation; the remaining question is which producer supplied the invalid state.",
			Prediction: "Tracing the failing operation backward to its inputs shows the first incorrect value.",
			TestPlan:   "Search for the exact error text, inspect the emitting condition, and add a boundary log before it.",
		})
	}
	return out
}

func suggestNextSteps(a AnalysisResult) []string {
	var steps []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] || len(steps) >= 12 {
			return
		}
		seen[s] = true
		steps = append(steps, s)
	}
	if a.Category != "" {
		if topic, ok := FindTopic(a.Category); ok {
			for _, exp := range topic.Experiments {
				add(exp)
				if len(steps) >= 4 {
					break
				}
			}
		}
	}
	if len(a.ProjectFrames) > 0 {
		top := a.ProjectFrames[0]
		add("Set a breakpoint or logpoint at " + top.Func + " in " + frameLocation(top) + " and inspect arguments/locals on a failing run.")
		add("Run debug_run kind git to rank recent commits touching " + top.File + " and blame the failing line.")
		if a.Language == "go" && a.Category == "concurrency" {
			add("Rerun the narrow reproducer with go test -race (or go run -race) and preserve the complete race report.")
		}
	}
	if len(a.SourceContext) > 0 {
		add("Read the attached source context around the top project frame and identify the guard/transition where the invariant breaks.")
	}
	add("Record each experiment as a diagnostic run and attach its output as evidence; decide hypotheses only with evidence IDs.")
	add("After the fix, run debug_run kind verify with the original reproducer to confirm the signature is absent.")
	return steps
}

func frameLocation(f Frame) string {
	if f.File == "" {
		return f.Func
	}
	if f.Line > 0 {
		return f.File + ":" + itoa(f.Line)
	}
	return f.File
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func redactOneLine(s string) string {
	s = strings.TrimSpace(Redact(s))
	return strings.Join(strings.Fields(s), " ")
}

// redactLinePreservingCode masks obvious secrets in a source line while
// keeping indentation and code punctuation intact.
func redactLinePreservingCode(line string) string {
	if strings.TrimSpace(line) == "" {
		return line
	}
	redacted := Redact(line)
	return redacted
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}
