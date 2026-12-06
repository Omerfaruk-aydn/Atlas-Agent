package designsync

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// CSSDecl represents one parsed CSS property declaration with exact byte spans.
type CSSDecl struct {
	Property  string
	Value     string
	DeclStart int
	DeclEnd   int
	ValStart  int
	ValEnd    int
	HasSemi   bool
}

// CSSRuleBlock represents one parsed CSS rule block with exact byte spans.
type CSSRuleBlock struct {
	Selector   string
	Selectors  []string
	OpenBrace  int
	CloseBrace int
	Line       int
	Decls      []CSSDecl
}

// byteEdit is one minimal byte-span replacement in a source buffer.
type byteEdit struct {
	start       int
	end         int
	replacement string
}

// applyByteEdits applies non-overlapping edits from back to front.
func applyByteEdits(src string, edits []byteEdit) string {
	if len(edits) == 0 {
		return src
	}
	sort.Slice(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start > edits[j].start
		}
		return edits[i].end > edits[j].end
	})
	buf := []byte(src)
	for _, e := range edits {
		if e.start < 0 || e.end > len(buf) || e.start > e.end {
			continue
		}
		next := make([]byte, 0, len(buf)-(e.end-e.start)+len(e.replacement))
		next = append(next, buf[:e.start]...)
		next = append(next, e.replacement...)
		next = append(next, buf[e.end:]...)
		buf = next
	}
	return string(buf)
}

// ParseCSS tokenizes CSS rules and declarations with exact byte offsets.
// Comments and quoted strings are respected; at-rule blocks such as @media
// are recursed so inner rules are also parsed.
func ParseCSS(src string) []CSSRuleBlock {
	var out []CSSRuleBlock
	parseCSSRange(src, 0, len(src), &out)
	return out
}

func parseCSSRange(src string, start, end int, out *[]CSSRuleBlock) {
	i := start
	for i < end {
		i = skipCSSWSAndComments(src, i, end)
		if i >= end {
			break
		}
		selStart := i
		// Scan until '{' or ';' (top-level at-rule statement like @import).
		for i < end {
			c := src[i]
			if c == '/' && i+1 < end && src[i+1] == '*' {
				i = skipCSSComment(src, i, end)
				continue
			}
			if c == '"' || c == '\'' {
				i = skipCSSString(src, i, end)
				continue
			}
			if c == '{' || c == ';' {
				break
			}
			i++
		}
		if i >= end {
			break
		}
		if src[i] == ';' {
			i++
			continue
		}
		openBrace := i
		closeBrace := findMatchingBrace(src, openBrace, end)
		if closeBrace < 0 {
			break
		}
		rawSel := strings.TrimSpace(stripCSSComments(src[selStart:openBrace]))
		if strings.HasPrefix(rawSel, "@") {
			// Recurse into conditional group rules (@media, @supports, @layer).
			lower := strings.ToLower(rawSel)
			if strings.HasPrefix(lower, "@media") || strings.HasPrefix(lower, "@supports") || strings.HasPrefix(lower, "@layer") {
				parseCSSRange(src, openBrace+1, closeBrace, out)
			}
			i = closeBrace + 1
			continue
		}
		if rawSel != "" {
			decls := parseCSSDecls(src, openBrace+1, closeBrace)
			sels := splitCSSSelectors(rawSel)
			*out = append(*out, CSSRuleBlock{
				Selector:   rawSel,
				Selectors:  sels,
				OpenBrace:  openBrace,
				CloseBrace: closeBrace,
				Line:       lineAtOffset(src, selStart),
				Decls:      decls,
			})
		}
		i = closeBrace + 1
	}
}

