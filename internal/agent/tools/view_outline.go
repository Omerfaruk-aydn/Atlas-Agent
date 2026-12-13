package tools

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	maxOutlineFileBytes = 2 << 20
	maxOutlineEntries   = 300
)

var (
	reTSFuncDecl  = regexp.MustCompile(`^(?:export\s+(?:default\s+)?)?(?:async\s+)?function\b`)
	reTSTypeDecl  = regexp.MustCompile(`^(?:export\s+)?(?:abstract\s+)?(?:class|interface|type|enum)\s+([A-Za-z_$][\w$]*)`)
	reTSArrowDecl = regexp.MustCompile(`^(?:export\s+)?(?:const|let)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*=>`)
	reTSMethod    = regexp.MustCompile(`^(?:public|private|protected|static|async|readonly|override|\s)*(?:async\s+)?([A-Za-z_$][\w$]*)\s*\([^;]*\)\s*(?::\s*[^\{;]+)?\s*\{`)
	rePyDefDecl   = regexp.MustCompile(`^(\s*)(async\s+def|def|class)\s+([^\(:]+)`)
	reRustDecl    = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:unsafe\s+)?(fn|struct|enum|trait|impl|mod)\s+([^\{;]+)`)
)

// buildFileOutline extracts a structural summary (symbols + 1-based line ranges)
// for supported source/doc files without emitting function bodies.
func buildFileOutline(filePath string, data []byte) (string, int, bool) {
	totalLines := 0
	if len(data) > 0 {
		totalLines = bytes.Count(data, []byte{'\n'}) + 1
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".go":
		return buildGoOutline(data, totalLines)
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return buildJSOutline(data, totalLines)
	case ".py":
		return buildPythonOutline(data, totalLines)
	case ".rs":
		return buildRustOutline(data, totalLines)
	case ".md", ".markdown":
		return buildMarkdownOutline(data, totalLines)
	default:
		return "", totalLines, false
	}
}

func appendOutlineEntry(entries []string, entry string) ([]string, int) {
	if len(entries) >= maxOutlineEntries {
		return entries, 1
	}
	return append(entries, entry), 0
}

func finishOutline(header string, entries []string, omitted int, totalLines int) (string, int, bool) {
	if len(entries) == 0 {
		return "", totalLines, false
	}
	var b strings.Builder
	if header != "" {
		b.WriteString(header)
		b.WriteByte('\n')
	}
	b.WriteString(strings.Join(entries, "\n"))
	if omitted > 0 {
		fmt.Fprintf(&b, "\n... (+%d more symbols omitted)", omitted)
	}
	return b.String(), totalLines, true
}

func buildGoOutline(data []byte, totalLines int) (string, int, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", data, 0)
	if err != nil && file == nil {
		return "", totalLines, false
	}
	var (
		entries []string
		omitted int
	)
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			for _, spec := range d.Specs {
				start := fset.Position(spec.Pos()).Line
				end := fset.Position(spec.End()).Line
				switch s := spec.(type) {
				case *ast.TypeSpec:
					kind := "type"
					switch s.Type.(type) {
					case *ast.StructType:
						kind = "type struct"
					case *ast.InterfaceType:
						kind = "type interface"
					}
					var extra int
					entries, extra = appendOutlineEntry(entries, fmt.Sprintf("L%d-L%d: %s %s", start, end, kind, s.Name.Name))
					omitted += extra
				case *ast.ValueSpec:
					var names []string
					for _, n := range s.Names {
						if n.Name != "_" && (d.Tok == token.CONST || n.IsExported()) {
							names = append(names, n.Name)
						}
					}
					if len(names) > 0 {
						var extra int
						entries, extra = appendOutlineEntry(entries, fmt.Sprintf("L%d-L%d: %s %s", start, end, d.Tok.String(), strings.Join(names, ", ")))
						omitted += extra
					}
				}
			}
		case *ast.FuncDecl:
			start := fset.Position(d.Pos()).Line
			end := fset.Position(d.End()).Line
			sigOnly := *d
			sigOnly.Doc = nil
			sigOnly.Body = nil
			var buf bytes.Buffer
			if err := printer.Fprint(&buf, fset, &sigOnly); err == nil {
				sig := strings.Join(strings.Fields(buf.String()), " ")
				var extra int
				entries, extra = appendOutlineEntry(entries, fmt.Sprintf("L%d-L%d: %s", start, end, sig))
				omitted += extra
			}
		}
	}
	header := fmt.Sprintf("package %s (%d imports, %d lines)", file.Name.Name, len(file.Imports), totalLines)
	return finishOutline(header, entries, omitted, totalLines)
}

func lineEndByBraces(lines []string, startIdx int) int {
	depth := 0
	opened := false
	for i := startIdx; i < len(lines); i++ {
		for _, ch := range lines[i] {
			switch ch {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
				if opened && depth <= 0 {
					return i + 1
				}
			}
		}
	}
	if !opened {
		return startIdx + 1
	}
	return len(lines)
}

func buildJSOutline(data []byte, totalLines int) (string, int, bool) {
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var (
		entries []string
		omitted int
		depth   int
	)
	for i, raw := range lines {
		trim := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if trim != "" && !strings.HasPrefix(trim, "//") && !strings.HasPrefix(trim, "/*") && !strings.HasPrefix(trim, "*") {
			isDecl := depth == 0 && (reTSFuncDecl.MatchString(trim) || reTSTypeDecl.MatchString(trim) || reTSArrowDecl.MatchString(trim))
			isMethod := depth == 1 && reTSMethod.MatchString(trim) && !strings.HasPrefix(trim, "if") && !strings.HasPrefix(trim, "for") && !strings.HasPrefix(trim, "while") && !strings.HasPrefix(trim, "switch")
			if isDecl || isMethod {
				endLine := lineEndByBraces(lines, i)
				sig := strings.TrimSpace(strings.TrimSuffix(strings.Split(trim, "{")[0], "=>"))
				prefix := ""
				if isMethod {
					prefix = "  "
				}
				var extra int
				entries, extra = appendOutlineEntry(entries, fmt.Sprintf("%sL%d-L%d: %s", prefix, i+1, endLine, clipLine(sig)))
				omitted += extra
			}
		}
		depth += strings.Count(raw, "{") - strings.Count(raw, "}")
		if depth < 0 {
			depth = 0
		}
	}
	return finishOutline(fmt.Sprintf("module outline (%d lines)", totalLines), entries, omitted, totalLines)
}

func pythonBlockEnd(lines []string, startIdx int, baseIndent int) int {
	last := startIdx + 1
	for i := startIdx + 1; i < len(lines); i++ {
		raw := strings.TrimSuffix(lines[i], "\r")
		trim := strings.TrimSpace(raw)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		if indent <= baseIndent {
			return last
		}
		last = i + 1
	}
	return last
}

func buildPythonOutline(data []byte, totalLines int) (string, int, bool) {
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var (
		entries []string
		omitted int
	)
	for i, raw := range lines {
		clean := strings.TrimSuffix(raw, "\r")
		m := rePyDefDecl.FindStringSubmatch(clean)
		if len(m) != 4 {
			continue
		}
		indent := len(m[1])
		endLine := pythonBlockEnd(lines, i, indent)
		sig := strings.TrimSpace(clean)
		sig = strings.TrimSuffix(sig, ":")
		prefix := ""
		if indent > 0 {
			prefix = "  "
		}
		var extra int
		entries, extra = appendOutlineEntry(entries, fmt.Sprintf("%sL%d-L%d: %s", prefix, i+1, endLine, sig))
		omitted += extra
	}
	return finishOutline(fmt.Sprintf("python outline (%d lines)", totalLines), entries, omitted, totalLines)
}

func buildRustOutline(data []byte, totalLines int) (string, int, bool) {
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var (
		entries []string
		omitted int
		depth   int
	)
	for i, raw := range lines {
		trim := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if trim != "" && !strings.HasPrefix(trim, "//") && (depth <= 1) && reRustDecl.MatchString(trim) {
			endLine := lineEndByBraces(lines, i)
			sig := strings.TrimSpace(strings.TrimSuffix(strings.Split(trim, "{")[0], ";"))
			prefix := ""
			if depth == 1 {
				prefix = "  "
			}
			var extra int
			entries, extra = appendOutlineEntry(entries, fmt.Sprintf("%sL%d-L%d: %s", prefix, i+1, endLine, clipLine(sig)))
			omitted += extra
		}
		depth += strings.Count(raw, "{") - strings.Count(raw, "}")
		if depth < 0 {
			depth = 0
		}
	}
	return finishOutline(fmt.Sprintf("rust outline (%d lines)", totalLines), entries, omitted, totalLines)
}

func buildMarkdownOutline(data []byte, totalLines int) (string, int, bool) {
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var (
		entries []string
		omitted int
		inFence bool
	)
	for i, raw := range lines {
		trim := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if strings.HasPrefix(trim, "#") {
			hashes := len(trim) - len(strings.TrimLeft(trim, "#"))
			if hashes >= 1 && hashes <= 4 && len(trim) > hashes && trim[hashes] == ' ' {
				var extra int
				entries, extra = appendOutlineEntry(entries, fmt.Sprintf("L%d: %s", i+1, trim))
				omitted += extra
			}
		}
	}
	return finishOutline(fmt.Sprintf("markdown outline (%d lines)", totalLines), entries, omitted, totalLines)
}
