package verify3d

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// StoreDir is where verification runs live, relative to the project root.
const StoreDir = ".atlas/3d-verify"

// Store keeps reports, renders and baselines under <Root>/.atlas/3d-verify.
type Store struct {
	Root string
}

var idUnsafe = regexp.MustCompile(`[^a-z0-9._-]+`)

// SanitizeID makes a folder-safe run id from free text.
func SanitizeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = idUnsafe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if len(s) > 64 {
		s = strings.Trim(s[:64], "-.")
	}
	return s
}

// Dir is the folder of one id.
func (s Store) Dir(id string) string {
	return filepath.Join(s.Root, filepath.FromSlash(StoreDir), id)
}

// Rel returns a project-relative slash path for a file inside the store.
func (s Store) Rel(path string) string {
	if rel, err := filepath.Rel(s.Root, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(path)
}

func (s Store) ensure(id string, parts ...string) (string, error) {
	dir := filepath.Join(append([]string{s.Dir(id)}, parts...)...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (s Store) writeImage(id, folder, view string, img image.Image) (string, error) {
	data, err := EncodePNG(img)
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.Dir(id), folder, view+".png")
	return path, writeFile(path, data)
}

// Baseline is the accepted render set a later run is compared against.
type Baseline struct {
	AcceptedAt time.Time `json:"accepted_at"`
	Run        int       `json:"run"`
	Renderer   string    `json:"renderer"`
	Size       int       `json:"size"`
	Frame      Frame     `json:"frame"`
	Views      []string  `json:"views"`
	ModelSHA   string    `json:"model_sha256"`
	Model      string    `json:"model"`
	Stats      BaseStats `json:"stats"`
}

// BaseStats are the measurements kept with a baseline so the next run can
// say how the geometry moved.
type BaseStats struct {
	Triangles   int     `json:"triangles"`
	Size        Vec3    `json:"size"`
	Volume      float64 `json:"volume"`
	VolumeKnown bool    `json:"volume_known"`
	SurfaceArea float64 `json:"surface_area"`
	Components  int     `json:"components"`
}

// LoadBaseline reads the accepted baseline, or nil when none exists.
func (s Store) LoadBaseline(id string) (*Baseline, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir(id), "baseline", "baseline.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("baseline.json is corrupt: %w", err)
	}
	return &b, nil
}

// BaselineImage loads the accepted render of one view, or nil.
func (s Store) BaselineImage(id, view string) image.Image {
	data, err := os.ReadFile(filepath.Join(s.Dir(id), "baseline", view+".png"))
	if err != nil {
		return nil
	}
	img, err := DecodeImage(data)
	if err != nil {
		return nil
	}
	return img
}

// LoadReport reads the latest report of an id.
func (s Store) LoadReport(id string) (*Report, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir(id), "report.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no report for %q yet: run check first", id)
	}
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("report.json is corrupt: %w", err)
	}
	return &r, nil
}

// LoadSpec reads the spec stored with the last run of an id.
func (s Store) LoadSpec(id string) (*Spec, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir(id), "spec.json"))
	if err != nil {
		return nil, err
	}
	return ParseSpec(data)
}

// SaveSpec stores the spec used by a run.
func (s Store) SaveSpec(id string, spec *Spec) error {
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.Dir(id), "spec.json"), data)
}

// HistoryEntry is one line of history.jsonl.
type HistoryEntry struct {
	Run     int       `json:"run"`
	Time    time.Time `json:"time"`
	Verdict string    `json:"verdict"`
	Failed  []string  `json:"failed,omitempty"`
}

// History returns the recorded runs, oldest first.
func (s Store) History(id string) []HistoryEntry {
	f, err := os.Open(filepath.Join(s.Dir(id), "history.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []HistoryEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		var e HistoryEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

func (s Store) appendHistory(id string, e HistoryEntry) error {
	dir, err := s.ensure(id)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "history.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return err
}

// ErrNothingToAccept is returned by Accept when no render exists.
var ErrNothingToAccept = errors.New("there are no renders to accept: run check or render first")

// Accept promotes the latest renders of an id to the baseline. Unless force
// is set, the latest report must have run the geometry checks and none of
// them may have failed; a failed visual diff does not block it, because
// accepting is how an intended visual change becomes the new reference.
func (s Store) Accept(id string, force bool, now time.Time) (*Baseline, error) {
	rep, err := s.LoadReport(id)
	if err != nil {
		return nil, err
	}
	if !force {
		if !rep.Geometry {
			return nil, errors.New("the latest run was render-only; run check so the geometry is verified before accepting, or pass force")
		}
		var bad []string
		for _, c := range rep.Checks {
			if c.Status == StatusFail && !strings.HasPrefix(c.ID, "visual.") {
				bad = append(bad, c.ID)
			}
		}
		if len(bad) > 0 {
			return nil, fmt.Errorf("the latest run has failing checks (%s); fix them first, or pass force to accept anyway", strings.Join(bad, ", "))
		}
	}
	if len(rep.Views) == 0 {
		return nil, ErrNothingToAccept
	}
	dst := filepath.Join(s.Dir(id), "baseline")
	if err := os.RemoveAll(dst); err != nil {
		return nil, err
	}
	for _, v := range rep.Views {
		data, err := os.ReadFile(filepath.Join(s.Dir(id), "renders", v+".png"))
		if err != nil {
			return nil, fmt.Errorf("the render of view %s is missing: %w", v, err)
		}
		if err := writeFile(filepath.Join(dst, v+".png"), data); err != nil {
			return nil, err
		}
	}
	b := &Baseline{
		AcceptedAt: now, Run: rep.Run, Renderer: rep.Renderer, Size: rep.RenderSize, Frame: rep.Frame, Views: rep.Views,
		ModelSHA: rep.ModelSHA256, Model: rep.Model, Stats: rep.baseStats(),
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return nil, err
	}
	return b, writeFile(filepath.Join(dst, "baseline.json"), data)
}
