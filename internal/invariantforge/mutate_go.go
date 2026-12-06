package invariantforge

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Mutation operator names. They appear in the report.
const (
	OpArithmetic = "arithmetic"
	OpComparison = "comparison"
	OpBoolean    = "boolean"
	OpReturn     = "return_value"
	OpBoundary   = "boundary"
	OpDeletion   = "statement_deletion"
)

// Mutant is one small, deliberate defect injected into a changed function.
type Mutant struct {
	ID          string
	Func        string
	File        string // Slash-separated, relative to the root.
	Line        int
	Operator    string
	Description string
	Source      []byte // Full mutated file contents.
}

// rawMutation is a text splice before it is applied to a file.
type rawMutation struct {
	off, end int
	repl     string
	op       string
	desc     string
	line     int
}

var decimalRE = regexp.MustCompile(`^[0-9]+$`)

var binaryMutations = map[token.Token][]struct {
	to string
	op string
}{
	token.ADD:  {{"-", OpArithmetic}},
	token.SUB:  {{"+", OpArithmetic}},
	token.MUL:  {{"/", OpArithmetic}},
	token.QUO:  {{"*", OpArithmetic}},
	token.REM:  {{"*", OpArithmetic}},
	token.LSS:  {{"<=", OpBoundary}, {">=", OpComparison}},
	token.LEQ:  {{"<", OpBoundary}, {">", OpComparison}},
	token.GTR:  {{">=", OpBoundary}, {"<=", OpComparison}},
	token.GEQ:  {{">", OpBoundary}, {"<", OpComparison}},
	token.EQL:  {{"!=", OpComparison}},
	token.NEQ:  {{"==", OpComparison}},
	token.LAND: {{"||", OpBoolean}},
	token.LOR:  {{"&&", OpBoolean}},
}

