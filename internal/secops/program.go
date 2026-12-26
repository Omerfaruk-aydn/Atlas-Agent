package secops

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	yaml "go.yaml.in/yaml/v4"
)

const (
	maxProgramAssets  = 512
	maxProgramNotes   = 4000
	programAssetTypes = "web, api, mobile, source, network, cloud, other"
)

// ProgramAsset is one bug bounty in-scope asset. Target uses the same
// canonical forms as the workspace scope (host, wildcard, IP, CIDR or URL).
type ProgramAsset struct {
	Target string `json:"target"`
	Type   string `json:"type,omitempty"`
	Note   string `json:"note,omitempty"`
}

// Program describes the bug bounty or engagement the workspace is testing.
// In-scope assets map to workspace scope targets, out-of-scope assets map to
// scope exclusions, and the remaining fields carry submission context for
// reports.
type Program struct {
	Name       string         `json:"name,omitempty"`
	Platform   string         `json:"platform,omitempty"`
	Handle     string         `json:"handle,omitempty"`
	URL        string         `json:"url,omitempty"`
	Policy     string         `json:"policy,omitempty"`
	InScope    []ProgramAsset `json:"in_scope"`
	OutOfScope []string       `json:"out_of_scope,omitempty"`
	RateLimit  int            `json:"rate_limit,omitempty"`
	Notes      string         `json:"notes,omitempty"`
	UpdatedAt  time.Time      `json:"updated_at,omitempty"`
}

// Validate normalizes and checks the program configuration.
func (p *Program) Validate() error {
	p.Name = strings.TrimSpace(p.Name)
	p.Platform = strings.ToLower(strings.TrimSpace(p.Platform))
	p.Handle = strings.TrimSpace(p.Handle)
	p.URL = strings.TrimSpace(p.URL)
	p.Policy = strings.TrimSpace(p.Policy)
	p.Notes = strings.TrimSpace(p.Notes)
	for label, value := range map[string]string{"name": p.Name, "handle": p.Handle} {
		if len(value) > 200 || strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("program %s is invalid or too long", label)
		}
	}
	if len(p.Platform) > 40 || strings.ContainsAny(p.Platform, " \t\x00\r\n") {
		return fmt.Errorf("program platform is invalid or too long")
	}
	if p.URL != "" {
		if len(p.URL) > 2048 {
			return fmt.Errorf("program URL is too long")
		}
		u, err := url.Parse(p.URL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
			return fmt.Errorf("program URL must be an http or https URL without credentials")
		}
	}
	if p.Policy != "" {
		if len(p.Policy) > 2048 || strings.ContainsAny(p.Policy, "\x00\r\n") {
			return fmt.Errorf("program policy reference is invalid or too long")
		}
	}
	if len(p.Notes) > maxProgramNotes {
		return fmt.Errorf("program notes exceed %d characters", maxProgramNotes)
	}
	if p.RateLimit < 0 || p.RateLimit > 1000 {
		return fmt.Errorf("program rate_limit must be between 0 and 1000")
	}
	if len(p.InScope) > maxProgramAssets {
		return fmt.Errorf("program has more than %d in-scope assets", maxProgramAssets)
	}
	seen := map[string]bool{}
	cleanAssets := make([]ProgramAsset, 0, len(p.InScope))
	for _, raw := range p.InScope {
		canonical, err := ParseScopeTarget(raw.Target)
		if err != nil {
			return fmt.Errorf("in-scope asset %q: %w", raw.Target, err)
		}
		kind := strings.ToLower(strings.TrimSpace(raw.Type))
		if kind == "" {
			kind = "web"
		}
		switch kind {
		case "web", "api", "mobile", "source", "network", "cloud", "other":
		default:
			return fmt.Errorf("in-scope asset %q has unknown type %q (use %s)", raw.Target, raw.Type, programAssetTypes)
		}
		note := strings.TrimSpace(raw.Note)
		if len(note) > 500 || strings.ContainsAny(note, "\x00\r\n") {
			return fmt.Errorf("in-scope asset %q note is invalid or too long", raw.Target)
		}
		key := strings.ToLower(canonical)
		if seen[key] {
			continue
		}
		seen[key] = true
		cleanAssets = append(cleanAssets, ProgramAsset{Target: canonical, Type: kind, Note: note})
	}
	p.InScope = cleanAssets
	if p.InScope == nil {
		p.InScope = []ProgramAsset{}
	}
	if len(p.OutOfScope) > maxProgramAssets {
		return fmt.Errorf("program has more than %d out-of-scope entries", maxProgramAssets)
	}
	seenOut := map[string]bool{}
	cleanOut := make([]string, 0, len(p.OutOfScope))
	for _, raw := range p.OutOfScope {
		canonical, err := ParseScopeTarget(raw)
		if err != nil {
			return fmt.Errorf("out-of-scope asset %q: %w", raw, err)
		}
		key := strings.ToLower(canonical)
		if seenOut[key] {
			continue
		}
		seenOut[key] = true
		cleanOut = append(cleanOut, canonical)
	}
	if len(cleanOut) == 0 {
		p.OutOfScope = nil
	} else {
		p.OutOfScope = cleanOut
	}
	return nil
}

