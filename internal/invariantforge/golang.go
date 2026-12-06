package invariantforge

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// goFunc is the parsed syntax behind a Go Func.
type goFunc struct {
	decl    *ast.FuncDecl
	pkg     *goPkg
	generic bool
}

// goPkg is a parsed Go package directory.
type goPkg struct {
	Dir    string // Slash-separated, relative to the root.
	Name   string
	fset   *token.FileSet
	files  map[string]*ast.File // Keyed by slash-separated relative path.
	src    map[string][]byte
	idents map[string]bool
	named  map[string]ast.Expr
	funcs  []*Func
}

var goBasicTypes = map[string]bool{
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"float32": true, "float64": true, "string": true, "bool": true,
	"byte": true, "rune": true,
}

// parseGoPackage parses every .go file directly inside dir.
func parseGoPackage(root, dirRel string) (*goPkg, error) {
	abs := filepath.Join(root, filepath.FromSlash(dirRel))
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	p := &goPkg{
		Dir:    dirRel,
		fset:   token.NewFileSet(),
		files:  map[string]*ast.File{},
		src:    map[string][]byte{},
		idents: map[string]bool{},
		named:  map[string]ast.Expr{},
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(abs, name))
		if err != nil {
			return nil, err
		}
		rel := path.Join(dirRel, name)
		f, err := parser.ParseFile(p.fset, rel, data, parser.SkipObjectResolution)
		if err != nil {
			if strings.HasSuffix(name, "_test.go") {
				continue // A broken test file must not block analysis of the code.
			}
			return nil, fmt.Errorf("parse %s: %w", rel, err)
		}
		// Files of the external test package live in a different scope.
		if strings.HasSuffix(f.Name.Name, "_test") {
			continue
		}
		if p.Name == "" || !strings.HasSuffix(name, "_test.go") {
			p.Name = f.Name.Name
		}
		p.files[rel] = f
		p.src[rel] = data
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					p.idents[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.TypeSpec:
						p.idents[s.Name.Name] = true
						if s.TypeParams == nil && s.Assign == token.NoPos {
							p.named[s.Name.Name] = s.Type
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							p.idents[n.Name] = true
						}
					}
				}
			}
		}
	}
	if len(p.files) == 0 {
		return nil, fmt.Errorf("no Go files in %s", dirRel)
	}
	for rel, f := range p.files {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				p.funcs = append(p.funcs, p.newFunc(rel, fd))
			}
		}
	}
	sort.Slice(p.funcs, func(i, j int) bool {
		a, b := p.funcs[i], p.funcs[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Start < b.Start
	})
	return p, nil
}

func (p *goPkg) newFunc(rel string, fd *ast.FuncDecl) *Func {
	fn := &Func{
		Lang:     LangGo,
		File:     rel,
		Bare:     fd.Name.Name,
		Name:     fd.Name.Name,
		Start:    p.fset.Position(fd.Pos()).Line,
		End:      p.fset.Position(fd.End()).Line,
		StartOff: p.fset.Position(fd.Pos()).Offset,
		EndOff:   p.fset.Position(fd.End()).Offset,
		Exported: fd.Name.IsExported(),
		go_:      &goFunc{decl: fd, pkg: p, generic: fd.Type.TypeParams != nil},
	}
	recvText := ""
	if fd.Recv != nil && len(fd.Recv.List) == 1 {
		t := fd.Recv.List[0].Type
		if star, ok := t.(*ast.StarExpr); ok {
			fn.PtrRecv = true
			t = star.X
		}
		switch x := t.(type) {
		case *ast.Ident:
			fn.Recv = x.Name
		default:
			fn.go_.generic = true // Generic receivers are not generated for.
			fn.Recv = types.ExprString(t)
		}
		fn.Name = fn.Recv + "." + fd.Name.Name
		recvText = "(" + types.ExprString(fd.Recv.List[0].Type) + ") "
	}
	fn.Signature = "func " + recvText + fd.Name.Name + strings.TrimPrefix(types.ExprString(fd.Type), "func")
	i := 0
	for _, f := range fd.Type.Params.List {
		typ := types.ExprString(f.Type)
		if len(f.Names) == 0 {
			fn.Params = append(fn.Params, Param{Name: fmt.Sprintf("_p%d", i), Type: typ})
			i++
			continue
		}
		for _, n := range f.Names {
			fn.Params = append(fn.Params, Param{Name: n.Name, Type: typ})
			i++
		}
	}
	if fd.Type.Results != nil {
		for _, f := range fd.Type.Results.List {
			n := max(len(f.Names), 1)
			for range n {
				fn.Results = append(fn.Results, types.ExprString(f.Type))
			}
		}
	}
	return fn
}

// goType is a Go type the generators can produce and compare.
type goType struct {
	Text  string // Source text of the type.
	Elem  string // Underlying basic type (of the element for slices).
	Slice bool
	Named string // Local named type with a basic underlying type.
}

func (t goType) numeric() bool {
	switch t.Elem {
	case "string", "bool":
		return false
	}
	return !t.Slice
}

func (t goType) ordered() bool { return t.Elem != "bool" }

func (t goType) isFloat() bool { return t.Elem == "float32" || t.Elem == "float64" }

