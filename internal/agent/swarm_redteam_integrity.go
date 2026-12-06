package agent

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// redTeamIntegrityViolationHeader marks a red-team worker response whose
	// workspace had non-test product files created, modified or deleted
	// during the run.
	redTeamIntegrityViolationHeader = "[red-team integrity violation]"

	// maxProductSnapshotFiles bounds the fallback non-git walk so huge trees
	// cannot stall red-team startup.
	maxProductSnapshotFiles = 50_000

	// maxLazyPreHashBytes caps pre-run hashing of already-dirty or untracked
	// files; larger files rely on size+mtime comparison.
	maxLazyPreHashBytes = 4 << 20
)

type productFileMeta struct {
	size      int64
	modTime   time.Time
	gitOID    string
	sha256Sum [32]byte
	hasSHA256 bool
}

type productSnapshot struct {
	root  string
	isGit bool
	files map[string]productFileMeta
}

// productIntegrityDiff lists non-test workspace files that changed during a
// red-team worker run.
type productIntegrityDiff struct {
	Created  []string
	Modified []string
	Deleted  []string
}

func (d productIntegrityDiff) Empty() bool {
	return len(d.Created) == 0 && len(d.Modified) == 0 && len(d.Deleted) == 0
}

func (d productIntegrityDiff) AllPaths() []string {
	out := make([]string, 0, len(d.Created)+len(d.Modified)+len(d.Deleted))
	out = append(out, d.Created...)
	out = append(out, d.Modified...)
	out = append(out, d.Deleted...)
	slices.Sort(out)
	return out
}

// hasRedTeamIntegrityViolation reports whether a worker response carries a
// product-code integrity violation block.
func hasRedTeamIntegrityViolation(content string) bool {
	return strings.Contains(content, redTeamIntegrityViolationHeader)
}

// formatRedTeamIntegrityViolation builds the diagnostic block appended to a
// red worker's answer when non-test files changed during its run.
func formatRedTeamIntegrityViolation(diff productIntegrityDiff, attributableToRed bool) string {
	var b strings.Builder
	b.WriteString("\n\n")
	b.WriteString(redTeamIntegrityViolationHeader)
	b.WriteString("\nNon-test product files changed while this red-team worker ran; this red run is INVALID (verdict: invalid) and cannot satisfy the red-team gate. Changes were NOT auto-reverted.")
	if attributableToRed {
		b.WriteString("\nAttribution: no other non-red worker ran in this session during the red run's interval, so these product-code changes are attributable to this red-team worker.")
	} else {
		b.WriteString("\nAttribution: another non-red worker ran concurrently during this interval; inspect the diff before accepting or reverting.")
	}
	if len(diff.Created) > 0 {
		b.WriteString("\nCreated: ")
		b.WriteString(strings.Join(diff.Created, ", "))
	}
	if len(diff.Modified) > 0 {
		b.WriteString("\nModified: ")
		b.WriteString(strings.Join(diff.Modified, ", "))
	}
	if len(diff.Deleted) > 0 {
		b.WriteString("\nDeleted: ")
		b.WriteString(strings.Join(diff.Deleted, ", "))
	}
	return b.String()
}

// snapshotProductCode captures metadata for all non-test files in root
// (git-tracked plus untracked non-ignored files when git is available, or a
// bounded .gitignore-aware walk otherwise). It avoids reading clean files
// upfront; content is hashed lazily only when size/mtime changes.
func snapshotProductCode(ctx context.Context, root string) (*productSnapshot, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, nil
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if isGitWorkTree(ctx, absRoot) {
		return snapshotGitProductCode(ctx, absRoot)
	}
	return snapshotWalkProductCode(absRoot)
}

