package designsync

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
)

// MarkupElement is one parsed HTML or JSX/TSX element with exact byte spans.
type MarkupElement struct {
	Tag          string
	AtlasID      string
	ClassName    string
	OpenStart    int
	OpenEnd      int // Byte offset right after '>'.
	CloseStart   int // Byte offset of '<' in closing tag, or -1 if self-closing/unclosed.
	CloseEnd     int
	Line         int
	SelfClosing  bool
	HasChildTags bool
	Text         string // Decoded leaf text when !SelfClosing && !HasChildTags.
	IsJSXExpr    bool   // True when leaf text is a JSX string expression like {"..."}.
}

// ParseMarkup scans an HTML, JSX, or TSX file with a token-aware lexer that
// respects comments, strings, template literals, and JSX expression braces
// (including arrow functions like onClick={() => ...}).
func ParseMarkup(src string, fw Framework) []MarkupElement {
	isJSX := fw == FrameworkReact
	var elements []MarkupElement
	type stackEntry struct {
		idx int
	}
	var stack []stackEntry

	i := 0
	n := len(src)
	for i < n {
		if isJSX {
			// Skip JS/TS comments outside tags (only when not inside plain text of a tag,
			// or when inside JSX comment {/* ... */}).
			if src[i] == '{' && i+3 < n && src[i+1] == '/' && src[i+2] == '*' {
				i = skipJSXComment(src, i, n)
				continue
			}
			// Outside any open JSX tag, skip JS line/block comments and string literals
			// so '<' inside TypeScript generics or strings is not mistaken for a tag.
			if len(stack) == 0 {
				if src[i] == '/' && i+1 < n && src[i+1] == '/' {
					i = skipLineComment(src, i, n)
					continue
				}
				if src[i] == '/' && i+1 < n && src[i+1] == '*' {
					i = skipCSSComment(src, i, n)
					continue
				}
				if src[i] == '"' || src[i] == '\'' || src[i] == '`' {
					i = skipJSString(src, i, n)
					continue
				}
			}
		} else {
			if strings.HasPrefix(src[i:], "<!--") {
				end := strings.Index(src[i+4:], "-->")
				if end < 0 {
					break
				}
				i = i + 4 + end + 3
				continue
			}
		}

		if src[i] != '<' {
			i++
			continue
		}

		// Closing tag: </tag>
		if i+1 < n && src[i+1] == '/' {
			tagStart := i + 2
			j := tagStart
			for j < n && isTagNameChar(src[j]) {
				j++
			}
			closeTag := src[tagStart:j]
			gt := strings.IndexByte(src[j:], '>')
			if gt < 0 {
				break
			}
			closeEnd := j + gt + 1
			// Pop matching tag from stack.
			for s := len(stack) - 1; s >= 0; s-- {
				el := &elements[stack[s].idx]
				if strings.EqualFold(el.Tag, closeTag) {
					el.CloseStart = i
					el.CloseEnd = closeEnd
					if !el.HasChildTags && el.OpenEnd <= el.CloseStart {
						rawInner := src[el.OpenEnd:el.CloseStart]
						txt, isExpr := decodeLeafText(rawInner, isJSX)
						el.Text = txt
						el.IsJSXExpr = isExpr
					}
					stack = stack[:s]
					break
				}
			}
			i = closeEnd
			continue
		}

		// Skip declarations like <!DOCTYPE ...> or <?xml ...?>.
		if i+1 < n && (src[i+1] == '!' || src[i+1] == '?') {
			gt := strings.IndexByte(src[i+1:], '>')
			if gt < 0 {
				break
			}
			i = i + 1 + gt + 1
			continue
		}

		// Opening tag: must start with ASCII letter.
		if i+1 >= n || !isASCIIAlpha(src[i+1]) {
			i++
			continue
		}
		tagStart := i + 1
		j := tagStart
		for j < n && isTagNameChar(src[j]) {
			j++
		}
		tagName := src[tagStart:j]
		// Scan attributes until matching '>' while respecting quotes and JSX braces.
		attrs, openEnd, selfClosing, ok := scanTagAttributes(src, j, n, isJSX)
		if !ok {
			i++
			continue
		}
		if !isJSX && isVoidHTMLTag(tagName) {
			selfClosing = true
		}

		if len(stack) > 0 {
			elements[stack[len(stack)-1].idx].HasChildTags = true
		}

		el := MarkupElement{
			Tag:         tagName,
			AtlasID:     attrs["data-atlas-id"],
			ClassName:   firstNonEmpty(attrs["class"], attrs["className"]),
			OpenStart:   i,
			OpenEnd:     openEnd,
			CloseStart:  -1,
			CloseEnd:    -1,
			Line:        lineAtOffset(src, i),
			SelfClosing: selfClosing,
		}
		idx := len(elements)
		elements = append(elements, el)
		if !selfClosing {
			stack = append(stack, stackEntry{idx: idx})
		}
		i = openEnd
	}
	return elements
}