func (t goType) isUnsigned() bool { return strings.HasPrefix(t.Elem, "uint") || t.Elem == "byte" }

// resolveType maps a parameter or result type to a generatable goType.
func (p *goPkg) resolveType(text string) (goType, bool) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "[]") {
		inner := strings.TrimSpace(text[2:])
		if goBasicTypes[inner] {
			return goType{Text: text, Elem: inner, Slice: true}, true
		}
		return goType{}, false
	}
	if goBasicTypes[text] {
		return goType{Text: text, Elem: text}, true
	}
	if under, ok := p.named[text]; ok {
		if id, ok := under.(*ast.Ident); ok && goBasicTypes[id.Name] {
			return goType{Text: text, Elem: id.Name, Named: text}, true
		}
	}
	return goType{}, false
}

// fuzzType is the testing.F argument type used for the value.
func (t goType) fuzzType() string {
	if t.Slice {
		return "[]byte"
	}
	return t.Elem
}

// fromFuzz converts a fuzz argument expression into the real value.
func (t goType) fromFuzz(x string) string {
	if t.Slice {
		if t.Elem == "byte" || t.Elem == "uint8" {
			return x
		}
		return fmt.Sprintf("func() %s { out := make(%s, len(%s)); for i, v := range %s { out[i] = %s }; return out }()",
			t.Text, t.Text, x, x, t.fromByte("v"))
	}
	if t.Named != "" {
		return t.Named + "(" + x + ")"
	}
	return x
}

// fromByte converts a byte expression into an element of the slice type.
func (t goType) fromByte(v string) string {
	switch t.Elem {
	case "string":
		return `string(rune('a' + ` + v + `%5))`
	case "bool":
		return v + "%2 == 1"
	case "float32", "float64":
		return t.Elem + "(int8(" + v + "))"
	case "uint8", "byte":
		return v
	}
	if t.isUnsigned() {
		return t.Elem + "(" + v + ")"
	}
	return t.Elem + "(int8(" + v + "))"
}

// scalarGen returns an expression generating one scalar using r.
func (t goType) scalarGen(small bool) string {
	conv := func(x string) string {
		if t.Named != "" {
			return t.Named + "(" + x + ")"
		}
		return x
	}
	switch t.Elem {
	case "bool":
		return conv("r.Intn(2) == 1")
	case "string":
		if small {
			return `string(rune('a' + r.Intn(5)))`
		}
		return `func() string { const al = "abcXYZ019 ,;=:|\n\t\"\\"; b := make([]byte, r.Intn(10)); for i := range b { b[i] = al[r.Intn(len(al))] }; return string(b) }()`
	case "float32", "float64":
		if small {
			return conv(t.Elem + "(r.Intn(21)-10) / 2")
		}
		return conv(t.Elem + "(r.Int63n(2001)-1000) / 4")
	case "int8":
		return conv("int8(r.Intn(201) - 100)")
	case "uint8", "byte":
		if small {
			return conv(t.Elem + "(r.Intn(11))")
		}
		return conv(t.Elem + "(r.Intn(256))")
	case "uint16", "uint32", "uint64", "uint":
		if small {
			return conv(t.Elem + "(r.Intn(11))")
		}
		return conv(t.Elem + "(r.Int63n(1001))")
	default:
		if small {
			return conv(t.Elem + "(r.Intn(21) - 10)")
		}
		return conv(t.Elem + "(r.Int63n(2001) - 1000)")
	}
}

// gen returns an expression generating a value of the type using r.
func (t goType) gen() string {
	if !t.Slice {
		return t.scalarGen(false)
	}
	elem := goType{Text: t.Elem, Elem: t.Elem}
	if t.Elem == "byte" || t.Elem == "uint8" {
		return fmt.Sprintf("func() %s { b := make(%s, r.Intn(12)); for i := range b { b[i] = byte(r.Intn(256)) }; return b }()", t.Text, t.Text)
	}
	return fmt.Sprintf("func() %s { s := make(%s, r.Intn(10)); for i := range s { s[i] = %s }; return s }()", t.Text, t.Text, elem.scalarGen(true))
}

// seeds returns fuzz seed literals typed as the fuzz argument type.
func (t goType) seeds() []string {
	if t.Slice {
		return []string{`[]byte{}`, `[]byte("ab")`, `[]byte{3, 1, 2, 1}`}
	}
	switch t.Elem {
	case "bool":
		return []string{"false", "true", "false"}
	case "string":
		return []string{`""`, `"a"`, `"a,b=c"`}
	case "float32", "float64":
		return []string{t.Elem + "(0)", t.Elem + "(1.5)", t.Elem + "(-2)"}
	}
	if t.isUnsigned() {
		return []string{t.Elem + "(0)", t.Elem + "(1)", t.Elem + "(7)"}
	}
	return []string{t.Elem + "(0)", t.Elem + "(1)", t.Elem + "(-3)"}
}

// eq returns an expression comparing two values of the type.
func (t goType) eq(a, b string) string {
	if !t.Slice {
		return "(" + a + " == " + b + ")"
	}
	return fmt.Sprintf("func(x, y %s) bool { if len(x) != len(y) { return false }; for i := range x { if x[i] != y[i] { return false } }; return true }(%s, %s)", t.Text, a, b)
}
