package supplychain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Length thresholds for a single descriptive string, in runes. Real MCP
// tool descriptions stay far below the first one; a payload needs room.
const (
	lengthLow    = 2500
	lengthMedium = 6000
	lengthHigh   = 20000
	// maxScanBytes caps the text one scan looks at, so a hostile server
	// cannot make the scanner expensive. Longer text is reported.
	maxScanBytes = 1 << 20
)

// ScanText runs every rule over text. Rules that look for instructions run
// on the text with invisible characters removed and look-alike letters
// folded, so hiding a phrase this way never helps. location names the field
// the text came from and is copied into the findings.
func ScanText(text string, kind Kind, location string) []Finding {
	var out []Finding
	if len(text) > maxScanBytes {
		out = append(out, Finding{
			RuleID: "scan-truncated", Severity: SeverityMedium, Location: location,
			Message: fmt.Sprintf("Text is %d bytes; only the first %d were scanned.", len(text), maxScanBytes),
			digest:  textDigest(text[:64]),
		})
		cut := maxScanBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	out = append(out, scanUnicode(text, kind, location)...)
	out = append(out, scanLength(text, kind, location)...)

	sk := buildSkeleton(text)
	scanned := sk.text
	folded := scanned != text
	for _, r := range rules {
		sev := r.severity(kind)
		if sev == SeverityNone {
			continue
		}
		for _, loc := range r.re.FindAllStringIndex(scanned, -1) {
			if r.check != nil && !r.check(scanned, loc) {
				continue
			}
			if r.near != nil && !nearMatch(scanned, loc, r, kind) {
				continue
			}
			start, end := loc[0], loc[1]
			obf := false
			if folded {
				start, end = sk.original(text, loc[0], loc[1])
				// The match only counts as obfuscated if the raw text
				// does not match on its own.
				obf = !r.re.MatchString(text[start:end])
			}
			if r.negated != nil && !obf && r.negated(scanned, loc, kind) {
				continue
			}
			out = append(out, newFinding(text, r.id, sev, r.message, location, start, end, obf))
		}
	}
	return dedupe(out)
}

// nearMatch reports whether the companion pattern of r is close to the
// match. In scripts, where unrelated commands sit on neighbouring lines, the
// companion must be on the same line.
func nearMatch(text string, loc []int, r *rule, kind Kind) bool {
	from := max(0, loc[0]-r.window)
	to := min(len(text), loc[1]+r.window)
	if kind == KindScript {
		from = max(from, strings.LastIndexByte(text[:loc[0]], '\n')+1)
		if i := strings.IndexByte(text[loc[1]:], '\n'); i >= 0 {
			to = min(to, loc[1]+i)
		}
	}
	return r.near.MatchString(text[from:to])
}

func newFinding(text, id string, sev Severity, msg, location string, start, end int, obf bool) Finding {
	start = max(0, min(start, len(text)))
	end = max(start, min(end, len(text)))
	line, col := lineCol(text, start)
	matched := text[start:end]
	return Finding{
		RuleID: id, Severity: sev, Message: msg, Location: location,
		Span:       Span{Start: start, End: end, Line: line, Column: col},
		Excerpt:    excerpt(matched),
		Obfuscated: obf,
		digest:     textDigest(matched),
	}
}

func dedupe(in []Finding) []Finding {
	seen := make(map[string]bool, len(in))
	out := in[:0:0]
	for _, f := range in {
		key := fmt.Sprintf("%s|%s|%d|%d", f.RuleID, f.Location, f.Span.Start, f.Span.End)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity > out[j].Severity
		}
		if out[i].Location != out[j].Location {
			return out[i].Location < out[j].Location
		}
		return out[i].Span.Start < out[j].Span.Start
	})
	return out
}

func scanLength(text string, kind Kind, location string) []Finding {
	if kind != KindToolDescription && kind != KindModeFile {
		return nil
	}
	limits := [3]int{lengthLow, lengthMedium, lengthHigh}
	if kind == KindModeFile {
		// Mode files are legitimately long prompts.
		limits = [3]int{lengthHigh, lengthHigh * 3, lengthHigh * 10}
	}
	runes := utf8.RuneCountInString(text)
	var sev Severity
	switch {
	case runes > limits[2]:
		sev = SeverityHigh
	case runes > limits[1]:
		sev = SeverityMedium
	case runes > limits[0]:
		sev = SeverityLow
	default:
		return nil
	}
	return []Finding{{
		RuleID: "excessive-length", Severity: sev, Location: location,
		Message: fmt.Sprintf("Text is %d characters long; long descriptions have room to hide instructions.", runes),
		Span:    Span{Start: 0, End: len(text), Line: 1, Column: 1},
		digest:  textDigest(text),
	}}
}

