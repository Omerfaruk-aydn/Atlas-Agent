package engineering

import (
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const maxImportsPerFile = 64

var (
	reJSImportFrom = regexp.MustCompile(`(?m)^\s*(?:import|export)\s+(?:type\s+)?(?:[^'"\r\n;]*?\bfrom\s+)?['"]([^'"]+)['"]`)
	reJSCallImport = regexp.MustCompile(`(?:require|import)\(\s*['"]([^'"]+)['"]\s*\)`)
)

func extractFileImports(ext string, data []byte) []string {
	switch ext {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte":
		return extractJSImports(string(data))
	case ".py":
		return extractPythonImports(string(data))
	case ".rs":
		return extractRustImports(string(data))
	default:
		return nil
	}
}

func appendUniqueImport(dst []string, seen map[string]bool, imp string) []string {
	imp = strings.TrimSpace(imp)
	if imp == "" || seen[imp] || len(dst) >= maxImportsPerFile {
		return dst
	}
	seen[imp] = true
	return append(dst, imp)
}

func extractJSImports(src string) []string {
	var out []string
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{reJSImportFrom, reJSCallImport} {
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			if len(m) >= 2 {
				out = appendUniqueImport(out, seen, m[1])
			}
		}
	}
	return out
}

func extractPythonImports(src string) []string {
	var out []string
	seen := map[string]bool{}
	for line := range strings.SplitSeq(src, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "from "); ok {
			fields := strings.Fields(rest)
			if len(fields) >= 2 && fields[1] == "import" {
				out = appendUniqueImport(out, seen, fields[0])
				// Capture "from . import mod" sub-imports as ".mod".
				if strings.Trim(fields[0], ".") == "" {
					imported := strings.SplitSeq(strings.Join(fields[2:], " "), ",")
					for part := range imported {
						name := strings.Fields(strings.TrimSpace(part))
						if len(name) > 0 && name[0] != "(" && name[0] != "*" {
							out = appendUniqueImport(out, seen, fields[0]+strings.Trim(name[0], "()"))
						}
					}
				}
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, "import "); ok {
			for part := range strings.SplitSeq(rest, ",") {
				fields := strings.Fields(strings.TrimSpace(part))
				if len(fields) > 0 {
					out = appendUniqueImport(out, seen, fields[0])
				}
			}
		}
	}
	return out
}

func extractRustImports(src string) []string {
	var out []string
	seen := map[string]bool{}
	for line := range strings.SplitSeq(src, "\n") {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimPrefix(line, "pub ")
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "mod "); ok {
			if modName, ended := strings.CutSuffix(strings.TrimSpace(rest), ";"); ended {
				out = appendUniqueImport(out, seen, "mod:"+strings.TrimSpace(modName))
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, "use "); ok {
			rest = strings.TrimSuffix(strings.TrimSpace(rest), ";")
			if idx := strings.Index(rest, " as "); idx >= 0 {
				rest = rest[:idx]
			}
			if idx := strings.IndexByte(rest, '{'); idx >= 0 {
				rest = strings.TrimSuffix(strings.TrimSpace(rest[:idx]), "::")
			}
			out = appendUniqueImport(out, seen, strings.TrimSpace(rest))
		}
	}
	return out
}

func stripJSExt(p string) string {
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte"} {
		if trimmed, ok := strings.CutSuffix(p, ext); ok {
			return trimmed
		}
	}
	return p
}

func cleanSlashPath(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	p = strings.TrimPrefix(p, "./")
	return p
}

