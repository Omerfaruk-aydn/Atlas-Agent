package autopsy

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	// Timestamp extractor for free-form logs and stack traces.
	rfc3339Re = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)

	// Go stack trace patterns.
	goPanicRe     = regexp.MustCompile(`(?m)(?:^|\s)panic:\s*(.+)$`)
	goFatalRe     = regexp.MustCompile(`(?m)(?:^|\s)fatal error:\s*(.+)$`)
	goGoroutineRe = regexp.MustCompile(`(?m)^goroutine\s+\d+\s+\[[^\]]+\]:`)
	goFileLineRe  = regexp.MustCompile(`^\s+(.+?\.go):(\d+)(?:\s+\+0x[0-9a-fA-F]+)?\s*$`)
	goFuncLineRe  = regexp.MustCompile(`^([A-Za-z0-9_./*()\[\]-]+)\(.*\)\s*$`)

	// Python traceback patterns.
	pyHeaderRe = regexp.MustCompile(`(?m)^Traceback \(most recent call last\):`)
	pyFrameRe  = regexp.MustCompile(`^\s*File "([^"]+)", line (\d+)(?:, in (.+))?$`)
	pyErrRe    = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.]*(?:Error|Exception|Warning|Exit|Interrupt))(?::\s*(.*))?$`)

	// JS/TS stack trace patterns.
	jsHeaderRe      = regexp.MustCompile(`^([A-Za-z_$][A-Za-z0-9_$]*(?:Error|Exception)):\s*(.*)$`)
	jsFrameWithFnRe = regexp.MustCompile(`^\s+at\s+(.+?)\s+\((.+?):(\d+):(\d+)\)\s*$`)
	jsFrameBareRe   = regexp.MustCompile(`^\s+at\s+(.+?):(\d+):(\d+)\s*$`)

	// Java stack trace patterns.
	javaHeaderRe = regexp.MustCompile(`^(?:Caused by:\s*)?([a-zA-Z0-9_.$]+(?:Exception|Error|Throwable))(?::\s*(.*))?$`)
	javaFrameRe  = regexp.MustCompile(`^\s+at\s+([a-zA-Z0-9_.$<>]+)\(([^():]+):(\d+)\)\s*$`)
)

// ParseIncident normalizes a production failure payload (Go/Python/JS/Java
// stack trace, structured JSON log, Sentry-like event, or HAR archive) into an
// Incident. Unknown formats are preserved raw and explicitly flagged without
// guessing.
func ParseIncident(raw string) Incident {
	trimmed := strings.TrimSpace(raw)
	base := Incident{
		Format:      FormatUnknown,
		Raw:         raw,
		Environment: map[string]string{},
	}
	if trimmed == "" {
		base.Flagged = true
		base.ParseWarnings = append(base.ParseWarnings, "Empty incident payload; kept raw without guessing.")
		base.Signature = BuildSignature(base)
		return base
	}

	// Structured JSON formats are checked first when the payload is valid JSON.
	if strings.HasPrefix(trimmed, "{") {
		if inc, ok := parseJSONPayload(trimmed, raw); ok {
			if len(inc.Timestamps) == 0 {
				inc.Timestamps = extractTimestamps(raw)
			}
			inc.Signature = BuildSignature(inc)
			return inc
		}
	}

	// Language stack trace parsers in descending order of structural specificity.
	if inc, ok := parsePythonTraceback(raw); ok {
		inc.Timestamps = extractTimestamps(raw)
		inc.Signature = BuildSignature(inc)
		return inc
	}
	if inc, ok := parseGoStack(raw); ok {
		inc.Timestamps = extractTimestamps(raw)
		inc.Signature = BuildSignature(inc)
		return inc
	}
	if inc, ok := parseJavaStack(raw); ok {
		inc.Timestamps = extractTimestamps(raw)
		inc.Signature = BuildSignature(inc)
		return inc
	}
	if inc, ok := parseJSStack(raw); ok {
		inc.Timestamps = extractTimestamps(raw)
		inc.Signature = BuildSignature(inc)
		return inc
	}

	// Unknown format: keep raw, flag explicitly, never guess silently.
	base.Flagged = true
	base.Timestamps = extractTimestamps(raw)
	base.ParseWarnings = append(base.ParseWarnings, "Unrecognized incident format; payload kept raw and flagged for manual/agent inspection.")
	base.Signature = BuildSignature(base)
	return base
}

func parseJSONPayload(trimmed, raw string) (Incident, bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return Incident{}, false
	}

	// 1. HAR archive: {"log": {"entries": [...]}}.
	if logRaw, ok := obj["log"].(map[string]any); ok {
		if _, hasEntries := logRaw["entries"].([]any); hasEntries {
			return parseHAR(logRaw, raw), true
		}
	}

	// 2. Sentry-like event: has "exception" with "values" or "event_id" + "platform".
	if exc, ok := obj["exception"].(map[string]any); ok {
		if _, hasValues := exc["values"].([]any); hasValues {
			return parseSentryEvent(obj, raw), true
		}
	}

	// 3. Structured JSON log: requires at least one recognizable log field.
	if isStructuredLog(obj) {
		return parseStructuredJSONLog(obj, raw), true
	}

	// Valid JSON, but not a known incident schema: flag as unknown.
	return Incident{
		Format:        FormatUnknown,
		Flagged:       true,
		ParseWarnings: []string{"JSON object does not match HAR, Sentry event, or structured log schemas; kept raw and flagged."},
		Environment:   map[string]string{},
		Raw:           raw,
	}, true
}

func isStructuredLog(obj map[string]any) bool {
	knownKeys := []string{"level", "severity", "msg", "message", "error", "err", "stack", "stacktrace", "traceback", "exception"}
	hits := 0
	for _, k := range knownKeys {
		if _, ok := obj[k]; ok {
			hits++
		}
	}
	return hits >= 2 || obj["error"] != nil || obj["err"] != nil || obj["stack"] != nil || obj["stacktrace"] != nil
}

func parseHAR(logObj map[string]any, raw string) Incident {
	inc := Incident{
		Format:      FormatHAR,
		Environment: map[string]string{},
		Raw:         raw,
	}
	if creator, ok := logObj["creator"].(map[string]any); ok {
		if name := asString(creator["name"]); name != "" {
			inc.Environment["har_creator"] = name
		}
	}
	entries, _ := logObj["entries"].([]any)
	var chosen map[string]any
	for _, e := range entries {
		em, ok := e.(map[string]any)
		if !ok {
			continue
		}
		resp, _ := em["response"].(map[string]any)
		status := asInt(resp["status"])
		if status >= 400 || status == 0 {
			chosen = em
			break
		}
	}
	if chosen == nil && len(entries) > 0 {
		chosen, _ = entries[len(entries)-1].(map[string]any)
		inc.ParseWarnings = append(inc.ParseWarnings, "No HTTP >=400 entry found in HAR; selected last entry.")
	}
	if chosen == nil {
		inc.Flagged = true
		inc.ParseWarnings = append(inc.ParseWarnings, "HAR log contains no entries.")
		return inc
	}

	if ts := parseTimestampString(asString(chosen["startedDateTime"])); !ts.IsZero() {
		inc.Timestamps = append(inc.Timestamps, ts)
	}

	req := &RequestInput{
		Headers: map[string]string{},
		Query:   map[string]string{},
	}
	if reqObj, ok := chosen["request"].(map[string]any); ok {
		req.Method = asString(reqObj["method"])
		req.URL = asString(reqObj["url"])
		for _, h := range asSlice(reqObj["headers"]) {
			if hm, ok := h.(map[string]any); ok {
				name := asString(hm["name"])
				if name != "" {
					req.Headers[name] = asString(hm["value"])
				}
			}
		}
		for _, q := range asSlice(reqObj["queryString"]) {
			if qm, ok := q.(map[string]any); ok {
				name := asString(qm["name"])
				if name != "" {
					req.Query[name] = asString(qm["value"])
				}
			}
		}
		if len(req.Query) == 0 && req.URL != "" {
			if parsed, err := url.Parse(req.URL); err == nil {
				for k, vals := range parsed.Query() {
					if len(vals) > 0 {
						req.Query[k] = vals[0]
					}
				}
			}
		}
		if postData, ok := reqObj["postData"].(map[string]any); ok {
			req.Body = asString(postData["text"])
		}
	}
	if respObj, ok := chosen["response"].(map[string]any); ok {
		req.ResponseStatus = asInt(respObj["status"])
		statusText := asString(respObj["statusText"])
		if content, ok := respObj["content"].(map[string]any); ok {
			req.ResponseBody = asString(content["text"])
		}
		inc.ErrorType = fmt.Sprintf("HTTP_%d", req.ResponseStatus)
		inc.Severity = "error"
		inc.Message = strings.TrimSpace(fmt.Sprintf("%s %s -> %d %s", req.Method, req.URL, req.ResponseStatus, statusText))

		// If the response body contains an embedded stack trace, extract its
		// frames and more specific error type.
		if req.ResponseBody != "" {
			if embedded := parseEmbeddedStack(req.ResponseBody); len(embedded.Frames) > 0 {
				inc.Frames = embedded.Frames
				if embedded.ErrorType != "" {
					inc.ErrorType = embedded.ErrorType
				}
				if embedded.Message != "" {
					inc.Message = embedded.Message
				}
			}
		}
	}
	inc.Request = req
	return inc
}

func parseSentryEvent(obj map[string]any, raw string) Incident {
	inc := Incident{
		Format:      FormatSentryEvent,
		Severity:    firstNonEmpty(asString(obj["level"]), "error"),
		Environment: map[string]string{},
		Raw:         raw,
	}
	for _, key := range []string{"platform", "environment", "release", "server_name"} {
		if v := asString(obj[key]); v != "" {
			inc.Environment[key] = v
		}
	}
	if tags, ok := obj["tags"].(map[string]any); ok {
		for k, v := range tags {
			if s := asString(v); s != "" {
				inc.Environment["tag."+k] = s
			}
		}
	}
	if ts := parseTimestampAny(obj["timestamp"]); !ts.IsZero() {
		inc.Timestamps = append(inc.Timestamps, ts)
	}
	if reqObj, ok := obj["request"].(map[string]any); ok {
		req := &RequestInput{
			Method:  asString(reqObj["method"]),
			URL:     asString(reqObj["url"]),
			Body:    asString(reqObj["data"]),
			Headers: map[string]string{},
			Query:   map[string]string{},
		}
		if hdrs, ok := reqObj["headers"].(map[string]any); ok {
			for k, v := range hdrs {
				req.Headers[k] = asString(v)
			}
		}
		inc.Request = req
	}

	exc, _ := obj["exception"].(map[string]any)
	values := asSlice(exc["values"])
	// Use the last exception value (innermost/most specific in Sentry), falling
	// back to the first if only one exists.
	for idx := len(values) - 1; idx >= 0; idx-- {
		vm, ok := values[idx].(map[string]any)
		if !ok {
			continue
		}
		if inc.ErrorType == "" {
			inc.ErrorType = asString(vm["type"])
		}
		if inc.Message == "" {
			inc.Message = asString(vm["value"])
		}
		st, ok := vm["stacktrace"].(map[string]any)
		if !ok {
			continue
		}
		rawFrames := asSlice(st["frames"])
		// Sentry lists frames oldest-first; reverse so top-of-stack is index 0.
		for i := len(rawFrames) - 1; i >= 0; i-- {
			fm, ok := rawFrames[i].(map[string]any)
			if !ok {
				continue
			}
			file := firstNonEmpty(asString(fm["abs_path"]), asString(fm["filename"]))
			fn := asString(fm["function"])
			line := asInt(fm["lineno"])
			col := asInt(fm["colno"])
			inc.Frames = append(inc.Frames, Frame{
				Raw:      fmt.Sprintf("%s (%s:%d)", fn, file, line),
				Function: fn,
				File:     file,
				Line:     line,
				Column:   col,
			})
		}
		if len(inc.Frames) > 0 {
			break
		}
	}
	if inc.Message == "" {
		inc.Message = asString(obj["message"])
	}
	return inc
}

func parseStructuredJSONLog(obj map[string]any, raw string) Incident {
	inc := Incident{
		Format:      FormatJSONLog,
		Severity:    firstNonEmpty(asString(obj["level"]), asString(obj["severity"]), "error"),
		Environment: map[string]string{},
		Raw:         raw,
	}
	for _, key := range []string{"service", "env", "environment", "version", "host", "hostname", "go_version", "runtime"} {
		if v := asString(obj[key]); v != "" {
			inc.Environment[key] = v
		}
	}
	for _, tsKey := range []string{"timestamp", "time", "ts", "@timestamp", "datetime"} {
		if ts := parseTimestampAny(obj[tsKey]); !ts.IsZero() {
			inc.Timestamps = append(inc.Timestamps, ts)
			break
		}
	}

	inc.ErrorType = firstNonEmpty(asString(obj["error_type"]), asString(obj["err_type"]), asString(obj["type"]))
	errText := firstNonEmpty(asString(obj["error"]), asString(obj["err"]))
	msgText := firstNonEmpty(asString(obj["msg"]), asString(obj["message"]))
	if errText != "" && msgText != "" && errText != msgText {
		inc.Message = msgText + ": " + errText
	} else {
		inc.Message = firstNonEmpty(errText, msgText)
	}

	if reqObj, ok := obj["request"].(map[string]any); ok {
		inc.Request = &RequestInput{
			Method: asString(reqObj["method"]),
			URL:    firstNonEmpty(asString(reqObj["url"]), asString(reqObj["path"])),
			Body:   asString(reqObj["body"]),
		}
	}

	stackStr := firstNonEmpty(asString(obj["stack"]), asString(obj["stacktrace"]), asString(obj["traceback"]))
	if stackStr != "" {
		embedded := parseEmbeddedStack(stackStr)
		inc.Frames = embedded.Frames
		if inc.ErrorType == "" {
			inc.ErrorType = embedded.ErrorType
		}
		if inc.Message == "" {
			inc.Message = embedded.Message
		}
	}
	if inc.ErrorType == "" {
		if t, _ := splitErrorPrefix(firstNonEmpty(errText, msgText)); t != "" {
			inc.ErrorType = t
		} else {
			inc.ErrorType = "LogError"
		}
	}
	return inc
}

func parseEmbeddedStack(stack string) Incident {
	if inc, ok := parsePythonTraceback(stack); ok {
		return inc
	}
	if inc, ok := parseGoStack(stack); ok {
		return inc
	}
	if inc, ok := parseJavaStack(stack); ok {
		return inc
	}
	if inc, ok := parseJSStack(stack); ok {
		return inc
	}
	return Incident{}
}

func parseGoStack(raw string) (Incident, bool) {
	hasGoroutine := goGoroutineRe.MatchString(raw)
	panicMatch := goPanicRe.FindStringSubmatch(raw)
	fatalMatch := goFatalRe.FindStringSubmatch(raw)
	if !hasGoroutine && len(panicMatch) == 0 && len(fatalMatch) == 0 {
		return Incident{}, false
	}

	inc := Incident{
		Format:      FormatGoStack,
		Severity:    "fatal",
		Environment: map[string]string{"runtime": "go"},
		Raw:         raw,
	}
	switch {
	case len(panicMatch) > 1:
		msg := strings.TrimSpace(panicMatch[1])
		inc.ErrorType, inc.Message = classifyGoPanic(msg)
	case len(fatalMatch) > 1:
		inc.ErrorType = "fatal error"
		inc.Message = strings.TrimSpace(fatalMatch[1])
	default:
		inc.ErrorType = "panic"
	}

	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var pendingFn string
	for _, line := range lines {
		if m := goFileLineRe.FindStringSubmatch(line); len(m) == 3 {
			lineNum, _ := strconv.Atoi(m[2])
			inc.Frames = append(inc.Frames, Frame{
				Raw:      strings.TrimSpace(pendingFn + " -> " + strings.TrimSpace(line)),
				Function: pendingFn,
				File:     strings.TrimSpace(m[1]),
				Line:     lineNum,
			})
			pendingFn = ""
			continue
		}
		trimmed := strings.TrimSpace(line)
		if m := goFuncLineRe.FindStringSubmatch(trimmed); len(m) == 2 && !strings.HasPrefix(trimmed, "created by ") {
			pendingFn = m[1]
		}
	}
	if len(inc.Frames) == 0 && !hasGoroutine {
		return Incident{}, false
	}
	return inc, true
}

func classifyGoPanic(msg string) (string, string) {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "nil pointer dereference"):
		return "runtime error: nil pointer dereference", msg
	case strings.Contains(lower, "index out of range"):
		return "runtime error: index out of range", msg
	case strings.Contains(lower, "slice bounds out of range"):
		return "runtime error: slice bounds out of range", msg
	case strings.Contains(lower, "integer divide by zero"):
		return "runtime error: integer divide by zero", msg
	case strings.Contains(lower, "assignment to entry in nil map"):
		return "runtime error: assignment to entry in nil map", msg
	case strings.Contains(lower, "interface conversion"):
		return "runtime error: interface conversion", msg
	case strings.HasPrefix(lower, "runtime error:"):
		return "runtime error", msg
	default:
		return "panic", msg
	}
}

func parsePythonTraceback(raw string) (Incident, bool) {
	if !pyHeaderRe.MatchString(raw) {
		return Incident{}, false
	}
	inc := Incident{
		Format:      FormatPythonTrace,
		Severity:    "error",
		Environment: map[string]string{"runtime": "python"},
		Raw:         raw,
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var frames []Frame
	for _, line := range lines {
		if m := pyFrameRe.FindStringSubmatch(line); len(m) >= 3 {
			lineNum, _ := strconv.Atoi(m[2])
			fn := ""
			if len(m) > 3 {
				fn = strings.TrimSpace(m[3])
			}
			frames = append(frames, Frame{
				Raw:      strings.TrimSpace(line),
				Function: fn,
				File:     m[1],
				Line:     lineNum,
			})
		}
	}
	// Python tracebacks are oldest-first; reverse so top-of-stack is index 0.
	for i, j := 0, len(frames)-1; i < j; i, j = i+1, j-1 {
		frames[i], frames[j] = frames[j], frames[i]
	}
	inc.Frames = frames

	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if m := pyErrRe.FindStringSubmatch(line); len(m) >= 2 {
			inc.ErrorType = m[1]
			if len(m) > 2 {
				inc.Message = strings.TrimSpace(m[2])
			}
			break
		}
	}
	return inc, true
}

func parseJSStack(raw string) (Incident, bool) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	inc := Incident{
		Format:      FormatJSStack,
		Severity:    "error",
		Environment: map[string]string{"runtime": "javascript"},
		Raw:         raw,
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inc.ErrorType == "" {
			if m := jsHeaderRe.FindStringSubmatch(trimmed); len(m) == 3 {
				inc.ErrorType = m[1]
				inc.Message = strings.TrimSpace(m[2])
				continue
			}
		}
		if m := jsFrameWithFnRe.FindStringSubmatch(line); len(m) == 5 {
			lineNum, _ := strconv.Atoi(m[3])
			colNum, _ := strconv.Atoi(m[4])
			inc.Frames = append(inc.Frames, Frame{
				Raw:      trimmed,
				Function: strings.TrimSpace(m[1]),
				File:     strings.TrimSpace(m[2]),
				Line:     lineNum,
				Column:   colNum,
			})
			continue
		}
		if m := jsFrameBareRe.FindStringSubmatch(line); len(m) == 4 {
			lineNum, _ := strconv.Atoi(m[2])
			colNum, _ := strconv.Atoi(m[3])
			inc.Frames = append(inc.Frames, Frame{
				Raw:    trimmed,
				File:   strings.TrimSpace(m[1]),
				Line:   lineNum,
				Column: colNum,
			})
		}
	}
	if len(inc.Frames) == 0 {
		return Incident{}, false
	}
	if inc.ErrorType == "" {
		inc.ErrorType = "Error"
	}
	return inc, true
}

func parseJavaStack(raw string) (Incident, bool) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	inc := Incident{
		Format:      FormatJavaStack,
		Severity:    "error",
		Environment: map[string]string{"runtime": "java"},
		Raw:         raw,
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := javaHeaderRe.FindStringSubmatch(trimmed); len(m) >= 2 && strings.Contains(m[1], ".") {
			// Prefer the innermost "Caused by" exception when present.
			if inc.ErrorType == "" || strings.HasPrefix(trimmed, "Caused by:") {
				inc.ErrorType = m[1]
				if len(m) > 2 {
					inc.Message = strings.TrimSpace(m[2])
				}
			}
			continue
		}
		if m := javaFrameRe.FindStringSubmatch(line); len(m) == 4 {
			lineNum, _ := strconv.Atoi(m[3])
			inc.Frames = append(inc.Frames, Frame{
				Raw:      trimmed,
				Function: m[1],
				File:     javaFilePath(m[1], m[2]),
				Line:     lineNum,
			})
		}
	}
	if len(inc.Frames) == 0 {
		return Incident{}, false
	}
	if inc.ErrorType == "" {
		inc.ErrorType = "java.lang.Exception"
	}
	return inc, true
}

// javaFilePath derives a package-qualified relative file path from a Java
// class.method frame and source filename, e.g. com.acme.Foo.bar + Foo.java ->
// com/acme/Foo.java.
func javaFilePath(fn, file string) string {
	idx := strings.LastIndex(fn, ".")
	if idx <= 0 {
		return file
	}
	classPath := fn[:idx]
	pkgEnd := strings.LastIndex(classPath, ".")
	if pkgEnd <= 0 {
		return file
	}
	pkg := strings.ReplaceAll(classPath[:pkgEnd], ".", "/")
	return pkg + "/" + file
}

func splitErrorPrefix(text string) (string, string) {
	idx := strings.Index(text, ":")
	if idx <= 0 || idx > 64 {
		return "", text
	}
	prefix := strings.TrimSpace(text[:idx])
	if strings.ContainsAny(prefix, " \t\n") {
		return "", text
	}
	return prefix, strings.TrimSpace(text[idx+1:])
}

func extractTimestamps(raw string) []time.Time {
	matches := rfc3339Re.FindAllString(raw, 8)
	var out []time.Time
	seen := map[int64]bool{}
	for _, m := range matches {
		if ts := parseTimestampString(m); !ts.IsZero() && !seen[ts.UnixNano()] {
			seen[ts.UnixNano()] = true
			out = append(out, ts)
		}
	}
	return out
}

func parseTimestampAny(v any) time.Time {
	switch x := v.(type) {
	case string:
		return parseTimestampString(x)
	case float64:
		if x > 1e12 {
			return time.UnixMilli(int64(x)).UTC()
		}
		if x > 1e9 {
			return time.Unix(int64(x), 0).UTC()
		}
	}
	return time.Time{}
}

func parseTimestampString(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts.UTC()
		}
	}
	return time.Time{}
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return ""
	}
}

func asInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
