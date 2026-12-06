package autopsy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codegraph"
)

// MapFrames resolves incident stack frames to repository-relative paths and
// symbols using both the optional codegraph and repository file path matching.
// Non-repo frames (stdlib, vendor, node_modules, site-packages) remain
// InRepo=false.
func MapFrames(ctx context.Context, repoRoot string, graph *codegraph.CodeGraph, inc *Incident) error {
	if inc == nil || len(inc.Frames) == 0 {
		return nil
	}
	repoFiles, err := collectRepoFiles(ctx, repoRoot)
	if err != nil {
		return err
	}
	fileSet := make(map[string]bool, len(repoFiles))
	byBase := make(map[string][]string, len(repoFiles))
	for _, rel := range repoFiles {
		fileSet[rel] = true
		base := filepath.Base(rel)
		byBase[base] = append(byBase[base], rel)
	}

	nodesByPath := map[string][]codegraph.Node{}
	if graph != nil {
		for _, n := range graph.Nodes {
			p := filepath.ToSlash(strings.TrimPrefix(n.Path, "./"))
			nodesByPath[p] = append(nodesByPath[p], n)
		}
	}

	absRoot := ""
	if repoRoot != "" {
		if a, err := filepath.Abs(repoRoot); err == nil {
			absRoot = filepath.ToSlash(filepath.Clean(a))
		}
	}

	for i := range inc.Frames {
		f := &inc.Frames[i]
		if isExternalFrame(f.File, f.Function) {
			continue
		}
		mapped := matchFramePath(f.File, absRoot, fileSet, byBase)
		if mapped == "" && graph != nil && f.Function != "" {
			mapped = matchFrameViaCodeGraph(f.Function, f.Line, graph)
		}
		if mapped != "" {
			f.RepoPath = mapped
			f.InRepo = true
			if sym := findSymbolAtLine(nodesByPath[mapped], f.Line, f.Function); sym != "" {
				f.Symbol = sym
			}
		}
	}

	// Recompute signature now that in-repo frames are resolved.
	inc.Signature = BuildSignature(*inc)
	return nil
}

