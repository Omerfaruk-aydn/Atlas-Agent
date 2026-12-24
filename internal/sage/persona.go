// Package sage implements Sage mode: a deep-expertise thinking layer that
// equips a session with one or more domain personas (design, backend,
// security, ...) and a rigorous reasoning protocol. The package is pure:
// it parses persona definitions, selects the personas a request calls for,
// and renders the prompt envelope. Wiring into the agent lives elsewhere.
package sage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// FileExt is the extension of a persona definition file.
	FileExt = ".md"

	// MaxNameLength bounds a persona's identifier.
	MaxNameLength = 48
	// MaxTitleLength bounds the display title shown in the UI.
	MaxTitleLength = 120
	// MaxSummaryLength bounds the routing description.
	MaxSummaryLength = 1024
	// MaxPlaybookLength bounds the Markdown playbook body.
	MaxPlaybookLength = 48 * 1024
	// MaxListLength bounds trigger and glob lists.
	MaxListLength = 64

	// GeneralPersona is the always-available fallback persona.
	GeneralPersona = "general"

	// MaxActivePersonas caps how many personas ride in one request.
	MaxActivePersonas = 4
)

var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Settings is the user-facing configuration of Sage mode. The zero value
// keeps Sage off and every optional behavior at its safe default (on).
type Settings struct {
	// Enabled turns Sage mode on. Off by default.
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty" jsonschema:"description=Turn Sage mode on. Off by default: when on, every turn selects the expert personas the work calls for and applies the deep thinking protocol.,default=false"`
	// EvidenceGates requires each active persona's proof before work is
	// declared done. Nil means on.
	EvidenceGates *bool `json:"evidence_gates,omitempty" yaml:"evidence_gates,omitempty" jsonschema:"description=Require each active persona's evidence before declaring work done (tests, visual checks, threat model, ...). On by default when Sage is on."`
	// DecisionRecord asks for a short decision record with the final
	// answer: chosen approach, rejected alternatives, risks, evidence.
	// Nil means on.
	DecisionRecord *bool `json:"decision_record,omitempty" yaml:"decision_record,omitempty" jsonschema:"description=Close completed work with a short decision record: approach, rejected alternatives, risks and evidence. On by default when Sage is on."`
	// ReasoningBoost raises the provider's reasoning effort to the model's
	// highest level while Sage is active. Nil means on.
	ReasoningBoost *bool `json:"reasoning_boost,omitempty" yaml:"reasoning_boost,omitempty" jsonschema:"description=Raise the provider reasoning/thinking effort to the model's highest level while Sage is active. On by default."`
	// DisabledPersonas turns individual personas off.
	DisabledPersonas []string `json:"disabled_personas,omitempty" yaml:"disabled_personas,omitempty" jsonschema:"description=Persona names to leave out of automatic selection."`
	// PinnedPersonas always activates these personas while Sage is on.
	PinnedPersonas []string `json:"pinned_personas,omitempty" yaml:"pinned_personas,omitempty" jsonschema:"description=Persona names that are always active while Sage is on."`
}

// EvidenceGatesEnabled reports whether evidence gates are on (the default).
func (s Settings) EvidenceGatesEnabled() bool { return s.EvidenceGates == nil || *s.EvidenceGates }

// DecisionRecordEnabled reports whether the decision record is on (the default).
func (s Settings) DecisionRecordEnabled() bool { return s.DecisionRecord == nil || *s.DecisionRecord }

// ReasoningBoostEnabled reports whether the reasoning boost is on (the default).
func (s Settings) ReasoningBoostEnabled() bool { return s.ReasoningBoost == nil || *s.ReasoningBoost }

// Disabled reports whether name is disabled by the settings.
func (s Settings) Disabled(name string) bool {
	return slices.ContainsFunc(s.DisabledPersonas, func(n string) bool { return strings.EqualFold(strings.TrimSpace(n), name) })
}

// Normalized returns a copy with trimmed, de-duplicated, lower-cased lists.
func (s Settings) Normalized() Settings {
	out := s
	out.DisabledPersonas = normalizeNames(s.DisabledPersonas)
	out.PinnedPersonas = normalizeNames(s.PinnedPersonas)
	return out
}

