package agent

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

func snapshotProject(ctx context.Context, root string) (map[string]fileBaseline, error) {
	paths := []string{}
	var data []byte
	gitErr := error(fs.ErrNotExist)
	if hasGitAncestor(root) {
		cmd := exec.CommandContext(ctx, "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		cmd.Dir = root
		data, gitErr = cmd.Output()
	}
	if gitErr == nil {
		for _, p := range strings.Split(string(data), "\x00") {
			if p != "" {
				paths = append(paths, p)
			}
		}
	} else {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				if path != root && slices.Contains([]string{".git", ".atlas", "node_modules", "vendor", ".venv", "__pycache__"}, d.Name()) {
					return filepath.SkipDir
				}
				if path != root && hasNestedGitDir(path) {
					// A repository cloned into the workspace is an imported
					// snapshot, not an edit the request made. Track only its
					// working-tree changes so a pristine clone does not enter
					// the diff guard or the work plan gates.
					if dirty, err := nestedRepoDirtyPaths(ctx, path); err == nil {
						for _, rel := range dirty {
							p, relErr := filepath.Rel(root, filepath.Join(path, filepath.FromSlash(rel)))
							if relErr == nil {
								paths = append(paths, p)
							}
						}
						return filepath.SkipDir
					}
				}
				return nil
			}
			p, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			paths = append(paths, p)
			if len(paths) > 20000 {
				return fmt.Errorf("project snapshot file bound exceeded")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	var dirty map[string]bool
	if gitErr == nil && len(paths) > 200 {
		dirty = gitDirtyPaths(ctx, root)
	}
	out := map[string]fileBaseline{}
	var bytes int
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p = filepath.ToSlash(p)
		if workplan.IsAtlasPath(p) || strings.HasPrefix(p, ".git/") {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(p))
		info, err := os.Lstat(abs)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		var b fileBaseline
		if dirty != nil && !dirty[p] {
			// Clean tracked files in large git repositories use size+mtime
			// stamps instead of opening thousands of files synchronously.
			b = fileBaseline{
				existed: true,
				stamp:   fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano()),
			}
		} else {
			b = readBaseline(abs)
			if b.tooLarge {
				// Large outputs such as .blend or .glb files are tracked by size
				// and modification time instead of content; failing the whole
				// snapshot would leave every such task unverifiable.
				b.stamp = fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
			}
			bytes += len(b.content)
			if bytes > 64<<20 || len(out) >= 20000 {
				return nil, fmt.Errorf("project snapshot memory bound exceeded")
			}
		}
		out[abs] = b
	}
	return out, nil
}

// hasNestedGitDir reports whether dir is the root of its own git repository.
// The workspace itself is walked only when it has no git ancestor, so a
// nested repository here is an imported or cloned project.
func hasNestedGitDir(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// nestedRepoDirtyPaths lists the changed and untracked files of a nested
// repository relative to its root. A clean checkout returns no paths.
func nestedRepoDirtyPaths(ctx context.Context, dir string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	cmd.Dir = dir
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var out []string
	parts := strings.Split(string(data), "\x00")
	for i := 0; i < len(parts); i++ {
		entry := parts[i]
		if len(entry) < 4 {
			continue
		}
		out = append(out, filepath.ToSlash(entry[3:]))
		if entry[0] == 'R' || entry[0] == 'C' || entry[1] == 'R' || entry[1] == 'C' {
			if i+1 < len(parts) && parts[i+1] != "" {
				out = append(out, filepath.ToSlash(parts[i+1]))
				i++
			}
		}
	}
	return out, nil
}

func gitDirtyPaths(ctx context.Context, root string) map[string]bool {
	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain=v1", "-z")
	cmd.Dir = root
	data, err := cmd.Output()
	if err != nil {
		return nil
	}
	dirty := map[string]bool{}
	parts := strings.Split(string(data), "\x00")
	for i := 0; i < len(parts); i++ {
		entry := parts[i]
		if len(entry) < 4 {
			continue
		}
		path := filepath.ToSlash(entry[3:])
		dirty[path] = true
		if entry[0] == 'R' || entry[0] == 'C' || entry[1] == 'R' || entry[1] == 'C' {
			if i+1 < len(parts) && parts[i+1] != "" {
				dirty[filepath.ToSlash(parts[i+1])] = true
				i++
			}
		}
	}
	return dirty
}

func hasGitAncestor(root string) bool {
	for dir := filepath.Clean(root); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		if filepath.Dir(dir) == dir {
			return false
		}
	}
}

// beginProjectEvidence captures the current dirty tree, not HEAD, once per
// request. No pre-existing edit is attributed to this request.
func (a *sessionAgent) beginProjectEvidence(ctx context.Context, sessionID string) {
	if !a.completionGateActive() || a.workingDir == "" {
		return
	}
	l := a.evaluatorLedgerFor(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.projectBefore != nil {
		return
	}
	data, err := snapshotProject(ctx, a.ledgerRoot(l))
	if err != nil {
		l.projectError = err.Error()
		return
	}
	l.projectBefore = data
	l.projectLatest = data
}

func (a *sessionAgent) syncProjectEvidence(ctx context.Context, sessionID string) {
	l := a.evaluatorLedgerFor(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.projectBefore == nil {
		return
	}
	data, err := snapshotProject(ctx, a.ledgerRoot(l))
	if err != nil {
		l.projectError = err.Error()
		return
	}
	changed := map[string]bool{}
	for p, b := range l.projectLatest {
		if now, ok := data[p]; !ok || now.changedFrom(b) {
			changed[p] = true
		}
	}
	for p, b := range data {
		if old, ok := l.projectLatest[p]; !ok || b.changedFrom(old) {
			changed[p] = true
		}
	}
	if len(changed) > 0 {
		l.seq++
		l.lastEdit = l.seq
		l.changed = true
		if l.baselines == nil {
			l.baselines = map[string]fileBaseline{}
		}
		for p := range changed {
			if _, ok := l.baselines[p]; !ok {
				l.baselines[p] = l.projectBefore[p]
			}
			// A path that cannot be made relative to the root is kept
			// absolute: an empty name would make the root folder itself
			// look like a changed file.
			rel := p
			if r, err := filepath.Rel(absRoot(a.ledgerRoot(l)), absRoot(p)); err == nil {
				rel = r
			}
			rel = filepath.ToSlash(rel)
			if !slices.Contains(l.files, rel) {
				l.files = append(l.files, rel)
			}
		}
	}
	l.projectLatest = data
}