// BuildGoCodeGraph builds a bounded Go codegraph for repoRoot so frame mapping
// can resolve Go symbols and line ranges directly from AST/type info.
func BuildGoCodeGraph(ctx context.Context, repoRoot string) (*codegraph.CodeGraph, error) {
	if repoRoot == "" {
		return nil, nil
	}
	var sources []codegraph.Source
	const maxFiles = 250
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if d.IsDir() {
			if skipRepoDir(slash) {
				return filepath.SkipDir
			}
			return nil
		}
		if slash != "go.mod" && !strings.HasSuffix(slash, ".go") {
			return nil
		}
		if len(sources) >= maxFiles {
			return filepath.SkipAll
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(data)
		sources = append(sources, codegraph.Source{
			Path:    slash,
			Hash:    hex.EncodeToString(sum[:]),
			Content: data,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, nil
	}
	g, err := codegraph.BuildGo(ctx, repoRoot, sources)
	if err != nil {
		return nil, err
	}
	return &g, nil
}

func collectRepoFiles(ctx context.Context, repoRoot string) ([]string, error) {
	if repoRoot == "" {
		return nil, nil
	}
	var files []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil || rel == "." {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if d.IsDir() {
			if skipRepoDir(slash) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			files = append(files, slash)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func skipRepoDir(slash string) bool {
	base := filepath.Base(slash)
	switch base {
	case ".git", ".atlas", "node_modules", "vendor", ".venv", "venv", "__pycache__", "target", "dist", "build":
		return true
	}
	return false
}

func isExternalFrame(file, fn string) bool {
	norm := strings.ToLower(strings.ReplaceAll(file, "\\", "/"))
	externalMarkers := []string{
		"/node_modules/",
		"/site-packages/",
		"/dist-packages/",
		"/vendor/",
		"/go/src/runtime/",
		"/go/pkg/mod/",
		"node:internal/",
		"<frozen ",
		"java.base/",
	}
	for _, marker := range externalMarkers {
		if strings.Contains(norm, marker) {
			return true
		}
	}
	if strings.HasPrefix(fn, "runtime.") || strings.HasPrefix(fn, "testing.") {
		return true
	}
	return false
}

func matchFramePath(rawFile, absRoot string, fileSet map[string]bool, byBase map[string][]string) string {
	if rawFile == "" {
		return ""
	}
	norm := filepath.ToSlash(strings.TrimSpace(rawFile))
	norm = strings.TrimPrefix(norm, "file://")
	norm = strings.TrimPrefix(norm, "./")

	// 1. Direct relative match.
	if fileSet[norm] {
		return norm
	}

	// 2. Strip local repo root prefix (case-insensitive on Windows paths).
	if absRoot != "" {
		if rel, ok := trimPathPrefix(norm, absRoot); ok && fileSet[rel] {
			return rel
		}
	}

	// 3. Suffix matching for container/CI prefixes like /app/internal/foo.go
	// or /workspace/src/main.py. Try longest suffix first.
	parts := strings.Split(norm, "/")
	for i := 1; i < len(parts); i++ {
		candidate := strings.Join(parts[i:], "/")
		if fileSet[candidate] {
			return candidate
		}
	}

	// 4. Unique basename match (only when unambiguous in the repo).
	base := filepath.Base(norm)
	if matches := byBase[base]; len(matches) == 1 {
		return matches[0]
	}

	// 5. Best suffix overlap among candidates sharing the basename.
	if matches := byBase[base]; len(matches) > 1 {
		best := ""
		bestScore := 0
		tied := false
		for _, cand := range matches {
			score := commonTrailingSegments(norm, cand)
			switch {
			case score > bestScore:
				bestScore = score
				best = cand
				tied = false
			case score == bestScore && score > 0:
				tied = true
			}
		}
		if best != "" && bestScore >= 2 && !tied {
			return best
		}
	}
	return ""
}

func trimPathPrefix(path, prefix string) (string, bool) {
	p := strings.TrimRight(prefix, "/") + "/"
	if len(path) > len(p) && strings.EqualFold(path[:len(p)], p) {
		return strings.TrimPrefix(path[len(p):], "/"), true
	}
	return "", false
}

func commonTrailingSegments(a, b string) int {
	sa := strings.Split(strings.Trim(a, "/"), "/")
	sb := strings.Split(strings.Trim(b, "/"), "/")
	score := 0
	for ia, ib := len(sa)-1, len(sb)-1; ia >= 0 && ib >= 0; ia, ib = ia-1, ib-1 {
		if sa[ia] != sb[ib] {
			break
		}
		score++
	}
	return score
}

func matchFrameViaCodeGraph(fn string, line int, graph *codegraph.CodeGraph) string {
	shortFn := lastSymbolToken(fn)
	if shortFn == "" {
		return ""
	}
	var best string
	for _, n := range graph.Nodes {
		if !strings.EqualFold(lastSymbolToken(n.Symbol), shortFn) {
			continue
		}
		if line > 0 && n.StartLine > 0 && n.EndLine >= n.StartLine && line >= n.StartLine && line <= n.EndLine {
			return filepath.ToSlash(strings.TrimPrefix(n.Path, "./"))
		}
		if best == "" {
			best = filepath.ToSlash(strings.TrimPrefix(n.Path, "./"))
		}
	}
	return best
}

func findSymbolAtLine(nodes []codegraph.Node, line int, fn string) string {
	if len(nodes) == 0 {
		return ""
	}
	var best codegraph.Node
	bestSpan := 1<<30 - 1
	for _, n := range nodes {
		if line > 0 && n.StartLine > 0 && n.EndLine >= n.StartLine && line >= n.StartLine && line <= n.EndLine {
			span := n.EndLine - n.StartLine
			if span < bestSpan {
				bestSpan = span
				best = n
			}
		}
	}
	if best.Symbol != "" {
		return best.Symbol
	}
	shortFn := lastSymbolToken(fn)
	for _, n := range nodes {
		if shortFn != "" && strings.EqualFold(lastSymbolToken(n.Symbol), shortFn) {
			return n.Symbol
		}
	}
	return ""
}

func lastSymbolToken(sym string) string {
	sym = strings.TrimSpace(sym)
	if sym == "" {
		return ""
	}
	if idx := strings.LastIndexAny(sym, "./:"); idx >= 0 && idx+1 < len(sym) {
		return sym[idx+1:]
	}
	return sym
}