// AddAsset adds or replaces one in-scope asset.
func (p *Program) AddAsset(asset ProgramAsset) error {
	canonical, err := ParseScopeTarget(asset.Target)
	if err != nil {
		return err
	}
	asset.Target = canonical
	for i, existing := range p.InScope {
		if strings.EqualFold(existing.Target, canonical) {
			p.InScope[i] = asset
			return p.Validate()
		}
	}
	p.InScope = append(p.InScope, asset)
	return p.Validate()
}

// RemoveAsset removes one in-scope asset.
func (p *Program) RemoveAsset(target string) (bool, error) {
	canonical, err := ParseScopeTarget(target)
	if err != nil {
		return false, err
	}
	for i, existing := range p.InScope {
		if strings.EqualFold(existing.Target, canonical) {
			p.InScope = append(p.InScope[:i], p.InScope[i+1:]...)
			if p.InScope == nil {
				p.InScope = []ProgramAsset{}
			}
			return true, nil
		}
	}
	return false, nil
}

// ProgramPath returns the file holding the workspace's program profile.
func (s *Store) ProgramPath() string {
	return filepath.Join(s.Dir(), "program.json")
}

// LoadProgram reads the program profile. A missing file yields an empty
// program rather than an error.
func (s *Store) LoadProgram() (Program, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.ProgramPath())
	if errors.Is(err, os.ErrNotExist) {
		return Program{InScope: []ProgramAsset{}}, nil
	}
	if err != nil {
		return Program{}, fmt.Errorf("reading security program: %w", err)
	}
	var program Program
	if err := json.Unmarshal(data, &program); err != nil {
		return Program{}, fmt.Errorf("parsing security program: %w", err)
	}
	if program.InScope == nil {
		program.InScope = []ProgramAsset{}
	}
	if err := program.Validate(); err != nil {
		return Program{}, err
	}
	return program, nil
}

// SaveProgram validates and atomically writes the program profile.
func (s *Store) SaveProgram(program Program) error {
	if err := program.Validate(); err != nil {
		return err
	}
	program.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(program, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	if err := writeFileAtomic(s.ProgramPath(), append(data, '\n')); err != nil {
		return err
	}
	_ = s.appendAuditLocked(AuditEvent{Event: "program_saved", Detail: fmt.Sprintf("name=%s assets=%d out_of_scope=%d", program.Name, len(program.InScope), len(program.OutOfScope))})
	return nil
}

// ImportedProgram is the result of parsing a program scope file.
type ImportedProgram struct {
	Program Program
	// Format is "structured" for JSON/YAML documents or "lines" for plain
	// target lists.
	Format string
}

// ParseProgramImport accepts a JSON/YAML program document or a plain text
// target list. Plain lines use "target[,type[,note]]"; lines starting with
// "!" are out-of-scope assets and "#" starts a comment.
func ParseProgramImport(data []byte, filename string) (ImportedProgram, error) {
	if len(data) > 1<<20 {
		return ImportedProgram{}, fmt.Errorf("program file exceeds 1 MiB")
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return ImportedProgram{}, fmt.Errorf("program file is empty")
	}
	lowerName := strings.ToLower(filename)
	structured := strings.HasSuffix(lowerName, ".json") || strings.HasSuffix(lowerName, ".yaml") || strings.HasSuffix(lowerName, ".yml") || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
	if structured || strings.Contains(trimmed, "\n  ") {
		if parsed, ok := parseStructuredProgram(data); ok {
			if err := parsed.Validate(); err != nil {
				return ImportedProgram{}, err
			}
			return ImportedProgram{Program: parsed, Format: "structured"}, nil
		}
		if structured {
			return ImportedProgram{}, fmt.Errorf("program file is not a valid JSON/YAML program document")
		}
	}
	program := Program{InScope: []ProgramAsset{}}
	for lineNo, line := range strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		outOfScope := false
		if strings.HasPrefix(line, "!") {
			outOfScope = true
			line = strings.TrimSpace(strings.TrimPrefix(line, "!"))
		}
		fields := strings.SplitN(line, ",", 3)
		target := strings.TrimSpace(fields[0])
		if target == "" {
			return ImportedProgram{}, fmt.Errorf("line %d: target is empty", lineNo+1)
		}
		if outOfScope {
			if len(fields) > 1 && strings.TrimSpace(fields[1]) != "" {
				return ImportedProgram{}, fmt.Errorf("line %d: out-of-scope entries take only a target", lineNo+1)
			}
			program.OutOfScope = append(program.OutOfScope, target)
			continue
		}
		asset := ProgramAsset{Target: target, Type: "web"}
		if len(fields) > 1 && strings.TrimSpace(fields[1]) != "" {
			asset.Type = strings.TrimSpace(fields[1])
		}
		if len(fields) > 2 {
			asset.Note = strings.TrimSpace(fields[2])
		}
		program.InScope = append(program.InScope, asset)
	}
	if len(program.InScope) == 0 && len(program.OutOfScope) == 0 {
		return ImportedProgram{}, fmt.Errorf("program file has no targets")
	}
	if err := program.Validate(); err != nil {
		return ImportedProgram{}, err
	}
	return ImportedProgram{Program: program, Format: "lines"}, nil
}

