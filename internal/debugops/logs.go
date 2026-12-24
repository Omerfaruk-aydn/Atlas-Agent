package debugops

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	reLogLevel    = regexp.MustCompile(`(?i)\b(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL|CRITICAL|PANIC)\b`)
	reLogTime     = regexp.MustCompile(`\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d{1,9})?(?:Z|[+-]\d{2}:?\d{2})?|\d{2}/[A-Za-z]{3}/\d{4}:\d{2}:\d{2}:\d{2} [+-]\d{4}`)
	reLogQuoted   = regexp.MustCompile(`"[^"]{0,120}"|'[^']{0,120}'`)
	reCorrelation = regexp.MustCompile(`(?i)\b(request[_-]?id|req[_-]?id|trace[_-]?id|span[_-]?id|correlation[_-]?id|session[_-]?id|user[_-]?id|tenant[_-]?id|order[_-]?id)\b["']?\s*[:=]\s*["']?([A-Za-z0-9_.:@-]{3,80})`)
)

var logLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05.999",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05.999",
	"2006-01-02 15:04:05",
	"2006/01/02 15:04:05",
	"02/Jan/2006:15:04:05 -0700",
	"02/Jan/2006:15:04:05",
}

type logEntry struct {
	level   string
	message string
	time    time.Time
	hasTime bool
	lineNo  int
	raw     string
}

