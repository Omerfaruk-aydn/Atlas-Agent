package invariantforge

import (
	"fmt"
	"strings"
)

// candidate is one invariant rendered as test code, before validation.
type candidate struct {
	ID      string // Identifier fragment, unique within a run.
	Func    *Func
	Kind    InvariantKind
	Desc    string
	Source  string // "heuristic" or "agent".
	Imports []string
	Code    string   // Declarations, without package clause or imports.
	Tests   []string // Names of the test functions, in the language's runner.
	File    string   // Test file the candidate lives in (relative to root).
	Fuzz    map[string]bool
}

type goShape struct {
	nres   int
	hasErr bool
}

// resultShape accepts one result, or a result followed by an error.
func resultShape(f *Func) (goShape, bool) {
	switch {
	case len(f.Results) == 1 && f.Results[0] != "error":
		return goShape{nres: 1}, true
	case len(f.Results) == 2 && f.Results[1] == "error":
		return goShape{nres: 2, hasErr: true}, true
	}
	return goShape{}, false
}

// goCall renders a call to f with the given arguments.
func goCall(f *Func, args ...string) string {
	if f.Recv != "" {
		return "forgeRecv." + f.Bare + "(" + strings.Join(args, ", ") + ")"
	}
	return f.Bare + "(" + strings.Join(args, ", ") + ")"
}

func goPrelude(f *Func) string {
	if f.Recv != "" {
		return "var forgeRecv " + f.Recv + "\n"
	}
	return ""
}

// goAssign renders "name := call" (with "nameErr" for a trailing error) and
// a guard that returns when the call reports an error.
func goAssign(f *Func, sh goShape, name string, args ...string) string {
	if sh.hasErr {
		return fmt.Sprintf("%s, %sErr := %s\n", name, name, goCall(f, args...))
	}
	return fmt.Sprintf("%s := %s\n", name, goCall(f, args...))
}

func argNames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("a%d", i)
	}
	return out
}

// goSupported reports whether the function can be called by generated tests.
func goSupported(f *Func) bool {
	if f.go_ == nil || f.go_.generic || f.go_.decl.Body == nil {
		return false
	}
	for _, p := range f.Params {
		if strings.HasPrefix(p.Type, "...") {
			return false
		}
	}
	return true
}

func (p *goPkg) resolveParams(f *Func, max int) ([]goType, bool) {
	if len(f.Params) == 0 || len(f.Params) > max {
		return nil, false
	}
	out := make([]goType, len(f.Params))
	for i, prm := range f.Params {
		t, ok := p.resolveType(prm.Type)
		if !ok {
			return nil, false
		}
		out[i] = t
	}
	return out, true
}

var (
	idempotentHints = []string{"normalize", "normalise", "clean", "canonical", "canonicalize", "trim", "sort", "dedup", "dedupe", "unique", "uniq", "lower", "upper", "lowercase", "uppercase", "sanitize", "sanitise", "strip", "collapse", "simplify", "compact", "squash", "flatten", "abs", "clamp", "round", "floor", "ceil", "fix", "title"}
	monotonicHints  = []string{"clamp", "level", "bucket", "scale", "floor", "ceil", "round", "cap", "limit", "saturate", "percent", "rank", "tier", "score", "count", "size", "step", "grade", "ceiling"}
	shrinkHints     = []string{"filter", "dedup", "dedupe", "unique", "uniq", "trim", "truncate", "take", "limit", "head", "clip", "strip", "compact", "first", "prune", "tail", "drop", "sample"}
	preserveHints   = []string{"map", "reverse", "sort", "copy", "clone", "shuffle", "upper", "lower", "swap", "rotate", "reorder", "uppercase", "lowercase"}
	growHints       = []string{"append", "pad", "repeat", "concat", "join", "prefix", "suffix", "wrap", "quote", "extend", "expand", "escape", "indent", "surround"}
	sortHints       = []string{"sort", "sorted", "order", "ordered", "rank", "ranked", "ascending", "descending", "asc", "desc", "top", "largest", "smallest"}
	commutHints     = []string{"add", "sum", "plus", "mul", "multiply", "product", "max", "min", "gcd", "lcm", "merge", "union", "intersect", "intersection", "and", "or", "xor", "combine", "meet", "distance", "dist", "overlap", "common", "equal", "equals", "same"}
)

var roundTripPairs = [][2]string{
	{"encode", "decode"},
	{"marshal", "unmarshal"},
	{"serialize", "deserialize"},
	{"serialise", "deserialise"},
	{"compress", "decompress"},
	{"pack", "unpack"},
	{"encrypt", "decrypt"},
	{"escape", "unescape"},
	{"quote", "unquote"},
	{"format", "parse"},
	{"stringify", "parse"},
	{"dump", "load"},
	{"wrap", "unwrap"},
	{"to", "from"},
	{"serialize", "parse"},
	{"encode", "parse"},
}

