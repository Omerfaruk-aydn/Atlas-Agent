package supplychain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Limits for reading a skill or mode from disk. Going over one is an error:
// an item that cannot be fully hashed cannot be pinned, so it stays blocked.
const (
	maxTreeFiles     = 5000
	maxTreeBytes     = 256 << 20
	maxModeFileBytes = 4 << 20
)

// skippedDirs are not part of a skill: version control data and
// dependency or cache directories that tools regenerate.
var skippedDirs = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".venv": true}

// skippedFiles are file-manager droppings.
var skippedFiles = map[string]bool{".DS_Store": true, "Thumbs.db": true}

// TreeFile is one file of a skill or mode.
type TreeFile struct {
	// Path is relative to the item root, slash separated.
	Path string
	Hash string
	Size int64
	// Kind selects the scanner rules for the file.
	Kind Kind
	// Text is the content of a text file, cut at maxScanBytes.
	Text string
	// Binary marks a file with NUL bytes; it is hashed but not scanned.
	Binary bool
	// Truncated is set when Text is shorter than the file.
	Truncated bool
	// Symlink is the link target when the entry is a symbolic link. Links
	// are never followed.
	Symlink string
	// EscapesRoot is set when a symlink points outside the item.
	EscapesRoot bool
}

// Tree is the on-disk content of a skill or mode.
type Tree struct {
	Kind  ItemKind
	Name  string
	Root  string
	Files []TreeFile
}

// Hash is the digest over every file path and digest.
func (t Tree) Hash() string {
	files := slices.Clone(t.Files)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	var b bytes.Buffer
	fmt.Fprintf(&b, "v%d\n%s\n", canonicalVersion, t.Kind)
	for _, f := range files {
		fmt.Fprintf(&b, "%s\x00%s\n", f.Path, f.Hash)
	}
	return Digest(b.Bytes())
}

// Pin converts the tree into its ledger entry.
func (t Tree) Pin(displayPath string) ItemPin {
	files := make(map[string]FilePin, len(t.Files))
	for _, f := range t.Files {
		files[f.Path] = FilePin{Hash: f.Hash, Size: f.Size}
	}
	return ItemPin{Path: displayPath, Hash: t.Hash(), Files: files}
}

var scriptExts = map[string]bool{
	".sh": true, ".bash": true, ".zsh": true, ".fish": true, ".ps1": true, ".psm1": true, ".bat": true, ".cmd": true,
	".py": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".rb": true, ".pl": true, ".php": true,
	".lua": true, ".go": true, ".rs": true, ".java": true, ".cs": true, ".vbs": true, ".r": true,
}

func classifyFile(rel string, head []byte) Kind {
	if scriptExts[strings.ToLower(path.Ext(rel))] || bytes.HasPrefix(head, []byte("#!")) {
		return KindScript
	}
	return KindSkillDoc
}

// ReadSkillTree reads every file of the skill directory dir. Symbolic
// links are recorded, not followed.
func ReadSkillTree(name, dir string) (Tree, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Tree{}, fmt.Errorf("resolve skill directory: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return Tree{}, fmt.Errorf("stat skill directory: %w", err)
	}
	if !info.IsDir() {
		return Tree{}, fmt.Errorf("%s is not a directory", dir)
	}
	t := Tree{Kind: ItemSkill, Name: name, Root: root}
	var total int64
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if d.IsDir() {
			if skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if skippedFiles[d.Name()] {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !SafeRelPath(rel) {
			return fmt.Errorf("file name %q is not a safe relative path", rel)
		}
		if len(t.Files) >= maxTreeFiles {
			return fmt.Errorf("more than %d files", maxTreeFiles)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			tf, err := symlinkEntry(root, p, rel)
			if err != nil {
				return err
			}
			t.Files = append(t.Files, tf)
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", rel)
		}
		tf, err := readTreeFile(p, rel, &total)
		if err != nil {
			return err
		}
		t.Files = append(t.Files, tf)
		return nil
	})
	if walkErr != nil {
		return Tree{}, fmt.Errorf("read skill %s: %w", name, walkErr)
	}
	sort.Slice(t.Files, func(i, j int) bool { return t.Files[i].Path < t.Files[j].Path })
	return t, nil
}

