package debugops

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	reCaseID           = regexp.MustCompile(`^case-[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)
	reRunID            = regexp.MustCompile(`^drun-[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)
	reSafeArtifactName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// Store persists debug cases, diagnostic runs and artifacts under
// <root>/.atlas/debug/{cases,runs,artifacts}.
type Store struct {
	root string
	mu   sync.Mutex
}

// NewStore returns a store rooted at a workspace directory.
func NewStore(root string) *Store {
	return &Store{root: root}
}

// Root returns the workspace directory.
func (s *Store) Root() string { return s.root }

// Dir returns the debug state directory.
func (s *Store) Dir() string {
	return filepath.Join(s.root, filepath.FromSlash(StateDir))
}

// CasesDir returns the directory holding case records.
func (s *Store) CasesDir() string { return filepath.Join(s.Dir(), "cases") }

// RunsDir returns the directory holding diagnostic run records.
func (s *Store) RunsDir() string { return filepath.Join(s.Dir(), "runs") }

// ArtifactsDir returns the artifact directory for one case.
func (s *Store) ArtifactsDir(caseID string) string {
	return filepath.Join(s.Dir(), "artifacts", caseID)
}

// NewCaseID returns a fresh case id.
func NewCaseID(now time.Time) string {
	return "case-" + now.UTC().Format("20060102-150405") + "-" + randomHex(3)
}

// NewRunID returns a fresh run id.
func NewRunID(now time.Time) string {
	return "drun-" + now.UTC().Format("20060102-150405") + "-" + randomHex(3)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%06x", time.Now().UnixNano()&0xffffff)
	}
	return hex.EncodeToString(b)
}

// ValidCaseID reports whether id is a safe generated case id.
func ValidCaseID(id string) bool { return reCaseID.MatchString(id) }

// ValidRunID reports whether id is a safe generated run id.
func ValidRunID(id string) bool { return reRunID.MatchString(id) }

func (s *Store) casePath(id string) (string, error) {
	if !ValidCaseID(id) {
		return "", fmt.Errorf("invalid case id %q", id)
	}
	return filepath.Join(s.CasesDir(), id+".json"), nil
}

func (s *Store) runPath(id string) (string, error) {
	if !ValidRunID(id) {
		return "", fmt.Errorf("invalid run id %q", id)
	}
	return filepath.Join(s.RunsDir(), id+".json"), nil
}

// SaveCase writes a case atomically.
func (s *Store) SaveCase(c *Case) error {
	path, err := s.casePath(c.ID)
	if err != nil {
		return err
	}
	if c.Hypotheses == nil {
		c.Hypotheses = []*Hypothesis{}
	}
	if c.Evidence == nil {
		c.Evidence = []*Evidence{}
	}
	if c.Timeline == nil {
		c.Timeline = []*TimelineEvent{}
	}
	if c.Artifacts == nil {
		c.Artifacts = []Artifact{}
	}
	if c.Runs == nil {
		c.Runs = []string{}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.CasesDir(), 0o755); err != nil {
		return fmt.Errorf("creating debug cases directory: %w", err)
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// LoadCase reads one case by id. "latest" selects the most recently updated
// case.
func (s *Store) LoadCase(id string) (*Case, error) {
	if strings.EqualFold(strings.TrimSpace(id), "latest") || strings.TrimSpace(id) == "" {
		latest, err := s.latestCaseID()
		if err != nil {
			return nil, err
		}
		id = latest
	}
	path, err := s.casePath(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	data, readErr := os.ReadFile(path)
	s.mu.Unlock()
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return nil, fmt.Errorf("debug case %q not found", id)
		}
		return nil, fmt.Errorf("reading debug case: %w", readErr)
	}
	var c Case
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("debug case %q is corrupt: %w", id, err)
	}
	normalizeLoadedCase(&c)
	return &c, nil
}

