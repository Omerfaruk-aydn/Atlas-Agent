package speccore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Drift kinds.
const (
	DriftUnverified = "unverified"
	DriftChanged    = "changed"
	DriftMissing    = "missing"
	DriftAdded      = "added"
)

// DriftItem is one way a specification no longer matches the workspace or has
// never been verified for its current definition.
type DriftItem struct {
	RequirementID string `json:"requirement_id,omitempty"`
	Path          string `json:"path,omitempty"`
	Kind          string `json:"kind"`
	Detail        string `json:"detail"`
}

// DriftReport is the deterministic comparison between a specification's latest
// verification and the current linked files.
type DriftReport struct {
	SpecID     string      `json:"spec_id"`
	Version    int         `json:"version"`
	Status     Status      `json:"status"`
	Digest     string      `json:"digest"`
	Verified   bool        `json:"verified"`
	VerifiedAt int64       `json:"verified_at,omitempty"`
	Unverified bool        `json:"unverified"`
	Stale      bool        `json:"stale"`
	Files      int         `json:"files_checked"`
	Items      []DriftItem `json:"items,omitempty"`
}

// Fingerprints hashes every existing file under the specification's linked
// requirement paths. Keys are project-relative slash paths; the result is
// empty for a specification with no linked files.
func Fingerprints(root string, s *Spec) (map[string]string, error) {
	if s == nil {
		return nil, fmt.Errorf("specification is required")
	}
	paths := map[string]bool{}
	for _, req := range s.Requirements {
		for _, raw := range req.Paths {
			clean := normalizePath(raw)
			if clean == "" || pathProblem(clean) != "" {
				continue
			}
			paths[clean] = true
		}
	}
	out := map[string]string{}
	for rel := range paths {
		files, err := filesUnder(root, rel)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if _, seen := out[file]; seen {
				continue
			}
			hash, err := hashFile(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return nil, err
			}
			out[file] = hash
			if len(out) > MaxFingerprintFiles {
				return nil, fmt.Errorf("specification links more than %d files; narrow the linked paths", MaxFingerprintFiles)
			}
		}
	}
	return out, nil
}

// filesUnder expands one linked path into project-relative file paths. A
// missing path yields no files; a file yields itself.
func filesUnder(root, rel string) ([]string, error) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(abs)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() {
			return []string{rel}, nil
		}
		return nil, nil
	}
	var files []string
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if path != abs && skipFingerprintDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		relPath, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(relPath))
		if len(files) > MaxFingerprintFiles {
			return fmt.Errorf("linked path %s contains more than %d files; narrow the path", rel, MaxFingerprintFiles)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func skipFingerprintDir(name string) bool {
	switch name {
	case ".git", ".atlas", "node_modules", ".venv", "venv", "__pycache__", ".next", ".cache":
		return true
	}
	return false
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// Drift compares the current linked files against the latest verification for
// the current definition digest.
func Drift(root string, s *Spec) (DriftReport, error) {
	if s == nil {
		return DriftReport{}, fmt.Errorf("specification is required")
	}
	report := DriftReport{
		SpecID: s.ID, Version: s.Version, Status: s.Status, Digest: s.Digest,
	}
	verification, ok := s.LatestVerification(s.Digest)
	if !ok {
		report.Unverified = true
		report.Items = append(report.Items, DriftItem{
			Kind:   DriftUnverified,
			Detail: fmt.Sprintf("specification %s v%d has no verification recorded for digest %s", s.ID, s.Version, ShortDigest(s.Digest)),
		})
		return report, nil
	}
	report.Verified = true
	report.VerifiedAt = verification.At
	current, err := Fingerprints(root, s)
	if err != nil {
		return DriftReport{}, err
	}
	report.Files = len(current)

	owners := requirementPathOwners(s)
	oldKeys := sortedKeys(verification.Fingerprints)
	for _, path := range oldKeys {
		where := ownerOf(owners, path)
		cur, exists := current[path]
		if !exists {
			report.Items = append(report.Items, DriftItem{
				RequirementID: where,
				Path:          path,
				Kind:          DriftMissing,
				Detail:        fmt.Sprintf("%s existed at verification and is now missing", path),
			})
			continue
		}
		if cur != verification.Fingerprints[path] {
			report.Items = append(report.Items, DriftItem{
				RequirementID: where,
				Path:          path,
				Kind:          DriftChanged,
				Detail:        fmt.Sprintf("%s changed after verification; re-verify or revise the specification", path),
			})
		}
	}
	for _, path := range sortedKeys(current) {
		if _, ok := verification.Fingerprints[path]; ok {
			continue
		}
		report.Items = append(report.Items, DriftItem{
			RequirementID: ownerOf(owners, path),
			Path:          path,
			Kind:          DriftAdded,
			Detail:        fmt.Sprintf("%s was added under a linked path after verification; re-verify or revise the specification", path),
		})
	}
	report.Stale = len(report.Items) > 0
	return report, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// requirementPathOwners maps each requirement to its linked paths, most
// specific first, so drift items can name the owning requirement.
func requirementPathOwners(s *Spec) []struct {
	RequirementID string
	Path          string
} {
	var out []struct {
		RequirementID string
		Path          string
	}
	for _, req := range s.Requirements {
		for _, raw := range req.Paths {
			clean := normalizePath(raw)
			if clean == "" {
				continue
			}
			out = append(out, struct {
				RequirementID string
				Path          string
			}{RequirementID: req.ID, Path: clean})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Path) > len(out[j].Path) })
	return out
}

func ownerOf(owners []struct {
	RequirementID string
	Path          string
}, file string,
) string {
	for _, owner := range owners {
		if file == owner.Path || strings.HasPrefix(file, owner.Path+"/") {
			return owner.RequirementID
		}
	}
	return ""
}

// RenderDrift renders a drift report as readable lines.
func RenderDrift(report DriftReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "spec %s v%d [%s] digest=%s\n", report.SpecID, report.Version, report.Status, ShortDigest(report.Digest))
	switch {
	case report.Unverified:
		b.WriteString("verification: none for the current definition\n")
	case report.Stale:
		fmt.Fprintf(&b, "verification: recorded at %s (%d linked files); %d drift item(s)\n", formatUnix(report.VerifiedAt), report.Files, len(report.Items))
	default:
		fmt.Fprintf(&b, "verification: recorded at %s (%d linked files); no drift\n", formatUnix(report.VerifiedAt), report.Files)
	}
	for _, item := range report.Items {
		if item.RequirementID != "" {
			fmt.Fprintf(&b, "- [%s] %s (%s): %s\n", item.Kind, item.Path, item.RequirementID, item.Detail)
		} else if item.Path != "" {
			fmt.Fprintf(&b, "- [%s] %s: %s\n", item.Kind, item.Path, item.Detail)
		} else {
			fmt.Fprintf(&b, "- [%s] %s\n", item.Kind, item.Detail)
		}
	}
	return b.String()
}
