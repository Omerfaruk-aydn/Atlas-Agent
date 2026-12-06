package invariantforge

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	stmtKeywordsPy = regexp.MustCompile(`^(return|raise|assert|if|elif|else|while|for|def|class|import|from|with|try|except|finally|yield|del|pass|break|continue|lambda|global|nonlocal|async|await|@)\b`)
	stmtKeywordsTS = regexp.MustCompile(`^(return|throw|const|let|var|if|else|for|while|do|switch|case|default|import|export|function|class|break|continue|try|catch|finally|yield|async|await|\}|\{|//|/\*|\*)`)
	pyAssignRE     = regexp.MustCompile(`^[A-Za-z_][\w\.\[\]'"]*\s*(?:[-+*/]?=)\s*\S`)
	pyCallRE       = regexp.MustCompile(`^[A-Za-z_][\w\.]*\(.*\)$`)
	tsAssignRE     = regexp.MustCompile(`^[A-Za-z_$][\w$\.\[\]'"]*\s*(?:[-+*/]?=)\s*[^=].*;$`)
	tsCallRE       = regexp.MustCompile(`^[A-Za-z_$][\w$\.]*\(.*\);$`)
	identCharRE    = regexp.MustCompile(`[A-Za-z0-9_$.]`)
)

// textMutants mutates a Python or TypeScript function by scanning its source
// outside strings and comments.
func textMutants(lang Language, src string, f *Func, max int) []Mutant {
	if f.StartOff < 0 || f.EndOff > len(src) || f.StartOff >= f.EndOff {
		return nil
	}
	lt := newLineTable(src)
	var raws []rawMutation
	add := func(off, end int, repl, op, desc string) {
		raws = append(raws, rawMutation{off: off, end: end, repl: repl, op: op, desc: desc, line: lt.line(off)})
	}
	body := src[f.StartOff:f.EndOff]
	code := maskNonCode(lang, body) // Same length; strings and comments blanked.
	isPy := lang == LangPython
	at := func(i int) byte {
		if i < 0 || i >= len(code) {
			return ' '
		}
		return code[i]
	}
	spaced := func(i, n int) bool { return at(i-1) == ' ' && at(i+n) == ' ' }

	for i := 0; i < len(code); i++ {
		g := f.StartOff + i
		rest := code[i:]
		switch {
		case strings.HasPrefix(rest, "===") || strings.HasPrefix(rest, "!=="):
			repl := "!=="
			if rest[0] == '!' {
				repl = "==="
			}
			add(g, g+3, repl, OpComparison, fmt.Sprintf("replace `%s` with `%s`", rest[:3], repl))
			i += 2
		case strings.HasPrefix(rest, "<=") || strings.HasPrefix(rest, ">=") || strings.HasPrefix(rest, "==") || strings.HasPrefix(rest, "!="):
			pair := map[string][2]string{
				"<=": {"<", OpBoundary}, ">=": {">", OpBoundary}, "==": {"!=", OpComparison}, "!=": {"==", OpComparison},
			}[rest[:2]]
			add(g, g+2, pair[0], pair[1], fmt.Sprintf("replace `%s` with `%s`", rest[:2], pair[0]))
			if rest[:2] == "<=" || rest[:2] == ">=" {
				neg := map[string]string{"<=": ">", ">=": "<"}[rest[:2]]
				add(g, g+2, neg, OpComparison, fmt.Sprintf("replace `%s` with `%s`", rest[:2], neg))
			}
			i++
		case !isPy && (strings.HasPrefix(rest, "&&") || strings.HasPrefix(rest, "||")):
			repl := map[string]string{"&&": "||", "||": "&&"}[rest[:2]]
			add(g, g+2, repl, OpBoolean, fmt.Sprintf("replace `%s` with `%s`", rest[:2], repl))
			i++
		case rest[0] == '<' || rest[0] == '>':
			if spaced(i, 1) && at(i+1) != '=' {
				repl, neg := map[byte]string{'<': "<=", '>': ">="}[rest[0]], map[byte]string{'<': ">=", '>': "<="}[rest[0]]
				add(g, g+1, repl, OpBoundary, fmt.Sprintf("replace `%c` with `%s`", rest[0], repl))
				add(g, g+1, neg, OpComparison, fmt.Sprintf("replace `%c` with `%s`", rest[0], neg))
			}
		case rest[0] == '+' || rest[0] == '-' || rest[0] == '*':
			if spaced(i, 1) {
				repl := map[byte]string{'+': "-", '-': "+", '*': "/"}[rest[0]]
				add(g, g+1, repl, OpArithmetic, fmt.Sprintf("replace `%c` with `%s`", rest[0], repl))
			}
		case !isPy && rest[0] == '!' && at(i+1) != '=' && at(i+1) != ' ':
			add(g, g+1, "", OpBoolean, "remove negation")
		case identStart(rest[0]) && (i == 0 || !identCharRE.Match([]byte{code[i-1]})):
			j := i
			for j < len(code) && (identCharRE.Match([]byte{code[j]}) && code[j] != '.') {
				j++
			}
			word := code[i:j]
			switch {
			case isPy && word == "and":
				add(g, g+j-i, "or", OpBoolean, "replace `and` with `or`")
			case isPy && word == "or":
				add(g, g+j-i, "and", OpBoolean, "replace `or` with `and`")
			case isPy && word == "not" && at(j) == ' ':
				add(g, g+j-i+1, "", OpBoolean, "remove `not`")
			case isPy && word == "True":
				add(g, g+4, "False", OpBoolean, "replace `True` with `False`")
			case isPy && word == "False":
				add(g, g+5, "True", OpBoolean, "replace `False` with `True`")
			case !isPy && word == "true":
				add(g, g+4, "false", OpBoolean, "replace `true` with `false`")
			case !isPy && word == "false":
				add(g, g+5, "true", OpBoolean, "replace `false` with `true`")
			}
			i = j - 1
		case rest[0] >= '0' && rest[0] <= '9' && (i == 0 || !identCharRE.Match([]byte{code[i-1]})):
			j := i
			for j < len(code) && code[j] >= '0' && code[j] <= '9' {
				j++
			}
			if j < len(code) && (code[j] == '.' || code[j] == 'e' || code[j] == 'x' || identCharRE.Match([]byte{code[j]})) {
				i = j
				continue
			}
			n, err := strconv.ParseInt(code[i:j], 10, 64)
			if err == nil && n < 1<<40 {
				add(g, g+j-i, strconv.FormatInt(n+1, 10), OpBoundary, fmt.Sprintf("replace constant %d with %d", n, n+1))
				if n > 0 {
					add(g, g+j-i, strconv.FormatInt(n-1, 10), OpBoundary, fmt.Sprintf("replace constant %d with %d", n, n-1))
				}
			}
			i = j - 1
		}
	}

	// Line-oriented operators: return values and statement deletion.
	pos := 0
	for _, line := range strings.SplitAfter(body, "\n") {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r\n"))
		lead := len(line) - len(strings.TrimLeft(line, " \t"))
		start := f.StartOff + pos + lead
		end := f.StartOff + pos + len(strings.TrimRight(line, "\r\n"))
		pos += len(line)
		if trimmed == "" || start >= end {
			continue
		}
		maskedLine := strings.TrimSpace(strings.TrimRight(maskNonCode(lang, line), "\r\n"))
		if maskedLine == "" {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "return ") && !isPy && strings.HasSuffix(trimmed, ";"):
			expr := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "return "), ";"))
			if expr != "undefined" && !strings.ContainsAny(expr[:1], "({[") {
				add(start, end, "return undefined;", OpReturn, fmt.Sprintf("replace returned value `%s` with `undefined`", clip(expr)))
			}
		case strings.HasPrefix(trimmed, "return ") && isPy:
			expr := strings.TrimSpace(strings.TrimPrefix(trimmed, "return "))
			if expr != "None" && !strings.ContainsAny(expr[:1], "([{") {
				add(start, end, "return None", OpReturn, fmt.Sprintf("replace returned value `%s` with `None`", clip(expr)))
			}
		case isPy && !stmtKeywordsPy.MatchString(trimmed) && (pyAssignRE.MatchString(trimmed) || pyCallRE.MatchString(trimmed)) && balanced(maskedLine):
			add(start, end, "pass", OpDeletion, fmt.Sprintf("delete statement `%s`", clip(trimmed)))
		case !isPy && !stmtKeywordsTS.MatchString(trimmed) && (tsAssignRE.MatchString(trimmed) || tsCallRE.MatchString(trimmed)) && balanced(maskedLine):
			add(start, end, ";", OpDeletion, fmt.Sprintf("delete statement `%s`", clip(trimmed)))
		}
	}

	raws = sampleMutations(raws, max)
	var out []Mutant
	for _, r := range raws {
		mutated := src[:r.off] + r.repl + src[r.end:]
		sum := sha1.Sum([]byte(fmt.Sprintf("%s|%s|%d|%s", f.Name, r.op, r.off, r.repl)))
		out = append(out, Mutant{ID: hex.EncodeToString(sum[:4]), Func: f.Name, File: f.File, Line: r.line, Operator: r.op, Description: r.desc, Source: []byte(mutated)})
	}
	return out
}

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

func identStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func balanced(s string) bool {
	d := 0
	for _, c := range s {
		switch c {
		case '(', '[', '{':
			d++
		case ')', ']', '}':
			d--
		}
	}
	return d == 0
}

// maskNonCode returns s with string contents and comments replaced by spaces
// (newlines are kept), so byte offsets still line up.
func maskNonCode(lang Language, s string) string {
	b := []byte(s)
	blank := func(from, to int) {
		for k := from; k < to && k < len(b); k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case lang == LangPython && c == '#', lang != LangPython && c == '/' && i+1 < len(b) && b[i+1] == '/':
			j := i
			for j < len(b) && b[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case lang != LangPython && c == '/' && i+1 < len(b) && b[i+1] == '*':
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				blank(i, len(b))
				return string(b)
			}
			blank(i, i+j+4)
			i += j + 3
		case c == '"' || c == '\'' || c == '`':
			q := c
			triple := lang == LangPython && i+2 < len(b) && b[i+1] == q && b[i+2] == q
			j := i + 1
			if triple {
				j = i + 3
				for j+2 < len(b) && !(b[j] == q && b[j+1] == q && b[j+2] == q) {
					j++
				}
				blank(i, min(j+3, len(b)))
				i = min(j+2, len(b))
				continue
			}
			for j < len(b) && b[j] != q {
				if b[j] == '\\' {
					j += 2
					continue
				}
				if b[j] == '\n' && q != '`' {
					break
				}
				j++
			}
			blank(i+1, min(j, len(b)))
			i = min(j, len(b))
		}
	}
	return string(b)
}
