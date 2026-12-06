package debugger

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// StoreDir is where investigations live, relative to the workspace root.
var StoreDir = filepath.Join(".atlas", "debug")

// File names inside an investigation directory.
const (
	InvestigationFile = "investigation.json"
	ReportFile        = "report.md"
)

var investigationID = regexp.MustCompile(`^dbg-[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// ValidID reports whether id has the shape this package generates, which
// also guarantees it is safe to use as a directory name.
func ValidID(id string) bool { return investigationID.MatchString(id) }

// Store persists investigations as JSON plus a markdown report under
// <root>/.atlas/debug/<id>/.
type Store struct {
	Root string
}

// Dir returns the directory of investigation id.
func (s Store) Dir(id string) string {
	return filepath.Join(s.Root, StoreDir, id)
}

// Save writes the investigation JSON and refreshes the markdown report. The
// write is atomic: readers never see a half-written file.
func (s Store) Save(inv *Investigation) error {
	if !ValidID(inv.ID) {
		return fmt.Errorf("invalid investigation id %q", inv.ID)
	}
	inv.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	dir := s.Dir(inv.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(inv, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(dir, InvestigationFile), data); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, ReportFile), []byte(RenderReport(inv)))
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return os.Chmod(path, 0o644)
}

// Load reads investigation id.
func (s Store) Load(id string) (*Investigation, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("invalid investigation id %q", id)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir(id), InvestigationFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("investigation %s not found", id)
		}
		return nil, err
	}
	var inv Investigation
	if err := json.Unmarshal(data, &inv); err != nil {
		return nil, fmt.Errorf("investigation %s is corrupt: %w", id, err)
	}
	return &inv, nil
}

// Summary is a one-line view of a stored investigation.
type Summary struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Outcome   string `json:"outcome,omitempty"`
	UpdatedAt string `json:"updated_at"`
}

// List returns stored investigations, newest first. Unreadable entries are
// skipped.
func (s Store) List() []Summary {
	entries, err := os.ReadDir(filepath.Join(s.Root, StoreDir))
	if err != nil {
		return nil
	}
	var out []Summary
	for _, e := range entries {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		inv, err := s.Load(e.Name())
		if err != nil {
			continue
		}
		sum := Summary{ID: inv.ID, Title: inv.Title, Status: inv.Status, UpdatedAt: inv.UpdatedAt}
		if inv.Verdict != nil {
			sum.Outcome = inv.Verdict.Outcome
		}
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}