func parseCSSDecls(src string, start, end int) []CSSDecl {
	var decls []CSSDecl
	i := start
	for i < end {
		i = skipCSSWSAndComments(src, i, end)
		if i >= end {
			break
		}
		declStart := i
		colon := -1
		for i < end {
			c := src[i]
			if c == '/' && i+1 < end && src[i+1] == '*' {
				i = skipCSSComment(src, i, end)
				continue
			}
			if c == '"' || c == '\'' {
				i = skipCSSString(src, i, end)
				continue
			}
			if c == ':' && colon < 0 {
				colon = i
				i++
				continue
			}
			if c == ';' {
				break
			}
			i++
		}
		hasSemi := i < end && src[i] == ';'
		declEnd := i
		if hasSemi {
			i++
		}
		if colon < 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(stripCSSComments(src[declStart:colon])))
		if prop == "" {
			continue
		}
		valStart := colon + 1
		for valStart < declEnd && isCSSSpace(src[valStart]) {
			valStart++
		}
		valEnd := declEnd
		for valEnd > valStart && isCSSSpace(src[valEnd-1]) {
			valEnd--
		}
		val := strings.TrimSpace(stripCSSComments(src[valStart:valEnd]))
		decls = append(decls, CSSDecl{
			Property:  prop,
			Value:     val,
			DeclStart: declStart,
			DeclEnd:   declEnd,
			ValStart:  valStart,
			ValEnd:    valEnd,
			HasSemi:   hasSemi,
		})
	}
	return decls
}

// PatchCSS applies minimal formatted property edits to matching selectors in
// src. Returns the patched CSS, the list of changed "selector:property" keys,
// and the number of edits applied.
func PatchCSS(src string, updates map[string]map[string]string) (string, []string, int) {
	if len(updates) == 0 {
		return src, nil, 0
	}
	blocks := ParseCSS(src)
	nl := detectNewline(src)
	var edits []byteEdit
	var changed []string

	// Index blocks by each individual selector (last rule wins for updates).
	bySelector := map[string]*CSSRuleBlock{}
	for idx := range blocks {
		for _, s := range blocks[idx].Selectors {
			bySelector[s] = &blocks[idx]
		}
	}

	// Deterministic selector ordering.
	selectors := make([]string, 0, len(updates))
	for sel := range updates {
		selectors = append(selectors, sel)
	}
	sort.Strings(selectors)

	for _, sel := range selectors {
		props := updates[sel]
		if len(props) == 0 {
			continue
		}
		block := bySelector[strings.TrimSpace(sel)]
		if block == nil {
			continue
		}
		// Map existing declarations by property name (last occurrence wins).
		declByProp := map[string]CSSDecl{}
		for _, d := range block.Decls {
			declByProp[d.Property] = d
		}
		propNames := make([]string, 0, len(props))
		for p := range props {
			propNames = append(propNames, p)
		}
		sort.Strings(propNames)

		var inserts []string
		for _, prop := range propNames {
			want := strings.TrimSpace(props[prop])
			if want == "" {
				continue
			}
			propLower := strings.ToLower(prop)
			if existing, ok := declByProp[propLower]; ok {
				if normalizeCSSValue(existing.Value) == normalizeCSSValue(want) {
					continue
				}
				edits = append(edits, byteEdit{
					start:       existing.ValStart,
					end:         existing.ValEnd,
					replacement: want,
				})
				changed = append(changed, sel+":"+propLower)
			} else {
				inserts = append(inserts, fmt.Sprintf("%s%s: %s;", detectBlockIndent(src, block), propLower, want))
				changed = append(changed, sel+":"+propLower)
			}
		}

		if len(inserts) > 0 {
			// If the last declaration lacked a semicolon, add one before inserting.
			if len(block.Decls) > 0 {
				last := block.Decls[len(block.Decls)-1]
				if !last.HasSemi {
					edits = append(edits, byteEdit{
						start:       last.ValEnd,
						end:         last.ValEnd,
						replacement: ";",
					})
				}
			}
			insertAt := block.CloseBrace
			prefix := ""
			// Ensure inserted lines start on a new line.
			lineStart := strings.LastIndex(src[:insertAt], "\n")
			between := src[lineStart+1 : insertAt]
			if strings.TrimSpace(between) != "" {
				prefix = nl
			} else {
				// Insert before closing brace's leading indentation.
				insertAt = lineStart + 1
			}
			blockText := prefix + strings.Join(inserts, nl) + nl
			edits = append(edits, byteEdit{
				start:       insertAt,
				end:         insertAt,
				replacement: blockText,
			})
		}
	}

	if len(edits) == 0 {
		return src, nil, 0
	}
	return applyByteEdits(src, edits), changed, len(edits)
}

