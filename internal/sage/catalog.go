package sage

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Discover loads the built-in personas plus every valid persona file in
// dirs. Later directories override earlier ones by name, so a project file
// shadows a user file and either shadows a built-in.
func Discover(dirs []string) []*Persona {
	all := Builtin()
	seen := make(map[string]bool)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), FileExt) {
				continue
			}
			file := filepath.Join(dir, entry.Name())
			clean := filepath.Clean(file)
			if seen[clean] {
				continue
			}
			seen[clean] = true
			p, err := Parse(clean)
			if err != nil {
				continue
			}
			if err := p.Validate(); err != nil {
				continue
			}
			all = append(all, p)
		}
	}
	// Drop earlier duplicates so the later definition wins, keeping order.
	last := make(map[string]int, len(all))
	for i, p := range all {
		last[strings.ToLower(p.Name)] = i
	}
	deduped := make([]*Persona, 0, len(last))
	for i, p := range all {
		if last[strings.ToLower(p.Name)] == i {
			deduped = append(deduped, p)
		}
	}
	slices.SortStableFunc(deduped, func(a, b *Persona) int {
		ao, bo := a.Order, b.Order
		if ao == 0 {
			ao = 1000
		}
		if bo == 0 {
			bo = 1000
		}
		if ao != bo {
			if ao < bo {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return deduped
}

// Find looks up a persona by name (case-insensitive).
func Find(list []*Persona, name string) (*Persona, bool) {
	name = strings.TrimSpace(name)
	for _, p := range list {
		if strings.EqualFold(p.Name, name) {
			return p, true
		}
	}
	return nil, false
}

// Names returns the lower-cased names of list in order.
func Names(list []*Persona) []string {
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = p.Name
	}
	return out
}

// PersonaNames returns the names of personas in list, used in status payloads.
func PersonaNames(list []*Persona) []string { return Names(list) }

// Save writes persona to dir as <name>.md and verifies it parses back.
func Save(dir string, p *Persona) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("persona directory is required")
	}
	path := filepath.Join(dir, p.Name+FileExt)
	check := *p
	check.Path = path
	if err := check.Validate(); err != nil {
		return "", err
	}
	content, err := Render(&check)
	if err != nil {
		return "", err
	}
	if _, err := ParseContent(content); err != nil {
		return "", fmt.Errorf("the rendered persona does not parse back: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// Delete removes a custom persona file from dir. Built-in personas cannot be
// deleted; saving a file under their name overrides them instead.
func Delete(dir, name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid persona name %q", name)
	}
	path := filepath.Join(dir, name+FileExt)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no persona file at %s: %w", path, err)
	}
	return os.Remove(path)
}
