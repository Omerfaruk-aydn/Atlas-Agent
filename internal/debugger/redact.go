package debugger

import (
	"regexp"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secrets"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
)

// Redacted is the placeholder substituted for a secret value.
const Redacted = "[REDACTED]"

// Redactor scrubs secrets out of everything the debugger captures before it
// is stored in an investigation or shown to the model. Three layers apply:
// values registered with the vault for the chat session (the same ones the
// rest of the agent redacts), the repository's credential scanner (token
// formats, keyword plus entropy), and variable-name heuristics, because a
// local called `password` holds a secret even when its value looks
// innocuous to a pattern scanner.
type Redactor struct {
	// SessionID selects the vault's per-session registered secrets.
	SessionID string
}

var (
	sensitiveName = regexp.MustCompile(`(?i)(pass(word|wd|phrase)?$|^pass(word|wd|phrase)?|secret|token|api[_-]?key|apikey|auth(orization)?|credential|private[_-]?key|session[_-]?(id|key)|cookie|bearer|signature|dsn|connection[_-]?string|otp|pin$|ssn|credit[_-]?card|card[_-]?number|cvv)`)
	strongName    = regexp.MustCompile(`(?i)(pass|secret|api[_-]?key|apikey|private[_-]?key|credential|cvv|ssn|card|pin$|otp)`)
	numericValue  = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	inlineSecret  = regexp.MustCompile(`(?i)([A-Za-z0-9_.-]*(?:pass(?:word|wd|phrase)?|secret|token|api[_-]?key|authorization|credential|private[_-]?key|bearer|cookie)[A-Za-z0-9_.-]*)(["']?\s*[:=]\s*)("(?:[^"\\]|\\.)*"|'[^']*'|[^\s,;)}\]]+)`)
)

// keptValues are shown even for a sensitive name: whether a token is nil or
// empty is exactly the kind of fact a debugging session needs, and none of
// these can be a secret.
var keptValues = map[string]bool{
	"nil": true, "null": true, "none": true, "undefined": true, "<nil>": true, "true": true, "false": true,
	"0": true, `""`: true, "''": true, "[]": true, "{}": true, "<unset>": true, "(none)": true, "": true,
}

// Text redacts free text: program output, evaluated expression results,
// the agent's own notes.
func (r Redactor) Text(s string) string {
	if s == "" {
		return s
	}
	s = vault.Redact(r.SessionID, s)
	s = inlineSecret.ReplaceAllStringFunc(s, func(m string) string {
		sub := inlineSecret.FindStringSubmatch(m)
		if len(sub) < 4 || keptValues[strings.ToLower(strings.TrimSpace(sub[3]))] {
			return m
		}
		return sub[1] + sub[2] + `"` + Redacted + `"`
	})
	return redactFlaggedLines(s)
}

// redactFlaggedLines replaces every line the credential scanner flags.
// The scanner reports positions and masked values but not the raw match, so
// the whole line is replaced rather than risk leaving a partial secret.
func redactFlaggedLines(s string) string {
	findings := secrets.ScanText("debugger", s, secrets.Options{})
	if len(findings) == 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for _, f := range findings {
		if f.Line >= 1 && f.Line <= len(lines) {
			lines[f.Line-1] = Redacted + " (" + f.Rule + ")"
		}
	}
	return strings.Join(lines, "\n")
}

// Variable redacts the value of a named variable or expression.
func (r Redactor) Variable(name, value string) string {
	trimmed := strings.TrimSpace(value)
	if sensitiveName.MatchString(name) && !keptValues[strings.ToLower(trimmed)] {
		// A counter such as tokenCount is not a secret; a numeric value
		// is only masked when the name is a strong credential word.
		if !numericValue.MatchString(trimmed) || strongName.MatchString(name) {
			return Redacted
		}
	}
	return r.Text(value)
}

// sensitiveExpression reports whether an expression mentions a
// secret-looking identifier, so its result is masked whatever it prints.
func sensitiveExpression(expr string) bool {
	return sensitiveName.MatchString(expr)
}
