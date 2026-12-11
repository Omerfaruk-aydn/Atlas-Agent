// Package skills implements the Agent Skills open standard.
// See https://agentskills.io for the specification.
package skills

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/charlievieth/fastwalk"
	"gopkg.in/yaml.v3"
)

const (
	SkillFileName          = "SKILL.md"
	MaxNameLength          = 64
	MaxDescriptionLength   = 1024
	MaxCompatibilityLength = 500
)

var (
	namePattern    = regexp.MustCompile(`^[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*$`)
	promptReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&apos;")

	latestStates   []*SkillState
	latestStatesMu sync.RWMutex
)

// Skill represents a parsed SKILL.md file.
type Skill struct {
	Name                   string            `yaml:"name" json:"name"`
	Description            string            `yaml:"description" json:"description"`
	UserInvocable          bool              `yaml:"user-invocable" json:"user_invocable"`
	DisableModelInvocation bool              `yaml:"disable-model-invocation" json:"disable_model_invocation"`
	License                string            `yaml:"license,omitempty" json:"license,omitempty"`
	Compatibility          string            `yaml:"compatibility,omitempty" json:"compatibility,omitempty"`
	Metadata               map[string]string `yaml:"metadata,omitempty" json:"metadata,omitempty"`
	Instructions           string            `yaml:"-" json:"instructions"`
	Path                   string            `yaml:"-" json:"path"`
	SkillFilePath          string            `yaml:"-" json:"skill_file_path"`
	Builtin                bool              `yaml:"-" json:"builtin"`
}

// DiscoveryState represents the outcome of discovering a single skill file.
type DiscoveryState int

const (
	// StateNormal indicates the skill was parsed and validated successfully.
	StateNormal DiscoveryState = iota
	// StateError indicates discovery encountered a scan/parse/validate error.
	StateError
)

// SkillState represents the latest discovery status of a skill file.
type SkillState struct {
	Name  string
	Path  string
	State DiscoveryState
	Err   error
}

// Event is published when skill discovery completes.
type Event struct {
	States []*SkillState
}

var broker = pubsub.NewBroker[Event]()

// SubscribeEvents returns a channel that receives events when skill discovery state changes.
func SubscribeEvents(ctx context.Context) <-chan pubsub.Event[Event] {
	return broker.Subscribe(ctx)
}

// PublishStates publishes a skill discovery event with the given states.
func PublishStates(states []*SkillState) {
	broker.Publish(pubsub.UpdatedEvent, Event{States: cloneStates(states)})
}

// cloneStates returns a deep copy of the given state slice so callers cannot
// accidentally mutate the source.
func cloneStates(states []*SkillState) []*SkillState {
	if states == nil {
		return nil
	}
	result := make([]*SkillState, len(states))
	for i, s := range states {
		clone := *s
		result[i] = &clone
	}
	return result
}

// GetLatestStates returns the latest discovery states.
func GetLatestStates() []*SkillState {
	latestStatesMu.RLock()
	defer latestStatesMu.RUnlock()
	return cloneStates(latestStates)
}

// SetLatestStates stores the given states in the package-level cache so that
// GetLatestStates can return them synchronously before the first pubsub event
// arrives.
func SetLatestStates(states []*SkillState) {
	latestStatesMu.Lock()
	latestStates = cloneStates(states)
	latestStatesMu.Unlock()
}

// Validate checks if the skill meets spec requirements.
func (s *Skill) Validate() error {
	var errs []error

	if s.Name == "" {
		errs = append(errs, errors.New("name is required"))
	} else {
		if len(s.Name) > MaxNameLength {
			errs = append(errs, fmt.Errorf("name exceeds %d characters", MaxNameLength))
		}
		if !namePattern.MatchString(s.Name) {
			errs = append(errs, errors.New("name must be alphanumeric with hyphens, no leading/trailing/consecutive hyphens"))
		}
		if s.Path != "" && !strings.EqualFold(filepath.Base(s.Path), s.Name) {
			errs = append(errs, fmt.Errorf("name %q must match directory %q", s.Name, filepath.Base(s.Path)))
		}
	}

	if s.Description == "" {
		errs = append(errs, errors.New("description is required"))
	} else if len(s.Description) > MaxDescriptionLength {
		errs = append(errs, fmt.Errorf("description exceeds %d characters", MaxDescriptionLength))
	}

	if len(s.Compatibility) > MaxCompatibilityLength {
		errs = append(errs, fmt.Errorf("compatibility exceeds %d characters", MaxCompatibilityLength))
	}

	return errors.Join(errs...)
}