// goMutants returns up to max mutants of one function, spread across
// operators and the function body, in a deterministic order.
func goMutants(pkg *goPkg, f *Func, max int) []Mutant {
	src := pkg.src[f.File]
	decl := f.go_.decl
	if decl.Body == nil || len(src) == 0 {
		return nil
	}
	off := func(p token.Pos) int { return pkg.fset.Position(p).Offset }
	line := func(p token.Pos) int { return pkg.fset.Position(p).Line }
	text := func(a, b token.Pos) string {
		s := strings.Join(strings.Fields(string(src[off(a):off(b)])), " ")
		if len(s) > 40 {
			s = s[:40] + "..."
		}
		return s
	}

	// Positions that must not be mutated: array lengths, for-loop clauses and
	// return statements of nested function literals.
	skipLit := map[token.Pos]bool{}
	skipStmt := map[ast.Node]bool{}
	var closures [][2]token.Pos
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ArrayType:
			if x.Len != nil {
				ast.Inspect(x.Len, func(m ast.Node) bool {
					if m != nil {
						skipLit[m.Pos()] = true
					}
					return true
				})
			}
		case *ast.ForStmt:
			if x.Init != nil {
				skipStmt[x.Init] = true
			}
			if x.Post != nil {
				skipStmt[x.Post] = true
			}
		case *ast.FuncLit:
			closures = append(closures, [2]token.Pos{x.Pos(), x.End()})
		}
		return true
	})
	inClosure := func(p token.Pos) bool {
		for _, c := range closures {
			if p >= c[0] && p < c[1] {
				return true
			}
		}
		return false
	}

	var raws []rawMutation
	add := func(a, b token.Pos, repl, op, desc string) {
		raws = append(raws, rawMutation{off: off(a), end: off(b), repl: repl, op: op, desc: desc, line: line(a)})
	}

	ast.Inspect(decl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if isStringLit(x.X) || isStringLit(x.Y) {
				break
			}
			for _, m := range binaryMutations[x.Op] {
				add(x.OpPos, x.OpPos+token.Pos(len(x.Op.String())), m.to, m.op,
					fmt.Sprintf("replace `%s` with `%s` in `%s`", x.Op, m.to, text(x.Pos(), x.End())))
			}
		case *ast.UnaryExpr:
			if x.Op == token.NOT {
				add(x.OpPos, x.OpPos+1, "", OpBoolean, fmt.Sprintf("remove negation in `%s`", text(x.Pos(), x.End())))
			}
		case *ast.Ident:
			switch x.Name {
			case "true":
				add(x.Pos(), x.End(), "false", OpBoolean, "replace `true` with `false`")
			case "false":
				add(x.Pos(), x.End(), "true", OpBoolean, "replace `false` with `true`")
			}
		case *ast.BasicLit:
			if x.Kind == token.CHAR && !skipLit[x.Pos()] {
				if r, err := strconv.Unquote(x.Value); err == nil && len(r) == 1 && r[0] >= ' ' && r[0] < '~' && r[0] != '\\' && r[0] != '\'' {
					add(x.Pos(), x.End(), strconv.QuoteRune(rune(r[0]+1)), OpBoundary, fmt.Sprintf("replace character %s with %s", x.Value, strconv.QuoteRune(rune(r[0]+1))))
				}
			}
			if x.Kind == token.INT && decimalRE.MatchString(x.Value) && !skipLit[x.Pos()] {
				n, err := strconv.ParseInt(x.Value, 10, 64)
				if err != nil || n > 1<<40 {
					break
				}
				add(x.Pos(), x.End(), strconv.FormatInt(n+1, 10), OpBoundary, fmt.Sprintf("replace constant %d with %d", n, n+1))
				if n > 0 {
					add(x.Pos(), x.End(), strconv.FormatInt(n-1, 10), OpBoundary, fmt.Sprintf("replace constant %d with %d", n, n-1))
				}
			}
		case *ast.ReturnStmt:
			if inClosure(x.Pos()) || len(x.Results) != len(f.Results) {
				break
			}
			for i, r := range x.Results {
				repl, ok := returnReplacement(f.Results[i], string(src[off(r.Pos()):off(r.End())]))
				if ok {
					add(r.Pos(), r.End(), repl, OpReturn, fmt.Sprintf("replace returned value `%s` with `%s`", text(r.Pos(), r.End()), repl))
				}
			}
		case *ast.ExprStmt:
			if call, ok := x.X.(*ast.CallExpr); ok && !skipStmt[x] {
				if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "panic" || id.Name == "recover") {
					break
				}
				add(x.Pos(), x.End(), "", OpDeletion, fmt.Sprintf("delete statement `%s`", text(x.Pos(), x.End())))
			}
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE && !skipStmt[x] {
				add(x.Pos(), x.End(), "", OpDeletion, fmt.Sprintf("delete statement `%s`", text(x.Pos(), x.End())))
			}
		case *ast.IncDecStmt:
			if !skipStmt[x] {
				add(x.Pos(), x.End(), "", OpDeletion, fmt.Sprintf("delete statement `%s`", text(x.Pos(), x.End())))
			}
		}
		return true
	})

	raws = sampleMutations(raws, max)
	var out []Mutant
	for _, r := range raws {
		mutated := make([]byte, 0, len(src)+len(r.repl))
		mutated = append(mutated, src[:r.off]...)
		mutated = append(mutated, r.repl...)
		mutated = append(mutated, src[r.end:]...)
		if _, err := parser.ParseFile(token.NewFileSet(), f.File, mutated, parser.SkipObjectResolution); err != nil {
			continue // Syntactically invalid mutants are never worth a test run.
		}
		sum := sha1.Sum([]byte(fmt.Sprintf("%s|%s|%d|%s", f.Name, r.op, r.off, r.repl)))
		out = append(out, Mutant{
			ID: hex.EncodeToString(sum[:4]), Func: f.Name, File: f.File, Line: r.line,
			Operator: r.op, Description: r.desc, Source: mutated,
		})
	}
	return out
}

func isStringLit(e ast.Expr) bool {
	b, ok := e.(*ast.BasicLit)
	return ok && b.Kind == token.STRING
}

// returnReplacement picks the replacement value for a result type.
func returnReplacement(typ, current string) (string, bool) {
	current = strings.TrimSpace(current)
	switch {
	case typ == "bool":
		return "!(" + current + ")", true
	case typ == "string":
		return `""`, current != `""`
	case typ == "error" || strings.HasPrefix(typ, "[]") || strings.HasPrefix(typ, "*") || strings.HasPrefix(typ, "map["):
		return "nil", current != "nil"
	case goBasicTypes[typ]:
		if current == "0" {
			return "1", true
		}
		return "0", true
	}
	return "", false
}

// sampleMutations selects at most max mutations, round-robin over operators
// and evenly spaced inside each operator.
func sampleMutations(raws []rawMutation, max int) []rawMutation {
	if max <= 0 || len(raws) <= max {
		sort.SliceStable(raws, func(i, j int) bool { return raws[i].off < raws[j].off })
		return raws
	}
	groups := map[string][]rawMutation{}
	var ops []string
	for _, r := range raws {
		if _, ok := groups[r.op]; !ok {
			ops = append(ops, r.op)
		}
		groups[r.op] = append(groups[r.op], r)
	}
	sort.Strings(ops)
	quota := map[string]int{}
	for left := max; left > 0; {
		progressed := false
		for _, op := range ops {
			if left > 0 && quota[op] < len(groups[op]) {
				quota[op]++
				left--
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	var out []rawMutation
	for _, op := range ops {
		g, q := groups[op], quota[op]
		for i := range q {
			out = append(out, g[i*len(g)/q])
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].off < out[j].off })
	return out
}
