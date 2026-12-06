package proof

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// gitTimeout bounds one git invocation.
const gitTimeout = 2 * time.Minute

// ErrNotRepository is returned when the directory is not in a git work tree.
var ErrNotRepository = errors.New("not a git repository")

func runGit(ctx context.Context, dir string, env []string, stdin io.Reader, args ...string) ([]byte, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, errors.New("git is not installed or not on PATH")
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_PAGER=cat",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"LC_ALL=C",
		"LANG=C",
		"NO_COLOR=1",
	)
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(strings.ToLower(msg), "not a git repository") {
			return nil, ErrNotRepository
		}
		if msg == "" {
			return nil, fmt.Errorf("git %s: %w", args[0], err)
		}
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("git %s: %s", args[0], msg)
	}
	return stdout.Bytes(), nil
}

func gitString(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := runGit(ctx, dir, nil, nil, args...)
	return strings.TrimSpace(string(out)), err
}

// Toplevel returns the absolute root of the work tree containing dir.
func Toplevel(ctx context.Context, dir string) (string, error) {
	root, err := gitString(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if root == "" {
		return "", ErrNotRepository
	}
	return filepath.Clean(filepath.FromSlash(root)), nil
}

// objectFormat returns "sha1" or "sha256".
func objectFormat(ctx context.Context, root string) string {
	format, err := gitString(ctx, root, "rev-parse", "--show-object-format")
	if err != nil || format == "" {
		return "sha1"
	}
	return format
}

// ResolveBase turns a revision into a commit id. With mergeBase set and a
// revision other than HEAD, the result is the merge base of the revision
// and HEAD, which is what a pull request's diff is measured against.
func ResolveBase(ctx context.Context, root, ref string, mergeBase bool) (string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	commit, err := gitString(ctx, root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || commit == "" {
		return "", fmt.Errorf("base revision %q does not name a commit", ref)
	}
	if !mergeBase || ref == "HEAD" {
		return commit, nil
	}
	head, err := gitString(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || head == "" {
		return commit, nil
	}
	mb, err := gitString(ctx, root, "merge-base", commit, head)
	if err != nil || mb == "" {
		return "", fmt.Errorf("no merge base between %s and HEAD", ref)
	}
	return mb, nil
}

// commitExists reports whether the object database has the commit.
func commitExists(ctx context.Context, root, commit string) bool {
	_, err := runGit(ctx, root, nil, nil, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// excludeSpecs turns repository paths into exclusion pathspecs.
func excludeSpecs(exclude []string) []string {
	specs := make([]string, 0, len(exclude))
	for _, path := range exclude {
		specs = append(specs, ":(top,literal,exclude)"+path)
	}
	return specs
}

// isExcludedPath reports whether a slash-separated repository path equals or
// lives inside any excluded path.
func isExcludedPath(path string, exclude []string) bool {
	path = strings.Trim(filepath.ToSlash(path), "/")
	for _, ex := range exclude {
		ex = strings.Trim(filepath.ToSlash(ex), "/")
		if ex == "" {
			continue
		}
		if path == ex || strings.HasPrefix(path, ex+"/") {
			return true
		}
	}
	return false
}

// WorkingTree records the working tree, tracked and untracked files alike
// (ignored files and the excluded paths left out), as a git tree object and
// returns its id. It works on a copy of the index, so the user's index,
// HEAD and files are never touched. The same files always give the same
// tree id, on any machine and in any clone.
func WorkingTree(ctx context.Context, root string, exclude []string) (string, error) {
	indexPath, err := gitString(ctx, root, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(root, filepath.FromSlash(indexPath))
	}
	tmpDir, err := os.MkdirTemp("", "atlas-proof-index-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	tmpIndex := filepath.Join(tmpDir, "index")
	// Starting from the real index lets git reuse its stat cache instead of
	// hashing every file again. Without one (a fresh repository) the file
	// must not exist at all: git rejects an empty index file.
	indexExists := false
	if data, readErr := os.ReadFile(indexPath); readErr == nil {
		if err := os.WriteFile(tmpIndex, data, 0o600); err != nil {
			return "", err
		}
		indexExists = true
	}
	env := []string{"GIT_INDEX_FILE=" + tmpIndex}
	if indexExists {
		if len(exclude) > 0 {
			// Remove any tracked files under excluded paths first so
			// "git add -u" never touches them and the tree never depends
			// on them.
			rmArgs := []string{"rm", "-r", "--cached", "--quiet", "--ignore-unmatch", "--"}
			for _, path := range exclude {
				rmArgs = append(rmArgs, ":(top,literal)"+path)
			}
			if _, err := runGit(ctx, root, env, nil, rmArgs...); err != nil {
				return "", err
			}
		}
		// Stage modifications and deletions of tracked files without using
		// exclude pathspecs, which git rejects when an excluded path is
		// also listed in .gitignore.
		if _, err := runGit(ctx, root, env, nil, "add", "-u", "--", "."); err != nil {
			return "", err
		}
	}
	// List untracked, non-ignored files and stage those outside exclude via
	// update-index so .gitignore rules and excluded paths never conflict and
	// excluded directories (such as .atlas/) are never hashed.
	others, err := runGit(ctx, root, env, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	var toAdd bytes.Buffer
	for _, entry := range bytes.Split(others, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		rel := string(entry)
		if strings.HasSuffix(rel, "/") || isExcludedPath(rel, exclude) {
			continue
		}
		toAdd.WriteString(rel)
		toAdd.WriteByte(0)
	}
	if toAdd.Len() > 0 {
		if _, err := runGit(ctx, root, env, &toAdd, "update-index", "--add", "-z", "--stdin"); err != nil {
			return "", err
		}
	}
	out, err := runGit(ctx, root, env, nil, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ChangedFiles lists the paths that differ between two tree-ish objects,
// renames reported as a deletion plus an addition.
func ChangedFiles(ctx context.Context, root, from, to string, exclude []string) ([]File, error) {
	args := append([]string{"diff-tree", "-r", "-z", "--no-renames", "--raw", "--no-commit-id", from, to, "--", "."}, excludeSpecs(exclude)...)
	out, err := runGit(ctx, root, nil, nil, args...)
	if err != nil {
		return nil, err
	}
	return parseRawDiff(string(out))
}

// parseRawDiff reads "git diff-tree -z --raw" output: for each change a
// ":srcmode dstmode srcsha dstsha status" record and the path, each
// NUL-terminated.
func parseRawDiff(out string) ([]File, error) {
	parts := strings.Split(out, "\x00")
	var files []File
	for i := 0; i < len(parts); i++ {
		meta := parts[i]
		if meta == "" {
			continue
		}
		if !strings.HasPrefix(meta, ":") || i+1 >= len(parts) {
			return nil, fmt.Errorf("unexpected diff-tree output %q", meta)
		}
		fields := strings.Fields(strings.TrimPrefix(meta, ":"))
		if len(fields) < 5 {
			return nil, fmt.Errorf("unexpected diff-tree record %q", meta)
		}
		i++
		path := parts[i]
		f := File{Path: path}
		zero := strings.Trim(fields[2], "0") == ""
		dstZero := strings.Trim(fields[3], "0") == ""
		if !zero {
			f.BaseBlob = fields[2]
		}
		if !dstZero {
			f.Blob = fields[3]
			f.Mode = fields[1]
		}
		switch fields[4][:1] {
		case "A":
			f.Status = "added"
		case "D":
			f.Status = "deleted"
		case "T":
			f.Status = "type_changed"
		default:
			f.Status = "modified"
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// blobContent reads one blob.
func blobContent(ctx context.Context, root, blob string) ([]byte, error) {
	return runGit(ctx, root, nil, nil, "cat-file", "blob", blob)
}

// treeDirBlobs lists the regular files directly inside dir ("" for the
// root) of a tree-ish, keyed by base name.
func treeDirBlobs(ctx context.Context, root, treeish, dir string) (map[string]string, error) {
	args := []string{"ls-tree", "-z", treeish}
	if dir != "" && dir != "." {
		args = append(args, "--", dir+"/")
	}
	out, err := runGit(ctx, root, nil, nil, args...)
	if err != nil {
		return nil, err
	}
	blobs := map[string]string{}
	for _, record := range strings.Split(string(out), "\x00") {
		meta, path, ok := strings.Cut(record, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		blobs[filepath.Base(filepath.FromSlash(path))] = fields[2]
	}
	return blobs, nil
}

// addedLines returns the line numbers, in the new version, of lines added
// or changed in path between two tree-ish objects.
func addedLines(ctx context.Context, root, from, to, path string) ([]int, error) {
	out, err := runGit(ctx, root, nil, nil, "diff-tree", "-p", "-U0", "--no-color", "--no-ext-diff", from, to, "--", ":(top,literal)"+path)
	if err != nil {
		return nil, err
	}
	var lines []int
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(line, "@@ ") {
			continue
		}
		// "@@ -a,b +c,d @@": the new range is the second token.
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.HasPrefix(fields[2], "+") {
			continue
		}
		start, count := parseRange(strings.TrimPrefix(fields[2], "+"))
		for n := start; n < start+count; n++ {
			lines = append(lines, n)
		}
	}
	return lines, nil
}

func parseRange(spec string) (int, int) {
	startText, countText, hasCount := strings.Cut(spec, ",")
	start, err := strconv.Atoi(startText)
	if err != nil {
		return 0, 0
	}
	count := 1
	if hasCount {
		if count, err = strconv.Atoi(countText); err != nil {
			return 0, 0
		}
	}
	return start, count
}
