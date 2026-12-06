package invariantforge

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	maxCopyFiles = 50000
	maxCopyBytes = 512 << 20
)

// Directories never copied into a workspace.
var skipDirs = []string{".git", ".atlas", "node_modules", ".venv", "venv", "__pycache__", ".mypy_cache", ".pytest_cache", ".next", "coverage", "artifacts", "tmp"}

// workspace is a disposable copy of the project. Mutants are only ever
// written inside it, so the real tree cannot be left in a mutated state, no
// matter how the run ends.
type workspace struct {
	Dir string
}

// newWorkspace copies what a run of lang needs into a fresh directory below
// parent. For Go only the module files and the packages the target imports
// from the main module are copied; other languages get a filtered full copy.
func newWorkspace(ctx context.Context, root, parent string, lang Language, goPkgDir string) (*workspace, error) {
	if parent != "" {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp(parent, "atlas-forge-")
	if err != nil {
		return nil, err
	}
	ws := &workspace{Dir: dir}
	if err := ws.populate(ctx, root, lang, goPkgDir); err != nil {
		return nil, errors.Join(err, ws.Close())
	}
	return ws, nil
}

// Close removes the workspace. It is safe to call more than once.
func (w *workspace) Close() error {
	if w == nil || w.Dir == "" {
		return nil
	}
	err := os.RemoveAll(w.Dir)
	w.Dir = ""
	return err
}

func (w *workspace) populate(ctx context.Context, root string, lang Language, goPkgDir string) error {
	b := &copyBudget{}
	if lang == LangGo {
		if _, err := os.Stat(filepath.Join(root, "vendor", "modules.txt")); err != nil {
			if dirs, ok := goLocalPackageDirs(ctx, root, goPkgDir); ok {
				return w.copyGoDirs(root, dirs, b)
			}
		}
	}
	skip := slices.Clone(skipDirs)
	if lang == LangGo {
		skip = slices.DeleteFunc(skip, func(s string) bool { return s == "vendor" })
	} else {
		skip = append(skip, "vendor")
	}
	return copyTree(ctx, root, w.Dir, skip, b)
}

// goLocalPackageDirs lists the directories (relative to root, slash
// separated) of every main-module package that goPkgDir's tests depend on.
func goLocalPackageDirs(ctx context.Context, root, goPkgDir string) ([]string, bool) {
	if _, err := exec.LookPath("go"); err != nil {
		return nil, false
	}
	target := "."
	if goPkgDir != "" && goPkgDir != "." {
		target = "./" + goPkgDir
	}
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-test", "-f", "{{if .Module}}{{if .Module.Main}}{{.Dir}}{{end}}{{end}}", target)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, false
	}
	seen := map[string]bool{}
	var dirs []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		rel, err := filepath.Rel(absRoot, line)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, false
		}
		rel = filepath.ToSlash(rel)
		if !seen[rel] {
			seen[rel] = true
			dirs = append(dirs, rel)
		}
	}
	if len(dirs) == 0 {
		return nil, false
	}
	return dirs, true
}

func (w *workspace) copyGoDirs(root string, dirs []string, b *copyBudget) error {
	for _, f := range []string{"go.mod", "go.sum", "go.work", "go.work.sum"} {
		if err := copyFile(filepath.Join(root, f), filepath.Join(w.Dir, f), b, true); err != nil {
			return err
		}
	}
	selected := map[string]bool{}
	for _, d := range dirs {
		selected[d] = true
	}
	for _, d := range dirs {
		src := filepath.Join(root, filepath.FromSlash(d))
		dst := filepath.Join(w.Dir, filepath.FromSlash(d))
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		if err := copyPackageDir(src, dst, d, selected, b, d == "."); err != nil {
			return err
		}
	}
	return nil
}

// copyPackageDir copies a package directory: its files, plus subdirectories
// that are not packages of their own (testdata, embedded assets).
func copyPackageDir(src, dst, rel string, selected map[string]bool, b *copyBudget, isRoot bool) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if e.IsDir() {
			child := path.Join(rel, name)
			if rel == "." {
				child = name
			}
			if selected[child] || slices.Contains(skipDirs, name) || (isRoot && name != "testdata") {
				continue
			}
			if err := os.MkdirAll(filepath.Join(dst, name), 0o755); err != nil {
				return err
			}
			if err := copyPackageDir(filepath.Join(src, name), filepath.Join(dst, name), child, selected, b, false); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(filepath.Join(src, name), filepath.Join(dst, name), b, false); err != nil {
			return err
		}
	}
	return nil
}

type copyBudget struct {
	files int
	bytes int64
}

func copyFile(src, dst string, b *copyBudget, optional bool) error {
	info, err := os.Stat(src)
	if err != nil {
		if optional && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	b.files++
	b.bytes += info.Size()
	if b.files > maxCopyFiles || b.bytes > maxCopyBytes {
		return fmt.Errorf("project is too large to copy for mutation (over %d files or %d MiB); narrow the root", maxCopyFiles, maxCopyBytes>>20)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, info.Mode().Perm()|0o200)
}

func copyTree(ctx context.Context, root, dest string, skip []string, b *copyBudget) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel != "." && slices.Contains(skip, d.Name()) {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dest, rel), 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		return copyFile(p, filepath.Join(dest, rel), b, false)
	})
}

// write replaces a file inside the workspace, creating directories.
func (w *workspace) write(rel string, data []byte) error {
	p := filepath.Join(w.Dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

func (w *workspace) remove(rel string) error {
	err := os.Remove(filepath.Join(w.Dir, filepath.FromSlash(rel)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