// deriveGo derives candidates for one changed Go function. all lists every
// function of the package so pairs (encode/decode) can be found.
func deriveGo(pkg *goPkg, f *Func, all []*Func, changed map[string]bool) []*candidate {
	if !goSupported(f) {
		return nil
	}
	var out []*candidate
	base := idPart(strings.ReplaceAll(f.Name, ".", "_"))
	add := func(kind InvariantKind, suffix, desc string, params []goType, body string, extraImports ...string) {
		out = append(out, renderGoProperty(&candidate{
			ID: base + suffix, Func: f, Kind: kind, Desc: desc, Source: "heuristic", Imports: extraImports,
		}, params, body))
	}
	sh, shOK := resultShape(f)
	prelude := goPrelude(f)

	// Round trip with a partner function.
	if f.Recv == "" && len(f.Params) >= 1 {
		for _, g := range all {
			if g == f || g.Recv != "" || !goSupported(g) {
				continue
			}
			enc, dec := roundTripOrder(f, g)
			if enc == nil {
				continue
			}
			if f != enc && changed[enc.Name] {
				continue // The encoder is changed too and owns the property.
			}
			if c := roundTripCandidate(pkg, f, enc, dec); c != nil {
				out = append(out, c)
			}
		}
	}

	// No panic on arbitrary input.
	if params, ok := pkg.resolveParams(f, 4); ok && !hasWord(f.Bare, "must") {
		body := fmt.Sprintf("defer func() {\n\tif p := recover(); p != nil {\n\t\tt.Fatalf(\"%s panicked on %%v: %%v\", []any{%s}, p)\n\t}\n}()\n%s%s\n",
			f.Name, strings.Join(argNames(len(params)), ", "), prelude, goCall(f, argNames(len(params))...))
		add(KindNoPanic, "NoPanic", f.Name+" does not panic on arbitrary input", params, body)
	}

	if shOK {
		first := f.Results[0]
		resT, resOK := pkg.resolveType(first)

		// Idempotence.
		if params, ok := pkg.resolveParams(f, 1); ok && resOK && !sh.hasErr && params[0].Text == resT.Text && hasWord(f.Bare, idempotentHints...) {
			body := prelude + goAssign(f, sh, "once", "a0") + goAssign(f, sh, "twice", "once") +
				fmt.Sprintf("if !%s {\n\tt.Fatalf(\"not idempotent: f(%%#v) = %%#v but f(f(x)) = %%#v\", a0, once, twice)\n}\n", resT.eq("once", "twice"))
			add(KindIdempotent, "Idempotent", f.Name+"(f(x)) == f(x)", params, body)
		}

		// Monotonicity.
		if params, ok := pkg.resolveParams(f, 1); ok && resOK && params[0].numeric() && resT.numeric() && !sh.hasErr && hasWord(f.Bare, monotonicHints...) {
			body := prelude + "if a0 > a1 {\n\ta0, a1 = a1, a0\n}\n" +
				goAssign(f, sh, "lo", "a0") + goAssign(f, sh, "hi", "a1") +
				"if lo > hi {\n\tt.Fatalf(\"not monotonic: f(%v)=%v > f(%v)=%v\", a0, lo, a1, hi)\n}\n"
			add(KindMonotonic, "Monotonic", f.Name+" is non-decreasing", []goType{params[0], params[0]}, body)
		}

		// Length relations.
		if params, ok := pkg.resolveParams(f, 3); ok && resOK && lenable(params[0]) && lenable(resT) {
			kind, desc, op := InvariantKind(""), "", ""
			switch {
			case hasWord(f.Bare, shrinkHints...):
				kind, desc, op = KindLengthLE, "len(result) <= len(input)", ">"
			case hasWord(f.Bare, preserveHints...):
				kind, desc, op = KindLengthEQ, "len(result) == len(input)", "!="
			case hasWord(f.Bare, growHints...):
				kind, desc, op = KindLengthGE, "len(result) >= len(input)", "<"
			}
			if kind != "" {
				args := argNames(len(params))
				body := prelude + goAssign(f, sh, "res", args...)
				if sh.hasErr {
					body += "if resErr != nil {\n\treturn\n}\n"
				}
				body += fmt.Sprintf("if len(res) %s len(a0) {\n\tt.Fatalf(\"length relation %s violated: len(input)=%%d len(result)=%%d\", len(a0), len(res))\n}\n", op, desc)
				add(kind, string(kind), f.Name+": "+desc, params, body)
			}
		}

		// Sorted output (and permutation of the input).
		if params, ok := pkg.resolveParams(f, 3); ok && resOK && resT.Slice && resT.ordered() && hasWord(f.Bare, sortHints...) {
			desc := strings.Contains(strings.ToLower(f.Bare), "desc") || hasWord(f.Bare, "largest", "top")
			cmp := ">"
			if desc {
				cmp = "<"
			}
			body := prelude + goAssign(f, sh, "res", argNames(len(params))...)
			if sh.hasErr {
				body += "if resErr != nil {\n\treturn\n}\n"
			}
			body += fmt.Sprintf("for i := 1; i < len(res); i++ {\n\tif res[i-1] %s res[i] {\n\t\tt.Fatalf(\"output not sorted at %%d: %%v\", i, res)\n\t}\n}\n", cmp)
			text := "sorted output"
			if params[0].Text == resT.Text && hasWord(f.Bare, "sort", "sorted", "order", "ordered") {
				body += "counts := map[" + resT.Elem + "]int{}\nfor _, v := range a0 {\n\tcounts[v]++\n}\nfor _, v := range res {\n\tcounts[v]--\n}\nfor v, c := range counts {\n\tif c != 0 {\n\t\tt.Fatalf(\"output is not a permutation of the input (element %v off by %d): in=%v out=%v\", v, c, a0, res)\n\t}\n}\n"
				text = "sorted output that is a permutation of the input"
			}
			add(KindSorted, "Sorted", f.Name+": "+text, params, body)
		}

		// Commutativity.
		if len(f.Params) == 2 && resOK && hasWord(f.Bare, commutHints...) {
			pa, oka := pkg.resolveType(f.Params[0].Type)
			pb, okb := pkg.resolveType(f.Params[1].Type)
			if oka && okb && pa.Text == pb.Text {
				body := prelude + goAssign(f, sh, "x", "a0", "a1") + goAssign(f, sh, "y", "a1", "a0")
				if sh.hasErr {
					body += "if (xErr == nil) != (yErr == nil) {\n\tt.Fatalf(\"error-ness differs between f(a,b) and f(b,a): %v vs %v\", xErr, yErr)\n}\nif xErr != nil {\n\treturn\n}\n"
				}
				body += fmt.Sprintf("if !%s {\n\tt.Fatalf(\"not commutative: f(%%#v,%%#v)=%%#v but f(b,a)=%%#v\", a0, a1, x, y)\n}\n", resT.eq("x", "y"))
				add(KindCommutative, "Commutative", f.Name+"(a, b) == "+f.Name+"(b, a)", []goType{pa, pa}, body)
			}
		}
	}

	// In-place sort: no result, sorts its first argument.
	if len(f.Results) == 0 && len(f.Params) >= 1 && hasWord(f.Bare, "sort") {
		if params, ok := pkg.resolveParams(f, 1); ok && params[0].Slice && params[0].ordered() {
			cmp := ">"
			if strings.Contains(strings.ToLower(f.Bare), "desc") {
				cmp = "<"
			}
			body := prelude + "orig := append(" + params[0].Text + "(nil), a0...)\n" + goCall(f, "a0") + "\n" +
				fmt.Sprintf("for i := 1; i < len(a0); i++ {\n\tif a0[i-1] %s a0[i] {\n\t\tt.Fatalf(\"not sorted at %%d: %%v\", i, a0)\n\t}\n}\n", cmp) +
				"counts := map[" + params[0].Elem + "]int{}\nfor _, v := range orig {\n\tcounts[v]++\n}\nfor _, v := range a0 {\n\tcounts[v]--\n}\nfor v, c := range counts {\n\tif c != 0 {\n\t\tt.Fatalf(\"result is not a permutation of the input (element %v off by %d): in=%v out=%v\", v, c, orig, a0)\n\t}\n}\n"
			add(KindSorted, "SortedInPlace", f.Name+" sorts its argument in place and keeps its elements", params, body)
		}
	}
	return out
}

