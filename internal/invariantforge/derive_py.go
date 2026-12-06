package invariantforge

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// dynType is a parameter type of a dynamically typed language that the
// strategies can generate.
type dynType struct {
	Text string // Normalised annotation.
	Kind string // "int", "float", "str", "bytes", "bool", "list".
	Elem string // Element kind for lists.
}

func (t dynType) lenable() bool         { return t.Kind == "str" || t.Kind == "bytes" || t.Kind == "list" }
func (t dynType) numeric() bool         { return t.Kind == "int" || t.Kind == "float" }
func (t dynType) ordered() bool         { return t.Kind != "bool" }
func (t dynType) sameAs(o dynType) bool { return t.Text == o.Text }

var pyListRE = regexp.MustCompile(`^(?:list|List|Sequence)\[\s*(int|float|str)\s*\]$`)

func parsePyType(s string) (dynType, bool) {
	s = strings.TrimSpace(s)
	switch s {
	case "int", "float", "str", "bytes", "bool":
		return dynType{Text: s, Kind: s}, true
	}
	if m := pyListRE.FindStringSubmatch(s); m != nil {
		return dynType{Text: "list[" + m[1] + "]", Kind: "list", Elem: m[1]}, true
	}
	return dynType{}, false
}

func (t dynType) pyStrategy() string {
	switch t.Kind {
	case "int":
		return "st.integers(min_value=-1000, max_value=1000)"
	case "float":
		return "st.floats(min_value=-1000, max_value=1000, allow_nan=False, allow_infinity=False)"
	case "str":
		return "st.text(max_size=20)"
	case "bytes":
		return "st.binary(max_size=20)"
	case "bool":
		return "st.booleans()"
	}
	elem := dynType{Kind: t.Elem}
	switch t.Elem {
	case "int":
		return "st.lists(st.integers(min_value=-20, max_value=20), max_size=10)"
	case "str":
		return `st.lists(st.text(alphabet="abc", max_size=3), max_size=10)`
	}
	return "st.lists(" + elem.pyStrategy() + ", max_size=10)"
}

func pyResultType(f *Func) (dynType, bool) {
	if len(f.Results) != 1 {
		return dynType{}, false
	}
	return parsePyType(f.Results[0])
}

func pyParamTypes(f *Func, max int) ([]dynType, bool) {
	if len(f.Params) == 0 || len(f.Params) > max {
		return nil, false
	}
	out := make([]dynType, len(f.Params))
	for i, p := range f.Params {
		t, ok := parsePyType(p.Type)
		if !ok {
			return nil, false
		}
		out[i] = t
	}
	return out, true
}

// pyModule returns the dotted module path of a source file and the number of
// directories between it and the root.
func pyModule(file string) (dotted string, depth int) {
	noExt := strings.TrimSuffix(file, ".py")
	parts := strings.Split(noExt, "/")
	return strings.Join(parts, "."), len(parts) - 1
}

func renderPyProperty(c *candidate, params []dynType, body string) *candidate {
	names := argNames(len(params))
	strategies := make([]string, len(params))
	for i, p := range params {
		strategies[i] = p.pyStrategy()
	}
	name := "test_forge_" + c.ID
	var b strings.Builder
	fmt.Fprintf(&b, "@settings(max_examples=200, deadline=None)\n@given(%s)\ndef %s(%s):\n    \"\"\"%s.\"\"\"\n", strings.Join(strategies, ", "), name, strings.Join(names, ", "), c.Desc)
	for _, l := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		b.WriteString("    " + l + "\n")
	}
	c.Code = b.String()
	c.Tests = []string{name}
	c.Imports = append(c.Imports, "from hypothesis import given, settings, strategies as st")
	return c
}

