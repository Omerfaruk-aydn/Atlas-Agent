package sage

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/bmatcuk/doublestar/v4"
)

// Input is the evidence a turn gives the router about the work at hand.
type Input struct {
	// Prompt is the user's request text.
	Prompt string
	// Files are paths the request touches or mentions (relative or absolute).
	Files []string
}

// Match is one persona selected for a turn with the reason it matched.
type Match struct {
	Persona *Persona
	Score   int
	Reasons []string
}

// Detect ranks personas against input and returns up to MaxActivePersonas
// active matches. Pinned personas are always included; disabled personas are
// never included. When nothing matches, the general persona is returned so
// Sage always carries an expert stance.
func Detect(personas []*Persona, in Input, settings Settings) []Match {
	settings = settings.Normalized()
	prompt := strings.ToLower(strings.TrimSpace(in.Prompt))
	files := normalizeFiles(in.Files)

	var pinned []*Persona
	for _, p := range personas {
		if settings.Disabled(p.Name) {
			continue
		}
		if slices.Contains(settings.PinnedPersonas, strings.ToLower(p.Name)) {
			pinned = append(pinned, p)
		}
	}

	var matches []Match
	for _, p := range personas {
		if settings.Disabled(p.Name) || slices.Contains(pinned, p) {
			continue
		}
		score, reasons := scorePersona(p, prompt, files)
		if score <= 0 {
			continue
		}
		matches = append(matches, Match{Persona: p, Score: score, Reasons: reasons})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		if matches[i].Persona.Priority != matches[j].Persona.Priority {
			return matches[i].Persona.Priority > matches[j].Persona.Priority
		}
		return strings.Compare(matches[i].Persona.Name, matches[j].Persona.Name) < 0
	})

	out := make([]Match, 0, MaxActivePersonas)
	for _, p := range pinned {
		out = append(out, Match{Persona: p, Score: 10000, Reasons: []string{"pinned"}})
	}
	for _, m := range matches {
		if len(out) >= MaxActivePersonas {
			break
		}
		if m.Score < triggerScore {
			continue
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		if fallback, ok := Find(personas, GeneralPersona); ok && !settings.Disabled(fallback.Name) {
			out = append(out, Match{Persona: fallback, Score: 1, Reasons: []string{"fallback"}})
		} else if len(matches) > 0 {
			out = append(out, matches[0])
		}
	}
	return out
}

// triggerScore is the minimum score a persona needs from triggers/globs.
const triggerScore = 3

func scorePersona(p *Persona, prompt string, files []string) (int, []string) {
	score := 0
	var reasons []string

	seenTrigger := 0
	for _, raw := range p.Triggers {
		trigger := strings.ToLower(strings.TrimSpace(raw))
		if trigger == "" {
			continue
		}
		if containsPhrase(prompt, trigger) {
			score += triggerWeight(trigger)
			seenTrigger++
			reasons = append(reasons, "prompt:"+trigger)
			if seenTrigger >= 6 {
				break
			}
		}
	}
	if score > 18 {
		score = 18
	}

	seenGlob := 0
	for _, raw := range p.Globs {
		glob := strings.ToLower(strings.TrimSpace(raw))
		if glob == "" {
			continue
		}
		for _, file := range files {
			ok, err := doublestar.Match(glob, file)
			if err == nil && ok {
				score += 2
				seenGlob++
				reasons = append(reasons, "file:"+glob)
				break
			}
		}
		if seenGlob >= 3 {
			break
		}
	}
	return score, reasons
}

func triggerWeight(trigger string) int {
	words := len(strings.Fields(trigger))
	switch {
	case words > 1:
		return 5
	case len([]rune(trigger)) <= 2:
		return 2
	default:
		return 3
	}
}

// containsPhrase reports whether text contains phrase bounded by
// non-alphanumeric characters on both sides, so "ui" does not match "build".
func containsPhrase(text, phrase string) bool {
	if text == "" || phrase == "" {
		return false
	}
	// Turkish lower-casing: strings.ToLower already handled the prompt, and
	// triggers are stored lowercase; compare rune slices for boundary checks.
	for start := 0; start <= len(text)-len(phrase); {
		idx := strings.Index(text[start:], phrase)
		if idx < 0 {
			return false
		}
		pos := start + idx
		beforeOK := pos == 0 || !isWordRune(runeAtEnd(text, pos))
		afterPos := pos + len(phrase)
		afterOK := afterPos >= len(text) || !isWordRune(runeAtStart(text, afterPos))
		// Agglutinative languages (Turkish) and English inflections append
		// suffixes to a stem ("tasarım" -> "tasarımı", "test" -> "testing").
		// Triggers of four or more runes therefore match as a prefix once the
		// start boundary holds.
		prefixOK := len([]rune(phrase)) >= 4 && afterPos < len(text) && isWordRune(runeAtStart(text, afterPos))
		if beforeOK && (afterOK || prefixOK) {
			return true
		}
		start = pos + 1
	}
	return false
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// runeAtEnd returns the rune that ends at byte position pos.
func runeAtEnd(s string, pos int) rune {
	runes := []rune(s[:pos])
	if len(runes) == 0 {
		return 0
	}
	return runes[len(runes)-1]
}

// runeAtStart returns the rune that starts at byte position pos.
func runeAtStart(s string, pos int) rune {
	for _, r := range s[pos:] {
		return r
	}
	return 0
}

func normalizeFiles(files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		f = strings.TrimSpace(strings.ReplaceAll(f, "\\", "/"))
		if f == "" {
			continue
		}
		f = strings.ToLower(f)
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
		if !filepath.IsAbs(f) && !strings.HasPrefix(f, "./") {
			// Also allow globs written with a leading wildcard to match.
			if !slices.Contains(out, "./"+f) {
				out = append(out, "./"+f)
			}
		}
	}
	return out
}