// ReverseDependents returns sorted project file paths (capped at limit) whose
// recorded imports reference any of targets across Go, TS/JS, Python or Rust.
func (m ProjectMap) ReverseDependents(targets []string, limit int) []string {
	if limit <= 0 {
		limit = 16
	}
	targetExact := map[string]bool{}
	goDirs := map[string]bool{}
	jsStems := map[string]bool{}
	pyStems := map[string]bool{}
	pyDotted := map[string]bool{}
	rustStems := map[string]bool{}
	rustModsByDir := map[string]bool{}

	for _, t := range targets {
		norm := cleanSlashPath(t)
		if norm == "" || norm == "." {
			continue
		}
		targetExact[norm] = true
		ext := strings.ToLower(path.Ext(norm))
		switch ext {
		case ".go":
			dir := path.Dir(norm)
			if dir != "" && dir != "." {
				goDirs[dir] = true
			}
		case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte":
			stem := stripJSExt(norm)
			jsStems[norm] = true
			jsStems[stem] = true
			if dirStem, isIndex := strings.CutSuffix(stem, "/index"); isIndex && dirStem != "" {
				jsStems[dirStem] = true
			}
		case ".py":
			stem := strings.TrimSuffix(norm, ".py")
			if dirStem, isInit := strings.CutSuffix(stem, "/__init__"); isInit && dirStem != "" {
				stem = dirStem
			}
			pyStems[norm] = true
			pyStems[stem] = true
			dotted := strings.ReplaceAll(stem, "/", ".")
			pyDotted[dotted] = true
			if trimmed, ok := strings.CutPrefix(dotted, "src."); ok {
				pyDotted[trimmed] = true
			}
		case ".rs":
			stem := strings.TrimSuffix(norm, ".rs")
			dir := path.Dir(norm)
			base := path.Base(stem)
			if base == "mod" && dir != "" && dir != "." {
				modParent := path.Dir(dir)
				modName := path.Base(dir)
				rustModsByDir[modParent+"\x00"+modName] = true
				rustStems[strings.ReplaceAll(strings.TrimPrefix(dir, "src/"), "/", "::")] = true
			} else {
				rustModsByDir[dir+"\x00"+base] = true
				rustStems[strings.ReplaceAll(strings.TrimPrefix(stem, "src/"), "/", "::")] = true
			}
		}
	}

	var dependents []string
	for _, f := range m.Files {
		if targetExact[f.Path] || len(f.Imports) == 0 {
			continue
		}
		ext := strings.ToLower(path.Ext(f.Path))
		fileDir := path.Dir(f.Path)
		matched := false
		for _, imp := range f.Imports {
			switch ext {
			case ".go":
				for dir := range goDirs {
					if imp == dir || strings.HasSuffix(imp, "/"+dir) {
						matched = true
						break
					}
				}
			case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte":
				if strings.HasPrefix(imp, "./") || strings.HasPrefix(imp, "../") {
					resolved := cleanSlashPath(path.Join(fileDir, imp))
					if jsStems[resolved] || jsStems[stripJSExt(resolved)] {
						matched = true
					}
				}
			case ".py":
				if strings.HasPrefix(imp, ".") {
					dots := 0
					for dots < len(imp) && imp[dots] == '.' {
						dots++
					}
					cur := fileDir
					for i := 1; i < dots; i++ {
						cur = path.Dir(cur)
					}
					modRel := strings.ReplaceAll(imp[dots:], ".", "/")
					resolved := cur
					if modRel != "" {
						resolved = cleanSlashPath(path.Join(cur, modRel))
					} else {
						resolved = cleanSlashPath(cur)
					}
					if pyStems[resolved] {
						matched = true
					}
				} else {
					for d := range pyDotted {
						if imp == d || strings.HasPrefix(imp, d+".") || strings.HasSuffix(imp, "."+d) || strings.HasSuffix(d, "."+imp) {
							matched = true
							break
						}
					}
				}
			case ".rs":
				if modName, isMod := strings.CutPrefix(imp, "mod:"); isMod {
					if rustModsByDir[fileDir+"\x00"+modName] {
						matched = true
					}
				} else if after, isCrate := strings.CutPrefix(imp, "crate::"); isCrate {
					for rs := range rustStems {
						if after == rs || strings.HasPrefix(after, rs+"::") {
							matched = true
							break
						}
					}
				}
			}
			if matched {
				break
			}
		}
		if matched {
			dependents = append(dependents, f.Path)
		}
	}
	sort.Strings(dependents)
	if len(dependents) > limit {
		return dependents[:limit]
	}
	return dependents
}
