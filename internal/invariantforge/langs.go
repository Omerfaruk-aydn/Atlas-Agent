package invariantforge

import (
	"regexp"
	"strings"
)

// lineTable maps byte offsets to line numbers.
type lineTable []int

func newLineTable(src string) lineTable {
	t := lineTable{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			t = append(t, i+1)
		}
	}
	return t
}

// line returns the 1-based line containing offset.
func (t lineTable) line(off int) int {
	lo, hi := 0, len(t)
	for lo < hi {
		mid := (lo + hi) / 2
		if t[mid] <= off {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// splitTopLevel splits on commas that are not nested inside brackets,
// braces, parentheses, angle brackets or strings.
func splitTopLevel(s string) []string {
	var out []string
	depth := 0
	start := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}':
			depth--
		case '>':
			if i > 0 && s[i-1] != '=' && s[i-1] != '-' {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	if strings.TrimSpace(s[start:]) != "" {
		out = append(out, s[start:])
	}
	return out
}

var (
	pyDefRE   = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+(\w+)\s*\(`)
	pyClassRE = regexp.MustCompile(`^(\s*)class\s+(\w+)`)
)

func indentOf(line string) int {
	n := 0
	for _, r := range line {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

// parsePythonFuncs finds module-level functions and methods in a file.
func parsePythonFuncs(rel, src string) []*Func {
	lines := strings.Split(src, "\n")
	offs := make([]int, len(lines)+1)
	for i, l := range lines {
		offs[i+1] = offs[i] + len(l) + 1
	}
	type frame struct {
		indent int
		class  string
		isDef  bool
	}
	var stack []frame
	var out []*Func
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		ind := indentOf(line)
		for len(stack) > 0 && stack[len(stack)-1].indent >= ind {
			stack = stack[:len(stack)-1]
		}
		if m := pyClassRE.FindStringSubmatch(line); m != nil {
			stack = append(stack, frame{indent: ind, class: m[2]})
			continue
		}
		m := pyDefRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		class, nested := "", false
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.isDef {
				nested = true
			} else {
				class = top.class
			}
		}
		stack = append(stack, frame{indent: ind, isDef: true})
		if nested {
			continue
		}
		// Gather the signature up to the colon that closes it.
		sig := strings.Builder{}
		depth, j := 0, i
		done := false
		for ; j < len(lines) && !done; j++ {
			t := lines[j]
			if k := strings.Index(t, " #"); k >= 0 {
				t = t[:k]
			}
			sig.WriteString(t + " ")
			for _, c := range t {
				switch c {
				case '(', '[', '{':
					depth++
				case ')', ']', '}':
					depth--
				}
			}
			if depth <= 0 && strings.HasSuffix(strings.TrimSpace(t), ":") {
				done = true
				j--
			}
		}
		if !done {
			continue
		}
		sigText := strings.TrimSpace(sig.String())
		open := strings.Index(sigText, "(")
		closeIdx := matchParen(sigText, open)
		if closeIdx < 0 {
			continue
		}
		params := sigText[open+1 : closeIdx]
		ret := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sigText[closeIdx+1:]), ":"))
		ret = strings.TrimSpace(strings.TrimPrefix(ret, "->"))
		end := j
		for k := j + 1; k < len(lines); k++ {
			if strings.TrimSpace(lines[k]) == "" {
				continue
			}
			if indentOf(lines[k]) <= ind {
				break
			}
			end = k
		}
		fn := &Func{
			Lang: LangPython, File: rel, Bare: m[2], Name: m[2], Start: i + 1, End: end + 1,
			Signature: strings.TrimSuffix(sigText, ":"), Recv: class, Exported: !strings.HasPrefix(m[2], "_"),
			StartOff: offs[i], EndOff: offs[end+1] - 1,
		}
		if class != "" {
			fn.Name = class + "." + m[2]
		}
		if ret != "" {
			fn.Results = []string{ret}
		}
		for _, p := range splitTopLevel(params) {
			p = strings.TrimSpace(p)
			if p == "" || p == "/" || strings.HasPrefix(p, "*") {
				continue
			}
			if strings.Contains(p, "=") {
				continue // Parameters with defaults are left at their defaults.
			}
			name, typ, _ := strings.Cut(p, ":")
			name = strings.TrimSpace(name)
			if class != "" && (name == "self" || name == "cls") {
				continue
			}
			fn.Params = append(fn.Params, Param{Name: name, Type: strings.TrimSpace(typ)})
		}
		out = append(out, fn)
	}
	return out
}

func matchParen(s string, open int) int {
	if open < 0 {
		return -1
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

var (
	tsFuncRE  = regexp.MustCompile(`(?m)^[ \t]*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*(?:<[^>\n]*>)?\s*\(([^()]*)\)\s*(?::\s*([^{\n]+?))?\s*\{`)
	tsArrowRE = regexp.MustCompile(`(?m)^[ \t]*(?:export\s+)?const\s+([A-Za-z_$][\w$]*)\s*(?::[^=\n]+)?=\s*(?:async\s*)?\(([^()]*)\)\s*(?::\s*([^=\n{]+?))?\s*=>\s*(\{)?`)
)

// parseTSFuncs finds top-level functions and arrow-function constants.
func parseTSFuncs(rel, src string) []*Func {
	lt := newLineTable(src)
	var out []*Func
	add := func(m []int, hasBrace bool, arrow bool) {
		name := src[m[2]:m[3]]
		params := src[m[4]:m[5]]
		ret := ""
		if m[6] >= 0 {
			ret = strings.TrimSpace(src[m[6]:m[7]])
		}
		start := m[0]
		for start < len(src) && (src[start] == ' ' || src[start] == '\t') {
			start++
		}
		var end int
		if hasBrace {
			brace := m[1] - 1
			end = matchBrace(src, brace)
			if end < 0 {
				return
			}
		} else {
			end = statementEnd(src, m[1])
		}
		fn := &Func{
			Lang: LangTS, File: rel, Bare: name, Name: name, Start: lt.line(start), End: lt.line(max(end-1, start)),
			StartOff: start, EndOff: end, Exported: strings.Contains(src[m[0]:m[2]], "export"),
		}
		sigEnd := m[1]
		fn.Signature = strings.Join(strings.Fields(src[start:sigEnd]), " ")
		if ret != "" {
			fn.Results = []string{ret}
		}
		for _, p := range splitTopLevel(params) {
			p = strings.TrimSpace(p)
			if p == "" || strings.HasPrefix(p, "...") {
				continue
			}
			nm, typ, _ := strings.Cut(p, ":")
			nm = strings.TrimSpace(nm)
			if strings.HasSuffix(nm, "?") || strings.Contains(p, "=") {
				continue // Optional parameters are left out.
			}
			fn.Params = append(fn.Params, Param{Name: nm, Type: strings.TrimSpace(typ)})
		}
		out = append(out, fn)
		_ = arrow
	}
	for _, m := range tsFuncRE.FindAllStringSubmatchIndex(src, -1) {
		add(m, true, false)
	}
	for _, m := range tsArrowRE.FindAllStringSubmatchIndex(src, -1) {
		// Group 4 is the optional opening brace.
		hasBrace := m[8] >= 0
		add(m[:8], hasBrace, true)
	}
	// Order by position.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].StartOff < out[j-1].StartOff; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// matchBrace returns the offset just past the brace matching src[open],
// skipping strings and comments, or -1.
func matchBrace(src string, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch c := src[i]; c {
		case '"', '\'', '`':
			j := skipString(src, i)
			if j < 0 {
				return -1
			}
			i = j
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
			} else if i+1 < len(src) && src[i+1] == '*' {
				k := strings.Index(src[i+2:], "*/")
				if k < 0 {
					return -1
				}
				i += k + 3
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// skipString returns the index of the closing quote of the string starting
// at i.
func skipString(src string, i int) int {
	q := src[i]
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case q:
			return j
		case '\n':
			if q != '`' {
				return j
			}
		}
	}
	return -1
}

// statementEnd returns the end offset of an expression-bodied arrow function
// that starts at from.
func statementEnd(src string, from int) int {
	depth := 0
	for i := from; i < len(src); i++ {
		switch src[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ';':
			if depth <= 0 {
				return i + 1
			}
		case '\n':
			if depth <= 0 {
				return i
			}
		}
	}
	return len(src)
}