// AnalyzeLogs groups, counts and classifies log lines, extracts error
// signals and correlations, and computes a stable failure signature. It is
// deterministic and bounded; no model call is made.
func AnalyzeLogs(text, language string) LogAnalysis {
	clean := cleanTraceText(text)
	clean = strings.TrimSuffix(clean, "\n")
	var rawLines []string
	if clean != "" {
		rawLines = strings.Split(clean, "\n")
	}
	totalLines := len(rawLines)
	if len(rawLines) > MaxLogLines {
		rawLines = rawLines[:MaxLogLines]
	}
	analysis := LogAnalysis{
		Lines:  totalLines,
		Counts: map[string]int{"error": 0, "warn": 0, "fatal": 0, "info": 0, "debug": 0, "other": 0},
	}
	if totalLines > len(rawLines) {
		analysis.Summary = fmt.Sprintf("%d lines (analyzed first %d). ", totalLines, len(rawLines))
	}

	entries := make([]logEntry, 0, len(rawLines))
	for idx, raw := range rawLines {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		entry := parseLogEntry(line, idx+1)
		entries = append(entries, entry)
		switch entry.level {
		case "error":
			analysis.Counts["error"]++
		case "warn":
			analysis.Counts["warn"]++
		case "fatal":
			analysis.Counts["fatal"]++
		case "info":
			analysis.Counts["info"]++
		case "debug":
			analysis.Counts["debug"]++
		default:
			analysis.Counts["other"]++
		}
	}

	type groupState struct {
		group LogGroup
		times []time.Time
	}
	groups := map[string]*groupState{}
	var errorStates []*groupState
	correlationCounts := map[string]map[string]int{}
	firstErrorIndex, lastErrorIndex := -1, -1
	for i := range entries {
		entry := &entries[i]
		level := entry.level
		msg := entry.message
		if msg == "" {
			msg = entry.raw
		}
		isError := level == "error" || level == "fatal" || (level == "" && looksLikeErrorLine(msg))
		if isError {
			if firstErrorIndex < 0 {
				firstErrorIndex = i
			}
			lastErrorIndex = i
			for _, m := range reCorrelation.FindAllStringSubmatch(entry.raw, -1) {
				kind := strings.ToLower(m[1])
				value := m[2]
				if correlationCounts[kind] == nil {
					correlationCounts[kind] = map[string]int{}
				}
				correlationCounts[kind][value]++
			}
		}
		if !isError && level != "warn" && level != "info" && level != "" {
			continue
		}
		if level == "" && !isError {
			continue
		}
		template := normalizeLogMessage(msg)
		key := level + "|" + template
		state := groups[key]
		if state == nil {
			state = &groupState{group: LogGroup{
				Template: template,
				Level:    level,
				Example:  redactOneLine(truncateRunes(entry.raw, 320)),
				Line:     entry.lineNo,
				FirstAt:  formatLogTime(entry),
				LastAt:   formatLogTime(entry),
			}}
			groups[key] = state
			if isError {
				errorStates = append(errorStates, state)
			}
		}
		state.group.Count++
		state.group.Example = redactOneLine(truncateRunes(entry.raw, 320))
		state.group.Line = entry.lineNo
		if entry.hasTime {
			state.times = append(state.times, entry.time)
			t := entry.time.UTC().Format(time.RFC3339)
			if state.group.FirstAt == "" {
				state.group.FirstAt = t
			}
			state.group.LastAt = t
		}
		// Keep the first example of the first error template stable, but
		// refresh the example line number so inspection points at an early
		// occurrence rather than the last.
		_ = i
	}

	allStates := make([]*groupState, 0, len(groups))
	for _, state := range groups {
		allStates = append(allStates, state)
	}
	sort.SliceStable(allStates, func(i, j int) bool {
		if allStates[i].group.Count == allStates[j].group.Count {
			return allStates[i].group.Line < allStates[j].group.Line
		}
		return allStates[i].group.Count > allStates[j].group.Count
	})
	for i, state := range allStates {
		if i >= 30 {
			break
		}
		analysis.Groups = append(analysis.Groups, state.group)
	}
	sort.SliceStable(errorStates, func(i, j int) bool {
		if errorStates[i].group.Count == errorStates[j].group.Count {
			return errorStates[i].group.Line < errorStates[j].group.Line
		}
		return errorStates[i].group.Count > errorStates[j].group.Count
	})
	for i, state := range errorStates {
		if i >= 20 {
			break
		}
		analysis.Errors = append(analysis.Errors, state.group)
	}

	// Error timeline buckets by minute across the whole log.
	bucketCounts := map[string]int{}
	for i := range entries {
		entry := &entries[i]
		if !entry.hasTime {
			continue
		}
		if entry.level != "error" && entry.level != "fatal" && !looksLikeErrorLine(entry.raw) {
			continue
		}
		key := entry.time.UTC().Format("2006-01-02T15:04Z")
		bucketCounts[key]++
	}
	keys := make([]string, 0, len(bucketCounts))
	for key := range bucketCounts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		if i >= 60 {
			break
		}
		analysis.Buckets = append(analysis.Buckets, LogBucket{Start: key, Count: bucketCounts[key]})
	}

	// Signals scan every line for category patterns (including continuation
	// lines that carry stack traces without their own level).
	analysis.Signals = detectSignals(rawLines)
	if firstErrorIndex >= 0 {
		analysis.FirstError = redactOneLine(truncateRunes(entries[firstErrorIndex].raw, 400))
	}
	if lastErrorIndex >= 0 {
		analysis.LastError = redactOneLine(truncateRunes(entries[lastErrorIndex].raw, 400))
	}

	// Correlations.
	corrKinds := make([]string, 0, len(correlationCounts))
	for kind := range correlationCounts {
		corrKinds = append(corrKinds, kind)
	}
	sort.Strings(corrKinds)
	for _, kind := range corrKinds {
		values := correlationCounts[kind]
		type pair struct {
			value string
			count int
		}
		list := make([]pair, 0, len(values))
		for value, count := range values {
			list = append(list, pair{value, count})
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].count == list[j].count {
				return list[i].value < list[j].value
			}
			return list[i].count > list[j].count
		})
		for i, p := range list {
			if i >= 3 || len(analysis.Correlations) >= 12 {
				break
			}
			analysis.Correlations = append(analysis.Correlations, fmt.Sprintf("%s=%s (%d occurrence(s) in error lines)", kind, p.value, p.count))
		}
	}

	// Signature: prefer a real trace if the logs contain one, otherwise the
	// first normalized error line.
	parsed := ParseTrace(clean, language, "")
	if parsed.Matched {
		analysis.Signature = ComputeSignature(AnalysisResult{
			Language: parsed.Language, Exception: parsed.Exception, Message: parsed.Message, Frames: parsed.Frames,
		})
	}
	if analysis.Signature == "" && analysis.FirstError != "" {
		analysis.Signature = ComputeSignature(AnalysisResult{Message: analysis.FirstError})
	}
	if analysis.Summary == "" {
		analysis.Summary = fmt.Sprintf("%d lines", totalLines)
	}
	analysis.Summary = strings.TrimSpace(fmt.Sprintf("%s: %d error, %d fatal, %d warn, %d info (%d distinct message templates)",
		analysis.Summary, analysis.Counts["error"], analysis.Counts["fatal"], analysis.Counts["warn"], analysis.Counts["info"], len(groups)))
	if len(analysis.Errors) > 0 {
		analysis.Summary += fmt.Sprintf("; top error: %s x%d", analysis.Errors[0].Template, analysis.Errors[0].Count)
	}
	return analysis
}