func normalizeNames(in []string) []string {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" || slices.Contains(out, name) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// Persona is one expert lens: who the model thinks as when the lens is
// active. Definitions are Markdown files with YAML frontmatter; the body
// is the playbook.
type Persona struct {
	Name string `yaml:"name" json:"name"`
	// Title is the human-facing identity, e.g. "Award-winning product designer".
	Title string `yaml:"title" json:"title"`
	// Summary describes when the persona applies; it drives routing and
	// shows up in the UI.
	Summary string `yaml:"summary" json:"summary"`
	// Triggers are prompt keywords and phrases (English and Turkish) that
	// signal the persona. Matching is case-insensitive and word-bounded.
	Triggers []string `yaml:"triggers,omitempty" json:"triggers,omitempty"`
	// Globs match touched file paths (doublestar syntax) that signal the persona.
	Globs []string `yaml:"globs,omitempty" json:"globs,omitempty"`
	// Evidence lists what proves work in this domain is actually done
	// (tests, visual checks, threat model, ...). Shown as the persona's
	// quality gate while Sage is active.
	Evidence []string `yaml:"evidence,omitempty" json:"evidence,omitempty"`
	// Priority breaks score ties; higher wins.
	Priority int `yaml:"priority,omitempty" json:"priority,omitempty"`
	// Order controls display order in the UI; lower comes first.
	Order int `yaml:"order,omitempty" json:"order,omitempty"`
	// Playbook is the Markdown body carrying the persona's reasoning method.
	Playbook string `yaml:"-" json:"playbook"`
	// Path is the file the persona was read from; empty for built-ins.
	Path string `yaml:"-" json:"path,omitempty"`
	// Builtin marks a persona shipped inside the binary.
	Builtin bool `yaml:"-" json:"builtin,omitempty"`
}

// Validate checks the persona can be saved or used.
func (p *Persona) Validate() error {
	var errs []error
	if p.Name == "" {
		errs = append(errs, errors.New("name is required"))
	} else {
		if len(p.Name) > MaxNameLength {
			errs = append(errs, fmt.Errorf("name exceeds %d characters", MaxNameLength))
		}
		if !namePattern.MatchString(p.Name) {
			errs = append(errs, errors.New("name must be lowercase alphanumeric with single hyphens"))
		}
		if p.Path != "" {
			base := strings.TrimSuffix(filepath.Base(p.Path), FileExt)
			if !strings.EqualFold(base, p.Name) {
				errs = append(errs, fmt.Errorf("name %q must match file name %q", p.Name, base))
			}
		}
	}
	if strings.TrimSpace(p.Title) == "" {
		errs = append(errs, errors.New("title is required"))
	} else if len([]rune(p.Title)) > MaxTitleLength {
		errs = append(errs, fmt.Errorf("title exceeds %d characters", MaxTitleLength))
	}
	if strings.TrimSpace(p.Summary) == "" {
		errs = append(errs, errors.New("summary is required"))
	} else if len(p.Summary) > MaxSummaryLength {
		errs = append(errs, fmt.Errorf("summary exceeds %d characters", MaxSummaryLength))
	}
	if strings.TrimSpace(p.Playbook) == "" {
		errs = append(errs, errors.New("playbook body is required"))
	} else if len(p.Playbook) > MaxPlaybookLength {
		errs = append(errs, fmt.Errorf("playbook exceeds %d characters", MaxPlaybookLength))
	}
	if len(p.Triggers) > MaxListLength {
		errs = append(errs, fmt.Errorf("triggers lists at most %d entries", MaxListLength))
	}
	if len(p.Globs) > MaxListLength {
		errs = append(errs, fmt.Errorf("globs lists at most %d entries", MaxListLength))
	}
	if len(p.Evidence) > 16 {
		errs = append(errs, errors.New("evidence lists at most 16 entries"))
	}
	for _, item := range p.Evidence {
		if strings.TrimSpace(item) == "" {
			errs = append(errs, errors.New("evidence entries must not be empty"))
		}
	}
	for _, trigger := range p.Triggers {
		if strings.TrimSpace(trigger) == "" {
			errs = append(errs, errors.New("triggers must not be empty"))
		}
	}
	for _, glob := range p.Globs {
		if strings.TrimSpace(glob) == "" {
			errs = append(errs, errors.New("globs must not be empty"))
		}
	}
	for _, field := range []string{p.Title, p.Summary, p.Playbook} {
		if strings.ContainsAny(field, "\x00") {
			errs = append(errs, errors.New("persona text must not contain NUL bytes"))
		}
	}
	return errors.Join(errs...)
}

// Parse parses a persona definition file from disk.
func Parse(path string) (*Persona, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p, err := ParseContent(content)
	if err != nil {
		return nil, err
	}
	p.Path = path
	return p, nil
}

// ParseContent parses YAML frontmatter plus a Markdown playbook body.
func ParseContent(content []byte) (*Persona, error) {
	frontmatter, body, err := splitFrontmatter(string(content))
	if err != nil {
		return nil, err
	}
	var p Persona
	if err := yaml.Unmarshal([]byte(frontmatter), &p); err != nil {
		return nil, fmt.Errorf("parsing frontmatter: %w", err)
	}
	p.Playbook = strings.TrimSpace(body)
	return &p, nil
}

func splitFrontmatter(content string) (frontmatter, body string, err error) {
	content = strings.TrimPrefix(content, string(rune(0xFEFF)))
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	lines := strings.Split(content, "\n")
	start := slices.IndexFunc(lines, func(line string) bool {
		return strings.TrimSpace(line) != ""
	})
	if start == -1 || strings.TrimSpace(lines[start]) != "---" {
		return "", "", errors.New("no YAML frontmatter found")
	}
	endOffset := slices.IndexFunc(lines[start+1:], func(line string) bool {
		return strings.TrimSpace(line) == "---"
	})
	if endOffset == -1 {
		return "", "", errors.New("unclosed frontmatter")
	}
	end := start + 1 + endOffset
	return strings.Join(lines[start+1:end], "\n"), strings.Join(lines[end+1:], "\n"), nil
}

// Render serializes a persona back to its Markdown file form.
func Render(p *Persona) ([]byte, error) {
	check := *p
	check.Path = ""
	check.Builtin = false
	if err := check.Validate(); err != nil {
		return nil, err
	}
	front, err := yaml.Marshal(&check)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.Write(front)
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(p.Playbook))
	b.WriteString("\n")
	return []byte(b.String()), nil
}
