package tools

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	globGroupThreshold       = 25
	maxGrepMatchesPerFile    = 15
	grepFileCapMinTotalCount = 25
	defaultWebMaxChars       = 24_000
)

var lockfileNames = map[string]bool{
	"package-lock.json": true,
	"pnpm-lock.yaml":    true,
	"yarn.lock":         true,
	"go.sum":            true,
	"cargo.lock":        true,
	"poetry.lock":       true,
	"uv.lock":           true,
	"composer.lock":     true,
	"gemfile.lock":      true,
}

var generatedSuffixes = []string{
	".pb.go",
	"_generated.go",
	".gen.go",
	".min.js",
	".min.css",
	".js.map",
	".css.map",
	".snap",
}

// isGeneratedOrLockfilePath reports whether p is a lockfile or generated
// artifact whose raw unified diff patch should be collapsed when scanning a
// whole-repo diff.
func isGeneratedOrLockfilePath(p string) bool {
	base := strings.ToLower(filepath.Base(p))
	if lockfileNames[base] {
		return true
	}
	for _, suf := range generatedSuffixes {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	return false
}

// compactGlobPaths groups file lists by directory once len(files) reaches
// globGroupThreshold, avoiding repeated path prefixes while keeping small lists
// flat and readable.
func compactGlobPaths(files []string) string {
	if len(files) < globGroupThreshold {
		return strings.Join(files, "\n")
	}

	type dirGroup struct {
		dir   string
		names []string
	}
	byDir := make(map[string]*dirGroup)
	var dirs []string

	for _, f := range files {
		slash := filepath.ToSlash(f)
		dir := path.Dir(slash)
		base := path.Base(slash)
		g, ok := byDir[dir]
		if !ok {
			g = &dirGroup{dir: dir}
			byDir[dir] = g
			dirs = append(dirs, dir)
		}
		g.names = append(g.names, base)
	}
	sort.Strings(dirs)

	var b strings.Builder
	for i, d := range dirs {
		if i > 0 {
			b.WriteByte('\n')
		}
		g := byDir[d]
		fmt.Fprintf(&b, "%s/ (%d): %s", g.dir, len(g.names), strings.Join(g.names, ", "))
	}
	return b.String()
}

var webBoilerplateMarkers = []string{
	"skip to main content",
	"skip to content",
	"accept all cookies",
	"accept cookies",
	"cookie preferences",
	"manage cookies",
	"privacy policy | terms of service",
	"all rights reserved",
}

// cleanFetchedWebContent strips common navigation/cookie boilerplate, collapses
// excessive blank lines, and (when query is provided) prioritizes paragraphs
// relevant to the query.
func cleanFetchedWebContent(content, query string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = defaultWebMaxChars
	}
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	cleaned := make([]string, 0, len(lines))
	blankRun := 0

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			blankRun++
			if blankRun <= 2 {
				cleaned = append(cleaned, "")
			}
			continue
		}
		lower := strings.ToLower(trimmed)
		skip := false
		if len(trimmed) < 120 {
			for _, m := range webBoilerplateMarkers {
				if strings.Contains(lower, m) {
					skip = true
					break
				}
			}
		}
		if skip {
			continue
		}
		blankRun = 0
		cleaned = append(cleaned, line)
	}

	joined := strings.TrimSpace(strings.Join(cleaned, "\n"))
	qTerms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(qTerms) > 0 && len(joined) > maxChars {
		paras := strings.Split(joined, "\n\n")
		var matched []string
		for _, p := range paras {
			pl := strings.ToLower(p)
			hits := 0
			for _, term := range qTerms {
				if len(term) >= 2 && strings.Contains(pl, term) {
					hits++
				}
			}
			if hits > 0 {
				matched = append(matched, p)
			}
		}
		if len(matched) > 0 {
			focused := strings.Join(matched, "\n\n")
			if len(focused) > maxChars {
				focused = validUTF8Prefix(focused, maxChars) + "\n\n[truncated to relevant excerpts]"
			}
			return focused
		}
	}

	if len(joined) > maxChars {
		return validUTF8Prefix(joined, maxChars) + "\n\n[truncated to stay within context budget]"
	}
	return joined
}
