package invariantforge

import (
	"strings"
	"unicode"
)

// Param is one function parameter.
type Param struct {
	Name string
	Type string
}

// Func is a function the forge reasons about. It is the language-neutral
// view; Go functions additionally carry parsed syntax in goInfo.
type Func struct {
	Name      string // "Name" or "Recv.Name".
	Bare      string // Name without the receiver.
	Lang      Language
	File      string // Slash-separated path relative to the root.
	Start     int    // First line (1-based).
	End       int    // Last line.
	Signature string
	Recv      string // Receiver type name, without pointer.
	PtrRecv   bool
	Params    []Param
	Results   []string
	Callers   []string
	Exported  bool

	// Byte offsets of the whole declaration in the file, used to bound
	// mutation.
	StartOff int
	EndOff   int

	go_ *goFunc
}

// words splits an identifier into lower-case words at underscores, digits
// and camel-case boundaries.
func words(ident string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(ident)
	for i, r := range rs {
		switch {
		case r == '_' || r == '-' || r == '$':
			flush()
		case unicode.IsUpper(r):
			prevLower := i > 0 && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1]))
			acronymEnd := i > 0 && unicode.IsUpper(rs[i-1]) && i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if prevLower || acronymEnd {
				flush()
			}
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

// hasWord reports whether the identifier contains a word equal to one of the
// tokens, or (for tokens of four or more letters) starting with one.
func hasWord(ident string, tokens ...string) bool {
	for _, w := range words(ident) {
		for _, tok := range tokens {
			if w == tok || (len(tok) >= 4 && strings.HasPrefix(w, tok)) {
				return true
			}
		}
	}
	return false
}

// idPart turns arbitrary text into an identifier fragment of letters and
// digits in camel case.
func idPart(s string) string {
	var b strings.Builder
	upper := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if upper {
				r = unicode.ToUpper(r)
				upper = false
			}
			b.WriteRune(r)
		} else {
			upper = true
		}
	}
	return b.String()
}
