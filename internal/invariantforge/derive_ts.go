package invariantforge

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var tsArrayRE = regexp.MustCompile(`^(?:(number|string)\[\]|Array<\s*(number|string)\s*>)$`)

func parseTSType(s string) (dynType, bool) {
	s = strings.TrimSpace(s)
	switch s {
	case "number":
		return dynType{Text: "number", Kind: "float"}, true
	case "string":
		return dynType{Text: "string", Kind: "str"}, true
	case "boolean":
		return dynType{Text: "boolean", Kind: "bool"}, true
	}
	if m := tsArrayRE.FindStringSubmatch(s); m != nil {
		el := m[1] + m[2]
		kind := "int"
		if el == "string" {
			kind = "str"
		}
		return dynType{Text: el + "[]", Kind: "list", Elem: kind}, true
	}
	return dynType{}, false
}

func (t dynType) tsArbitrary() string {
	switch t.Kind {
	case "float", "int":
		return "fc.integer({ min: -1000, max: 1000 })"
	case "str":
		return "fc.string({ maxLength: 20 })"
	case "bool":
		return "fc.boolean()"
	}
	if t.Elem == "str" {
		return "fc.array(fc.string({ maxLength: 3 }), { maxLength: 10 })"
	}
	return "fc.array(fc.integer({ min: -20, max: 20 }), { maxLength: 10 })"
}

func tsParamTypes(f *Func, max int) ([]dynType, bool) {
	if len(f.Params) == 0 || len(f.Params) > max {
		return nil, false
	}
	out := make([]dynType, len(f.Params))
	for i, p := range f.Params {
		t, ok := parseTSType(p.Type)
		if !ok {
			return nil, false
		}
		out[i] = t
	}
	return out, true
}

func tsResultType(f *Func) (dynType, bool) {
	if len(f.Results) != 1 {
		return dynType{}, false
	}
	return parseTSType(f.Results[0])
}

func renderTSProperty(c *candidate, params []dynType, body string) *candidate {
	names := argNames(len(params))
	arbs := make([]string, len(params))
	for i, p := range params {
		arbs[i] = p.tsArbitrary()
	}
	title := "forge " + c.ID
	var b strings.Builder
	fmt.Fprintf(&b, "// %s.\ntest('%s', () => {\n  fc.assert(\n    fc.property(%s, (%s) => {\n", c.Desc, title, strings.Join(arbs, ", "), strings.Join(names, ", "))
	for _, l := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		b.WriteString("      " + l + "\n")
	}
	b.WriteString("    }),\n    { numRuns: 200 },\n  );\n});\n")
	c.Code = b.String()
	c.Tests = []string{title}
	return c
}