// FindCSSRule returns the last rule matching any of the candidate selectors.
func FindCSSRule(blocks []CSSRuleBlock, candidates ...string) *CSSRuleBlock {
	var found *CSSRuleBlock
	for idx := range blocks {
		for _, sel := range blocks[idx].Selectors {
			for _, cand := range candidates {
				if cand != "" && sel == cand {
					found = &blocks[idx]
				}
			}
		}
	}
	return found
}

// RuleProps returns a lowercase property -> value map for a rule block.
func (b *CSSRuleBlock) RuleProps() map[string]string {
	m := make(map[string]string, len(b.Decls))
	for _, d := range b.Decls {
		m[d.Property] = d.Value
	}
	return m
}

func detectBlockIndent(src string, b *CSSRuleBlock) string {
	if len(b.Decls) > 0 {
		dStart := b.Decls[0].DeclStart
		ls := strings.LastIndex(src[:dStart], "\n")
		if ls >= 0 {
			indent := src[ls+1 : dStart]
			if strings.TrimSpace(indent) == "" && len(indent) > 0 {
				return indent
			}
		}
	}
	// Fall back to rule's own indent + two spaces.
	ls := strings.LastIndex(src[:b.OpenBrace], "\n")
	if ls >= 0 {
		var base strings.Builder
		for i := ls + 1; i < b.OpenBrace; i++ {
			if src[i] == ' ' || src[i] == '\t' {
				base.WriteByte(src[i])
			} else {
				break
			}
		}
		return base.String() + "  "
	}
	return "  "
}

func detectNewline(src string) string {
	if strings.Contains(src, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func normalizeCSSValue(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	// Collapse internal whitespace.
	v = strings.Join(strings.Fields(v), " ")
	// Expand 3-digit hex (#abc -> #aabbcc).
	if len(v) == 4 && v[0] == '#' {
		return fmt.Sprintf("#%c%c%c%c%c%c", v[1], v[1], v[2], v[2], v[3], v[3])
	}
	// Normalize trailing .0px (16.0px -> 16px).
	if strings.HasSuffix(v, "px") {
		if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64); err == nil {
			return strconv.FormatFloat(f, 'f', -1, 64) + "px"
		}
	}
	return v
}

func splitCSSSelectors(raw string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	var quote byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == quote && (i == 0 || raw[i-1] != '\\') {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
			cur.WriteByte(c)
		case '[', '(':
			depth++
			cur.WriteByte(c)
		case ']', ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(c)
		case ',':
			if depth == 0 {
				if s := strings.TrimSpace(cur.String()); s != "" {
					parts = append(parts, s)
				}
				cur.Reset()
				continue
			}
			cur.WriteByte(c)
		default:
			cur.WriteByte(c)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		parts = append(parts, s)
	}
	return parts
}

func skipCSSWSAndComments(src string, i, end int) int {
	for i < end {
		if isCSSSpace(src[i]) {
			i++
			continue
		}
		if src[i] == '/' && i+1 < end && src[i+1] == '*' {
			i = skipCSSComment(src, i, end)
			continue
		}
		break
	}
	return i
}

func skipCSSComment(src string, i, end int) int {
	i += 2
	for i+1 < end {
		if src[i] == '*' && src[i+1] == '/' {
			return i + 2
		}
		i++
	}
	return end
}

func skipCSSString(src string, i, end int) int {
	q := src[i]
	i++
	for i < end {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == q {
			return i + 1
		}
		i++
	}
	return end
}

func findMatchingBrace(src string, open, end int) int {
	depth := 0
	for i := open; i < end; i++ {
		c := src[i]
		if c == '/' && i+1 < end && src[i+1] == '*' {
			i = skipCSSComment(src, i, end) - 1
			continue
		}
		if c == '"' || c == '\'' {
			i = skipCSSString(src, i, end) - 1
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func stripCSSComments(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '*' {
			i = skipCSSComment(s, i, len(s))
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isCSSSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func lineAtOffset(src string, offset int) int {
	if offset > len(src) {
		offset = len(src)
	}
	return 1 + strings.Count(src[:offset], "\n")
}
