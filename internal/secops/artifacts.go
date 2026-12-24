package secops

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxArtifactsPerRun = 12
	maxArtifactBytes   = 4 << 20
)

var artifactNameCleaner = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// ArtifactsDir returns the directory holding stored run artifacts.
func (s *Store) ArtifactsDir() string {
	return filepath.Join(s.Dir(), "artifacts")
}

// artifactPath validates a run id the same way runPath does.
func (s *Store) artifactDir(runID string) (string, error) {
	if runID == "" || strings.ContainsAny(runID, `/\..`) {
		return "", fmt.Errorf("invalid run id")
	}
	return filepath.Join(s.ArtifactsDir(), runID), nil
}

// SaveArtifact stores one artifact under .atlas/security/artifacts/<runID>
// and returns its metadata with a workspace-relative path and SHA-256 hash.
func (s *Store) SaveArtifact(runID string, data ArtifactData) (Artifact, error) {
	dir, err := s.artifactDir(runID)
	if err != nil {
		return Artifact{}, err
	}
	if len(data.Data) == 0 {
		return Artifact{}, fmt.Errorf("artifact is empty")
	}
	if len(data.Data) > maxArtifactBytes {
		return Artifact{}, fmt.Errorf("artifact %q exceeds %d bytes", data.Name, maxArtifactBytes)
	}
	safeKind := strings.Trim(artifactNameCleaner.ReplaceAllString(strings.ToLower(data.Kind), "-"), "-.")
	safeName := strings.Trim(artifactNameCleaner.ReplaceAllString(data.Name, "-"), "-.")
	if safeKind == "" {
		safeKind = "artifact"
	}
	if safeName == "" {
		safeName = "file.bin"
	}
	filename := safeKind + "-" + safeName
	absPath := filepath.Join(dir, filename)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Artifact{}, fmt.Errorf("creating artifact directory: %w", err)
	}
	if err := writeFileAtomic(absPath, data.Data); err != nil {
		return Artifact{}, fmt.Errorf("writing artifact: %w", err)
	}
	rel, relErr := filepath.Rel(s.root, absPath)
	if relErr != nil {
		rel = absPath
	}
	hash := HashString(string(data.Data))
	return Artifact{
		ID:        "A-" + hash[:10],
		Kind:      safeKind,
		Path:      filepath.ToSlash(rel),
		Summary:   truncateText(RedactSecrets(data.Summary), 500),
		Size:      int64(len(data.Data)),
		SHA256:    hash,
		CreatedAt: time.Now().UTC(),
	}, nil
}

// LoadArtifact reads one stored run artifact by its workspace-relative path.
// The path must stay inside the workspace artifacts directory.
func (s *Store) LoadArtifact(relPath string) ([]byte, error) {
	abs := filepath.Join(s.root, filepath.FromSlash(relPath))
	base := s.ArtifactsDir()
	rel, err := filepath.Rel(base, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("artifact path is outside the security artifacts directory")
	}
	return os.ReadFile(abs)
}
