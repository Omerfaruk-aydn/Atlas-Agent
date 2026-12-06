package supplychain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Severity orders findings. SeverityNone means "not reported".
type Severity int

const (
	SeverityNone Severity = iota
	SeverityInfo
	SeverityLow
	SeverityMedium
	SeverityHigh
)

var severityNames = map[Severity]string{
	SeverityNone:   "none",
	SeverityInfo:   "info",
	SeverityLow:    "low",
	SeverityMedium: "medium",
	SeverityHigh:   "high",
}

func (s Severity) String() string {
	if n, ok := severityNames[s]; ok {
		return n
	}
	return fmt.Sprintf("severity(%d)", int(s))
}

// ParseSeverity reads a severity name. "off" and "none" both mean
// SeverityNone.
func ParseSeverity(s string) (Severity, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "off", "none":
		return SeverityNone, nil
	case "info":
		return SeverityInfo, nil
	case "low":
		return SeverityLow, nil
	case "medium":
		return SeverityMedium, nil
	case "high":
		return SeverityHigh, nil
	}
	return SeverityNone, fmt.Errorf("unknown severity %q (want off, info, low, medium or high)", s)
}

// MarshalJSON writes the severity name.
func (s Severity) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

// UnmarshalJSON reads a severity name.
func (s *Severity) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err != nil {
		return err
	}
	v, err := ParseSeverity(name)
	if err != nil {
		return err
	}
	*s = v
	return nil
}

// Kind is what a scanned text is. Rules weigh the same pattern differently
// in a tool description (read by the model as guidance) than in a script
// (code that legitimately calls curl).
type Kind string

const (
	KindToolName        Kind = "tool_name"
	KindToolDescription Kind = "tool_description"
	KindSkillDoc        Kind = "skill_doc"
	KindModeFile        Kind = "mode_file"
	KindScript          Kind = "script"
	KindToolResult      Kind = "tool_result"
)

// Span locates a finding in the scanned text: byte offsets [Start, End)
// and the 1-based line and column (in runes) of Start.
type Span struct {
	Start  int `json:"start"`
	End    int `json:"end"`
	Line   int `json:"line"`
	Column int `json:"column"`
}

// Finding is one rule match.
type Finding struct {
	RuleID   string   `json:"rule_id"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	// Location names the field or file the text came from, such as
	// "description", "input_schema.properties.path.description" or
	// "scripts/setup.sh".
	Location string `json:"location,omitempty"`
	Span     Span   `json:"span"`
	// Excerpt is the matched text with invisible characters made visible,
	// clipped for display.
	Excerpt string `json:"excerpt,omitempty"`
	// Obfuscated is set when the match only appears after invisible
	// characters are removed or look-alike letters are folded.
	Obfuscated bool `json:"obfuscated,omitempty"`
	// digest identifies the matched text for Fingerprint.
	digest string
}

// Fingerprint identifies a finding across rescans of the same content, so
// an approval can acknowledge exactly the findings the user saw.
func (f Finding) Fingerprint() string {
	return f.RuleID + "|" + f.Location + "|" + f.digest
}

// MaxSeverity returns the highest severity among findings.
func MaxSeverity(findings []Finding) Severity {
	maxSev := SeverityNone
	for _, f := range findings {
		maxSev = max(maxSev, f.Severity)
	}
	return maxSev
}

// AtLeast returns the findings with severity >= min.
func AtLeast(findings []Finding, minSev Severity) []Finding {
	if minSev == SeverityNone {
		return nil
	}
	var out []Finding
	for _, f := range findings {
		if f.Severity >= minSev {
			out = append(out, f)
		}
	}
	return out
}

func textDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

func lineCol(text string, offset int) (int, int) {
	offset = max(0, min(offset, len(text)))
	line := 1 + strings.Count(text[:offset], "\n")
	start := strings.LastIndexByte(text[:offset], '\n') + 1
	return line, 1 + utf8.RuneCountInString(text[start:offset])
}

const maxExcerpt = 120

func excerpt(s string) string {
	s = RevealInvisible(s)
	s = strings.ReplaceAll(s, "\n", `\n`)
	if len(s) <= maxExcerpt {
		return s
	}
	cut := maxExcerpt
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// FormatFindings renders findings one per line for tool output.
func FormatFindings(findings []Finding) string {
	if len(findings) == 0 {
		return "No findings."
	}
	var b strings.Builder
	for _, f := range findings {
		loc := f.Location
		if loc != "" {
			loc += ":"
		}
		fmt.Fprintf(&b, "- [%s] %s at %s%d:%d: %s", f.Severity, f.RuleID, loc, f.Span.Line, f.Span.Column, f.Message)
		if f.Obfuscated {
			b.WriteString(" (hidden with invisible or look-alike characters)")
		}
		if f.Excerpt != "" {
			fmt.Fprintf(&b, "\n    %q", f.Excerpt)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}