func normalizeLoadedCase(c *Case) {
	if c.Hypotheses == nil {
		c.Hypotheses = []*Hypothesis{}
	}
	if c.Evidence == nil {
		c.Evidence = []*Evidence{}
	}
	if c.Timeline == nil {
		c.Timeline = []*TimelineEvent{}
	}
	if c.Artifacts == nil {
		c.Artifacts = []Artifact{}
	}
	if c.Runs == nil {
		c.Runs = []string{}
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	if c.Notes == nil {
		c.Notes = []string{}
	}
}

func (s *Store) latestCaseID() (string, error) {
	cases, err := s.ListCases(MaxCasesList)
	if err != nil {
		return "", err
	}
	if len(cases) == 0 {
		return "", fmt.Errorf("no debug cases recorded yet")
	}
	return cases[0].ID, nil
}

// ListCases returns recent cases newest first.
func (s *Store) ListCases(limit int) ([]CaseSummary, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > MaxCasesList {
		limit = MaxCasesList
	}
	entries, err := os.ReadDir(s.CasesDir())
	if errors.Is(err, fs.ErrNotExist) {
		return []CaseSummary{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing debug cases: %w", err)
	}
	out := make([]CaseSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !ValidCaseID(id) {
			continue
		}
		c, loadErr := s.LoadCase(id)
		if loadErr != nil {
			continue
		}
		out = append(out, CaseSummaryFromCase(c))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdatedAt == out[j].UpdatedAt {
			return out[i].ID > out[j].ID
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// CaseSummaryFromCase builds a list view for c.
func CaseSummaryFromCase(c *Case) CaseSummary {
	sum := CaseSummary{
		ID:         c.ID,
		Signature:  c.Signature,
		Title:      c.Title,
		Status:     c.Status,
		Severity:   c.Severity,
		Language:   c.Language,
		Component:  c.Component,
		UpdatedAt:  c.UpdatedAt,
		Evidence:   len(c.Evidence),
		Hypotheses: len(c.Hypotheses),
		Runs:       len(c.Runs),
		HasFix:     c.Fix != nil,
	}
	for _, h := range c.Hypotheses {
		if h.Status == HypothesisOpen {
			sum.OpenHypotheses++
		}
	}
	if c.RootCause != nil {
		sum.Category = c.RootCause.Category
		if c.RootCause.Confirmed {
			sum.RootCauseState = "confirmed"
		} else {
			sum.RootCauseState = "unconfirmed"
		}
	}
	if c.Verification != nil && c.Verification.Status == VerificationPassed {
		sum.Verified = true
	}
	return sum
}

// DeleteCase removes a case, its runs and its artifacts.
func (s *Store) DeleteCase(id string) error {
	c, err := s.LoadCase(id)
	if err != nil {
		return err
	}
	path, pathErr := s.casePath(c.ID)
	if pathErr != nil {
		return pathErr
	}
	s.mu.Lock()
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.mu.Unlock()
		return fmt.Errorf("removing debug case: %w", err)
	}
	for _, runID := range c.Runs {
		if runPath, runErr := s.runPath(runID); runErr == nil {
			_ = os.Remove(runPath)
		}
	}
	_ = os.RemoveAll(s.ArtifactsDir(c.ID))
	s.mu.Unlock()
	return nil
}

// SaveRun writes one diagnostic run record.
func (s *Store) SaveRun(r Run) error {
	path, err := s.runPath(r.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.RunsDir(), 0o755); err != nil {
		return fmt.Errorf("creating debug runs directory: %w", err)
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// LoadRun reads one diagnostic run by id.
func (s *Store) LoadRun(id string) (Run, error) {
	if strings.EqualFold(strings.TrimSpace(id), "latest") || strings.TrimSpace(id) == "" {
		runs, err := s.ListRuns("", 1)
		if err != nil {
			return Run{}, err
		}
		if len(runs) == 0 {
			return Run{}, fmt.Errorf("no debug runs recorded yet")
		}
		id = runs[0].ID
	}
	path, err := s.runPath(id)
	if err != nil {
		return Run{}, err
	}
	s.mu.Lock()
	data, readErr := os.ReadFile(path)
	s.mu.Unlock()
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return Run{}, fmt.Errorf("debug run %q not found", id)
		}
		return Run{}, fmt.Errorf("reading debug run: %w", readErr)
	}
	var run Run
	if err := json.Unmarshal(data, &run); err != nil {
		return Run{}, fmt.Errorf("debug run %q is corrupt: %w", id, err)
	}
	return run, nil
}

// ListRuns returns runs newest first, optionally filtered by case id.
func (s *Store) ListRuns(caseID string, limit int) ([]RunSummary, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	entries, err := os.ReadDir(s.RunsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return []RunSummary{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing debug runs: %w", err)
	}
	out := make([]RunSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !ValidRunID(id) {
			continue
		}
		run, loadErr := s.LoadRun(id)
		if loadErr != nil {
			continue
		}
		if caseID != "" && run.CaseID != caseID {
			continue
		}
		out = append(out, RunSummary{
			ID:         run.ID,
			CaseID:     run.CaseID,
			Kind:       run.Kind,
			Status:     run.Status,
			Summary:    run.Summary,
			StartedAt:  run.StartedAt,
			DurationMS: run.DurationMS,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].StartedAt == out[j].StartedAt {
			return out[i].ID > out[j].ID
		}
		return out[i].StartedAt > out[j].StartedAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// SaveArtifact writes a bounded artifact under the case's artifacts
// directory and returns its metadata. Name collisions with different content
// get a short hash suffix; identical content reuses the existing file.
func (s *Store) SaveArtifact(caseID, name string, data []byte, mediaType string) (Artifact, error) {
	if !ValidCaseID(caseID) {
		return Artifact{}, fmt.Errorf("invalid case id %q", caseID)
	}
	if len(data) > MaxArtifactBytes {
		return Artifact{}, fmt.Errorf("artifact is %d bytes, limit is %d bytes", len(data), MaxArtifactBytes)
	}
	cleanName := sanitizeArtifactName(name)
	dir := s.ArtifactsDir(caseID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Artifact{}, fmt.Errorf("creating debug artifacts directory: %w", err)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	existingCount := 0
	if entries, readErr := os.ReadDir(dir); readErr == nil {
		for _, entry := range entries {
			if !entry.IsDir() && !strings.HasSuffix(entry.Name(), ".tmp") {
				existingCount++
			}
		}
	}
	finalName := cleanName
	target := filepath.Join(dir, finalName)
	if existing, err := os.ReadFile(target); err == nil {
		if HashText(string(existing)) == hash {
			rel, relErr := filepath.Rel(s.root, target)
			if relErr != nil {
				rel = target
			}
			return Artifact{
				Name:      finalName,
				Path:      filepath.ToSlash(rel),
				Size:      len(data),
				SHA256:    hash,
				MediaType: mediaType,
				CreatedAt: nowUTC(),
			}, nil
		}
		ext := filepath.Ext(cleanName)
		base := strings.TrimSuffix(cleanName, ext)
		finalName = base + "-" + hash[:8] + ext
		target = filepath.Join(dir, finalName)
		if existing2, err2 := os.ReadFile(target); err2 == nil && HashText(string(existing2)) != hash {
			finalName = base + "-" + hash[:12] + ext
			target = filepath.Join(dir, finalName)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Artifact{}, fmt.Errorf("checking artifact: %w", err)
	}
	if existingCount >= MaxArtifactsPerCase {
		return Artifact{}, fmt.Errorf("case already has %d artifacts (limit %d)", existingCount, MaxArtifactsPerCase)
	}
	if err := writeFileAtomic(target, data); err != nil {
		return Artifact{}, err
	}
	rel, err := filepath.Rel(s.root, target)
	if err != nil {
		rel = target
	}
	return Artifact{
		Name:      finalName,
		Path:      filepath.ToSlash(rel),
		Size:      len(data),
		SHA256:    hash,
		MediaType: mediaType,
		CreatedAt: nowUTC(),
	}, nil
}

// LoadArtifact reads an artifact belonging to caseID.
func (s *Store) LoadArtifact(caseID, name string) ([]byte, error) {
	if !ValidCaseID(caseID) {
		return nil, fmt.Errorf("invalid case id %q", caseID)
	}
	clean := sanitizeArtifactName(name)
	if clean != name {
		return nil, fmt.Errorf("invalid artifact name %q", name)
	}
	dir := s.ArtifactsDir(caseID)
	target := filepath.Join(dir, clean)
	rel, err := filepath.Rel(dir, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("invalid artifact name %q", name)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("artifact %q not found", name)
		}
		return nil, err
	}
	return data, nil
}

func sanitizeArtifactName(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	name = reSafeArtifactName.ReplaceAllString(name, "_")
	name = strings.Trim(name, "._-")
	if name == "" {
		name = "artifact.bin"
	}
	if len(name) > 80 {
		ext := filepath.Ext(name)
		if len(ext) > 12 {
			ext = ""
		}
		name = name[:80-len(ext)] + ext
	}
	return name
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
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
		// Windows rename fails when the destination exists and is locked/open
		// briefly; retry once after removing the destination.
		if removeErr := os.Remove(path); removeErr == nil {
			if retryErr := os.Rename(name, path); retryErr == nil {
				return os.Chmod(path, 0o644)
			}
		}
		os.Remove(name)
		return err
	}
	return os.Chmod(path, 0o644)
}

// SimilarCases returns cases sharing the signature (or the same signature
// prefix), excluding the given case id, ranked by exact signature first.
func (s *Store) SimilarCases(c *Case, limit int) ([]CaseSummary, error) {
	if limit <= 0 {
		limit = 10
	}
	all, err := s.ListCases(MaxCasesList)
	if err != nil {
		return nil, err
	}
	out := make([]CaseSummary, 0)
	for _, candidate := range all {
		if c != nil && candidate.ID == c.ID {
			continue
		}
		if c == nil || c.Signature == "" {
			continue
		}
		if candidate.Signature == c.Signature {
			out = append(out, candidate)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
