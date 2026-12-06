package skillcompiler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	// DefaultBaseRelDir is the default storage directory under a project root.
	DefaultBaseRelDir = ".atlas/skill-compiler"
	// DefaultWorkflowsRelDir is where shareable workflows.Recipe JSON files are
	// written so internal/workflows.Load can discover them directly.
	DefaultWorkflowsRelDir = ".atlas/workflows"
	// DefaultSkillsRelDir is where generated SKILL.md directories are written.
	DefaultSkillsRelDir = ".atlas/skills"

	maxPersistedFileBytes = 4 * 1024 * 1024
)

var safeIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// ErrInvalidID is returned when a recording or workflow ID is unsafe.
var ErrInvalidID = errors.New("invalid identifier: must match ^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$")

// ErrPathEscape is returned when a resolved path escapes the allowed root.
var ErrPathEscape = errors.New("path escapes storage root")

// ValidateID checks that an identifier is safe for use as a file stem and
// compatible with internal/workflows recipe identifiers.
func ValidateID(id string) error {
	if !safeIDPattern.MatchString(id) {
		return fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	return nil
}

// Store persists recordings, compiled workflows, version snapshots, and diffs
// under a project's .atlas directory with strict path-containment checks.
type Store struct {
	projectRoot  string
	baseDir      string
	workflowsDir string
	skillsDir    string
}

// NewStore creates a Store rooted at projectRoot. Optional overrides may be
// empty to use the defaults under .atlas/.
func NewStore(projectRoot, baseRelDir, workflowsRelDir, skillsRelDir string) (*Store, error) {
	if strings.TrimSpace(projectRoot) == "" {
		return nil, errors.New("project root is required")
	}
	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve project root: %w", err)
	}
	absRoot = filepath.Clean(absRoot)

	if strings.TrimSpace(baseRelDir) == "" {
		baseRelDir = DefaultBaseRelDir
	}
	if strings.TrimSpace(workflowsRelDir) == "" {
		workflowsRelDir = DefaultWorkflowsRelDir
	}
	if strings.TrimSpace(skillsRelDir) == "" {
		skillsRelDir = DefaultSkillsRelDir
	}

	baseDir, err := safeJoin(absRoot, baseRelDir)
	if err != nil {
		return nil, fmt.Errorf("base dir: %w", err)
	}
	wfDir, err := safeJoin(absRoot, workflowsRelDir)
	if err != nil {
		return nil, fmt.Errorf("workflows dir: %w", err)
	}
	skDir, err := safeJoin(absRoot, skillsRelDir)
	if err != nil {
		return nil, fmt.Errorf("skills dir: %w", err)
	}

	return &Store{
		projectRoot:  absRoot,
		baseDir:      baseDir,
		workflowsDir: wfDir,
		skillsDir:    skDir,
	}, nil
}

// ProjectRoot returns the cleaned absolute project root.
func (s *Store) ProjectRoot() string { return s.projectRoot }

// BaseDir returns the .atlas/skill-compiler directory path.
func (s *Store) BaseDir() string { return s.baseDir }

// WorkflowsDir returns the .atlas/workflows directory path for workflows.Recipe.
func (s *Store) WorkflowsDir() string { return s.workflowsDir }

// SkillsDir returns the .atlas/skills directory path for generated SKILL.md files.
func (s *Store) SkillsDir() string { return s.skillsDir }

// RecordingsDir returns the directory storing raw recording JSON logs.
func (s *Store) RecordingsDir() string { return filepath.Join(s.baseDir, "recordings") }

// CompiledDir returns the directory storing compiled deterministic workflows.
func (s *Store) CompiledDir() string { return filepath.Join(s.baseDir, "workflows") }

// RepairsDir returns the directory storing drift screenshots and diagnostics.
func (s *Store) RepairsDir() string { return filepath.Join(s.baseDir, "repairs") }

// ActiveRecordingPath returns the path storing the currently active recording
// state so in-progress recordings survive tool rebuilds and restarts.
func (s *Store) ActiveRecordingPath() string { return filepath.Join(s.baseDir, "active.json") }

// ActiveRecordingState persists metadata about an in-progress recording until
// it is stopped or cleaned up.
type ActiveRecordingState struct {
	Recording   Recording `json:"recording"`
	CDPScriptID string    `json:"cdp_script_id,omitempty"`
	WindowID    string    `json:"window_id,omitempty"`
	Application string    `json:"application,omitempty"`
}

// SaveActiveRecording writes the active recording state atomically.
func (s *Store) SaveActiveRecording(state ActiveRecordingState) error {
	if err := writeJSONAtomic(s.ActiveRecordingPath(), state); err != nil {
		return fmt.Errorf("save active recording %s: %w", state.Recording.ID, err)
	}
	return nil
}

// LoadActiveRecording loads the persisted active recording state, returning
// (nil, nil) when no recording is active on disk.
func (s *Store) LoadActiveRecording() (*ActiveRecordingState, error) {
	var state ActiveRecordingState
	err := readJSONBounded(s.ActiveRecordingPath(), &state)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load active recording: %w", err)
	}
	return &state, nil
}