func symlinkEntry(root, p, rel string) (TreeFile, error) {
	target, err := os.Readlink(p)
	if err != nil {
		return TreeFile{}, err
	}
	resolved := target
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(p), target)
	}
	relTarget, err := filepath.Rel(root, filepath.Clean(resolved))
	escapes := err != nil || relTarget == ".." || strings.HasPrefix(relTarget, ".."+string(filepath.Separator)) || filepath.IsAbs(relTarget)
	return TreeFile{
		Path: rel, Symlink: target, EscapesRoot: escapes,
		Hash: Digest([]byte("symlink:" + filepath.ToSlash(target))),
		Kind: KindSkillDoc,
	}, nil
}

func readTreeFile(p, rel string, total *int64) (TreeFile, error) {
	f, err := os.Open(p)
	if err != nil {
		return TreeFile{}, err
	}
	defer f.Close()
	h := sha256.New()
	var head []byte
	var text bytes.Buffer
	buf := make([]byte, 64<<10)
	var size int64
	binary := false
	for {
		n, err := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			h.Write(chunk)
			size += int64(n)
			*total += int64(n)
			if *total > maxTreeBytes {
				return TreeFile{}, fmt.Errorf("more than %d bytes in total", maxTreeBytes)
			}
			if len(head) < 8000 {
				head = append(head, chunk[:min(n, 8000-len(head))]...)
			}
			if text.Len() < maxScanBytes {
				text.Write(chunk[:min(n, maxScanBytes-text.Len())])
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return TreeFile{}, err
		}
	}
	binary = bytes.IndexByte(head, 0) >= 0
	tf := TreeFile{
		Path: rel, Size: size, Hash: HashPrefix + hex.EncodeToString(h.Sum(nil)),
		Kind: classifyFile(rel, head), Binary: binary,
	}
	if !binary {
		tf.Text = text.String()
		tf.Truncated = size > int64(text.Len())
	}
	return tf, nil
}

// ReadModeFile reads a single mode (subagent) definition file.
func ReadModeFile(name, file string) (Tree, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return Tree{}, fmt.Errorf("stat mode file: %w", err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(file)
		if err != nil {
			return Tree{}, fmt.Errorf("resolve mode file: %w", err)
		}
		file = resolved
		if info, err = os.Stat(file); err != nil {
			return Tree{}, err
		}
	}
	if !info.Mode().IsRegular() {
		return Tree{}, fmt.Errorf("%s is not a regular file", file)
	}
	if info.Size() > maxModeFileBytes {
		return Tree{}, fmt.Errorf("mode file %s is larger than %d bytes", file, maxModeFileBytes)
	}
	var total int64
	rel := filepath.Base(file)
	tf, err := readTreeFile(file, rel, &total)
	if err != nil {
		return Tree{}, err
	}
	tf.Kind = KindModeFile
	return Tree{Kind: ItemMode, Name: name, Root: filepath.Dir(file), Files: []TreeFile{tf}}, nil
}

// ScanTree scans every file of a skill or mode.
func ScanTree(t Tree) []Finding {
	// Files are scanned in parallel: the rules are read-only and a large
	// skill (bundled schemas, data) takes seconds on one core. Results are
	// joined in file order, so the output does not depend on scheduling.
	perFile := make([][]Finding, len(t.Files))
	var wg sync.WaitGroup
	limit := make(chan struct{}, max(1, runtime.GOMAXPROCS(0)))
	for i := range t.Files {
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer func() { <-limit; wg.Done() }()
			perFile[i] = scanTreeFile(t.Files[i])
		}()
	}
	wg.Wait()
	var out []Finding
	for _, found := range perFile {
		out = append(out, found...)
	}
	return dedupe(out)
}

// scanTreeFile scans one file of a tree.
func scanTreeFile(f TreeFile) []Finding {
	var out []Finding
	{
		add := func(id string, sev Severity, msg string) {
			out = append(out, Finding{
				RuleID: id, Severity: sev, Message: msg, Location: f.Path,
				Span: Span{Line: 1, Column: 1}, digest: textDigest(f.Hash),
			})
		}
		switch {
		case f.Symlink != "":
			if f.EscapesRoot {
				add("symlink-escape", SeverityHigh, fmt.Sprintf("Symbolic link points outside the item (%s); its content can change without this item changing.", f.Symlink))
			} else {
				add("symlink", SeverityLow, fmt.Sprintf("Symbolic link to %s.", f.Symlink))
			}
		case f.Binary:
			add("binary-file", SeverityLow, "Binary file; its content cannot be reviewed here.")
		default:
			out = append(out, ScanText(f.Text, f.Kind, f.Path)...)
			if f.Truncated {
				add("file-truncated", SeverityMedium, fmt.Sprintf("File is %d bytes; only the first %d were scanned.", f.Size, maxScanBytes))
			}
		}
	}
	return dedupe(out)
}