type programImportAsset struct {
	// raw is either a scalar target or a mapping with target/type/note.
	Target string
	Type   string
	Note   string
	set    bool
}

func (a *programImportAsset) UnmarshalYAML(node *yaml.Node) error {
	a.set = true
	switch node.Kind {
	case yaml.ScalarNode:
		a.Target = node.Value
		return nil
	case yaml.MappingNode:
		var raw struct {
			Target string `yaml:"target"`
			Asset  string `yaml:"asset"`
			URL    string `yaml:"url"`
			Type   string `yaml:"type"`
			Note   string `yaml:"note"`
		}
		if err := node.Decode(&raw); err != nil {
			return err
		}
		a.Target = raw.Target
		if a.Target == "" {
			a.Target = raw.Asset
		}
		if a.Target == "" {
			a.Target = raw.URL
		}
		a.Type = raw.Type
		a.Note = raw.Note
		return nil
	default:
		return fmt.Errorf("program asset must be a target string or a target/type/note mapping")
	}
}

type programImportDoc struct {
	Name       string               `yaml:"name"`
	Platform   string               `yaml:"platform"`
	Handle     string               `yaml:"handle"`
	URL        string               `yaml:"url"`
	Policy     string               `yaml:"policy"`
	RateLimit  int                  `yaml:"rate_limit"`
	Notes      string               `yaml:"notes"`
	InScope    []programImportAsset `yaml:"in_scope"`
	OutOfScope yamlStringList       `yaml:"out_of_scope"`
	Targets    yamlStringList       `yaml:"targets"`
}

func parseStructuredProgram(data []byte) (Program, bool) {
	var doc programImportDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Program{}, false
	}
	program := Program{
		Name: doc.Name, Platform: doc.Platform, Handle: doc.Handle, URL: doc.URL, Policy: doc.Policy,
		RateLimit: doc.RateLimit, Notes: doc.Notes, InScope: []ProgramAsset{},
	}
	for _, asset := range doc.InScope {
		if asset.set || asset.Target != "" {
			program.InScope = append(program.InScope, ProgramAsset{Target: asset.Target, Type: asset.Type, Note: asset.Note})
		}
	}
	for _, target := range doc.Targets {
		if strings.HasPrefix(strings.TrimSpace(target), "!") {
			program.OutOfScope = append(program.OutOfScope, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(target), "!")))
			continue
		}
		program.InScope = append(program.InScope, ProgramAsset{Target: target, Type: "web"})
	}
	program.OutOfScope = append(program.OutOfScope, doc.OutOfScope...)
	// A top-level JSON array of target strings or asset objects is also
	// accepted.
	if len(program.InScope) == 0 && len(program.OutOfScope) == 0 {
		var list []programImportAsset
		if err := yaml.Unmarshal(data, &list); err == nil {
			for _, asset := range list {
				if asset.set || asset.Target != "" {
					program.InScope = append(program.InScope, ProgramAsset{Target: asset.Target, Type: asset.Type, Note: asset.Note})
				}
			}
		}
	}
	if len(program.InScope) == 0 && len(program.OutOfScope) == 0 && program.Name == "" {
		return Program{}, false
	}
	return program, true
}

// ApplyProgramToScope returns a scope containing the program's in-scope
// assets and exclusions while keeping the operator's active-scan opt-in,
// timeout and note.
func ApplyProgramToScope(scope Scope, program Program) Scope {
	scope.Targets = make([]string, 0, len(program.InScope))
	for _, asset := range program.InScope {
		scope.Targets = append(scope.Targets, asset.Target)
	}
	scope.Exclude = append([]string(nil), program.OutOfScope...)
	if program.RateLimit > 0 {
		scope.RateLimit = program.RateLimit
	}
	return scope
}