// ClearActiveRecording removes the persisted active recording state file.
func (s *Store) ClearActiveRecording() error {
	err := os.Remove(s.ActiveRecordingPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// RecordingPath returns the validated file path for a recording ID.
func (s *Store) RecordingPath(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return safeJoin(s.RecordingsDir(), id+".json")
}

// WorkflowPath returns the validated file path for a compiled workflow ID.
func (s *Store) WorkflowPath(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return safeJoin(s.CompiledDir(), id+".workflow.json")
}

// RecipePath returns the validated file path for the shareable workflows.Recipe.
func (s *Store) RecipePath(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return safeJoin(s.workflowsDir, id+".json")
}

// VersionSnapshotPath returns the path for a historical workflow version.
func (s *Store) VersionSnapshotPath(id string, version int) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	if version < 1 {
		return "", fmt.Errorf("invalid workflow version %d", version)
	}
	return safeJoin(s.CompiledDir(), fmt.Sprintf("%s.v%d.json", id, version))
}

// VersionDiffPath returns the path for the diff file written for a version bump.
func (s *Store) VersionDiffPath(id string, toVersion int) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	if toVersion < 2 {
		return "", fmt.Errorf("invalid diff target version %d", toVersion)
	}
	return safeJoin(s.CompiledDir(), fmt.Sprintf("%s.v%d.diff.json", id, toVersion))
}

// SaveRecording writes a recording to disk atomically.
func (s *Store) SaveRecording(rec Recording) (string, error) {
	path, err := s.RecordingPath(rec.ID)
	if err != nil {
		return "", err
	}
	if err := writeJSONAtomic(path, rec); err != nil {
		return "", fmt.Errorf("save recording %s: %w", rec.ID, err)
	}
	return path, nil
}

// LoadRecording reads and decodes a recording by ID.
func (s *Store) LoadRecording(id string) (Recording, error) {
	path, err := s.RecordingPath(id)
	if err != nil {
		return Recording{}, err
	}
	var rec Recording
	if err := readJSONBounded(path, &rec); err != nil {
		return Recording{}, fmt.Errorf("load recording %s: %w", id, err)
	}
	return rec, nil
}

// ListRecordings returns all persisted recordings sorted by ID.
func (s *Store) ListRecordings() ([]Recording, error) {
	entries, err := os.ReadDir(s.RecordingsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	var out []Recording
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if ValidateID(id) != nil {
			continue
		}
		rec, err := s.LoadRecording(id)
		if err != nil {
			continue
		}
		out = append(out, rec)
	}
	slices.SortFunc(out, func(a, b Recording) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// SaveWorkflow writes the compiled workflow and its version snapshot.
func (s *Store) SaveWorkflow(wf CompiledWorkflow) (string, error) {
	path, err := s.WorkflowPath(wf.ID)
	if err != nil {
		return "", err
	}
	if wf.Version < 1 {
		wf.Version = 1
	}
	if err := writeJSONAtomic(path, wf); err != nil {
		return "", fmt.Errorf("save workflow %s: %w", wf.ID, err)
	}
	snapPath, err := s.VersionSnapshotPath(wf.ID, wf.Version)
	if err != nil {
		return "", err
	}
	if err := writeJSONAtomic(snapPath, wf); err != nil {
		return "", fmt.Errorf("save workflow snapshot %s v%d: %w", wf.ID, wf.Version, err)
	}
	return path, nil
}

// SaveVersionDiff persists a structured repair diff alongside the workflow.
func (s *Store) SaveVersionDiff(diff VersionDiff) (string, error) {
	path, err := s.VersionDiffPath(diff.WorkflowID, diff.ToVersion)
	if err != nil {
		return "", err
	}
	if err := writeJSONAtomic(path, diff); err != nil {
		return "", fmt.Errorf("save version diff %s v%d: %w", diff.WorkflowID, diff.ToVersion, err)
	}
	return path, nil
}

// LoadWorkflow reads and decodes a compiled workflow by ID.
func (s *Store) LoadWorkflow(id string) (CompiledWorkflow, error) {
	path, err := s.WorkflowPath(id)
	if err != nil {
		return CompiledWorkflow{}, err
	}
	var wf CompiledWorkflow
	if err := readJSONBounded(path, &wf); err != nil {
		return CompiledWorkflow{}, fmt.Errorf("load workflow %s: %w", id, err)
	}
	return wf, nil
}

// ListWorkflows returns all compiled workflows sorted by ID.
func (s *Store) ListWorkflows() ([]CompiledWorkflow, error) {
	entries, err := os.ReadDir(s.CompiledDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list workflows: %w", err)
	}
	var out []CompiledWorkflow
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".workflow.json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".workflow.json")
		if ValidateID(id) != nil {
			continue
		}
		wf, err := s.LoadWorkflow(id)
		if err != nil {
			continue
		}
		out = append(out, wf)
	}
	slices.SortFunc(out, func(a, b CompiledWorkflow) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// SaveRepairScreenshot writes a PNG screenshot for a drifted step under
// .atlas/skill-compiler/repairs/.
func (s *Store) SaveRepairScreenshot(workflowID, stepID string, png []byte) (string, error) {
	if err := ValidateID(workflowID); err != nil {
		return "", err
	}
	if err := ValidateID(stepID); err != nil {
		return "", err
	}
	if len(png) == 0 {
		return "", nil
	}
	path, err := safeJoin(s.RepairsDir(), fmt.Sprintf("%s-%s.png", workflowID, stepID))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func safeJoin(root, rel string) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", ErrPathEscape
	}
	if filepath.IsAbs(rel) {
		return "", ErrPathEscape
	}
	cleanRoot := filepath.Clean(root)
	joined := filepath.Clean(filepath.Join(cleanRoot, rel))
	relCheck, err := filepath.Rel(cleanRoot, joined)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return "", ErrPathEscape
	}
	return joined, nil
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readJSONBounded(path string, dst any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to read symlink")
	}
	if !info.Mode().IsRegular() || info.Size() > maxPersistedFileBytes {
		return errors.New("file is not a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxPersistedFileBytes+1))
	closeErr := f.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return err
	}
	if len(data) > maxPersistedFileBytes {
		return errors.New("file exceeds maximum allowed size")
	}
	return json.Unmarshal(data, dst)
}