// Parse parses a SKILL.md file from disk.
func Parse(path string) (*Skill, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	skill, err := ParseContent(content)
	if err != nil {
		return nil, err
	}

	skill.Path = filepath.Dir(path)
	skill.SkillFilePath = path

	return skill, nil
}

// ParseContent parses a SKILL.md from raw bytes.
func ParseContent(content []byte) (*Skill, error) {
	frontmatter, body, err := splitFrontmatter(string(content))
	if err != nil {
		return nil, err
	}

	var skill Skill
	if err := yaml.Unmarshal([]byte(frontmatter), &skill); err != nil {
		return nil, fmt.Errorf("parsing frontmatter: %w", err)
	}

	skill.Instructions = strings.TrimSpace(body)

	return &skill, nil
}

// splitFrontmatter extracts YAML frontmatter and body from markdown content.
func splitFrontmatter(content string) (frontmatter, body string, err error) {
	// Strip UTF-8 BOM for compatibility with editors that include it.
	content = strings.TrimPrefix(content, "\uFEFF")
	// Normalize line endings to \n for consistent parsing.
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

	frontmatter = strings.Join(lines[start+1:end], "\n")
	body = strings.Join(lines[end+1:], "\n")
	return frontmatter, body, nil
}

// Discover finds all valid skills in the given paths.
func Discover(paths []string) []*Skill {
	skills, _ := DiscoverWithStates(paths)
	return skills
}