// PatchMarkupText applies minimal byte-span text edits for elements identified
// by data-atlas-id or class name. Returns patched source, changed keys, and edit count.
func PatchMarkupText(src string, fw Framework, textByNodeID map[string]string, classByNodeID map[string]string) (string, []string, int) {
	if len(textByNodeID) == 0 {
		return src, nil, 0
	}
	isJSX := fw == FrameworkReact
	elements := ParseMarkup(src, fw)
	var edits []byteEdit
	var changed []string

	// Map class -> nodeID as fallback when data-atlas-id is absent.
	nodeByClass := make(map[string]string, len(classByNodeID))
	for id, cls := range classByNodeID {
		if cls != "" {
			nodeByClass[cls] = id
		}
	}

	for _, el := range elements {
		if el.SelfClosing || el.HasChildTags || el.CloseStart < el.OpenEnd {
			continue
		}
		nodeID := el.AtlasID
		if nodeID == "" && el.ClassName != "" {
			for _, tok := range strings.Fields(el.ClassName) {
				if id, ok := nodeByClass[tok]; ok {
					nodeID = id
					break
				}
			}
		}
		if nodeID == "" {
			continue
		}
		want, ok := textByNodeID[nodeID]
		if !ok {
			continue
		}
		if el.Text == want {
			continue
		}
		replacement := encodeLeafText(want, isJSX, el.IsJSXExpr)
		edits = append(edits, byteEdit{
			start:       el.OpenEnd,
			end:         el.CloseStart,
			replacement: replacement,
		})
		changed = append(changed, nodeID+":text")
	}

	if len(edits) == 0 {
		return src, nil, 0
	}
	sort.Strings(changed)
	return applyByteEdits(src, edits), changed, len(edits)
}

var classAttrClean = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// NodeClassName matches internal/design/codegen.go's className(n) convention.
func NodeClassName(n *design.Node) string {
	base := classAttrClean.ReplaceAllString(strings.ToLower(n.Name), "-")
	base = strings.Trim(base, "-")
	if base == "" {
		base = string(n.Type)
	}
	return base + "-" + classAttrClean.ReplaceAllString(n.ID, "")
}

// GenerateSyncedCode wraps design.GenerateCode and injects stable
// data-atlas-id="<node.ID>" attributes onto every generated element so
// two-way sync has an explicit, refactor-safe identity link.
func GenerateSyncedCode(doc *design.Doc, nodeID string, react bool) (design.Code, error) {
	code, err := design.GenerateCode(doc, nodeID, react)
	if err != nil {
		return design.Code{}, err
	}
	resolved := design.Resolved(doc)
	at := resolved.Find(nodeID)
	if at == nil {
		return design.Code{}, fmt.Errorf("no node %q", nodeID)
	}
	classToID := map[string]string{}
	var collect func(n *design.Node)
	collect = func(n *design.Node) {
		classToID[NodeClassName(n)] = n.ID
		for _, c := range n.Children {
			collect(c)
		}
	}
	collect(at.Node)

	fw := FrameworkHTML
	if react {
		fw = FrameworkReact
	}
	elements := ParseMarkup(code.Markup, fw)
	var edits []byteEdit
	for _, el := range elements {
		if el.AtlasID != "" || el.ClassName == "" {
			continue
		}
		id := ""
		for _, tok := range strings.Fields(el.ClassName) {
			if found, ok := classToID[tok]; ok {
				id = found
				break
			}
		}
		if id == "" {
			continue
		}
		// Insert data-atlas-id right after the tag name.
		insertAt := el.OpenStart + 1 + len(el.Tag)
		edits = append(edits, byteEdit{
			start:       insertAt,
			end:         insertAt,
			replacement: fmt.Sprintf(" data-atlas-id=%q", id),
		})
	}
	code.Markup = applyByteEdits(code.Markup, edits)
	return code, nil
}