func lenable(t goType) bool { return t.Slice || (t.Elem == "string" && t.Named == "") }

// roundTripOrder returns (encoder, decoder) when the two names form a known
// pair, in either order.
func roundTripOrder(a, b *Func) (enc, dec *Func) {
	an, bn := strings.ToLower(a.Bare), strings.ToLower(b.Bare)
	for _, p := range roundTripPairs {
		if strings.HasPrefix(an, p[0]) && bn == p[1]+an[len(p[0]):] && len(an) > len(p[0]) || an == p[0] && bn == p[1] {
			return a, b
		}
		if strings.HasPrefix(bn, p[0]) && an == p[1]+bn[len(p[0]):] && len(bn) > len(p[0]) || bn == p[0] && an == p[1] {
			return b, a
		}
	}
	return nil, nil
}

func roundTripCandidate(pkg *goPkg, f, enc, dec *Func) *candidate {
	if len(enc.Params) != 1 || len(dec.Params) != 1 {
		return nil
	}
	es, ok1 := resultShape(enc)
	ds, ok2 := resultShape(dec)
	if !ok1 || !ok2 {
		return nil
	}
	in, ok := pkg.resolveType(enc.Params[0].Type)
	if !ok {
		return nil
	}
	// Types must line up: dec(enc(x)) has the type of x, enc's output feeds dec.
	if dec.Params[0].Type != enc.Results[0] || dec.Results[0] != enc.Params[0].Type {
		return nil
	}
	body := goAssign(enc, es, "enc", "a0")
	if es.hasErr {
		body += "if encErr != nil {\n\treturn\n}\n"
	}
	body += goAssign(dec, ds, "dec", "enc")
	if ds.hasErr {
		body += fmt.Sprintf("if decErr != nil {\n\tt.Fatalf(\"%s rejected the output of %s for %%#v: %%v\", a0, decErr)\n}\n", dec.Bare, enc.Bare)
	}
	body += fmt.Sprintf("if !%s {\n\tt.Fatalf(\"round trip failed: %s(%s(x)) != x for x=%%#v, got %%#v\", a0, dec)\n}\n", in.eq("dec", "a0"), dec.Bare, enc.Bare)
	c := &candidate{
		ID: idPart(enc.Bare) + idPart(dec.Bare) + "RoundTrip", Func: f, Kind: KindRoundTrip, Source: "heuristic",
		Desc: dec.Bare + "(" + enc.Bare + "(x)) == x",
	}
	return renderGoProperty(c, []goType{in}, body)
}

