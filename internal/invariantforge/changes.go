package invariantforge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codegraph"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/gitx"
)

// lineRange is an inclusive range of changed lines.
type lineRange struct{ Start, End int }

const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

var hunkRE = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// fileLanguage maps a source path to a language, or "" for files the forge
// does not mutate. Test files and the forge's own output are excluded.
func fileLanguage(rel string) Language {
	base := path.Base(rel)
	switch {
	case strings.HasSuffix(base, ".go"):
		if strings.HasSuffix(base, "_test.go") {
			return ""
		}
		return LangGo
	case strings.HasSuffix(base, ".py"):
		if strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py") || base == "conftest.py" || base == "setup.py" {
			return ""
		}
		return LangPython
	case strings.HasSuffix(base, ".ts") || strings.HasSuffix(base, ".tsx"):
		for _, s := range []string{".test.ts", ".spec.ts", ".test.tsx", ".spec.tsx", ".d.ts"} {
			if strings.HasSuffix(base, s) {
				return ""
			}
		}
		if strings.Contains(rel, "__tests__/") {
			return ""
		}
		return LangTS
	}
	return ""
}

// changedLines returns, per file, the lines added or modified relative to
// base. Untracked files count as changed throughout (End is -1).
func changedLines(ctx context.Context, root, base string, paths []string) (map[string][]lineRange, error) {
	if !gitx.IsRepository(ctx, root) {
		return nil, fmt.Errorf("%s is not a git repository; name the functions explicitly instead", root)
	}
	if base == "" {
		base = "HEAD"
	}
	if _, err := gitx.Run(ctx, root, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		if base == "HEAD" {
			base = emptyTree // A repository without commits: everything is new.
		} else {
			return nil, fmt.Errorf("unknown base revision %q", base)
		}
	}
	args := []string{"-c", "core.quotepath=false", "diff", "-U0", "--no-color", "--no-ext-diff", "--relative", base, "--"}
	args = append(args, paths...)
	out, err := gitx.Run(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	res := map[string][]lineRange{}
	cur := ""
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			p := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
			if p == "/dev/null" {
				cur = ""
				continue
			}
			cur = strings.TrimPrefix(p, "b/")
		case cur != "" && strings.HasPrefix(line, "@@"):
			m := hunkRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			if n == 0 {
				// A pure deletion: the line before the gap belongs to the
				// function that lost code.
				res[cur] = append(res[cur], lineRange{max(start, 1), max(start, 1)})
				continue
			}
			res[cur] = append(res[cur], lineRange{start, start + n - 1})
		}
	}
	untracked, err := gitx.Run(ctx, root, "-c", "core.quotepath=false", "ls-files", "--others", "--exclude-standard", "--")
	if err == nil {
		for _, p := range strings.Split(untracked, "\n") {
			p = strings.TrimSpace(p)
			if p == "" || !underPaths(p, paths) {
				continue
			}
			res[p] = []lineRange{{1, -1}}
		}
	}
	return res, nil
}

func underPaths(p string, paths []string) bool {
	if len(paths) == 0 {
		return true
	}
	for _, q := range paths {
		q = strings.TrimSuffix(filepath.ToSlash(q), "/")
		if p == q || strings.HasPrefix(p, q+"/") {
			return true
		}
	}
	return false
}

func intersects(f *Func, ranges []lineRange) bool {
	for _, r := range ranges {
		end := r.End
		if end < 0 {
			end = 1 << 30
		}
		if r.Start <= f.End && end >= f.Start {
			return true
		}
	}
	return false
}

// loaded holds parsed sources so a run parses each package or file once.
type loaded struct {
	root string
	pkgs map[string]*goPkg
}

func newLoaded(root string) *loaded { return &loaded{root: root, pkgs: map[string]*goPkg{}} }

func (l *loaded) goPkg(dir string) (*goPkg, error) {
	if p, ok := l.pkgs[dir]; ok {
		return p, nil
	}
	p, err := parseGoPackage(l.root, dir)
	if err != nil {
		return nil, err
	}
	l.pkgs[dir] = p
	return p, nil
}

// functionsInFile lists the functions of one source file.
func (l *loaded) functionsInFile(rel string) ([]*Func, error) {
	switch fileLanguage(rel) {
	case LangGo:
		p, err := l.goPkg(path.Dir(rel))
		if err != nil {
			return nil, err
		}
		var out []*Func
		for _, f := range p.funcs {
			if f.File == rel {
				out = append(out, f)
			}
		}
		return out, nil
	case LangPython:
		data, err := os.ReadFile(filepath.Join(l.root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		return parsePythonFuncs(rel, string(data)), nil
	case LangTS:
		data, err := os.ReadFile(filepath.Join(l.root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		return parseTSFuncs(rel, string(data)), nil
	}
	return nil, nil
}

// detectChanged maps the git diff to the functions it touches.
func (l *loaded) detectChanged(ctx context.Context, opts Options) ([]*Func, error) {
	ranges, err := changedLines(ctx, l.root, opts.Base, opts.Paths)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(ranges))
	for p := range ranges {
		if fileLanguage(p) != "" {
			files = append(files, p)
		}
	}
	sort.Strings(files)
	var out []*Func
	for _, p := range files {
		fns, err := l.functionsInFile(p)
		if err != nil {
			return nil, err
		}
		for _, f := range fns {
			if intersects(f, ranges[p]) {
				out = append(out, f)
			}
		}
	}
	return out, nil
}

// findNamed resolves explicit function specs: "Name", "Recv.Name" or
// "path/file.go:Name".
func (l *loaded) findNamed(specs []string, paths []string) ([]*Func, error) {
	var files []string
	err := filepath.WalkDir(l.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(l.root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "vendor" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if fileLanguage(rel) != "" && underPaths(rel, paths) {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []*Func
	for _, spec := range specs {
		file, name := "", spec
		if i := strings.LastIndex(spec, ":"); i > 0 {
			file, name = filepath.ToSlash(spec[:i]), spec[i+1:]
		}
		found := false
		for _, rel := range files {
			if file != "" && rel != file {
				continue
			}
			fns, err := l.functionsInFile(rel)
			if err != nil {
				continue // An unparsable file cannot contain the function.
			}
			for _, f := range fns {
				if f.Name == name || f.Bare == name {
					out = append(out, f)
					found = true
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("function %q not found", spec)
		}
	}
	return out, nil
}

// goCallers lists callers of f inside its package using the code graph.
func goCallers(ctx context.Context, pkg *goPkg, f *Func, root string) []string {
	var sources []codegraph.Source
	if data, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		sources = append(sources, codegraph.Source{Path: "go.mod", Hash: sha256hex(data), Content: data})
	}
	for rel, data := range pkg.src {
		if len(data) > 64*1024 {
			return nil // The code graph refuses large files.
		}
		sources = append(sources, codegraph.Source{Path: rel, Hash: sha256hex(data), Content: data})
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].Path < sources[j].Path })
	graph, err := codegraph.BuildGo(ctx, root, sources)
	if err != nil {
		return nil
	}
	var id string
	names := map[string]string{}
	for _, n := range graph.Nodes {
		if n.Kind != "function" {
			continue
		}
		names[n.ID] = n.Symbol + " (" + n.Path + ")"
		if n.Path == f.File && n.StartLine == f.Start && n.Symbol == f.Bare {
			id = n.ID
		}
	}
	if id == "" {
		return nil
	}
	var out []string
	for _, e := range graph.Edges {
		if e.Kind == "calls" && e.To == id {
			if name, ok := names[e.From]; ok {
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

func sha256hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