func parseLogEntry(line string, lineNo int) logEntry {
	entry := logEntry{raw: line, lineNo: lineNo, message: line}
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			level := ""
			for _, key := range []string{"level", "severity", "lvl", "loglevel", "log_level"} {
				if v, ok := obj[key]; ok {
					level = normalizeLogLevel(fmt.Sprint(v))
					if level != "" {
						break
					}
				}
			}
			msg := ""
			for _, key := range []string{"msg", "message", "error", "err", "event"} {
				if v, ok := obj[key]; ok && v != nil {
					part := strings.TrimSpace(fmt.Sprint(v))
					if part != "" {
						if msg != "" {
							msg += " | "
						}
						msg += part
					}
				}
			}
			if msg != "" {
				entry.message = msg
			}
			if level == "" && looksLikeErrorLine(entry.message) {
				level = "error"
			}
			entry.level = level
			for _, key := range []string{"time", "ts", "timestamp", "@timestamp", "datetime", "date"} {
				if v, ok := obj[key]; ok {
					if t, ok := parseLogTimeValue(fmt.Sprint(v)); ok {
						entry.time = t
						entry.hasTime = true
						break
					}
				}
			}
			return entry
		}
	}
	// Text logs: timestamp prefix if present, level token if present.
	if match := reLogTime.FindString(line); match != "" {
		if t, ok := parseLogTimeValue(match); ok {
			entry.time = t
			entry.hasTime = true
		}
	}
	if m := reLogLevel.FindStringSubmatch(line); m != nil {
		entry.level = normalizeLogLevel(m[1])
		// Strip the timestamp and level from the message when forming the
		// template so occurrences group together.
		msg := line
		if entry.hasTime && len(m[0]) > 0 {
			if idx := strings.Index(msg, m[0]); idx >= 0 {
				rest := msg[idx+len(m[0]):]
				rest = strings.TrimLeft(rest, " \t:|-[]")
				if rest != "" {
					msg = rest
				}
			}
		}
		if entry.hasTime {
			if loc := reLogTime.FindStringIndex(msg); loc != nil {
				msg = strings.TrimLeft(msg[loc[1]:], " \t:|-[]")
			}
		}
		if msg != "" {
			entry.message = msg
		}
	} else if entry.hasTime {
		if loc := reLogTime.FindStringIndex(line); loc != nil {
			rest := strings.TrimLeft(line[loc[1]:], " \t:|-[]")
			if rest != "" {
				entry.message = rest
			}
		}
		if looksLikeErrorLine(entry.message) {
			entry.level = "error"
		}
	} else if looksLikeErrorLine(entry.message) {
		entry.level = "error"
	}
	return entry
}

func normalizeLogLevel(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "TRACE", "DEBUG", "DEBUGGING":
		return "debug"
	case "INFO", "NOTICE":
		return "info"
	case "WARN", "WARNING":
		return "warn"
	case "ERROR", "ERR":
		return "error"
	case "FATAL", "CRITICAL", "PANIC", "EMERG", "ALERT":
		return "fatal"
	default:
		return ""
	}
}

func looksLikeErrorLine(line string) bool {
	lower := strings.ToLower(line)
	for _, marker := range []string{"error", "exception", "panic", "fatal", "failed", "failure", "traceback", "segmentation fault", "timed out", "timeout", "refused", "denied"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func parseLogTimeValue(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(strings.Trim(raw, "[]"))
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range logLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func formatLogTime(entry *logEntry) string {
	if entry == nil || !entry.hasTime {
		return ""
	}
	return entry.time.UTC().Format(time.RFC3339)
}

func normalizeLogMessage(msg string) string {
	s := strings.ToLower(strings.TrimSpace(msg))
	s = reLogQuoted.ReplaceAllString(s, `"<str>"`)
	s = reUUID.ReplaceAllString(s, "<uuid>")
	s = reHexAddr.ReplaceAllString(s, "0x#")
	s = reLongHex.ReplaceAllString(s, "<hex>")
	s = reNumbers.ReplaceAllString(s, "#")
	s = reSpaces.ReplaceAllString(s, " ")
	s = strings.Trim(s, " \t")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
