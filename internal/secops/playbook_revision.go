package secops

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func (s *Store) revisionDir(id string) (string, error) {
	if !playbookIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid playbook id %q", id)
	}
	return filepath.Join(s.RevisionsDir(), id), nil
}

func (s *Store) revisionPath(id string, version int) (string, error) {
	if version <= 0 {
		return "", fmt.Errorf("invalid playbook revision version %d", version)
	}
	dir, err := s.revisionDir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("v%d.json", version)), nil
}

// archivePlaybookRevisionLocked saves the previous version before a custom
// playbook is updated and keeps only the newest revisions.
func (s *Store) archivePlaybookRevisionLocked(pb Playbook) error {
	path, err := s.revisionPath(pb.ID, pb.Version)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating playbook revisions directory: %w", err)
	}
	data, err := json.MarshalIndent(pb, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, append(data, '\n')); err != nil {
		return err
	}
	versions, err := s.listPlaybookRevisionsLocked(pb.ID)
	if err != nil {
		return err
	}
	for len(versions) > maxPlaybookRevisions {
		oldest := versions[0]
		oldPath, pathErr := s.revisionPath(pb.ID, oldest)
		if pathErr != nil {
			return pathErr
		}
		if removeErr := os.Remove(oldPath); removeErr != nil && !os.IsNotExist(removeErr) {
			return removeErr
		}
		versions = versions[1:]
	}
	return nil
}

func (s *Store) listPlaybookRevisionsLocked(id string) ([]int, error) {
	dir, err := s.revisionDir(id)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading playbook revisions: %w", err)
	}
	var versions []int
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.ToLower(entry.Name())
		if !strings.HasPrefix(name, "v") || !strings.HasSuffix(name, ".json") {
			continue
		}
		n, convErr := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "v"), ".json"))
		if convErr != nil || n <= 0 {
			continue
		}
		versions = append(versions, n)
	}
	sort.Ints(versions)
	return versions, nil
}

// ListPlaybookRevisions returns archived versions of a custom playbook in
// ascending order.
func (s *Store) ListPlaybookRevisions(id string) ([]int, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listPlaybookRevisionsLocked(id)
}

// RollbackCustomPlaybook restores an archived custom playbook version as a
// new version, preserving the current version in the revision archive so a
// rollback itself can be rolled back.
func (s *Store) RollbackCustomPlaybook(id string, version int) (Playbook, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	path, err := s.revisionPath(id, version)
	if err != nil {
		return Playbook{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Playbook{}, fmt.Errorf("playbook %q has no archived revision v%d", id, version)
		}
		return Playbook{}, fmt.Errorf("reading playbook revision: %w", err)
	}
	if len(data) > maxPlaybookFileBytes {
		return Playbook{}, fmt.Errorf("playbook revision file exceeds %d bytes", maxPlaybookFileBytes)
	}
	var restored Playbook
	if err := json.Unmarshal(data, &restored); err != nil {
		return Playbook{}, fmt.Errorf("parsing playbook revision v%d: %w", version, err)
	}
	restored.ID = id
	restored.Source = PlaybookSourceCustom
	saved, saveErr := s.saveCustomPlaybookLocked(restored)
	if saveErr != nil {
		return Playbook{}, saveErr
	}
	_ = s.appendAuditLocked(AuditEvent{Event: "playbook_rolled_back", Status: fmt.Sprintf("v%d", saved.Version), Detail: fmt.Sprintf("%s restored v%d as v%d", saved.ID, version, saved.Version)})
	return saved, nil
}