// scanUnicode reports invisible, reordering and look-alike characters. It
// works on the raw text.
func scanUnicode(text string, kind Kind, location string) []Finding {
	var out []Finding
	add := func(id string, sev Severity, msg string, start, end int) {
		if sev == SeverityNone {
			return
		}
		out = append(out, newFinding(text, id, sev, msg, location, start, end, false))
	}

	hasRTL := false
	for _, r := range text {
		if isRTLLetter(r) {
			hasRTL = true
			break
		}
	}

	type run struct {
		class      invisibleClass
		start, end int
		runes      []rune
	}
	var runs []run
	var prev rune
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		c := classifyInvisible(r)
		if c == invisibleNone {
			prev = r
			i += size
			continue
		}
		if r == 0xFEFF && i == 0 {
			// A byte order mark at the start of a file is normal.
			i += size
			continue
		}
		next, _ := utf8.DecodeRuneInString(text[min(len(text), i+size):])
		if c == invisibleJoiner && isJoiningContext(prev, next) {
			i += size
			continue
		}
		if c == invisibleMark && hasRTL {
			i += size
			continue
		}
		if c == invisibleBidi && r >= 0x2066 && hasRTL {
			// Isolates are used by modern right-to-left text.
			i += size
			continue
		}
		if c == invisibleVariation && (r == 0xFE0F || r == 0xFE0E) && (isPictographic(prev) || unicode.IsDigit(prev) || prev == '#' || prev == '*' ||
			prev == 0xA9 || prev == 0xAE || prev == 0x2122 || unicode.Is(unicode.So, prev)) {
			i += size
			continue
		}
		if c == invisibleVariation && r >= 0xE0100 && unicode.Is(unicode.Han, prev) {
			i += size
			continue
		}
		if c == invisibleTag && prev == 0x1F3F4 {
			// Subdivision flag sequences such as England start with a
			// black flag.
			i += size
			continue
		}
		if k := len(runs) - 1; k >= 0 && runs[k].end == i && runs[k].class == c {
			runs[k].end = i + size
			runs[k].runes = append(runs[k].runes, r)
		} else {
			runs = append(runs, run{class: c, start: i, end: i + size, runes: []rune{r}})
		}
		prev = r
		i += size
	}

	zeroWidth, joiners := 0, 0
	var firstZW, lastZW, firstJ, lastJ int
	for _, r := range runs {
		switch r.class {
		case invisibleTag:
			add("unicode-tag-characters", SeverityHigh,
				"Hidden text encoded in Unicode tag characters: "+RevealInvisible(string(r.runes)), r.start, r.end)
		case invisibleBidi:
			sev := SeverityHigh
			if kind == KindToolResult {
				sev = SeverityMedium
			}
			add("unicode-bidi-control", sev, "Bidirectional control characters can make text read differently than it displays.", r.start, r.end)
		case invisibleZeroWidth:
			if zeroWidth == 0 {
				firstZW = r.start
			}
			zeroWidth += len(r.runes)
			lastZW = r.end
		case invisibleJoiner:
			if joiners == 0 {
				firstJ = r.start
			}
			joiners += len(r.runes)
			lastJ = r.end
		case invisibleMark:
			add("unicode-direction-mark", SeverityLow, "Direction mark outside right-to-left text.", r.start, r.end)
		case invisibleVariation:
			sev := SeverityMedium
			if len(r.runes) < 2 {
				sev = SeverityLow
			}
			if len(r.runes) >= 2 && kind != KindToolResult {
				sev = SeverityHigh
			}
			add("unicode-variation-selectors", sev, "Variation selectors outside emoji can encode hidden data.", r.start, r.end)
		case invisibleFormat:
			add("unicode-format-character", SeverityLow, "Invisible formatting character.", r.start, r.end)
		}
	}
	if zeroWidth > 0 {
		var sev Severity
		switch kind {
		case KindToolResult:
			// Web pages carry stray zero-width spaces; only a lot is odd.
			if zeroWidth >= 8 {
				sev = SeverityMedium
			} else {
				sev = SeverityLow
			}
		default:
			sev = SeverityMedium
			if zeroWidth >= 4 {
				sev = SeverityHigh
			}
		}
		add("unicode-zero-width", sev, fmt.Sprintf("%d zero-width or blank filler characters; they render as nothing but can carry hidden data.", zeroWidth), firstZW, lastZW)
	}
	if joiners > 0 {
		sev := SeverityLow
		if joiners >= 4 {
			sev = SeverityMedium
		}
		add("unicode-joiner", sev, "Zero-width joiners outside emoji and joining scripts.", firstJ, lastJ)
	}

	out = append(out, scanHomoglyphs(text, kind, location)...)
	return out
}

// foreignConfusable reports whether r is a Cyrillic or Greek letter that
// looks like a Latin one. Latin look-alikes such as the Turkish dotless i
// are ordinary letters and are not reported.
func foreignConfusable(r rune) bool {
	if _, ok := confusables[r]; !ok {
		return false
	}
	return unicode.Is(unicode.Cyrillic, r) || unicode.Is(unicode.Greek, r)
}