func scanTagAttributes(src string, start, end int, isJSX bool) (map[string]string, int, bool, bool) {
	attrs := map[string]string{}
	i := start
	for i < end {
		for i < end && isCSSSpace(src[i]) {
			i++
		}
		if i >= end {
			return nil, 0, false, false
		}
		if src[i] == '/' && i+1 < end && src[i+1] == '>' {
			return attrs, i + 2, true, true
		}
		if src[i] == '>' {
			return attrs, i + 1, false, true
		}
		// JSX spread attribute: {...props}
		if isJSX && src[i] == '{' {
			closeIdx := findMatchingJSBrace(src, i, end)
			if closeIdx < 0 {
				return nil, 0, false, false
			}
			i = closeIdx + 1
			continue
		}
		// Attribute name.
		nameStart := i
		for i < end && isAttrNameChar(src[i]) {
			i++
		}
		if i == nameStart {
			return nil, 0, false, false
		}
		name := src[nameStart:i]
		for i < end && isCSSSpace(src[i]) {
			i++
		}
		if i >= end || src[i] != '=' {
			attrs[name] = ""
			continue
		}
		i++ // skip '='
		for i < end && isCSSSpace(src[i]) {
			i++
		}
		if i >= end {
			return nil, 0, false, false
		}
		switch src[i] {
		case '"', '\'':
			q := src[i]
			valStart := i + 1
			i++
			for i < end && src[i] != q {
				if isJSX && src[i] == '\\' && i+1 < end {
					i += 2
					continue
				}
				i++
			}
			if i >= end {
				return nil, 0, false, false
			}
			attrs[name] = html.UnescapeString(src[valStart:i])
			i++
		case '{':
			if !isJSX {
				return nil, 0, false, false
			}
			closeIdx := findMatchingJSBrace(src, i, end)
			if closeIdx < 0 {
				return nil, 0, false, false
			}
			expr := strings.TrimSpace(src[i+1 : closeIdx])
			if s, ok := unquoteJSString(expr); ok {
				attrs[name] = s
			}
			i = closeIdx + 1
		default:
			valStart := i
			for i < end && !isCSSSpace(src[i]) && src[i] != '>' && src[i] != '/' {
				i++
			}
			attrs[name] = src[valStart:i]
		}
	}
	return nil, 0, false, false
}

func decodeLeafText(raw string, isJSX bool) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if isJSX && strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if s, ok := unquoteJSString(inner); ok {
			return s, true
		}
	}
	return html.UnescapeString(raw), false
}

func encodeLeafText(text string, isJSX, preferExpr bool) string {
	if isJSX {
		needsExpr := preferExpr || strings.ContainsAny(text, "{}\n<>")
		if needsExpr {
			b, _ := json.Marshal(text)
			return "{" + string(b) + "}"
		}
		return text
	}
	return html.EscapeString(text)
}

func unquoteJSString(s string) (string, bool) {
	if len(s) < 2 {
		return "", false
	}
	if s[0] == '"' && s[len(s)-1] == '"' {
		var out string
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return out, true
		}
	}
	if s[0] == '\'' && s[len(s)-1] == '\'' {
		inner := s[1 : len(s)-1]
		inner = strings.ReplaceAll(inner, `\'`, `'`)
		inner = strings.ReplaceAll(inner, `\\`, `\`)
		return inner, true
	}
	return "", false
}

func findMatchingJSBrace(src string, open, end int) int {
	depth := 0
	for i := open; i < end; i++ {
		c := src[i]
		if c == '"' || c == '\'' || c == '`' {
			i = skipJSString(src, i, end) - 1
			continue
		}
		if c == '/' && i+1 < end && src[i+1] == '/' {
			i = skipLineComment(src, i, end) - 1
			continue
		}
		if c == '/' && i+1 < end && src[i+1] == '*' {
			i = skipCSSComment(src, i, end) - 1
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

func skipJSString(src string, i, end int) int {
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

func skipLineComment(src string, i, end int) int {
	for i < end && src[i] != '\n' {
		i++
	}
	return i
}

func skipJSXComment(src string, i, end int) int {
	idx := strings.Index(src[i+3:end], "*/}")
	if idx < 0 {
		return end
	}
	return i + 3 + idx + 3
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isTagNameChar(c byte) bool {
	return isASCIIAlpha(c) || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':'
}

func isAttrNameChar(c byte) bool {
	return isTagNameChar(c)
}

func isVoidHTMLTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