// deriveTS derives candidates for one exported TypeScript function.
func deriveTS(f *Func, all []*Func, changed map[string]bool) []*candidate {
	if !f.Exported {
		return nil
	}
	imp := func(names ...string) string {
		return "import { " + strings.Join(names, ", ") + " } from './" + strings.TrimSuffix(strings.TrimSuffix(path.Base(f.File), ".tsx"), ".ts") + "';"
	}
	var out []*candidate
	base := idPart(f.Bare)
	call := func(g *Func, args ...string) string { return g.Bare + "(" + strings.Join(args, ", ") + ")" }
	add := func(kind InvariantKind, suffix, desc string, params []dynType, body string, names ...string) {
		c := &candidate{ID: base + suffix, Func: f, Kind: kind, Desc: desc, Source: "heuristic", Imports: []string{imp(names...)}}
		out = append(out, renderTSProperty(c, params, body))
	}

	for _, g := range all {
		if g == f || !g.Exported || len(g.Params) != 1 || len(f.Params) != 1 {
			continue
		}
		enc, dec := roundTripOrder(f, g)
		if enc == nil || (f != enc && changed[enc.Name]) {
			continue
		}
		in, ok := parseTSType(enc.Params[0].Type)
		if !ok || len(enc.Results) == 0 || len(dec.Results) == 0 || dec.Params[0].Type != enc.Results[0] || dec.Results[0] != enc.Params[0].Type {
			continue
		}
		c := &candidate{
			ID: idPart(enc.Bare) + idPart(dec.Bare) + "RoundTrip", Func: f, Kind: KindRoundTrip, Source: "heuristic",
			Desc: dec.Bare + "(" + enc.Bare + "(x)) == x", Imports: []string{imp(enc.Bare, dec.Bare)},
		}
		out = append(out, renderTSProperty(c, []dynType{in}, "expect("+call(dec, call(enc, "a0"))+").toEqual(a0);"))
	}

	if params, ok := tsParamTypes(f, 4); ok && !hasWord(f.Bare, "must") {
		add(KindNoPanic, "NoThrow", f.Name+" does not throw on arbitrary input", params, call(f, argNames(len(params))...)+";", f.Bare)
	}
	res, resOK := tsResultType(f)
	if params, ok := tsParamTypes(f, 1); ok && resOK && params[0].sameAs(res) && hasWord(f.Bare, idempotentHints...) {
		add(KindIdempotent, "Idempotent", f.Name+"(f(x)) == f(x)", params,
			"const once = "+call(f, "a0")+";\nexpect("+call(f, "once")+").toEqual(once);", f.Bare)
	}
	if params, ok := tsParamTypes(f, 1); ok && resOK && params[0].numeric() && res.numeric() && hasWord(f.Bare, monotonicHints...) {
		add(KindMonotonic, "Monotonic", f.Name+" is non-decreasing", []dynType{params[0], params[0]},
			"const [lo, hi] = a0 <= a1 ? [a0, a1] : [a1, a0];\nexpect("+call(f, "lo")+").toBeLessThanOrEqual("+call(f, "hi")+");", f.Bare)
	}
	if params, ok := tsParamTypes(f, 3); ok && resOK && params[0].lenable() && res.lenable() {
		matcher := ""
		var kind InvariantKind
		switch {
		case hasWord(f.Bare, shrinkHints...):
			kind, matcher = KindLengthLE, "toBeLessThanOrEqual"
		case hasWord(f.Bare, preserveHints...):
			kind, matcher = KindLengthEQ, "toBe"
		case hasWord(f.Bare, growHints...):
			kind, matcher = KindLengthGE, "toBeGreaterThanOrEqual"
		}
		if kind != "" {
			add(kind, string(kind), "length relation "+string(kind), params,
				"const res = "+call(f, argNames(len(params))...)+";\nexpect(res.length)."+matcher+"(a0.length);", f.Bare)
		}
	}
	if params, ok := tsParamTypes(f, 3); ok && resOK && res.Kind == "list" && hasWord(f.Bare, sortHints...) {
		cmp := "<="
		if strings.Contains(strings.ToLower(f.Bare), "desc") || hasWord(f.Bare, "largest", "top") {
			cmp = ">="
		}
		body := "const res = " + call(f, argNames(len(params))...) + ";\nfor (let i = 1; i < res.length; i++) {\n  expect(res[i - 1] " + cmp + " res[i]).toBe(true);\n}"
		if params[0].sameAs(res) && hasWord(f.Bare, "sort", "sorted", "order", "ordered") {
			body += "\nexpect([...res].sort()).toEqual([...a0].sort());"
		}
		add(KindSorted, "Sorted", f.Name+" returns sorted output", params, body, f.Bare)
	}
	if len(f.Params) == 2 && resOK && hasWord(f.Bare, commutHints...) {
		a, oka := parseTSType(f.Params[0].Type)
		b, okb := parseTSType(f.Params[1].Type)
		if oka && okb && a.sameAs(b) {
			add(KindCommutative, "Commutative", f.Name+"(a, b) == "+f.Name+"(b, a)", []dynType{a, a},
				"expect("+call(f, "a0", "a1")+").toEqual("+call(f, "a1", "a0")+");", f.Bare)
		}
	}
	return out
}

func tsFileHeader(id, runner string) string {
	head := "// Atlas-Forge: " + id + "\n// Property tests whose value was proven by mutation testing. Safe to edit.\n"
	if runner == "vitest" {
		head += "import { expect, test } from 'vitest';\n"
	}
	return head + "import fc from 'fast-check';\n"
}

func tsTestPath(srcFile, suffix string) string {
	ext := path.Ext(srcFile)
	return strings.TrimSuffix(srcFile, ext) + ".forge" + suffix + ".test.ts"
}