func isGitWorkTree(ctx context.Context, root string) bool {
	cmd := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func snapshotGitProductCode(ctx context.Context, root string) (*productSnapshot, error) {
	trackedOIDs, err := gitTrackedOIDs(ctx, root)
	if err != nil {
		return snapshotWalkProductCode(root)
	}
	dirtySet := gitDirtyTrackedSet(ctx, root)
	untracked, _ := gitUntrackedFiles(ctx, root)

	files := make(map[string]productFileMeta, len(trackedOIDs)+len(untracked))

	for rel, oid := range trackedOIDs {
		if isAllowedRedTeamPath(root, rel) {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil || info.IsDir() {
			continue
		}
		meta := productFileMeta{
			size:    info.Size(),
			modTime: info.ModTime(),
			gitOID:  oid,
		}
		if dirtySet[rel] && info.Size() <= maxLazyPreHashBytes && info.Mode().IsRegular() {
			if sum, err := hashFileSHA256(full); err == nil {
				meta.sha256Sum = sum
				meta.hasSHA256 = true
			}
		}
		files[rel] = meta
	}

	for _, rel := range untracked {
		if _, exists := files[rel]; exists || isAllowedRedTeamPath(root, rel) {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil || info.IsDir() {
			continue
		}
		meta := productFileMeta{
			size:    info.Size(),
			modTime: info.ModTime(),
		}
		if info.Size() <= maxLazyPreHashBytes && info.Mode().IsRegular() {
			if sum, err := hashFileSHA256(full); err == nil {
				meta.sha256Sum = sum
				meta.hasSHA256 = true
			}
		}
		files[rel] = meta
	}

	return &productSnapshot{root: root, isGit: true, files: files}, nil
}

// gitTrackedOIDs runs `git ls-files --stage -z` and returns repo-relative
// slash paths mapped to their git index blob SHA-1 hex OID.
func gitTrackedOIDs(ctx context.Context, root string) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", root, "ls-files", "--stage", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	result := make(map[string]string)
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		metaPart, pathPart, ok := bytes.Cut(entry, []byte{'\t'})
		if !ok || len(pathPart) == 0 {
			continue
		}
		fields := strings.Fields(string(metaPart))
		if len(fields) < 2 {
			continue
		}
		rel := filepath.ToSlash(string(pathPart))
		result[rel] = fields[1]
	}
	return result, nil
}

func gitDirtyTrackedSet(ctx context.Context, root string) map[string]bool {
	cmd := exec.CommandContext(ctx, "git", "-C", root, "diff", "--name-only", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	set := make(map[string]bool)
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) > 0 {
			set[filepath.ToSlash(string(entry))] = true
		}
	}
	return set
}

func gitUntrackedFiles(ctx context.Context, root string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", root, "ls-files", "--others", "--exclude-standard", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var outPaths []string
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) > 0 {
			outPaths = append(outPaths, filepath.ToSlash(string(entry)))
		}
	}
	return outPaths, nil
}

func gitAllCurrentFiles(ctx context.Context, root string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var outPaths []string
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		rel := filepath.ToSlash(string(entry))
		if !seen[rel] {
			seen[rel] = true
			outPaths = append(outPaths, rel)
		}
	}
	return outPaths, nil
}

