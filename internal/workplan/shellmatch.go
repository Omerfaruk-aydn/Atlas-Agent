package workplan

import (
	"strings"
)

// This file parses the subset of POSIX shell syntax needed to decide whether
// a command the agent ran really executed a required verification command.
// A plain substring search is not enough: the command text can appear inside
// a heredoc, a quoted argument, a comment or an unrelated program's argument
// without ever having been executed. The parser turns a command line into
// simple segments and compares their words, while ignoring heredoc bodies,
// redirections and wrapper prefixes.

// shellToken is one word of a simple command. Redirection tokens are kept
// separate so their filenames never look like command words.
type shellToken struct {
	text        string
	redir       bool
	needsTarget bool
}

// shellSegment is one simple command between shell control operators.
type shellSegment struct {
	words     []string
	env       map[string]string
	sepBefore string
	negated   bool
}

type heredocSpec struct {
	delim     string
	stripTabs bool
}

// Satisfies reports whether a command that was run counts as running the
// required one. The run may wrap it (cd into a directory first, set an
// environment variable, pipe the output to a pager), but it must not discard
// the exit status with "|| ..." after it, since then a passing run proves
// nothing. Whitespace differences are ignored. Text inside heredoc bodies,
// quoted literals and comments is not a command and never matches.
func Satisfies(ran, required string) bool {
	reqSegs := parseShell(required)
	if len(reqSegs) == 0 {
		return false
	}
	ranSegs := parseShell(ran)
	if len(ranSegs) == 0 {
		return false
	}
	if len(reqSegs) == 1 {
		req := reqSegs[0]
		for i, seg := range ranSegs {
			if !segmentMatches(seg, req) || seg.negated || req.negated {
				continue
			}
			if seg.sepBefore == "||" || continuationDiscards(ranSegs, i) {
				continue
			}
			return true
		}
		return false
	}
	for start := 0; start+len(reqSegs) <= len(ranSegs); start++ {
		ok := true
		for j, req := range reqSegs {
			seg := ranSegs[start+j]
			if !segmentMatches(seg, req) || seg.negated || req.negated {
				ok = false
				break
			}
			if j > 0 && seg.sepBefore != req.sepBefore {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if ranSegs[start].sepBefore == "||" {
			continue
		}
		if continuationDiscards(ranSegs, start+len(reqSegs)-1) {
			continue
		}
		return true
	}
	return false
}

func segmentMatches(seg, req shellSegment) bool {
	if len(req.words) == 0 || len(seg.words) < len(req.words) {
		return false
	}
	for key, value := range req.env {
		if got, ok := seg.env[key]; !ok || got != value {
			return false
		}
	}
	for i, word := range req.words {
		if seg.words[i] != word {
			return false
		}
	}
	return true
}

// continuationDiscards reports whether the rest of the command line throws
// away the exit status of the matched segment.
func continuationDiscards(segs []shellSegment, matched int) bool {
	for j := matched + 1; j < len(segs); j++ {
		sep := segs[j].sepBefore
		if sep == "||" {
			return true
		}
		if (sep == ";" || sep == "\n") && len(segs[j].words) == 2 && segs[j].words[0] == "exit" && segs[j].words[1] == "0" {
			return true
		}
	}
	return false
}

func parseShell(command string) []shellSegment {
	var segs []shellSegment
	var toks []shellToken
	sepBefore := ""
	var heredocs []heredocSpec

	var cur strings.Builder
	hasToken := false
	flushTok := func() {
		if !hasToken {
			return
		}
		toks = append(toks, shellToken{text: cur.String()})
		cur.Reset()
		hasToken = false
	}
	flushSeg := func(op string) {
		flushTok()
		if len(toks) > 0 {
			segs = append(segs, makeSegment(toks, sepBefore))
			toks = nil
			sepBefore = op
			return
		}
		switch op {
		case "\n":
			// A newline right after a continuation operator is only layout.
			if sepBefore != "&&" && sepBefore != "||" && sepBefore != "|" {
				sepBefore = "\n"
			}
		case ";", "&":
			if sepBefore != "&&" && sepBefore != "||" && sepBefore != "|" {
				sepBefore = op
			}
		default:
			sepBefore = op
		}
	}
	appendRedir := func(token string) {
		toks = append(toks, shellToken{text: token, redir: true, needsTarget: redirectionNeedsTarget(token)})
	}

	// scanQuoted scans a quoted shell word starting at i and returns the
	// unquoted value and the index after its closing quote.
	scanQuoted := func(s string, i int) (string, int, bool) {
		quote := s[i]
		var b strings.Builder
		i++
		if quote == '\'' {
			for i < len(s) && s[i] != '\'' {
				b.WriteByte(s[i])
				i++
			}
			if i < len(s) {
				i++
			}
			return b.String(), i, true
		}
		for i < len(s) && s[i] != '"' {
			if s[i] == '\\' && i+1 < len(s) {
				next := s[i+1]
				if next == '\n' {
					i += 2
					continue
				}
				if next == '"' || next == '\\' || next == '$' || next == '`' {
					b.WriteByte(next)
					i += 2
					continue
				}
			}
			b.WriteByte(s[i])
			i++
		}
		if i < len(s) {
			i++
		}
		return b.String(), i, true
	}

	i := 0
	for i < len(command) {
		c := command[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
			flushTok()
		case c == '\n':
			i++
			flushSeg("\n")
			for _, hd := range heredocs {
				i = skipHeredocBody(command, i, hd)
			}
			heredocs = nil
		case c == '#' && !hasToken:
			// A comment runs to the end of the line, unless it is in the
			// middle of a word (echo foo#bar).
			for i < len(command) && command[i] != '\n' {
				i++
			}
		case c == '\\':
			if i+1 < len(command) {
				if command[i+1] == '\n' {
					i += 2
					continue
				}
				cur.WriteByte(command[i+1])
				hasToken = true
				i += 2
				continue
			}
			i++
		case c == '\'' || c == '"':
			value, next, _ := scanQuoted(command, i)
			cur.WriteString(value)
			hasToken = true
			i = next
		case c == '`':
			// Backticks are an argument, not a separate command.
			end := strings.IndexByte(command[i+1:], '`')
			if end < 0 {
				cur.WriteString(command[i:])
				hasToken = true
				i = len(command)
			} else {
				cur.WriteString(command[i : i+1+end+1])
				hasToken = true
				i += end + 2
			}
		case c == '$' && i+1 < len(command) && command[i+1] == '(':
			// Preserve command substitutions as part of one argument so
			// spaces inside $(...) do not split the surrounding command.
			value, next := scanSubstitution(command, i)
			cur.WriteString(value)
			hasToken = true
			i = next
		case c == '<' && i+1 < len(command) && command[i+1] == '<' && (i+2 >= len(command) || command[i+2] != '<'):
			// Heredoc: consume the delimiter now and skip its body when the
			// line ends. The body is data, never commands.
			flushTok()
			i += 2
			stripTabs := false
			if i < len(command) && command[i] == '-' {
				stripTabs = true
				i++
			}
			for i < len(command) && (command[i] == ' ' || command[i] == '\t') {
				i++
			}
			var delim strings.Builder
			for i < len(command) {
				ch := command[i]
				if ch == ' ' || ch == '\t' || ch == '\n' || ch == ';' || ch == '|' || ch == '&' || ch == '(' || ch == ')' {
					break
				}
				if ch == '\'' || ch == '"' {
					value, next, _ := scanQuoted(command, i)
					delim.WriteString(value)
					i = next
					continue
				}
				if ch == '\\' && i+1 < len(command) {
					delim.WriteByte(command[i+1])
					i += 2
					continue
				}
				delim.WriteByte(ch)
				i++
			}
			heredocs = append(heredocs, heredocSpec{delim: delim.String(), stripTabs: stripTabs})
		case c == '>' || c == '<' || (c == '&' && i+1 < len(command) && command[i+1] == '>'):
			// Redirections are not command words. An fd prefix such as 2> is
			// part of the redirection token, not an argument to the program.
			prefix := ""
			if hasToken && isDigits(cur.String()) {
				prefix = cur.String()
				cur.Reset()
				hasToken = false
			} else {
				flushTok()
			}
			op := ""
			if c == '&' {
				op = "&>"
				i += 2
			} else if c == '>' && i+1 < len(command) && command[i+1] == '>' {
				op = ">>"
				i += 2
			} else if c == '<' && i+1 < len(command) && command[i+1] == '<' && i+2 < len(command) && command[i+2] == '<' {
				op = "<<<"
				i += 3
			} else {
				op = string(c)
				i++
			}
			if op == "&>" && i < len(command) && command[i] == '>' {
				op = "&>>"
				i++
			}
			var token strings.Builder
			token.WriteString(prefix)
			token.WriteString(op)
			// Attached target or fd duplication, for example >file, 2>&1, >&2.
			for i < len(command) {
				ch := command[i]
				if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == ';' || ch == '|' || ch == '(' || ch == ')' {
					break
				}
				if ch == '&' {
					if i+1 < len(command) && (isDigit(command[i+1]) || command[i+1] == '-') {
						token.WriteByte(ch)
						i++
						continue
					}
					break
				}
				if ch == '<' || ch == '>' {
					break
				}
				if ch == '\'' || ch == '"' {
					value, next, _ := scanQuoted(command, i)
					token.WriteString(value)
					i = next
					continue
				}
				if ch == '\\' && i+1 < len(command) {
					token.WriteByte(command[i+1])
					i += 2
					continue
				}
				token.WriteByte(ch)
				i++
			}
			appendRedir(token.String())
		case c == '&' && i+1 < len(command) && command[i+1] == '&':
			flushSeg("&&")
			i += 2
		case c == '|' && i+1 < len(command) && command[i+1] == '|':
			flushSeg("||")
			i += 2
		case c == '|':
			flushSeg("|")
			i++
		case c == ';':
			flushSeg(";")
			i++
		case c == '&':
			flushSeg("&")
			i++
		case c == '(' || c == ')':
			flushTok()
			i++
		default:
			cur.WriteByte(c)
			hasToken = true
			i++
		}
	}
	flushTok()
	if len(toks) > 0 {
		segs = append(segs, makeSegment(toks, sepBefore))
	}
	// Drop segments with no command word left after redirections.
	out := segs[:0]
	for _, seg := range segs {
		if len(seg.words) > 0 || len(seg.env) > 0 {
			out = append(out, seg)
		}
	}
	return out
}

func makeSegment(toks []shellToken, sepBefore string) shellSegment {
	seg := shellSegment{sepBefore: sepBefore, env: map[string]string{}}
	words := make([]string, 0, len(toks))
	for i := 0; i < len(toks); i++ {
		tok := toks[i]
		if tok.redir {
			if tok.needsTarget && i+1 < len(toks) {
				i++
			}
			continue
		}
		words = append(words, tok.text)
	}
	if len(words) > 0 && words[0] == "!" {
		seg.negated = true
		words = words[1:]
	}
	// Leading environment assignments set the command's environment; they
	// are comparison metadata, not part of the executable name.
	for len(words) > 0 && isEnvAssignment(words[0]) {
		key, value, _ := strings.Cut(words[0], "=")
		seg.env[key] = value
		words = words[1:]
	}
	words = stripShellWrappers(words, seg.env)
	seg.words = words
	return seg
}

func stripShellWrappers(words []string, env map[string]string) []string {
	for len(words) > 0 {
		switch words[0] {
		case "env":
			words = words[1:]
			for len(words) > 0 && strings.HasPrefix(words[0], "-") {
				if (words[0] == "-u" || words[0] == "-C") && len(words) > 1 {
					words = words[2:]
				} else {
					words = words[1:]
				}
			}
			for len(words) > 0 && isEnvAssignment(words[0]) {
				key, value, _ := strings.Cut(words[0], "=")
				env[key] = value
				words = words[1:]
			}
		case "cross-env":
			words = words[1:]
			for len(words) > 0 && isEnvAssignment(words[0]) {
				key, value, _ := strings.Cut(words[0], "=")
				env[key] = value
				words = words[1:]
			}
		case "timeout":
			words = words[1:]
			for len(words) > 0 && strings.HasPrefix(words[0], "-") {
				if (words[0] == "-s" || words[0] == "--signal" || words[0] == "-k" || words[0] == "--kill-after") && len(words) > 1 {
					words = words[2:]
				} else {
					words = words[1:]
				}
			}
			if len(words) > 0 {
				words = words[1:] // duration
			}
		case "nice":
			words = words[1:]
			if len(words) > 0 && words[0] == "-n" && len(words) > 1 {
				words = words[2:]
			} else if len(words) > 0 && strings.HasPrefix(words[0], "-") && isDigits(words[0][1:]) {
				words = words[1:]
			}
		case "sudo":
			words = words[1:]
			for len(words) > 0 && strings.HasPrefix(words[0], "-") {
				if (words[0] == "-u" || words[0] == "-g" || words[0] == "-p" || words[0] == "-C" || words[0] == "-h") && len(words) > 1 {
					words = words[2:]
				} else {
					words = words[1:]
				}
			}
			for len(words) > 0 && isEnvAssignment(words[0]) {
				key, value, _ := strings.Cut(words[0], "=")
				env[key] = value
				words = words[1:]
			}
		case "nohup", "time", "command", "builtin", "exec", "setsid":
			words = words[1:]
		case "stdbuf":
			words = words[1:]
			for len(words) > 0 && strings.HasPrefix(words[0], "-") {
				if (words[0] == "-i" || words[0] == "-o" || words[0] == "-e") && len(words) > 1 && !strings.HasPrefix(words[0], "--") {
					words = words[2:]
				} else {
					words = words[1:]
				}
			}
		default:
			return words
		}
	}
	return words
}

func skipHeredocBody(command string, i int, hd heredocSpec) int {
	for i < len(command) {
		end := strings.IndexByte(command[i:], '\n')
		line := command[i:]
		next := len(command)
		if end >= 0 {
			line = command[i : i+end]
			next = i + end + 1
		}
		line = strings.TrimSuffix(line, "\r")
		if hd.stripTabs {
			line = strings.TrimLeft(line, "\t")
		}
		i = next
		if line == hd.delim {
			break
		}
	}
	return i
}

func redirectionNeedsTarget(token string) bool {
	s := token
	if strings.HasPrefix(s, "&>") {
		s = s[1:]
	}
	digits := 0
	for digits < len(s) && isDigit(s[digits]) {
		digits++
	}
	if digits > 0 && digits < len(s) && (s[digits] == '>' || s[digits] == '<') {
		s = s[digits:]
	}
	switch {
	case strings.HasPrefix(s, "<<<"):
		return len(s) == 3
	case strings.HasPrefix(s, "<"):
		return s == "<"
	case strings.HasPrefix(s, ">>"):
		return s == ">>"
	case strings.HasPrefix(s, ">"):
		if s == ">" {
			return true
		}
		// >&2, >&- redirect to an fd; >file has its target attached.
		return false
	}
	return false
}

func isEnvAssignment(word string) bool {
	key, _, ok := strings.Cut(word, "=")
	if !ok || key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		ch := key[i]
		if ch == '_' || (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (i > 0 && ch >= '0' && ch <= '9') {
			continue
		}
		return false
	}
	return true
}

func scanSubstitution(command string, start int) (string, int) {
	depth := 0
	for i := start; i < len(command); i++ {
		switch command[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return command[start : i+1], i + 1
			}
		}
	}
	return command[start:], len(command)
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}