// renderGoProperty fills in the test scaffolding: a check function holding
// the property, a seeded random-loop test and a native fuzz target.
func renderGoProperty(c *candidate, params []goType, body string, extraImports ...string) *candidate {
	names := argNames(len(params))
	var sig, fuzzSig, conv, gens, seedRows []string
	for i, p := range params {
		sig = append(sig, fmt.Sprintf("%s %s", names[i], p.Text))
		fuzzSig = append(fuzzSig, fmt.Sprintf("%s %s", names[i], p.fuzzType()))
		conv = append(conv, p.fromFuzz(names[i]))
		gens = append(gens, p.gen())
	}
	for row := range 3 {
		var cells []string
		for _, p := range params {
			s := p.seeds()
			cells = append(cells, s[row%len(s)])
		}
		seedRows = append(seedRows, "\tf.Add("+strings.Join(cells, ", ")+")")
	}
	var typeList []string
	for _, p := range params {
		typeList = append(typeList, p.Text)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "// forgeCheck_%s checks the invariant: %s.\n", c.ID, c.Desc)
	fmt.Fprintf(&b, "func forgeCheck_%s(t *testing.T, %s) {\n\tt.Helper()\n%s}\n\n", c.ID, strings.Join(sig, ", "), indent(body))
	fmt.Fprintf(&b, "func forgeGen_%s(r *rand.Rand) (%s) {\n\treturn %s\n}\n\n", c.ID, strings.Join(typeList, ", "), strings.Join(gens, ", "))
	fmt.Fprintf(&b, "func TestForge_%s(t *testing.T) {\n\tr := rand.New(rand.NewSource(1))\n\tfor i := 0; i < 400; i++ {\n\t\t%s := forgeGen_%s(r)\n\t\tforgeCheck_%s(t, %s)\n\t}\n}\n\n",
		c.ID, strings.Join(names, ", "), c.ID, c.ID, strings.Join(names, ", "))
	fmt.Fprintf(&b, "func FuzzForge_%s(f *testing.F) {\n%s\n\tf.Fuzz(func(t *testing.T, %s) {\n\t\tforgeCheck_%s(t, %s)\n\t})\n}\n",
		c.ID, strings.Join(seedRows, "\n"), strings.Join(fuzzSig, ", "), c.ID, strings.Join(conv, ", "))
	c.Code = b.String()
	c.Imports = append(append([]string{"math/rand", "testing"}, c.Imports...), extraImports...)
	c.Tests = []string{"TestForge_" + c.ID, "FuzzForge_" + c.ID}
	c.Fuzz = map[string]bool{"FuzzForge_" + c.ID: true}
	return c
}

func indent(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "\t" + l
	}
	return strings.Join(lines, "\n") + "\n"
}
