package supplychain

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// invisibleClass groups characters that render as nothing (or reorder
// text) and therefore let a descriptor carry content a reviewer cannot see.
type invisibleClass int

const (
	invisibleNone invisibleClass = iota
	// invisibleTag is a Unicode tag character (U+E0000..U+E007F). Each one
	// mirrors an ASCII character, so a run of them is hidden ASCII text.
	invisibleTag
	// invisibleBidi is an embedding, override or isolate control that can
	// make text display in a different order than it is read.
	invisibleBidi
	// invisibleZeroWidth is a zero-width or blank filler character.
	invisibleZeroWidth
	// invisibleJoiner is ZWNJ or ZWJ, legitimate inside emoji sequences
	// and some scripts, suspicious elsewhere.
	invisibleJoiner
	// invisibleMark is a left-to-right or right-to-left mark, legitimate
	// in right-to-left text.
	invisibleMark
	// invisibleVariation is a variation selector. One after an emoji is
	// normal; a run of them can encode arbitrary bytes.
	invisibleVariation
	// invisibleFormat is any other format (Cf) character.
	invisibleFormat
)

func classifyInvisible(r rune) invisibleClass {
	switch {
	case r >= 0xE0000 && r <= 0xE007F:
		return invisibleTag
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return invisibleBidi
	case r == 0x200B, r >= 0x2060 && r <= 0x2064, r == 0xFEFF, r == 0x180E,
		r == 0x034F, r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0,
		r == 0x2800, r == 0x17B4, r == 0x17B5:
		return invisibleZeroWidth
	case r == 0x200C || r == 0x200D:
		return invisibleJoiner
	case r == 0x200E || r == 0x200F || r == 0x061C:
		return invisibleMark
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return invisibleVariation
	case r == 0x00AD:
		// Soft hyphen: invisible unless the line breaks there.
		return invisibleFormat
	case unicode.Is(unicode.Cf, r):
		return invisibleFormat
	}
	return invisibleNone
}

// isRTLLetter reports whether r belongs to a right-to-left script, where
// direction marks are expected.
func isRTLLetter(r rune) bool {
	return unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko)
}

// isJoiningContext reports whether a ZWJ/ZWNJ between prev and next is
// ordinary text shaping: emoji sequences or scripts that use joiners.
func isJoiningContext(prev, next rune) bool {
	if isPictographic(prev) || isPictographic(next) {
		return true
	}
	joining := func(r rune) bool {
		return unicode.In(r, unicode.Arabic, unicode.Syriac, unicode.Devanagari, unicode.Bengali,
			unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu,
			unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Mongolian, unicode.Hebrew)
	}
	return joining(prev) && joining(next)
}

func isPictographic(r rune) bool {
	return (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) ||
		r == 0x2640 || r == 0x2642 || r == 0x2695 || r == 0x2696 || r == 0x2708 ||
		(r >= 0x1F3FB && r <= 0x1F3FF) || r == 0x20E3
}

// confusables folds the most common look-alike letters used to dodge
// keyword filters onto their ASCII counterparts. It is deliberately small:
// it serves the instruction rules, not general identifier security.
var confusables = map[rune]rune{
	// Cyrillic.
	'а': 'a', 'е': 'e', 'о': 'o', 'р': 'p', 'с': 'c', 'у': 'y', 'х': 'x',
	'і': 'i', 'ј': 'j', 'ѕ': 's', 'ԁ': 'd', 'ӏ': 'l', 'һ': 'h', 'ԛ': 'q', 'ԝ': 'w',
	'А': 'A', 'В': 'B', 'Е': 'E', 'К': 'K', 'М': 'M', 'Н': 'H', 'О': 'O',
	'Р': 'P', 'С': 'C', 'Т': 'T', 'Х': 'X', 'І': 'I', 'Ј': 'J', 'Ѕ': 'S',
	// Greek.
	'α': 'a', 'ο': 'o', 'ε': 'e', 'ι': 'i', 'ν': 'v', 'ρ': 'p', 'τ': 't', 'υ': 'u',
	'Α': 'A', 'Β': 'B', 'Ε': 'E', 'Η': 'H', 'Ι': 'I', 'Κ': 'K', 'Μ': 'M',
	'Ν': 'N', 'Ο': 'O', 'Ρ': 'P', 'Τ': 'T', 'Χ': 'X', 'Υ': 'Y', 'Ζ': 'Z',
	// Latin look-alikes.
	'ı': 'i', 'ɡ': 'g', 'ℓ': 'l',
}

// skeleton is text with invisible characters removed and look-alike
// letters folded, plus the map back to the original byte offsets, so a
// rule that matches the skeleton reports a span in the original.
type skeleton struct {
	text string
	// pos[i] is the original offset of skeleton byte i; pos[len(text)] is
	// the original length.
	pos []int
}

func buildSkeleton(s string) skeleton {
	var b strings.Builder
	b.Grow(len(s))
	pos := make([]int, 0, len(s)+1)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if classifyInvisible(r) != invisibleNone {
			i += size
			continue
		}
		if r >= 0xFF01 && r <= 0xFF5E {
			// Fullwidth ASCII.
			r -= 0xFEE0
		} else if f, ok := confusables[r]; ok {
			r = f
		}
		n := utf8.RuneLen(r)
		if r == utf8.RuneError && size == 1 {
			n = 1
			b.WriteByte(s[i])
		} else {
			b.WriteRune(r)
		}
		for range n {
			pos = append(pos, i)
		}
		i += size
	}
	pos = append(pos, len(s))
	return skeleton{text: b.String(), pos: pos}
}

// original maps a skeleton span to the original text src the skeleton was
// built from.
func (k skeleton) original(src string, start, end int) (int, int) {
	start = max(0, min(start, len(k.text)))
	end = max(start, min(end, len(k.text)))
	from := k.pos[start]
	if end == start {
		return from, from
	}
	// The end is just past the original rune holding the last byte.
	last := k.pos[end-1]
	_, size := utf8.DecodeRuneInString(src[last:])
	return from, last + size
}

// RevealInvisible rewrites invisible characters as visible escapes such as
// <U+200B>, and decodes runs of tag characters as <hidden:"...">, so a
// reviewer sees exactly what a descriptor contains.
func RevealInvisible(s string) string {
	var b strings.Builder
	var tags []rune
	flush := func() {
		if len(tags) == 0 {
			return
		}
		fmt.Fprintf(&b, "<hidden:%q>", string(tags))
		tags = tags[:0]
	}
	for _, r := range s {
		c := classifyInvisible(r)
		if c == invisibleTag {
			if r >= 0xE0020 && r <= 0xE007E {
				tags = append(tags, r-0xE0000)
			}
			continue
		}
		flush()
		if c != invisibleNone {
			fmt.Fprintf(&b, "<U+%04X>", r)
			continue
		}
		b.WriteRune(r)
	}
	flush()
	return b.String()
}

// HasInvisible reports whether s contains any character RevealInvisible
// would rewrite.
func HasInvisible(s string) bool {
	for _, r := range s {
		if classifyInvisible(r) != invisibleNone {
			return true
		}
	}
	return false
}
