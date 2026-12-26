package secops

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Store persists scope and run history under <root>/.atlas/security.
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

// Dir returns the security state directory.
func (s *Store) Dir() string {
	return filepath.Join(s.root, filepath.FromSlash(StateDir))
}

// ScopePath returns the file holding the workspace scope.
func (s *Store) ScopePath() string {
	return filepath.Join(s.Dir(), "scope.json")
}

// RunsDir returns the directory holding run records.
func (s *Store) RunsDir() string {
	return filepath.Join(s.Dir(), "runs")
}

func (s *Store) runPath(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\..`) {
		return "", fmt.Errorf("invalid run id")
	}
	return filepath.Join(s.RunsDir(), id+".json"), nil
}

// LoadScope reads the workspace scope. A missing scope file is an empty,
// passive scope rather than an error.
func (s *Store) LoadScope() (Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadScopeLocked()
}

func (s *Store) loadScopeLocked() (Scope, error) {
	data, err := os.ReadFile(s.ScopePath())
	if errors.Is(err, os.ErrNotExist) {
		return DefaultScope(), nil
	}
	if err != nil {
		return Scope{}, fmt.Errorf("reading security scope: %w", err)
	}
	scope := DefaultScope()
	if err := json.Unmarshal(data, &scope); err != nil {
		return Scope{}, fmt.Errorf("parsing security scope: %w", err)
	}
	if scope.Targets == nil {
		scope.Targets = []string{}
	}
	if scope.TimeoutSeconds == 0 {
		scope.TimeoutSeconds = DefaultTimeoutSeconds
	}
	if err := scope.Validate(); err != nil {
		return Scope{}, err
	}
	return scope, nil
}

// SaveScope validates and atomically writes the scope.
func (s *Store) SaveScope(scope Scope) error {
	if scope.Targets == nil {
		scope.Targets = []string{}
	}
	// Deduplicate and canonicalize every rule before writing.
	seen := map[string]bool{}
	clean := make([]string, 0, len(scope.Targets))
	for _, raw := range scope.Targets {
		canonical, err := ParseScopeTarget(raw)
		if err != nil {
			return err
		}
		key := strings.ToLower(canonical)
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, canonical)
	}
	scope.Targets = clean
	seenExclude := map[string]bool{}
	cleanExclude := make([]string, 0, len(scope.Exclude))
	for _, raw := range scope.Exclude {
		canonical, err := ParseScopeTarget(raw)
		if err != nil {
			return err
		}
		key := strings.ToLower(canonical)
		if seenExclude[key] {
			continue
		}
		seenExclude[key] = true
		cleanExclude = append(cleanExclude, canonical)
	}
	if len(cleanExclude) == 0 {
		scope.Exclude = nil
	} else {
		scope.Exclude = cleanExclude
	}
	if scope.TimeoutSeconds == 0 {
		scope.TimeoutSeconds = DefaultTimeoutSeconds
	}
	if scope.UpdatedAt.IsZero() {
		scope.UpdatedAt = time.Now().UTC()
	}
	if err := scope.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(scope, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir(), 0o755); err != nil {
		return fmt.Errorf("creating security directory: %w", err)
	}
	if err := writeFileAtomic(s.ScopePath(), append(data, '\n')); err != nil {
		return err
	}
	_ = s.appendAuditLocked(AuditEvent{
		Event: "scope_saved",
		Detail: fmt.Sprintf("targets=%d exclude=%d allow_active=%t rate_limit=%d authorized_by=%s expires_at=%s",
			len(scope.Targets), len(scope.Exclude), scope.AllowActive, scope.RateLimit, scope.AuthorizedBy, formatTimeOrEmpty(scope.ExpiresAt)),
	})
	return nil
}

// SaveRun writes one run record.
func (s *Store) SaveRun(run Run) error {
	path, err := s.runPath(run.ID)
	if err != nil {
		return err
	}
	if run.Findings == nil {
		run.Findings = []Finding{}
	}
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.RunsDir(), 0o755); err != nil {
		return fmt.Errorf("creating security runs directory: %w", err)
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// LoadRun reads one run record by id. The special id "latest" selects the
// most recently started run.
func (s *Store) LoadRun(id string) (Run, error) {
	if strings.EqualFold(id, "latest") {
		latest, err := s.latestRunID()
		if err != nil {
			return Run{}, err
		}
		id = latest
	}
	path, err := s.runPath(id)
	if err != nil {
		return Run{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Run{}, fmt.Errorf("security run %q not found", id)
		}
		return Run{}, fmt.Errorf("reading security run: %w", err)
	}
	var run Run
	if err := json.Unmarshal(data, &run); err != nil {
		return Run{}, fmt.Errorf("parsing security run: %w", err)
	}
	if run.Findings == nil {
		run.Findings = []Finding{}
	}
	return run, nil
}

func (s *Store) latestRunID() (string, error) {
	summaries, err := s.ListRuns(1)
	if err != nil {
		return "", err
	}
	if len(summaries) == 0 {
		return "", fmt.Errorf("no security runs yet")
	}
	return summaries[0].ID, nil
}

// ListRuns returns recent runs, newest first, bounded by limit (default 30).
func (s *Store) ListRuns(limit int) ([]RunSummary, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	entries, err := os.ReadDir(s.RunsDir())
	if errors.Is(err, os.ErrNotExist) {
		return []RunSummary{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing security runs: %w", err)
	}
	summaries := make([]RunSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(s.RunsDir(), entry.Name()))
		if readErr != nil {
			continue
		}
		var run Run
		if unmarshalErr := json.Unmarshal(data, &run); unmarshalErr != nil || run.ID == "" {
			continue
		}
		summaries = append(summaries, run.Summarize())
	}
	sort.SliceStable(summaries, func(i, j int) bool {
		if summaries[i].StartedAt.Equal(summaries[j].StartedAt) {
			return summaries[i].ID > summaries[j].ID
		}
		return summaries[i].StartedAt.After(summaries[j].StartedAt)
	})
	if len(summaries) > limit {
		summaries = summaries[:limit]
	}
	return summaries, nil
}

// UpdateRun loads a run, applies change and saves it under the store lock
// path. It is used by the asynchronous runner to move queued -> running ->
// completed without keeping stale copies.
func (s *Store) UpdateRun(id string, change func(*Run)) (Run, error) {
	path, err := s.runPath(id)
	if err != nil {
		return Run{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return Run{}, err
	}
	var run Run
	if err := json.Unmarshal(data, &run); err != nil {
		return Run{}, err
	}
	change(&run)
	if run.Findings == nil {
		run.Findings = []Finding{}
	}
	out, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return Run{}, err
	}
	if err := writeFileAtomic(path, append(out, '\n')); err != nil {
		return Run{}, err
	}
	return run, nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		// Windows may refuse replacing an existing file; retry once after
		// removing the old copy.
		if removeErr := os.Remove(path); removeErr == nil {
			if renameErr := os.Rename(tmpName, path); renameErr == nil {
				return nil
			}
		}
		cleanup()
		return err
	}
	return nil
}