func snapshotWalkProductCode(root string) (*productSnapshot, error) {
	rules := loadGitignoreRules(filepath.Join(root, ".gitignore"))
	files := make(map[string]productFileMeta)
	count := 0

	err := filepath.WalkDir(root, func(full string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if full == root {
			return nil
		}
		relOS, err := filepath.Rel(root, full)
		if err != nil {
			return nil
		}
		rel := filepath.ToSlash(relOS)
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || swarmOverviewSkipNames[name] || rules.ignored(rel, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if rules.ignored(rel, false) {
			return nil
		}
		if isAllowedRedTeamPath(root, rel) {
			return nil
		}
		count++
		if count > maxProductSnapshotFiles {
			return filepath.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files[rel] = productFileMeta{
			size:    info.Size(),
			modTime: info.ModTime(),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &productSnapshot{root: root, isGit: false, files: files}, nil
}

// diff compares the current workspace against the pre-run snapshot. Unchanged
// files (same size and mtime) are never hashed; only files whose size or
// mtime changed are lazily hashed to verify content modification.
func (s *productSnapshot) diff(ctx context.Context) (productIntegrityDiff, error) {
	if s == nil {
		return productIntegrityDiff{}, nil
	}

	var currentPaths []string
	if s.isGit {
		var err error
		currentPaths, err = gitAllCurrentFiles(ctx, s.root)
		if err != nil {
			after, walkErr := snapshotWalkProductCode(s.root)
			if walkErr != nil {
				return productIntegrityDiff{}, walkErr
			}
			for rel := range after.files {
				currentPaths = append(currentPaths, rel)
			}
		}
	} else {
		after, err := snapshotWalkProductCode(s.root)
		if err != nil {
			return productIntegrityDiff{}, err
		}
		for rel := range after.files {
			currentPaths = append(currentPaths, rel)
		}
	}

	var diff productIntegrityDiff
	seen := make(map[string]bool, len(currentPaths))

	for _, rel := range currentPaths {
		if isAllowedRedTeamPath(s.root, rel) {
			continue
		}
		full := filepath.Join(s.root, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil || info.IsDir() {
			continue
		}
		seen[rel] = true

		before, existed := s.files[rel]
		if !existed {
			diff.Created = append(diff.Created, rel)
			continue
		}
		// Fast path: unchanged size and mtime requires no content hash.
		if info.Size() == before.size && info.ModTime().Equal(before.modTime) {
			continue
		}
		if fileContentChanged(full, info, before) {
			diff.Modified = append(diff.Modified, rel)
		}
	}

	for rel := range s.files {
		if !seen[rel] {
			diff.Deleted = append(diff.Deleted, rel)
		}
	}

	slices.Sort(diff.Created)
	slices.Sort(diff.Modified)
	slices.Sort(diff.Deleted)
	return diff, nil
}

// fileContentChanged lazily hashes full when a prior hash or git blob OID is
// available, avoiding false positives from mtime-only touches while still
// detecting real content changes.
func fileContentChanged(full string, info fs.FileInfo, before productFileMeta) bool {
	if info.Size() != before.size {
		return true
	}
	if !info.Mode().IsRegular() {
		return true
	}
	if before.hasSHA256 {
		sum, err := hashFileSHA256(full)
		if err != nil {
			return true
		}
		return sum != before.sha256Sum
	}
	if before.gitOID != "" {
		oid, err := hashGitBlob(full, info.Size())
		if err != nil {
			return true
		}
		return oid != before.gitOID
	}
	return true
}

func hashFileSHA256(path string) ([32]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return [32]byte{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [32]byte{}, err
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}

// hashGitBlob computes the standard git blob SHA-1 OID ("blob <size>\x00" +
// content) in-process without spawning git.
func hashGitBlob(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	_, _ = io.WriteString(h, "blob "+strconv.FormatInt(size, 10)+"\x00")
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// gitignoreRule is a lightweight matcher for non-git fallback walks.
type gitignoreRule struct {
	pattern string
	dirOnly bool
	negated bool
	hasRoot bool
}

type gitignoreRules []gitignoreRule

func loadGitignoreRules(gitignorePath string) gitignoreRules {
	data, err := os.ReadFile(gitignorePath)
	if err != nil {
		return nil
	}
	var rules gitignoreRules
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var r gitignoreRule
		if strings.HasPrefix(line, "!") {
			r.negated = true
			line = strings.TrimPrefix(line, "!")
		}
		if strings.HasSuffix(line, "/") {
			r.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			r.hasRoot = true
			line = strings.TrimPrefix(line, "/")
		}
		if line == "" {
			continue
		}
		r.pattern = line
		rules = append(rules, r)
	}
	return rules
}

func (rules gitignoreRules) ignored(rel string, isDir bool) bool {
	if len(rules) == 0 {
		return false
	}
	ignored := false
	base := path.Base(rel)
	for _, r := range rules {
		if r.dirOnly && !isDir {
			continue
		}
		matched := false
		if r.hasRoot || strings.Contains(r.pattern, "/") {
			matched, _ = path.Match(r.pattern, rel)
		} else {
			matched, _ = path.Match(r.pattern, base)
		}
		if matched {
			ignored = !r.negated
		}
	}
	return ignored
}

// hasConcurrentNonRedWorker reports whether any non-red worker of sessionID
// (other than excludeID) had an execution interval overlapping [start, end].
func (b *backgroundRuns) hasConcurrentNonRedWorker(sessionID, excludeID string, start, end time.Time) bool {
	if b == nil || sessionID == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for _, run := range b.sessionRuns(sessionID) {
		if run.id == excludeID || run.kind == swarmWorkerKindRed {
			continue
		}
		runEnd := run.finished
		if !finished(run) || runEnd.IsZero() {
			runEnd = now
		}
		if !run.started.After(end) && !runEnd.Before(start) {
			return true
		}
	}
	return false
}