// derivePython derives candidates for one module-level Python function.
func derivePython(f *Func, all []*Func, changed map[string]bool) []*candidate {
	if f.Recv != "" || strings.HasPrefix(f.Bare, "_") {
		return nil
	}
	mod, _ := pyModule(f.File)
	imp := func(names ...string) string { return "from " + mod + " import " + strings.Join(names, ", ") }
	var out []*candidate
	base := idPart(f.Bare)
	add := func(kind InvariantKind, suffix, desc string, params []dynType, body string, names ...string) {
		c := &candidate{ID: base + suffix, Func: f, Kind: kind, Desc: desc, Source: "heuristic", Imports: []string{imp(names...)}}
		out = append(out, renderPyProperty(c, params, body))
	}
	call := func(g *Func, args ...string) string { return g.Bare + "(" + strings.Join(args, ", ") + ")" }

	// Round trip.
	for _, g := range all {
		if g == f || g.Recv != "" || len(g.Params) != 1 || len(f.Params) != 1 {
			continue
		}
		enc, dec := roundTripOrder(f, g)
		if enc == nil || (f != enc && changed[enc.Name]) {
			continue
		}
		in, ok := parsePyType(enc.Params[0].Type)
		if !ok || enc.Results == nil || dec.Results == nil || dec.Params[0].Type != enc.Results[0] || dec.Results[0] != enc.Params[0].Type {
			continue
		}
		c := &candidate{
			ID: idPart(enc.Bare) + idPart(dec.Bare) + "RoundTrip", Func: f, Kind: KindRoundTrip, Source: "heuristic",
			Desc: dec.Bare + "(" + enc.Bare + "(x)) == x", Imports: []string{imp(enc.Bare, dec.Bare)},
		}
		out = append(out, renderPyProperty(c, []dynType{in}, "assert "+call(dec, call(enc, "a0"))+" == a0, f\"round trip failed for {a0!r}\""))
	}

	if params, ok := pyParamTypes(f, 4); ok && !hasWord(f.Bare, "must") {
		add(KindNoPanic, "NoException", f.Name+" raises no exception on arbitrary input", params, call(f, argNames(len(params))...), f.Bare)
	}
	res, resOK := pyResultType(f)
	if params, ok := pyParamTypes(f, 1); ok && resOK && params[0].sameAs(res) && hasWord(f.Bare, idempotentHints...) {
		add(KindIdempotent, "Idempotent", f.Name+"(f(x)) == f(x)", params,
			"once = "+call(f, "a0")+"\nassert "+call(f, "once")+" == once", f.Bare)
	}
	if params, ok := pyParamTypes(f, 1); ok && resOK && params[0].numeric() && res.numeric() && hasWord(f.Bare, monotonicHints...) {
		add(KindMonotonic, "Monotonic", f.Name+" is non-decreasing", []dynType{params[0], params[0]},
			"lo, hi = sorted((a0, a1))\nassert "+call(f, "lo")+" <= "+call(f, "hi"), f.Bare)
	}
	if params, ok := pyParamTypes(f, 3); ok && resOK && params[0].lenable() && res.lenable() {
		rel := ""
		var kind InvariantKind
		switch {
		case hasWord(f.Bare, shrinkHints...):
			kind, rel = KindLengthLE, "<="
		case hasWord(f.Bare, preserveHints...):
			kind, rel = KindLengthEQ, "=="
		case hasWord(f.Bare, growHints...):
			kind, rel = KindLengthGE, ">="
		}
		if kind != "" {
			add(kind, string(kind), fmt.Sprintf("len(result) %s len(input)", rel), params,
				"res = "+call(f, argNames(len(params))...)+"\nassert len(res) "+rel+" len(a0)", f.Bare)
		}
	}
	if params, ok := pyParamTypes(f, 3); ok && resOK && res.Kind == "list" && hasWord(f.Bare, sortHints...) {
		rev := ""
		if strings.Contains(strings.ToLower(f.Bare), "desc") || hasWord(f.Bare, "largest", "top") {
			rev = ", reverse=True"
		}
		body := "res = " + call(f, argNames(len(params))...) + "\nassert list(res) == sorted(res" + rev + ")"
		if params[0].sameAs(res) && hasWord(f.Bare, "sort", "sorted", "order", "ordered") {
			body += "\nassert sorted(res) == sorted(a0)"
		}
		add(KindSorted, "Sorted", f.Name+" returns sorted output", params, body, f.Bare)
	}
	if len(f.Params) == 2 && resOK && hasWord(f.Bare, commutHints...) {
		a, oka := parsePyType(f.Params[0].Type)
		b, okb := parsePyType(f.Params[1].Type)
		if oka && okb && a.sameAs(b) {
			add(KindCommutative, "Commutative", f.Name+"(a, b) == "+f.Name+"(b, a)", []dynType{a, a},
				"assert "+call(f, "a0", "a1")+" == "+call(f, "a1", "a0"), f.Bare)
		}
	}
	return out
}

// pyFileHeader renders the shared preamble of a generated Python test file.
func pyFileHeader(srcFile string, id string) string {
	_, depth := pyModule(srcFile)
	return fmt.Sprintf("# Atlas-Forge: %s\n# Property tests whose value was proven by mutation testing. Safe to edit.\nimport pathlib\nimport sys\n\nsys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[%d]))\n\n", id, depth)
}

func pyTestPath(srcFile, suffix string) string {
	dir, base := path.Split(srcFile)
	return dir + "test_" + strings.TrimSuffix(base, ".py") + "_forge" + suffix + ".py"
}