// DiscoverWithStates finds all valid skills in the given paths and also
// returns a per-file state slice describing parse/validation outcomes. Useful
// for diagnostics and UI reporting.
func DiscoverWithStates(paths []string) ([]*Skill, []*SkillState) {
	var skills []*Skill
	var states []*SkillState
	var mu sync.Mutex
	seen := make(map[string]bool)
	addState := func(name, path string, state DiscoveryState, err error) {
		mu.Lock()
		states = append(states, &SkillState{
			Name:  name,
			Path:  path,
			State: state,
			Err:   err,
		})
		mu.Unlock()
	}

	for _, base := range paths {
		// We use fastwalk with Follow: true instead of filepath.WalkDir because
		// WalkDir doesn't follow symlinked directories at any depth—only entry
		// points. This ensures skills in symlinked subdirectories are discovered.
		// fastwalk is concurrent, so we protect shared state (seen, skills) with mu.
		conf := fastwalk.Config{
			Follow:  true,
			ToSlash: fastwalk.DefaultToSlash(),
		}
		err := fastwalk.Walk(&conf, base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				slog.Warn("Failed to walk skills path entry", "base", base, "path", path, "error", err)
				addState("", path, StateError, err)
				return nil
			}
			if d.IsDir() || d.Name() != SkillFileName {
				return nil
			}
			mu.Lock()
			if seen[path] {
				mu.Unlock()
				return nil
			}
			seen[path] = true
			mu.Unlock()
			skill, err := Parse(path)
			if err != nil {
				slog.Warn("Failed to parse skill file", "path", path, "error", err)
				addState("", path, StateError, err)
				return nil
			}
			if err := skill.Validate(); err != nil {
				slog.Warn("Skill validation failed", "path", path, "error", err)
				addState(skill.Name, path, StateError, err)
				return nil
			}
			if err := gateSkill(skill); err != nil {
				slog.Warn("Skill held back by load gate", "name", skill.Name, "path", path, "error", err)
				addState(skill.Name, path, StateError, err)
				return nil
			}
			slog.Debug("Successfully loaded skill", "name", skill.Name, "path", path)
			mu.Lock()
			skills = append(skills, skill)
			mu.Unlock()
			addState(skill.Name, path, StateNormal, nil)
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			slog.Warn("Failed to walk skills path", "path", base, "error", err)
		}
	}

	// fastwalk traversal order is non-deterministic, so sort for stable output.
	// Sort by path first, then alphabetically by name within each path.
	slices.SortStableFunc(skills, func(a, b *Skill) int {
		if c := strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	return skills, states
}

// ToPromptXML generates XML for injection into the system prompt.
// Skills with DisableModelInvocation set to true are excluded.
func ToPromptXML(skills []*Skill) string {
	if len(skills) == 0 {
		return ""
	}

	limit := promptDescriptionLimit(len(skills))
	var sb strings.Builder
	sb.WriteString("<available_skills>\n")
	sb.WriteString("A skill listed without a location is at " + BuiltinPrefix + "<name>/SKILL.md.\n")
	for _, s := range skills {
		// Skip skills that have disable-model-invocation set
		if s.DisableModelInvocation {
			continue
		}
		// One line per skill keeps the always-sent list small. The full
		// description lives in the skill file the model loads with view. A
		// built-in skill's location follows from its name, so the list
		// leaves it out; written on each of 60-odd built-in skills it cost
		// about 3 KB per request.
		if s.SkillFilePath == builtinSkillPath(s.Name) {
			fmt.Fprintf(&sb, "<skill name=\"%s\">%s</skill>\n",
				escape(s.Name), escape(briefDescriptionN(s.Description, limit)))
			continue
		}
		fmt.Fprintf(&sb, "<skill name=\"%s\" location=\"%s\">%s</skill>\n",
			escape(s.Name), escape(s.SkillFilePath), escape(briefDescriptionN(s.Description, limit)))
	}
	sb.WriteString("</available_skills>")
	return sb.String()
}

// builtinSkillPath is where a built-in skill named name lives.
func builtinSkillPath(name string) string {
	return BuiltinPrefix + name + "/SKILL.md"
}

const (
	defaultInlineSkillLimit = 8
	maxCompactSkillNames    = 48
)

// ToCompactPromptXML returns full inline skill descriptions when maxInline or
// fewer invocable skills exist, and otherwise returns a bounded index whose
// descriptions and paths can be searched lazily through tool_search.
func ToCompactPromptXML(all []*Skill, maxInline int) string {
	if maxInline <= 0 {
		maxInline = defaultInlineSkillLimit
	}
	invocable := make([]*Skill, 0, len(all))
	for _, s := range all {
		if !s.DisableModelInvocation {
			invocable = append(invocable, s)
		}
	}
	if len(invocable) == 0 {
		return ""
	}
	if len(invocable) <= maxInline {
		return ToPromptXML(invocable)
	}
	names := make([]string, 0, len(invocable))
	for _, s := range invocable {
		names = append(names, s.Name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	shown := names[:min(len(names), maxCompactSkillNames)]
	var sb strings.Builder
	fmt.Fprintf(&sb, "<available_skills count=\"%d\" mode=\"lazy\">\n", len(invocable))
	sb.WriteString("Descriptions are omitted to save context (built-in paths: " + BuiltinPrefix + "<name>/SKILL.md).\n")
	sb.WriteString("Call tool_search with {\"skills_query\":\"<keywords>\"} for matching descriptions and exact SKILL.md paths, then read one with view.\n")
	sb.WriteString("Skills: " + escape(strings.Join(shown, ", ")))
	if extra := len(names) - len(shown); extra > 0 {
		fmt.Fprintf(&sb, " (+%d more; search via tool_search)", extra)
	}
	sb.WriteString("\n</available_skills>")
	return sb.String()
}

// Search ranks invocable skills matching query for lazy discovery.
func Search(all []*Skill, query string, limit int) []*Skill {
	if limit <= 0 {
		limit = defaultInlineSkillLimit
	}
	if limit > 20 {
		limit = 20
	}
	q := strings.ToLower(strings.TrimSpace(query))
	tokens := strings.FieldsFunc(q, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	})

	type match struct {
		skill *Skill
		score int
	}
	var hits []match
	for _, s := range all {
		if s.DisableModelInvocation {
			continue
		}
		if len(tokens) == 0 {
			hits = append(hits, match{skill: s, score: 1})
			continue
		}
		nameLow := strings.ToLower(s.Name)
		descLow := strings.ToLower(s.Description)
		score := 0
		if nameLow == q {
			score += 100
		} else if q != "" && strings.Contains(nameLow, q) {
			score += 60
		}
		for _, tok := range tokens {
			if strings.Contains(nameLow, tok) {
				score += 35
			}
			if strings.Contains(descLow, tok) {
				score += 10
			}
		}
		if score > 0 {
			hits = append(hits, match{skill: s, score: score})
		}
	}
	slices.SortFunc(hits, func(a, b match) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return strings.Compare(strings.ToLower(a.skill.Name), strings.ToLower(b.skill.Name))
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]*Skill, len(hits))
	for i, h := range hits {
		out[i] = h.skill
	}
	return out
}

// maxPromptDescription bounds a skill description in the system prompt.
const maxPromptDescription = 150

// Skill lists are sent with every request. Past promptSkillsBudget runes of
// descriptions in total, each description is shortened (never below
// minPromptDescription) so a large skill library does not grow the fixed
// prompt without bound; the full text stays in each skill file.
const (
	promptSkillsBudget   = 3600
	minPromptDescription = 60
)

// promptDescriptionLimit returns the per-skill description length for a
// list of n skills.
func promptDescriptionLimit(n int) int {
	if n <= 0 {
		return maxPromptDescription
	}
	return max(minPromptDescription, min(maxPromptDescription, promptSkillsBudget/n))
}

// briefDescription collapses whitespace and cuts a description at a word
// boundary, preferring the end of the first sentence, so the prompt carries
// what the skill is for without its full trigger text.
func briefDescription(desc string) string {
	return briefDescriptionN(desc, maxPromptDescription)
}

// briefDescriptionN is briefDescription with a limit of limit runes.
func briefDescriptionN(desc string, limit int) string {
	desc = strings.Join(strings.Fields(desc), " ")
	if len([]rune(desc)) <= limit {
		return desc
	}
	runes := []rune(desc)
	head := string(runes[:limit])
	floor := min(40, limit/2)
	if i := strings.LastIndex(head, ". "); i >= floor {
		return head[:i+1]
	}
	if i := strings.LastIndex(head, " "); i >= floor {
		head = head[:i]
	}
	return strings.TrimRight(head, " ,;:-") + "…"
}

// FormatInvocation generates XML for a skill when invoked as a user command.
func (s *Skill) FormatInvocation() string {
	var sb strings.Builder
	sb.WriteString("<loaded_skill>\n")
	fmt.Fprintf(&sb, "  <name>%s</name>\n", escape(s.Name))
	fmt.Fprintf(&sb, "  <description>%s</description>\n", escape(s.Description))
	fmt.Fprintf(&sb, "  <location>%s</location>\n", escape(s.SkillFilePath))
	sb.WriteString("  <instructions>\n")
	sb.WriteString(escape(s.Instructions))
	sb.WriteString("\n  </instructions>\n")
	sb.WriteString("</loaded_skill>")
	return sb.String()
}

func escape(s string) string {
	return promptReplacer.Replace(s)
}

// DeduplicateStates removes duplicate skill states by name. When duplicates exist,
// the last occurrence wins (consistent with Deduplicate for skills).
func DeduplicateStates(all []*SkillState) []*SkillState {
	seen := make(map[string]int, len(all))
	for i, s := range all {
		if s.Name != "" {
			seen[s.Name] = i
		}
	}

	result := make([]*SkillState, 0, len(seen))
	for i, s := range all {
		// If it's the last occurrence of this name, or it has no name (error state), keep it
		if s.Name == "" || seen[s.Name] == i {
			result = append(result, s)
		}
	}
	return result
}

// Deduplicate removes duplicate skills by name. When duplicates exist, the
// last occurrence wins. This means user skills (appended after builtins)
// override builtin skills with the same name.
func Deduplicate(all []*Skill) []*Skill {
	seen := make(map[string]int, len(all))
	for i, s := range all {
		seen[s.Name] = i
	}

	result := make([]*Skill, 0, len(seen))
	for i, s := range all {
		if seen[s.Name] == i {
			result = append(result, s)
		}
	}
	return result
}

// ApproxTokenCount returns a rough estimate of how many tokens a string
// occupies when sent to an LLM. Uses the common ~4-chars-per-token heuristic
// that approximates GPT/Claude tokenizers well enough for diagnostic logging.
func ApproxTokenCount(s string) int {
	if s == "" {
		return 0
	}
	return (len(s) + 3) / 4
}

// Filter removes skills whose names appear in the disabled list.
func Filter(all []*Skill, disabled []string) []*Skill {
	if len(disabled) == 0 {
		return all
	}

	disabledSet := make(map[string]bool, len(disabled))
	for _, name := range disabled {
		disabledSet[name] = true
	}

	result := make([]*Skill, 0, len(all))
	for _, s := range all {
		if !disabledSet[s.Name] {
			result = append(result, s)
		}
	}
	return result
}