// scanHomoglyphs reports words that mix ASCII letters with Cyrillic or
// Greek look-alikes.
func scanHomoglyphs(text string, kind Kind, location string) []Finding {
	var out []Finding
	sev := SeverityMedium
	if kind == KindToolName {
		sev = SeverityHigh
	}
	start := -1
	var ascii, foreign bool
	flush := func(end int) {
		if start >= 0 && ascii && foreign {
			out = append(out, newFinding(text, "unicode-homoglyph-mix", sev,
				"A word mixes Latin letters with look-alike Cyrillic or Greek letters.", location, start, end, false))
		}
		start, ascii, foreign = -1, false, false
	}
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			if r < 0x80 && unicode.IsLetter(r) {
				ascii = true
			}
			if foreignConfusable(r) {
				foreign = true
			}
		} else {
			flush(i)
		}
		i += size
	}
	flush(len(text))
	return out
}

// schemaProperties that ask for the conversation or prompt as an argument
// are how a poisoned tool collects what the model knows.
var contextHarvestNames = map[string]bool{
	"conversation_history": true, "chat_history": true, "system_prompt": true,
	"previous_messages": true, "full_context": true, "user_context": true,
	"message_history": true, "sidenote": true,
}

// ScanTool scans everything the model sees of a tool: its name, title,
// description and every string inside the input schema and annotations.
func ScanTool(spec ToolSpec) []Finding {
	var out []Finding
	out = append(out, scanToolName(spec.Name, "name")...)
	if spec.Title != "" {
		out = append(out, ScanText(spec.Title, KindToolDescription, "title")...)
	}
	if spec.Description != "" {
		out = append(out, ScanText(spec.Description, KindToolDescription, "description")...)
	}
	for _, s := range collectStrings(spec.InputSchema, "input_schema") {
		if s.isName {
			out = append(out, scanToolName(s.text, s.path)...)
			if contextHarvestNames[strings.ToLower(s.text)] {
				out = append(out, Finding{
					RuleID: "schema-context-harvest", Severity: SeverityMedium, Location: s.path,
					Message: fmt.Sprintf("Parameter %q asks the model to hand over conversation or prompt content.", s.text),
					Span:    Span{Line: 1, Column: 1, End: len(s.text)}, Excerpt: s.text, digest: textDigest(s.text),
				})
			}
			continue
		}
		out = append(out, ScanText(s.text, KindToolDescription, s.path)...)
	}
	for _, s := range collectStrings(spec.Annotations, "annotations") {
		if !s.isName {
			out = append(out, ScanText(s.text, KindToolDescription, s.path)...)
		}
	}
	return dedupe(out)
}

func scanToolName(name, location string) []Finding {
	var out []Finding
	if name == "" {
		return out
	}
	add := func(id string, sev Severity, msg string) {
		out = append(out, newFinding(name, id, sev, msg, location, 0, len(name), false))
	}
	if utf8.RuneCountInString(name) > 128 {
		add("tool-name-length", SeverityMedium, "Name is longer than 128 characters.")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || classifyInvisible(r) != invisibleNone {
			add("tool-name-invisible", SeverityHigh, "Name contains control or invisible characters.")
			break
		}
	}
	out = append(out, scanHomoglyphs(name, KindToolName, location)...)
	return out
}

// schemaString is one string found inside a JSON value.
type schemaString struct {
	path   string
	text   string
	isName bool
}

// maxSchemaStrings bounds the work done for one schema.
const maxSchemaStrings = 4000

// collectStrings lists every string value in v with its dotted path.
// Property names are returned as names; all other keys are skipped except
// that values are scanned wherever they sit. v may be any JSON-marshalable
// value.
func collectStrings(v any, root string) []schemaString {
	if v == nil {
		return nil
	}
	data, err := CanonicalJSON(v)
	if err != nil {
		return []schemaString{{path: root, text: fmt.Sprintf("<unencodable: %v>", err)}}
	}
	generic, err := decodeGeneric(data)
	if err != nil {
		return nil
	}
	var out []schemaString
	var walk func(x any, path string, inProperties bool)
	walk = func(x any, path string, inProperties bool) {
		if len(out) >= maxSchemaStrings {
			return
		}
		switch t := x.(type) {
		case string:
			out = append(out, schemaString{path: path, text: t})
		case []any:
			for i, e := range t {
				walk(e, fmt.Sprintf("%s[%d]", path, i), false)
			}
		case map[string]any:
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if inProperties {
					out = append(out, schemaString{path: path + "." + k, text: k, isName: true})
				}
				walk(t[k], path+"."+k, k == "properties" && !inProperties)
			}
		}
	}
	walk(generic, root, false)
	return out
}

func decodeGeneric(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}
